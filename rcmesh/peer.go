package rcmesh

import (
	"context"
	"crypto/ecdsa"
	"net/http"
	"sync"
	"time"
)

// ICECandidate is the browser/Pion candidate-init JSON shape. Keeping it here
// lets a signaling host compile without importing a native WebRTC stack.
type ICECandidate struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdpMid,omitempty"`
	SDPMLineIndex    *uint16 `json:"sdpMLineIndex,omitempty"`
	UsernameFragment *string `json:"usernameFragment,omitempty"`
}
type ICEServer struct {
	URLs       []string
	Username   string
	Credential string
}

// PeerConfig has no Pion types. AuthorizedKeys must be obtained from the
// account-authenticated signaling service, not supplied by the offerer.
// Handler must honor request cancellation. Zero timeouts use adapter defaults.
//
// SessionID names the mesh session the peer serves. It scopes the session's
// chunk reassembly: the reference keys its reassembly buffers by session and
// answers a chunk that names no session it knows about.
type PeerConfig struct {
	AuthorizedKeys   []string
	ICEServers       []ICEServer
	Handler          http.Handler
	GatherTimeout    time.Duration
	AuthTimeout      time.Duration
	SendTimeout      time.Duration
	SessionID        string
	OnLocalCandidate func(ICECandidate)
	// RemoteFingerprint is the peer's DTLS fingerprint, used by the *offerer*
	// to derive the channel-binding payload before it has seen the peer's
	// SDP. The answerer gets it from the offer instead.
	RemoteFingerprint string
	// OnFrame receives each authenticated inbound frame. The answerer routes
	// frames into Handler instead; an offerer that speaks a duplex protocol
	// (LanguageServerService) needs the raw frames.
	OnFrame func([]byte)
	// Logf, when set, receives one line per notable peer event (a dropped
	// unparseable frame, a failed handshake). Nil discards everything.
	Logf func(format string, args ...any)
	// IdentityKey is the P-256 private key the *offerer* signs the host's
	// challenge with. The host verifies it against the key the signaling
	// service vouched for this session — which is why the offerer mints the
	// key before InitiateMeshSession (its public half is that request's
	// web_crypto_pub_key). Unused by the answerer, which verifies instead.
	IdentityKey *ecdsa.PrivateKey
}

// Session is an answer-side mesh connection. AnswerSDP includes gathered ICE
// candidates; AddICECandidate additionally accepts remote trickle candidates.
// Done closes after transport shutdown; Err records the first failure.
type Session interface {
	AnswerSDP() string
	AddICECandidate(ICECandidate) error
	Authenticated() bool
	Done() <-chan struct{}
	Err() error
	Close() error
	// Send writes one frame to the peer. The answerer's Handler answers
	// requests, but a duplex protocol also needs to push unsolicited frames
	// (LanguageServerService streams state changes this way), and the offerer
	// needs the same capability from its side.
	Send([]byte) error
}

// SessionPinner pins server-vouched public keys directly on an active session.
//
// 【反编译】 SetSessionPin 0x102596850.
type SessionPinner interface {
	SetSessionPin([]string) error
}

// SessionIdentity exposes the key a session authenticated with.
//
// 【反编译】 a refreshed authorized bundle replaces the instance-wide pin
// (ReplaceInstancePin 0x102596d50) and revokes the sessions whose
// authenticated key the bundle no longer contains.
type SessionIdentity interface {
	AuthenticatedKey() string
}

// Answerer is the injection point for native Pion or browser WebRTC adapters.
// Merely importing this type does not enable or advertise a mesh transport.
type Answerer func(context.Context, string, PeerConfig) (Session, error)

// OfferSession is the client side of a mesh connection: it produces the SDP
// offer, applies the peer's answer, and exposes the authenticated channel.
//
// The answerer serves a host; the offerer drives one. Both sides run the same
// channel-bound P-256 authentication — `auth.go` states the payload is
// "independent of which endpoint is the offerer" — so a host and a client
// authenticate each other the same way.
type OfferSession interface {
	// OfferSDP is the SDP offer to hand to the signaling service.
	OfferSDP() string
	// SetAnswer applies the peer's SDP answer.
	SetAnswer(string) error
	// AddICECandidate applies one trickled remote candidate.
	AddICECandidate(ICECandidate) error
	// Ready closes once the channel is open and the peer authenticated.
	Ready() <-chan struct{}
	// SetFrameSink installs the callback for authenticated inbound frames.
	//
	// It belongs on the interface rather than behind a type assertion because
	// a dialer always needs it: Dial returns a wrapped session (so that closing
	// it releases the cloud slot), and a type assertion for an optional method
	// fails on the wrapper — measured as a panic in the first real run.
	SetFrameSink(func([]byte))
	// Authenticated reports whether the peer proved its identity.
	Authenticated() bool
	// Send writes one frame to the peer.
	Send([]byte) error
	// Done closes after transport shutdown; Err records the first failure.
	Done() <-chan struct{}
	Err() error
	Close() error
}

// Offerer is the injection point for a native or browser offerer adapter.
type Offerer func(context.Context, PeerConfig) (OfferSession, error)

var (
	answererMu      sync.RWMutex
	defaultAnswerer Answerer
	offererMu       sync.RWMutex
	defaultOfferer  Offerer
)

// RegisterDefaultOfferer registers the default Offerer implementation.
func RegisterDefaultOfferer(o Offerer) {
	offererMu.Lock()
	defer offererMu.Unlock()
	defaultOfferer = o
}

// DefaultOfferer returns the registered default Offerer, or nil if none is set.
func DefaultOfferer() Offerer {
	offererMu.RLock()
	defer offererMu.RUnlock()
	return defaultOfferer
}

// RegisterDefaultAnswerer registers the default Answerer implementation.
func RegisterDefaultAnswerer(a Answerer) {
	answererMu.Lock()
	defer answererMu.Unlock()
	defaultAnswerer = a
}

// DefaultAnswerer returns the registered default Answerer, or nil if none is set.
func DefaultAnswerer() Answerer {
	answererMu.RLock()
	defer answererMu.RUnlock()
	return defaultAnswerer
}
