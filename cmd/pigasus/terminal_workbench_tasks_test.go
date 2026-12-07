package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// TestWorkbenchTasksFollowTheirTab checks the composed frame while changing focus.
func TestWorkbenchTasksFollowTheirTab(t *testing.T) {
	factory := &agentTabFactory{cwd: t.TempDir(), model: "mock-model"}
	host := terminalapp.NewModel(nil, terminalapp.Options{})
	t.Cleanup(host.CloseAll)
	host.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	names := []string{"alpha-only-subtask", "bravo-only-subtask"}
	for _, name := range names {
		tab, err := factory.open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host.AddHostedTab(tab); err != nil {
			tab.Close()
			t.Fatal(err)
		}
		owner := factory.pending[len(factory.pending)-1].model
		owner.TaskRegistry().Register(&taskregistry.Task{
			ID: name, Name: name, Kind: taskregistry.KindSubagent,
			State: taskregistry.StateRunning, StartedAt: time.Now(),
		})
	}
	for _, index := range []int{0, 1, 0} {
		host.Update(tea.KeyPressMsg{Code: rune('1' + index), Mod: tea.ModAlt})
		frame := ansi.Strip(host.View().Content)
		if !strings.Contains(frame, names[index]) || strings.Contains(frame, names[1-index]) {
			t.Fatalf("tab %d renders another agent's task:\n%s", index+1, frame)
		}
	}
}
