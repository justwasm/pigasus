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
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// scriptedSignaler serves the initial messages and cancels on the third poll.
type scriptedSignaler struct {
	first  []SignalingMessageDetails
	polls  int
	cancel context.CancelFunc
}

// Poll returns the scripted messages once and signals that the loop survived.
func (s *scriptedSignaler) Poll(ctx context.Context, _ PollRequest) (PollResponse, error) {
	s.polls++
	switch s.polls {
	case 1:
		return PollResponse{Messages: s.first}, nil
	case 3:
		s.cancel()
		return PollResponse{}, ctx.Err()
	default:
		return PollResponse{}, nil
	}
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

// requireContinuedPolling checks that the manager stays alive after the first response.
func requireContinuedPolling(t *testing.T, mgr *Manager, signaler *scriptedSignaler) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	signaler.cancel = cancel
	if err := mgr.Run(ctx); !errors.Is(err, context.Canceled) || signaler.polls != 3 {
		t.Fatalf("manager returned %v after %d polls, want cancellation at poll 3", err, signaler.polls)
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
	requireContinuedPolling(t, mgr, signaler)
	if answerer.calls.Load() != 0 {
		t.Error("an offer addressed to another instance must not be answered")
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
	requireContinuedPolling(t, mgr, signaler)
	if answerer.calls.Load() != 0 {
		t.Error("an unkeyed offer must not be answered")
	}
}
