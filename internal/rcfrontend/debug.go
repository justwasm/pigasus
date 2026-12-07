package rcfrontend

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"strings"
)

// debugFiles contains the offline diagnostics workbench and its fixed ESM dependencies.
//
//go:embed debug/index.html debug/assets
var debugFiles embed.FS

// DebugHandler serves only the diagnostics document and its embedded assets. The
// host must route the independently authenticated diagnostics API separately.
func DebugHandler(opts Options) http.Handler {
	return http.HandlerFunc(NewServer(opts).serveDebug)
}

// isDebugPath reserves the complete diagnostics namespace before SPA fallback.
func isDebugPath(p string) bool {
	return p == "/debug" || strings.HasPrefix(p, "/debug/")
}

// serveDebug serves an exact, bounded asset namespace with strict browser policy.
func (s *Server) serveDebug(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/debug" {
		target := "/debug/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		return
	}
	if r.URL.Path == "/debug/" {
		if !s.pageAllowed(r) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			http.Error(w, "Token required. Open /debug/?token=<your server token>.", http.StatusUnauthorized)
			return
		}
		body, err := debugFiles.ReadFile("debug/index.html")
		if err != nil {
			http.Error(w, "Diagnostics unavailable", http.StatusInternalServerError)
			return
		}
		sum := sha256.Sum256([]byte(debugImportMap))
		w.Header().Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; script-src 'self' 'sha256-%s'; style-src 'self'; connect-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'", base64.StdEncoding.EncodeToString(sum[:])))
		document := strings.ReplaceAll(string(body), "__DEBUG_IMPORT_MAP__", debugImportMap)
		document = strings.ReplaceAll(document, "__DEBUG_TOKEN__", html.EscapeString(s.tokenForRequest(r)))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(document))
		}
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/debug/assets/")
	if !strings.HasPrefix(r.URL.Path, "/debug/assets/") || !fs.ValidPath(name) || strings.Contains(name, "\\") {
		http.NotFound(w, r)
		return
	}
	// Explicit MIME allowlist prevents documents or filesystem directories being served.
	contentType := ""
	switch {
	case strings.HasSuffix(name, ".js"), strings.HasSuffix(name, ".mjs"):
		contentType = "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		contentType = "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".txt"), strings.HasSuffix(name, ".json"):
		contentType = "text/plain; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	body, err := debugFiles.ReadFile("debug/assets/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// debugImportMap is hashed verbatim into the page CSP, without unsafe-inline.
const debugImportMap = `{"imports":{"preact":"/debug/assets/vendor/preact-10.26.4.js","preact/hooks":"/debug/assets/vendor/preact-hooks-10.26.4.js","htm":"/debug/assets/vendor/htm-3.1.1.js"}}`
