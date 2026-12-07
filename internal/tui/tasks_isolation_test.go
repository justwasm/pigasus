package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/tools"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
	"github.com/justwasm/pigasus/internal/app/tools/tasks"
)

// TestEmbeddedTasksStayInOwningSession checks the actual task tray and /tasks output.
func TestEmbeddedTasksStayInOwningSession(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	workspace := t.TempDir()
	models := make([]*EmbeddedModel, 2)
	for i := range models {
		m, err := NewEmbeddedModel(EmbeddedOptions{Workspace: workspace, Backend: &fakeClient{}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		models[i] = m
	}
	first, second := models[0].RootModel, models[1].RootModel
	if first.tasks.reg == second.tasks.reg || first.tasks.subagentManager == second.tasks.subagentManager {
		t.Fatal("embedded sessions share task ownership")
	}
	if first.tasks.ctrl.Registry() != first.tasks.reg || second.tasks.ctrl.Registry() != second.tasks.reg {
		t.Fatal("task controller reads another registry")
	}

	for _, kind := range []taskregistry.Kind{taskregistry.KindSubagent, taskregistry.KindShell, taskregistry.KindTimer} {
		t.Run(string(kind), func(t *testing.T) {
			// The same ID is intentional: even colliding IDs must remain local.
			id := "local-" + string(kind)
			firstName, secondName := "alpha-"+string(kind), "bravo-"+string(kind)
			firstTask := seedTask(first.tasks.reg, id, firstName, kind, taskregistry.StateRunning)
			seedTask(second.tasks.reg, id, secondName, kind, taskregistry.StateRunning)
			for i, m := range []*RootModel{first, second} {
				own, other := firstName, secondName
				if i == 1 {
					own, other = secondName, firstName
				}
				m.ensureTasksTick()
				m.Update(tasksTickMsg{generation: m.tasks.tickGeneration})
				renderedSurfaces := map[string]string{
					"tray":  m.activeItems.Panel.Rows(),
					"frame": m.View().Content,
				}
				// /tasks excludes subagent rows; those live in the inline tray.
				if kind != taskregistry.KindSubagent {
					renderedSurfaces["tasks"] = strings.Join(m.newTasksPanel().Lines(), "\n")
				}
				for surface, rendered := range renderedSurfaces {
					frame := ansi.Strip(rendered)
					if !strings.Contains(frame, own) || strings.Contains(frame, other) {
						t.Fatalf("session %d %s mixes task ownership:\n%s", i, surface, frame)
					}
				}
			}
			first.tasks.reg.Update(id, func(task *taskregistry.Task) { task.State = taskregistry.StateDone })
			if rows := ansi.Strip(first.activeItems.Panel.Rows()); strings.Contains(rows, firstName) {
				t.Fatalf("completed task remains in owner tray: %s", rows)
			}
			if rows := ansi.Strip(second.activeItems.Panel.Rows()); !strings.Contains(rows, secondName) {
				t.Fatalf("completion in another session removed local task: %s", rows)
			}
			cancelled := false
			first.tasks.reg.RegisterHandle(id, &taskregistry.TaskHandle{Cancel: func() { cancelled = true }})
			second.killSelectedTask(firstTask)
			if cancelled {
				t.Fatal("task action reached another session's handle")
			}
			second.tasks.reg.Update(id, func(task *taskregistry.Task) { task.State = taskregistry.StateDone })
		})
	}
	models[0].Close()
	seedTask(second.tasks.reg, "after-close", "bravo-survives-close", taskregistry.KindShell, taskregistry.StateRunning)
	second.ensureTasksTick()
	second.Update(tasksTickMsg{generation: second.tasks.tickGeneration})
	if frame := ansi.Strip(second.View().Content); !strings.Contains(frame, "bravo-survives-close") {
		t.Fatalf("closing the other session detached local tasks:\n%s", frame)
	}
}

// TestTaskRegistryBindingSurvivesRunnerRebuild covers both gated and ungated catalogues.
func TestTaskRegistryBindingSurvivesRunnerRebuild(t *testing.T) {
	m := newRootModelBase(nil, "", "test", "", t.TempDir(), true)
	for _, gated := range []bool{false, true} {
		catalog := tools.NewRegistry()
		command, schedule, manage := &shell.RunCommand{}, &tasks.ScheduleTool{}, &tasks.ManageTask{}
		catalog.Register(command)
		catalog.Register(schedule)
		catalog.Register(manage)
		m.tools.catalog = catalog
		if gated {
			m.permissionRunnerFor(catalog)
		} else {
			m.newToolRunner()
		}
		if command.TaskRegistry != m.tasks.reg || schedule.TaskRegistry != m.tasks.reg || manage.TaskRegistry != m.tasks.reg {
			t.Fatalf("gated=%v: rebuilt tools lost task ownership", gated)
		}
	}
}
