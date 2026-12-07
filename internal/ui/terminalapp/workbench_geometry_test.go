package terminalapp

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// itoa keeps the fixtures readable without pulling fmt into every call site.
func itoa(n int) string { return strconv.Itoa(n) }

// workbenchModel builds a model configured the way `pigasus terminal
// --workbench` configures it: one hosted agent tab already open.
func workbenchModel(t *testing.T) (*Model, *fakeBackend, *probeModel) {
	t.Helper()
	fb := newFakeBackend()
	probe := &probeModel{name: "agent"}
	opened := 0
	factory := func() (HostedTab, error) {
		opened++
		return HostedTab{ID: "agent-" + itoa(opened), Title: "agent " + itoa(opened), Model: probe}, nil
	}
	m := NewModel(fb, Options{Cwd: "/tmp", NewHostedTab: factory})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	tab, err := factory()
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	if _, err := m.AddHostedTab(tab); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m, fb, probe
}

// TestWorkbenchPreservesHostedKeyboardSettings avoids changing the child's
// protocol just to request keys the terminal may reserve for its own UI.
func TestWorkbenchPreservesHostedKeyboardSettings(t *testing.T) {
	m, _, child := workbenchModel(t)
	if got, want := m.View().KeyboardEnhancements, child.View().KeyboardEnhancements; got != want {
		t.Fatalf("workbench keyboard enhancements = %+v, want child's %+v", got, want)
	}
}

// TestChromeLineIsExactlyTheViewportWidth pins the frame geometry the terminal
// renderer depends on: a chrome line that is not exactly the width either
// wraps (shifting every row below it) or leaves stale cells.
func TestChromeLineIsExactlyTheViewportWidth(t *testing.T) {
	m, _, _ := workbenchModel(t)
	for _, tabs := range [][2]string{{"agent only", ""}} {
		_ = tabs
	}
	line := m.chromeLine()
	if w := ansi.StringWidth(line); w != 100 {
		t.Fatalf("chrome width = %d, want exactly 100: %q", w, ansi.Strip(line))
	}
	// A too-narrow viewport must not overflow either.
	m.width, m.height = 40, 30
	if w := ansi.StringWidth(m.chromeLine()); w != 40 {
		t.Fatalf("narrow chrome width = %d, want exactly 40", w)
	}
}

// TestNewShellTabWhileAgentTabIsActiveRendersOutput pins the reported defect:
// with an agent tab active, Alt+N must add a shell tab whose panel actually
// draws, not an empty one.
func TestNewShellTabWhileAgentTabIsActiveRendersOutput(t *testing.T) {
	m, fb, _ := workbenchModel(t)

	m.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Mod: tea.ModAlt, Text: "n"}))
	if m.hostedTabIndex(m.activeID) >= 0 {
		t.Fatalf("Alt+N left the hosted tab active (%q)", m.activeID)
	}
	id := m.activeID
	if id == "" {
		t.Fatal("Alt+N did not create a tab")
	}
	if _, ok := m.sessions[id]; !ok {
		t.Fatalf("Alt+N created %q which is not a terminal session", id)
	}

	// The shell prints a prompt; the panel must show it.
	m.Update(termOutputMsg{TerminalID: id, Data: []byte("shell-ready$ ")})
	frame := m.View().Content
	lines := strings.Split(frame, "\n")
	if len(lines) != 30 {
		t.Fatalf("frame lines = %d, want 30", len(lines))
	}
	if !strings.Contains(ansi.Strip(frame), "shell-ready$") {
		t.Fatalf("the new shell tab rendered nothing:\n%s", ansi.Strip(frame))
	}
	// The PTY was sized to the rows below the chrome.
	if got := fb.sessions[id].rows; got != 29 {
		t.Fatalf("new shell PTY rows = %d, want 29", got)
	}
}

