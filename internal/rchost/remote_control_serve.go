// Package rchost — remote_control_serve.go: the user-facing
// `remote-control serve` subcommand handler.
package rchost

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/agentbrowser"
	"github.com/justwasm/pigasus/endpoints"
	"github.com/justwasm/pigasus/internal/cli"
	accounts "github.com/justwasm/pigasus/internal/features/accounts/core"
	"github.com/justwasm/pigasus/internal/features/auth"
	"github.com/justwasm/pigasus/internal/infra/remote/persistentrc"
	"github.com/justwasm/pigasus/internal/infra/remote/rclink"
	"github.com/justwasm/pigasus/internal/rcfrontend"
	"github.com/justwasm/pigasus/internal/rctunnel"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
	"github.com/justwasm/pigasus/originpolicy"
	"github.com/justwasm/pigasus/rcmesh"
	_ "github.com/justwasm/pigasus/rcmesh/pion"
	"github.com/justwasm/pigasus/remotetransport"
)

const remoteControlServeAddrDefault = "0.0.0.0:8787"

// RunServe is the `remote-control serve` subcommand's Run handler.
func RunServe(j *cli.JetskiCLI, args cli.ServeArgs) error {
	if auth.IsBusinessAccount() {
		return cli.ExitCodeError(remoteControlADCExitCode, serveADCErrorMessageForCaller())
	}
	addr, err := validateServeArgs(args)
	if err != nil {
		return err
	}
	if err := prepareServeAuth(j, args); err != nil {
		return err
	}
	announceSettingsFile(j.ErrOut)

	// The label names the subcommand the user typed: "remote-control
	// serve" for the serve subcommand, and "remote-control start" for
	// the foreground path `start` takes where there is no launchd.
	label := strings.TrimSpace(args.Label)
	if label == "" {
		label = "remote-control serve"
	}

	instanceName := persistentrc.ResolveInstanceName(args.Name)
	// One tunnel session per instance id. Two daemons on one machine share
	// the id and displace each other's session forever, which pins the
	// cloud's registry row at DISCONNECTED. See
	// internal/infra/remote/persistentrc/instance_lock.go.
	instanceLock, err := persistentrc.AcquireInstanceLock()
	if err != nil {
		return cli.ExitCodeError(1, "Error: remote-control serve: "+err.Error())
	}
	defer instanceLock.Close()

	// The instance id is resolved here, not inside the tunnel client:
	// the local server answers GetRemoteControlInfo with it, and the
	// Web UI turns it into the browser URL
	// "{companionOrigin}/r/{instanceId}".
	//
	// It is the reference's shape — "remote-control-<uuid>-v2" — and
	// it is persisted, so a restart keeps the same dashboard record.
	instanceID := persistentrc.InstanceID()
	_, activeAccount := accounts.Current()

	// Cycle rc-auth-bearer-required: the secret a client from
	// another machine has to present. The serve command refuses a
	// loopback bind on purpose, so the surface is reachable from the
	// network and the surface has to ask for a credential.
	token, warn, err := resolveRCToken()
	if err != nil {
		return cli.ExitCodeError(1, fmt.Sprintf("Error: could not mint the remote-control secret: %v", err))
	}
	if warn != "" {
		fmt.Fprintf(j.ErrOut, "remote-control serve: %s\n", warn)
	}

	disp, srv, err := buildServeStack(addr, instanceID, token, args.Desktop)
	if err != nil {
		return err
	}

	// Launch pure Go WebChannel client connecting to Google Cloud Tunnel (jetski-webchannel.googleapis.com).
	// Zero external binary dependencies; runs as an integral part of pigasus.
	//
	// The tunnel serves the inbound proxy requests against the local
	// HTTP handler — the reference serves its tunnel traffic against
	// its own language server handler, so a request that arrives over
	// the cloud tunnel and a request that arrives over the loopback
	// socket take the identical code path.
	tunnelClient, stopTunnel := startServeTunnel(rctunnel.ClientOptions{
		InstanceName: instanceName,
		InstanceID:   instanceID,
		Account:      activeAccount,
		Dispatcher:   disp,
		Handler:      srv.Handler(),
		LogWriter:    j.ErrOut,
		DebugForward: os.Getenv("PIGASUS_DEBUG_FORWARD") != "",
	}, j.ErrOut, label)
	defer stopTunnel()

	// Launch WebRTC mesh signaling manager alongside the tunnel if an
	// answerer is registered (e.g. native Pion or browser WebRTC).
	_, stopMesh := startServeMesh(instanceID, activeAccount, srv.Handler(), j.ErrOut, label)
	defer stopMesh()

	// The name watcher: a rename written into the configuration file
	// travels to the cloud over the API, so the dashboard picks it up
	// without the tunnel session dropping. See instance_name.go.
	watchCtx, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	go watchInstanceName(watchCtx, tunnelClient, j.ErrOut, label, persistentrc.ConfiguredInstanceName())

	return runServeEventLoop(srv, tunnelClient, args.Name, addr, token, j.ErrOut, label, instanceID)
}

