package checkpoint

import (
	"encoding/json"
	"testing"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/compaction"
)

func TestEstimateProjectionTokensMatchesPolicy(t *testing.T) {
	req := actor.GenerateRequest{
		SystemPrompt: "system prompt",
		Messages: []actor.ConversationMessage{
			{Role: actor.RoleUser, Content: "user message"},
			{Role: actor.RoleAssistant, ToolCalls: []actor.ToolCall{{ID: "call", Name: "test", Input: `{"path":"a"}`}}},
			{Role: actor.RoleTool, Content: "tool result", ToolCallID: "call"},
		},
		Tools: []actor.ToolDefinition{{Name: "test", Parameters: map[string]any{"type": "object"}}},
	}
	declarations, err := json.Marshal(req.Tools)
	if err != nil {
		t.Fatal(err)
	}
	want := compaction.TranscriptTokens(toBackend(req.Messages)) + compaction.ContextOverheadTokens(req.SystemPrompt, declarations)
	got, complete := EstimateProjectionTokens(req)
	if got != want || !complete {
		t.Fatalf("estimate = %d, %v; want %d, true", got, complete, want)
	}
	policy := &Policy{cfg: Config{SystemPrompt: req.SystemPrompt, ToolDeclarations: declarations}}
	if projected := policy.projected(actor.CheckpointProbe{}, actor.CheckpointView{Pending: req.Messages}); projected != got {
		t.Fatalf("policy estimate %d differs from diagnostics %d", projected, got)
	}
	req.Messages[0].Images = []actor.ImagePart{{}}
	if _, complete := EstimateProjectionTokens(req); complete {
		t.Fatal("image cost was reported as a complete text estimate")
	}
	req.Messages[0].Images = nil
	req.Tools[0].Parameters = map[string]any{"invalid": make(chan int)}
	if _, complete := EstimateProjectionTokens(req); complete {
		t.Fatal("unencodable declarations were reported as complete")
	}
}
