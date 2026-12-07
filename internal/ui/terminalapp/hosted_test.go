package terminalapp

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// probeModel is a hosted tab's content: it records what it received and renders
// a line naming itself, so a test can tell which tab's content is on screen.
type probeModel struct {
	name     string
	width    int
	height   int
	keys     []string
	closed   *bool
	rendered int
	inits    int
}

func (p *probeModel) Init() tea.Cmd { p.inits++; return nil }

func (p *probeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = m.Width, m.Height
	case tea.KeyPressMsg:
		p.keys = append(p.keys, m.String())
	}
	return p, nil
}

func (p *probeModel) View() tea.View {
	p.rendered++
	body := strings.Repeat(p.name+" content line\n", max(1, p.height))
	return tea.NewView(strings.TrimSuffix(body, "\n"))
}

// TestHostedTabRendersInTheSharedFrame pins that a hosted tab draws inside the
// same chrome a PTY tab uses, at the rows below it, and that its model gets the
// size it was laid out at.
func TestHostedTabRendersInTheSharedFrame(t *testing.T) {
	fb := newFakeBackend()
	m := NewModel(fb, Options{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	if _, err := m.CreateInitialSession(); err != nil {
		t.Fatalf("CreateInitialSession: %v", err)
	}
	probe := &probeModel{name: "agent"}
	if _, err := m.AddHostedTab(HostedTab{ID: "agent-1", Title: "agent", Model: probe}); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}

	// The model was laid out at the rows below the chrome, full width.
	if probe.width != 100 || probe.height != 29 {
		t.Fatalf("hosted model size = %dx%d, want 100x29", probe.width, probe.height)
	}

	frame := m.View().Content
	lines := strings.Split(frame, "\n")
	if len(lines) != 30 {
		t.Fatalf("frame lines = %d, want 30 (1 chrome + 29 body)", len(lines))
	}
	// Row 0 is the shared chrome and lists both tabs.
	top := ansi.Strip(lines[0])
	if !strings.Contains(top, "agent") {
		t.Fatalf("chrome does not list the hosted tab: %q", top)
	}
	// Row 1 is the hosted model, not a terminal.
	if !strings.HasPrefix(ansi.Strip(lines[1]), "agent content line") {
		t.Fatalf("row 1 = %q, want the hosted model's content", ansi.Strip(lines[1]))
	}
	if len(probe.keys) != 0 {
		t.Fatalf("the hosted model received keys it was never sent: %v", probe.keys)
	}
}

// TestHostedTabReceivesKeysAndSwitchesBack pins the two directions of a tab
// switch: a key reaches the hosted model while its tab is active, and the
// terminal tab still works after switching back.
func TestHostedTabReceivesKeysAndSwitchesBack(t *testing.T) {
	fb := newFakeBackend()
	m := NewModel(fb, Options{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	info, err := m.CreateInitialSession()
	if err != nil {
		t.Fatalf("CreateInitialSession: %v", err)
	}
	probe := &probeModel{name: "agent"}
	if _, err := m.AddHostedTab(HostedTab{ID: "agent-1", Title: "agent", Model: probe}); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}

	m.Update(tea.KeyPressMsg(tea.Key{Code: 'a', Text: "a"}))
	if len(probe.keys) != 1 {
		t.Fatalf("hosted model keys = %v, want one", probe.keys)
	}

	// Alt+1 selects the first tab, which is the PTY session.
	m.Update(tea.KeyPressMsg(tea.Key{Code: '1', Mod: tea.ModAlt}))
	if m.activeID != info.TerminalID {
		t.Fatalf("active tab after Alt+1 = %q, want the terminal %q", m.activeID, info.TerminalID)
	}

	// Keys now go to the PTY, not to the hosted model.
	before := len(probe.keys)
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'b', Text: "b"}))
	if len(probe.keys) != before {
		t.Fatalf("a key meant for the terminal also reached the hosted model: %v", probe.keys)
	}
	var written string
	for _, w := range fb.sessions[info.TerminalID].writes {
		written += string(w)
	}
	if !strings.Contains(written, "b") {
		t.Fatalf("the terminal did not receive the key: %q", written)
	}
}

// TestHostedTabCloseReleasesAndRefocuses pins that closing a hosted tab runs its
// teardown and leaves the frame on a real tab.
func TestHostedTabCloseReleasesAndRefocuses(t *testing.T) {
	fb := newFakeBackend()
	m := NewModel(fb, Options{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if _, err := m.CreateInitialSession(); err != nil {
		t.Fatalf("CreateInitialSession: %v", err)
	}
	closed := false
	probe := &probeModel{name: "agent"}
	if _, err := m.AddHostedTab(HostedTab{
		ID: "agent-1", Title: "agent", Model: probe,
		Close: func() { closed = true },
	}); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}

	// Alt+W closes the active (hosted) tab.
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'w', Mod: tea.ModAlt}))
	if !closed {
		t.Fatal("closing a hosted tab did not run its teardown")
	}
	// The remaining tab is the terminal, and the frame is still full height.
	frame := m.View().Content
	if lines := strings.Split(frame, "\n"); len(lines) != 30 {
		t.Fatalf("frame lines = %d, want 30 after closing a hosted tab", len(lines))
	}
	top := ansi.Strip(strings.Split(frame, "\n")[0])
	if strings.Contains(top, "agent") {
		t.Fatalf("the closed hosted tab is still in the chrome: %q", top)
	}
}

// quittingModel is a hosted model that quits when it sees a key, the way a real
// TUI answers the second Ctrl+C. In a batch it also returns a tick, so the
// translation is exercised on the shape a real quit usually arrives in.
type quittingModel struct {
	batched bool
}

func (q *quittingModel) Init() tea.Cmd { return nil }

