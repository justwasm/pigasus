package main

// useragent_align_test.go — the reference's User-Agent, measured live.
//
// # Why this is a wirealign test
//
// The User-Agent is not a style detail: the backend keys its Mendel flag set on
// it (see internal/features/auth/mendel.go), and this repository has shipped a
// stale one twice — 1.4.4 with no `cl=` at all, then 1.5.3 long after the
// reference had moved on. Both read like measurements in the comments and were
// in fact folklore.
//
// # What it measures
//
// Two independent captures, compared as bytes:
//
//   - the reference, run once against wirealign's own CloudCode mock, with the
//     header read off the request it actually sent;
//   - the clone's geminicode client, run against a plain httptest server.
//
// Keeping the clone off the wirealign mock matters: resolveClient() tells the
// two clients apart by looking for "pigasus"/"openagy" in the User-Agent, and
// the aligned header names neither — so a clone request through that mock would
// be filed as the reference's.
//
// Nothing is pinned to a hand-transcribed constant, so a reference upgrade that
// moves the version or the `cl=` build number fails with both values in the
// message.
//
// # Why it does not reach the network
//
// The mock answers these RPCs itself, so the reference never leaves 127.0.0.1.
//
// Skipped when there is no reference binary.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/geminicode"
)

// referenceForUA resolves the reference binary, accepting the clone's own
// install layout as well as ~/.local/bin.
func referenceForUA(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("AGY_REAL_BIN"); p != "" {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("AGY_REAL_BIN=%s does not exist", p)
		}
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory: %v", err)
	}
	for _, dir := range []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".openagy", "bin"),
	} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		// The updater keeps the previous build beside the current one as
		// "…old"; skip those and take the newest remaining name.
		best := ""
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasPrefix(name, "agy") || strings.HasSuffix(name, ".old") {
				continue
			}
			if best == "" || name > best {
				best = name
			}
		}
		if best != "" {
			return filepath.Join(dir, best)
		}
	}
	t.Skip("no reference binary found; set AGY_REAL_BIN")
	return ""
}

// TestUserAgentAlignsWithReference compares the reference's live request
// headers with the clone's.
//
// It compares the whole header *set*, not only User-Agent. That distinction
// earned its keep: an earlier cycle added `X-Goog-Api-Client` to one CloudCode
// path, and a User-Agent-only assertion would not have noticed it. The
// Authorization value differs by design (two different accounts), so only its
// presence and scheme are compared.
func TestUserAgentAlignsWithReference(t *testing.T) {
	bin := referenceForUA(t)

	ps, err := NewProxyServer("127.0.0.1:0", "", "")
	if err != nil {
		t.Fatalf("start wirealign mock: %v", err)
	}
	ps.Start()
	defer func() { _ = ps.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", "say OK", "--dangerously-skip-permissions")
	// The reference reads its credential from the real home, so HOME must stay:
	// replacing it made the run ask for a login and send nothing. Only the
	// working directory is isolated, which is where a turn would write.
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "CLOUD_CODE_URL="+ps.URL())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Logf("reference exited non-zero (%v): %.400s", err, out)
	}

	exch := ps.LatestExchange("agy")
	if exch == nil {
		t.Skip("the reference sent no request to the mock; nothing to compare")
	}
	if exch.Headers["User-Agent"] == "" {
		t.Fatalf("the reference's request carried no User-Agent")
	}

	// The clone side. Both RPC shapes are exercised: the stream path sets its
	// headers in one place and the unary path in another, so a drift on one is
	// invisible to a test that only calls the other.
	cases := []struct {
		name  string
		path  string
		clone func(*geminicode.Client) error
	}{
		{
			name: "streamGenerateContent",
			path: geminicode.StreamPath,
			clone: func(c *geminicode.Client) error {
				resp, err := c.Open(context.Background(), geminicode.Turn{
					Model:    "gemini-3.8-flash-high",
					Project:  geminicode.DefaultProject,
					Messages: []geminicode.TurnMessage{{Role: "user", Content: "say OK"}},
				})
				if err != nil {
					return err
				}
				_ = resp.Body.Close()
				return nil
			},
		},
		{
			name: "fetchAvailableModels",
			path: geminicode.FetchAvailableModelsPath,
			clone: func(c *geminicode.Client) error {
				_, err := c.FetchAvailableModels(context.Background(), geminicode.DefaultProject)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			refHeaders := refHeadersForPath(ps, tc.name)
			if refHeaders == nil {
				t.Skipf("the reference did not send %s in this run", tc.name)
			}

			var cloneHeaders map[string]string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if cloneHeaders == nil {
					cloneHeaders = canonHeaders(r.Header)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(DefaultMockAvailableModels()))
			}))
			defer srv.Close()

			client := geminicode.New(geminicode.Config{
				Endpoint:    srv.URL,
				Project:     geminicode.DefaultProject,
				AccessToken: "test-token",
				HTTPClient:  srv.Client(),
			})
			if err := tc.clone(client); err != nil {
				t.Fatalf("clone %s against the stub: %v", tc.name, err)
			}
			if cloneHeaders == nil {
				t.Fatalf("the clone sent no request for %s", tc.name)
			}

			if diff := headerDiff(refHeaders, cloneHeaders); diff != "" {
				t.Fatalf("request header drift on %s:\n%s\n\n"+
					"Update geminicode's header block and this test together.", tc.name, diff)
			}
			t.Logf("%s headers aligned: %v", tc.name, sortedKeys(refHeaders))
		})
	}
}

