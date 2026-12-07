package actor_test

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/justwasm/pigasus/actor"
)

// midStreamRefusal is the error a stream returns after it opened. The gateway
// reports a refused request this way: the status line was already 200, and the
// refusal arrives as an SSE error frame (xingchi's Responses endpoint answers
// `response.failed` with `context_length_exceeded` at sequence 4).
var midStreamRefusal = errors.New("gateway: upstream 400: synthetic history refusal")

// refusingStream opens successfully and then fails on the first Recv. A second
// Recv would return the queued reply, so a stream that is not retried produces
// no output at all.
type refusingStream struct {
	refuse bool
	chunks []actor.StreamChunk
	idx    int
}

func (s *refusingStream) Recv() (actor.StreamChunk, error) {
	if s.refuse {
		return actor.StreamChunk{}, midStreamRefusal
	}
	if s.idx >= len(s.chunks) {
		return actor.StreamChunk{}, io.EOF
	}
	c := s.chunks[s.idx]
	s.idx++
	return c, nil
}

func (s *refusingStream) Close() error { return nil }

// midStreamProvider refuses the first call inside the stream and answers the
// retry normally.
type midStreamProvider struct {
	mu    sync.Mutex
	calls int
	// always refuses every call, for the once-per-turn guard.
	always bool
}

func (p *midStreamProvider) Generate(ctx context.Context, req actor.GenerateRequest) (actor.ResponseStream, error) {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	p.mu.Unlock()
	if first || p.always {
		return &refusingStream{refuse: true}, nil
	}
	return &refusingStream{chunks: []actor.StreamChunk{{Delta: "after folding", FinishReason: "stop"}}}, nil
}

func (p *midStreamProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// foldingCheckpoint answers a rejection with a checkpoint, and records every
// probe it saw.
func foldingCheckpoint(probes *[]actor.CheckpointProbe, mu *sync.Mutex) actor.CheckpointFunc {
	return func(ctx context.Context, p actor.CheckpointProbe) (actor.CheckpointDecision, error) {
		mu.Lock()
		*probes = append(*probes, p)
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
	}
}

// TestCheckpoint_RecoversARejectionInsideTheStream pins the second half of the
// seam: a history-limit refusal that arrives after the stream opened is offered
// to the checkpoint callback too, and the step is retried on the folded context
// instead of the turn ending.
//
// Before this, only a Generate that never opened a stream reached the policy, so
// a provider that reports the refusal as an in-stream error frame failed the
// turn while carrying nothing the user had seen.
func TestCheckpoint_RecoversARejectionInsideTheStream(t *testing.T) {
	provider := &midStreamProvider{}
	var mu sync.Mutex
	var probes []actor.CheckpointProbe
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{
			Provider:   provider,
			Checkpoint: foldingCheckpoint(&probes, &mu),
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
		t.Fatalf("turn error = %v, want nil: the in-stream rejection should have been recovered", err)
	}
	if got := act.Trajectory().LastTurn().FinalOutput; got != "after folding" {
		t.Fatalf("output = %q, want the answer produced on the folded context", got)
	}
	if cps := act.Trajectory().Checkpoints(); len(cps) != 1 {
		t.Fatalf("checkpoints = %d, want 1", len(cps))
	}
	steps := act.Trajectory().LastTurn().Steps
	if len(steps) != 1 || steps[0].GlobalIndex != 0 {
		t.Fatalf("steps = %+v, want exactly one at global index 0: the refused step carried nothing and must not be recorded", steps)
	}
	if n := provider.callCount(); n != 2 {
		t.Fatalf("model calls = %d, want 2 (the refused stream and the retry)", n)
	}

	mu.Lock()
	got := append([]actor.CheckpointProbe(nil), probes...)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("probes = %d, want 3 (before the call, the rejection, before the retry)", len(got))
	}
	if !errors.Is(got[1].Rejected, midStreamRefusal) {
		t.Fatalf("the rejection probe carried %v, want the stream's error", got[1].Rejected)
	}
	if got[2].Rejected != nil {
		t.Fatalf("the retry probe still carried the rejection: %v", got[2].Rejected)
	}
}

// TestCheckpoint_InStreamRejectionRecoversOnlyOnce pins the same loop guard as
// the pre-stream path: a second refusal after a successful fold means the
// retained context is not the problem, so the turn keeps the provider's error.
func TestCheckpoint_InStreamRejectionRecoversOnlyOnce(t *testing.T) {
	provider := &midStreamProvider{always: true}
	var mu sync.Mutex
	var probes []actor.CheckpointProbe
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{
			Provider:   provider,
			Checkpoint: foldingCheckpoint(&probes, &mu),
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
	if !errors.Is(turn.Err(), midStreamRefusal) {
		t.Fatalf("turn error = %v, want the provider's refusal after one fold", turn.Err())
	}
	if cps := act.Trajectory().Checkpoints(); len(cps) != 1 {
		t.Fatalf("checkpoints = %d, want 1", len(cps))
	}
	if n := provider.callCount(); n != 2 {
		t.Fatalf("model calls = %d, want 2: the second refusal must not fold again", n)
	}
}
