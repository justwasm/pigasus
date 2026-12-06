// Package netproxy resolves the proxy a request should use.
//
// net/http already honours HTTP_PROXY / HTTPS_PROXY / NO_PROXY through
// http.ProxyFromEnvironment. What it does not do is read the OS's own
// proxy setting, so on a machine configured through System Settings (macOS)
// or Internet Options (Windows) every request dials the internet directly
// and times out behind a corporate network.
//
// 【一手】 agy 1.5.25 changelog: "Fixed OAuth sign-in and API requests
// timing out on Windows and macOS when an OS system proxy is configured
// without `HTTP_PROXY` or `HTTPS_PROXY` environment variables by falling
// back to system proxy settings while continuing to honor explicit proxy
// variables, `NO_PROXY`, and loopback bypasses."
//
// The precedence is therefore:
//
//  1. http.ProxyFromEnvironment — explicit variables win, including a
//     deliberate "no proxy" answer for a NO_PROXY match;
//  2. the OS setting, filtered through NO_PROXY (macOS ExceptionsList is
//     deliberately not consulted: it holds CIDR and wildcard forms whose
//     semantics the reference does not document);
//  3. no proxy for loopback.
package netproxy

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// Proxy is usable as http.Transport.Proxy.
func Proxy(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}
	return systemProxyFor(req, systemProxyURL())
}

// Transport returns a clone of http.DefaultTransport that resolves proxies
// through Proxy.
func Transport() *http.Transport {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Transport{Proxy: Proxy}
	}
	clone := t.Clone()
	clone.Proxy = Proxy
	return clone
}

// Client returns an http.Client with the given timeout and Transport.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: Transport()}
}

var (
	systemOnce sync.Once
	systemRaw  string
)

// systemProxyURL reads the OS proxy once per process. The read spawns a
// helper process on macOS, so it is not on the per-request path.
func systemProxyURL() string {
	systemOnce.Do(func() {
		systemRaw = readSystemProxy()
	})
	return systemRaw
}

// systemProxyFor applies the OS proxy to one request, honouring NO_PROXY
// and the loopback bypass.
func systemProxyFor(req *http.Request, raw string) (*url.URL, error) {
	if req == nil || req.URL == nil || strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	if bypassHost(req.URL.Hostname()) {
		return nil, nil
	}
	cfg := httpproxy.Config{
		HTTPProxy:  raw,
		HTTPSProxy: raw,
		NoProxy:    firstNonEmpty(os.Getenv("NO_PROXY"), os.Getenv("no_proxy")),
	}
	return cfg.ProxyFunc()(req.URL)
}

// bypassHost reports whether host is loopback. A proxy for 127.0.0.1 is
// almost always the proxy itself, not a target, so sending loopback
// through it would loop.
func bypassHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return true
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
