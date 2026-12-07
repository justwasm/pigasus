package rchost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/infra/refbackend"
	"github.com/justwasm/pigasus/remotetransport"
)

const diagnosticsTestToken = "host-diagnostics-test-token"

func diagnosticsRequest(t *testing.T, h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://host.example"+path, nil)
	req.RemoteAddr = "127.0.0.1:4200"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func diagnosticsJSON(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if !strings.HasPrefix(rr.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("content type=%q, body=%s", rr.Header().Get("Content-Type"), rr.Body.String())
	}
	if rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("diagnostics response may be cached")
	}
	var value map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode: %v: %s", err, rr.Body.String())
	}
	return value
}

func TestDiagnosticsHandlerConstructors(t *testing.T) {
	for _, mode := range []string{"ui-only", "api-only", "web"} {
		t.Run(mode, func(t *testing.T) {
			opts := WebHandlerOptions{Workspace: t.TempDir(), CSRFToken: diagnosticsTestToken}
			var h http.Handler
			var err error
			switch mode {
			case "ui-only":
				h, err = NewUIHandler(opts)
			case "api-only":
				var cleanup func()
				h, cleanup, err = NewAPIHandler(opts)
				if err == nil {
					t.Cleanup(cleanup)
				}
			case "web":
				var cleanup func()
				h, cleanup, err = NewWebHandler(opts)
				if err == nil {
					t.Cleanup(cleanup)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			const capabilities = "/__agy/api/diagnostics/v1/capabilities"
			for _, token := range []string{"", "wrong-token"} {
				rr := diagnosticsRequest(t, h, http.MethodGet, capabilities, token)
				if rr.Code != http.StatusUnauthorized {
					t.Fatalf("capabilities with token %q: status=%d, body=%s", token, rr.Code, rr.Body.String())
				}
			}
			rr := diagnosticsRequest(t, h, http.MethodGet, capabilities, diagnosticsTestToken)
			if rr.Code != http.StatusOK {
				t.Fatalf("capabilities status=%d: %s", rr.Code, rr.Body.String())
			}
			value := diagnosticsJSON(t, rr)
			if value["schemaVersion"] != "1" || value["views"] == nil {
				t.Fatalf("missing capabilities: %v", value)
			}
			if mode == "ui-only" && value["backend"] != "ui-only" {
				t.Fatalf("backend=%v", value["backend"])
			}
			if mode != "ui-only" && value["backend"] == "ui-only" {
				t.Fatal("local execution dispatcher is missing its diagnostics provider")
			}
			for _, path := range []string{"/debug", "/debug/", "/debug/assets/app.js", "/debug/unknown"} {
				missing := diagnosticsRequest(t, h, http.MethodGet, path, "")
				authenticated := diagnosticsRequest(t, h, http.MethodGet, path, diagnosticsTestToken)
				wantMissing, wantAuthenticated := http.StatusUnauthorized, http.StatusOK
				if path == "/debug" {
					wantAuthenticated = http.StatusTemporaryRedirect
				}
				if path == "/debug/unknown" {
					wantAuthenticated = http.StatusNotFound
				}
				if mode == "api-only" {
					wantMissing, wantAuthenticated = http.StatusNotFound, http.StatusNotFound
				}
				if missing.Code != wantMissing || authenticated.Code != wantAuthenticated {
					t.Fatalf("%s: unauthenticated=%d (want %d), authenticated=%d (want %d): %s", path, missing.Code, wantMissing, authenticated.Code, wantAuthenticated, authenticated.Body.String())
				}
				if authenticated.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s missing no-store", path)
				}
				if path == "/debug/" && mode != "api-only" && !strings.Contains(authenticated.Body.String(), "Diagnostics") {
					t.Fatal("debug page fell through to chat")
				}
			}
			req := httptest.NewRequest(http.MethodGet, "http://host.example"+capabilities, nil)
			req.Header.Set("Authorization", "Bearer "+diagnosticsTestToken)
			req.Header.Set("Origin", "https://foreign.example")
			cross := httptest.NewRecorder()
			h.ServeHTTP(cross, req)
			if cross.Code != http.StatusForbidden || cross.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("foreign origin status=%d, headers=%v", cross.Code, cross.Header())
			}
		})
	}
}

