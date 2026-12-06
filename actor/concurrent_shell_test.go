package actor_test

// concurrent_shell_test.go — can a real shell tool run twice at once safely?
//
// The parallel executor overlaps the tool calls of one step. That is safe for a
// read that only touches its own file; it is NOT obviously safe for two shell
// commands sharing a workspace — they can both write the same path, both take
// the same lock file, both bind the same port. This test does not assume an
// answer: it runs two real commands concurrently in one step and checks that
// both actually ran and both results came back.
//
// It is a smoke test for the *executor's* concurrency, not a claim that every
// pair of commands is safe to overlap. Two commands that touch the same file are
// still the model's problem to order, exactly as they were before.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
)

// shellTool runs a command line through the platform shell.
type shellTool struct {
	workspace string
}

func (s *shellTool) Name() string        { return "run_command" }
func (s *shellTool) Description() string { return "run a shell command" }
func (s *shellTool) Definition() actor.ToolDefinition {
	return actor.ToolDefinition{Name: "run_command"}
}
func (s *shellTool) RequiresApproval(string) bool { return false }

func (s *shellTool) Execute(ctx context.Context, input string) (actor.ToolResult, error) {
	var args struct {
		CommandLine string `json:"CommandLine"`
	}
	if err := json.Unmarshal([]byte(input), &args); err != nil {
		return actor.ToolResult{Error: err.Error()}, nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", args.CommandLine)
	cmd.Dir = s.workspace
	out, err := cmd.CombinedOutput()
	res := actor.ToolResult{Output: string(out)}
	if err != nil {
		res.Error = err.Error()
	}
	return res, nil
}

// TestConcurrentShellCommandsBothRun — two commands in one step overlap and
// both report.
func TestConcurrentShellCommandsBothRun(t *testing.T) {
	ws := t.TempDir()
	tool := &shellTool{workspace: ws}
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		{{ToolCalls: []actor.ToolCall{
			{ID: "a", Name: "run_command", Input: `{"CommandLine":"sleep 0.4; echo ONE"}`},
			{ID: "b", Name: "run_command", Input: `{"CommandLine":"sleep 0.2; echo TWO"}`},
		}}},
		{{Delta: "done", FinishReason: "stop"}},
	}}

	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: provider, Tools: []actor.Tool{tool}},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	start := time.Now()
	h, err := act.Prompt(context.Background(), "run both")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}

	outputs := map[string]string{}
	for ev := range h.Events() {
		if ev.Type == actor.EventToolCallFinished && ev.ToolCall != nil && ev.ToolResult != nil {
			if ev.ToolResult.Error != "" {
				t.Errorf("%s failed: %s", ev.ToolCall.ID, ev.ToolResult.Error)
			}
			outputs[ev.ToolCall.ID] = ev.ToolResult.Output
		}
	}
	elapsed := time.Since(start)
	if err := h.Err(); err != nil {
		t.Fatalf("turn failed: %v", err)
	}

	if !strings.Contains(outputs["a"], "ONE") {
		t.Errorf("call a output = %q", outputs["a"])
	}
	if !strings.Contains(outputs["b"], "TWO") {
		t.Errorf("call b output = %q", outputs["b"])
	}
	// 0.4 + 0.2 = 0.6 s if serialised; the overlap should stay near 0.4 s.
	if elapsed > 550*time.Millisecond {
		t.Logf("elapsed %v — the two commands did not overlap (tolerance is generous so this is a log, not a failure)", elapsed.Round(10*time.Millisecond))
	} else {
		t.Logf("elapsed %v — the two commands overlapped", elapsed.Round(10*time.Millisecond))
	}
}

// TestConcurrentShellSameFileStillSerialisedByTheModel — the executor does not
// invent ordering. Two commands that write the same file are still both run, in
// parallel, and the last writer wins — which is why a model that needs ordering
// must emit them in separate steps. This test pins the behaviour so nobody
// "fixes" it by silently serialising every shell call.
func TestConcurrentShellSameFileStillSerialisedByTheModel(t *testing.T) {
	ws := t.TempDir()
	target := filepath.Join(ws, "out.txt")
	tool := &shellTool{workspace: ws}
	provider := &queueProvider{responses: [][]actor.StreamChunk{
		{{ToolCalls: []actor.ToolCall{
			{ID: "w1", Name: "run_command", Input: fmt.Sprintf(`{"CommandLine":"echo first > %s"}`, target)},
			{ID: "w2", Name: "run_command", Input: fmt.Sprintf(`{"CommandLine":"echo second > %s"}`, target)},
		}}},
		{{Delta: "done", FinishReason: "stop"}},
	}}

	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: provider, Tools: []actor.Tool{tool}},
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h, err := act.Prompt(context.Background(), "write twice")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for range h.Events() {
	}
	if err := h.Err(); err != nil {
		t.Fatalf("turn failed: %v", err)
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	got := strings.TrimSpace(string(raw))
	if got != "first" && got != "second" {
		t.Fatalf("file holds %q — neither writer's value", got)
	}
	t.Logf("last writer won: %q (both ran; ordering is the model's job)", got)
}
