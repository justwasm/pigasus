package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// notificationEchoEngine makes the delivered model context observable in a reply.
type notificationEchoEngine struct{}

// Turn echoes only the task-result marker from the latest delivered notice.
func (*notificationEchoEngine) Turn(_ context.Context, turn agentturn.Turn) (<-chan agentlink.Frame, error) {
	var reply string
	for _, message := range turn.History {
		for _, line := range strings.Split(message.Content, "\n") {
			if strings.Contains(line, "OWNER-") {
				reply = line
			}
		}
	}
	frames := make(chan agentlink.Frame, 1)
	frames <- agentlink.Frame{Kind: agentlink.KindResult, Result: &agentlink.Result{Reply: reply}}
	close(frames)
	return frames, nil
}

// Close releases no resources in the controlled engine.
func (*notificationEchoEngine) Close() error { return nil }

// countSystemNotices counts persisted notifications, excluding the assistant's replies.
func countSystemNotices(steps []convstore.Step, marker string) int {
	count := 0
	for _, step := range steps {
		if step.Type == convstore.StepSystemNotice && strings.Contains(step.Text, marker) {
			count++
		}
	}
	return count
}

// TestEmbeddedTaskNotificationsStayWithOwner covers rendered replies and persisted notices.
func TestEmbeddedTaskNotificationsStayWithOwner(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	prev := shell.SetTaskNotifier(nil)
	t.Cleanup(func() { shell.SetTaskNotifier(prev) })
	host := terminalapp.NewModel(nil, terminalapp.Options{})
	host.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	events := make(chan terminalapp.HostedMsg, 64)
	roots := make([]*EmbeddedModel, 2)
	for i, id := range []string{"first", "second"} {
		root, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(root.Close)
		root.turn.SetEngine(&notificationEchoEngine{})
		root.SetSend(func(msg tea.Msg) { events <- terminalapp.HostedMsg{ID: id, Msg: msg} })
		if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: id, Title: id, Model: root.RootModel}); err != nil {
			t.Fatal(err)
		}
		roots[i] = root
	}

	for _, source := range []string{"schedule", "command", "subagent", "catchup"} {
		for i, root := range roots {
			marker := fmt.Sprintf("OWNER-%d-%s-RESULT", i, source)
			host.Update(tea.KeyPressMsg{Code: rune('1' + (1 - i)), Mod: tea.ModAlt})
			switch source {
			case "schedule":
				task, err := shell.StartScheduledTask(shell.ScheduledTaskOptions{
					TaskRegistry: root.tasks.reg,
					Home:         t.TempDir(),
					ConvID:       root.session.conversationID,
					TaskID:       fmt.Sprintf("task-isolation-%d", i),
					Prompt:       marker,
					LogPath:      filepath.Join(t.TempDir(), "timer.log"),
					Duration:     10 * time.Millisecond,
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _, _ = task.Kill() })
			case "command":
				command := &shell.RunCommand{
					Workspace: t.TempDir(), Home: t.TempDir(),
					ConversationID: root.session.conversationID, TaskRegistry: root.tasks.reg,
				}
				args, err := json.Marshal(map[string]any{
					"command": "sleep 0.05; printf " + marker, "wait_ms_before_async": 1,
				})
				if err != nil {
					t.Fatal(err)
				}
				result, err := command.Run(context.Background(), args)
				if err != nil || !strings.Contains(fmt.Sprint(result), "background task") {
					t.Fatalf("command did not background: result=%v, err=%v", result, err)
				}
			case "subagent":
				if !root.ensureSubagentRegistry().NotifyParent("child-"+marker, marker) {
					t.Fatal("child result did not reach its parent")
				}
			case "catchup":
				if err := shell.AddActiveSchedule("", root.session.conversationID, shell.PersistedSchedule{
					TaskID: "task-expired", Prompt: marker, DurationSec: 1,
					CreatedAt: time.Now().Add(-time.Hour), TargetTime: time.Now().Add(-time.Minute),
				}); err != nil {
					t.Fatal(err)
				}
				root.restoreActiveSchedules(nil, root.session.conversationID)
			}
			deadline := time.After(2 * time.Second)
		waitNotification:
			for {
				select {
				case event := <-events:
					if _, ok := event.Msg.(taskNotificationMsg); !ok {
						continue
					}
					_, cmd := host.Update(event)
					if cmd == nil {
						t.Fatal("notification did not start a follow-up")
					}
					batch, ok := cmd().(tea.BatchMsg)
					if !ok || len(batch) == 0 {
						t.Fatal("notification did not return a stream command")
					}
					// Run only the controlled stream, not credential refresh or
					// recurring animation commands. Its result enters the host.
					host.Update(batch[0]())
					break waitNotification
				case <-deadline:
					t.Fatal("background result did not wake its host")
				}
			}
			// Inspect the non-owner first so a baseline failure shows leakage,
			// not merely that the expected owner is missing its reply.
			for _, j := range []int{1 - i, i} {
				host.Update(tea.KeyPressMsg{Code: rune('1' + j), Mod: tea.ModAlt})
				frame := ansi.Strip(host.View().Content)
				if strings.Contains(frame, marker) != (i == j) {
					t.Fatalf("task owner=%d, visible tab=%d: result ownership mismatch:\n%s", i, j, frame)
				}
			}
		}
	}
	for i, root := range roots {
		root.session.writer.drain()
		history, err := convstore.LoadConversation(convstore.FindConversation(root.session.conversationID))
		if err != nil {
			t.Fatalf("load history for tab %d: %v", i, err)
		}
		for _, source := range []string{"schedule", "command", "subagent", "catchup"} {
			for owner := range roots {
				marker := fmt.Sprintf("OWNER-%d-%s-RESULT", owner, source)
				want := 0
				if i == owner {
					want = 1
				}
				if got := countSystemNotices(history.Steps, marker); got != want {
					t.Fatalf("tab %d history has %d notices for %q, want %d", i, got, marker, want)
				}
			}
		}
	}
	root := roots[0]
	root.Close()
	shell.NotifyTaskForRegistry(root.tasks.reg, shell.TaskNotification{
		TaskID: root.session.conversationID + "/late", Body: "LATE-CLOSED-OWNER-RESULT",
	})
	for _, candidate := range roots {
		if candidate.hasPendingTaskNotifications() {
			t.Fatal("closed owner's result entered a session inbox")
		}
	}
}
