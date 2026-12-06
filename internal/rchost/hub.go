// Package rchost — hub.go: `pigasus --hub` (agy 1.5.22 parity).
//
// The reference CLI carries a second, undocumented server mode next to the
// remote-control daemon: `agy --hub --hub-port=<port>` boots a local
// Antigravity web server that serves the same web UI the IDE's hub client
// loads, plus the LanguageServerService over Connect-RPC. It is what makes
// "open the CLI in a browser on the LAN" work without going through Google's
// servers for anything but the model request itself.
//
// # What was measured (【一手】)
//
//	$ agy --hub                              # AGY_ENABLE_HUB=1, no --hub-port
//	  Antigravity server is running.
//	  Server version:  2.37.0
//	  CLI version:  1.5.23
//	  ➜  Open in your browser:  http://localhost:4400/#t=<32 hex>
//	  Press Ctrl-C to stop the server.
//
//	$ agy --hub --hub-port=abc                 # re-verified at 1.5.23, byte-identical
//	invalid value "abc" for flag -hub-port: strconv.ParseInt: parsing "abc": invalid syntax
//	<the root usage>                            (the stdlib flag package's own message)
//
//	$ agy --hub --hub-port=99999               # re-verified at 1.5.23, byte-identical
//	Failed to start: listen tcp: address 99999: invalid port
//
//	$ agy --hub --hub-port=<in use>
//	Failed to start: port <p> is already in use, likely by another running instance.
//	Retry with a different port: --hub-port <port>.
//
// # Two modes, one server
//
// The server ALWAYS starts. `AGY_ENABLE_HUB` does not gate the listener, it
// gates the *web UI*:
//
//	                        | AGY_ENABLE_HUB=1        | unset / falsy
//	------------------------|-------------------------|------------------------
//	GET /                   | 200 the web page        | 404 (plain text)
//	GET /main.js            | 200 the bundle          | 404
//	GET /healthz            | 200 {"instanceId",…}    | 200 (same)
//	POST /auth <bootstrap>  | 200 {"sessionToken":…}  | 401
//	POST /exa.…Service/*    | 200 with csrf token     | 401 without it
//	banner on stdout        | yes                     | none
//	bind                    | 127.0.0.1               | 127.0.0.1
//
// The bind address is the loopback in both modes; a user reaches it on the
// LAN with a port-forward, which is exactly what the reference's banner tells
// them to do ("port forward and open it"), not by binding 0.0.0.0 itself.
//
// # The `/auth` bootstrap
//
// The banner's `#t=<hex>` is a bootstrap token. The page reads it from the URL
// fragment and exchanges it for a session token:
//
//	POST /auth   {"bootstrapToken":"<#t value>"}
//	  → 200 {"sessionToken":"<uuid>"}
//
// The session token is what the browser then sends as `x-codeium-csrf-token`
// on every Connect call. The same bootstrap token may be exchanged more than
// once and always yields the same session token (measured: two calls, one
// sessionToken). A missing or wrong token is 401 with an empty body; a request
// with no `Origin` is 403 "Forbidden Origin" — the origin check runs before the
// token check.
package rchost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/cli"
	accounts "github.com/justwasm/pigasus/internal/features/accounts/core"
	"github.com/justwasm/pigasus/internal/rcfrontend"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/originpolicy"
	"github.com/justwasm/pigasus/remotetransport"
)

// DefaultHubPort is the reference's `--hub` default when `--hub-port` is 0.
// Measured: `agy --hub` prints http://localhost:4400/#t=… .
const DefaultHubPort = 4400

// hubServerVersion is the "Server version" the banner prints. It is the
// reference's own value (the IDE/hub product version, not the CLI's); the
// CLI version beside it is cli.ReferenceVersion.
const hubServerVersion = "2.37.0"

// HubArgs is the typed argument set for the hub mode; it is the CLI tier's
// own type so the bridge signature matches without a copy.
type HubArgs = cli.HubArgs

// HubEnvEnabled reports whether AGY_ENABLE_HUB asks for the web UI.
//
// Measured: the variable gates the WEB UI, not the server. Any non-empty value
// other than "0" and "false" turns the web UI on ("1", "true", and even a bare
// "x" did); "" "0" and "false" leave the server up but the page 404.
func HubEnvEnabled() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("AGY_ENABLE_HUB")))
	if v == "" {
		return false
	}
	return v != "0" && v != "false"
}

