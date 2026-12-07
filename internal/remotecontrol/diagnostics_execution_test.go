package remotecontrol

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// snapshotField reads a nested field of the snapshot's data object.
func snapshotField(t *testing.T, data map[string]any, group, key string) map[string]any {
	t.Helper()
	section, ok := data[group].(map[string]any)
	if !ok {
		t.Fatalf("snapshot has no %s object: %v", group, data)
	}
	field, ok := section[key].(map[string]any)
	if !ok {
		t.Fatalf("snapshot %s has no %s object: %v", group, key, section)
	}
	return field
}

// unavailableField reports whether a snapshot field says nobody captured it.
func unavailableField(field map[string]any) bool {
	availability, _ := field["availability"].(map[string]any)
	return availability["status"] == "unavailable"
}

// TestDiagnosticsSnapshotReportsExecutionFacts pins the fields that used to be
// reported as uncaptured unconditionally: a host that reports turn boundaries,
// provider usage and applied checkpoints must have them reach the snapshot.
func TestDiagnosticsSnapshotReportsExecutionFacts(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	d := h.dispatcher
	d.CaptureDiagnosticsExecution("run", DiagnosticsExecution{Kind: DiagnosticsTurnStarted})
	d.CaptureDiagnosticsExecution("run", DiagnosticsExecution{
		Kind:  DiagnosticsUsageReported,
		Usage: &DiagnosticsUsage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120, ReasoningTokens: 5, CachedTokens: 60},
	})
	d.CaptureDiagnosticsExecution("run", DiagnosticsExecution{
		Kind:  DiagnosticsUsageReported,
		Usage: &DiagnosticsUsage{PromptTokens: 30, CompletionTokens: 10, TotalTokens: 40},
		At:    time.Now().UTC(),
	})

	response, _ := diagnosticsTestGET(t, h, "snapshot?conversation=run", http.StatusOK)
	data := diagnosticsTestData(t, response)

	turn := snapshotField(t, data, "summary", "turn")
	if unavailableField(turn) {
		t.Fatalf("turn accounting is still unavailable: %v", turn)
	}
	turnValue := turn["value"].(map[string]any)
	if turnValue["index"] != float64(1) || turnValue["running"] != true {
		t.Fatalf("turn value = %v, want index 1 still running", turnValue)
	}

	// A turn is running and has not failed: the honest answer is "captured,
	// no error", which is not the same as "nobody captured this".
	lastError := snapshotField(t, data, "summary", "lastError")
	if unavailableField(lastError) {
		t.Fatalf("lastError is unavailable although a turn was recorded: %v", lastError)
	}
	if lastError["value"] != nil {
		t.Fatalf("lastError = %v, want nil for a turn that has not failed", lastError["value"])
	}

	context := diagnosticsTestData(t, response)["context"].(map[string]any)
	provider := context["providerUsage"].(map[string]any)
	if unavailableField(provider) {
		t.Fatalf("provider usage is unavailable: %v", provider)
	}
	last := provider["value"].(map[string]any)["usage"].(map[string]any)
	if last["totalTokens"] != float64(40) {
		t.Fatalf("last call usage = %v, want the second call's 40 total tokens", last)
	}

	cumulative := context["cumulativeUsage"].(map[string]any)
	if unavailableField(cumulative) {
		t.Fatalf("cumulative usage is unavailable: %v", cumulative)
	}
	sum := cumulative["value"].(map[string]any)
	if sum["calls"] != float64(2) {
		t.Fatalf("cumulative calls = %v, want 2", sum["calls"])
	}
	if total := sum["usage"].(map[string]any)["totalTokens"]; total != float64(160) {
		t.Fatalf("cumulative total = %v, want 160 (120 + 40)", total)
	}

	// No checkpoint was reported, but a turn was: zero compactions is a fact,
	// not missing evidence.
	compactions := context["compactionEvents"].(map[string]any)
	if unavailableField(compactions) {
		t.Fatalf("compaction accounting is unavailable: %v", compactions)
	}
	if count := compactions["value"].(map[string]any)["count"]; count != float64(0) {
		t.Fatalf("compaction count = %v, want 0", count)
	}
}

