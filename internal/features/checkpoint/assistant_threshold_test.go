package checkpoint

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/compaction"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// assistantThresholdConfig isolates an opt-in model from real user configuration.
func assistantThresholdConfig(t *testing.T, threshold int) {
	t.Helper()
	configtest.WriteProviders(t, fmt.Sprintf(`{"providers":{"local":{"type":"responses","base_url":"https://synthetic.invalid/v1","models":[{"id":"count-test","context_window":128000,"compact_assistant_message_threshold":%d}]}}}`, threshold))
}

// chatHistoryActor creates independent user turns without tool steps.
func chatHistoryActor(t *testing.T, replies int) *actor.Actor {
	t.Helper()
	var turns []*actor.TurnRecord
	for i := 0; i < replies; i++ {
		turns = append(turns, &actor.TurnRecord{ID: fmt.Sprintf("history-%d", i), Input: fmt.Sprintf("question-%d", i), FinalOutput: fmt.Sprintf("answer-%d", i), Status: actor.TurnDone, Steps: []actor.Step{{Index: 0, Status: actor.StepDone, Delta: fmt.Sprintf("answer-%d", i)}}})
	}
	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{Provider: actor.NewMockProvider()}, InitialTurns: turns})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = act.Close() })
	return act
}

// TestAssistantThresholdPureChat checks the new opt-in gate without token pressure.
func TestAssistantThresholdPureChat(t *testing.T) {
	for _, tc := range []struct {
		name           string
		limit, replies int
		want           bool
	}{
		{"disabled", 0, 3, false}, {"below", 3, 2, false}, {"at threshold", 2, 2, true}, {"above", 2, 3, true}, {"single step", 1, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assistantThresholdConfig(t, tc.limit)
			be := &summaryBackend{text: "<summary>continuation</summary>"}
			var events []Event
			p := New(Config{Model: "count-test", Backend: be, Emit: func(e Event) { events = append(events, e) }})
			defer p.Close()
			// Count-triggered checkpoints must stay synchronous even on an async profile.
			p.profile.IsSync = false
			p.profile.Enabled = false // explicit count policy is independent of reference token enablement
			act := chatHistoryActor(t, tc.replies)
			before := act.Trajectory().CheckpointView()
			got, err := p.BeforeStep(context.Background(), act, actor.CheckpointProbe{})
			if err != nil {
				t.Fatal(err)
			}
			if got.Apply != tc.want {
				t.Fatalf("Apply=%v want %v", got.Apply, tc.want)
			}
			if !reflect.DeepEqual(before, act.Trajectory().CheckpointView()) {
				t.Fatal("policy mutated history before actor commit")
			}
			if !tc.want {
				if len(be.requests) != 0 {
					t.Fatal("unexpected summary")
				}
				return
			}
			if !got.Sync || len(be.requests) != 1 {
				t.Fatalf("sync=%v requests=%d", got.Sync, len(be.requests))
			}
			if len(events) != 2 || events[0].Reason != "assistant_messages" || events[1].Reason != "assistant_messages" {
				t.Fatalf("events=%+v", events)
			}
			if tc.limit == 1 && got.KeepRecent != 0 {
				t.Fatalf("oversized moving window retained: %+v", got)
			}
			if !strings.Contains(got.ResumeText, "continuation") {
				t.Fatal("missing summary")
			}
		})
	}
}

// failingCountSummary simulates a rejected summary without any network traffic.
type failingCountSummary struct{ calls int }

// Stream rejects the summary request once at the backend boundary.
func (b *failingCountSummary) Stream(context.Context, backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	b.calls++
	return nil, errors.New("synthetic upstream 400: session_turn_limit_exceeded")
}

// TestAssistantThresholdFailureClosesGate preserves history when summarization fails.
func TestAssistantThresholdFailureClosesGate(t *testing.T) {
	assistantThresholdConfig(t, 1)
	be := &failingCountSummary{}
	p := New(Config{Model: "count-test", Backend: be})
	defer p.Close()
	p.profile.RetryMaxRetries = 3
	act := chatHistoryActor(t, 1)
	before := act.Trajectory().CheckpointView()
	got, err := p.BeforeStep(context.Background(), act, actor.CheckpointProbe{})
	if !errors.Is(err, actor.ErrCheckpointRequired) || got.Apply {
		t.Fatalf("decision=%+v err=%v", got, err)
	}
	if be.calls != 1 {
		t.Fatalf("calls=%d; rejected count-triggered summaries must not retry the same history", be.calls)
	}
	if !reflect.DeepEqual(before, act.Trajectory().CheckpointView()) {
		t.Fatal("failed summary lost original history")
	}
}

