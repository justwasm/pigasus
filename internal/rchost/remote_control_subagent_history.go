package rchost

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/justwasm/pigasus/internal/app/subagenttools"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/remotecontrol"
)

// The native runtime owns these checkpoints and transcripts. Reading them here
// makes retained children discoverable before their parent starts another turn;
// it never starts an actor or changes the runtime's files.
func (b *remoteSubagentBackend) persistedSubagentSessions(includeSteps bool) map[string]remotecontrol.SubagentSession {
	out := map[string]remotecontrol.SubagentSession{}
	if b.agentDir == "" {
		return out
	}
	dir := filepath.Join(b.agentDir, "subagents")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var meta subagenttools.CheckpointMeta
		if json.Unmarshal(raw, &meta) != nil || meta.ParentID == "" || meta.ConversationID == "" || entry.Name() != meta.ConversationID+".meta.json" {
			continue
		}
		state := meta.State
		if state == "" || state == subagenttools.StateRunning || state == subagenttools.StateCanceling {
			state = subagenttools.StateStopped
		}
		snap := remotecontrol.SubagentSession{
			ConversationID: meta.ConversationID, ParentID: meta.ParentID,
			TypeName: meta.TypeName, Role: meta.Role, Model: meta.Model,
			State: state, StartedAt: meta.StartedAt, UpdatedAt: meta.LastActivityAt,
			StepCount: meta.StepCount,
		}
		if snap.UpdatedAt.IsZero() {
			snap.UpdatedAt = meta.EndedAt
		}
		if snap.UpdatedAt.IsZero() {
			snap.UpdatedAt = snap.StartedAt
		}
		if meta.Worktree != "" {
			snap.WorkspaceURI = (&url.URL{Scheme: "file", Path: meta.Worktree}).String()
		}
		if includeSteps {
			snap.Steps = webSubagentTranscriptSteps(filepath.Join(dir, meta.ConversationID+".jsonl"))
			if len(snap.Steps) == 0 {
				snap.Steps = webSubagentTaskSteps(meta.ConversationID, &taskregistry.Task{Prompt: meta.Prompt, Output: meta.Output, Tools: meta.ToolsUsed, Steps: meta.Steps}, false)
			}
		}
		out[snap.ConversationID] = snap
	}
	return out
}

func webSubagentRoot(id string, sessions map[string]remotecontrol.SubagentSession) string {
	seen := map[string]bool{}
	for !seen[id] {
		seen[id] = true
		child, ok := sessions[id]
		if !ok || child.ParentID == "" {
			return id
		}
		id = child.ParentID
	}
	return "" // Corrupt parent links must not loop forever or invent a root.
}

func webSubagentUserStep(text string) map[string]any {
	return map[string]any{"type": 14, "status": 3, "userInput": map[string]any{"items": []any{map[string]any{"text": text}}}}
}

func webSubagentTextStep(text string, running bool) map[string]any {
	status := 3
	if running {
		status = 8
	}
	return map[string]any{"type": 15, "status": status, "plannerResponse": map[string]any{"response": text}}
}

func webSubagentToolStep(id, name string, args map[string]any, output string, running bool) map[string]any {
	status := 3
	if running {
		status = 2
	}
	if args == nil {
		args = map[string]any{}
	}
	return map[string]any{"type": 132, "status": status,
		"generic":  map[string]any{"args": args, "result": map[string]any{"result": output}},
		"metadata": map[string]any{"toolCall": map[string]any{"id": id, "name": name}}}
}

func webSubagentTaskSteps(id string, task *taskregistry.Task, running bool) []map[string]any {
	var steps []map[string]any
	if task.Prompt != "" {
		steps = append(steps, webSubagentUserStep(task.Prompt))
	}
	// While running, Steps contains tool starts. At completion it also contains
	// assistant first lines, so only names attested by Tools are tool calls.
	toolNames := map[string]bool{}
	for _, name := range task.Tools {
		toolNames[name] = true
	}
	toolIndex := 0
	for _, text := range task.Steps {
		name := strings.SplitN(text, "(", 2)[0]
		if !running && !toolNames[name] {
			continue
		}
		output := text
		if toolIndex < len(task.StepOutputs) {
			output = task.StepOutputs[toolIndex]
		}
		steps = append(steps, webSubagentToolStep(fmt.Sprintf("%s-%d", id, toolIndex), name, nil, output, running && toolIndex >= len(task.StepOutputs)))
		toolIndex++
	}
	if task.Output != "" {
		steps = append(steps, webSubagentTextStep(task.Output, running))
	}
	return steps
}

// Decode the runtime's JSONL envelope to preserve message order, full assistant
// text, tool arguments and matching results across all completed child turns.
func webSubagentTranscriptSteps(path string) []map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	var steps []map[string]any
	calls := map[string]map[string]any{}
	for {
		var line struct {
			Message subagenttools.SubagentMessage `json:"message"`
		}
		if err := decoder.Decode(&line); err != nil {
			if err != io.EOF {
				return nil // A concurrent replacement will be retried next snapshot.
			}
			return steps
		}
		msg := line.Message
		switch {
		case msg.Role == "user":
			steps = append(steps, webSubagentUserStep(msg.Content))
		case msg.Role == "assistant" && msg.ToolName != "":
			var args map[string]any
			_ = json.Unmarshal([]byte(msg.Content), &args)
			step := webSubagentToolStep(msg.ToolCallID, msg.ToolName, args, "", false)
			steps = append(steps, step)
			calls[msg.ToolCallID] = step
		case msg.Role == "assistant" && msg.Content != "":
			steps = append(steps, webSubagentTextStep(msg.Content, false))
		case msg.Role == "toolResult":
			if step := calls[msg.ToolCallID]; step != nil {
				step["generic"].(map[string]any)["result"] = map[string]any{"result": msg.Content}
			}
		}
	}
}