// RunHub is the `--hub` runner. It is wired into the root dispatch, not a
// subcommand: the reference accepts `--hub` as a root flag and never lists it.
func RunHub(j *cli.JetskiCLI, args HubArgs) error {
	port := args.Port
	if port == 0 {
		port = DefaultHubPort
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	cwd := args.Workspace
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	sess := remotecontrol.NewSessionState(cli.ReferenceVersion)
	sess.Workspace = cwd

	disp, err := buildServeDispatcher(cwd, hubListenAddr(port), sess, "", hubMendelUserAgent())
	if err != nil {
		return failure(j, err)
	}

	// The bootstrap token is the page's `#t=` fragment; the session token is
	// what it exchanges for. Both are 32 hex / RFC 4122 shaped like the
	// reference's (measured).
	bootstrap := newBootstrapToken()
	session := newSessionToken()

	auth := &hubAuth{
		bootstrap: bootstrap,
		session:   session,
		// No env → the web UI is off, and /auth is refused (measured: 401).
		enabled: args.EnableWebUI,
	}

	var webUI http.Handler
	if args.EnableWebUI {
		_, account := accounts.Current()
		webUI = rcfrontend.Handler(rcfrontend.Options{
			// The reference's own hub page: the "antigravity-ide" product
			// name, no clone account-switcher widget, no touch patches.
			EnableTouchPatches:     false,
			WorkspaceRoot:          cwd,
			ProductName:            "antigravity-ide",
			AppVersion:             hubServerVersion,
			AccountEmail:           account,
			CSRFToken:              session,
			ReferencePage:          true,
			DisableAccountSwitcher: true,
		})
	}

	// The origin policy is the reference's: same-origin loopback. A browser
	// on the LAN reaches the server through a forward, so the Host it sends
	// is the loopback the forward terminates on.
	seed := originpolicy.DefaultOriginPolicy()

	cfg := remotetransport.TCPConfig{
		Addr:               addr,
		Path:               "/rpc",
		OriginPolicy:       &seed,
		WebUIHandler:       webUI,
		HealthzHandler:     hubHealthz(newInstanceID()),
		CSRFToken:          session,
		ReferenceTokenGate: true,
		// The reference asks the secret of every client, the loopback
		// included (measured: an RPC without the header is 401 even from
		// 127.0.0.1, once /auth has handed the browser its session token).
		RequireTokenOnLoopback: true,
		// The reference serves its page to every peer and asks the secret
		// of the service calls instead (measured: GET / is 200 with no
		// cookie, POST service is 401 without the header).
		AllowUnauthenticatedWebUI: true,
		// /auth sits behind the same origin check as the RPC surface: a
		// browser on another site must not be able to drive the bootstrap
		// exchange (measured: a request with no Origin is 403
		// "Forbidden Origin"). Its own credential is the bootstrap token, so
		// the CSRF gate does not also apply.
		ExtraRoutes: map[string]http.Handler{
			"/auth": originGated(port, auth),
		},
	}
	srv, err := remotetransport.NewTCPServer(context.Background(), disp, cfg)
	if err != nil {
		return failure(j, err)
	}

	if args.EnableWebUI {
		fmt.Fprint(j.Out, hubBanner(port, bootstrap))
	}

	return runHubEventLoop(srv, j.ErrOut)
}

// originGated refuses a request whose Origin is not the server's own, before
// the wrapped handler runs. The answer is the reference's own: 403 with the
// body "Forbidden Origin".
//
// The reference's hub checks the origin on /auth as well as on the RPC
// surface — a same-site page is the only thing that may exchange the
// bootstrap token — and a request with NO Origin is refused too (measured:
// curl with no Origin header → 403), unlike the clone's general
// OriginPolicy, whose empty-origin rule is "allow" for non-browser callers.
// So this is a dedicated same-origin check, not originpolicy.Allows.
func originGated(port int, next http.Handler) http.Handler {
	allowed := map[string]bool{
		fmt.Sprintf("http://localhost:%d", port):  true,
		fmt.Sprintf("http://127.0.0.1:%d", port):  true,
		fmt.Sprintf("https://localhost:%d", port): true,
		fmt.Sprintf("https://127.0.0.1:%d", port): true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" || !allowed[origin] {
			http.Error(w, "Forbidden Origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hubAuth is the `/auth` bootstrap exchange.
type hubAuth struct {
	bootstrap string
	session   string
	enabled   bool
}

func (h *hubAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	// The web UI off is the whole route off: measured 401 with an empty body.
	if !h.enabled {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	var req struct {
		BootstrapToken string `json:"bootstrapToken"`
	}
	_ = json.Unmarshal(body, &req)
	if !hubTokenEqual(req.BootstrapToken, h.bootstrap) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, `{"sessionToken":"`+h.session+`"}`)
}

// hubTokenEqual compares the bootstrap tokens in constant time when the lengths
// match. A length mismatch is not secret-dependent, so it short-circuits.
func hubTokenEqual(got, want string) bool {
	if len(got) != len(want) || want == "" {
		return false
	}
	var diff byte
	for i := 0; i < len(got); i++ {
		diff |= got[i] ^ want[i]
	}
	return diff == 0
}

// hubHealthz answers /healthz with the reference's own body shape:
// {"instanceId":"<uuid>","status":"ok"}.
func hubHealthz(instanceID string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"instanceId":"`+instanceID+`","status":"ok"}`)
	})
}

// hubBanner is the reference's startup banner, byte for byte (the two blank
// lines, the two-space indent, the ➜ row and the Ctrl-C hint).
func hubBanner(port int, bootstrap string) string {
	return fmt.Sprintf("\n  Antigravity server is running.\n\n"+
		"  Server version:  %s\n"+
		"  CLI version:  %s\n\n"+
		"  ➜  Open in your browser:  http://localhost:%d/#t=%s\n\n"+
		"  Press Ctrl-C to stop the server.\n\n",
		hubServerVersion, cli.ReferenceVersion, port, bootstrap)
}

// hubMendelUserAgent is the identity the hub's flag answers carry. The backend
// serves a different flag set per product; the hub's set carries the desktop
// features (voice input, the jetbox terminal, the aux pane redesign).
func hubMendelUserAgent() string {
	return "antigravity-hub/" + hubServerVersion + " (antigravity; os_type=darwin)"
}

// hubListenAddr is the loopback bind address for a port.
func hubListenAddr(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

// newBootstrapToken mints the `#t=` fragment the banner prints: 32 lowercase
// hex characters, the shape the reference prints.
func newBootstrapToken() string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "00000000000000000000000000000000"
	}
	return hex.EncodeToString(raw)
}

// newSessionToken mints the RFC 4122 v4 uuid `/auth` answers with.
func newSessionToken() string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "00000000-0000-4000-8000-000000000000"
	}
	raw[6] = (raw[6] & 0x0f) | 0x40 // version 4
	raw[8] = (raw[8] & 0x3f) | 0x80 // variant RFC 4122
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
}