// TestAssistantMessageCountCountsToolBatches distinguishes messages from tool calls.
func TestAssistantMessageCountCountsToolBatches(t *testing.T) {
	view := actor.CheckpointView{Steps: []actor.CheckpointStep{{GlobalIndex: 0, Messages: []actor.ConversationMessage{
		{Role: actor.RoleUser, Content: "question"},
		{Role: actor.RoleAssistant, ToolCalls: []actor.ToolCall{{ID: "a"}, {ID: "b"}, {ID: "c"}}},
		{Role: actor.RoleTool, ToolCallID: "a", Content: "result"},
	}}}}
	if got := assistantMessages(view.Steps, view.Pending); got != 1 {
		t.Fatalf("assistant messages=%d want 1", got)
	}
	if err := validateAssistantCut(-1, view, 1); !errors.Is(err, actor.ErrCheckpointRequired) {
		t.Fatalf("unsafe tail accepted: %v", err)
	}
	if err := validateAssistantCut(0, view, 1); err != nil {
		t.Fatalf("safe tail rejected: %v", err)
	}
	view.Pending = []actor.ConversationMessage{{Role: actor.RoleAssistant, Content: "unfoldable"}}
	if err := validateAssistantCut(0, view, 1); !errors.Is(err, actor.ErrCheckpointRequired) {
		t.Fatalf("pending limit ignored: %v", err)
	}
}

