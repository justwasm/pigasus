package terminalpanel

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/rcterminal"
)

// ChromeHitKind classifies one clickable region of the host-drawn chrome.
type ChromeHitKind int

const (
	// ChromeSwitchTab selects the tab with ID.
	ChromeSwitchTab ChromeHitKind = iota
	// ChromeCloseTab closes the tab with ID.
	ChromeCloseTab
	// ChromeNewTab opens a new tab.
	ChromeNewTab
	// ChromeOpenMenu opens the active tab's menu.
	ChromeOpenMenu
)

// ChromeHit is one clickable region of the chrome row. Rows are relative to
// the chrome itself (always 0), so a host adds its own offset when hit-testing.
type ChromeHit struct {
	StartX int
	EndX   int
	Kind   ChromeHitKind
	ID     string
}

// ChromeState is everything the top bar shows. It is a plain value so the host
// can hold one chrome above heterogeneous tabs, only some of which are
// terminals: nothing here reaches into a panel.
type ChromeState struct {
	Tabs []TabInfo
	// Width is the chrome's full width in columns.
	Width int
	// Status is a short badge for the active tab, e.g. "Running" or "idle".
	Status string
	// Cwd and Size are shown dimmed when there is room.
	Cwd  string
	Size string
	// Hint is the key legend shown when there is room.
	Hint string
	// MenuOpen highlights the menu button when the host menu is open.
	MenuOpen bool
}

