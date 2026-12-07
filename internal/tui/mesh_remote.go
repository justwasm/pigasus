package tui

// mesh_remote.go — the --remote-host session's single mesh connection.
//
// Turns and terminals go to the same remote host, and the cloud grants one mesh
// session per (client, target) pair: a second dial while the first is open
// answers "Precondition check failed". So the connection is established once,
// here, and both the turn engine and the terminal service borrow it.
//
// This replaces the earlier shape where remote_terminal.go dialed its own
// session — which worked only as long as a session never needed both.

import (
	"context"
	"fmt"
	"strings"

	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

// meshRemote owns the session and the two consumers built over it.
type meshRemote struct {
	conn    *remotesession.Conn
	engine  *agentturn.MeshEngine
	termSvc TerminalService
}

// meshRemoteFor returns the session's mesh connection, opening it on first use.
//
// The connection is lazy because a session that never sends a turn and never
// opens a terminal should not pay for a handshake.
func (m *RootModel) meshRemoteFor() (*meshRemote, error) {
	if m.remote.mesh != nil {
		return m.remote.mesh, nil
	}
	host := m.session.remoteHost
	if host == "" {
		return nil, fmt.Errorf("no remote host configured")
	}

	// No context of our own here, and no defer-cancel.
	//
	// rcmesh.Dial derives the peer's lifetime from the context it is given, so a
	// cancel when this function returns tears down the session it just built.
	// Measured by driving the real TUI through a pty: StartCascade reached the
	// host and was answered (the request left in the same millisecond), and then
	// nothing — the prompt's SendUserCascadeMessage never arrived, and the host
	// logged only reqID=1. The banner said "remote workspace" and the spinner ran
	// for four minutes. The CLI path hit the same trap twice (defer-cancel, then
	// context.WithoutCancel) and was fixed the same way: pass the caller's context
	// through untouched and let meshdial.Config.Timeout bound the handshake, since
	// meshdial already defaults to 90 s for exactly this reason.
	//
	// The session is closed by closeMeshRemote, which is also what releases the
	// host's cloud slot.
	ctx := context.Background()
	// The flag takes a name or an id; resolving it here means a typo fails with
	// "no instance named X" rather than a mesh timeout.
	id, err := resolveRemoteHost(ctx, host)
	if err != nil {
		return nil, err
	}
	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: id})
	if err != nil {
		return nil, err
	}

	m.remote.mesh = &meshRemote{conn: conn}
	return m.remote.mesh, nil
}

// meshEngine returns the turn engine that runs conversations on the remote host.
//
// It is built over the shared connection, so a turn and a terminal coexist on
// one session instead of competing for the host's single slot.
func (m *RootModel) meshEngine() (*agentturn.MeshEngine, error) {
	shared, err := m.meshRemoteFor()
	if err != nil {
		return nil, err
	}
	if shared.engine == nil {
		engine, err := agentturn.NewMeshEngineOver(m.session.remoteHost, shared.conn, m.session.cwd)
		if err != nil {
			return nil, err
		}
		shared.engine = engine
	}
	return shared.engine, nil
}

// meshTerminalService returns the terminal service over the same connection.
func (m *RootModel) meshTerminalService() (TerminalService, error) {
	shared, err := m.meshRemoteFor()
	if err != nil {
		return nil, err
	}
	if shared.termSvc == nil {
		shared.termSvc = newMeshTerminalServiceOn(shared.conn)
	}
	return shared.termSvc, nil
}

// meshFallbackReason turns a connection failure into a line a user can act on.
//
// The raw error is a protobuf dump — "initiateMeshSession: HTTP 400:
// {error:{code:400,message:Precondition check failed.,status:FAILED_PRECONDITION}}"
// — and the one word that matters, FAILED_PRECONDITION, means the host is not
// accepting a session right now. Naming the host and the next step is worth more
// than the dump; the dump goes to the log.
func meshFallbackReason(host string, err error) string {
	reason := "the connection failed"
	if err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "Precondition check failed"),
			strings.Contains(msg, "FAILED_PRECONDITION"):
			// Measured: this is what the cloud answers when the target is not
			// accepting a mesh session — its instance status is not CONNECTED,
			// or a previous session on it has not been released. Restarting the
			// daemon on the host is the reliable cure.
			reason = "the host is not accepting a session right now (it may be starting, " +
				"or still holding a previous one) — retry, or restart `remote-control serve` on it"
		case strings.Contains(msg, "no answer"):
			reason = "the host did not answer the handshake — retry"
		case strings.Contains(msg, "no instance named"), strings.Contains(msg, "matches"):
			reason = "no such host — check `remote-control list`"
		case strings.Contains(msg, "PERMISSION_DENIED"), strings.Contains(msg, "403"):
			reason = "the account was refused — run `pig asus` to sign in again"
		default:
			reason = msg
		}
	}
	return fmt.Sprintf("remote host %q: %s. This session is using this machine.", host, reason)
}

// closeMeshRemote releases the session, which frees the host's cloud slot.
//
// Closing the terminal service is not enough: the engine holds the session, so
// the connection is closed here and both consumers are dropped.
func (m *RootModel) closeMeshRemote() {
	if m == nil || m.remote.mesh == nil {
		return
	}
	mesh := m.remote.mesh
	m.remote.mesh = nil
	m.remote.termService = nil
	mesh.close()
}

// close releases the detached mesh resources without reading its former host.
func (r *meshRemote) close() {
	if r == nil {
		return
	}
	if r.engine != nil {
		_ = r.engine.Close()
	}
	if closer, ok := r.termSvc.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
	if r.conn != nil {
		_ = r.conn.Close()
	}
}
