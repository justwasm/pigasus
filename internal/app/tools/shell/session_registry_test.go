package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/tools"
)

// waitRegistryState waits for the asynchronous producer to publish its terminal state.
func waitRegistryState(t *testing.T, reg *taskregistry.Registry, id string, want taskregistry.State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, row := range reg.List() {
			if row.ID == id && row.State == want {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("task %s = %+v, want %s", id, reg.List(), want)
}

func TestSessionShellRegistries(t *testing.T) {
	regs := []*taskregistry.Registry{taskregistry.New(), taskregistry.New()}
	for i, reg := range regs {
		conv := fmt.Sprintf("%s-%d-%d", t.Name(), i, time.Now().UnixNano())
		runner := &RunCommand{Workspace: t.TempDir(), Home: t.TempDir(), ConversationID: conv, TaskRegistry: reg}
		for j, command := range []string{"sleep 30", "sleep 0.05; exit 0", "sleep 0.05; exit 7"} {
			args, _ := json.Marshal(map[string]any{"command": command, "is_daemon": true})
			if _, err := runner.Run(context.Background(), args); err != nil {
				t.Fatal(err)
			}
			id := fmt.Sprintf("%s/task-%d", conv, j+1)
			bg, ok := FindBackgroundTask(id)
			if !ok {
				t.Fatal("missing background task")
			}
			t.Cleanup(func() { _, _ = bg.Kill() })
			// Rebinding the tool must not change the registry captured by a live task.
			runner.TaskRegistry = regs[1-i]
			if bg.registry != reg {
				t.Fatal("task did not capture owning registry")
			}
			runner.TaskRegistry = reg
			want := taskregistry.StateDone
			if j == 0 {
				waitRegistryState(t, reg, id, taskregistry.StateRunning)
				if !reg.Kill(id) {
					t.Fatal("registry kill failed")
				}
				want = taskregistry.StateKilled
			} else if j == 2 {
				want = taskregistry.StateFailed
			}
			waitRegistryState(t, reg, id, want)
			if regs[1-i].Get(id) != nil || tools.SharedTaskRegistry().Get(id) != nil {
				t.Fatalf("task %s leaked", id)
			}
		}
	}
}

func TestSessionTimerRegistries(t *testing.T) {
	regs := []*taskregistry.Registry{taskregistry.New(), taskregistry.New()}
	for i, reg := range regs {
		for _, mode := range []string{"fire", "kill", "invalid-cron"} {
			conv := fmt.Sprintf("%s-%d-%s-%d", t.Name(), i, mode, time.Now().UnixNano())
			opts := ScheduledTaskOptions{Home: t.TempDir(), ConvID: conv, TaskID: "task-1", TaskRegistry: reg, Duration: 20 * time.Millisecond}
			if mode == "kill" {
				opts.Duration = time.Hour
			}
			if mode == "invalid-cron" {
				opts.Duration = 0
				opts.CronExpr = "invalid"
			}
			bg, err := StartScheduledTask(opts)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = bg.Kill() })
			want := taskregistry.StateDone
			if mode == "kill" {
				waitRegistryState(t, reg, bg.id, taskregistry.StateRunning)
				if !reg.Kill(bg.id) {
					t.Fatal("registry kill failed")
				}
				want = taskregistry.StateKilled
			} else if mode == "invalid-cron" {
				want = taskregistry.StateFailed
			}
			waitRegistryState(t, reg, bg.id, want)
			if regs[1-i].Get(bg.id) != nil || tools.SharedTaskRegistry().Get(bg.id) != nil {
				t.Fatalf("timer %s leaked", bg.id)
			}
		}
	}
}

func TestInstantExitBeforeRegistryRegistration(t *testing.T) {
	for _, command := range []string{"exit 0", "exit 7"} {
		t.Run(command, func(t *testing.T) {
			owner := taskregistry.New()
			id := fmt.Sprintf("%s-%d/task-1", t.Name(), time.Now().UnixNano())
			bg, err := backgroundTasks.start(t.TempDir(), id, "", command, DefaultShellArgv(command), 0, owner)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = bg.Kill() })
			select {
			case <-bg.finished:
			case <-time.After(5 * time.Second):
				t.Fatal("instant command did not finish")
			}
			// Force completion publication before the row exists, then register.
			updateShellBackgroundTaskCompletion(bg, bg.err)
			registerShellBackgroundTask(bg, command)
			want := taskregistry.StateDone
			if command == "exit 7" {
				want = taskregistry.StateFailed
			}
			rows := owner.List()
			if len(rows) != 1 || rows[0].State != want || rows[0].EndedAt.IsZero() {
				t.Fatalf("completed task registered incorrectly: %+v", rows)
			}
			if len(owner.Active()) != 0 {
				t.Fatal("completed task appears active")
			}
			if tools.SharedTaskRegistry().Get(id) != nil {
				t.Fatal("task leaked globally")
			}
		})
	}
}
