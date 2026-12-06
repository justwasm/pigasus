package rcmesh

// manager_survival_test.go — the manager serves on through messages it cannot use.
//
// Both rules were `return`s before, and both were measured killing a daemon's
// mesh answering outright: the tunnel stayed up, the instance stayed listed
// CONNECTED, and every later dial timed out with "no answer". A test that only
// asserts "an error came back" would not catch it, so these assert that the loop
// is still polling.

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"
)

// scriptedSignaler answers the first poll with the given messages and then
// nothing, counting how many times it was asked.
type scriptedSignaler struct {
	once  atomic.Bool
	first []SignalingMessageDetails
	polls atomic.Int32
}

func (s *scriptedSignaler) Poll(context.Context, PollRequest) (PollResponse, error) {
	s.polls.Add(1)
	if s.once.CompareAndSwap(false, true) {
		return PollResponse{Messages: s.first}, nil
	}
	return PollResponse{}, nil
}

func (s *scriptedSignaler) Send(context.Context, SendRequest) error { return nil }

func envelope(t *testing.T, payloadType, sender, recipient, session string) SignalingMessageDetails {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"payloadType": payloadType,
		"senderId":    sender,
		"recipientId": recipient,
		"sessionId":   session,
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return SignalingMessageDetails{SessionID: session, Payload: string(body), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
}

// runFor runs the manager for a while and fails if it stops before then.
func runFor(t *testing.T, mgr *Manager, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- mgr.Run(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("manager stopped early (the loop must survive) : %v", err)
	case <-time.After(d):
		cancel()
		<-done
	}
}

// recordingAnswerer counts how many sessions the manager tried to answer.
type recordingAnswerer struct{ calls atomic.Int32 }

func (r *recordingAnswerer) answer(context.Context, string, PeerConfig) (Session, error) {
	r.calls.Add(1)
	return nil, nil
}

func TestManagerDropsMessageForAnotherInstanceAndKeepsPolling(t *testing.T) {
	answerer := &recordingAnswerer{}
	signaler := &scriptedSignaler{
		first: []SignalingMessageDetails{
			// Addressed to a different instance: somebody else's.
			envelope(t, "offer", "peer", "another-instance", "sess-other"),
		},
	}
	mgr := &Manager{
		InstanceID:       "this-host",
		Signaler:         signaler,
		PollInterval:     5 * time.Millisecond,
		IdlePollInterval: 5 * time.Millisecond,
		Answer:           answerer.answer,
	}
	runFor(t, mgr, 120*time.Millisecond)
	if got := signaler.polls.Load(); got < 3 {
		t.Fatalf("polls = %d, want the loop to keep going past the misdirected message", got)
	}
}

func TestManagerDropsOfferWithoutKeysAndKeepsPolling(t *testing.T) {
	answerer := &recordingAnswerer{}
	signaler := &scriptedSignaler{
		first: []SignalingMessageDetails{
			// An offer whose session's authorized_key never arrived: this
			// session cannot be authenticated, so it is dropped.
			envelope(t, "offer", "peer", "this-host", "sess-unkeyed"),
		},
	}
	mgr := &Manager{
		InstanceID:       "this-host",
		Signaler:         signaler,
		PollInterval:     5 * time.Millisecond,
		IdlePollInterval: 5 * time.Millisecond,
		Answer:           answerer.answer,
	}
	runFor(t, mgr, 120*time.Millisecond)
	if got := signaler.polls.Load(); got < 3 {
		t.Fatalf("polls = %d, want the loop to keep going past the unkeyed offer", got)
	}
	if answerer.calls.Load() != 0 {
		t.Error("an unkeyed offer must not be answered")
	}
}
