package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirehistory"
	"github.com/justwasm/pigasus/internal/features/wirecapture"
	"github.com/justwasm/pigasus/internal/ui/views/debugpanel"
)

// TestLocalTurnEnvCapturesConversation verifies the real TUI environment reaches the backend.
func TestLocalTurnEnvCapturesConversation(t *testing.T) {
	be := &fakeStreamClient{summary: "answer"}
	m := mkCompactNoProgModel(t, be)
	id := m.session.conversationID
	env, cleanup := m.localTurnEnv(context.Background(), "test-model")
	defer cleanup()
	if env.ConversationID != id {
		t.Fatalf("turn conversation ID = %q, want %q", env.ConversationID, id)
	}
	// Switching tabs after snapshotting must not reattribute the old request.
	m.session.conversationID = newConversationID()
	engine := agentturn.NewLocal(func(context.Context, string) (agentturn.Env, func()) { return env, nil })
	defer engine.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	frames, err := engine.Turn(ctx, agentturn.Turn{History: []agentlink.Message{{Role: "user", Content: "original conversation"}}})
	if err != nil {
		t.Fatal(err)
	}
	for frame := range frames {
		if frame.Error != "" {
			t.Fatalf("turn failed: %s", frame.Error)
		}
	}
	calls, _, ok := wirehistory.Shared().Calls(id)
	if !ok || len(calls) != 1 || len(calls[0].Messages) != 1 {
		t.Fatalf("original conversation calls = %+v, found=%v", calls, ok)
	}
	if calls[0].Messages[0].Text != `{"role":"user","content":"original conversation"}` {
		t.Fatalf("provider input was not retained: %+v", calls[0].Messages)
	}
	if calls, _, ok := wirehistory.Shared().Calls(m.session.conversationID); ok {
		t.Fatalf("new tab received original conversation's %d calls", len(calls))
	}
}

// TestManualCompactCapturesActualRequest verifies both tool-backed and tool-free summaries.
func TestManualCompactCapturesActualRequest(t *testing.T) {
	for _, tools := range [][]backend.ToolDecl{nil, {{Name: "search", Description: "find", Parameters: json.RawMessage(`{"type":"object"}`)}}} {
		name := "without-tools"
		if len(tools) > 0 {
			name = "with-tools"
		}
		t.Run(name, func(t *testing.T) {
			be := &fakeStreamClient{summary: "<summary>kept context</summary>"}
			m := mkCompactNoProgModel(t, be)
			m.tools.decls = tools
			m.setSessionMessages([]backend.Message{{Role: "user", Content: "original request"}, {Role: "assistant", Content: "original answer"}})
			id := m.session.conversationID
			if handled, _ := m.handleSlashCommand("/compact"); !handled {
				t.Fatal("/compact was not handled")
			}
			select {
			case result := <-m.compaction.Done():
				if result.Err != nil || result.Cancelled {
					t.Fatalf("compact failed: %+v", result)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("compact did not finish")
			}
			be.mu.Lock()
			req := be.lastRequest
			be.mu.Unlock()
			if req.RequestType != "checkpoint" || len(req.Tools) != len(tools) || len(req.Messages) != 3 {
				t.Fatalf("unexpected compaction backend request: %+v", req)
			}
			calls, _, ok := wirehistory.Shared().Calls(id)
			if !ok || len(calls) != 1 {
				t.Fatalf("manual compact calls = %d, found=%v", len(calls), ok)
			}
			want := wirehistory.New()
			want.Record(id, wirecapture.Input(req))
			wantCalls, _, _ := want.Calls(id)
			got := calls[0]
			if got.System.Digest != wantCalls[0].System.Digest || got.Tools.Digest != wantCalls[0].Tools.Digest || len(got.Messages) != 3 {
				t.Fatalf("manual compact capture does not match actual provider input: %+v", got)
			}
			for i, msg := range got.Messages {
				if msg.Digest != wantCalls[0].Messages[i].Digest {
					t.Errorf("captured message %d did not match backend input", i)
				}
			}
			if got.Kind != wirehistory.KindCheckpoint {
				t.Fatalf("manual compact kind = %q, want explicitly tagged checkpoint", got.Kind)
			}
		})
	}
}

// TestDebugWireHistoryFollowsCurrentConversation verifies the host seam through rendered output.
func TestDebugWireHistoryFollowsCurrentConversation(t *testing.T) {
	m := mkCompactNoProgModel(t, &fakeStreamClient{})
	m.viewport.width, m.viewport.height = 120, 24
	idA, idB := m.session.conversationID, newConversationID()
	for id, model := range map[string]string{idA: "history-model-a", idB: "history-model-b"} {
		wirehistory.Shared().Record(id, wirehistory.Input{
			Model: model, Tools: []string{"search"}, Messages: [][2]string{{"user", model}},
		})
	}
	panel := m.debugPanel()
	panel.SetView(debugpanel.ViewWireHistory)
	for _, tc := range []struct {
		id, want, reject string
	}{
		{idA, "history-model-a", "history-model-b"},
		{idB, "history-model-b", "history-model-a"},
		{newConversationID(), "No retained model calls for this conversation yet.", "history-model-"},
	} {
		m.session.conversationID = tc.id
		if m.debugPanel() != panel {
			t.Fatal("switching conversations rebuilt the debug panel")
		}
		rendered := ansi.Strip(strings.Join(panel.Lines(), "\n"))
		if !strings.Contains(rendered, tc.want) || strings.Contains(rendered, tc.reject) {
			t.Fatalf("history did not follow current conversation %q: want %q, reject %q:\n%s", tc.id, tc.want, tc.reject, rendered)
		}
	}
}
