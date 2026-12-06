package netproxy

import (
	"net/http"
	"net/url"
	"testing"
)

const scutilSample = `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 169.254/16
  }
  FTPPassive : 1
  HTTPEnable : 1
  HTTPPort : 6152
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 6152
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 0
  SOCKSProxy : 127.0.0.1
  SOCKSPort : 6153
  State:/Network/Global/Proxies : 1
}
`

// TestParseScutilProxyPrefersHTTPS pins that the https proxy wins when both
// are configured: every endpoint the CLI talks to is https.
func TestParseScutilProxyPrefersHTTPS(t *testing.T) {
	got := parseScutilProxy(scutilSample)
	if got != "http://127.0.0.1:6152" {
		t.Fatalf("parseScutilProxy() = %q", got)
	}
}

// TestParseScutilProxyFallsBackToHTTP pins a network that configured only
// the plain proxy.
func TestParseScutilProxyFallsBackToHTTP(t *testing.T) {
	out := `<dictionary> {
  HTTPEnable : 1
  HTTPPort : 3128
  HTTPProxy : proxy.corp.example
  HTTPSEnable : 0
}
`
	if got := parseScutilProxy(out); got != "http://proxy.corp.example:3128" {
		t.Fatalf("parseScutilProxy() = %q", got)
	}
}

// TestParseScutilProxyDisabledIsEmpty pins that a machine with no proxy
// reports none, and never a half-built URL.
func TestParseScutilProxyDisabledIsEmpty(t *testing.T) {
	out := `<dictionary> {
  HTTPEnable : 0
  HTTPProxy : 127.0.0.1
  HTTPPort : 6152
  HTTPSEnable : 0
  HTTPSProxy : 127.0.0.1
  HTTPSPort : 6152
}
`
	if got := parseScutilProxy(out); got != "" {
		t.Fatalf("disabled proxy = %q, want empty", got)
	}
	if got := parseScutilProxy(""); got != "" {
		t.Fatalf("empty output = %q, want empty", got)
	}
}

func request(t *testing.T, rawurl string) *http.Request {
	t.Helper()
	u, err := url.Parse(rawurl)
	if err != nil {
		t.Fatalf("parse %q: %v", rawurl, err)
	}
	return &http.Request{URL: u}
}

// TestSystemProxyForCarriesTheOSSetting pins the fallback itself: with no
// environment answer, the OS proxy is what a request gets.
func TestSystemProxyForCarriesTheOSSetting(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	got, err := systemProxyFor(request(t, "https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"), "http://127.0.0.1:6152")
	if err != nil {
		t.Fatalf("systemProxyFor: %v", err)
	}
	if got == nil || got.String() != "http://127.0.0.1:6152" {
		t.Fatalf("proxy = %v", got)
	}
}

// TestSystemProxyForHonoursNoProxy pins that an explicit NO_PROXY match
// still bypasses the OS proxy.
func TestSystemProxyForHonoursNoProxy(t *testing.T) {
	t.Setenv("NO_PROXY", "googleapis.com")
	t.Setenv("no_proxy", "")
	got, err := systemProxyFor(request(t, "https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"), "http://127.0.0.1:6152")
	if err != nil {
		t.Fatalf("systemProxyFor: %v", err)
	}
	if got != nil {
		t.Fatalf("NO_PROXY was ignored: %v", got)
	}
}

// TestSystemProxyForBypassesLoopback pins the loopback bypass: a proxy on
// 127.0.0.1 must not be sent a request for 127.0.0.1.
func TestSystemProxyForBypassesLoopback(t *testing.T) {
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	for _, target := range []string{"http://127.0.0.1:8317/health", "http://localhost:8317/", "http://[::1]:8317/"} {
		got, err := systemProxyFor(request(t, target), "http://127.0.0.1:6152")
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if got != nil {
			t.Errorf("%s went through the proxy %v", target, got)
		}
	}
}

// TestParseWindowsProxyServer pins the two registry shapes.
func TestParseWindowsProxyServer(t *testing.T) {
	cases := map[string]string{
		"proxy.corp.example:8080":            "http://proxy.corp.example:8080",
		"http=proxy:8080;https=proxy:8443":   "http://proxy:8443",
		"ftp=proxy:21;http=proxy:8080":       "http://proxy:8080",
		"https=proxy:8443;http=proxy:8080":   "http://proxy:8443",
		"":                                   "",
		"proxy.corp.example":                 "http://proxy.corp.example:80",
		"http://already-scheme.example:3128": "http://already-scheme.example:3128",
	}
	for in, want := range cases {
		if got := parseWindowsProxyServer(in); got != want {
			t.Errorf("parseWindowsProxyServer(%q) = %q, want %q", in, got, want)
		}
	}
}
