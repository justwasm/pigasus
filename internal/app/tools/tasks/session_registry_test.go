package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/tools"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
)

func TestTaskControlsRespectCapturedRegistry(t *testing.T) {
	ctx := context.Background()
	regs := []*taskregistry.Registry{taskregistry.New(), taskregistry.New()}
	ids := make([]string, len(regs))
	for i, reg := range regs {
		conv := fmt.Sprintf("%s-%d-%d", t.Name(), i, time.Now().UnixNano())
		runner := &shell.RunCommand{Workspace: t.TempDir(), Home: t.TempDir(), ConversationID: conv, TaskRegistry: reg}
		if _, err := runner.Run(ctx, json.RawMessage(`{"command":"read value; echo received:$value; sleep 30","is_daemon":true}`)); err != nil {
			t.Fatal(err)
		}
		ids[i] = conv + "/task-1"
		bg, ok := shell.FindBackgroundTask(ids[i])
		if !ok {
			t.Fatal("missing shell task")
		}
		t.Cleanup(func() { _, _ = bg.Kill() })
	}
	for i, reg := range regs {
		own, foreign := ids[i], ids[1-i]
		manager := &ManageTask{TaskRegistry: reg}
		result, err := manager.Run(ctx, json.RawMessage(`{"action":"list"}`))
		if err != nil {
			t.Fatal(err)
		}
		if text := fmt.Sprint(result); !strings.Contains(text, own) || strings.Contains(text, foreign) {
			t.Fatalf("incorrect scoped listing: %s", text)
		}
		for _, action := range []string{"status", "kill", "send_input"} {
			args, _ := json.Marshal(map[string]string{"action": action, "id": foreign, "input": "wrong"})
			if _, err := manager.Run(ctx, args); err == nil {
				t.Fatalf("foreign %s permitted", action)
			}
		}
		for _, control := range []tools.Tool{&CommandStatus{TaskRegistry: reg}, &SendCommandInput{TaskRegistry: reg}} {
			args, _ := json.Marshal(map[string]string{"id": foreign, "input": "wrong"})
			if _, err := control.Run(ctx, args); err == nil {
				t.Fatalf("foreign %s permitted", control.Name())
			}
			args, _ = json.Marshal(map[string]string{"id": own, "input": "hello"})
			if _, err := control.Run(ctx, args); err != nil {
				t.Fatalf("owned %s failed: %v", control.Name(), err)
			}
		}
		args, _ := json.Marshal(map[string]string{"action": "status", "id": own})
		if _, err := manager.Run(ctx, args); err != nil {
			t.Fatal(err)
		}
	}
	// Nil binding preserves global compatibility for both listing and lookup.
	legacy := &ManageTask{}
	result, err := legacy.Run(ctx, json.RawMessage(`{"action":"list"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if !strings.Contains(fmt.Sprint(result), id) {
			t.Fatal("legacy listing omitted task")
		}
		args, _ := json.Marshal(map[string]string{"id": id})
		if _, err := (&CommandStatus{}).Run(ctx, args); err != nil {
			t.Fatal(err)
		}
	}
	for i, reg := range regs {
		args, _ := json.Marshal(map[string]string{"action": "kill", "id": ids[i]})
		if _, err := (&ManageTask{TaskRegistry: reg}).Run(ctx, args); err != nil {
			t.Fatal(err)
		}
	}
}
