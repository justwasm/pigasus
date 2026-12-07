package terminalapp

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[2m"
	ansiCyan  = "\x1b[38;2;42;161;152m"
)

type menuItemKind int

const (
	menuItemNewAgent menuItemKind = iota
	menuItemNewShell
	menuItemRename
	menuItemClose
	menuItemCopyMode
	menuItemToggleProxy
	menuItemQuit
	menuItemSwitchTab
)

type hostMenuItem struct {
	kind     menuItemKind
	label    string
	shortcut string
	tabID    string
	active   bool
	exited   bool
}

type menuBoxRect struct {
	valid  bool
	top    int
	bottom int
	left   int
	right  int
}

type menuHitRect struct {
	row    int
	startX int
	endX   int
	index  int
}

// isMenuToggleKey reserves Alt+M for the child session's alternate send action.
func isMenuToggleKey(key tea.Key) bool {
	return key.Code == tea.KeyF10 && key.Mod == 0
}

// MenuOpen reports whether the host terminal menu is currently open.
func (m *Model) MenuOpen() bool {
	if m == nil {
		return false
	}
	return m.menuOpen
}

// SetMenuOpen opens or closes the host terminal menu.
func (m *Model) SetMenuOpen(open bool) {
	if m == nil {
		return
	}
	m.menuOpen = open
	m.menuRenaming = false
	m.menuRenameBuf = ""
	if open {
		m.menuCursor = 0
	} else {
		m.menuBox = menuBoxRect{}
		m.menuHits = nil
	}
}

func (m *Model) menuItems() []hostMenuItem {
	var items []hostMenuItem
	if m.opts.NewHostedTab != nil {
		items = append(items, hostMenuItem{kind: menuItemNewAgent, label: "New Agent", shortcut: "Alt+A"})
	}
	items = append(items, hostMenuItem{kind: menuItemNewShell, label: "New Terminal", shortcut: "Alt+N"})
	if m.activeID != "" {
		items = append(items,
			hostMenuItem{kind: menuItemRename, label: "Rename Session"},
			hostMenuItem{kind: menuItemClose, label: "Close Session", shortcut: "Alt+W"},
		)
	}
	if m.activePanel() != nil {
		items = append(items, hostMenuItem{kind: menuItemCopyMode, label: "Copy Mode", shortcut: "Alt+C"})
	}
	if m.proxy != nil {
		state := "OFF"
		if m.proxy.AutoInject() {
			state = "ON"
		}
		items = append(items, hostMenuItem{
			kind:     menuItemToggleProxy,
			label:    "Shell Auto-Proxy: " + state,
			shortcut: "agy",
		})
	}
	items = append(items, hostMenuItem{kind: menuItemQuit, label: "Quit Terminal", shortcut: "Alt+Q"})

	tabs := m.tabs()
	for i, tab := range tabs {
		label := tab.Title
		if label == "" {
			label = tab.ID
		}
		if label == "" {
			label = fmt.Sprintf("tab-%d", i+1)
		}
		items = append(items, hostMenuItem{
			kind:   menuItemSwitchTab,
			label:  fmt.Sprintf("Switch: %d:%s", i+1, label),
			tabID:  tab.ID,
			active: tab.Active,
			exited: tab.Exited,
		})
	}
	return items
}

