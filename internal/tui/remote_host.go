package tui

// remote_host.go — the --remote-host session state.
//
// --remote-host names a machine from `remote-control list`; /terminal then runs
// there over the mesh while the turn engine stays local. This file owns the two
// things that state needs: surfacing a failed connection, and closing the
// session's mesh service when the session ends.

import (
	"context"
	"fmt"
	"strings"

	"github.com/justwasm/pigasus/internal/infra/meshdial"
)

// resolveRemoteHost turns what the user typed into an instance id.
//
// `remote-control list` prints both, so a name has to work: pasting a UUID is
// not something anyone will do twice. An exact id wins; otherwise an exact name
// match, then a unique prefix, so `--remote-host pigasus-desk` works without
// being ambiguous. Anything ambiguous is an error rather than a guess — driving
// the wrong machine's terminal is not a mistake to make silently.
func resolveRemoteHost(ctx context.Context, want string) (string, error) {
	want = strings.TrimSpace(want)
	if want == "" {
		return "", fmt.Errorf("no remote host given")
	}
	instances, err := meshdial.ListInstances(ctx)
	if err != nil {
		return "", fmt.Errorf("cannot list instances: %w", err)
	}
	for _, in := range instances {
		if in.ID == want {
			return in.ID, nil
		}
	}
	var byName, byPrefix []meshdial.Instance
	for _, in := range instances {
		switch {
		case in.Name == want:
			byName = append(byName, in)
		case strings.HasPrefix(in.Name, want):
			byPrefix = append(byPrefix, in)
		}
	}
	pick := func(list []meshdial.Instance) (string, error) {
		if len(list) == 1 {
			return list[0].ID, nil
		}
		names := make([]string, 0, len(list))
		for _, in := range list {
			names = append(names, in.Name+" ("+in.ID+")")
		}
		return "", fmt.Errorf("%q matches %d instances: %s", want, len(list), strings.Join(names, ", "))
	}
	if len(byName) > 0 {
		return pick(byName)
	}
	if len(byPrefix) > 0 {
		return pick(byPrefix)
	}
	return "", fmt.Errorf("no instance named %q; run `remote-control list` to see them", want)
}

// noteMeshTerminalFailure tells the user that --remote-host could not connect
// and /terminal fell back to this machine.
//
// It goes through the input notice rather than a transcript row because the
// session is still usable and the message has to be visible immediately — a row
// can scroll away before the user wonders why their command ran locally.
func (m *RootModel) noteMeshTerminalFailure(err error) {
	if m == nil || err == nil {
		return
	}
	m.SetInputNotice(fmt.Sprintf("remote host %q unavailable: %v — /terminal is using this machine",
		m.session.remoteHost, err))
}
