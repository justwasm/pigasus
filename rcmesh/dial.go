package rcmesh

// dial.go — the client side of a mesh session: from "here is a target" to an
// authenticated DataChannel.
//
// The answerer's loop (`manager.go`) polls signaling for inbound offers. This
// is its mirror: mint a session, send the offer, poll for the answer and any
// trickled candidates, and hand back a ready OfferSession.
//
// # Evidence
//
// 【一手】 agy 1.5.19, live, in this order:
//
//	InitiateMeshSession [target, client, pubkeyPEM]
//	  → ["<session>", ["stun:…"], ["{\"urls\":[\"turn:…\"],\"username\":…}"], "15000"]
//
//	SendSignalingMessage {sessionId, messageId:"offer-<n>", payload:"<SDP>",
//	                      senderId:<client>, recipientId:<target>, payloadType:"offer"}
//
//	PollSignalingMessages [afterTimestamp, instanceID, sessionID, includeAuthorizedKeys]
//	  → [[{sessionId, payload, createdAt}], {authorizedKeyBundle:{delivered}}]
//	  payloadType "answer"/"sdp_answer" for the SDP, "candidate"/"ice_candidate"
//	  for trickle. `afterTimestamp` is field 1 — polling by *instance* answers
//	  403 for a web session, polling by session answers 200.
//
// The sender/recipient pair carries the routing; the payload is the bare SDP or
// candidate JSON, never an envelope.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// MeshOpener mints a mesh session for a target instance.
//
// It returns the session id, the ICE servers to gather against, and how long
// signaling will be honoured — everything the dialer needs and nothing about
// how the cloud computed it.
type MeshOpener func(ctx context.Context, targetInstanceID, pubKeyPEM string) (MeshSession, error)

// MeshSession is what MeshOpener hands the dialer.
type MeshSession struct {
	SessionID string
	// ICEServers are the STUN/TURN servers the cloud returned, already in the
	// shape PeerConfig takes. TURN entries carry their username/credential.
	ICEServers []ICEServer
	// SignalingTimeout bounds how long the answer is waited for.
	SignalingTimeout time.Duration
	// ClientID is the instance that minted the session. A dialer that tried
	// several candidate ids must use the one that won, or the peer will see
	// the offer addressed from an instance the session was not minted for.
	ClientID string
}

// DialConfig is everything a dial needs.
type DialConfig struct {
	// ClientInstanceID is this client's own registered instance. The cloud
	// ties the session to it, and the peer verifies against its key.
	ClientInstanceID string
	// TargetInstanceID is the host to drive.
	TargetInstanceID string
	// Opener mints the session (InitiateMeshSession).
	Opener MeshOpener
	// Signaler carries the offer/answer/candidates. It must be authenticated
	// the same way Opener was.
	Signaler Signaler
	// Offer builds the peer. Defaults to the registered Offerer.
	Offer Offerer
	// Peer carries the identity key and any overrides. ICEServers and
	// AuthorizedKeys are filled from the session and the signaling bundle.
	Peer PeerConfig
	// Release frees a session that was minted but never authenticated. It is
	// called on every failure after Opener succeeds, and is what stops a
	// failed dial from occupying the target's one mesh slot forever.
	//
	// The cloud only permits one mesh session per target at a time, and a
	// session that is minted but never negotiated keeps that slot — measured:
	// repeated failed probes left twelve stale AuthorizedDevice pairs on one
	// target and every later InitiateMeshSession answered FAILED_PRECONDITION
	// ("Precondition check failed"). Only a revoke released them.
	//
	// The package stays cloud-agnostic by taking this as a callback: the
	// caller knows how its backend releases a session.
	Release func(ctx context.Context, sessionID string) error
}

