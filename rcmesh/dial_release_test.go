package rcmesh

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// stubSession is the offerer the dialer builds; it never becomes ready, which
// is the failure this test cares about.
type stubSession struct {
	closed bool
}

func (s *stubSession) OfferSDP() string                   { return "v=0\r\no=- 0 0 IN IP4 127.0.0.1\r\n" }
func (s *stubSession) SetAnswer(string) error             { return nil }
func (s *stubSession) AddICECandidate(ICECandidate) error { return nil }
func (s *stubSession) Ready() <-chan struct{}             { return make(chan struct{}) }
func (s *stubSession) Authenticated() bool                { return false }
func (s *stubSession) Done() <-chan struct{}              { return make(chan struct{}) }
func (s *stubSession) Err() error                         { return nil }
func (s *stubSession) Send([]byte) error                  { return nil }
func (s *stubSession) Close() error                       { s.closed = true; return nil }
func (s *stubSession) SetFrameSink(func([]byte))          {}

// TestDialReleasesTheSessionOnFailure pins the fix for a leaked cloud slot.
//
// The cloud grants one mesh session per target. A dial that mints a session and
// then fails — a host that never answers, an unparseable answer, a peer that
// dies — used to leave that session in place, so every later dial answered
// FAILED_PRECONDITION ("Precondition check failed") with nothing in the error to
// explain it. Measured live: twelve stale AuthorizedDevice pairs accumulated
// across a handful of probes.
func TestDialReleasesTheSessionOnFailure(t *testing.T) {
	var released []string
	cfg := DialConfig{
		ClientInstanceID: "client",
		TargetInstanceID: "target",
		Opener: func(context.Context, string, string) (MeshSession, error) {
			return MeshSession{SessionID: "session-1", SignalingTimeout: 150 * time.Millisecond}, nil
		},
		Signaler: noAnswerSignaler{},
		Offer: func(context.Context, PeerConfig) (OfferSession, error) {
			return &stubSession{}, nil
		},
		Peer: PeerConfig{IdentityKey: testIdentityKey(t)},
		Release: func(ctx context.Context, sessionID string) error {
			if ctx.Err() != nil {
				t.Errorf("release context was already cancelled: %v", ctx.Err())
			}
			released = append(released, sessionID)
			return nil
		},
	}

	if _, err := Dial(context.Background(), cfg); err == nil {
		t.Fatal("expected the dial to fail")
	}
	if len(released) != 1 || released[0] != "session-1" {
		t.Fatalf("released = %v, want [session-1]", released)
	}
}

// TestDialDoesNotReleaseOnSuccess keeps the release from firing when it must
// not: revoking the pair of a live session would drop the channel it just built.
func TestDialDoesNotReleaseOnSuccess(t *testing.T) {
	released := 0
	peer := &readySession{}
	cfg := DialConfig{
		ClientInstanceID: "client",
		TargetInstanceID: "target",
		Opener: func(context.Context, string, string) (MeshSession, error) {
			return MeshSession{SessionID: "session-2", SignalingTimeout: 2 * time.Second}, nil
		},
		Signaler: &answeringSignaler{},
		Offer: func(context.Context, PeerConfig) (OfferSession, error) {
			return peer, nil
		},
		Peer:    PeerConfig{IdentityKey: testIdentityKey(t)},
		Release: func(context.Context, string) error { released++; return nil },
	}

	if _, err := Dial(context.Background(), cfg); err != nil {
		t.Fatalf("dial: %v", err)
	}
	if released != 0 {
		t.Fatalf("released %d times on a successful dial, want 0", released)
	}
}

// readySession becomes ready immediately and accepts the answer.
type readySession struct{ stubSession }

func (s *readySession) Ready() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// noAnswerSignaler never delivers anything: the answer wait times out.
type noAnswerSignaler struct{}

func (noAnswerSignaler) Poll(context.Context, PollRequest) (PollResponse, error) {
	return PollResponse{}, nil
}
func (noAnswerSignaler) Send(context.Context, SendRequest) error { return nil }

