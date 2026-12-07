package remotecontrol

import (
	"encoding/json"
	"strings"

	"github.com/justwasm/pigasus/internal/core/compaction"
)

// lsTaskStepIndices joins runtime task IDs to the Web UI's trajectory indices.
// Actor global indices and task-N counters are different index spaces.
func lsTaskStepIndices(steps []map[string]any) map[string]int {
	indices := make(map[string]int)
	for i, step := range steps {
		if id := lsBackgroundTaskID(step); id != "" {
			indices[id] = i
		}
	}
	return indices
}

func lsTaskRefsForSteps(tasks []compaction.TaskRef, steps []map[string]any) []compaction.TaskRef {
	indices := lsTaskStepIndices(steps)
	for i := range tasks {
		if index, ok := indices[tasks[i].TaskID]; ok {
			tasks[i].StepIndex = uint32(index)
		}
	}
	return tasks
}

// lsTaskSections keeps finished task output reachable after the runtime removes
// the task from backgroundTasksUpdate, including when a conversation is reopened.
func lsTaskSections(snap lsSnapshot) map[string]any {
	running := make(map[string]bool, len(snap.BackgroundTasks))
	for _, task := range snap.BackgroundTasks {
		running[task.TaskID] = true
	}
	items := []any{}
	for _, step := range snap.Steps {
		id := lsBackgroundTaskID(step)
		if id == "" || running[id] {
			continue
		}
		generic, _ := step["generic"].(map[string]any)
		result, _ := generic["result"].(map[string]any)
		text, _ := result["result"].(string)
		const marker = "Task logs are available at: "
		_, logURI, ok := strings.Cut(text, marker)
		if !ok {
			continue
		}
		if end := strings.IndexAny(logURI, "\r\n"); end >= 0 {
			logURI = logURI[:end]
		}
		logURI = strings.TrimSpace(logURI)
		if logURI == "" {
			continue
		}
		metadata, _ := step["metadata"].(map[string]any)
		call, _ := metadata["toolCall"].(map[string]any)
		argsJSON, _ := call["argumentsJson"].(string)
		var args struct {
			CommandLine string
			ToolSummary string `json:"toolSummary"`
		}
		_ = json.Unmarshal([]byte(argsJSON), &args)
		title := args.ToolSummary
		if title == "" {
			title = args.CommandLine
		}
		if title == "" {
			title = "Background Task"
		}
		header := args.CommandLine
		if header == "" {
			header = title
		}
		// A retained launch record proves only that the task is no longer running,
		// not that its subprocess exited successfully.
		icon := "terminal"
		if lsStepStatusOf(step) == lsStepStatusCanceled {
			icon = "cancel"
		}
		items = append(items, map[string]any{"id": id, "renderInfo": map[string]any{
			"label": title, "icon": icon, "taskView": map[string]any{"header": header, "logUri": logURI},
		}})
	}
	sections := []any{}
	if len(items) > 0 {
		sections = append(sections, map[string]any{"key": "background_tasks", "title": "Background Tasks", "icon": "terminal", "items": items})
	}
	return map[string]any{"accumulatedSections": sections}
}
