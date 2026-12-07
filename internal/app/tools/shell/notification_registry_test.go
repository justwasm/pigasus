package shell

import (
	"path/filepath"
	"testing"
	"time"

	taskregistry "github.com/justwasm/pigasus/internal/app/task"
)

// TestBackgroundNotificationsUseCapturedRegistry covers command and cron notices.
func TestBackgroundNotificationsUseCapturedRegistry(t *testing.T) {
	for _, kind := range []string{"completion", "cancellation", "timeout", "cron"} {
		t.Run(kind, func(t *testing.T) {
			owner := taskregistry.New()
			notifications := make(chan taskregistry.TaskNotification, 4)
			owner.SetNotifier(func(n taskregistry.TaskNotification) { notifications <- n })
			global := make(chan TaskNotification, 4)
			prev := SetTaskNotifier(func(n TaskNotification) { global <- n })
			t.Cleanup(func() { SetTaskNotifier(prev) })
			task := &BackgroundTask{registry: owner, id: "owned-" + kind + "/task-1", finished: make(chan struct{})}
			switch kind {
			case "completion", "cancellation":
				task.killed = kind == "cancellation"
				task.NotifyCompletion()
			case "timeout":
				armNotificationTimeoutAfter(task, time.Millisecond, 1)
			case "cron":
				var err error
				task, err = StartScheduledTask(ScheduledTaskOptions{
					TaskRegistry: owner, ConvID: "owned-cron", TaskID: "task-1",
					Home: t.TempDir(), LogPath: filepath.Join(t.TempDir(), "cron.log"),
					Prompt: "cron result", CronExpr: "@every 1ms", MaxIterations: 1,
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _, _ = task.Kill() })
			}
			select {
			case n := <-notifications:
				if n.TaskID != task.id {
					t.Fatalf("notification belongs to %q, want %q", n.TaskID, task.id)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("owner did not receive its notification")
			}
			select {
			case n := <-global:
				t.Fatalf("owned notification leaked to global listener: %+v", n)
			default:
			}
			owner.SetNotifier(nil)
			task.NotifyCompletion()
			select {
			case n := <-global:
				t.Fatalf("closed owner leaked late result to global listener: %+v", n)
			default:
			}
		})
	}
}

// TestTimerConditionsStayInOwningRegistry prevents another tab canceling a timer.
func TestTimerConditionsStayInOwningRegistry(t *testing.T) {
	owners := []*taskregistry.Registry{taskregistry.New(), taskregistry.New()}
	timers := make([]*BackgroundTask, len(owners))
	for i, owner := range owners {
		owner.SetNotifier(func(taskregistry.TaskNotification) {})
		task, err := StartScheduledTask(ScheduledTaskOptions{
			TaskRegistry: owner, ConvID: t.Name(), TaskID: []string{"first", "second"}[i],
			Home: t.TempDir(), LogPath: filepath.Join(t.TempDir(), "timer.log"),
			Duration: time.Hour, Prompt: "fallback", TimerCondition: "any",
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = task.Kill() })
		timers[i] = task
	}
	NotifyTask(TaskNotification{TaskID: "legacy/result", Body: "unrelated"})
	for _, timer := range timers {
		if timer.HasCompleted() {
			t.Fatal("legacy notification canceled an owned session timer")
		}
	}
	NotifyTaskForRegistry(owners[0], TaskNotification{TaskID: "first/result", Body: "finished"})
	if !timers[0].HasCompleted() {
		t.Fatal("owner's timer was not canceled by its local notification")
	}
	if timers[1].HasCompleted() {
		t.Fatal("notification canceled another session's timer")
	}
}