// TestDiagnosticsSnapshotReportsFailureAndCompaction pins the two facts that
// explain a failed turn: the error the host saw, and the checkpoint it applied.
func TestDiagnosticsSnapshotReportsFailureAndCompaction(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	d := h.dispatcher
	d.CaptureDiagnosticsExecution("failed", DiagnosticsExecution{Kind: DiagnosticsTurnStarted})
	d.CaptureDiagnosticsExecution("failed", DiagnosticsExecution{
		Kind:       DiagnosticsCompactionApplied,
		Compaction: &DiagnosticsCompaction{Reason: "history_rejected", TokensBefore: 900, TokensAfter: 120, Model: "gpt-test"},
	})
	d.CaptureDiagnosticsExecution("failed", DiagnosticsExecution{
		Kind:   DiagnosticsTurnEnded,
		Status: DiagnosticsTurnFailed,
		Err:    errors.New("gateway: upstream 400: context_length_exceeded"),
	})

	response, _ := diagnosticsTestGET(t, h, "snapshot?conversation=failed", http.StatusOK)
	data := diagnosticsTestData(t, response)

	turn := snapshotField(t, data, "summary", "turn")["value"].(map[string]any)
	if turn["status"] != DiagnosticsTurnFailed || turn["running"] != false {
		t.Fatalf("turn value = %v, want a finished failed turn", turn)
	}
	if _, ok := turn["endedAt"]; !ok {
		t.Fatalf("finished turn has no endedAt: %v", turn)
	}

	lastError := snapshotField(t, data, "summary", "lastError")["value"].(map[string]any)
	if got := lastError["message"]; got != "gateway: upstream 400: context_length_exceeded" {
		t.Fatalf("lastError = %v, want the host's error", got)
	}

	events := diagnosticsTestData(t, response)["context"].(map[string]any)["compactionEvents"].(map[string]any)["value"].(map[string]any)
	if events["count"] != float64(1) {
		t.Fatalf("compaction count = %v, want 1", events["count"])
	}
	first := events["events"].([]any)[0].(map[string]any)
	if first["reason"] != "history_rejected" || first["tokensBefore"] != float64(900) || first["tokensAfter"] != float64(120) {
		t.Fatalf("compaction event = %v", first)
	}
}

// TestDiagnosticsExecutionStaysUnavailableWithoutAHost pins the other side: a
// conversation with no execution reporting keeps saying it was not captured,
// rather than reporting zeros as if they were measured.
func TestDiagnosticsExecutionStaysUnavailableWithoutAHost(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	h.dispatcher.CaptureDiagnosticsPrompt(DiagnosticsPromptCapture{ConversationID: "quiet"})

	response, _ := diagnosticsTestGET(t, h, "snapshot?conversation=quiet", http.StatusOK)
	data := diagnosticsTestData(t, response)
	for _, field := range []map[string]any{
		snapshotField(t, data, "summary", "turn"),
		snapshotField(t, data, "summary", "lastError"),
		snapshotField(t, data, "context", "providerUsage"),
		snapshotField(t, data, "context", "cumulativeUsage"),
		snapshotField(t, data, "context", "compactionEvents"),
	} {
		if !unavailableField(field) {
			t.Fatalf("field was reported without a host reporting it: %v", field)
		}
	}
}

// TestDiagnosticsExecutionEvictsBeyondTheBound pins the memory bound: the
// execution store keeps a fixed number of conversations.
func TestDiagnosticsExecutionEvictsBeyondTheBound(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	for i := range diagnosticsMaxExecutions + 4 {
		h.dispatcher.CaptureDiagnosticsExecution(fmt.Sprint("exec-", i), DiagnosticsExecution{Kind: DiagnosticsTurnStarted})
	}
	if got := len(diagnosticsExecutions.values); got > diagnosticsMaxExecutions {
		t.Fatalf("retained %d execution records, bound is %d", got, diagnosticsMaxExecutions)
	}
}
