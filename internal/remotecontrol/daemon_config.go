// Package remotecontrol — daemon_config.go: the *Daemon's
// Start-time Config struct. Pure file split out of daemon.go;
// every per-cycle story documented inline below.
//
// Stdlib-only. No third-party deps.
package remotecontrol

import (
	"os"

	"github.com/justwasm/pigasus/agentbrowser"
	"github.com/justwasm/pigasus/internal/rcaudio"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
	"github.com/justwasm/pigasus/internal/remotecontrol/convconfig"
	"github.com/justwasm/pigasus/internal/remotecontrol/fastpush"
	"github.com/justwasm/pigasus/internal/remotecontrol/files"
	"github.com/justwasm/pigasus/internal/remotecontrol/origins"
	"github.com/justwasm/pigasus/internal/remotecontrol/permissions"
	"github.com/justwasm/pigasus/internal/remotecontrol/plugins"
	"github.com/justwasm/pigasus/internal/remotecontrol/projects"
	"github.com/justwasm/pigasus/internal/remotecontrol/resources"
	"github.com/justwasm/pigasus/internal/remotecontrol/terminals"
	"github.com/justwasm/pigasus/internal/remotecontrol/triggers"
	"github.com/justwasm/pigasus/rcterminal"
)

// DefaultPermissions is the file mode used when Config.Permissions is zero.
const DefaultPermissions os.FileMode = 0o600

