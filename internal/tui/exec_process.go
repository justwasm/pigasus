package tui

import (
	"os/exec"

	tea "charm.land/bubbletea/v2"
)

// execProcess keeps runtime-owned subprocess callbacks attached to this session.
func (m *RootModel) execProcess(command *exec.Cmd, callback tea.ExecCallback) tea.Cmd {
	return tea.ExecProcess(command, m.execCallback(callback))
}

// execCallback captures the originating host because runtime callbacks bypass Update commands.
func (m *RootModel) execCallback(callback tea.ExecCallback) tea.ExecCallback {
	send := m.turn.send
	if callback == nil || send == nil {
		return callback
	}
	return func(err error) tea.Msg {
		if msg := callback(err); msg != nil {
			send(msg)
		}
		return nil
	}
}