// Dial runs the whole client handshake and returns an authenticated session.
//
// Every wait is bounded by the session's own signaling timeout, so a host that
// never answers fails the dial instead of hanging it.
func Dial(ctx context.Context, cfg DialConfig) (OfferSession, error) {
	if cfg.ClientInstanceID == "" || cfg.TargetInstanceID == "" {
		return nil, errors.New("rcmesh: dial needs both instance ids")
	}
	if cfg.Opener == nil || cfg.Signaler == nil {
		return nil, errors.New("rcmesh: dial needs an opener and a signaler")
	}
	if cfg.Offer == nil {
		cfg.Offer = DefaultOfferer()
	}
	if cfg.Offer == nil {
		return nil, errors.New("rcmesh: no offerer registered")
	}
	if cfg.Peer.IdentityKey == nil {
		return nil, errors.New("rcmesh: dial needs an identity key")
	}

	// The public half of the identity key is what InitiateMeshSession binds the
	// session to; the host verifies our challenge signature against it.
	pubPEM := publicKeyPEM(&cfg.Peer.IdentityKey.PublicKey)
	if pubPEM == "" {
		return nil, errors.New("rcmesh: cannot encode the identity key")
	}
	sess, err := cfg.Opener(ctx, cfg.TargetInstanceID, pubPEM)
	if err != nil {
		return nil, err
	}
	if sess.SessionID == "" {
		return nil, errors.New("rcmesh: opener returned no session id")
	}
	if sess.ClientID != "" {
		cfg.ClientInstanceID = sess.ClientID
	}
	timeout := sess.SignalingTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	// Signaling is bounded; the session it produces is not.
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	peerCfg := cfg.Peer
	peerCfg.SessionID = sess.SessionID
	if len(peerCfg.ICEServers) == 0 {
		peerCfg.ICEServers = sess.ICEServers
	}

	// The offer is built before the peer's key is known, so AuthorizedKeys is
	// filled from the polling bundle below; the handshake is built once both
	// fingerprints exist.
	//
	// The peer gets a context of its own, derived from the caller's rather than
	// from dialCtx. Measured: every frame the host sent *after* authentication
	// was silently dropped, because Dial's deferred cancel fired the moment it
	// returned and the offerer's read loop checks its context on every message.
	// A session must outlive the handshake that established it; closing it
	// still works, because the caller's context is the parent.
	peerCtx, stopPeer := context.WithCancel(ctx)
	peer, err := cfg.Offer(peerCtx, peerCfg)
	if err != nil {
		stopPeer()
		// The session is already minted at this point, so it must be released
		// even though there is no peer to close.
		release(cfg, ctx, sess.SessionID)
		return nil, err
	}
	closeOnErr := func(err error) (OfferSession, error) {
		stopPeer()
		_ = peer.Close()
		release(cfg, ctx, sess.SessionID)
		return nil, err
	}

	offerPayload, err := json.Marshal(SessionDescription{Type: "offer", SDP: peer.OfferSDP()})
	if err != nil {
		return closeOnErr(err)
	}
	if err := cfg.Signaler.Send(dialCtx, SendRequest{
		SessionID:   sess.SessionID,
		Payload:     string(offerPayload),
		MessageID:   fmt.Sprintf("offer-%d", time.Now().UnixNano()),
		SenderID:    cfg.ClientInstanceID,
		RecipientID: cfg.TargetInstanceID,
		PayloadType: "offer",
	}); err != nil {
		return closeOnErr(fmt.Errorf("rcmesh: send offer: %w", err))
	}

	// Candidates gathered before the answer are held and sent once it lands,
	// which is the same ordering the answerer uses.
	var pending []ICECandidate
	var answerSeen bool

	if err := waitForAnswer(dialCtx, cfg, sess.SessionID, peer, &pending, &answerSeen); err != nil {
		return closeOnErr(err)
	}

	select {
	case <-peer.Ready():
		// The dial is done, but the slot is not: the session holds it until it
		// is closed. Closing therefore has to release it as well, or a caller
		// that abandons an authenticated session (an RPC that timed out, a
		// user who picked another host) blocks every later dial with
		// "Precondition check failed".
		return &releasingSession{OfferSession: peer, release: func() { release(cfg, ctx, sess.SessionID) }}, nil
	case <-dialCtx.Done():
		// A peer that is still gathering when the budget runs out has no error
		// of its own, so the message must not claim one: "%w" of nil renders as
		// "%!w(<nil>)" and hides which side stalled.
		if err := peer.Err(); err != nil {
			return closeOnErr(fmt.Errorf("rcmesh: authentication timed out: %w", err))
		}
		return closeOnErr(fmt.Errorf("rcmesh: authentication timed out after %s (channel open=%v)", timeout, peer.Authenticated()))
	case <-peer.Done():
		if err := peer.Err(); err != nil {
			return closeOnErr(err)
		}
		return closeOnErr(errors.New("rcmesh: peer closed before authenticating"))
	}
}

// releasingSession releases the cloud-side slot when the caller closes the
// session.
//
// Without it the slot outlives the session: an authenticated dial that the
// caller then abandons keeps the target reserved, and the next
// InitiateMeshSession answers FAILED_PRECONDITION. Measured: a subscription
// whose RPC timed out left the pair in place, and an immediate retry with no
// external revoke failed.
type releasingSession struct {
	OfferSession
	release func()
	once    sync.Once
}

func (s *releasingSession) Close() error {
	err := s.OfferSession.Close()
	s.once.Do(s.release)
	return err
}

