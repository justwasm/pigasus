package rchost

import (
	"strings"
	"testing"

	"github.com/justwasm/pigasus/actor"
)

// TestPromptDiagnosticsWireFlattensTheProjection pins the wiring layer between
// the host's model call and the request-history view: tools are one ordered
// unit, messages keep their order, and roles survive.
func TestPromptDiagnosticsWireFlattensTheProjection(t *testing.T) {
	req := actor.GenerateRequest{
		Model:        "test-model",
		SystemPrompt: "you are a test",
		Tools: []actor.ToolDefinition{
			{Name: "read_file", Description: "Read a file", Parameters: map[string]any{"type": "object"}},
			{Name: "run_command", Description: "Run a command", Parameters: map[string]any{"type": "object"}},
		},
		Messages: []actor.ConversationMessage{
			{Role: actor.RoleUser, Content: "hello"},
			{Role: actor.RoleAssistant, Content: "hi"},
		},
	}
	model, system, tools, messages := promptDiagnosticsWire("conv", req)

	if model != "test-model" || system != "you are a test" {
		t.Fatalf("model=%q system=%q", model, system)
	}
	if len(tools) != 2 || !strings.HasPrefix(tools[0], "read_file") || !strings.HasPrefix(tools[1], "run_command") {
		t.Fatalf("tool declarations lost their order or names: %q", tools)
	}
	if len(messages) != 2 || messages[0][0] != "user" || messages[1][0] != "assistant" {
		t.Fatalf("messages = %v", messages)
	}
	if !strings.Contains(messages[0][1], "hello") {
		t.Fatalf("message body was not serialised: %q", messages[0][1])
	}
}

// TestPromptDiagnosticsWireWithoutTools preserves empty declarations without guessing intent.
func TestPromptDiagnosticsWireWithoutTools(t *testing.T) {
	_, _, tools, _ := promptDiagnosticsWire("conv", actor.GenerateRequest{Model: "m", SystemPrompt: "summarise"})
	if len(tools) != 0 {
		t.Fatalf("a request without tools produced %d declarations", len(tools))
	}
}
