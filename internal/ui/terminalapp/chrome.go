package terminalapp

import (
	tea "charm.land/bubbletea/v2"

	"github.com/justwasm/pigasus/internal/ui/views/terminalpanel"
)

// chromeHits is the clickable regions of the last drawn chrome row, rebuilt on
// every View so a click can never act on a stale layout.
type chromeHits struct {
	line string
	hits []terminalpanel.ChromeHit
}

// chromeLine draws the single top bar every tab shares.
//
// The bar is drawn here rather than by the panel because a tab's content is not
// always a terminal: a hosted tab draws a whole model instead. Panels therefore
// run with HostChrome, and terminalpanel.RenderChrome is the only
// implementation of the bar for every kind of tab.
func (m *Model) chromeLine() string {
	width := m.width
	if width < 20 {
		width = 80
	}
	state := terminalpanel.ChromeState{
		Tabs:     m.tabs(),
		Width:    width,
		MenuOpen: m.menuOpen,
	}
	if m.hostedErr != "" {
		state.Status = "Error"
	}
	if sess := m.activeSession(); sess != nil {
		if sess.panel != nil {
			state.Status = sess.panel.Status()
		}
		state.Cwd = sess.cwd
		if state.Cwd == "" {
			state.Cwd = m.cwd
		}
	} else if h := m.activeHosted(); h != nil {
		if state.Status == "" {
			state.Status = h.Status
			if status := h.programStatus(); status != nil {
				state.Status = string(status.State)
			}
		}
		state.Cwd = m.cwd
	}
	line, hits := terminalpanel.RenderChrome(state)
	m.chrome = chromeHits{line: line, hits: hits}
	return line
}

// chromeClick reports which chrome region, if any, a click landed on. Row 0 is
// the chrome; every other row belongs to the active tab's content.
func (m *Model) chromeClick(ev tea.Mouse) (tea.Cmd, bool) {
	if ev.Y != chromeReservedRows-1 || ev.Button != tea.MouseLeft {
		return nil, false
	}
	for i := len(m.chrome.hits) - 1; i >= 0; i-- {
		hit := m.chrome.hits[i]
		if ev.X < hit.StartX || ev.X >= hit.EndX {
			continue
		}
		switch hit.Kind {
		case terminalpanel.ChromeSwitchTab:
			m.SetMenuOpen(false)
			if hit.ID == "" || hit.ID == m.activeID {
				return nil, true
			}
			return m.switchSession(hit.ID), true
		case terminalpanel.ChromeCloseTab:
			m.SetMenuOpen(false)
			if hit.ID == "" {
				return nil, true
			}
			return m.closeSession(hit.ID), true
		case terminalpanel.ChromeOpenMenu:
			m.SetMenuOpen(!m.menuOpen)
			return nil, true
		case terminalpanel.ChromeNewTab:
			m.SetMenuOpen(false)
			info, err := m.createSession("")
			if err != nil {
				return nil, true
			}
			return m.startStream(info.TerminalID), true
		}
	}
	return nil, true
}

// bodyMouse converts a screen mouse coordinate to the active tab's body frame.
func (m *Model) bodyMouse(ev tea.Mouse) tea.Mouse {
	ev.Y -= chromeReservedRows
	return ev
}

// bodyRow clamps a screen row into the visible body coordinate space.
func (m *Model) bodyRow(screenRow int) int {
	row := screenRow - chromeReservedRows
	bodyHeight := m.height - chromeReservedRows
	if bodyHeight < 1 {
		bodyHeight = 1
	}
	if row < 0 {
		return 0
	}
	if row >= bodyHeight {
		return bodyHeight - 1
	}
	return row
}

// chromeReservedRows is how many top rows the model owns for the bar.
const chromeReservedRows = 1
