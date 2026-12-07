package rchost

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

// usageBackend answers one turn with text and a usage block, so the session's
// usage reporting has a real provider fact to forward.
type usageBackend struct{}

func (usageBackend) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	out := make(chan backend.StreamChunk, 2)
	out <- backend.StreamChunk{Text: "hello"}
	out <- backend.StreamChunk{Done: true, Meta: &backend.ChunkMeta{PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18}}
	close(out)
	return out, nil
}

// executionRecorder collects the execution facts a host reports, in order.
type executionRecorder struct {
	mu     sync.Mutex
	events []remotecontrol.DiagnosticsExecution
}

func (r *executionRecorder) observe(_ string, ev remotecontrol.DiagnosticsExecution) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *executionRecorder) kinds() []remotecontrol.DiagnosticsExecutionKind {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]remotecontrol.DiagnosticsExecutionKind, 0, len(r.events))
	for _, ev := range r.events {
		out = append(out, ev.Kind)
	}
	return out
}

func (r *executionRecorder) find(kind remotecontrol.DiagnosticsExecutionKind) (remotecontrol.DiagnosticsExecution, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range r.events {
		if ev.Kind == kind {
			return ev, true
		}
	}
	return remotecontrol.DiagnosticsExecution{}, false
}

// TestSessionReportsExecutionFacts pins the host half of the diagnostics seam:
// a web turn reports that it started, the usage the provider returned for its
// model call, and how it ended. Without this the /debug/ snapshot can only say
// those facts were never captured.
func TestSessionReportsExecutionFacts(t *testing.T) {
	recorder := &executionRecorder{}
	opts := RemoteCascadeOptions{
		Backend:          usageBackend{},
		Workspace:        t.TempDir(),
		AgentDir:         t.TempDir(),
		ObserveExecution: recorder.observe,
	}
	session, err := NewRemoteCascadeSession(opts)(context.Background(), cascades.Prompt{Model: "mock-model", ConversationID: "exec-conversation"}, cascades.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	events := make(chan remotecontrol.SessionEvent, 256)
	go func() {
		for range events {
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := session.Send(ctx, "hello", events); err != nil {
		t.Fatalf("send: %v", err)
	}
	close(events)

	start, ok := recorder.find(remotecontrol.DiagnosticsTurnStarted)
	if !ok || start.Kind != remotecontrol.DiagnosticsTurnStarted {
		t.Fatalf("no turn-start fact was reported: %v", recorder.kinds())
	}
	usage, ok := recorder.find(remotecontrol.DiagnosticsUsageReported)
	if !ok {
		t.Fatalf("no usage fact was reported: %v", recorder.kinds())
	}
	if usage.Usage == nil || usage.Usage.TotalTokens != 18 || usage.Usage.PromptTokens != 11 || usage.Usage.CompletionTokens != 7 {
		t.Fatalf("usage fact = %+v, want the backend's 11/7/18", usage.Usage)
	}
	end, ok := recorder.find(remotecontrol.DiagnosticsTurnEnded)
	if !ok {
		t.Fatalf("no turn-end fact was reported: %v", recorder.kinds())
	}
	if end.Status != remotecontrol.DiagnosticsTurnCompleted || end.Err != nil {
		t.Fatalf("turn-end fact = %+v, want a completed turn", end)
	}
	if kinds := recorder.kinds(); kinds[0] != remotecontrol.DiagnosticsTurnStarted {
		t.Fatalf("first fact was %v, want turn start before anything else", kinds[0])
	}
}

// refusingBackend fails the turn the way an upstream rejection does, so the
// session has a failure to report.
type refusingBackend struct{}

func (refusingBackend) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	return nil, context.DeadlineExceeded
}

// TestSessionReportsAFailedTurnEnd pins that a turn which never produced an
// answer is reported as failed, with the error the host saw, instead of being
// silently dropped.
func TestSessionReportsAFailedTurnEnd(t *testing.T) {
	recorder := &executionRecorder{}
	opts := RemoteCascadeOptions{
		Backend:          refusingBackend{},
		Workspace:        t.TempDir(),
		AgentDir:         t.TempDir(),
		ObserveExecution: recorder.observe,
	}
	session, err := NewRemoteCascadeSession(opts)(context.Background(), cascades.Prompt{Model: "mock-model", ConversationID: "exec-failed"}, cascades.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	events := make(chan remotecontrol.SessionEvent, 256)
	go func() {
		for range events {
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Send reports a turn's failure through SessionEventError, not through its
	// return value; what matters here is the fact the host recorded.
	if _, err := session.Send(ctx, "hello", events); err != nil {
		t.Fatalf("send: %v", err)
	}
	close(events)

	end, ok := recorder.find(remotecontrol.DiagnosticsTurnEnded)
	if !ok {
		t.Fatalf("no turn-end fact was reported: %v", recorder.kinds())
	}
	if end.Status == remotecontrol.DiagnosticsTurnCompleted {
		t.Fatalf("turn-end fact = %+v, want a non-completed status", end)
	}
	if end.Err == nil {
		t.Fatal("turn-end fact carries no error for a failed turn")
	}
}
