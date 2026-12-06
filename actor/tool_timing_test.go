package actor_test

// tool_timing_test.go — the executor's records must be able to SHOW overlap,
// not just be produced by an overlapping executor.
//
// The parallel executor shipped without any way to see that it overlapped: the
// trajectory showed N tool steps, and N steps is what a sequential run produces
// too. These tests pin the two fields that make the difference visible —
// StartedAt/FinishedAt for the bracket, BatchIndex/BatchSize for the shape —
// and assert the property a timeline needs: concurrent calls' intervals
// intersect, sequential ones do not.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
)

// sleepTool sleeps for its input duration and records nothing else.
type sleepTool struct{}

func (*sleepTool) Name() string                     { return "slow" }
func (*sleepTool) Description() string              { return "sleeps" }
func (*sleepTool) Definition() actor.ToolDefinition { return actor.ToolDefinition{Name: "slow"} }
func (*sleepTool) RequiresApproval(string) bool     { return false }
func (*sleepTool) Execute(ctx context.Context, input string) (actor.ToolResult, error) {
	d, _ := time.ParseDuration(input)
	select {
	case <-time.After(d):
	case <-ctx.Done():
		return actor.ToolResult{Error: "cancelled"}, nil
	}
	return actor.ToolResult{Output: input}, nil
}

// runBatch runs three 200 ms calls in one step and returns their results.
func runBatch(t *testing.T, serial bool) []actor.ToolResult {
	t.Helper()
	if serial {
		t.Setenv("OPENAGY_SERIAL_TOOLS", "1")
	} else {
		t.Setenv("OPENAGY_SERIAL_TOOLS", "")
	}
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		{{ToolCalls: []actor.ToolCall{
			{ID: "a", Name: "slow", Input: "200ms"},
			{ID: "b", Name: "slow", Input: "200ms"},
			{ID: "c", Name: "slow", Input: "200ms"},
		}}},
		{{Delta: "done", FinishReason: "stop"}},
	}}
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: provider, Tools: []actor.Tool{&sleepTool{}}},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h, err := act.Prompt(context.Background(), "run three")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	var mu sync.Mutex
	var out []actor.ToolResult
	for ev := range h.Events() {
		if ev.Type == actor.EventToolCallFinished && ev.ToolResult != nil {
			mu.Lock()
			out = append(out, *ev.ToolResult)
			mu.Unlock()
		}
	}
	if err := h.Err(); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("got %d results, want 3", len(out))
	}
	return out
}

// TestToolResultsCarryABracket — every executed result has both timestamps.
func TestToolResultsCarryABracket(t *testing.T) {
	for _, r := range runBatch(t, false) {
		if r.StartedAt.IsZero() || r.FinishedAt.IsZero() {
			t.Fatalf("%s: bracket missing (started=%v finished=%v)", r.ToolCallID, r.StartedAt, r.FinishedAt)
		}
		if r.FinishedAt.Before(r.StartedAt) {
			t.Fatalf("%s: finished before it started", r.ToolCallID)
		}
		if r.BatchSize != 3 {
			t.Errorf("%s: BatchSize = %d, want 3", r.ToolCallID, r.BatchSize)
		}
	}
}

// TestConcurrentBracketsIntersect — the property a timeline needs. Three
// 200 ms calls run in one batch: every call must start before the first one
// finishes, which is impossible when they are serialised.
func TestConcurrentBracketsIntersect(t *testing.T) {
	got := runBatch(t, false)

	earliestStart := got[0].StartedAt
	latestStart := got[0].StartedAt
	for _, r := range got[1:] {
		if r.StartedAt.Before(earliestStart) {
			earliestStart = r.StartedAt
		}
		if r.StartedAt.After(latestStart) {
			latestStart = r.StartedAt
		}
	}
	// Every start happens before ANY call finishes.
	for _, r := range got {
		if latestStart.After(r.FinishedAt) {
			t.Fatalf("%s finished before the last sibling started: they did not overlap",
				r.ToolCallID)
		}
	}
	t.Logf("all three started within %v; all three finished within %v",
		latestStart.Sub(earliestStart), maxSpan(got))
}

// TestSequentialBracketsDoNotIntersect — the control. With the sequential
// executor the intervals are disjoint, which is what proves the test above is
// measuring overlap and not just "the executor ran".
func TestSequentialBracketsDoNotIntersect(t *testing.T) {
	got := runBatch(t, true)

	for i := 1; i < len(got); i++ {
		if got[i].StartedAt.Before(got[i-1].FinishedAt) {
			t.Fatalf("%s started before %s finished — the serial arm overlapped",
				got[i].ToolCallID, got[i-1].ToolCallID)
		}
	}
	for _, r := range got {
		if r.BatchSize != 1 {
			t.Errorf("%s: BatchSize = %d, want 1 in the serial arm", r.ToolCallID, r.BatchSize)
		}
	}
}

func maxSpan(rs []actor.ToolResult) time.Duration {
	var lo, hi time.Time
	for i, r := range rs {
		if i == 0 || r.StartedAt.Before(lo) {
			lo = r.StartedAt
		}
		if i == 0 || r.FinishedAt.After(hi) {
			hi = r.FinishedAt
		}
	}
	return hi.Sub(lo)
}