// TestAssistantThresholdActorCommit checks that subsequent model calls use resume plus tail.
func TestAssistantThresholdActorCommit(t *testing.T) {
	assistantThresholdConfig(t, 2)
	be := &summaryBackend{text: "<summary>continuation</summary>"}
	p := New(Config{Model: "count-test", Backend: be})
	defer p.Close()
	mock := actor.NewMockProvider()
	for i := 0; i < 4; i++ {
		mock.EnqueueChunks([]actor.StreamChunk{{Delta: fmt.Sprintf("answer-%d", i), FinishReason: "stop"}})
	}
	var act *actor.Actor
	var err error
	act, err = actor.Spawn(actor.Config{Default: actor.TurnConfig{Model: "count-test", Provider: mock, Checkpoint: func(ctx context.Context, probe actor.CheckpointProbe) (actor.CheckpointDecision, error) {
		return p.BeforeStep(ctx, act, probe)
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer act.Close()
	for i := 0; i < 4; i++ {
		turn, err := act.Prompt(context.Background(), fmt.Sprintf("question-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		for range turn.Events() {
		}
		if err := turn.Err(); err != nil {
			t.Fatal(err)
		}
	}
	if len(be.requests) != 2 || len(act.Trajectory().Checkpoints()) != 2 {
		t.Fatalf("summaries=%d checkpoints=%d", len(be.requests), len(act.Trajectory().Checkpoints()))
	}
	if len(mock.Requests) != 4 {
		t.Fatalf("requests=%d", len(mock.Requests))
	}
	msgs := mock.Requests[2].Messages
	if len(msgs) == 0 || !strings.Contains(msgs[0].Content, "# Resuming from a compaction") {
		t.Fatalf("no resume: %+v", msgs)
	}
	var assistants int
	var pending, retained, retainedQuestion bool
	for _, m := range msgs {
		if m.Role == actor.RoleAssistant {
			assistants++
		}
		if m.Content == "answer-0" || m.Content == "question-0" {
			t.Fatalf("folded content replayed: %+v", msgs)
		}
		pending = pending || m.Content == "question-2"
		retained = retained || m.Content == "answer-1"
		retainedQuestion = retainedQuestion || m.Content == "question-1"
	}
	if assistants != 1 || !pending || !retained || !retainedQuestion {
		t.Fatalf("assistant=%d pending=%v tail=%v", assistants, pending, retained)
	}
	checkpoints := act.Trajectory().Checkpoints()
	if !reflect.DeepEqual(checkpoints[1].UserRequests, []string{"question-0", "question-1"}) {
		t.Fatalf("request chain lost: %+v", checkpoints)
	}
	for name, messages := range map[string][]actor.ConversationMessage{
		"trajectory":      act.Trajectory().ToConversationMessages(),
		"checkpoint view": flatten(act.Trajectory().CheckpointView().Steps),
	} {
		for _, content := range []string{"question-2", "answer-2", "question-3"} {
			found := false
			for _, message := range messages {
				found = found || message.Content == content
			}
			if !found {
				t.Fatalf("%s lost retained %q: %+v", name, content, messages)
			}
		}
	}
	last := mock.Requests[3].Messages
	for _, content := range []string{"question-2", "answer-2", "question-3"} {
		found := false
		for _, message := range last {
			found = found || message.Content == content
		}
		if !found {
			t.Fatalf("retained content %q lost: %+v", content, last)
		}
	}
}

// TestAssistantThresholdStopsNormalCall checks fail-closed behavior at the actor seam.
func TestAssistantThresholdStopsNormalCall(t *testing.T) {
	assistantThresholdConfig(t, 1)
	be := &failingCountSummary{}
	p := New(Config{Model: "count-test", Backend: be})
	defer p.Close()
	mock := actor.NewMockProvider()
	mock.EnqueueChunks([]actor.StreamChunk{{Delta: "first answer", FinishReason: "stop"}})
	mock.EnqueueChunks([]actor.StreamChunk{{Delta: "must not run", FinishReason: "stop"}})
	var act *actor.Actor
	var err error
	act, err = actor.Spawn(actor.Config{Default: actor.TurnConfig{Model: "count-test", Provider: mock, Checkpoint: func(ctx context.Context, probe actor.CheckpointProbe) (actor.CheckpointDecision, error) {
		return p.BeforeStep(ctx, act, probe)
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer act.Close()
	for i := 0; i < 2; i++ {
		turn, err := act.Prompt(context.Background(), fmt.Sprintf("question-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		for range turn.Events() {
		}
		if i == 0 && turn.Err() != nil {
			t.Fatal(turn.Err())
		}
		if i == 1 && !errors.Is(turn.Err(), actor.ErrCheckpointRequired) {
			t.Fatalf("turn error=%v", turn.Err())
		}
	}
	if be.calls != 1 || len(mock.Requests) != 1 {
		t.Fatalf("summary=%d normal=%d", be.calls, len(mock.Requests))
	}
	if len(act.Trajectory().Checkpoints()) != 0 {
		t.Fatal("failed summary committed")
	}
	found := false
	for _, turn := range act.Trajectory().Turns() {
		found = found || turn.FinalOutput == "first answer"
	}
	if !found {
		t.Fatal("failed summary destroyed history")
	}
}

// TestAssistantThresholdRejectsStaleAsyncCut prevents publishing a misleading success.
func TestAssistantThresholdRejectsStaleAsyncCut(t *testing.T) {
	assistantThresholdConfig(t, 1)
	var events []Event
	p := New(Config{Model: "count-test", Emit: func(e Event) { events = append(events, e) }})
	defer p.Close()
	p.priorRequests = []string{"original request"}
	act := chatHistoryActor(t, 2)
	done := make(chan struct{})
	close(done)
	p.pending = &job{included: 0, done: done, summary: compaction.Summary{Text: "summary"}, userRequests: []string{"replacement"}, started: p.cfg.Now()}
	decision, err := p.BeforeStep(context.Background(), act, actor.CheckpointProbe{})
	if decision.Apply || !errors.Is(err, actor.ErrCheckpointRequired) {
		t.Fatalf("decision=%+v err=%v", decision, err)
	}
	if !reflect.DeepEqual(p.priorRequests, []string{"original request"}) {
		t.Fatalf("mutated requests=%v", p.priorRequests)
	}
	if len(events) != 1 || !events[0].Aborted {
		t.Fatalf("events=%+v", events)
	}
}
