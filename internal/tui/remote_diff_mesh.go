package tui

// remote_diff_mesh.go — /diff in a `--remote-host` (WebRTC mesh) session.
//
// # Why this file exists
//
// `remote_diff.go` builds the panel from the remote-agent proxy's
// `getTurnDiff`, which returns both full versions of every changed file. That
// RPC belongs to the remote-agent proxy protocol; a mesh session has no such
// call. So `prepareRemoteDiff` asserted the engine was a
// `*agentturn.RemoteAgentEngine` and, in a mesh session, answered
// "remote agent: no engine" — a panel that said the feature was broken rather
// than absent.
//
// 【一手】 the mesh DOES carry the information, in the form the host writes it:
// `GetCascadeTrajectory` returns every step, and a file edit is a
// `fileChange` step whose `absolutePathUri` names the file and whose
// `diff.unifiedDiff.lines[]` carries the change with each line typed
// INSERT / DELETE / UNCHANGED. `remotesession.parseStep` already flattens that
// into `Step.Text` (the path) and `Step.Output` (the rendered diff), which is
// what this file turns back into the panel's shape.
//
// What a mesh session cannot produce is the *original and modified full
// contents* the proxy returns. Rather than pretend, the panel gets the unified
// diff only: `original`/`modified` stay empty and the inline body renders from
// `codeLines`. That is a real difference from the remote-agent path, and the
// empty versions make it visible instead of fabricating text.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

// meshDiffFromTrajectory folds a trajectory's file-change steps into the diff
// panel's cache.
//
// One file can be edited more than once in a turn, so later steps win: the panel
// shows the file's final state for the turn, which is what the remote-agent
// path's file map does too.
func meshDiffFromTrajectory(traj remotesession.Trajectory) *remoteDiffCache {
	files := map[string]remoteFileDiff{}
	codeLines := map[string][]string{}

	for _, step := range traj.Steps {
		path := strings.TrimSpace(step.Text)
		if path == "" || step.Output == "" {
			// Not a file-change step: only those carry both a path and a diff
			// body. A command step has a command line and stdout, an answer has
			// prose, and neither is a file diff.
			continue
		}
		if !looksLikeFileURI(path) {
			continue
		}
		added, deleted := countDiffLines(step.Output)
		files[normaliseFileURI(path)] = remoteFileDiff{added: added, deleted: deleted}
		codeLines[normaliseFileURI(path)] = strings.Split(step.Output, "\n")
	}

	return &remoteDiffCache{files: files, codeLines: codeLines, loaded: true}
}

// looksLikeFileURI reports whether s names a file rather than being prose.
//
// The trajectory's step text is "the edited file's path" for a file change and
// something else entirely for every other step kind, so this is the cheapest
// reliable discriminator: a URI with a scheme, or an absolute path.
func looksLikeFileURI(s string) bool {
	if strings.Contains(s, "://") {
		return true
	}
	return strings.HasPrefix(s, "/")
}

// normaliseFileURI strips the scheme so a path keys the map the same way a
// local diff would.
func normaliseFileURI(s string) string {
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		// file:///a/b → /a/b
		if j := strings.Index(rest, "/"); j >= 0 {
			return rest[j:]
		}
		return rest
	}
	return s
}

// countDiffLines counts the + and - lines in a rendered unified diff.
//
// The renderer in remotesession prefixes each line with its marker, so the
// count is by first byte. Header lines (`---` / `+++`) are skipped because a
// diff that reported them would over-count every file by two.
func countDiffLines(rendered string) (added, deleted int) {
	for _, line := range strings.Split(rendered, "\n") {
		switch {
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"):
			continue
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			deleted++
		}
	}
	return added, deleted
}

// prepareRemoteDiffMesh fetches the mesh conversation's trajectory and folds its
// file changes into the panel cache.
func (m *RootModel) prepareRemoteDiffMesh() error {
	mesh, err := m.meshRemoteFor()
	if err != nil {
		m.diff.remote = &remoteDiffCache{loaded: true, err: err}
		return err
	}
	// The cascade id lives on the turn engine: it is the id the host minted for
	// this conversation, and the trajectory can only be read by name.
	cascade := ""
	if mesh.engine != nil {
		cascade = mesh.engine.CascadeID()
	}
	if cascade == "" {
		// Before the first turn there is no conversation to ask about; the
		// panel should show its empty state, not an error.
		m.diff.remote = &remoteDiffCache{files: map[string]remoteFileDiff{}, loaded: true}
		return nil
	}
	if mesh.conn == nil {
		m.diff.remote = &remoteDiffCache{loaded: true, err: errNoMeshSession}
		return errNoMeshSession
	}
	ctx, cancel := context.WithTimeout(context.Background(), diffFetchTimeout)
	defer cancel()
	traj, err := mesh.conn.ReadTrajectory(ctx, cascade)
	if err != nil {
		m.diff.remote = &remoteDiffCache{loaded: true, err: err}
		return err
	}
	m.diff.remote = meshDiffFromTrajectory(traj)
	return nil
}

// diffFetchTimeout bounds one GetCascadeTrajectory. The trajectory of a long turn
// is large, but the call itself is a single request/response.
const diffFetchTimeout = 30 * time.Second

// errNoMeshSession is what the diff panel says when neither path applies.
var errNoMeshSession = errors.New("remote diff: no remote session")