// refHeadersForPath finds the exchange the reference sent for a named RPC and
// canonicalises its headers. Nil means the reference never reached that RPC.
func refHeadersForPath(ps *ProxyServer, rpc string) map[string]string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for i := len(ps.exchanges) - 1; i >= 0; i-- {
		e := ps.exchanges[i]
		if e.ClientKey != "agy" || !strings.Contains(e.Path, rpc) {
			continue
		}
		if len(e.Headers) == 0 {
			continue
		}
		h := make(http.Header, len(e.Headers))
		for k, v := range e.Headers {
			h[k] = []string{v}
		}
		return canonHeaders(h)
	}
	return nil
}

// canonHeaders keeps only the headers that describe the client's intent, drops
// the ones that legitimately vary per request, and fills in the ones Go's
// transport adds on its own so both sides are compared on equal terms.
func canonHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for name, vals := range h {
		key := http.CanonicalHeaderKey(name)
		switch key {
		case "Authorization":
			// The value is a live token on each side; the scheme is not.
			if len(vals) > 0 && strings.HasPrefix(vals[0], "Bearer ") {
				out[key] = "Bearer <token>"
			}
		case "Content-Length", "Host", "Connection", "Date", "User-Content-Length":
			// Per-request transport bookkeeping.
		default:
			if len(vals) > 0 {
				out[key] = vals[0]
			}
		}
	}
	// Both transports negotiate gzip; the reference's request shows it because
	// httputil cloned it, the stub's does not because Go only records what the
	// handler saw. Normalise that one away rather than pretending it differs.
	if _, ok := out["Accept-Encoding"]; ok {
		out["Accept-Encoding"] = "<negotiated>"
	}
	return out
}

// headerDiff renders the difference between two canonical header maps, or "".
func headerDiff(ref, clone map[string]string) string {
	var b strings.Builder
	for _, k := range sortedKeys(ref) {
		want, got := ref[k], clone[k]
		if want != got {
			fmt.Fprintf(&b, "  %-18s reference=%q clone=%q\n", k, want, got)
		}
	}
	for _, k := range sortedKeys(clone) {
		if _, ok := ref[k]; !ok {
			fmt.Fprintf(&b, "  %-18s reference=(<absent>) clone=%q\n", k, clone[k])
		}
	}
	return b.String()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestCloneUserAgentIsNotAStaleVersion is the guard that needs no binary: it
// fails on the versions this repository has already shipped by mistake.
func TestCloneUserAgentIsNotAStaleVersion(t *testing.T) {
	got := geminicode.UserAgent()
	for _, stale := range []string{"cli/1.5.3 ", "cli/1.4.4 ", "cli/1.4.7 ", "cli/1.3.5 "} {
		if strings.Contains(got, stale) {
			t.Errorf("UserAgent still names %q: %s", stale, got)
		}
	}
	if !strings.Contains(got, "; cl=") {
		t.Errorf("UserAgent carries no build number: %s", got)
	}
	if !strings.Contains(got, "aidev_client") || !strings.Contains(got, "auth_method=") {
		t.Errorf("UserAgent lost its aidev_client shape: %s", got)
	}
}
