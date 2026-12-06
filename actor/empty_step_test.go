package actor_test

// empty_step_test.go — a model turn that says nothing and calls nothing must
// not leave an empty step in the trajectory.
//
// Measured 2026-12-02 on a live remote host: a turn whose permission card was
// answered "deny" carried an extra planner-response step with no text between
// the user message and the tool step. The host published it, so the Web UI drew
// a blank row and every client had to special-case it.
//
// The actor does not drop such a step today: only the *error* exit sets
// dropIfEmpty, so a clean stream that produced no content is recorded.
import (
	"context"
	"testing"

	"github.com/justwasm/pigasus/actor"
)

// TestEmptyModelTurnLeavesNoStep pins that a contentless step is not recorded.
func TestEmptyModelTurnLeavesNoStep(t *testing.T) {
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		// A step with neither text nor tool calls.
		{{FinishReason: "stop"}},
	}}

	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: provider},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h, err := act.Prompt(context.Background(), "say nothing")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	drain(t, h)
	if err := h.Err(); err != nil {
		t.Fatalf("turn failed: %v", err)
	}

	traj := act.Trajectory()
	tr := traj.Turns()
	for _, turn := range tr {
		for i, step := range turn.Steps {
			if step.Delta == "" && step.Thought == "" && len(step.ToolCalls) == 0 {
				t.Errorf("turn %s kept an empty step at %d (status %q)", turn.ID, i, step.Status)
			}
		}
	}
}
