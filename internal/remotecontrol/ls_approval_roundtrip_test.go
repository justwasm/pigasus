// Package remotecontrol — ls_approval_roundtrip_test.go: a permission prompt
// the client can actually answer.
//
// The host publishes a card for a tool its policy wants approved, and the
// client's answer has to reach the actor that is parked. That round trip was
// broken in two places that each looked fine on their own:
//
//   - the sink appended a WAITING step and registered nothing, so the answer
//     RPC found no pending entry ("Interaction not found") and the actor stayed
//     parked for ever;
//   - `RequestedInteraction` carries no id in the reference's schema, so a
//     client that answered by id had nothing truthful to send — the step index
//     is the answer's key.
//
// This pins the whole path: publish → answer → resolve → the parked call is
// released with the user's verdict.
package remotecontrol

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// TestApprovalCardIsAnswerable drives a sink the way the host does — OnApproval
// with a session closure — and answers it the way the client does, through the
// dispatch route.
func TestApprovalCardIsAnswerable(t *testing.T) {
	f := newLSInteractionFixture(t)
	sink := newLSTrajectorySink(f.traj, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sink.SetApprovalTransport(ctx, &lsInteractionHost{cascade: f.cascade, traj: f.traj})

	answers := make(chan struct {
		approved bool
		feedback string
	}, 1)
	sink.OnApproval(SessionApproval{
		ToolCallID: "call-1",
		ToolName:   "run_command",
		Target:     "ls -la",
		Reason:     "Approve 'run_command' on 'ls -la'?",
		Answer: func(approved bool, feedback string) {
			answers <- struct {
				approved bool
				feedback string
			}{approved, feedback}
		},
	})

	// The card exists, and it is waiting — a card in any other status is a card
	// the client does not draw.
	snap := f.traj.Snapshot()
	if len(snap.Steps) != 1 {
		t.Fatalf("steps = %d, want 1 (the permission card)", len(snap.Steps))
	}
	step := snap.Steps[0]
	if got := step["status"]; got != lsStepStatusWaiting {
		t.Fatalf("step status = %v, want %d (WAITING)", got, lsStepStatusWaiting)
	}
	if step["requestedInteraction"] == nil {
		t.Fatal("the card carries no requestedInteraction: the permission renderer keys off it")
	}

	// The answer names the trajectory and the step, which is all the client has.
	if len(f.cascade.Pending().IDs()) != 1 {
		t.Fatalf("pending entries = %d, want 1 — nothing to answer means the turn hangs", len(f.cascade.Pending().IDs()))
	}
	answer := map[string]any{
		"trajectoryId": snap.TrajectoryID,
		"stepIndex":    0,
		"permission":   map[string]any{"allow": true},
	}
	raw, _ := json.Marshal(answer)
	params, _ := json.Marshal(map[string]any{
		"cascadeId":   f.cascade.ID,
		"interaction": json.RawMessage(raw),
	})
	if _, rpcErr, ok := f.dispatcher.lsHandleCascadeUserInteraction(params); !ok || rpcErr != nil {
		t.Fatalf("answer rejected: %+v", rpcErr)
	}

	// The parked call is released with the verdict, and the card is closed.
	select {
	case got := <-answers:
		if !got.approved {
			t.Fatalf("the actor was told approved=false, feedback=%q", got.feedback)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the answer never reached the parked call: the turn would stay parked")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		step := f.traj.Snapshot().Steps[0]
		if step["status"] == lsStepStatusDone {
			if step["completedInteractions"] == nil {
				t.Error("the completed card dropped its exchange; the renderer reads the answer back off it")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the card never closed: status = %v", f.traj.Snapshot().Steps[0]["status"])
}
