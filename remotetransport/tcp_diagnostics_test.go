package remotetransport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/originpolicy"
)

// TestDiagnosticsGate checks sensitive API, page and assets share a strict gate.
func TestDiagnosticsGate(t *testing.T) {
	paths := []string{"/__agy/api/diagnostics/v1/capabilities", "/debug", "/debug/", "/debug/assets/app.js"}
	for _, path := range paths {
		for _, tc := range []struct {
			name, token, origin, site, peer string
			tunnel                          bool
			want                            int
		}{
			{name: "missing", want: 401},
			{name: "wrong", token: "wrong", want: 401},
			{name: "loopback missing", peer: "127.0.0.1:42", want: 401},
			{name: "tunnel missing", tunnel: true, want: 401},
			{name: "foreign origin", token: testSecret, origin: "https://evil.example", want: 403},
			{name: "null origin", token: testSecret, origin: "null", want: 403},
			{name: "same-site foreign", token: testSecret, site: "same-site", want: 403},
			{name: "cross-site missing origin", token: testSecret, site: "cross-site", want: 403},
			{name: "scheme mismatch", token: testSecret, origin: "https://local.example", want: 403},
			{name: "same origin", token: testSecret, origin: "http://local.example", want: 200},
			{name: "authenticated cli", token: testSecret, want: 200},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				secretHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("sensitive")) })
				allowAll := originpolicy.OriginPolicy{}
				h, err := NewHandler(&mockRPCDispatcher{}, TCPConfig{
					CSRFToken: testSecret, OriginPolicy: &allowAll,
					AllowUnauthenticatedWebUI: true, WebUIHandler: secretHandler, DiagnosticsHandler: secretHandler,
				})
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(http.MethodGet, "http://local.example"+path, nil)
				req.RemoteAddr = "192.0.2.1:42"
				if tc.peer != "" {
					req.RemoteAddr = tc.peer
				}
				if tc.token != "" {
					req.Header.Set("Authorization", "Bearer "+tc.token)
				}
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				if tc.site != "" {
					req.Header.Set("Sec-Fetch-Site", tc.site)
				}
				if tc.tunnel {
					req.Header.Set("X-Jetski-Via-Remote-Control", "true")
				}
				rr := httptest.NewRecorder()
				h.ServeHTTP(rr, req)
				want := tc.want
				if path == "/debug" && want == 200 {
					want = http.StatusTemporaryRedirect
				}
				if rr.Code != want {
					t.Fatalf("status = %d, want %d: %s", rr.Code, want, rr.Body.String())
				}
				if want >= 400 && strings.Contains(rr.Body.String(), "sensitive") {
					t.Fatal("diagnostics leaked")
				}
				if rr.Header().Get("Access-Control-Allow-Origin") != "" {
					t.Fatal("diagnostics returned CORS permission")
				}
				if rr.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("missing no-store")
				}
			})
		}
	}
}

// TestDiagnosticsRoutes pins reserved namespaces, bootstrap and API-only behavior.
func TestDiagnosticsRoutes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cfg         TCPConfig
		path, token string
		want        int
	}{
		{name: "no configured secret", cfg: TCPConfig{DiagnosticsHandler: http.NotFoundHandler()}, path: "/__agy/api/diagnostics/v1/capabilities", want: 401},
		{name: "API-only page", cfg: TCPConfig{CSRFToken: testSecret, DiagnosticsHandler: http.NotFoundHandler()}, path: "/debug/", want: 404},
		{name: "API-only redirect", cfg: TCPConfig{CSRFToken: testSecret}, path: "/debug", want: 404},
		{name: "unwired API reserved", cfg: TCPConfig{WebUIHandler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("API fell through to SPA") })}, path: "/__agy/api/diagnostics/v1/capabilities", want: 404},
		{name: "redirect bootstrap", cfg: TCPConfig{CSRFToken: testSecret, WebUIHandler: http.NotFoundHandler()}, path: "/debug?conversation=one&view=requests&token=" + testSecret, want: 307},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := NewHandler(&mockRPCDispatcher{}, tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rr.Code != tc.want {
				t.Fatalf("status = %d, want %d", rr.Code, tc.want)
			}
			if tc.want == 307 {
				if got := rr.Header().Get("Location"); got != "/debug/?conversation=one&view=requests" {
					t.Fatalf("location = %q", got)
				}
				if len(rr.Result().Cookies()) != 1 || rr.Result().Cookies()[0].Value != testSecret {
					t.Fatal("bootstrap cookie missing")
				}
			}
		})
	}
}

