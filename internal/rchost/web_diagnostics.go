package rchost

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/infra/refbackend"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/remotetransport"
)

// diagnosticsProvider is the optional local dispatcher's read-only HTTP seam.
type diagnosticsProvider interface {
	DiagnosticsHandler() http.Handler
}

// diagnosticsHandlerForDispatcher uses the real execution host when available.
// Reference and UI-only modes report their missing runtime facts explicitly;
// creating a second local dispatcher here would invent a different execution.
func diagnosticsHandlerForDispatcher(disp remotetransport.Dispatcher) http.Handler {
	if provider, ok := disp.(diagnosticsProvider); ok {
		return provider.DiagnosticsHandler()
	}
	mode, reason := "ui-only", "The backend is disabled in UI-only mode."
	if _, ok := disp.(*remotecontrol.Dispatcher); ok {
		mode = "local"
		reason = "The local execution backend is active, but does not expose this diagnostics view."
	}
	if _, ok := disp.(*refbackend.Dispatcher); ok {
		mode = "reference"
		reason = "The reference backend does not expose runtime prompt or context diagnostics."
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		payload := map[string]any{
			"schemaVersion": "1", "generatedAt": time.Now().UTC(), "revision": 0,
			"scope": "process", "backend": mode,
			"availability": map[string]any{"status": "unavailable", "reason": reason},
		}
		path := strings.TrimPrefix(r.URL.Path, "/__agy/api/diagnostics/v1/")
		if path != "capabilities" {
			w.WriteHeader(http.StatusServiceUnavailable)
			if r.Method != http.MethodHead {
				_ = json.NewEncoder(w).Encode(payload)
			}
			return
		}
		views := make(map[string]any)
		for _, view := range []string{"summary", "logs", "prompt", "trajectory", "requests", "context", "wire"} {
			views[view] = map[string]any{"available": false, "status": "unavailable", "reason": reason}
		}
		payload["views"] = views
		if r.Method != http.MethodHead {
			_ = json.NewEncoder(w).Encode(payload)
		}
	})
}
