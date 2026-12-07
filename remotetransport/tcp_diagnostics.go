package remotetransport

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/justwasm/pigasus/rctoken"
)

// diagnosticsAPIPrefix reserves the host's read-only diagnostics API namespace.
const diagnosticsAPIPrefix = "/__agy/api/diagnostics/v1"

// serveDiagnosticsRoute owns diagnostics before RPC and static-page fallbacks.
// Its gate deliberately has no anonymous-page, loopback, or tunnel exemption.
func (s *TCPServer) serveDiagnosticsRoute(w http.ResponseWriter, r *http.Request, webUI http.Handler) bool {
	path := r.URL.Path
	api := path == diagnosticsAPIPrefix || strings.HasPrefix(path, diagnosticsAPIPrefix+"/")
	page := path == "/debug" || strings.HasPrefix(path, "/debug/")
	if !api && !page {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if (api && s.cfg.DiagnosticsHandler == nil) || (page && webUI == nil) {
		http.NotFound(w, r)
		return true
	}
	if !diagnosticsSameOrigin(r) {
		writeOriginForbidden(w, OriginDecision{Reason: "diagnostics requires a same-origin request"})
		return true
	}
	if decision := s.checkPresentedToken(r); !decision.Allowed {
		s.writeTokenUnauthorizedFor(w, decision)
		return true
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return true
	}
	if api {
		s.cfg.DiagnosticsHandler.ServeHTTP(w, r)
		return true
	}
	// Bootstrap the browser's subsequent asset/API requests after token validation.
	http.SetCookie(w, &http.Cookie{
		Name: rctoken.CookieName, Value: s.presentedToken(r), Path: "/",
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
	if path == "/debug" {
		target := &url.URL{Path: "/debug/", RawQuery: r.URL.RawQuery}
		query := target.Query()
		query.Del("token")
		target.RawQuery = query.Encode()
		http.Redirect(w, r, target.String(), http.StatusTemporaryRedirect)
		return true
	}
	webUI.ServeHTTP(w, r)
	return true
}

// diagnosticsSameOrigin rejects foreign browser origins even when the RPC
// origin policy is permissive. Requests without browser origin metadata (such
// as authenticated CLI clients) are accepted; proxy headers confer no trust.
func diagnosticsSameOrigin(r *http.Request) bool {
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) > 1 {
		return false
	}
	if len(sites) == 1 && sites[0] != "same-origin" && sites[0] != "none" {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	origin, err := url.Parse(origins[0])
	if err != nil || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || origin.Path != "" || origin.Opaque != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return origin.Scheme == scheme && strings.EqualFold(origin.Host, r.Host)
}
