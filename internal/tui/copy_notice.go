package tui

import (
	"fmt"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const copyNoticeTTL = 2 * time.Second

// copyNoticeExpiredMsg identifies the copy notice whose timer has elapsed.
type copyNoticeExpiredMsg struct {
	generation uint64
}

// copyInputSelectionCmd reports an explicit composer copy in the bottom status row.
func (m *RootModel) copyInputSelectionCmd(text string) tea.Cmd {
	if text == "" {
		return nil
	}
	m.display.transientNotice = fmt.Sprintf("Copied %d characters", utf8.RuneCountInString(text))
	m.display.transientNoticeGen++
	generation := m.display.transientNoticeGen
	return tea.Batch(m.copySelectionCmd(text), tea.Tick(copyNoticeTTL, func(time.Time) tea.Msg {
		return copyNoticeExpiredMsg{generation: generation}
	}))
}
