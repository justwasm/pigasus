package actor_test

import (
	"context"
	"errors"
	"testing"

	"github.com/justwasm/pigasus/actor"
)

// TestStepLifecycle_OneRecordPerModelCall pins the invariant the step loop was
// refactored to preserve: each model call produces exactly one step record,
// with a contiguous global index, and the turn's step count matches the calls
// the provider saw.
func TestStepLifecycle_OneRecordPerModelCall(t *testing.T) {
	const calls = 4

	provider := &recordingProvider{
		script: []func(actor.GenerateRequest) (actor.ResponseStream, error){
			// Step 0: one tool call.
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{
					Delta:        "first",
					ToolCalls:    []actor.ToolCall{{ID: "c1", Name: "noop", Input: "{}"}},
					FinishReason: "tool_calls",
				}}}, nil
			},
			// Step 1: two tool calls in one response.
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{
					Delta: "second",
					ToolCalls: []actor.ToolCall{
						{ID: "c2", Name: "noop", Input: "{}"},
						{ID: "c3", Name: "noop", Input: "{}"},
					},
					FinishReason: "tool_calls",
				}}}, nil
			},
			// Step 2: one more tool call.
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{
					Delta:        "third",
					ToolCalls:    []actor.ToolCall{{ID: "c4", Name: "noop", Input: "{}"}},
					FinishReason: "tool_calls",
				}}}, nil
			},
			// Step 3: done, no tool calls.
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{Delta: "fourth", FinishReason: "stop"}}}, nil
			},
		},
	}
	noop := actor.NewFuncTool("noop", "does nothing", func(context.Context, string) (string, error) {
		return "ok", nil
	})

	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{
		Provider: provider,
		Tools:    []actor.Tool{noop},
	}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	turn, err := act.Prompt(context.Background(), "go")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for range turn.Events() {
	}
	if err := turn.Err(); err != nil {
		t.Fatalf("turn error: %v", err)
	}

	if got := provider.Calls(); got != calls {
		t.Fatalf("provider calls = %d, want %d", got, calls)
	}

	turns := act.Trajectory().Turns()
	if len(turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(turns))
	}
	steps := turns[0].Steps
	if len(steps) != calls {
		t.Fatalf("steps = %d, want one per model call (%d)", len(steps), calls)
	}
	for i, step := range steps {
		if step.Index != i {
			t.Errorf("step %d has Index %d", i, step.Index)
		}
		if step.GlobalIndex != i {
			t.Errorf("step %d has GlobalIndex %d, want %d", i, step.GlobalIndex, i)
		}
		if step.Status != actor.StepDone {
			t.Errorf("step %d status = %q, want done", i, step.Status)
		}
		if step.CompletedAt.IsZero() {
			t.Errorf("step %d has no CompletedAt, so it was never finalised", i)
		}
	}

	// Every tool call the model made got a result, and the two-call step kept
	// both results on that step rather than spilling one into its neighbour.
	if n := len(steps[1].ToolCalls); n != 2 {
		t.Errorf("step 1 tool calls = %d, want 2", n)
	}
	if n := len(steps[1].ToolResults); n != 2 {
		t.Errorf("step 1 tool results = %d, want 2", n)
	}
	for _, step := range steps {
		if len(step.ToolCalls) != len(step.ToolResults) {
			t.Errorf("step %d: %d calls but %d results", step.Index, len(step.ToolCalls), len(step.ToolResults))
		}
	}

	// A step that ends with tool calls contributes its text to its own record
	// but not to the turn's final output; only the closing step (and a step
	// kept for what the user already saw) does. That is the reference's
	// behaviour: FinalOutput is the answer, not the narration.
	if want := "fourth"; turns[0].FinalOutput != want {
		t.Errorf("FinalOutput = %q, want %q", turns[0].FinalOutput, want)
	}
	if steps[0].Delta != "first" {
		t.Errorf("step 0 delta = %q, want %q", steps[0].Delta, "first")
	}
}

// TestStepLifecycle_GlobalIndexContinuesAcrossTurns pins that a turn's steps
// keep counting from the previous turn's, which is what a checkpoint boundary
// and the reference's getTurnDiff both refer to.
func TestStepLifecycle_GlobalIndexContinuesAcrossTurns(t *testing.T) {
	provider := &recordingProvider{
		script: []func(actor.GenerateRequest) (actor.ResponseStream, error){
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{
					Delta:        "a",
					ToolCalls:    []actor.ToolCall{{ID: "c1", Name: "noop", Input: "{}"}},
					FinishReason: "tool_calls",
				}}}, nil
			},
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{Delta: "b", FinishReason: "stop"}}}, nil
			},
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{Delta: "c", FinishReason: "stop"}}}, nil
			},
		},
	}
	noop := actor.NewFuncTool("noop", "does nothing", func(context.Context, string) (string, error) {
		return "ok", nil
	})
	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{
		Provider: provider,
		Tools:    []actor.Tool{noop},
	}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	for _, prompt := range []string{"one", "two"} {
		turn, err := act.Prompt(context.Background(), prompt)
		if err != nil {
			t.Fatalf("prompt %q: %v", prompt, err)
		}
		for range turn.Events() {
		}
		if err := turn.Err(); err != nil {
			t.Fatalf("turn %q: %v", prompt, err)
		}
	}

	turns := act.Trajectory().Turns()
	if len(turns) != 2 {
		t.Fatalf("turns = %d, want 2", len(turns))
	}
	// Turn 1 has 2 steps (global 0,1); turn 2 starts at global 2.
	if turns[0].StartStep != 0 {
		t.Errorf("turn 0 StartStep = %d, want 0", turns[0].StartStep)
	}
	if turns[1].StartStep != 2 {
		t.Errorf("turn 1 StartStep = %d, want 2 (continuation of the global index)", turns[1].StartStep)
	}
	if gi := turns[1].Steps[0].GlobalIndex; gi != 2 {
		t.Errorf("turn 1 step 0 GlobalIndex = %d, want 2", gi)
	}
}

// TestStepLifecycle_DroppedStepLeavesNoHole pins that a step dropped for
// carrying nothing does not leave a gap in the turn's step list.
func TestStepLifecycle_DroppedStepLeavesNoHole(t *testing.T) {
	provider := &recordingProvider{
		script: []func(actor.GenerateRequest) (actor.ResponseStream, error){
			// A response that fails before emitting anything with an error the
			// loop will not recover from: the step is dropped rather than
			// recorded empty.
			func(actor.GenerateRequest) (actor.ResponseStream, error) {
				return &failingStream{err: errors.New("model rejected the request")}, nil
			},
		},
	}

	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{Provider: provider}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	turn, err := act.Prompt(context.Background(), "go")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for range turn.Events() {
	}

	turns := act.Trajectory().Turns()
	if len(turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(turns))
	}
	if len(turns[0].Steps) != 0 {
		t.Errorf("an empty step was recorded: %+v", turns[0].Steps)
	}
	if turns[0].Status == "done" {
		t.Error("turn reported done after a non-recoverable stream failure")
	}
}

// failingStream fails on the first Recv, before emitting any chunk.
type failingStream struct{ err error }

func (s *failingStream) Recv() (actor.StreamChunk, error) { return actor.StreamChunk{}, s.err }
func (s *failingStream) Close() error                     { return nil }
