//go:build !js && !wasip1 && !wasm

// offer.go — the native rcmesh offerer: the half a *client* needs.
//
// The answerer (peer.go) is what a host runs: it receives an SDP offer,
// gathers an answer, and serves the LanguageServerService over the
// DataChannel. This file is the mirror image, for a client that drives a
// remote host:
//
//	offer, err := NewOffer(ctx, config)   // creates the DataChannel, gathers
//	// send offer.OfferSDP() to the peer through signaling
//	err = offer.SetAnswer(answerSDP)      // apply the peer's answer
//	<-offer.Ready()                       // DataChannel open + authenticated
//	// offer.Send / offer.Receive carry LanguageServerService RPCs
//
// # Evidence
//
// 【一手】 agy 1.5.19, live: InitiateMeshSession answers with a session id, the
// STUN servers, and TURN servers carrying username/credential — so ICE
// configuration comes from the cloud and the client never invents it:
//
//	["b601615d-…", ["stun:stun.l.google.com:19302"],
//	 [{"urls":["stun:74.125.247.128:3478", …]},
//	  {"urls":["turn:74.125.247.128:3478?transport=udp", …],
//	   "username":"CKmAs9gGEgZvj6d1vtIg…"}],
//	 "15000"]
//
// The channel-bound P-256 authentication is symmetric: the reference's own
// signature covers SHA-256 over LP(nonce) || LP(LP(min)||LP(max)) of the two
// DTLS fingerprints, and `rcmesh/auth.go` says so explicitly — the payload is
// "independent of which endpoint is the offerer".
package rcmeshpion

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/justwasm/pigasus/rcmesh"
	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v4"
)

// OfferPeer is the client side of one mesh session.
type OfferPeer struct {
	pc        *webrtc.PeerConnection
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	ready     chan struct{}
	once      sync.Once
	mu        sync.Mutex
	err       error
	channel   *webrtc.DataChannel
	offer     string
	identity  *ecdsa.PrivateKey
	responder *rcmesh.Responder
	localFP   string
	remoteFP  string
	config    rcmesh.PeerConfig
	sendMu    sync.Mutex
	authed    bool
	opened    bool
}

var _ rcmesh.OfferSession = (*OfferPeer)(nil)

func init() {
	rcmesh.RegisterDefaultOfferer(NewOffer)
}