// RenderChrome draws the single top bar and reports its clickable regions.
//
// This is the only implementation of the tab bar: a host that owns the chrome
// calls it directly, and the terminal panel does not draw a bar of its own when
// a host says it owns the row.
func RenderChrome(s ChromeState) (string, []ChromeHit) {
	width := max(1, s.Width)
	tabs := s.Tabs
	if len(tabs) == 0 {
		tabs = []TabInfo{{Title: "Terminal", Active: true}}
	}

	type seg struct {
		text   string
		labelW int
		closeW int
		totalW int
		id     string
	}
	segs := make([]seg, len(tabs))
	active := 0
	for i, tab := range tabs {
		if tab.Active {
			active = i
		}
		label := tab.Title
		if label == "" {
			label = tab.ID
		}
		if label == "" {
			label = fmt.Sprintf("tab-%d", i+1)
		}
		maxLabel := 20
		if len(tabs) == 1 {
			maxLabel = 32
		}
		if ansi.StringWidth(label) > maxLabel {
			label = ansi.Truncate(label, maxLabel, "…")
		}
		statusMarker, statusColor := programStatusMarker(tab.Status)
		labelPart := fmt.Sprintf(" %d:%s%s ", i+1, label, statusMarker)
		rendered := ansiGray + labelPart + "× " + ansiReset
		if tab.Active {
			rendered = ansiBold + "\x1b[7m" + labelPart + "× " + ansiReset
		} else if statusColor != "" {
			rendered = ansiBold + statusColor + labelPart + "× " + ansiReset
		} else if tab.Exited {
			rendered = ansiDim + labelPart + "× " + ansiReset
		}
		segs[i] = seg{
			text:   rendered,
			labelW: ansi.StringWidth(labelPart),
			closeW: ansi.StringWidth("×"),
			totalW: ansi.StringWidth(rendered),
			id:     tab.ID,
		}
	}

	// The menu button is always shown: it is the only discoverable way into
	// the active tab's menu for a mouse user.
	menuText := "[\u2261 Menu]"
	if width < 44 {
		menuText = "[\u2261]"
	}
	menu := ansiCyan + menuText + ansiReset
	if s.MenuOpen {
		menu = ansiBold + "\x1b[7m" + menuText + ansiReset
	}

	status := ""
	if s.Status != "" {
		switch {
		case strings.HasPrefix(s.Status, "Running"):
			status = ansiGreen + "\u25cf " + s.Status + ansiReset
		case strings.HasPrefix(s.Status, "Exited"):
			status = ansiYellow + "\u25cb " + s.Status + ansiReset
		case strings.HasPrefix(s.Status, "Error"):
			status = ansiRed + "\u2717 " + s.Status + ansiReset
		default:
			status = ansiGray + s.Status + ansiReset
		}
	}

	// The right side is chosen richest-first, and tabs keep priority: the
	// active tab and the menu button always fit before any metadata is shown.
	base := ansi.StringWidth(menu) + 1
	right := ""
	for _, cand := range []string{
		strings.Join(nonEmpty(s.Hint, dim(s.Cwd+" \u00b7 "+s.Size), dim(s.Size), status), " "),
		strings.Join(nonEmpty(dim(s.Cwd), dim(s.Size), status), " "),
		strings.Join(nonEmpty(status, dim(s.Size)), " "),
		status,
		"",
	} {
		if ansi.StringWidth(cand)+1+base+min(segs[active].totalW, width/2) <= width {
			right = cand
			break
		}
	}
	if right != "" {
		right += " "
	}
	right += menu
	avail := width - ansi.StringWidth(right) - 1
	if avail < 4 {
		avail = width - ansi.StringWidth(right)
	}
	avail = max(0, avail)

	// Show a contiguous window of tabs around the active one.
	start, end := active, active+1
	used := segs[active].totalW
	for {
		grew := false
		if end < len(segs) && used+segs[end].totalW+1+overflowLen(len(segs)-(end+1)+start) <= avail {
			used += segs[end].totalW + 1
			end++
			grew = true
		}
		if start > 0 && used+segs[start-1].totalW+1+overflowLen((len(segs)-end)+(start-1)) <= avail {
			used += segs[start-1].totalW + 1
			start--
			grew = true
		}
		if !grew {
			break
		}
	}

	var parts []string
	var hits []ChromeHit
	x := 0
	for i := start; i < end; i++ {
		text := segs[i].text
		w := ansi.StringWidth(text)
		if x+w > avail && avail > 0 {
			text = ansi.Truncate(text, avail-x, "…")
			w = ansi.StringWidth(text)
		}
		labelEnd := x + segs[i].labelW
		hits = append(hits, ChromeHit{StartX: x, EndX: labelEnd, Kind: ChromeSwitchTab, ID: segs[i].id})
		hits = append(hits, ChromeHit{StartX: labelEnd, EndX: labelEnd + segs[i].closeW, Kind: ChromeCloseTab, ID: segs[i].id})
		parts = append(parts, text)
		x += w + 1
	}
	if hidden := len(segs) - (end - start); hidden > 0 {
		marker := ansiGray + fmt.Sprintf("+%d", hidden) + ansiReset
		parts = append(parts, marker)
		x += ansi.StringWidth(marker) + 1
	}
	plus := ansiCyan + "[+]" + ansiReset
	if x+ansi.StringWidth(plus) <= avail {
		hits = append(hits, ChromeHit{StartX: x, EndX: x + ansi.StringWidth(plus), Kind: ChromeNewTab})
		parts = append(parts, plus)
	}

	left := strings.Join(parts, " ")
	if x <= avail {
		hits = append(hits, ChromeHit{StartX: 0, EndX: 0, Kind: ChromeOpenMenu})
	}
	// The menu button sits at the far right, so its region is resolved from the
	// finished line rather than from the left-to-right cursor.
	leftW := ansi.StringWidth(left)
	gap := width - leftW - ansi.StringWidth(right)
	if gap < 0 {
		gap = 0
		left = ansi.Truncate(left, width, "")
		leftW = ansi.StringWidth(left)
		gap = max(0, width-leftW-ansi.StringWidth(right))
	}
	line := left + strings.Repeat(" ", gap) + right
	if pad := width - ansi.StringWidth(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	// Drop the placeholder menu region and record the real one.
	if n := len(hits); n > 0 && hits[n-1].Kind == ChromeOpenMenu {
		hits = hits[:n-1]
	}
	menuEnd := ansi.StringWidth(line)
	menuStart := menuEnd - ansi.StringWidth(menuText)
	if menuStart >= 0 {
		hits = append(hits, ChromeHit{StartX: menuStart, EndX: menuEnd, Kind: ChromeOpenMenu})
	}
	return line, hits
}

func dim(s string) string {
	if s == "" {
		return ""
	}
	return ansiDim + s + ansiReset
}

func programStatusMarker(status *rcterminal.ProgramStatus) (string, string) {
	if status == nil {
		return "", ""
	}
	switch status.State {
	case "working":
		return " ◌", ansiCyan
	case "blocked":
		return " !", ansiYellow
	case "done":
		return " •", ansiGreen
	case "error":
		return " ×", ansiRed
	case "idle", "clear":
		return "", ""
	default:
		return "", ""
	}
}

func nonEmpty(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func overflowLen(hidden int) int {
	if hidden <= 0 {
		return 0
	}
	return len(fmt.Sprintf(" +%d", hidden))
}