// buildServeStack builds the session snapshot, the dispatcher and the
// local HTTP server the serve command runs.
//
// The token is the secret the surface demands from a client that is
// not on the loopback interface — cycle rc-auth-bearer-required. It
// goes to the transport (the gate) and to the web UI (the page the
// loopback peer is served).
//
// desktop asks for the reference's desktop UI: the dispatcher's
// Mendel read then carries the hub identity, so the page the daemon
// serves (and the dashboard's page behind the tunnel) is the
// desktop one. See desktopMendelUserAgent.
// ServeOptions customizes buildServeStack.
type ServeOptions struct {
	Backend       cascades.Backend
	Desktop       bool
	StatelessMode bool
}

func buildServeStack(addr, instanceID, token string, desktop bool) (*remotecontrol.Dispatcher, *remotetransport.TCPServer, error) {
	return buildServeStackWithOptions(addr, instanceID, token, ServeOptions{Desktop: desktop})
}

func buildServeStackWithOptions(addr, instanceID, token string, opts ServeOptions) (*remotecontrol.Dispatcher, *remotetransport.TCPServer, error) {
	cwd, _ := os.Getwd()
	sess := remotecontrol.NewSessionState(cli.ReferenceVersion)
	sess.Workspace = cwd

	disp, err := buildServeDispatcherWithOptions(cwd, addr, sess, instanceID, desktopMendelUserAgent(opts.Desktop), serveDispatcherOptions{backend: opts.Backend, stateless: opts.StatelessMode})
	if err != nil {
		return nil, nil, err
	}
	srv, err := startServeServer(disp, addr, token)
	if err != nil {
		return nil, nil, err
	}
	disp.SetOriginPolicySetter(srv.SetOriginPolicy)
	return disp, srv, nil
}

