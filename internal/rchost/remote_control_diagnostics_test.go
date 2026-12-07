package rchost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
	"github.com/justwasm/pigasus/remotetransport"
)

// diagnosticsChildBackend runs a real child actor with deterministic model responses.
type diagnosticsChildBackend struct{ childEntered chan struct{} }

// Stream launches one child from the parent and finishes both without executing shell tools.
func (b *diagnosticsChildBackend) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	chunk := backend.StreamChunk{Text: "done", Done: true}
	child, launched := false, false
	for _, message := range req.Messages {
		child = child || message.Role == "user" && strings.Contains(message.Content, "diagnostics child probe")
		launched = launched || message.Role == "tool"
	}
	if child {
		select {
		case b.childEntered <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	} else if !launched {
		chunk = backend.StreamChunk{Done: true, ToolCalls: []backend.ToolCall{{ID: "launch", Name: "invoke_subagent", Arguments: json.RawMessage(`{"TypeName":"self","Role":"Diagnostics probe","Prompt":"diagnostics child probe","Workspace":"inherit"}`)}}}
	}
	out := make(chan backend.StreamChunk, 1)
	out <- chunk
	close(out)
	return out, nil
}

func TestDiagnosticsChildCannotOverwriteParentProjection(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", agentDir)
	t.Setenv("OPENAGY_CONFIG_HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"permissions":{"allow":[{"tool":"invoke_subagent","pattern":"*"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var captures []actor.GenerateRequest
	be := &diagnosticsChildBackend{childEntered: make(chan struct{}, 1)}
	bridge := newRemoteSubagentBackend(RemoteCascadeOptions{
		Backend: be, Workspace: t.TempDir(), AgentDir: agentDir,
		ObserveRequest: func(id string, req actor.GenerateRequest, contextWindow int) {
			mu.Lock()
			defer mu.Unlock()
			captures = append(captures, req)
		},
	})
	registry, _ := bridge.owner("diagnostics-parent")
	defer registry.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := bridge.SessionFactory(ctx, cascades.Prompt{Model: "mock-model", ConversationID: "diagnostics-parent"}, cascades.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err := session.Send(ctx, "Launch the diagnostic child", make(chan remotecontrol.SessionEvent, 128)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-be.childEntered:
	case <-ctx.Done():
		t.Fatal("child did not reach its provider")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(captures) != 2 {
		t.Fatalf("captured %d calls, want only the parent's two calls", len(captures))
	}
	for _, capture := range captures {
		for _, message := range capture.Messages {
			if message.Role == actor.RoleUser && strings.Contains(message.Content, "diagnostics child probe") {
				t.Fatal("child prompt was attributed to its parent")
			}
		}
	}
}

type diagnosticsExecutionBackend struct{ entered chan struct{} }

// Stream signals after the host observer ran, then completes the actual actor call.
func (b *diagnosticsExecutionBackend) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	select {
	case b.entered <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	out := make(chan backend.StreamChunk, 1)
	out <- backend.StreamChunk{Text: "done", Done: true}
	close(out)
	return out, nil
}

func TestDiagnosticsExecutionCaptureOverHTTP(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	t.Setenv("OPENAGY_CONFIG_HOME", t.TempDir())
	old := BackendPickerErr
	entered := make(chan struct{}, 1)
	BackendPickerErr = func(string) (backend.Client, error) {
		return &diagnosticsExecutionBackend{entered: entered}, nil
	}
	t.Cleanup(func() { BackendPickerErr = old })
	raw, _, _, err := buildWebDispatcher(t.TempDir(), "127.0.0.1:0", remotecontrol.NewSessionState("test"), "", false, false)
	if err != nil {
		t.Fatal(err)
	}
	d := raw.(*remotecontrol.Dispatcher)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, call := range []struct{ method, body string }{
		{"StartCascade", `{"cascadeId":"diagnostics-http"}`},
		{"SendUserCascadeMessage", `{"cascadeId":"diagnostics-http","items":[{"text":"actual host projection probe"}]}`},
	} {
		if _, err := d.DispatchDirect(ctx, call.method, call.body); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("host did not enter the execution provider")
	}
	handler, err := remotetransport.NewHandler(d, remotetransport.TCPConfig{CSRFToken: diagnosticsTestToken, DiagnosticsHandler: diagnosticsHandlerForDispatcher(d)})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	get := func(path string) map[string]any {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/__agy/api/diagnostics/v1/"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+diagnosticsTestToken)
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status=%d, error=%v, body=%s", path, response.StatusCode, err, body)
		}
		var envelope struct{ Data map[string]any }
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.Data == nil {
			t.Fatalf("GET %s returned no data: %s", path, body)
		}
		return envelope.Data
	}
	projection := get("prompt?conversation=diagnostics-http")
	history, ok := projection["history"].([]any)
	if !ok || len(history) == 0 {
		t.Fatalf("execution prompt history missing: %v", projection)
	}
	id := history[len(history)-1].(map[string]any)["bodyId"].(string)
	body := get("body?conversation=diagnostics-http&id=" + id)
	if !strings.Contains(body["text"].(string), "actual host projection probe") {
		t.Fatalf("HTTP evidence did not come from the executed turn: %v", body)
	}
	snapshot := get("snapshot?conversation=diagnostics-http")
	contextFacts := snapshot["context"].(map[string]any)
	for _, key := range []string{"activeTokens", "contextWindow", "occupancy"} {
		fact := contextFacts[key].(map[string]any)
		if value, ok := fact["value"].(float64); !ok || value <= 0 {
			t.Fatalf("executed context fact %s is unavailable: %v", key, fact)
		}
	}
	if !strings.Contains(contextFacts["contextWindow"].(map[string]any)["source"].(string), "fallback") {
		t.Fatalf("effective window lost its fallback provenance: %v", contextFacts)
	}
}

func TestDiagnosticsImageContextIsUnavailable(t *testing.T) {
	capture := promptDiagnosticsCapture("images", actor.GenerateRequest{Messages: []actor.ConversationMessage{{Role: actor.RoleUser, Content: "image prompt", Images: []actor.ImagePart{{}}}}}, 100)
	if capture.ActiveTokens != nil || capture.ContextWindow == nil || *capture.ContextWindow != 100 {
		t.Fatalf("image context was fabricated or its budget was lost: %+v", capture)
	}
}

func TestDiagnosticsObserverFailureDoesNotFailGeneration(t *testing.T) {
	mock := actor.NewMockProvider()
	mock.EnqueueResponse("still runs")
	provider := &observingProvider{Provider: mock, conversationID: "one", observe: func(string, actor.GenerateRequest, int) { panic("diagnostic failure") }}
	stream, err := provider.Generate(context.Background(), actor.GenerateRequest{Model: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	chunk, err := stream.Recv()
	if err != nil || chunk.Delta != "still runs" {
		t.Fatalf("generation was interrupted by diagnostics: %+v, %v", chunk, err)
	}
}
