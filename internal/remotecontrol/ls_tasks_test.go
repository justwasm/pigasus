package remotecontrol

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/dynamicpb"
)

func TestLSTasksMapRuntimeIndexAndCancelProcess(t *testing.T) {
	const conv = "tasks-step-index-regression"
	t.Cleanup(func() { shell.KillConversationTasks(conv) })
	ctx := actor.ContextWithToolStepIndex(context.Background(), 57)
	command := &shell.RunCommand{Workspace: t.TempDir(), Home: t.TempDir(), ConversationID: conv}
	result, err := command.Run(ctx, json.RawMessage(`{"CommandLine":"printf 'task-live-output\\n'; sleep 30", "WaitMsBeforeAsync":50,"toolSummary":"Task index regression"}`))
	if err != nil {
		t.Fatal(err)
	}
	launch, ok := result.(string)
	if !ok || launch == "" {
		t.Fatalf("missing launch acknowledgement: %#v", result)
	}
	d, err := NewDispatcher(Config{Session: NewSessionState("test")})
	if err != nil {
		t.Fatal(err)
	}
	lsStartConversation(t, d, conv)
	traj := d.trajectories.Get(conv)
	traj.Append(lsUserInputStep("launch a background command"))
	index := traj.Append(lsToolCallStep("run_command", `{"CommandLine":"sleep 30","toolSummary":"Task index regression"}`, launch))
	snap := traj.Snapshot()
	if len(snap.BackgroundTasks) != 1 {
		t.Fatalf("running tasks=%d", len(snap.BackgroundTasks))
	}
	task := snap.BackgroundTasks[0]
	if task.StepIndex != uint32(index) {
		t.Fatalf("task stepIndex=%d, trajectory index=%d", task.StepIndex, index)
	}
	if _, err := lsCancelCall(t, d, "CancelCascadeSteps", map[string]any{"cascadeId": conv, "stepIndices": []int{index}}); err != nil {
		t.Fatal(err)
	}
	if got := len(traj.Snapshot().BackgroundTasks); got != 0 {
		t.Fatalf("running tasks after cancel=%d", got)
	}
	finished := traj.Snapshot()
	codec, err := lsproto.Shared()
	if err != nil {
		t.Fatal(err)
	}
	frame, _ := json.Marshal(lsAgentStateFrame(finished))
	body, err := codec.EncodeResponse("StreamAgentStateUpdates", frame)
	if err != nil {
		t.Fatal(err)
	}
	md, _ := codec.OutputMessage("StreamAgentStateUpdates")
	wire := dynamicpb.NewMessage(md)
	if err := proto.Unmarshal(body, wire); err != nil {
		t.Fatal(err)
	}
	update := wire.Get(fdByName(md, "update")).Message()
	sectionsUpdate := update.Get(fdByName(update.Descriptor(), "accumulated_sections_update")).Message()
	sections := sectionsUpdate.Get(fdByName(sectionsUpdate.Descriptor(), "accumulated_sections")).List()
	if sections.Len() != 1 {
		t.Fatalf("finished sections=%d, frame=%s", sections.Len(), frame)
	}
	section := sections.Get(0).Message()
	items := section.Get(fdByName(section.Descriptor(), "items")).List()
	if items.Len() != 1 {
		t.Fatalf("finished items=%d", items.Len())
	}
	item := items.Get(0).Message()
	if got := item.Get(fdByName(item.Descriptor(), "id")).String(); got != task.TaskID {
		t.Fatalf("finished task id=%s, want %s", got, task.TaskID)
	}
	info := item.Get(fdByName(item.Descriptor(), "render_info")).Message()
	view := info.Get(fdByName(info.Descriptor(), "task_view")).Message()
	logURI := view.Get(fdByName(view.Descriptor(), "log_uri")).String()
	if logURI != task.LogURI {
		t.Fatalf("finished log URI=%s, want %s", logURI, task.LogURI)
	}
}

