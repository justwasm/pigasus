package rchost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/app/subagenttools"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/remotecontrol"
)

// writeWebSubagentHistory writes the native runtime's checkpoint and JSONL format.
func writeWebSubagentHistory(t *testing.T, dir string, meta subagenttools.CheckpointMeta, messages []subagenttools.SubagentMessage) {
	t.Helper()
	subdir := filepath.Join(dir, "subagents")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subdir, meta.ConversationID+".meta.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var transcript strings.Builder
	encoder := json.NewEncoder(&transcript)
	for _, message := range messages {
		if err := encoder.Encode(map[string]any{"message": message}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(subdir, meta.ConversationID+".jsonl"), []byte(transcript.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestWebSubagentHistoryRestoresTranscript verifies opening children before a new parent turn.
func TestWebSubagentHistoryRestoresTranscript(t *testing.T) {
	dir := t.TempDir()
	started := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	writeWebSubagentHistory(t, dir, subagenttools.CheckpointMeta{
		ConversationID: "child", ParentID: "parent", TypeName: "research", Role: "Inspect source",
		State: subagenttools.StateRunning, StartedAt: started, Worktree: filepath.Join(dir, "space here"),
	}, []subagenttools.SubagentMessage{
		{Role: "user", Content: "Inspect the complete source"},
		{Role: "assistant", Content: `{"Path":"/workspace/source.go"}`, ToolName: "read_file", ToolCallID: "read-1"},
		{Role: "toolResult", Content: "complete tool result", ToolCallID: "read-1"},
		{Role: "assistant", Content: "First line\nComplete final answer"},
	})
	writeWebSubagentHistory(t, dir, subagenttools.CheckpointMeta{
		ConversationID: "grandchild", ParentID: "child", State: subagenttools.StateIdle,
		Prompt: "Nested task", Output: "Nested answer", StartedAt: started,
	}, nil)
	bridge := newRemoteSubagentBackend(RemoteCascadeOptions{AgentDir: dir})
	sessions := map[string]remotecontrol.SubagentSession{}
	for _, session := range bridge.SubagentSessions() {
		sessions[session.ConversationID] = session
	}
	if len(sessions) != 2 {
		t.Fatalf("restored sessions = %+v", sessions)
	}
	child := sessions["child"]
	if child.State != subagenttools.StateStopped || child.RootID != "parent" || child.ParentID != "parent" {
		t.Fatalf("stale running child was not restored as stopped: %+v", child)
	}
	if !strings.Contains(child.WorkspaceURI, "space%20here") || !child.UpdatedAt.Equal(started) {
		t.Fatalf("workspace/timestamp lost: %+v", child)
	}
	if len(child.Steps) != 3 {
		t.Fatalf("restored transcript = %+v", child.Steps)
	}
	tool := child.Steps[1]["generic"].(map[string]any)
	if tool["args"].(map[string]any)["Path"] != "/workspace/source.go" || tool["result"].(map[string]any)["result"] != "complete tool result" {
		t.Fatalf("tool arguments/result lost: %+v", tool)
	}
	if child.Steps[2]["plannerResponse"].(map[string]any)["response"] != "First line\nComplete final answer" {
		t.Fatal("restored answer was truncated")
	}
	if nested := sessions["grandchild"]; nested.RootID != "parent" || len(nested.Steps) != 2 {
		t.Fatalf("nested checkpoint fallback lost: %+v", nested)
	}
	if !bridge.StopSubagent("child") || bridge.StopSubagent("unknown") {
		t.Fatal("stored child cancellation did not distinguish unknown sessions")
	}
}

// TestWebSubagentConcurrentTaskSnapshots exercises reads while a child emits progress.
func TestWebSubagentConcurrentTaskSnapshots(t *testing.T) {
	bridge := newRemoteSubagentBackend(RemoteCascadeOptions{})
	registry, tasks := bridge.owner("parent")
	defer registry.Close()
	child := subagenttools.NewChild("child", "self", "Inspect", "", func() {})
	child.ParentID = "parent"
	registry.Add(child)
	tasks.Register(&taskregistry.Task{ID: "child", Prompt: "Inspect", State: taskregistry.StateRunning})
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 1000; i++ {
			tasks.Update("child", func(task *taskregistry.Task) {
				task.Output = "streamed answer"
				task.Steps = append(task.Steps, "read_file(path)")
				task.StepOutputs = append(task.StepOutputs, "source text")
				task.LastActivityAt = time.Now()
			})
		}
	}()
	close(start)
	for i := 0; i < 100; i++ {
		sessions := bridge.SubagentSessions()
		if len(sessions) != 1 || len(sessions[0].Steps) == 0 {
			t.Errorf("lost active session: %+v", sessions)
			break
		}
	}
	wg.Wait()
	if sessions := bridge.SubagentSessions(); sessions[0].Steps[len(sessions[0].Steps)-1]["plannerResponse"].(map[string]any)["response"] != "streamed answer" {
		t.Fatal("final progress was lost")
	}
}

// TestWebSubagentRootRejectsCycles avoids inventing roots for corrupt parent links.
func TestWebSubagentRootRejectsCycles(t *testing.T) {
	if root := webSubagentRoot("a", map[string]remotecontrol.SubagentSession{
		"a": {ParentID: "b"}, "b": {ParentID: "a"},
	}); root != "" {
		t.Fatalf("cyclic root = %q", root)
	}
}

// TestWebSubagentSummariesDoNotLoadTranscripts keeps listing independent of transcript size and validity.
func TestWebSubagentSummariesDoNotLoadTranscripts(t *testing.T) {
	dir := t.TempDir()
	writeWebSubagentHistory(t, dir, subagenttools.CheckpointMeta{
		ConversationID: "child", ParentID: "parent", Role: "Inspect source", State: subagenttools.StateIdle, StepCount: 17,
	}, []subagenttools.SubagentMessage{{Role: "user", Content: "Full prompt"}, {Role: "assistant", Content: "Full answer"}})
	bridge := newRemoteSubagentBackend(RemoteCascadeOptions{AgentDir: dir})
	summaries := bridge.SubagentSummaries()
	if len(summaries) != 1 || summaries[0].StepCount != 17 || len(summaries[0].Steps) != 0 || summaries[0].Role != "Inspect source" {
		t.Fatalf("summary loaded transcript or lost metadata: %+v", summaries)
	}
	details := bridge.SubagentSessions()
	if len(details) != 1 || len(details[0].Steps) != 2 {
		t.Fatalf("detail reader lost transcript: %+v", details)
	}
	// Detail corruption must not make a valid retained child disappear from listings.
	if err := os.WriteFile(filepath.Join(dir, "subagents", "child.jsonl"), []byte("broken transcript"), 0o600); err != nil {
		t.Fatal(err)
	}
	if next := bridge.SubagentSummaries(); len(next) != 1 || next[0].StepCount != 17 || len(next[0].Steps) != 0 {
		t.Fatalf("summary depends on transcript: %+v", next)
	}
}