// NewOffer builds the client half of a mesh session.
//
// It creates the DataChannel (the reference's is ordered and reliable — the
// answerer rejects anything else), gathers ICE candidates, and returns the SDP
// offer to hand to the signaling service. It does not contact signaling, mint
// a session, or enable a feature flag.
func NewOffer(ctx context.Context, config rcmesh.PeerConfig) (rcmesh.OfferSession, error) {
	if ctx == nil {
		return nil, errors.New("rcmeshpion: context is required")
	}
	if config.GatherTimeout <= 0 {
		config.GatherTimeout = 15 * time.Second
	}
	if config.AuthTimeout <= 0 {
		config.AuthTimeout = 15 * time.Second
	}
	if config.SendTimeout <= 0 {
		config.SendTimeout = 5 * time.Second
	}
	servers := make([]webrtc.ICEServer, 0, len(config.ICEServers))
	for _, server := range config.ICEServers {
		servers = append(servers, webrtc.ICEServer{
			URLs:       append([]string(nil), server.URLs...),
			Username:   server.Username,
			Credential: server.Credential,
		})
	}
	// Data channels only: the answerer overrides the default media codecs the
	// same way, and bounds the SCTP message size before JSON decoding.
	settings := webrtc.SettingEngine{}
	settings.SetSCTPMaxMessageSize(rcmesh.MaxFrameBytes)
	api := webrtc.NewAPI(webrtc.WithMediaEngine(&webrtc.MediaEngine{}),
		webrtc.WithInterceptorRegistry(&interceptor.Registry{}), webrtc.WithSettingEngine(settings))
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: servers})
	if err != nil {
		return nil, err
	}

	peerCtx, cancel := context.WithCancel(ctx)
	p := &OfferPeer{
		pc:       pc,
		ctx:      peerCtx,
		cancel:   cancel,
		done:     make(chan struct{}),
		ready:    make(chan struct{}),
		config:   config,
		identity: config.IdentityKey,
	}

	// Ordered + reliable is what the answerer accepts; anything else is closed.
	ordered := true
	dc, err := pc.CreateDataChannel("rpc", &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		cancel()
		_ = pc.Close()
		return nil, fmt.Errorf("rcmeshpion: create data channel: %w", err)
	}
	p.channel = dc

	if config.OnLocalCandidate != nil {
		pc.OnICECandidate(func(c *webrtc.ICECandidate) {
			if c == nil {
				return
			}
			init := c.ToJSON()
			config.OnLocalCandidate(rcmesh.ICECandidate{
				Candidate:        init.Candidate,
				SDPMid:           init.SDPMid,
				SDPMLineIndex:    init.SDPMLineIndex,
				UsernameFragment: init.UsernameFragment,
			})
		})
	}
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		p.logf("mesh: peer state %s (client side)", state)
		if peerCtx.Err() == nil && (state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed) {
			p.fail(fmt.Errorf("rcmeshpion: peer %s", state))
		}
	})
	// ICE-pair progress is what separates "the answer never arrived" from
	// "the answer arrived and the path does not work". The host side already
	// logged this; the client half did not, so `-debug` went silent for the
	// whole 20-25 s handshake — the only stretch where a failure is hard to
	// read. These two callbacks are the client's equivalent.
	pc.OnICEGatheringStateChange(func(state webrtc.ICEGatheringState) {
		p.logf("mesh: ICE gathering %s (client side)", state)
	})
	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		p.logf("mesh: ICE connection %s (client side)", state)
	})

	// The offer carries our own DTLS fingerprint; the answerer authenticates
	// against it, so it must be gathered before the offer leaves.
	gatherDone := webrtc.GatheringCompletePromise(pc)
	offerSDP, err := pc.CreateOffer(nil)
	if err != nil {
		p.fail(err)
		<-p.done
		return nil, err
	}
	if err := pc.SetLocalDescription(offerSDP); err != nil {
		p.fail(err)
		<-p.done
		return nil, err
	}
	select {
	case <-gatherDone:
	case <-time.After(config.GatherTimeout):
		err := errors.New("rcmeshpion: ICE gathering timed out")
		p.fail(err)
		<-p.done
		return nil, err
	}
	p.offer = pc.LocalDescription().SDP

	dc.OnOpen(func() {
		// Nothing to send: the host opens the handshake with its challenge.
		// The client answers from message().
		p.mu.Lock()
		p.opened = true
		p.mu.Unlock()
	})
	dc.OnError(p.fail)
	dc.OnClose(func() {
		if p.ctx.Err() == nil {
			p.fail(errors.New("rcmeshpion: data channel closed"))
		}
	})
	dc.OnMessage(p.message)

	return p, nil
}

// SetFrameSink installs the callback for authenticated inbound frames.
//
// It exists because the dialer builds the peer itself (it needs the session's
// ICE servers and the answer), so the sink cannot be fixed at construction.
// logf is the client half's single logging seam. config.Logf may be nil, which
// is the normal case for a library user, so every call site goes through here
// rather than repeating the nil check.
func (p *OfferPeer) logf(format string, args ...any) {
	if p.config.Logf != nil {
		p.config.Logf(format, args...)
	}
}

func (p *OfferPeer) SetFrameSink(sink func([]byte)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.config.OnFrame = sink
}

// SetAuthorizedKeys supplies the peer's keys once signaling delivers them.
//
// The offer is built before the cloud's authorized-key bundle arrives, so the
// dialer calls this as soon as it has them. If the answer has already been
// applied, the handshake is rebuilt here; otherwise SetAnswer will build it
// with these keys in place.
func (p *OfferPeer) SetAuthorizedKeys(keys []string) error {
	if len(keys) == 0 {
		return rcmesh.ErrAuthentication
	}
	p.mu.Lock()
	p.config.AuthorizedKeys = append([]string(nil), keys...)
	localFP, remoteFP := p.localFP, p.remoteFP
	p.mu.Unlock()
	if localFP == "" || remoteFP == "" {
		return nil // SetAnswer will build it
	}
	return p.buildHandshake(localFP, remoteFP)
}

// OfferSDP returns the SDP offer to send to the peer.
func (p *OfferPeer) OfferSDP() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.offer
}

// SetAnswer applies the peer's SDP answer.
func (p *OfferPeer) SetAnswer(answerSDP string) error {
	if p.ctx.Err() != nil {
		return p.Err()
	}
	if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer, SDP: answerSDP,
	}); err != nil {
		p.fail(err)
		return err
	}

	// The channel binding needs both fingerprints, and the peer's only
	// arrives with the answer. Building it here — not in NewOffer — is what
	// makes the payload match the answerer's.
	localFP, err := rcmesh.FingerprintFromSDP(p.offer)
	if err != nil {
		p.fail(err)
		return err
	}
	remoteFP, err := rcmesh.FingerprintFromSDP(answerSDP)
	if err != nil {
		p.fail(err)
		return err
	}
	if err := p.buildHandshake(localFP, remoteFP); err != nil {
		p.logf("mesh: handshake not ready after answer: %v (client side)", err)
		p.fail(err)
		return err
	}
	p.logf("mesh: answer applied, fingerprints bound (client side)")
	return nil
}