// Config is the Start-time wiring. Every field has a sensible
// default; only SocketPath is typically set explicitly (to put
// the socket somewhere predictable from a script).
//
// Cycle rc-ws-transport: the SocketPath + Permissions fields are
// the only transport-level concerns Config carries. The TCP+WS
// transport (added in this cycle) reads its bind address from a
// separate remotetransport.TCPConfig and reuses the SessionState,
// Agents, and Reader the dispatcher already holds.
//
// Cycle rc-cascade-start: the Cascades field is the per-process
// cascade registry. nil → NewDispatcher builds a fresh one with
// cascades.RegistryDefaultMax capacity. Every ws connection a
// dashboard opens on a given dispatcher shares this registry
// (matches the brief's "the dispatcher is the cascade home").
type Config struct {
	// Subagents exposes real child sessions to the web conversation view.
	Subagents SubagentRuntime
	// SocketPath is the absolute Unix socket path. Empty means
	// "$TMPDIR/openagy-remote-control-<pid>.sock" or, when
	// $TMPDIR is unset, os.TempDir().
	SocketPath string
	// Permissions is the file mode applied to the socket file.
	// 0o600 by default — the daemon only needs to be reachable
	// from the same user, and the dashboard connects via the
	// user's own session. Tests may lower it.
	Permissions os.FileMode
	// Session is the live snapshot. Required for the status and
	// get_output tools to be useful; tests pass a freshly-built
	// SessionState.
	Session *SessionState
	// Agents is the AgentLister. nil falls back to DefaultAgentLister.
	Agents AgentLister
	// Reader is the OutputReader. nil falls back to DefaultOutputReader,
	// which returns ErrNotFound for any id (good enough for a
	// dashboard smoke test; production wiring swaps it in).
	Reader OutputReader
	// Cascades is the cascade registry. nil → NewDispatcher
	// builds a fresh one with cascades.RegistryDefaultMax capacity.
	// Cycles that need a different cap (the rc-cascade-start
	// test that asserts overflow behavior, for instance) inject
	// a custom-built registry here.
	Cascades *cascades.Registry

	// ListBackend is the seam the four read-only List… methods
	// (rc-list-readonly) call into. nil closures fall back to
	// the per-method DefaultX slice; a fully-zero value is a
	// usable configuration that returns DefaultModelInfo /
	// DefaultSlashCommands / empty slices.
	ListBackend ListBackend

	// StatelessMode disables convstore/disk persistence entirely.
	// Used for in-memory attached agent sessions.
	StatelessMode bool
	// FS is the seam the two read-only filesystem methods
	// (ReadRemoteAgentFile / ReadRemoteAgentDir, cycle
	// rc-file-ops) call into. nil → the dispatcher rejects
	// every read with a -32603 "Internal error" (no FS
	// provider installed); production wiring installs a
	// files.WorkdirScope built from the host's cwd + --add-dir +
	// sandbox flag. Tests inject a files.MemProvider
	// (internal/remotecontrol/files/files.go).
	FS files.Provider

	// LanguageServerFS is the separate read/write filesystem port for StatUri,
	// ReadDir, ReadFile, WriteFile and CreateDirectory with URI params. nil uses
	// files.OSLanguageServerFS to preserve the existing language-server behavior.
	// It never replaces the dashboard FS provider or its scope policy.
	LanguageServerFS files.LanguageServerFS

	// Projects is the seam the three project-CRUD methods
	// (ListRemoteAgentProjects / CreateRemoteAgentProject /
	// UpdateRemoteAgentProject, cycle rc-projects) call into.
	// nil → the dispatcher rejects every project call with
	// a -32603 "Internal error"; production wiring installs
	// a projects.FSStore rooted at $ANTIGRAVITY_HOME/projects/.
	Projects projects.Store

	// Uploads is the seam UploadProjectFile writes through.
	// nil → that method answers -32603 ("no upload store
	// installed") while the CRUD methods keep working.
	// Production wiring installs a projects.FSUploadStore rooted
	// at $ANTIGRAVITY_HOME/projects/, so uploads land under
	// <root>/<project-id>/uploads/.
	Uploads projects.UploadStore

	// Conversations is the seam the three destructive
	// methods introduced in cycle
	// rc-conversation-deletions —
	// DeleteRemoteAgentMessage /
	// DeleteRemoteAgentConversation — call into. nil →
	// the dispatcher rejects every conversation-delete
	// call with a -32603. Production wires an
	// FSConversationStore (convstore_fs.go); tests
	// inject a MemConversationStore (convstore_helpers.go).
	Conversations ConversationStore

	// AuthState is the threadsafe holder the rich-status
	// tool reads from and SetRemoteControlSession
	// writes to. nil → the dispatcher fabricates a
	// fresh AuthState so the auth block on the wire is
	// present but empty.
	//
	// Cycle rc-status-tool adds this.
	AuthState *AuthState

	// DaemonMeta is the small block the rich-status
	// tool emits as the `daemon` field on the wire.
	// nil → the dispatcher fabricates a
	// zero-valued DaemonMeta.
	//
	// Cycle rc-status-tool adds this.
	DaemonMeta *DaemonMeta

	// Commit is the build-time git SHA the
	// remoteControlVersion RPC surfaces as
	// `daemon_sha`. Empty → the dispatcher returns
	// "unknown". Forward-compatible with a future
	// build-label string via `BuildLabel` below.
	//
	// Cycle rc-status-tool adds this.
	Commit string

	// BuildLabel is the build-time label the
	// remoteControlVersion RPC surfaces as
	// `build_label`. Empty → the dispatcher returns
	// "unknown".
	BuildLabel string

	// MessageBackend is the cascade's runtime seam.
	// nil → every cascade routes its turns through the
	// `StubBackend` seeded by `cascades.New`. A non-nil
	// value is what the cascade's lazy `Backend()`
	// accessor picks on first Send call so the cascade
	// doesn't pin a transport at construction time.
	//
	// Cycle rc-piagent-bind adds this.
	MessageBackend cascades.Backend

	// DefaultModel is the model a cascade runs on when neither the request
	// nor the session names one.
	//
	// The daemon starts long before a model is chosen, so Session.Model is
	// normally empty; without this the dispatcher fell to a compiled-in
	// "gemini-3.8-flash-high" and silently ignored the user's selection in
	// settings.json — measured: a turn asked for gemini while the user had
	// DeepSeek selected, and the reply came back empty.
	DefaultModel string

	// Browser is the seam the three agent↔browser RPCs
	// (SubscribeToAgentBrowserRequests /
	// UpdateAgentBrowserSubscription /
	// FulfillAgentBrowserRequest) call into.
	// nil → the dispatcher has no browser surface and the three
	// methods answer with a -32603; production wiring installs one
	// broker that the IDE turn's `webview_browser` tool shares, so
	// the agent half and the IDE half meet in the same instance.
	//
	// Cycle rc-agent-browser adds this.
	Browser *agentbrowser.Broker

	// LastDeepLink is the threadsafe holder the
	// remoteControlDeepLink handler stamps on
	// every "open" verb. nil → NewDispatcher
	// fabricates a fresh *DeepLinkState so the
	// dispatcher always has one.
	//
	// Cycle rc-deep-link adds this.
	LastDeepLink *DeepLinkState

	// PermissionsStore is the seam the four
	// permission-mutation methods
	// (SetRemoteAgentPermissionPreset /
	// SetRemoteAgentArtifactReviewMode /
	// AddRemoteAgentPermissionGrants /
	// RemoveRemoteAgentPermissionGrants,
	// cycle rc-permissions-grants) call into.
	// nil → the dispatcher rejects every
	// permission call with -32603; production
	// wiring installs a permissions.FSStore
	// rooted at $ANTIGRAVITY_HOME/permissions.json.
	// Tests inject a permissions.MemStore
	// (internal/remotecontrol/permissions/store_mem.go).
	//
	// The field is named PermissionsStore (rather
	// than Permissions) because Config already
	// carries a `Permissions os.FileMode` field
	// for the Unix-socket file mode. The two
	// fields are unrelated.
	PermissionsStore permissions.Store

	// PermissionsPath is the absolute path the
	// production permissions.FSStore loads from /
	// saves to. "" — the default — means
	// "use auth.AntigravityHome() +
	// "permissions.json"".
	//
	// Cycle rc-permissions-grants adds this.
	PermissionsPath string

	// PluginsStore is the seam the two plugin
	// methods (ListRemoteAgentPlugins /
	// DisconnectRemoteAgentPlugin, cycle
	// rc-plugins) call into. nil → the dispatcher
	// fabricates a fresh plugins.MemStore seeded
	// with plugins.DefaultFixtures; production
	// wiring installs a plugins.FSStore rooted at
	// $ANTIGRAVITY_HOME/plugins.json
	// (cmd/wagyu/remote_control.go owns the
	// constructor — buildHostPluginStore).
	//
	// Cycle rc-plugins adds this.
	PluginsStore plugins.Store

	// PluginsPath is the absolute path the
	// production plugins.FSStore loads from /
	// saves to. "" — the default — means "use
	// auth.AntigravityHome() + "plugins.json"".
	//
	// Cycle rc-plugins adds this.
	PluginsPath string

	// TriggersStore is the seam the five trigger
	// methods (ListRemoteAgentTriggers /
	// ListRemoteAgentTriggerOptions /
	// CreateRemoteAgentTrigger /
	// UpdateRemoteAgentTrigger /
	// DeleteRemoteAgentTrigger, cycle rc-triggers)
	// call into. nil → the dispatcher fabricates a
	// fresh empty triggers.MemStore (no entries,
	// version=1); production wiring installs an
	// triggers.FSStore rooted at
	// $ANTIGRAVITY_HOME/triggers.json.
	//
	// This cycle is **persistence only** — no
	// scheduling engine, no fsnotify watcher, no
	// webhook receiver. The future
	// `rc-triggers-runner` cycle wires the
	// runner that consumes the on-disk state.
	//
	// Cycle rc-triggers adds this.
	TriggersStore triggers.Store

	// TriggersPath is the absolute path the
	// production triggers.FSStore loads from /
	// saves to. "" — the default — means "use
	// auth.AntigravityHome() + "triggers.json"".
	//
	// Cycle rc-triggers adds this.
	TriggersPath string

	// FastpushStore is the seam the single
	// SetRemoteAgentFastpushEnabled method
	// (cycle rc-fastpush-toggle) calls into.
	// nil → the dispatcher fabricates a fresh
	// empty fastpush.MemStore; production wiring
	// installs a fastpush.FSStore rooted at
	// $ANTIGRAVITY_HOME/fastpush.json.
	//
	// The fastpush surface is persistence-only
	// this cycle: the wire envelope always
	// carries push_delivery:"deferred" as an
	// explicit sentinel.
	//
	// Cycle rc-fastpush-toggle adds this.
	FastpushStore fastpush.Store

	// FastpushPath is the absolute path the
	// production fastpush.FSStore loads from /
	// saves to. "" — the default — means "use
	// auth.AntigravityHome() + "fastpush.json"".
	//
	// Cycle rc-fastpush-toggle adds this.
	FastpushPath string

	// ResourceStore is the seam the three
	// resource-management methods
	// (ListRemoteAgentResourceProviders /
	// ListRemoteAgentAvailableResources /
	// UpdateRemoteAgentProjectResources,
	// cycle rc-resources) call into. nil →
	// the dispatcher fabricates a fresh empty
	// resources.MemStore seeded with the brief's
	// fixture set (4 well-known providers + 12
	// well-known resources); production wiring
	// installs a resources.FSStore rooted at
	// $ANTIGRAVITY_HOME/resources.json.
	//
	// The Bind path the store exposes writes
	// back to the project's `Resources` field
	// via the projects.Store seam (Config.Projects).
	// A resources.Store that has no Projects
	// installed returns
	// resources.ErrProjectNotFound for every Bind
	// call — the dispatcher's -32004 envelope
	// matches the cycle-9/-22 project-not-found
	// envelope.
	//
	// Cycle rc-resources adds this.
	ResourceStore resources.Store

	// ResourcePath is the absolute path the
	// production resources.FSStore loads from /
	// saves to. "" — the default — means "use
	// auth.AntigravityHome() + "resources.json"".
	//
	// Cycle rc-resources adds this.
	ResourcePath string

	// ConversationConfigStore is the seam the
	// single UpsertRemoteAgentConversationConfig
	// method (cycle rc-conversation-config) calls
	// into. nil → the dispatcher fabricates a
	// fresh empty convconfig.MemStore;
	// production wiring installs an
	// convconfig.FSStore rooted at
	// $ANTIGRAVITY_HOME/conversation_config.json.
	//
	// The cycle is **write-only**: the single
	// UpsertRemoteAgentConversationConfig method
	// is the only consumer; the future
	// `rc-conversation-config-read` cycle adds
	// GetRemoteAgentConversationConfig +
	// ListRemoteAgentConversationConfigs.
	//
	// Cycle rc-conversation-config adds this.
	ConversationConfigStore convconfig.Store

	// ConversationConfigPath is the absolute path
	// the production convconfig.FSStore
	// loads from / saves to. "" — the default —
	// means "use auth.AntigravityHome() +
	// "conversation_config.json"".
	//
	// Cycle rc-conversation-config adds this.
	ConversationConfigPath string

	// TerminalsRegistry is the seam the five
	// RemoteAgentTerminal* methods (cycle
	// rc-terminals) call into. nil → the
	// dispatcher fabricates a fresh empty
	// registry; production wires an in-memory
	// registry.
	//
	// CreateRemoteAgentTerminal wires the
	// terminal to a cascade (when the dashboard
	// supplies a cascade_id) by calling the
	// registry's AttachCascade on the cascade's
	// output chan.
	TerminalsRegistry terminals.Store

	// WebTerminals is the seam the Web UI's terminal methods
	// (CreateTerminal, ListTerminals, SendTerminalInput,
	// StreamTerminalOutput, CloseTerminal) call into. nil → the
	// dispatcher has no terminal surface; production wires a
	// registry whose terminals are live shells on a pty.
	//
	// This is a *different* surface from TerminalsRegistry: the
	// dashboard's RemoteAgentTerminal* methods keep their own
	// contract, the Web UI's own methods keep the reference's
	// exa.language_server_pb messages.
	//
	// Cycle rc-web-terminals adds this.
	WebTerminals *rcterminal.Registry

	// WebAudio is the seam the Web UI's voice methods
	// (StreamAudioTranscription, SendAudioChunk, EndAudioSession)
	// call into. nil → the dispatcher has no voice surface;
	// production wires a registry whose sessions transcribe with
	// the Gemini transport.
	//
	// Cycle rc-web-terminals adds this.
	WebAudio *rcaudio.Registry

	// OriginPolicyStore is the seam the
	// single SetRemoteControlOriginPatterns
	// method (cycle rc-auth-tokens) calls
	// into. nil → the dispatcher fabricates
	// a fresh empty origins.MemStore;
	// production wiring installs an
	// origins.FSStore rooted at
	// $ANTIGRAVITY_HOME/origin_policy.json.
	//
	// Cycle rc-auth-tokens adds this.
	OriginPolicyStore origins.Store

	// OriginPolicyPath is the absolute
	// path the production
	// origins.FSStore loads from /
	// saves to. "" — the default —
	// means "use auth.AntigravityHome() +
	// "origin_policy.json"".
	//
	// Cycle rc-auth-tokens adds this.
	OriginPolicyPath string

	// AccountEmail is the signed-in account's email address. The
	// Web UI shows it in its account chip, so it must be the real
	// address of the account the user is signed in to — not a
	// synthesised local one. Empty → the dispatcher falls back to
	// "<user>@pigasus.local" (the placeholder the clone used
	// before the Web UI's account chip was wired).
	//
	// The host owns this seam (rchost reads it from
	// accounts.Current) so this package keeps no dependency on the
	// accounts store.
	AccountEmail string

	// RemoteControlInstanceID is the id the cloud tunnel registered
	// this instance under. GetRemoteControlInfo hands it to the Web
	// UI, which builds the browser URL
	// "{companionOrigin}/r/{instanceId}" out of it — so it has to
	// be the very id the registration carried, not a local
	// placeholder. Empty → the dispatcher falls back to
	// "pigasus-local".
	//
	// The host owns this seam (rchost mints the id with
	// rctunnel.NewInstanceID and passes it to both the dispatcher
	// and the tunnel client).
	RemoteControlInstanceID string

	// CompanionOrigin is the origin of the companion web app that
	// serves the browser-side remote-control view. The Web UI
	// appends "/r/{instanceId}" to it.
	//
	// 【strings】 the reference binary carries the documentation
	// link "https://antigravity.google/docs/ide/browser" — the
	// browser IDE — and the Web UI builds the remote-control URL as
	// "{companionOrigin}/r/{instanceId}", so the companion app
	// lives under the same origin. Empty → the dispatcher falls
	// back to "https://antigravity.google".
	CompanionOrigin string

	// DeferredFeatures is the
	// forward-compat map the
	// RemoteControlStatus handler
	// (cycle rc-webrtc-mesh-defer)
	// surfaces on the wire as the
	// `deferred_features` block. The
	// keys are the four deferred
	// transports the branch does NOT
	// ship:
	//
	//   - "webrtc_mesh": WebRTC
	//     peer-to-peer mesh transport
	//     (webChannelHandlerV2 /
	//     PeerSession / MeshDaemon /
	//     TURN/STUN). Deferred to a
	//     future `rc-webrtc-mesh` cycle.
	//   - "antigravity_hub": second
	//     Hub process (runHubServer /
	//     configureHeadlessServer).
	//     Deferred; the clone is the
	//     daemon.
	//   - "systemd_user": Linux
	//     systemd-user service-manager
	//     backend (parallel port of
	//     cycle-12 rc-persistent-daemon
	//     to Linux). Deferred.
	//   - "enterprise_tunnel":
	//     /remote-control on
	//     session-scoped tunnel
	//     (RemoteAgentOnDemandTunnel /
	//     RemoteAgentEndTunnel).
	//     Deferred; explicitly
	//     enterprise-only.
	//
	// Defaults: every key maps to
	// `false` — the daemon is on the
	// legacy TCP+WS path until a future
	// cycle flips the relevant entry to
	// `true`. nil maps are treated the
	// same as the all-false default.
	//
	// Dashboards read this envelope via
	// the existing RemoteControlStatus
	// JSON-RPC method. See
	// docs/deferred-rc-transport.md for
	// the rationale and the forward
	// contract.
	//
	// Cycle rc-webrtc-mesh-defer adds
	// this.
	DeferredFeatures map[string]bool

	// MendelUserAgent is the identity the GetMendelFlags answer's
	// backend read carries.
	//
	// The backend serves a *different* flag set per product: the
	// hub's set carries the desktop app's features (voice input, the
	// jetbox terminal, the aux pane redesign), the CLI's set does
	// not. The Web UI drops the features those flags gate, so the
	// identity decides which UI the page shows.
	//
	// 【一手】 measured 2026-10-27 — the same token, the same body,
	// the same endpoint, only the User-Agent differing:
	//
	//	antigravity/hub/…  → enable-audio-transcription: true
	//	antigravity/cli/…  → enable-audio-transcription: false
	//	antigravity/ide/…  → enable-audio-transcription: false
	//
	// Empty → the CLI's own identity (auth.MendelUserAgentCLI), which
	// is the default: the clone's page is the CLI's page.
	//
	// Cycle web-desktop-mode adds this.
	MendelUserAgent string

	// LiveVoice enables the local Live UI flags, not upstream service access.
	LiveVoice bool
}