func (m *Model) handleMenuKey(key tea.Key) tea.Cmd {
	if m.menuRenaming {
		switch key.Code {
		case tea.KeyEsc:
			m.menuRenaming = false
			m.menuRenameBuf = ""
			return nil
		case tea.KeyEnter:
			newTitle := strings.TrimSpace(m.menuRenameBuf)
			if newTitle != "" {
				m.renameTab(m.activeID, newTitle)
			}
			m.SetMenuOpen(false)
			return nil
		case tea.KeyBackspace:
			runes := []rune(m.menuRenameBuf)
			if len(runes) > 0 {
				m.menuRenameBuf = string(runes[:len(runes)-1])
			}
			return nil
		default:
			if key.Text != "" && !key.Mod.Contains(tea.ModCtrl) && !key.Mod.Contains(tea.ModAlt) {
				m.menuRenameBuf += key.Text
			} else if key.Code > 0 && unicode.IsPrint(key.Code) && !key.Mod.Contains(tea.ModCtrl) && !key.Mod.Contains(tea.ModAlt) {
				m.menuRenameBuf += string(key.Code)
			}
			return nil
		}
	}

	items := m.menuItems()
	if len(items) == 0 {
		m.SetMenuOpen(false)
		return nil
	}
	if m.menuCursor < 0 {
		m.menuCursor = 0
	}
	if m.menuCursor >= len(items) {
		m.menuCursor = len(items) - 1
	}

	switch {
	case key.Code == tea.KeyEsc || isMenuToggleKey(key):
		m.SetMenuOpen(false)
		return nil
	case key.Code == tea.KeyUp || (!key.Mod.Contains(tea.ModCtrl) && !key.Mod.Contains(tea.ModAlt) && (key.Code == 'k' || key.Text == "k")):
		if m.menuCursor > 0 {
			m.menuCursor--
		} else {
			m.menuCursor = len(items) - 1
		}
		return nil
	case key.Code == tea.KeyDown || (!key.Mod.Contains(tea.ModCtrl) && !key.Mod.Contains(tea.ModAlt) && (key.Code == 'j' || key.Text == "j")):
		m.menuCursor = (m.menuCursor + 1) % len(items)
		return nil
	case key.Code == tea.KeyEnter || key.Code == tea.KeySpace || key.Text == " ":
		return m.executeMenuItem(items[m.menuCursor])
	}
	return nil
}

func (m *Model) executeMenuItem(item hostMenuItem) tea.Cmd {
	switch item.kind {
	case menuItemNewAgent:
		m.SetMenuOpen(false)
		return m.openHostedTab()
	case menuItemNewShell:
		m.SetMenuOpen(false)
		info, err := m.createSession("")
		if err != nil {
			return nil
		}
		return m.startStream(info.TerminalID)
	case menuItemRename:
		m.menuRenaming = true
		m.menuRenameBuf = m.activeTabTitle()
		return nil
	case menuItemClose:
		m.SetMenuOpen(false)
		if m.activeID != "" {
			return m.closeSession(m.activeID)
		}
		return nil
	case menuItemCopyMode:
		m.SetMenuOpen(false)
		if p := m.activePanel(); p != nil {
			p.EnterCopyMode()
		}
		return nil
	case menuItemToggleProxy:
		if m.proxy != nil {
			_ = m.proxy.Toggle()
			m.syncBackendEnv()
		}
		return nil
	case menuItemQuit:
		m.SetMenuOpen(false)
		m.quitting = true
		m.CloseAll()
		return tea.Quit
	case menuItemSwitchTab:
		m.SetMenuOpen(false)
		if item.tabID != "" {
			return m.switchSession(item.tabID)
		}
		return nil
	}
	return nil
}

func (m *Model) findMenuHit(x, y int) (menuHitRect, bool) {
	for i := len(m.menuHits) - 1; i >= 0; i-- {
		h := m.menuHits[i]
		if h.row == y && x >= h.startX && x < h.endX {
			return h, true
		}
	}
	return menuHitRect{}, false
}

func (m *Model) handleMenuMouseClick(ev tea.Mouse) tea.Cmd {
	if ev.Button == tea.MouseLeft && !m.menuRenaming {
		if hit, ok := m.findMenuHit(ev.X, ev.Y); ok {
			items := m.menuItems()
			if hit.index >= 0 && hit.index < len(items) {
				m.menuCursor = hit.index
				return m.executeMenuItem(items[hit.index])
			}
		}
	}
	if m.menuBox.valid && ev.X >= m.menuBox.left && ev.X < m.menuBox.right && ev.Y >= m.menuBox.top && ev.Y < m.menuBox.bottom {
		return nil
	}
	m.SetMenuOpen(false)
	return nil
}

