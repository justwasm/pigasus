package checkpoint

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/apierror"
)

// measuredRejection is the error xingchi answered with at 100 assistant
// messages (commit b18004e8).
func measuredRejection() error {
	return &apierror.HTTPError{
		StatusCode: http.StatusBadRequest,
		Body:       []byte(`{"error":{"code":400,"message":"session_turn_limit_exceeded","status":"INVALID_ARGUMENT"}}`),
	}
}

// TestRejectedHistoryFoldsEverythingWithNoPolicyConfigured pins the reason the
// rejection path exists: the token and count triggers are both opt-in, so a
// session that reached the provider's cap before either was configured has no
// other way back into the turn. The rejection alone must fold the history.
func TestRejectedHistoryFoldsEverythingWithNoPolicyConfigured(t *testing.T) {
	assistantThresholdConfig(t, 0) // no count trigger
	be := &summaryBackend{text: "<summary>continuation</summary>"}
	var events []Event
	p := New(Config{Model: "count-test", Backend: be, Emit: func(e Event) { events = append(events, e) }})
	defer p.Close()
	p.profile.Enabled = false // no token trigger either
	act := chatHistoryActor(t, 4)

	got, err := p.BeforeStep(context.Background(), act, actor.CheckpointProbe{Rejected: measuredRejection()})
	if err != nil {
		t.Fatalf("BeforeStep: %v", err)
	}
	if !got.Apply || got.ResumeText == "" {
		t.Fatalf("decision = %+v, want an applied checkpoint", got)
	}
	if !got.Sync {
		t.Error("a rejection checkpoint must block the turn; it reported async")
	}
	if got.KeepRecent != 0 {
		t.Errorf("KeepRecent = %d, want 0: the refused request carried every message", got.KeepRecent)
	}
	if len(be.requests) != 1 {
		t.Fatalf("summariser calls = %d, want 1", len(be.requests))
	}
	var reasons []string
	for _, e := range events {
		if e.Phase == EventStart {
			reasons = append(reasons, e.Reason)
		}
	}
	if len(reasons) != 1 || reasons[0] != "history_rejected" {
		t.Fatalf("event reasons = %v, want [history_rejected]", reasons)
	}
	if !strings.Contains(got.ResumeText, "# Resuming from a compaction") {
		t.Fatalf("resume block = %q", got.ResumeText)
	}
}

// TestRejectionOfAnotherKindIsLeftAlone pins that the policy does not invent a
// checkpoint for a request the provider refused for another reason.
func TestRejectionOfAnotherKindIsLeftAlone(t *testing.T) {
	assistantThresholdConfig(t, 0)
	be := &summaryBackend{text: "<summary>continuation</summary>"}
	p := New(Config{Model: "count-test", Backend: be})
	defer p.Close()
	p.profile.Enabled = false
	act := chatHistoryActor(t, 4)

	got, err := p.BeforeStep(context.Background(), act, actor.CheckpointProbe{Rejected: &apierror.HTTPError{
		StatusCode: http.StatusBadRequest,
		Body:       []byte(`{"error":{"code":400,"message":"invalid_request"}}`),
	}})
	if err != nil {
		t.Fatalf("BeforeStep: %v", err)
	}
	if got.Apply {
		t.Fatalf("an unrelated 400 produced a checkpoint: %+v", got)
	}
	if len(be.requests) != 0 {
		t.Fatalf("summariser ran for an unrelated 400: %d calls", len(be.requests))
	}
}

// TestRejectionWithNothingToFoldLeavesTheError pins the empty case: the very
// first call of a conversation is refused and there is no history to summarise,
// so the provider's own error is the answer.
func TestRejectionWithNothingToFoldLeavesTheError(t *testing.T) {
	assistantThresholdConfig(t, 0)
	be := &summaryBackend{text: "<summary>continuation</summary>"}
	p := New(Config{Model: "count-test", Backend: be})
	defer p.Close()
	p.profile.Enabled = false
	act := chatHistoryActor(t, 0)

	got, err := p.BeforeStep(context.Background(), act, actor.CheckpointProbe{Rejected: measuredRejection()})
	if err != nil {
		t.Fatalf("BeforeStep: %v", err)
	}
	if got.Apply {
		t.Fatalf("a checkpoint was applied with no history: %+v", got)
	}
	if len(be.requests) != 0 {
		t.Fatalf("summariser ran with no history: %d calls", len(be.requests))
	}
}

// TestRejectionSummaryFailureLeavesTheError pins that a failed summary does not
// turn into ErrCheckpointRequired: the rejection path is best effort, and the
// caller must keep the provider's message.
func TestRejectionSummaryFailureLeavesTheError(t *testing.T) {
	assistantThresholdConfig(t, 0)
	be := &summaryBackend{text: "<summary>continuation</summary>", err: context.DeadlineExceeded}
	p := New(Config{Model: "count-test", Backend: be})
	defer p.Close()
	p.profile.Enabled = false
	act := chatHistoryActor(t, 3)

	got, err := p.BeforeStep(context.Background(), act, actor.CheckpointProbe{Rejected: measuredRejection()})
	if err != nil {
		t.Fatalf("BeforeStep returned %v, want no error so the provider error survives", err)
	}
	if got.Apply {
		t.Fatalf("a checkpoint was applied after a failed summary: %+v", got)
	}
}