func TestDiagnosticsReferenceConstructors(t *testing.T) {
	ref := fakeReferenceFrontend(t)
	for _, mode := range []string{"ui-only", "api-only", "web"} {
		t.Run(mode, func(t *testing.T) {
			opts := WebHandlerOptions{Workspace: t.TempDir(), CSRFToken: diagnosticsTestToken, ReferenceBackend: ref.URL}
			var h http.Handler
			var err error
			switch mode {
			case "ui-only":
				h, err = NewUIHandler(opts)
			case "api-only":
				var cleanup func()
				h, cleanup, err = NewAPIHandler(opts)
				if err == nil {
					t.Cleanup(cleanup)
				}
			case "web":
				var cleanup func()
				h, cleanup, err = NewWebHandler(opts)
				if err == nil {
					t.Cleanup(cleanup)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			rr := diagnosticsRequest(t, h, http.MethodGet, "/__agy/api/diagnostics/v1/capabilities", diagnosticsTestToken)
			if rr.Code != http.StatusOK {
				t.Fatalf("status=%d: %s", rr.Code, rr.Body.String())
			}
			value := diagnosticsJSON(t, rr)
			wantBackend := "reference"
			if mode == "ui-only" {
				wantBackend = "ui-only"
			}
			if value["backend"] != wantBackend {
				t.Fatalf("backend=%v, want %s", value["backend"], wantBackend)
			}
			views := value["views"].(map[string]any)
			for _, view := range []string{"summary", "logs", "prompt", "trajectory", "requests", "context"} {
				availability, ok := views[view].(map[string]any)
				if !ok || availability["available"] != false || availability["reason"] == "" {
					t.Fatalf("%s fabricated availability: %v", view, views[view])
				}
			}
			rr = diagnosticsRequest(t, h, http.MethodGet, "/__agy/api/diagnostics/v1/prompt?conversation=one", diagnosticsTestToken)
			if rr.Code != http.StatusServiceUnavailable {
				t.Fatalf("unsupported prompt status=%d: %s", rr.Code, rr.Body.String())
			}
			unavailable := diagnosticsJSON(t, rr)
			if availability, ok := unavailable["availability"].(map[string]any); !ok || availability["status"] != "unavailable" {
				t.Fatalf("unavailable=%v", unavailable)
			}
			if mode != "api-only" {
				rr = diagnosticsRequest(t, h, http.MethodGet, "/debug/", diagnosticsTestToken)
				if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Diagnostics") || strings.Contains(rr.Body.String(), "ref-csrf-token") {
					t.Fatalf("debug delegated to reference: status=%d, %s", rr.Code, rr.Body.String())
				}
				rr = diagnosticsRequest(t, h, http.MethodGet, "/?useWebSocket=true", diagnosticsTestToken)
				if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "ref-csrf-token") {
					t.Fatalf("reference page missing: status=%d, %s", rr.Code, rr.Body.String())
				}
			}
		})
	}
}

type diagnosticsTestDispatcher struct {
	*remotetransport.DisabledDispatcher
	handler http.Handler
}

func (d *diagnosticsTestDispatcher) DiagnosticsHandler() http.Handler { return d.handler }

func TestDiagnosticsUsesExecutionDispatcher(t *testing.T) {
	d := &diagnosticsTestDispatcher{DisabledDispatcher: &remotetransport.DisabledDispatcher{}, handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Execution-Dispatcher", "actual")
		w.WriteHeader(http.StatusNoContent)
	})}
	rr := diagnosticsRequest(t, diagnosticsHandlerForDispatcher(d), http.MethodGet, "/__agy/api/diagnostics/v1/capabilities", "")
	if rr.Code != http.StatusNoContent || rr.Header().Get("X-Execution-Dispatcher") != "actual" {
		t.Fatalf("provider not used: status=%d, headers=%v", rr.Code, rr.Header())
	}
}

func TestDiagnosticsUnavailableHead(t *testing.T) {
	ref, err := refbackend.New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []remotetransport.Dispatcher{&remotetransport.DisabledDispatcher{}, ref} {
		h := diagnosticsHandlerForDispatcher(d)
		for _, path := range []string{"capabilities", "prompt?conversation=one"} {
			rr := diagnosticsRequest(t, h, http.MethodHead, "/__agy/api/diagnostics/v1/"+path, "")
			if rr.Body.Len() != 0 {
				t.Fatalf("HEAD response has body: %s", rr.Body.String())
			}
			want := http.StatusOK
			if path != "capabilities" {
				want = http.StatusServiceUnavailable
			}
			if rr.Code != want {
				t.Fatalf("HEAD status=%d, want %d", rr.Code, want)
			}
		}
	}
}

func TestReferenceDiagnosticsNamespace(t *testing.T) {
	clone := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("clone")) })
	reference := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("reference")) })
	h := newReferenceAssetsHandler(clone, reference)
	for _, tc := range []struct{ path, want string }{
		{"/debug", "clone"}, {"/debug/", "clone"}, {"/debug/assets/app.js", "clone"}, {"/debug/unknown", "clone"}, {"/__agy/api/diagnostics/v1/capabilities", "clone"}, {"/debugger", "reference"}, {"/debug.js", "reference"}, {"/", "reference"},
	} {
		rr := diagnosticsRequest(t, h, http.MethodGet, tc.path, "")
		if rr.Body.String() != tc.want {
			t.Fatalf("%s routed to %q, want %s", tc.path, rr.Body.String(), tc.want)
		}
	}
}