func TestLSTaskHistoryRehydratesFromLaunchResult(t *testing.T) {
	step := lsToolCallStep("run_command", `{"CommandLine":"echo done","toolSummary":"Print result"}`, shell.TaskLaunchResult(time.Now(), "stored-conv", "task-19", "/tmp/task-19.log"))
	sections := lsTaskSections(lsSnapshot{Steps: []map[string]any{step}})["accumulatedSections"].([]any)
	if len(sections) != 1 {
		t.Fatalf("sections=%v", sections)
	}
	item := sections[0].(map[string]any)["items"].([]any)[0].(map[string]any)
	if icon := item["renderInfo"].(map[string]any)["icon"]; icon != "terminal" {
		t.Fatalf("launch history must not imply a successful exit: %v", icon)
	}
}

func TestLSTaskOutputIsReadableWhileRunning(t *testing.T) {
	const conv = "tasks-live-log-regression"
	t.Cleanup(func() { shell.KillConversationTasks(conv) })
	command := &shell.RunCommand{Workspace: t.TempDir(), Home: t.TempDir(), ConversationID: conv}
	if _, err := command.Run(context.Background(), json.RawMessage(`{"CommandLine":"printf 'visible-before-exit\\n'; sleep 30","WaitMsBeforeAsync":50}`)); err != nil {
		t.Fatal(err)
	}
	refs := shell.RunningTaskSnapshots(conv)
	if len(refs) != 1 {
		t.Fatalf("running tasks=%d", len(refs))
	}
	data, err := os.ReadFile(refs[0].LogURI[len("file://"):])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "visible-before-exit") {
		t.Fatalf("running task log = %q", data)
	}
	d, err := NewDispatcher(Config{Session: NewSessionState("test")})
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"uri": refs[0].LogURI})
	answer, err := d.DispatchDirect(context.Background(), "ReadFile", string(payload))
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(answer), &read); err != nil {
		t.Fatal(err)
	}
	content, err := base64.StdEncoding.DecodeString(read.Content)
	if err != nil || !strings.Contains(string(content), "visible-before-exit") {
		t.Fatalf("ReadFile live task output = %q, err=%v", content, err)
	}
}

func TestLSTaskCompletionStreamsHistoryWithoutTrajectoryChange(t *testing.T) {
	const conv = "tasks-completion-stream-regression"
	t.Cleanup(func() { shell.KillConversationTasks(conv) })
	command := &shell.RunCommand{Workspace: t.TempDir(), Home: t.TempDir(), ConversationID: conv}
	result, err := command.Run(context.Background(), json.RawMessage(`{"CommandLine":"sleep 1; printf done","WaitMsBeforeAsync":50}`))
	if err != nil {
		t.Fatal(err)
	}
	launch, ok := result.(string)
	if !ok {
		t.Fatalf("launch=%#v", result)
	}
	d, err := NewDispatcher(Config{Session: NewSessionState("test")})
	if err != nil {
		t.Fatal(err)
	}
	d.trajectories.Get(conv).Append(lsToolCallStep("run_command", `{"CommandLine":"sleep 1; printf done"}`, launch))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sawRunning, sawFinished := false, false
	payload, _ := json.Marshal(map[string]any{"conversationId": conv})
	handled, err := d.DispatchStream(ctx, "StreamAgentStateUpdates", string(payload), func(raw json.RawMessage) error {
		var frame struct {
			Update struct {
				BackgroundTasksUpdate struct {
					TotalLength int `json:"totalLength"`
				} `json:"backgroundTasksUpdate"`
				AccumulatedSectionsUpdate struct {
					Sections []struct {
						Key string `json:"key"`
					} `json:"accumulatedSections"`
				} `json:"accumulatedSectionsUpdate"`
			} `json:"update"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			return err
		}
		if frame.Update.BackgroundTasksUpdate.TotalLength > 0 {
			sawRunning = true
		}
		for _, section := range frame.Update.AccumulatedSectionsUpdate.Sections {
			if section.Key == "background_tasks" && sawRunning {
				sawFinished = true
				cancel()
			}
		}
		return nil
	})
	if !handled || err != nil || !sawRunning || !sawFinished {
		t.Fatalf("handled=%v err=%v running=%v finished=%v", handled, err, sawRunning, sawFinished)
	}
}
