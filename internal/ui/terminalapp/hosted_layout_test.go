package terminalapp

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// layoutResultMsg is output produced only by executing a layout command.
type layoutResultMsg struct {
	text     string
	followUp bool
}

// layoutCommandModel replaces itself on resize and renders executed command results.
type layoutCommandModel struct {
	id    string
	inits *int
	lines []string
}

// Init records calls independently from execution of the returned command.
func (m layoutCommandModel) Init() tea.Cmd {
	(*m.inits)++
	return func() tea.Msg { return layoutResultMsg{text: m.id + " initialized"} }
}

// Update emits nested runtime command groups, including a delayed follow-up.
func (m layoutCommandModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		label := fmt.Sprintf("%s layout %dx%d", m.id, msg.Width, msg.Height)
		return m, tea.Batch(
			tea.Sequence(
				func() tea.Msg { return layoutResultMsg{text: label, followUp: true} },
				tea.Batch(
					func() tea.Msg { return layoutResultMsg{text: label + " nested"} },
					func() tea.Msg { return layoutResultMsg{text: label + " batched"} },
				),
			),
			func() tea.Msg { return layoutResultMsg{text: label + " parallel"} },
		)
	case layoutResultMsg:
		m.lines = append(m.lines, msg.text)
		if msg.followUp {
			return m, func() tea.Msg { return layoutResultMsg{text: msg.text + " follow-up"} }
		}
	}
	return m, nil
}

// View exposes received command results rather than the last WindowSizeMsg.
func (m layoutCommandModel) View() tea.View { return tea.NewView(strings.Join(m.lines, "\n")) }

// deliverLayoutCommands executes command trees and their model-generated follow-ups.
func deliverLayoutCommands(t *testing.T, host *Model, cmd tea.Cmd) {
	t.Helper()
	for _, msg := range flattenCmds(t, cmd) {
		_, next := host.Update(msg)
		deliverLayoutCommands(t, host, next)
	}
}

// assertLayoutFrame checks rendered command effects for an owning tab.
func assertLayoutFrame(t *testing.T, host *Model, id string, width, height int) {
	t.Helper()
	got := ansi.Strip(host.View().Content)
	label := fmt.Sprintf("%s layout %dx%d", id, width, height)
	rows := strings.Split(got, "\n")
	for i := range rows {
		rows[i] = strings.TrimSpace(rows[i])
	}
	got = "\n" + strings.Join(rows, "\n") + "\n"
	for _, want := range []string{label, label + " nested", label + " batched", label + " parallel", label + " follow-up", id + " initialized"} {
		if !strings.Contains(got, "\n"+want+"\n") {
			t.Fatalf("frame missing command effect %q:\n%s", want, got)
		}
	}
}

// TestHostedAddedLayoutCommands covers both queued startup and live tab creation.
func TestHostedAddedLayoutCommands(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("live=%t", live), func(t *testing.T) {
			host := NewModel(nil, Options{})
			host.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			blocker := &probeModel{name: "other"}
			if _, err := host.AddHostedTab(HostedTab{ID: "other", Model: blocker}); err != nil {
				t.Fatal(err)
			}
			if live {
				deliverLayoutCommands(t, host, host.Init())
			}
			inits := 0
			cmd, err := host.AddHostedTab(HostedTab{ID: "owner", Model: layoutCommandModel{id: "owner", inits: &inits}})
			if err != nil {
				t.Fatal(err)
			}
			if !live {
				if cmd != nil {
					t.Fatal("startup commands were not queued")
				}
				cmd = host.Init()
			}
			host.switchSession("other")
			deliverLayoutCommands(t, host, cmd)
			if got := ansi.Strip(host.View().Content); strings.Contains(got, "owner layout") {
				t.Fatalf("layout result leaked to focused tab:\n%s", got)
			}
			deliverLayoutCommands(t, host, host.switchSession("owner"))
			assertLayoutFrame(t, host, "owner", 100, 23)
			deliverLayoutCommands(t, host, host.Init())
			if inits != 1 || strings.Count(host.View().Content, "owner initialized") != 1 {
				t.Fatalf("Init repeated: calls=%d frame=%s", inits, host.View().Content)
			}
			if cmd := host.switchSession("owner"); cmd != nil {
				t.Fatal("unchanged layout emitted another command")
			}
		})
	}
}

// TestHostedResizeAndRefocusCommands covers each caller that can resize a tab.
func TestHostedResizeAndRefocusCommands(t *testing.T) {
	for _, action := range []string{"resize", "switch", "close-hosted", "close-shell"} {
		t.Run(action, func(t *testing.T) {
			backend := newFakeBackend()
			host := NewModel(backend, Options{})
			t.Cleanup(host.CloseAll)
			host.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			inits := 0
			if _, err := host.AddHostedTab(HostedTab{ID: "owner", Model: layoutCommandModel{id: "owner", inits: &inits}}); err != nil {
				t.Fatal(err)
			}
			deliverLayoutCommands(t, host, host.Init())
			if action != "resize" {
				if action == "close-shell" {
					if _, err := host.CreateInitialSession(); err != nil {
						t.Fatal(err)
					}
				} else if cmd, err := host.AddHostedTab(HostedTab{ID: "other", Model: &probeModel{name: "other"}}); err != nil {
					t.Fatal(err)
				} else {
					deliverLayoutCommands(t, host, cmd)
				}
			}
			_, cmd := host.Update(tea.WindowSizeMsg{Width: 110, Height: 26})
			if action != "resize" {
				deliverLayoutCommands(t, host, cmd)
				if action == "switch" {
					cmd = host.switchSession("owner")
				} else {
					cmd = host.closeSession(host.activeID)
				}
			}
			if cmd == nil {
				t.Fatal("layout command was dropped")
			}
			otherCmd, err := host.AddHostedTab(HostedTab{ID: "focused", Model: &probeModel{name: "focused"}})
			if err != nil {
				t.Fatal(err)
			}
			deliverLayoutCommands(t, host, otherCmd)
			deliverLayoutCommands(t, host, cmd)
			if got := ansi.Strip(host.View().Content); strings.Contains(got, "owner layout") {
				t.Fatalf("resize/refocus result leaked to focused tab:\n%s", got)
			}
			deliverLayoutCommands(t, host, host.switchSession("owner"))
			assertLayoutFrame(t, host, "owner", 110, 25)
			if inits != 1 {
				t.Fatalf("resize/refocus called Init %d times", inits)
			}
		})
	}
}
