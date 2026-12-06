package tui

// remote_unsupported.go — what a mesh session honestly cannot do.
//
// A `--remote-host` / `/remote-control connect` session runs the conversation on
// another machine over the WebRTC mesh. The mesh carries the LanguageServerService
// RPCs the turn and the terminal need (`GetCascadeTrajectory`, `StartCascade`,
// `SendUserCascadeMessage`, `CreateTerminal`, …). It does NOT carry the
// remote-agent *proxy* protocol's environment RPCs, and several slash commands
// were written against that proxy.
//
// When they fell through the type assertion they answered with the wrong thing:
//
//	/plugin       "No plugins installed."   — implied the host had none
//	/permissions  the LOCAL rule list       — implied it described the host
//
// Both are statements about the remote machine that the client cannot make. The
// messages below say what is true instead: the command needs the proxy transport,
// and the remote host is fine.
const (
	// remotePluginUnsupported is /plugin's answer in a mesh session.
	remotePluginUnsupported = "Remote plugins are only available in a --remote-agent session; " +
		"this mesh session has no plugin RPC, so the host's plugins cannot be listed from here."

	// remotePermissionsUnsupported is /permissions' answer in a mesh session.
	remotePermissionsUnsupported = "Remote permission presets are only available in a --remote-agent session; " +
		"this mesh session cannot read the host's rules. Showing the local list here would describe this machine, not the host."
)
