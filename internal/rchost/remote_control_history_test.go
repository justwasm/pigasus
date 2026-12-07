package rchost

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

func TestSeedCascadeHistoryPreservesOrderedToolExchanges(t *testing.T) {
	act, err := actor.Spawn(actor.Config{ID: "history-test", Default: actor.TurnConfig{Provider: actor.NewMockProvider()}})
	if err != nil {
		t.Fatal(err)
	}
	defer act.Close()
	seedCascadeHistory(act, []cascades.HistoryTurn{
		{Role: "user", Text: "fix and verify"},
		{Role: "assistant", Text: "checking"},
		{Role: "tool", ToolID: "stored_2", ToolName: "run_command", ToolArgs: `{"CommandLine":"go test"}`, Text: "FAIL\nTaskId: actual-17\n"},
		{Role: "assistant", Text: "fixing"},
		{Role: "tool", ToolID: "stored_4", ToolName: "read_file", ToolArgs: `{}`, Text: "source code"},
		{Role: "assistant", Text: "retry next"},
		{Role: "user", Text: "continue"},
		{Role: "assistant", Text: "continuing"},
	})
	got := act.Trajectory().ToConversationMessages()
	want := []actor.ConversationMessage{
		{Role: actor.RoleUser, Content: "fix and verify"},
		{Role: actor.RoleAssistant, Content: "checking"},
		{Role: actor.RoleAssistant, ToolCalls: []actor.ToolCall{{ID: "stored_2", Name: "run_command", Input: `{"CommandLine":"go test"}`}}},
		{Role: actor.RoleTool, ToolCallID: "stored_2", ToolName: "run_command", Content: "FAIL\nTaskId: actual-17\n"},
		{Role: actor.RoleAssistant, Content: "fixing"},
		{Role: actor.RoleAssistant, ToolCalls: []actor.ToolCall{{ID: "stored_4", Name: "read_file", Input: `{}`}}},
		{Role: actor.RoleTool, ToolCallID: "stored_4", ToolName: "read_file", Content: "source code"},
		{Role: actor.RoleAssistant, Content: "retry next"},
		{Role: actor.RoleUser, Content: "continue"},
		{Role: actor.RoleAssistant, Content: "continuing"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("replayed messages = %#v, want %#v", got, want)
	}
}

// historyCaptureBackend observes the actual provider request, not just UI state.
type historyCaptureBackend struct {
	requests []backend.StreamRequest
}

// Stream records messages and answers without executing any tools or network IO.
func (b *historyCaptureBackend) Stream(_ context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	b.requests = append(b.requests, req)
	ch := make(chan backend.StreamChunk, 1)
	ch <- backend.StreamChunk{Text: "continued", Done: true}
	close(ch)
	return ch, nil
}

func TestWebConversationReplaysToolEvidenceToBackendAfterRestart(t *testing.T) {
	const toolResult = "Command exited with code 1.\n\nCommand output:\nFAIL: regression; TaskId: real-19\n"
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	be := &historyCaptureBackend{}
	factory := NewRemoteCascadeSession(RemoteCascadeOptions{Backend: be, Workspace: t.TempDir(), AgentDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := convstore.SaveConversation("wire-history", "", []convstore.Step{
		{Idx: 0, Type: convstore.StepUserInput, Text: "fix it"},
		{Idx: 1, Type: convstore.StepToolCall, Status: 3, ToolName: "run_command", ToolArgs: `{"CommandLine":"go test"}`, ToolResult: toolResult},
		{Idx: 2, Type: convstore.StepModelResponse, Text: "verification failed"},
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		// Rebuild the dispatcher and session to model restarting the Web host.
		d, err := remotecontrol.NewDispatcher(remotecontrol.Config{
			Session:        remotecontrol.NewSessionState("test"),
			MessageBackend: &remotecontrol.ActorBackend{SessionFactory: factory},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.DispatchDirect(ctx, "SendUserCascadeMessage", `{"cascadeId":"wire-history","items":[{"text":"continue"}]}`); err != nil {
			t.Fatal(err)
		}
		if len(be.requests) != i+1 {
			t.Fatalf("model requests = %d, want %d", len(be.requests), i+1)
		}
		messages := be.requests[i].Messages
		found := false
		for j, message := range messages {
			if message.Role != "tool" || message.Content != toolResult {
				continue
			}
			found = true
			if j == 0 || message.ToolCallID != "stored_1" || len(messages[j-1].ToolCalls) != 1 || messages[j-1].ToolCalls[0].ID != message.ToolCallID {
				t.Fatalf("unpaired tool result on backend request: %+v", messages)
			}
		}
		if !found || messages[len(messages)-1].Content != "continue" {
			t.Fatalf("provider lost tool evidence or new prompt: %+v", messages)
		}
	}
}