func TestDiagnosticsReadOnly(t *testing.T) {
	for _, path := range []string{"/__agy/api/diagnostics/v1/capabilities", "/debug", "/debug/", "/debug/assets/app.js"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
			t.Run(method+path, func(t *testing.T) {
				called := false
				downstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })
				h, err := NewHandler(&mockRPCDispatcher{}, TCPConfig{CSRFToken: testSecret, WebUIHandler: downstream, DiagnosticsHandler: downstream})
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest(method, path, nil)
				req.Header.Set("Authorization", "Bearer "+testSecret)
				rr := httptest.NewRecorder()
				h.ServeHTTP(rr, req)
				if rr.Code != http.StatusMethodNotAllowed || rr.Header().Get("Allow") != "GET, HEAD" || called {
					t.Fatalf("status=%d, Allow=%q, downstream called=%t", rr.Code, rr.Header().Get("Allow"), called)
				}
			})
		}
	}
}

func TestDiagnosticsCredentials(t *testing.T) {
	for _, channel := range []string{"header", "cookie", "query", "bearer"} {
		t.Run(channel, func(t *testing.T) {
			h, err := NewHandler(&mockRPCDispatcher{}, TCPConfig{CSRFToken: testSecret, DiagnosticsHandler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/__agy/api/diagnostics/v1/capabilities", nil)
			switch channel {
			case "header":
				req.Header.Set("X-Codeium-Csrf-Token", testSecret)
			case "cookie":
				req.AddCookie(&http.Cookie{Name: "csrfToken", Value: testSecret})
			case "query":
				req.URL.RawQuery = "token=" + testSecret
			case "bearer":
				req.Header.Set("Authorization", "Bearer "+testSecret)
			}
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != http.StatusNoContent {
				t.Fatalf("status=%d: %s", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestDiagnosticsSameOrigin(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		headers      http.Header
		want         bool
	}{
		{name: "same origin", target: "http://local.example/debug/", headers: http.Header{"Origin": {"http://local.example"}}, want: true},
		{name: "TLS origin", target: "https://local.example/debug/", headers: http.Header{"Origin": {"https://local.example"}}, want: true},
		{name: "host case", target: "http://LOCAL.example/debug/", headers: http.Header{"Origin": {"http://local.EXAMPLE"}}, want: true},
		{name: "different port", target: "http://local.example:80/debug/", headers: http.Header{"Origin": {"http://local.example:81"}}},
		{name: "multiple origins", target: "http://local.example/debug/", headers: http.Header{"Origin": {"http://local.example", "https://evil.example"}}},
		{name: "origin list", target: "http://local.example/debug/", headers: http.Header{"Origin": {"http://local.example https://evil.example"}}},
		{name: "empty origin", target: "http://local.example/debug/", headers: http.Header{"Origin": {""}}},
		{name: "userinfo", target: "http://local.example/debug/", headers: http.Header{"Origin": {"http://user@local.example"}}},
		{name: "path", target: "http://local.example/debug/", headers: http.Header{"Origin": {"http://local.example/"}}},
		{name: "query", target: "http://local.example/debug/", headers: http.Header{"Origin": {"http://local.example?q=one"}}},
		{name: "fragment", target: "http://local.example/debug/", headers: http.Header{"Origin": {"http://local.example#one"}}},
		{name: "duplicate fetch site", target: "http://local.example/debug/", headers: http.Header{"Sec-Fetch-Site": {"same-origin", "cross-site"}}},
		{name: "forwarded origin spoof", target: "http://local.example/debug/", headers: http.Header{"Origin": {"https://evil.example"}, "X-Forwarded-Host": {"evil.example"}, "X-Forwarded-Proto": {"https"}}},
		{name: "nonbrowser", target: "http://local.example/debug/", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			req.Header = tc.headers
			if got := diagnosticsSameOrigin(req); got != tc.want {
				t.Fatalf("same origin=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestDiagnosticsBootstrapStaysLocal(t *testing.T) {
	h, err := NewHandler(&mockRPCDispatcher{}, TCPConfig{CSRFToken: testSecret, WebUIHandler: http.NotFoundHandler()})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "https://local.example/debug?conversation=one&view=prompt&token="+testSecret, nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if got := rr.Header().Get("Location"); got != "/debug/?conversation=one&view=prompt" {
		t.Fatalf("location=%q", got)
	}
	cookies := rr.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Value != testSecret || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/" {
		t.Fatalf("cookies=%+v", cookies)
	}
	for key, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY"} {
		if got := rr.Header().Get(key); got != want {
			t.Errorf("%s=%q, want %q", key, got, want)
		}
	}
	if rr.Header().Get("Content-Security-Policy") == "" {
		t.Error("missing CSP")
	}
}