// answeringSignaler delivers one answer, so the wait completes.
type answeringSignaler struct{ sent bool }

func (s *answeringSignaler) Poll(context.Context, PollRequest) (PollResponse, error) {
	if s.sent {
		return PollResponse{}, nil
	}
	s.sent = true
	payload, _ := json.Marshal(SessionDescription{Type: "answer", SDP: "v=0\r\n"})
	envelope, _ := json.Marshal(SignalingEnvelope{PayloadType: "answer", Payload: payload, SenderID: "target"})
	return PollResponse{Messages: []SignalingMessageDetails{{
		SessionID: "session-2",
		Payload:   string(envelope),
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}}}, nil
}
func (s *answeringSignaler) Send(context.Context, SendRequest) error { return nil }

func testIdentityKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// TestClosingAnAuthenticatedSessionReleasesIt pins the second half of the leak:
// a dial can succeed and the caller still abandon it. That session holds the
// target's slot until closed, so Close has to release it.
//
// Measured live: a subscription whose RPC timed out left the pair in place, and
// an immediate retry with no external revoke answered
// "Precondition check failed".
func TestClosingAnAuthenticatedSessionReleasesIt(t *testing.T) {
	released := 0
	peer := &readySession{}
	cfg := DialConfig{
		ClientInstanceID: "client",
		TargetInstanceID: "target",
		Opener: func(context.Context, string, string) (MeshSession, error) {
			return MeshSession{SessionID: "session-3", SignalingTimeout: 2 * time.Second}, nil
		},
		Signaler: &answeringSignaler{},
		Offer: func(context.Context, PeerConfig) (OfferSession, error) {
			return peer, nil
		},
		Peer:    PeerConfig{IdentityKey: testIdentityKey(t)},
		Release: func(context.Context, string) error { released++; return nil },
	}

	session, err := Dial(context.Background(), cfg)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if released != 0 {
		t.Fatalf("released %d times before Close, want 0", released)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if released != 1 {
		t.Fatalf("released %d times after Close, want 1", released)
	}
	// Close is not idempotent-safe to double-release: a second close must not
	// revoke a pair that a newer session may already own.
	_ = session.Close()
	if released != 1 {
		t.Fatalf("released %d times after a second Close, want 1", released)
	}
}

// TestWaitForAnswerSurvivesATransientPollError pins the retry: one failed poll
// used to abort a handshake that the next poll would have completed. Measured
// live at roughly one dial in five.
func TestWaitForAnswerSurvivesATransientPollError(t *testing.T) {
	signaler := &flakySignaler{failures: 2}
	peer := &readySession{}
	cfg := DialConfig{ClientInstanceID: "client", TargetInstanceID: "target", Signaler: signaler}

	var pending []ICECandidate
	var answerSeen bool
	err := waitForAnswer(context.Background(), cfg, "session-4", peer, &pending, &answerSeen)
	if err != nil {
		t.Fatalf("waitForAnswer: %v", err)
	}
	if !answerSeen {
		t.Fatal("the answer was never applied")
	}
	if signaler.polls < 3 {
		t.Fatalf("polls = %d, want the failed ones retried", signaler.polls)
	}
}

// flakySignaler fails the first N polls, then answers.
type flakySignaler struct {
	failures int
	polls    int
}

func (s *flakySignaler) Poll(context.Context, PollRequest) (PollResponse, error) {
	s.polls++
	if s.polls <= s.failures {
		return PollResponse{}, errors.New("context deadline exceeded")
	}
	payload, _ := json.Marshal(SessionDescription{Type: "answer", SDP: "v=0\r\n"})
	envelope, _ := json.Marshal(SignalingEnvelope{PayloadType: "answer", Payload: payload, SenderID: "target"})
	return PollResponse{Messages: []SignalingMessageDetails{{
		SessionID: "session-4",
		Payload:   string(envelope),
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}}}, nil
}

func (s *flakySignaler) Send(context.Context, SendRequest) error { return nil }
