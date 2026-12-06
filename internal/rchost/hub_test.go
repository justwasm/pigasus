// hub_test.go — the hidden `--hub` mode, against the reference's measured
// behaviour (agy 1.5.22, re-confirmed unchanged at 1.5.23).
//
// Each assertion cites what was observed from the reference binary, so a
// future refactor that changes the clone's behaviour fails here rather than
// silently diverging from agy.
package rchost

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/cli"
)

// TestHubEnvEnabled pins AGY_ENABLE_HUB's truthiness.
//
// Measured: the variable gates the WEB UI, not the server. "1", "true" and a
// bare "x" turn it on; "" "0" and "false" leave it off (the server still
// starts, the page 404s).
func TestHubEnvEnabled(t *testing.T) {
	cases := map[string]bool{
		"":      false,
		"0":     false,
		"false": false,
		"1":     true,
		"true":  true,
		"x":     true,
		"TRUE":  true,
	}
	for val, want := range cases {
		t.Setenv("AGY_ENABLE_HUB", val)
		if got := HubEnvEnabled(); got != want {
			t.Errorf("HubEnvEnabled with AGY_ENABLE_HUB=%q = %v, want %v", val, got, want)
		}
	}
}

// TestDefaultHubPort pins the default port: `agy --hub` prints
// http://localhost:4400/#t=… .
func TestDefaultHubPort(t *testing.T) {
	if DefaultHubPort != 4400 {
		t.Errorf("DefaultHubPort = %d, want 4400 (measured from agy --hub)", DefaultHubPort)
	}
}

// TestHubBanner is the reference's startup banner, byte for byte.
func TestHubBanner(t *testing.T) {
	got := hubBanner(4400, "0123456789abcdef0123456789abcdef")
	want := "\n  Antigravity server is running.\n\n" +
		"  Server version:  2.37.0\n" +
		"  CLI version:  " + cli.ReferenceVersion + "\n\n" +
		"  ➜  Open in your browser:  http://localhost:4400/#t=0123456789abcdef0123456789abcdef\n\n" +
		"  Press Ctrl-C to stop the server.\n\n"
	if got != want {
		t.Errorf("banner mismatch:\n got %q\nwant %q", got, want)
	}
}

// TestHubAuthExchange pins the /auth contract.
//
// Measured: a good bootstrap token yields {"sessionToken":"<uuid>"}; a missing
// or wrong token is 401 with an empty body; the web-UI-off mode is 401 even
// with a good token; the token may be reused and always yields the same
// session token.
func TestHubAuthExchange(t *testing.T) {
	const bootstrap = "deadbeefdeadbeefdeadbeefdeadbeef"
	const session = "11111111-2222-4333-8444-555555555555"
	h := &hubAuth{bootstrap: bootstrap, session: session, enabled: true}

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/auth", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := post(`{"bootstrapToken":"` + bootstrap + `"}`); rec.Code != 200 ||
		rec.Body.String() != `{"sessionToken":"`+session+`"}` {
		t.Errorf("good token: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := post(`{}`); rec.Code != 401 {
		t.Errorf("no token: code=%d, want 401", rec.Code)
	}
	if rec := post(`{"bootstrapToken":"wrong"}`); rec.Code != 401 {
		t.Errorf("wrong token: code=%d, want 401", rec.Code)
	}
	// Reuse yields the same session token.
	first := post(`{"bootstrapToken":"` + bootstrap + `"}`).Body.String()
	second := post(`{"bootstrapToken":"` + bootstrap + `"}`).Body.String()
	if first != second {
		t.Errorf("reuse changed the session token: %q vs %q", first, second)
	}
	// Web UI off → 401 regardless of the token.
	off := &hubAuth{bootstrap: bootstrap, session: session, enabled: false}
	req := httptest.NewRequest(http.MethodPost, "/auth", strings.NewReader(`{"bootstrapToken":"`+bootstrap+`"}`))
	rec := httptest.NewRecorder()
	off.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("web UI off: code=%d, want 401", rec.Code)
	}
}

// TestHubAuthMethod pins the GET rejection: measured GET /auth → 405.
func TestHubAuthMethod(t *testing.T) {
	h := &hubAuth{bootstrap: "x", session: "y", enabled: true}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /auth = %d, want 405", rec.Code)
	}
}

// TestOriginGate pins the /auth origin gate.
//
// Measured: a same-site Origin is allowed; a missing Origin is 403
// "Forbidden Origin"; a foreign Origin is 403 too.
func TestOriginGate(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	gated := originGated(4400, ok)
	cases := []struct {
		origin string
		want   int
	}{
		{"http://localhost:4400", 204},
		{"http://127.0.0.1:4400", 204},
		{"", 403},
		{"http://evil.example", 403},
		{"http://localhost:9999", 403},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/auth", nil)
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		rec := httptest.NewRecorder()
		gated.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("Origin %q = %d, want %d", c.origin, rec.Code, c.want)
		}
		if c.want == 403 && !strings.Contains(rec.Body.String(), "Forbidden Origin") {
			t.Errorf("Origin %q body = %q, want Forbidden Origin", c.origin, rec.Body.String())
		}
	}
}

// TestHubHealthz pins the /healthz body shape: {"instanceId":"<uuid>","status":"ok"}.
func TestHubHealthz(t *testing.T) {
	const id = "11111111-2222-4333-8444-555555555555"
	rec := httptest.NewRecorder()
	hubHealthz(id).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	want := `{"instanceId":"` + id + `","status":"ok"}`
	if rec.Code != 200 || rec.Body.String() != want {
		t.Errorf("healthz = %d %q, want 200 %q", rec.Code, rec.Body.String(), want)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("healthz Content-Type = %q, want application/json", ct)
	}
}

// TestHubTokens pins the token shapes: 32 lowercase hex for the bootstrap
// fragment, an RFC 4122 v4 uuid for the session and the instance id.
func TestHubTokens(t *testing.T) {
	b := newBootstrapToken()
	if len(b) != 32 {
		t.Errorf("bootstrap token length = %d, want 32", len(b))
	}
	for _, c := range b {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Errorf("bootstrap token %q is not lowercase hex", b)
			break
		}
	}
	for name, id := range map[string]string{"session": newSessionToken(), "instance": newInstanceID()} {
		if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
			t.Errorf("%s token %q is not uuid-shaped", name, id)
		}
		if id[14] != '4' {
			t.Errorf("%s token %q is not version 4", name, id)
		}
	}
}

// TestPortFromBindError pins the port extraction over the two shapes the
// wrapped listen error produces.
func TestPortFromBindError(t *testing.T) {
	cases := map[string]string{
		"remotetransport: listen 127.0.0.1:19307: listen tcp 127.0.0.1:19307: bind: address already in use": "19307",
		"listen tcp 127.0.0.1:4400: bind: address already in use":                                           "4400",
		"no port here": "",
	}
	for msg, want := range cases {
		if got := portFromBindError(msg); got != want {
			t.Errorf("portFromBindError(%q) = %q, want %q", msg, got, want)
		}
	}
}

// TestStripClonePrefix pins the error line the reference prints: the
// transport's own wrapping is removed so it reads "listen tcp: …".
func TestStripClonePrefix(t *testing.T) {
	got := stripClonePrefix("remotetransport: listen 127.0.0.1:99999: listen tcp: address 99999: invalid port")
	if got != "listen tcp: address 99999: invalid port" {
		t.Errorf("stripClonePrefix = %q", got)
	}
}
