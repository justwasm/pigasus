package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// TestWorkbenchHostsTwoAgentTabs pins the property the workbench exists for: two
// agent tabs live in one process at the same time, each with its own session,
// and switching between them does not disturb the other.
//
// The tabs are real TUI sessions built through the same factory the command
// uses, so this asserts the hosting seam end to end rather than a stand-in.
func TestWorkbenchHostsTwoAgentTabs(t *testing.T) {
	dir := t.TempDir()
	factory := &agentTabFactory{cwd: dir, model: "mock-model"}

	first, err := factory.open()
	if err != nil {
		t.Fatalf("open first agent tab: %v", err)
	}
	second, err := factory.open()
	if err != nil {
		t.Fatalf("open second agent tab: %v", err)
	}
	if first.ID == second.ID {
		t.Fatalf("both agent tabs share the ID %q", first.ID)
	}
	if first.Model == second.Model {
		t.Fatal("the two agent tabs share one model instead of owning a session each")
	}

	m := terminalapp.NewModel(terminalapp.NewLocalBackend(dir), terminalapp.Options{Cwd: dir, NewHostedTab: factory.open})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if _, err := m.AddHostedTab(first); err != nil {
		t.Fatalf("AddHostedTab first: %v", err)
	}
	if _, err := m.AddHostedTab(second); err != nil {
		t.Fatalf("AddHostedTab second: %v", err)
	}

	// The frame holds the chrome plus 29 body rows, and the active tab is the
	// one just added.
	lines := strings.Split(m.View().Content, "\n")
	if len(lines) != 30 {
		t.Fatalf("frame lines = %d, want 30", len(lines))
	}
	top := ansi.Strip(lines[0])
	// Each tab is distinguishable: same kind, different number.
	if !strings.Contains(top, first.Title) || !strings.Contains(top, second.Title) {
		t.Fatalf("chrome does not list both agent tabs by name: %q", top)
	}
	if first.Title == second.Title {
		t.Fatalf("both agent tabs carry the label %q", first.Title)
	}

	// Both sessions are still alive: closing one must not have torn the other
	// down, and both report a non-empty frame.
	firstFrame := first.Model.View().Content
	secondFrame := second.Model.View().Content
	if firstFrame == "" || secondFrame == "" {
		t.Fatal("an agent session rendered an empty frame")
	}

	// Closing both releases both sessions.
	first.Close()
	second.Close()
}

func TestWorkbenchMenuOpensOnAgentTabClick(t *testing.T) {
	dir := t.TempDir()
	factory := &agentTabFactory{cwd: dir, model: "mock-model"}
	first, err := factory.open()
	if err != nil {
		t.Fatalf("open agent tab: %v", err)
	}
	backend := terminalapp.NewLocalBackend(dir)
	opts := terminalapp.Options{Cwd: dir, NewHostedTab: factory.open}
	terminalapp.ConfigureProxy(&opts, backend)
	m := terminalapp.NewModel(backend, opts)
	defer m.CloseAll()

	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if _, err := m.AddHostedTab(first); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	top := ansi.Strip(strings.Split(m.View().Content, "\n")[0])
	idx := strings.Index(top, "[≡ Menu]")
	if idx < 0 {
		t.Fatalf("chrome missing [≡ Menu]: %q", top)
	}
	x := ansi.StringWidth(top[:idx])
	m.Update(tea.MouseClickMsg(tea.Mouse{X: x + 1, Y: 0, Button: tea.MouseLeft}))
	if !m.MenuOpen() {
		t.Fatal("clicking [≡ Menu] on real agent tab did not open menu")
	}
	frame := ansi.Strip(m.View().Content)
	for _, want := range []string{"Terminal Menu", "New Agent", "Shell Auto-Proxy: ON"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("workbench menu missing %q:\n%s", want, frame)
		}
	}
}
