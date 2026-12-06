package actor_test

// concurrent_tools_test.go — the tool calls of one step run in parallel.
//
// A model emits several independent calls in one step all the time ("read these
// four files", "grep these three patterns"). Running them one after another is
// pure latency: nothing downstream needs the first result to start the second.
// These tests prove the calls overlap, that the results still come back in the
// model's order, and that approval — which drives the actor's state machine and
// can only ask about one call at a time — still serialises.
//
// The proof is a barrier rather than timing: a "tool" that blocks until every
// call in its batch has started cannot be satisfied by a sequential runner at
// all, so it fails deterministically instead of flaking on a slow machine.

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
)

// barrierTool waits until `want` calls are in flight at once.
//
// A sequential executor can never release it: the first call would block
// waiting for a second that cannot start. The turn then times out and the test
// fails with a message that says why, instead of hanging.
type barrierTool struct {
	name     string
	want     int32
	arrived  atomic.Int32
	timedOut atomic.Bool
	release  chan struct{}
	closeOne sync.Once

	mu   sync.Mutex
	ran  []string
	fail string
}

func newBarrierTool(name string, want int32, fail string) *barrierTool {
	return &barrierTool{name: name, want: want, release: make(chan struct{}), fail: fail}
}

func (t *barrierTool) Name() string                     { return t.name }
func (t *barrierTool) Description() string              { return "waits for the batch" }
func (t *barrierTool) Definition() actor.ToolDefinition { return actor.ToolDefinition{Name: t.name} }
func (t *barrierTool) RequiresApproval(string) bool     { return false }

func (t *barrierTool) Execute(ctx context.Context, input string) (actor.ToolResult, error) {
	t.mu.Lock()
	t.ran = append(t.ran, input)
	t.mu.Unlock()

	if t.arrived.Add(1) >= t.want {
		t.closeOne.Do(func() { close(t.release) })
	}
	select {
	case <-t.release:
	case <-ctx.Done():
		t.timedOut.Store(true)
		return actor.ToolResult{Error: "timed out waiting for the batch"}, nil
	case <-time.After(3 * time.Second):
		// A sequential executor lands here on every call whose siblings have
		// not started yet. Recording it is the assertion: `arrived` alone
		// reaches `want` even when the calls ran one after another, so
		// counting arrivals can never prove overlap.
		t.timedOut.Store(true)
		return actor.ToolResult{Error: "timed out waiting for the batch (executor is sequential)"}, nil
	}
	if t.fail != "" && input == t.fail {
		return actor.ToolResult{Error: "boom: " + input}, nil
	}
	return actor.ToolResult{Output: "ran " + input}, nil
}

// TestToolCallsRunConcurrently is the core assertion: three calls in one step
// are in flight at the same time.
func TestToolCallsRunConcurrently(t *testing.T) {
	tool := newBarrierTool("alpha", 3, "")
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		{{ToolCalls: []actor.ToolCall{
			{ID: "c1", Name: "alpha", Input: "one"},
			{ID: "c2", Name: "alpha", Input: "two"},
			{ID: "c3", Name: "alpha", Input: "three"},
		}}},
		{{Delta: "done", FinishReason: "stop"}},
	}}

	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: provider, Tools: []actor.Tool{tool}},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h, err := act.Prompt(context.Background(), "run three")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	drain(t, h)

	if err := h.Err(); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if tool.timedOut.Load() {
		t.Fatal("a call timed out waiting for its siblings — the executor ran them sequentially")
	}
	if got := tool.arrived.Load(); got != 3 {
		t.Fatalf("reached the barrier %d time(s), want 3", got)
	}
}

// TestToolResultsKeepTheModelsOrder — concurrency must not reorder the results.
// The first call is made the slowest and the last the fastest; the stored
// results still have to follow the model's order.
func TestToolResultsKeepTheModelsOrder(t *testing.T) {
	var mu sync.Mutex
	var order []string
	slow := func(name string) actor.Tool {
		return actor.NewFuncTool(name, "x", func(ctx context.Context, _ string) (string, error) {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			// The FIRST call sleeps longest so a completion-ordered store
			// would put it last.
			if name == "first" {
				time.Sleep(120 * time.Millisecond)
			}
			return name, nil
		})
	}
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		{{ToolCalls: []actor.ToolCall{
			{ID: "c1", Name: "first", Input: "{}"},
			{ID: "c2", Name: "second", Input: "{}"},
			{ID: "c3", Name: "third", Input: "{}"},
		}}},
		{{Delta: "done", FinishReason: "stop"}},
	}}

	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{
			Provider: provider,
			Tools:    []actor.Tool{slow("first"), slow("second"), slow("third")},
		},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h, err := act.Prompt(context.Background(), "run three")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}

	var finished []string
	for ev := range h.Events() {
		if ev.Type == actor.EventToolCallFinished && ev.ToolCall != nil {
			finished = append(finished, ev.ToolCall.Name)
		}
	}
	if got := h.Err(); got != nil {
		t.Fatalf("turn failed: %v", got)
	}

	want := []string{"first", "second", "third"}
	if len(finished) != len(want) {
		t.Fatalf("finished %v, want %v", finished, want)
	}
	for i := range want {
		if finished[i] != want[i] {
			t.Fatalf("results reported in %v, want the model's order %v", finished, want)
		}
	}
}

// TestApprovalStillSerialises — a step whose calls need approval must degrade
// to one-at-a-time, because awaitApproval owns the actor's state machine and a
// single wake channel.
func TestApprovalStillSerialises(t *testing.T) {
	var mu sync.Mutex
	var ran []string
	tool := &gatedRecordingTool{mu: &mu, ran: &ran}
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		{{ToolCalls: []actor.ToolCall{
			{ID: "g1", Name: "gate", Input: "a"},
			{ID: "g2", Name: "gate", Input: "b"},
		}}},
		{{Delta: "done", FinishReason: "stop"}},
	}}

	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: provider, Tools: []actor.Tool{tool}},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h, err := act.Prompt(context.Background(), "run both")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}

	asked := 0
	for ev := range h.Events() {
		if ev.Type == actor.EventApprovalRequired && ev.ToolCall != nil {
			asked++
			_ = act.Approve(ev.ToolCall.ID, true, "yes")
		}
	}
	if err := h.Err(); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if asked != 2 {
		t.Fatalf("asked %d time(s), want 2 — each gated call is its own question", asked)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ran) != 2 {
		t.Fatalf("ran %v, want both calls", ran)
	}
}

// TestConcurrentFailureIsNotLost — a failure inside a batch still reaches the
// model as that call's result.
func TestConcurrentFailureIsNotLost(t *testing.T) {
	tool := newBarrierTool("alpha", 3, "two")
	tool.want = 3
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		{{ToolCalls: []actor.ToolCall{
			{ID: "c1", Name: "alpha", Input: "one"},
			{ID: "c2", Name: "alpha", Input: "two"},
			{ID: "c3", Name: "alpha", Input: "three"},
		}}},
		{{Delta: "done", FinishReason: "stop"}},
	}}

	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: provider, Tools: []actor.Tool{tool}},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h, err := act.Prompt(context.Background(), "run three")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}

	failures := 0
	for ev := range h.Events() {
		if ev.Type == actor.EventToolCallFinished && ev.ToolResult != nil && ev.ToolResult.Error != "" {
			failures++
			if ev.ToolCall == nil || ev.ToolCall.ID != "c2" {
				t.Errorf("failure reported for %v, want c2", ev.ToolCall)
			}
		}
	}
	if err := h.Err(); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if failures != 1 {
		t.Fatalf("failures reported = %d, want 1", failures)
	}
}