// StartInProcessServe launches a remote-control server and tunnel in-process.
// It is designed for TUI and attached ACP agent sessions to allow remote control
// directly against an existing engine without spawning an external daemon.
func StartInProcessServe(ctx context.Context, customBackend cascades.Backend, desktop bool, errOut io.Writer) (*remotecontrol.Dispatcher, func(), error) {
	if auth.IsBusinessAccount() {
		return nil, func() {}, cli.ExitCodeError(remoteControlADCExitCode, serveADCErrorMessageForCaller())
	}

	instanceName := persistentrc.ResolveInstanceName("")
	if instanceName == "" {
		hn, _ := os.Hostname()
		if hn != "" {
			instanceName = hn
		} else {
			instanceName = "localhost"
		}
	}

	instanceID := persistentrc.InstanceID()
	_, activeAccount := accounts.Current()

	// The in-process server shares the machine's instance id with any
	// foreground daemon, so it takes the same lock: two tunnel sessions on
	// one id displace each other and the cloud reads the instance as
	// DISCONNECTED. A TUI that cannot start remote control because a
	// daemon already serves this machine is the correct answer — that
	// daemon is the one the dashboard should talk to.
	instanceLock, err := persistentrc.AcquireInstanceLock()
	if err != nil {
		return nil, func() {}, err
	}

	token, _, err := resolveRCToken()
	if err != nil {
		return nil, func() {}, fmt.Errorf("could not mint remote-control secret: %w", err)
	}

	// In-process server binds to loopback ephemeral port
	disp, srv, err := buildServeStackWithOptions("127.0.0.1:0", instanceID, token, ServeOptions{
		Backend:       customBackend,
		Desktop:       desktop,
		StatelessMode: true,
	})
	if err != nil {
		return nil, func() {}, fmt.Errorf("failed to build in-process serve stack: %w", err)
	}

	if errOut == nil {
		errOut = io.Discard
	}

	tunnelClient, stopTunnel := startServeTunnel(rctunnel.ClientOptions{
		InstanceName: instanceName,
		InstanceID:   instanceID,
		Account:      activeAccount,
		Dispatcher:   disp,
		Handler:      srv.Handler(),
		LogWriter:    errOut,
		DebugForward: os.Getenv("PIGASUS_DEBUG_FORWARD") != "",
	}, errOut, "in-process-remote-control")

	stop := func() {
		stopTunnel()
		if srv != nil {
			_ = srv.Shutdown(context.Background())
		}
		instanceLock.Close()
	}

	_ = tunnelClient
	return disp, stop, nil
}
func startServeTunnel(opts rctunnel.ClientOptions, errOut io.Writer, label string) (*rctunnel.Client, func()) {
	client := rctunnel.NewClient(opts)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		if err := client.Run(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(errOut, "%s: cloud tunnel client exited: %v\n", label, err)
		}
	}()
	return client, cancel
}

// meshLogf prints one mesh line to errOut. It is armed by
// PIGASUS_DEBUG_MESH because the manager polls every second: unconditional
// output would bury the tunnel log. Set it to any non-empty value to see the
// host's side of a mesh dial.
var meshLogf = func(errOut io.Writer, label, format string, args ...any) {
	if os.Getenv("PIGASUS_DEBUG_MESH") == "" {
		return
	}
	fmt.Fprintf(errOut, "%s: %s\n", label, fmt.Sprintf(format, args...))
}