// buildHandshake prepares both halves of the authentication once the peer's
// answer (and therefore its fingerprint) is known.
//
// The host is the *verifier*: it sends a challenge and checks the signature.
// The client is the *responder*: it signs the challenge with its identity key.
// `rcmesh.Authenticator` is the verifier half and `rcmesh.Responder` the
// responder half, so this side keeps a Responder and needs no Authenticator.
func (p *OfferPeer) buildHandshake(localFP, remoteFP string) error {
	p.mu.Lock()
	p.localFP, p.remoteFP = localFP, remoteFP
	p.mu.Unlock()
	if len(p.config.AuthorizedKeys) == 0 {
		return rcmesh.ErrAuthentication
	}
	if p.identity == nil {
		return fmt.Errorf("%w: no identity key", rcmesh.ErrAuthentication)
	}
	responder, err := rcmesh.NewResponder(p.identity, localFP, remoteFP)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.responder = responder
	p.mu.Unlock()
	return nil
}

// AddICECandidate applies one trickled remote candidate.
func (p *OfferPeer) AddICECandidate(c rcmesh.ICECandidate) error {
	if p.ctx.Err() != nil {
		return p.Err()
	}
	return p.pc.AddICECandidate(webrtc.ICECandidateInit{
		Candidate:        c.Candidate,
		SDPMid:           c.SDPMid,
		SDPMLineIndex:    c.SDPMLineIndex,
		UsernameFragment: c.UsernameFragment,
	})
}

// Ready closes once the channel is open and the peer has authenticated.
func (p *OfferPeer) Ready() <-chan struct{} { return p.ready }

// Authenticated reports whether the peer proved its identity.
func (p *OfferPeer) Authenticated() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.authed
}

// Done closes after transport shutdown.
func (p *OfferPeer) Done() <-chan struct{} { return p.done }

// Err records the first failure.
func (p *OfferPeer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// Close tears the session down. It is safe to call more than once.
func (p *OfferPeer) Close() error {
	p.cancel()
	p.once.Do(func() { close(p.done) })
	return p.pc.Close()
}

// Send writes one frame to the peer.
func (p *OfferPeer) Send(frame []byte) error { return p.send(frame) }

// SendText is Send for a string frame, which is what the LS RPCs are.
func (p *OfferPeer) SendText(frame string) error { return p.send([]byte(frame)) }

func (p *OfferPeer) send(frame []byte) error {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	if p.channel == nil {
		return errors.New("rcmeshpion: no data channel")
	}
	return p.channel.Send(frame)
}

// message routes one inbound frame: the auth handshake first, then payload.
func (p *OfferPeer) message(message webrtc.DataChannelMessage) {
	if p.ctx.Err() != nil || len(message.Data) > rcmesh.MaxFrameBytes {
		return
	}
	if !p.Authenticated() {
		var msg rcmesh.AuthMessage
		if err := json.Unmarshal(message.Data, &msg); err != nil {
			p.fail(err)
			return
		}
		switch msg.Type {
		case "challenge":
			p.mu.Lock()
			responder := p.responder
			p.mu.Unlock()
			if responder == nil {
				p.fail(rcmesh.ErrAuthentication)
				return
			}
			answer, err := responder.Respond(msg)
			if err != nil {
				p.fail(err)
				return
			}
			frame, err := json.Marshal(answer)
			if err != nil {
				p.fail(err)
				return
			}
			if err := p.send(frame); err != nil {
				p.fail(err)
			}
			return
		case "success":
			// The host accepted our signature: the channel is authenticated.
			p.mu.Lock()
			p.authed = true
			p.mu.Unlock()
			close(p.ready)
			return
		case "error":
			p.fail(fmt.Errorf("%w: %s", rcmesh.ErrAuthentication, msg.Error))
			return
		}
		return
	}
	if p.config.OnFrame != nil {
		p.config.OnFrame(append([]byte(nil), message.Data...))
	}
}

func (p *OfferPeer) fail(err error) {
	p.mu.Lock()
	if p.err == nil {
		p.err = err
	}
	first := p.err == err
	p.mu.Unlock()
	if first {
		p.cancel()
		go p.Close()
	}
}
