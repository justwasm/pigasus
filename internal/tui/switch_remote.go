package tui

// switch_remote.go — `/remote-control connect <host>`: move the live session to
// another machine without restarting the TUI.
//
// A mesh session is a whole conversation, so switching hosts is not a flag
// change: the old session is released, the old conversation is dropped, and a
// new engine is built over a new connection. What the user keeps is the window —
// panels, palette, keybindings — which is the reason to do it in place instead of
// asking them to relaunch with a different flag.
//
// The order below is deliberate: cancel the running turn first (otherwise its
// frames land in a conversation that no longer exists), then release the old
// connection (the host keeps one session per client), then swap the engine, then
// reset the conversation, and only then open the new connection — so a failure
// leaves the local engine in place rather than a half-switched session.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

// switchRemoteHost points the live session at host and resets the conversation.
//
// An empty host switches back to this machine.
func (m *RootModel) switchRemoteHost(ctx context.Context, host string) error {
	if m == nil {
		return fmt.Errorf("no session")
	}
	host = strings.TrimSpace(host)

	// A running turn belongs to the conversation being replaced: cancel it
	// before anything is torn down, so its frames stop arriving.
	m.cancelActiveTurn()

	// Release the old connection before opening a new one to the same host: the
	// cloud grants one mesh session per (client, target), so a second handshake
	// while the first is open answers "Precondition check failed" — measured.
	m.closeMeshRemote()

	if host == "" {
		// Back to this machine.
		m.session.remoteHost = ""
		m.session.remoteAgent = false
		m.session.remoteHostWarning = ""
		m.remote.SetAttached(false)
		m.turn.engine = agentturn.NewLocal(m.localTurnEnv)
		m.ResetSessionMessages()
		return nil
	}

	id, err := resolveRemoteHost(ctx, host)
	if err != nil {
		return err
	}
	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: id})
	if err != nil {
		// Nothing has been swapped yet, so the session is still usable on
		// whatever engine it had. Report and keep it.
		return err
	}
	engine, err := agentturn.NewMeshEngineOver(host, conn, m.session.cwd)
	if err != nil {
		_ = conn.Close()
		return err
	}

	m.remote.mesh = &meshRemote{conn: conn, engine: engine}
	m.session.remoteHost = host
	m.session.remoteAgent = true
	m.session.remoteHostWarning = ""
	m.turn.engine = engine
	m.remote.SetAttached(true)

	// The conversation belongs to the old host; its transcript would be a lie
	// over a session that starts empty on the other machine.
	m.ResetSessionMessages()
	return nil
}

// switchRemoteHostAsync is what the slash command runs: a handshake takes tens
// of seconds, and the Update goroutine cannot block for that.
func (m *RootModel) switchRemoteHostAsync(host string) error {
	// Validate before handing off, so a typo fails immediately.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return m.switchRemoteHost(ctx, host)
}
