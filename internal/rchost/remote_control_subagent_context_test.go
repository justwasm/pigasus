package rchost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

type childContextHost struct{ requests chan interaction.Request }

// Ask captures the actual child's permission request without approving execution.
func (h *childContextHost) Ask(ctx context.Context, req interaction.Request) (interaction.Answer, error) {
	select {
	case h.requests <- req:
		return interaction.Answer{}, nil
	case <-ctx.Done():
		return interaction.Answer{}, ctx.Err()
	}
}

type childContextBackend struct{ results chan string }

// Stream scripts only model responses; the host still launches and executes real actors and tools.
func (b *childContextBackend) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	child := false
	for _, msg := range req.Messages {
		if msg.Role == "user" && strings.Contains(msg.Content, "child permission probe") {
			child = true
		}
		if msg.Role == "tool" {
			if msg.Name == "run_command" {
				select {
				case b.results <- msg.Content:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			out := make(chan backend.StreamChunk, 1)
			out <- backend.StreamChunk{Text: "finished", Done: true}
			close(out)
			return out, nil
		}
	}
	call := backend.ToolCall{ID: "launch", Name: "invoke_subagent", Arguments: json.RawMessage(`{"TypeName":"self","Role":"Permission tester","Prompt":"child permission probe","Workspace":"inherit"}`)}
	if child {
		call = backend.ToolCall{ID: "child-command", Name: "run_command", Arguments: json.RawMessage(`{"CommandLine":"printf child-permission","WaitMsBeforeAsync":1000,"toolSummary":"Permission probe"}`)}
	}
	out := make(chan backend.StreamChunk, 1)
	out <- backend.StreamChunk{ToolCalls: []backend.ToolCall{call}, Done: true}
	close(out)
	return out, nil
}

func TestWebSubagentPermissionContextSurvivesParentTurn(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", agentDir)
	t.Setenv("OPENAGY_CONFIG_HOME", t.TempDir())
	// Use object rules to avoid depending on shorthand parsing in this wiring test.
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"permissions":{"allow":[{"tool":"invoke_subagent","pattern":"*"}],"ask":[{"tool":"run_command","pattern":"*"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	provider := &childContextBackend{results: make(chan string, 1)}
	bridge := newRemoteSubagentBackend(RemoteCascadeOptions{Backend: provider, Workspace: t.TempDir(), AgentDir: agentDir})
	registry, _ := bridge.owner("parent-permission")
	defer registry.Close()
	host := &childContextHost{requests: make(chan interaction.Request, 1)}
	ctx, cancel := context.WithTimeout(interaction.WithHost(context.Background(), host), 10*time.Second)
	defer cancel()
	sess, err := bridge.SessionFactory(ctx, cascades.Prompt{Model: "mock-model", ConversationID: "parent-permission"}, cascades.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	events := make(chan remotecontrol.SessionEvent, 128)
	if _, err := sess.Send(ctx, "Launch the permission tester", events); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-host.requests:
		if req.Kind != interaction.KindPermission || req.ToolName != "run_command" || req.Target != "printf child-permission" {
			t.Fatalf("unexpected request: %+v", req)
		}
	case <-ctx.Done():
		t.Fatal("child permission never reached the inherited web host")
	}
	select {
	case result := <-provider.results:
		if !strings.Contains(result, "Permission prompt for action 'run_command'") || !strings.Contains(result, "was denied") {
			t.Fatalf("command was not denied: %s", result)
		}
	case <-ctx.Done():
		t.Fatal("child never received the denied tool result")
	}
}