func (m *Model) handleMenuMouseMotion(ev tea.Mouse) {
	if m.menuRenaming {
		return
	}
	if hit, ok := m.findMenuHit(ev.X, ev.Y); ok {
		m.menuCursor = hit.index
	}
}

func (m *Model) handleMenuWheel(ev tea.Mouse) bool {
	up := ev.Button == tea.MouseWheelUp
	down := ev.Button == tea.MouseWheelDown
	if !up && !down {
		return false
	}
	if !m.menuRenaming {
		items := m.menuItems()
		if len(items) > 0 {
			if up {
				if m.menuCursor > 0 {
					m.menuCursor--
				} else {
					m.menuCursor = len(items) - 1
				}
			} else {
				m.menuCursor = (m.menuCursor + 1) % len(items)
			}
		}
	}
	return true
}

func (m *Model) overlayMenu(body []string) []string {
	m.menuBox = menuBoxRect{}
	m.menuHits = nil

	width := m.width
	if width < 20 {
		width = 80
	}
	if !m.menuOpen || len(body) == 0 || width < 20 {
		return body
	}
	items := m.menuItems()
	if len(items) == 0 {
		return body
	}
	if m.menuCursor < 0 {
		m.menuCursor = 0
	}
	if m.menuCursor >= len(items) {
		m.menuCursor = len(items) - 1
	}

	boxW := 44
	if width-2 < boxW {
		boxW = width - 2
	}
	if boxW < 20 {
		return body
	}
	innerW := boxW - 2

	var boxRows []string
	title := " Terminal Menu "
	topFill := innerW - ansi.StringWidth(title)
	if topFill < 0 {
		topFill = 0
	}
	boxRows = append(boxRows, ansiCyan+"┌"+ansiBold+title+ansiReset+ansiCyan+strings.Repeat("─", topFill)+"┐"+ansiReset)

	if !m.menuRenaming && len(body) >= 8 {
		rows, cols := m.innerDimensions()
		tabTitle := m.activeTabTitle()
		if tabTitle == "" {
			tabTitle = "Terminal"
		}
		status := m.activeTabStatus()
		if status == "" {
			status = "idle"
		}
		infoLine1 := fmt.Sprintf(" %s · %s · %dx%d", tabTitle, status, cols, rows)
		if p := m.activePanel(); p != nil {
			curX, curY := p.Cursor()
			infoLine1 += fmt.Sprintf(" (%d,%d)", curX, curY)
		}
		infoLine1 = ansi.Truncate(infoLine1, innerW, "…")
		if pad := innerW - ansi.StringWidth(infoLine1); pad > 0 {
			infoLine1 += strings.Repeat(" ", pad)
		}
		boxRows = append(boxRows, ansiCyan+"│"+ansiReset+ansiDim+infoLine1+ansiReset+ansiCyan+"│"+ansiReset)

		if cwd := m.activeTabCwd(); cwd != "" {
			cwdLine := " cwd: " + cwd
			cwdLine = ansi.Truncate(cwdLine, innerW, "…")
			if pad := innerW - ansi.StringWidth(cwdLine); pad > 0 {
				cwdLine += strings.Repeat(" ", pad)
			}
			boxRows = append(boxRows, ansiCyan+"│"+ansiReset+ansiDim+cwdLine+ansiReset+ansiCyan+"│"+ansiReset)
		}
		if m.proxy != nil {
			proxyLine := " proxy: " + m.proxy.StatusLine()
			proxyLine = ansi.Truncate(proxyLine, innerW, "…")
			if pad := innerW - ansi.StringWidth(proxyLine); pad > 0 {
				proxyLine += strings.Repeat(" ", pad)
			}
			boxRows = append(boxRows, ansiCyan+"│"+ansiReset+ansiDim+proxyLine+ansiReset+ansiCyan+"│"+ansiReset)
		}
		boxRows = append(boxRows, ansiCyan+"├"+strings.Repeat("─", innerW)+"┤"+ansiReset)
	}

	itemRowIndices := make([]int, len(items))
	startItem := 0
	endItem := len(items)
	if m.menuRenaming {
		prompt := " Rename: " + m.menuRenameBuf + "█"
		prompt = ansi.Truncate(prompt, innerW, "…")
		if pad := innerW - ansi.StringWidth(prompt); pad > 0 {
			prompt += strings.Repeat(" ", pad)
		}
		boxRows = append(boxRows, ansiCyan+"│"+ansiReset+prompt+ansiCyan+"│"+ansiReset)
		hint := ansiDim + " Enter: Save · Esc: Cancel" + ansiReset
		hint = ansi.Truncate(hint, innerW, "")
		if hPad := innerW - ansi.StringWidth(hint); hPad > 0 {
			hint += strings.Repeat(" ", hPad)
		}
		boxRows = append(boxRows, ansiCyan+"│"+ansiReset+hint+ansiCyan+"│"+ansiReset)
	} else {
		maxItems := len(body) - len(boxRows) - 1
		if maxItems < 1 {
			maxItems = 1
		}
		if len(items) > maxItems {
			if m.menuCursor >= maxItems {
				startItem = m.menuCursor - maxItems + 1
			}
			if startItem+maxItems > len(items) {
				startItem = len(items) - maxItems
			}
			if startItem < 0 {
				startItem = 0
			}
			endItem = startItem + maxItems
			if endItem > len(items) {
				endItem = len(items)
			}
		}
		for i := startItem; i < endItem; i++ {
			item := items[i]
			itemRowIndices[i] = len(boxRows)
			prefix := "  "
			if item.kind == menuItemSwitchTab {
				if item.active {
					prefix = "● "
				} else if item.exited {
					prefix = "○ "
				}
			}
			left := prefix + item.label
			right := item.shortcut
			availLeft := innerW - ansi.StringWidth(right) - 1
			if availLeft < 4 {
				availLeft = innerW
				right = ""
			}
			left = ansi.Truncate(left, availLeft, "…")
			gap := innerW - ansi.StringWidth(left) - ansi.StringWidth(right)
			if gap < 0 {
				gap = 0
			}
			content := left + strings.Repeat(" ", gap) + ansiDim + right + ansiReset
			if i == m.menuCursor {
				plain := left + strings.Repeat(" ", gap) + right
				plain = ansi.Truncate(plain, innerW, "")
				if p2 := innerW - ansi.StringWidth(plain); p2 > 0 {
					plain += strings.Repeat(" ", p2)
				}
				content = "\x1b[7m" + plain + ansiReset
			}
			boxRows = append(boxRows, ansiCyan+"│"+ansiReset+content+ansiCyan+"│"+ansiReset)
		}
	}
	boxRows = append(boxRows, ansiCyan+"└"+strings.Repeat("─", innerW)+"┘"+ansiReset)

	boxH := len(boxRows)
	if boxH > len(body) {
		boxH = len(body)
		boxRows = boxRows[:boxH]
	}
	boxTop := 0
	boxLeft := width - boxW
	if boxLeft < 0 {
		boxLeft = 0
	}

	m.menuBox = menuBoxRect{
		valid:  true,
		top:    chromeReservedRows + boxTop,
		bottom: chromeReservedRows + boxTop + boxH,
		left:   boxLeft,
		right:  boxLeft + boxW,
	}

	if !m.menuRenaming {
		for i := startItem; i < endItem; i++ {
			r := itemRowIndices[i]
			if r > 0 && r < boxH-1 {
				m.menuHits = append(m.menuHits, menuHitRect{
					row:    chromeReservedRows + boxTop + r,
					startX: boxLeft + 1,
					endX:   boxLeft + boxW - 1,
					index:  i,
				})
			}
		}
	}

	out := make([]string, len(body))
	copy(out, body)
	for r := 0; r < boxH; r++ {
		line := out[boxTop+r]
		lw := ansi.StringWidth(line)
		if lw < width {
			line += strings.Repeat(" ", width-lw)
		}
		leftPart := ansi.Cut(line, 0, boxLeft)
		rightPart := ansi.Cut(line, boxLeft+boxW, width)
		out[boxTop+r] = leftPart + ansiReset + boxRows[r] + ansiReset + rightPart
	}
	return out
}
