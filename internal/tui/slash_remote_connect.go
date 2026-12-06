package tui

// slash_remote_connect.go — the `/remote-control connect` and
// `/remote-control disconnect` sub-commands.
//
// These are the in-place versions of `--remote-host`: the same switch, without
// relaunching the TUI. The work runs off the Update goroutine because a mesh
// handshake takes tens of seconds, and the screen has to stay responsive while it
// happens.

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// remoteSwitchDoneMsg reports the outcome of a switch back to the Update loop.
type remoteSwitchDoneMsg struct {
	host string
	err  error
}

// handleRemoteControlConnect intercepts the connect/disconnect forms and reports
// whether it handled the command.
//
//	/remote-control connect <host>
//	/remote-control disconnect
//	/remote-control                 (the on/off switch, handled by the caller)
func (m *RootModel) handleRemoteControlConnect(args string) (tea.Cmd, bool) {
	fields := strings.Fields(strings.TrimSpace(args))
	if len(fields) == 0 {
		return nil, false
	}
	switch strings.ToLower(fields[0]) {
	case "connect":
		if len(fields) < 2 {
			m.slashRespond("/remote-control connect", "Usage: /remote-control connect <host>\n"+
				"The host is one from `remote-control list` — a name, a unique name prefix, or an instance id.")
			return nil, true
		}
		host := fields[1]
		m.SetInputNotice(fmt.Sprintf("connecting to %s… (this takes a few seconds)", host))
		return func() tea.Msg {
			return remoteSwitchDoneMsg{host: host, err: m.switchRemoteHostAsync(host)}
		}, true
	case "disconnect":
		if m.session.remoteHost == "" {
			m.slashRespond("/remote-control disconnect", "This session is already running on this machine.")
			return nil, true
		}
		m.SetInputNotice("disconnecting from the remote host…")
		return func() tea.Msg {
			return remoteSwitchDoneMsg{err: m.switchRemoteHostAsync("")}
		}, true
	}
	return nil, false
}

// handleRemoteSwitchDone turns the async result into the screen's response.
func (m *RootModel) handleRemoteSwitchDone(msg remoteSwitchDoneMsg) tea.Cmd {
	if msg.err != nil {
		// The session kept the engine it had, so say that rather than leaving
		// the user wondering whether they are remote or local.
		m.slashRespond("/remote-control connect", fmt.Sprintf("could not switch to %q: %v\nStill running on %s.",
			msg.host, msg.err, m.engineLocation()))
		return nil
	}
	if msg.host == "" {
		m.SetInputNotice("now running on this machine")
		return nil
	}
	m.SetInputNotice(fmt.Sprintf("now running on %s", msg.host))
	return nil
}

// engineLocation names where the current conversation runs, for status lines.
func (m *RootModel) engineLocation() string {
	if m == nil {
		return "this machine"
	}
	if host := m.session.remoteHost; host != "" {
		return host
	}
	return "this machine"
}
