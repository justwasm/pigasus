package tui

import (
	"context"
	"testing"
)

// TestSwitchRemoteHostDisconnectKeepsTheLocalEngine pins the switch-back path.
//
// Disconnecting must leave a working local engine: the alternative is a session
// whose engine still points at a connection that has been released, so every
// later turn fails with no way back except a relaunch.
func TestSwitchRemoteHostDisconnectKeepsTheLocalEngine(t *testing.T) {
	m := &RootModel{}
	m.session.remoteHost = "pigasus-desktop"
	m.session.remoteAgent = true
	m.session.remoteHostWarning = "stale warning"

	if err := m.switchRemoteHost(context.Background(), ""); err != nil {
		t.Fatalf("switch back: %v", err)
	}

	if m.session.remoteHost != "" {
		t.Errorf("remoteHost = %q, want empty", m.session.remoteHost)
	}
	if m.session.remoteAgent {
		t.Error("remoteAgent must be cleared, or the remote-agent model allow-list applies again")
	}
	if m.session.remoteHostWarning != "" {
		t.Error("the stale warning must go")
	}
	if m.turn.engine == nil {
		t.Fatal("no engine after disconnecting: every turn would fail")
	}
	if m.remote.mesh != nil {
		t.Error("the mesh connection must be released")
	}
}

// TestEngineLocationNamesTheRemoteHost keeps the status line honest: a user who
// switched hosts needs to know where the conversation runs.
func TestEngineLocationNamesTheRemoteHost(t *testing.T) {
	m := &RootModel{}
	if got := m.engineLocation(); got != "this machine" {
		t.Errorf("got %q", got)
	}
	m.session.remoteHost = "pigasus-desktop"
	if got := m.engineLocation(); got != "pigasus-desktop" {
		t.Errorf("got %q", got)
	}
}

// TestHandleRemoteControlConnectNeedsAHost keeps `/remote-control connect` with
// no argument from starting a handshake to nowhere.
func TestHandleRemoteControlConnectNeedsAHost(t *testing.T) {
	m := &RootModel{}
	cmd, handled := m.handleRemoteControlConnect("connect")
	if !handled {
		t.Fatal("connect must be handled, not fall through to the on/off switch")
	}
	if cmd != nil {
		t.Fatal("no host means no work to start")
	}
}

// TestHandleRemoteControlLeavesTheSwitchAlone keeps `/remote-control on` on the
// original path: connect/disconnect must not swallow the on/off forms.
func TestHandleRemoteControlLeavesTheSwitchAlone(t *testing.T) {
	m := &RootModel{}
	for _, args := range []string{"on", "off", ""} {
		if _, handled := m.handleRemoteControlConnect(args); handled {
			t.Errorf("%q was taken by the connect handler", args)
		}
	}
}