func TestChromeOmitsMenuShortcutLegend(t *testing.T) {
	m, _, _ := workbenchModel(t)
	line := ansi.Strip(m.chromeLine())
	for _, shortcut := range []string{"Alt+A:Agent", "Alt+N:Shell", "Alt+←/→:Switch", "Alt+W:Close"} {
		if strings.Contains(line, shortcut) {
			t.Fatalf("chrome repeats menu shortcut %q: %q", shortcut, line)
		}
	}
	if !strings.Contains(line, "[≡ Menu]") {
		t.Fatalf("chrome lost menu entry point: %q", line)
	}
}

func TestPlusButtonCreatesAWorkingShellTab(t *testing.T) {
	m, fb, _ := workbenchModel(t)

	line := ansi.Strip(m.chromeLine())
	plus := strings.Index(line, "[+]")
	if plus < 0 {
		t.Fatalf("chrome has no [+] button: %q", line)
	}
	x := ansi.StringWidth(line[:plus])
	m.Update(tea.MouseClickMsg(tea.Mouse{X: x + 1, Y: 0, Button: tea.MouseLeft}))
	id := m.activeID
	if _, ok := m.sessions[id]; !ok {
		t.Fatalf("clicking [+] did not open a terminal session (active %q)", id)
	}
	m.Update(termOutputMsg{TerminalID: id, Data: []byte("plus-shell$ ")})
	if !strings.Contains(ansi.Strip(m.View().Content), "plus-shell$") {
		t.Fatal("the tab opened by [+] renders nothing")
	}
	if got := fb.sessions[id].rows; got != 29 {
		t.Fatalf("PTY rows = %d, want 29", got)
	}
}

// TestHostedTabInitRunsOnce pins that a hosted model is initialised, which is
// what starts its tick chain (spinner, cursor blink). Without it an agent tab
// renders one frozen frame.
func TestHostedTabInitRunsOnce(t *testing.T) {
	fb := newFakeBackend()
	probe := &probeModel{name: "agent"}
	m := NewModel(fb, Options{Cwd: "/tmp"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if _, err := m.AddHostedTab(HostedTab{ID: "a", Title: "agent", Model: probe}); err != nil {
		t.Fatalf("AddHostedTab: %v", err)
	}
	if probe.inits != 1 {
		t.Fatalf("hosted model Init ran %d times, want exactly 1", probe.inits)
	}
	// Switching away and back must not restart it.
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Mod: tea.ModAlt, Text: "n"}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: '1', Mod: tea.ModAlt, Text: "1"}))
	if probe.inits != 1 {
		t.Fatalf("hosted model Init ran %d times after a tab switch, want 1", probe.inits)
	}
}

// TestNewTabsAppendAtTheEnd pins the browser behaviour the tab strip should
// have: a new tab appears after the last one, not before an existing tab of the
// other kind.
func TestNewTabsAppendAtTheEnd(t *testing.T) {
	m, _, _ := workbenchModel(t) // starts with hosted "agent 1" active
	agentID := m.activeID

	// Alt+N opens a shell: it must land after the agent tab.
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Mod: tea.ModAlt, Text: "n"}))
	shellID := m.activeID
	if got := m.allTabIDs(); len(got) != 2 || got[0] != agentID || got[1] != shellID {
		t.Fatalf("tab order = %v, want [agent %s, shell %s]", got, agentID, shellID)
	}

	// Alt+A opens a second agent tab: it must land at the end too.
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'a', Mod: tea.ModAlt, Text: "a"}))
	if got := m.allTabIDs(); len(got) != 3 || got[2] != m.activeID {
		t.Fatalf("tab order after Alt+A = %v, want the new tab last", got)
	}

	// Closing the middle tab keeps the remaining order stable.
	m.Update(tea.KeyPressMsg(tea.Key{Code: '2', Mod: tea.ModAlt, Text: "2"}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'w', Mod: tea.ModAlt, Text: "w"}))
	got := m.allTabIDs()
	if len(got) != 2 || got[0] != agentID {
		t.Fatalf("tab order after closing = %v, want the agent tab first", got)
	}
}