// startServeMesh starts the WebRTC mesh signaling manager in the background
// if an answerer is registered (e.g. native Pion driver). Zero overhead if none.
func startServeMesh(instanceID, account string, handler http.Handler, errOut io.Writer, label string) (*rcmesh.Manager, func()) {
	answerer := rcmesh.DefaultAnswerer()
	if answerer == nil {
		fmt.Fprintf(errOut, "%s: WebRTC mesh disabled (no answerer registered)\n", label)
		return nil, func() {}
	}
	fmt.Fprintf(errOut, "%s: WebRTC mesh signaling starting (instance %s)\n", label, instanceID)
	tokenFunc := func(ctx context.Context) (string, error) {
		if account != "" {
			if st, err := accounts.Load(); err == nil {
				if acc, ok := st.Find(account); ok {
					if tok, err := accounts.AccessToken(ctx, account, acc); err == nil && tok != nil && tok.Token.AccessToken != "" {
						return tok.Token.AccessToken, nil
					}
				}
			}
		}
		tok, err := auth.LoadTokenUnified()
		if err != nil {
			return "", err
		}
		if fresh, _, err := tok.RefreshIfNeeded(ctx); err == nil && fresh != nil && fresh.Token.AccessToken != "" {
			return fresh.Token.AccessToken, nil
		}
		if tok.Token.AccessToken != "" {
			return tok.Token.AccessToken, nil
		}
		return "", fmt.Errorf("empty access token")
	}

	ep := endpoints.Current()
	signaler := rcmesh.SignalingClient{
		PollURL:   ep.PollSignalingURL(),
		SendURL:   ep.SendSignalingURL(),
		TokenFunc: tokenFunc,
	}

	manager := &rcmesh.Manager{
		InstanceID: instanceID,
		Signaler:   signaler,
		Answer:     answerer,
		PeerConfig: rcmesh.PeerConfig{
			Handler: handler,
			Logf: func(format string, args ...any) {
				meshLogf(errOut, label, format, args...)
			},
		},
		// The mesh manager is otherwise invisible: it polls the cloud on its own
		// and a host that is silently refusing every offer looks exactly like a
		// host that is idle. One line per poll and per offer is what makes the
		// difference between "the cloud never delivered" and "we dropped it".
		Logf: func(format string, args ...any) {
			if meshLogf == nil {
				return
			}
			meshLogf(errOut, label, format, args...)
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		if err := manager.Run(ctx); err != nil && ctx.Err() == nil {
			// Always logged, and at full volume. A mesh manager that stops is
			// the daemon going deaf: the tunnel stays up, the instance stays
			// listed CONNECTED, and every later dial times out with "no
			// answer" — which is indistinguishable from a network problem
			// unless this line exists. It used to be behind the *forward*
			// switch, so the one event that explains the symptom was the one
			// event nobody saw.
			fmt.Fprintf(errOut, "%s: WebRTC mesh manager STOPPED: %v — this instance will not answer any dial until it is restarted\n", label, err)
		}
	}()
	return manager, cancel
}

func validateServeArgs(args cli.ServeArgs) (string, error) {
	addr := strings.TrimSpace(args.Addr)
	if addr == "" {
		addr = remoteControlServeAddrDefault
	}
	if err := persistentrc.ValidateAddr(addr); err != nil {
		return "", cli.ExitCodeError(2, fmt.Sprintf("Error: %v", err))
	}
	if err := persistentrc.ValidateName(args.Name); err != nil {
		return "", cli.ExitCodeError(2, fmt.Sprintf("Error: %v", err))
	}
	return addr, nil
}

func prepareServeAuth(j *cli.JetskiCLI, args cli.ServeArgs) error {
	if !args.NoLogin {
		if err := ensureBearerTokenForServe(j.Out, j.ErrOut); err != nil {
			return cli.ExitCodeError(1, fmt.Sprintf("Error: %v", err))
		}
	}
	return nil
}

// activeAccountEmail returns the signed-in account's email address,
// or "" when no account is signed in. The Web UI shows the address in
// its account chip, and the clone's dispatcher surfaces it through
// GetUserStatus — so it has to be the real address, not a
// synthesised local one.
func activeAccountEmail() string {
	_, email := accounts.Current()
	return email
}

func buildServeDispatcher(cwd, addr string, sess *remotecontrol.SessionState, instanceID string, mendelUserAgent string) (*remotecontrol.Dispatcher, error) {
	return buildServeDispatcherWithOptions(cwd, addr, sess, instanceID, mendelUserAgent, serveDispatcherOptions{})
}

// serveDispatcherOptions holds optional local runtime features for a dispatcher.
type serveDispatcherOptions struct {
	backend   cascades.Backend
	stateless bool
	liveVoice bool
}

func buildServeDispatcherWithOptions(cwd, addr string, sess *remotecontrol.SessionState, instanceID string, mendelUserAgent string, opts serveDispatcherOptions) (*remotecontrol.Dispatcher, error) {
	// Arm the request recorder before the first backend exists: this is the
	// one constructor both `serve` and `web` reach, and /debug/ serves a
	// Requests view backed by that recorder. Arming it per entry point was
	// missed by `web`, so every request the page could have shown was dropped
	// at the transport and the view read as "no requests yet" while turns
	// ran. Recording keeps a bounded ring (wirelog.DefaultCapacity) of head
	// and tail bytes, the same cost the TUI already pays.
	armRequestRecording()
	fsProvider := buildHostFSProvider(nil, cwd)
	projectStore := buildHostProjectStore(fsProvider)
	// One broker for the whole daemon: the dispatcher's three
	// LanguageServerService RPCs and the turn's `webview_browser` tool
	// have to meet in the same instance.
	broker := agentbrowser.NewBroker()
	var disp *remotecontrol.Dispatcher
	msgBackend := opts.backend
	if msgBackend == nil {
		msgBackend = buildHostMessageBackend(cwd, "", broker, hostObservers{
			Request: func(id string, req actor.GenerateRequest, contextWindow int) {
				if disp != nil {
					disp.CaptureDiagnosticsPrompt(promptDiagnosticsCapture(id, req, contextWindow))
					// The same projection feeds the request-history view, which
					// compares calls rather than rendering one.
					model, system, tools, messages := promptDiagnosticsWire(id, req)
					disp.CaptureWireCall(id, model, system, tools, messages)
				}
			},
			Execution: func(id string, ev remotecontrol.DiagnosticsExecution) {
				if disp != nil {
					disp.CaptureDiagnosticsExecution(id, ev)
				}
			},
		})
	}
	disp, err := remotecontrol.NewDispatcher(remotecontrol.Config{
		Session:        sess,
		Agents:         remotecontrol.DefaultAgentLister,
		Reader:         remotecontrol.ConvstoreOutputReader{},
		ListBackend:    buildHostListBackend(),
		FS:             fsProvider,
		Projects:       projectStore,
		Uploads:        buildHostProjectUploadStore(),
		Conversations:  buildHostConversationStore(projectStore),
		AuthState:      authStateForCaller(),
		DaemonMeta:     daemonMetaForCaller("tcp+ws", addr, "ephemeral-foreground"),
		MessageBackend: msgBackend,
		// The model the user selected in settings.json, so a cascade that
		// names none runs on their choice rather than the compiled-in default.
		DefaultModel:            defaultConfiguredModel(),
		StatelessMode:           opts.stateless,
		Browser:                 broker,
		PermissionsStore:        buildHostPermissionStore(),
		PluginsStore:            buildHostPluginStore(),
		TriggersStore:           buildHostTriggerStore(),
		FastpushStore:           buildHostFastpushStore(),
		ResourceStore:           buildHostResourceStore(projectStore),
		ConversationConfigStore: buildHostConversationConfigStore(),
		TerminalsRegistry:       buildHostTerminalsRegistry(),
		WebTerminals:            buildHostWebTerminalsRegistry(cwd),
		WebAudio:                buildHostWebAudioRegistry(),
		OriginPolicyStore:       buildHostOriginPolicyStore(),
		AccountEmail:            activeAccountEmail(),
		RemoteControlInstanceID: instanceID,
		MendelUserAgent:         mendelUserAgent,
		LiveVoice:               opts.liveVoice,
	})
	if err != nil {
		return nil, cli.ExitCodeError(1, fmt.Sprintf("Error: dispatcher init failed: %v", err))
	}
	return disp, nil
}

func startServeServer(disp *remotecontrol.Dispatcher, addr, token string) (*remotetransport.TCPServer, error) {
	seed := originpolicy.LoadOriginPolicyFromEnv()
	_, activeAccount := accounts.Current()
	cwd, _ := os.Getwd()
	webSrv := rcfrontend.NewServerHandler(rcfrontend.Options{
		EnableTouchPatches: true,
		WorkspaceRoot:      cwd,
		AccountEmail:       activeAccount,
		CSRFToken:          token,
	})
	// The browser's accounts widget has to learn that the organization's
	// prepaid wallet is empty, and the only place that error is observed is
	// the dispatcher's turn loop. NotePrepaidBalanceError takes the raw error
	// and returns false for everything that is not that failure, so this hook
	// is inert until the specific 402/429 combination shows up.
	// The adapter drops the bool: the observer reports, it does not decide.
	disp.SetTurnErrorObserver(func(err error) { webSrv.NotePrepaidBalanceError(err) })
	webUI := http.Handler(webSrv)
	voiceSvc := buildHostVoiceService(cwd, token)
	srv, err := remotetransport.NewTCPServer(context.Background(), disp, remotetransport.TCPConfig{
		Addr:               addr,
		Path:               "/rpc",
		OriginPolicy:       &seed,
		WebUIHandler:       webUI,
		DiagnosticsHandler: diagnosticsHandlerForDispatcher(disp),
		VoiceHandler:       voiceSvc,
		CSRFToken:          token,
	})
	if err != nil {
		return nil, cli.ExitCodeError(1, fmt.Sprintf("Error: failed to bind %s: %v", addr, err))
	}
	return srv, nil
}

// runServeEventLoop waits for the interrupt signal and shuts the stack
// down.
//
// instanceID is the id the tunnel *registered* with. The link that is
// printed has to name that exact id: the cloud's registry keys its
// rows by it, so a link naming any other id resolves to "No instance
// found". It is passed in rather than re-derived — a second derivation
// would be a second id whenever the installation's uuid could not be
// persisted.
func runServeEventLoop(srv *remotetransport.TCPServer, tunnelClient *rctunnel.Client, name, addr, token string, errOut io.Writer, label, instanceID string) error {
	sigCh := make(chan os.Signal, 1)
	serveSignalChProvider(sigCh)
	defer signal.Stop(sigCh)

	if label == "" {
		label = "remote-control serve"
	}
	fmt.Fprintf(errOut, "%s: listening on %s (path=/rpc, name=%s, antigravity_home=%s)\n",
		label, srv.HTTPURL(), name, auth.AntigravityHome())
	if webURL := srv.WebURL(); webURL != "" {
		fmt.Fprintf(errOut, "%s: web UI available at %s\n", label, webURL)
	}
	// The link that reaches *this* instance from another device — the
	// account chooser wrapping the deep link, so the browser picks the
	// account the tunnel registered with. See internal/infra/remote/rclink.
	fmt.Fprintf(errOut, "%s: open %s on another device to take over.\n",
		label, rclink.BrowserURL(instanceID, ""))
	// Cycle rc-auth-bearer-required: the secret a client from another
	// machine has to present. The URL carries it, so the operator can
	// hand one line to somebody else.
	announceRCToken(errOut, label, addr, token)

	sig := <-sigCh
	fmt.Fprintf(errOut, "%s: caught signal %v, shutting down\n", label, sig)

	if tunnelClient != nil {
		tunnelClient.Stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		fmt.Fprintf(errOut, "remote-control serve: shutdown error: %v\n", err)
		return cli.ExitCodeError(1, fmt.Sprintf("Error: shutdown failed: %v", err))
	}
	return nil
}

func serveADCErrorMessageForCaller() string {
	return "error: remote-control serve cannot be used with Application Default Credentials " +
		"(AGY_ADC_AUTH) sign-in; Remote Control does not support ADC yet — " +
		"sign out with /logout and unset AGY_ADC_AUTH (or use a different sign-in method) and retry."
}

func ensureBearerTokenForServe(out, err io.Writer) error {
	if tok, err := auth.LoadTokenUnified(); err == nil && tok != nil && tok.Token.AccessToken != "" {
		fmt.Fprintf(out, "using existing token at %s\n", auth.TokenFilePath())
		return nil
	}
	// AGY 1.5.4: Prevent permanent disconnect on boot before network is up;
	// stop printing sign-in links on network errors when a saved token exists on disk.
	if auth.TokenFileExists() || auth.EnvRefreshToken() != "" {
		fmt.Fprintf(out, "saved token found on disk at %s; waiting for network/refresh\n", auth.TokenFilePath())
		return nil
	}
	fmt.Fprintln(out, "no bearer token on disk; running OAuth login inline")
	fmt.Fprintln(out, "")
	return cli.RunDeviceFlowLogin(context.Background(), out, err)
}

func announceSettingsFile(out io.Writer) {
	settingsPath := filepath.Join(auth.AntigravityHome(), "settings.json")
	st, statErr := os.Stat(settingsPath)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			fmt.Fprintf(out, "settings.json: not found at %s (the dashboard will use defaults)\n", settingsPath)
			return
		}
		fmt.Fprintf(out, "settings.json: probe failed at %s: %v\n", settingsPath, statErr)
		return
	}
	fmt.Fprintf(out, "settings.json: loaded from %s (%d bytes)\n", settingsPath, st.Size())
}

var serveSignalChProvider = serveSignalChFromNotify

func serveSignalChFromNotify(c chan<- os.Signal) {
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
}

var _ = flag.NewFlagSet
