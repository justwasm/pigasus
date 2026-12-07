package convstore

import (
	"strings"
	"testing"
)

func TestContextTurnsKeepsPairedToolsAndCheckpointBoundary(t *testing.T) {
	c := &Conversation{Steps: []Step{
		{Idx: 0, Type: StepUserInput, Text: "folded request"},
		{Idx: 1, Type: StepToolCall, ToolName: "read_file", ToolArgs: `{}`, ToolResult: "folded output"},
		{Idx: 2, Type: StepCheckpoint, Summary: "preserve the original task", UserRequests: []string{"folded request"}, IncludedEnd: 2},
		{Idx: 3, Type: StepModelResponse, Text: "checking"},
		{Idx: 4, Type: StepToolCall, Status: 3, ToolName: "run_command", ToolArgs: `{"CommandLine":"go test"}`, ToolResult: "FAIL\nTaskId: real-task\n"},
		{Idx: 5, Type: StepModelResponse, Text: "I will fix the failure"},
	}}
	turns := c.ContextTurns()
	if len(turns) != 4 || !strings.Contains(turns[0].Text, "preserve the original task") {
		t.Fatalf("checkpoint replay = %+v", turns)
	}
	if turns[2] != (ChatTurn{Role: "tool", ToolID: "stored_4", ToolName: "run_command", ToolArgs: c.Steps[4].ToolArgs, Text: c.Steps[4].ToolResult}) {
		t.Fatalf("tool evidence changed: %+v", turns[2])
	}
	if prose := c.ChatTurns(); len(prose) != 3 {
		t.Fatalf("legacy prose-only replay changed: %+v", prose)
	}
}

func TestContextTurnsPreservesRawStoredToolResult(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	const result = "Command exited with code 1.\n\nCommand output:\nFAIL: regression\nTaskId: verify-17\n"
	if err := SaveConversation("raw-result", "", []Step{{
		Idx: 0, Type: StepToolCall, Status: 3, ToolName: "run_command", ToolArgs: `{}`, ToolResult: result,
	}}); err != nil {
		t.Fatal(err)
	}
	conv, err := LoadConversation(FindConversation("raw-result"))
	if err != nil {
		t.Fatal(err)
	}
	if conv.Steps[0].ToolResult != "FAIL: regression\nTaskId: verify-17" {
		t.Fatalf("display result changed: %q", conv.Steps[0].ToolResult)
	}
	turns := conv.ContextTurns()
	if len(turns) != 1 || turns[0].Text != result {
		t.Fatalf("replay lost raw command status: %+v", turns)
	}
}

func TestContextTurnsPreservesLegacyRenderResult(t *testing.T) {
	const result = "The command exited with code 1.\nOutput:\nFAIL\n"
	render := encodeProtoField(10, 2, encodeProtoField(1, 2, []byte(result)))
	c := &Conversation{Steps: []Step{{
		Type: StepToolCall, Status: 3, ToolName: "run_command", ToolArgs: `{}`,
		ToolResult: "FAIL", RawRenderInfo: render,
	}}}
	turns := c.ContextTurns()
	if len(turns) != 1 || turns[0].Text != result {
		t.Fatalf("legacy render status lost: %+v", turns)
	}
}

func TestContextTurnsRejectsNonObjectToolArguments(t *testing.T) {
	for _, args := range []string{"null", "[]", `"text"`, "42", "true"} {
		t.Run(args, func(t *testing.T) {
			c := &Conversation{Steps: []Step{{
				Type: StepToolCall, Status: 3, ToolName: "legacy", ToolArgs: args, ToolResult: "recorded output",
			}}}
			turns := c.ContextTurns()
			if len(turns) != 1 || turns[0].Role != "assistant" || !strings.Contains(turns[0].Text, args) || !strings.Contains(turns[0].Text, "recorded output") {
				t.Fatalf("non-object arguments became a native tool call: %+v", turns)
			}
		})
	}
}

func TestContextTurnsPreservesUnknownAndLegacyToolEvidence(t *testing.T) {
	c := &Conversation{Steps: []Step{
		{Idx: 0, Type: StepUserInput, Text: "verify"},
		{Idx: 1, Type: StepToolCall, Status: 2, ToolName: "run_command"},
		{Idx: 2, Type: StepToolCall, Status: 3, ToolName: "read_file", ToolArgs: `{}`, ToolResult: ""},
		{Idx: 3, Type: StepToolCall, Status: 3, ToolName: "legacy", ToolArgs: "not JSON", ToolResult: "actual legacy output"},
		{Idx: 4, Type: StepToolCall, ToolArgs: `{}`, ToolResult: "opaque"},
	}}
	turns := c.ContextTurns()
	if len(turns) != 4 {
		t.Fatalf("replay = %+v", turns)
	}
	if turns[1].Role != "tool" || turns[1].ToolArgs != "{}" || !strings.Contains(turns[1].Text, "Do not assume success") {
		t.Fatalf("missing result was treated as success: %+v", turns[1])
	}
	if turns[2].Role != "tool" || turns[2].Text != "" {
		t.Fatalf("a completed empty result was changed: %+v", turns[2])
	}
	if turns[3].Role != "assistant" || !strings.Contains(turns[3].Text, "not JSON") || !strings.Contains(turns[3].Text, "actual legacy output") {
		t.Fatalf("legacy tool evidence was lost: %+v", turns[3])
	}
}