// release frees a minted session that never authenticated, so a failed dial
// does not keep the target's one mesh slot.
//
// A failed release must not mask the real failure: the dial error is what the
// caller needs, so this is best effort and the error is dropped. The cloud also
// expires the session on its own eventually.
//
// The context is detached from cancellation because a cancelled dial — the
// common case for a timeout — would otherwise cancel the release too.
func release(cfg DialConfig, ctx context.Context, sessionID string) {
	if cfg.Release == nil || sessionID == "" {
		return
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = cfg.Release(releaseCtx, sessionID)
}

// Poll retry policy for the answer wait. A long-poll that expires with nothing
// new is already a nil response, not an error; these cover real transport
// failures, which are transient and worth retrying inside the dial's deadline.
const (
	maxConsecutivePollErrors = 5
	pollRetryDelay           = 200 * time.Millisecond
)

// waitForAnswer polls signaling until the answer arrives, feeding candidates to
// the peer and forwarding our own gathered candidates.
func waitForAnswer(ctx context.Context, cfg DialConfig, sessionID string, peer OfferSession, pending *[]ICECandidate, answerSeen *bool) error {
	cursor := ""
	var pollErrors int
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("rcmesh: no answer: %w", err)
		}
		resp, err := cfg.Signaler.Poll(ctx, PollRequest{
			SessionID:             sessionID,
			AfterTimestamp:        cursor,
			IncludeAuthorizedKeys: true,
		})
		if err != nil {
			// A transient poll failure is not a failed dial. The cloud
			// long-polls over the same network as the ICE path, and a single
			// "context deadline exceeded" here used to abort a handshake that
			// would have completed on the next poll — measured: about one dial
			// in five died this way while the host was answering fine.
			//
			// The manager's own loop treats a failed poll the same way. The
			// dial's deadline is what bounds this, not the error count.
			if ctx.Err() != nil {
				return fmt.Errorf("rcmesh: no answer: %w", ctx.Err())
			}
			pollErrors++
			if pollErrors > maxConsecutivePollErrors {
				return fmt.Errorf("rcmesh: poll: %w", err)
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("rcmesh: no answer: %w", ctx.Err())
			case <-time.After(pollRetryDelay):
			}
			continue
		}
		pollErrors = 0
		if bundle := resp.AuthorizedKeyBundle; bundle != nil && len(bundle.WebCryptoPubKeys) > 0 {
			// The peer's keys come from here — never from the offer or the
			// DataChannel. The offerer rebuilds its handshake with them.
			if setter, ok := peer.(interface{ SetAuthorizedKeys([]string) error }); ok {
				if err := setter.SetAuthorizedKeys(bundle.WebCryptoPubKeys); err != nil {
					return err
				}
			}
		}
		for _, detail := range resp.Messages {
			var signal SignalingEnvelope
			if err := json.Unmarshal([]byte(detail.Payload), &signal); err != nil {
				continue
			}
			if signal.SenderID != "" && signal.SenderID == cfg.ClientInstanceID {
				continue // self-echo
			}
			if signal.RecipientID != "" && signal.RecipientID != cfg.ClientInstanceID {
				continue // addressed elsewhere
			}
			if detail.CreatedAt > cursor {
				cursor = detail.CreatedAt
			}
			// The cloud pushes the authorized keys as a *message*, not only in
			// the response's bundle: measured on the tunnel host, the first two
			// messages of every new session are authorized_key and ice_config,
			// and AuthorizedKeyBundle stays nil. A dialer that read only the
			// bundle therefore had no keys, so SetAnswer failed with
			// "authentication failed" before the channel was even up.
			if strings.EqualFold(signal.PayloadType, "authorized_key") {
				keys, err := parseAuthorizedKeyPayload(signal.Payload)
				if err != nil || len(keys) == 0 {
					continue
				}
				if setter, ok := peer.(interface{ SetAuthorizedKeys([]string) error }); ok {
					if err := setter.SetAuthorizedKeys(keys); err != nil {
						return err
					}
				}
				continue
			}
			switch {
			case isAnswer(signal.PayloadType):
				var answer SessionDescription
				if err := json.Unmarshal(signal.Payload, &answer); err != nil || answer.SDP == "" {
					continue
				}
				if answer.Type == "" {
					answer.Type = "answer"
				}
				if err := peer.SetAnswer(answer.SDP); err != nil {
					return fmt.Errorf("rcmesh: apply answer: %w", err)
				}
				*answerSeen = true
				// Flush the candidates that were gathered before the answer.
				for _, c := range *pending {
					_ = cfg.Signaler.Send(ctx, SendRequest{
						SessionID:   sessionID,
						Payload:     marshalOrEmpty(c),
						MessageID:   fmt.Sprintf("cand-%d", time.Now().UnixNano()),
						SenderID:    cfg.ClientInstanceID,
						RecipientID: cfg.TargetInstanceID,
						PayloadType: "candidate",
					})
				}
				*pending = nil
			case isCandidate(signal.PayloadType):
				var c ICECandidate
				if err := json.Unmarshal(signal.Payload, &c); err != nil {
					continue
				}
				if *answerSeen {
					_ = peer.AddICECandidate(c)
				} else {
					*pending = append(*pending, c)
				}
			}
		}
		if *answerSeen {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("rcmesh: no answer: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// marshalOrEmpty is the candidate payload; an unencodable candidate is sent
// as an empty payload, which the peer ignores (the reference drops an
// unparseable ingress message and keeps the session).
func marshalOrEmpty(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func isAnswer(t string) bool {
	switch strings.ToLower(t) {
	case "answer", "sdp_answer":
		return true
	}
	return false
}

func isCandidate(t string) bool {
	switch strings.ToLower(t) {
	case "candidate", "ice_candidate":
		return true
	}
	return false
}