// newInstanceID mints the `/healthz` instanceId (RFC 4122 v4 uuid).
func newInstanceID() string { return newSessionToken() }

// runHubEventLoop blocks until a termination signal, then shuts the server
// down. Ctrl-C is the reference's own exit path.
func runHubEventLoop(srv *remotetransport.TCPServer, errOut io.Writer) error {
	sigCh := make(chan os.Signal, 1)
	webSignalChProvider(sigCh)
	defer signal.Stop(sigCh)
	<-sigCh

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return cli.ExitCodeError(1, fmt.Sprintf("Error: shutdown failed: %v", err))
	}
	return nil
}

// failure prints the reference's "Failed to start: …" line and exits 1.
//
// Measured wording:
//
//	Failed to start: listen tcp 127.0.0.1:18318: bind: address already in use
//	Failed to start: port 18318 is already in use, likely by another running instance.
//	  Retry with a different port: --hub-port <port>.
//	Failed to start: listen tcp: address 99999: invalid port
func failure(j *cli.JetskiCLI, err error) error {
	msg := stripClonePrefix(err.Error())
	switch {
	case strings.Contains(msg, "address already in use"):
		port := portFromBindError(msg)
		fmt.Fprintf(j.ErrOut, "Failed to start: port %s is already in use, likely by another running instance.\n", port)
		fmt.Fprintf(j.ErrOut, "Retry with a different port: --hub-port %s.\n", port)
	default:
		fmt.Fprintf(j.ErrOut, "Failed to start: %s\n", msg)
	}
	return cli.ExitCodeError(1, "")
}

// stripClonePrefix removes the transport's own "remotetransport: listen …: "
// wrapping so the line reads exactly as the reference prints it
// ("listen tcp: address 99999: invalid port").
func stripClonePrefix(msg string) string {
	if i := strings.Index(msg, "listen tcp"); i >= 0 {
		return msg[i:]
	}
	return msg
}

// portFromBindError pulls the port out of a bind error, whose address token
// reads "127.0.0.1:<port>" (optionally with a "[::]" or bare ":<port>" host).
func portFromBindError(msg string) string {
	for _, f := range strings.Fields(msg) {
		f = strings.TrimRight(f, ",")
		// The error wraps the address as "127.0.0.1:19306:" (trailing
		// colon from the wrapped listen error) and as "127.0.0.1:19306"
		// (from cfg.Addr). Try the trimmed form first.
		if host, port, err := net.SplitHostPort(strings.TrimSuffix(f, ":")); err == nil && port != "" {
			_ = host
			if n, err := strconv.Atoi(port); err == nil && n > 0 {
				return port
			}
		}
	}
	return ""
}