func (q *quittingModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); !ok {
		return q, nil
	}
	if q.batched {
		return q, tea.Batch(func() tea.Msg { return tea.QuitMsg{} }, func() tea.Msg { return nil })
	}
	return q, tea.Quit
}

func (q *quittingModel) View() tea.View { return tea.NewView("quitting content") }

// TestHostedQuitClosesItsTabInsteadOfTheApp pins what a hosted session's own
// exit means inside a terminal: Ctrl+C twice in an agent tab ends that session,
// so the tab closes. The application is not that session.
func TestHostedQuitClosesItsTabInsteadOfTheApp(t *testing.T) {
	for _, batched := range []bool{false, true} {
		name := "single quit"
		if batched {
			name = "quit inside a batch"
		}
		t.Run(name, func(t *testing.T) {
			fb := newFakeBackend()
			m := NewModel(fb, Options{Cwd: "/tmp"})
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
			shell, err := m.CreateInitialSession()
			if err != nil {
				t.Fatalf("CreateInitialSession: %v", err)
			}
			if _, err := m.AddHostedTab(HostedTab{
				ID: "agent-1", Title: "agent", Model: &quittingModel{batched: batched},
			}); err != nil {
				t.Fatalf("AddHostedTab: %v", err)
			}

			// The active tab is the agent; its key makes the model ask to quit.
			_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
			if cmd == nil {
				t.Fatal("the hosted model's quit produced no command")
			}
			msgs := flattenCmds(t, cmd)
			for _, msg := range msgs {
				if _, isQuit := msg.(tea.QuitMsg); isQuit {
					t.Fatal("a hosted model's tea.Quit escaped to the program: it would kill every tab")
				}
				if exit, ok := msg.(hostedTabExitMsg); ok {
					_, _ = m.Update(exit)
				}
			}

			if m.quitting {
				t.Fatal("the app quit instead of closing the agent tab")
			}
			if len(m.tabOrder) != 1 || m.tabOrder[0] != shell.TerminalID {
				t.Fatalf("tab order = %v, want only the shell %q left", m.tabOrder, shell.TerminalID)
			}
		})
	}
}

// flattenCmds runs a command tree and returns the messages it yields, following
// batches and sequences, which is what the program loop does.
func flattenCmds(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	var out []tea.Msg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, child := range msg {
				walk(child)
			}
		case nil:
		default:
			value := reflect.ValueOf(msg)
			if value.Type().ConvertibleTo(reflect.TypeFor[[]tea.Cmd]()) {
				for _, child := range value.Convert(reflect.TypeFor[[]tea.Cmd]()).Interface().([]tea.Cmd) {
					walk(child)
				}
				return
			}
			out = append(out, msg)
		}
	}
	walk(cmd)
	return out
}

// TestClosingTheLastShellKeepsAnOpenHostedTab pins the workbench case: the
// workbench opens on an agent tab, Alt+N adds a shell, and closing that shell
// must leave the agent tab on screen. The app exits when its last tab closes,
// not when its last PTY session closes.
func TestClosingTheLastShellKeepsAnOpenHostedTab(t *testing.T) {
	fb := newFakeBackend()
	m := NewModel(fb, Options{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	probe := &probeModel{name: "agent"}
	if _, err := m.AddHostedTab(HostedTab{ID: "agent-1", Title: "agent", Model: probe}); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}
	shell, err := m.CreateInitialSession()
	if err != nil {
		t.Fatalf("CreateInitialSession: %v", err)
	}
	// The shell is the active tab, as it is after Alt+N.
	if m.activeID != shell.TerminalID {
		t.Fatalf("active tab = %q, want the shell %q", m.activeID, shell.TerminalID)
	}

	m.Update(tea.KeyPressMsg(tea.Key{Code: 'w', Mod: tea.ModAlt}))
	if m.quitting {
		t.Fatal("closing the last shell quit the app while an agent tab was still open")
	}
	if len(m.tabOrder) != 1 || m.tabOrder[0] != "agent-1" {
		t.Fatalf("tab order after closing the shell = %v, want [agent-1]", m.tabOrder)
	}
	if m.activeID != "agent-1" {
		t.Fatalf("active tab after closing the shell = %q, want agent-1", m.activeID)
	}
	if lines := strings.Split(m.View().Content, "\n"); len(lines) != 30 {
		t.Fatalf("frame lines = %d, want 30 after closing the shell", len(lines))
	}

	// Closing the last tab — the agent — is what exits.
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'w', Mod: tea.ModAlt}))
	if !m.quitting {
		t.Fatal("closing the last tab did not exit")
	}
}

// TestHostedTabRejectsDuplicateIDs pins the guard: a hosted tab must not take an
// ID a PTY session or another hosted tab already uses, or switching would be
// ambiguous.
func TestHostedTabRejectsDuplicateIDs(t *testing.T) {
	fb := newFakeBackend()
	m := NewModel(fb, Options{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	info, err := m.CreateInitialSession()
	if err != nil {
		t.Fatalf("CreateInitialSession: %v", err)
	}
	if _, err := m.AddHostedTab(HostedTab{ID: info.TerminalID, Model: &probeModel{name: "x"}}); err == nil {
		t.Fatal("a hosted tab took a PTY session's ID")
	}
	if _, err := m.AddHostedTab(HostedTab{ID: "a", Model: &probeModel{name: "x"}}); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}
	if _, err := m.AddHostedTab(HostedTab{ID: "a", Model: &probeModel{name: "y"}}); err == nil {
		t.Fatal("two hosted tabs took the same ID")
	}
	if _, err := m.AddHostedTab(HostedTab{Model: &probeModel{name: "z"}}); err == nil {
		t.Fatal("a hosted tab without an ID was accepted")
	}
}
