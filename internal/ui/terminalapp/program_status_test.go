package terminalapp

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// statusProbe exposes status independently of rendering, including unfocused tabs.
type statusProbe struct {
	probeModel
	status *tea.ProgramStatus
}

// Update preserves the status reporter when forwarding content events.
func (p *statusProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := p.probeModel.Update(msg)
	return p, cmd
}

// ProgramStatus reports the current session state without rendering its body.
func (p *statusProbe) ProgramStatus() *tea.ProgramStatus { return p.status }

// View includes the same status that a standalone Bubble Tea renderer consumes.
func (p *statusProbe) View() tea.View {
	v := p.probeModel.View()
	v.ProgramStatus = p.status
	return v
}

// TestHostedProgramStatusRenders pins status in both focused and background tabs.
func TestHostedProgramStatusRenders(t *testing.T) {
	m := NewModel(newFakeBackend(), Options{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	first := &statusProbe{probeModel: probeModel{name: "first"}}
	second := &statusProbe{probeModel: probeModel{name: "second"}}
	for _, tab := range []HostedTab{
		{ID: "first", Title: "first", Status: "idle", Model: first},
		{ID: "second", Title: "second", Status: "idle", Model: second},
	} {
		if _, err := m.AddHostedTab(tab); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		state  tea.ProgramState
		marker string
	}{
		{tea.ProgramStateWorking, "◌"},
		{tea.ProgramStateBlocked, "!"},
		{tea.ProgramStateDone, "•"},
		{tea.ProgramStateError, "×"},
	} {
		t.Run(string(tc.state), func(t *testing.T) {
			first.status = &tea.ProgramStatus{State: tc.state, App: "wagyu"}
			second.status = &tea.ProgramStatus{State: tea.ProgramStateWorking, App: "wagyu"}
			view := m.View()
			top := ansi.Strip(strings.Split(view.Content, "\n")[0])
			if !strings.Contains(top, "first "+tc.marker) || !strings.Contains(top, "second ◌") {
				t.Fatalf("missing background or active indicator: %q", top)
			}
			if view.ProgramStatus == nil || *view.ProgramStatus != *second.status {
				t.Fatalf("outer status = %+v, want %+v", view.ProgramStatus, second.status)
			}
			if second.rendered == 0 {
				t.Fatal("active child was not rendered")
			}
			if first.rendered != 0 {
				t.Fatal("rendered an unfocused child to read its status")
			}
		})
	}
	second.status = nil
	view := m.View()
	top := ansi.Strip(strings.Split(view.Content, "\n")[0])
	if strings.Contains(top, "second ◌") || view.ProgramStatus != nil {
		t.Fatalf("disabled status left a stale indicator: %q / %+v", top, view.ProgramStatus)
	}
}

// TestLocalBackendProgramStatusIndicator checks real PTY bytes through to chrome.
func TestLocalBackendProgramStatusIndicator(t *testing.T) {
	dir := t.TempDir()
	backend := NewLocalBackend(dir)
	m := NewModel(backend, Options{Cwd: dir})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	info, err := m.CreateInitialSession()
	if err != nil {
		t.Fatal(err)
	}
	defer m.CloseAll()
	messages := make(chan tea.Msg, 128)
	m.sendMsg = func(msg tea.Msg) { messages <- msg }
	if cmd := m.Init(); cmd != nil {
		cmd()
	}
	if err := backend.Write(info.TerminalID, []byte("printf '\\033]7501;state=done:app=wagyu\\007'\r")); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-messages:
			m.Update(msg)
			if status, ok := msg.(termProgramStatusMsg); ok && status.Status.State == "done" {
				top := ansi.Strip(strings.Split(m.View().Content, "\n")[0])
				if !strings.Contains(top, " •") {
					t.Fatalf("PTY completion missing from chrome: %q", top)
				}
				t.Logf("real PTY completion chrome: %s", top)
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for real PTY OSC 7501 completion")
		}
	}
}
