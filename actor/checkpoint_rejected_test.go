package actor_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/justwasm/pigasus/actor"
)

// rejectedCall is any error a provider's Generate returns. The actor's contract
// is only "offer it to the checkpoint seam"; deciding whether it means "the
// history is too long" belongs to the policy, and is pinned in
// internal/features/checkpoint and internal/core/apierror.
var rejectedCall = errors.New("synthetic upstream: history refused")

// TestCheckpoint_RecoversARejectedCall pins the new seam: a model call that
// failed before its stream opened is offered to the checkpoint callback, and
// when the callback applies a checkpoint the step is retried on the new
// context instead of the turn ending.
func TestCheckpoint_RecoversARejectedCall(t *testing.T) {
	mock := actor.NewMockProvider()
	mock.EnqueueContextHandler(func(ctx context.Context, req actor.GenerateRequest) ([]actor.StreamChunk, error) {
		return nil, rejectedCall
	})
	mock.EnqueueChunks([]actor.StreamChunk{{Delta: "after compaction", FinishReason: "stop"}})

	var mu sync.Mutex
	var probes []actor.CheckpointProbe
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{
			Provider: mock,
			Checkpoint: func(ctx context.Context, p actor.CheckpointProbe) (actor.CheckpointDecision, error) {
				mu.Lock()
				probes = append(probes, p)
				mu.Unlock()
				if p.Rejected == nil {
					return actor.CheckpointDecision{}, nil
				}
				return actor.CheckpointDecision{
					Apply:               true,
					ResumeText:          "# Resuming from a compaction\n\nsummary",
					Summary:             "<summary>summary</summary>",
					IncludedThroughStep: -1,
					Sync:                true,
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	turn, err := act.Prompt(context.Background(), "hello")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for range turn.Events() {
	}
	if err := turn.Err(); err != nil {
		t.Fatalf("turn error = %v, want nil: the rejection should have been recovered", err)
	}
	if got := act.Trajectory().LastTurn().FinalOutput; got != "after compaction" {
		t.Fatalf("output = %q", got)
	}
	if cps := act.Trajectory().Checkpoints(); len(cps) != 1 {
		t.Fatalf("checkpoints = %d, want 1", len(cps))
	}
	// Only the retried call produced a step: the refused one recorded nothing,
	// so the global index the checkpoint cut against is still 0.
	steps := act.Trajectory().LastTurn().Steps
	if len(steps) != 1 || steps[0].GlobalIndex != 0 {
		t.Fatalf("steps = %+v, want exactly one at global index 0", steps)
	}
	if n := len(mock.Requests); n != 2 {
		t.Fatalf("model calls = %d, want 2 (the refused one and the retry)", n)
	}

	mu.Lock()
	got := append([]actor.CheckpointProbe(nil), probes...)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("probes = %d, want 3 (before the call, the rejection, before the retry)", len(got))
	}
	if got[0].Rejected != nil {
		t.Fatalf("the first probe carried a rejection before any call: %v", got[0].Rejected)
	}
	if !errors.Is(got[1].Rejected, rejectedCall) {
		t.Fatalf("the rejection probe carried %v, want the provider's error", got[1].Rejected)
	}
	if got[2].Rejected != nil {
		t.Fatalf("the retry probe still carried the rejection: %v", got[2].Rejected)
	}
}

// TestCheckpoint_RecoversARejectionOnlyOnce pins the loop guard: a second
// refusal after a successful fold means the retained context is not the
// problem, so the turn keeps the provider's error rather than folding forever.
func TestCheckpoint_RecoversARejectionOnlyOnce(t *testing.T) {
	mock := actor.NewMockProvider()
	mock.SetDefaultHandler(func(ctx context.Context, req actor.GenerateRequest) ([]actor.StreamChunk, error) {
		return nil, rejectedCall
	})

	var mu sync.Mutex
	folds := 0
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{
			Provider: mock,
			Checkpoint: func(ctx context.Context, p actor.CheckpointProbe) (actor.CheckpointDecision, error) {
				if p.Rejected == nil {
					return actor.CheckpointDecision{}, nil
				}
				mu.Lock()
				folds++
				mu.Unlock()
				return actor.CheckpointDecision{
					Apply:      true,
					ResumeText: "# Resuming from a compaction\n\nsummary",
					Summary:    "<summary>summary</summary>",
					Sync:       true,
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	turn, err := act.Prompt(context.Background(), "hello")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for range turn.Events() {
	}
	turnErr := turn.Err()
	if turnErr == nil {
		t.Fatal("a turn that was refused twice reported no error")
	}
	if !errors.Is(turnErr, rejectedCall) {
		t.Fatalf("turn error = %v, want the provider's error", turnErr)
	}
	mu.Lock()
	defer mu.Unlock()
	if folds != 1 {
		t.Fatalf("folds = %d, want 1: a second refusal must not fold again", folds)
	}
	if n := len(mock.Requests); n != 2 {
		t.Fatalf("model calls = %d, want 2 (refused, retried, refused)", n)
	}
}
