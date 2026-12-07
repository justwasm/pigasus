package rcfrontend

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/procgroup"
)

func TestDebugRoutes(t *testing.T) {
	handler := Handler(Options{CSRFToken: testSecret})
	for _, tc := range []struct {
		path, method string
		status       int
		mime         string
	}{
		{"/debug?conversation=missing&view=requests", "GET", 307, ""},
		{"/debug/", "GET", 200, "text/html"},
		{"/debug/", "HEAD", 200, "text/html"},
		{"/debug/", "POST", 405, "text/plain"},
		{"/debug/assets/app.js", "GET", 200, "text/javascript"},
		{"/debug/assets/runtime.mjs", "GET", 200, "text/javascript"},
		{"/debug/assets/debug.css", "GET", 200, "text/css"},
		{"/debug/assets/vendor/preact-10.26.4.js", "GET", 200, "text/javascript"},
		{"/debug/assets/vendor/preact-hooks-10.26.4.js", "GET", 200, "text/javascript"},
		{"/debug/assets/vendor/htm-3.1.1.js", "GET", 200, "text/javascript"},
		{"/debug/missing", "GET", 404, ""},
		{"/debug/assets/", "GET", 404, ""},
		{"/debug/assets/../index.html", "GET", 404, ""},
		{"/debug/assets/vendor/missing.js", "GET", 404, ""},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req := loopbackPageRequest(tc.path)
			req.Method = tc.method
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.status, rr.Body.String())
			}
			if tc.mime != "" && !strings.HasPrefix(rr.Header().Get("Content-Type"), tc.mime) {
				t.Fatalf("MIME = %q", rr.Header().Get("Content-Type"))
			}
			for key, want := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY"} {
				if rr.Header().Get(key) != want {
					t.Errorf("%s = %q", key, rr.Header().Get(key))
				}
			}
			if tc.method == "HEAD" && rr.Body.Len() != 0 {
				t.Error("HEAD returned a body")
			}
			if tc.status == 307 && rr.Header().Get("Location") != "/debug/?conversation=missing&view=requests" {
				t.Errorf("redirect = %q", rr.Header().Get("Location"))
			}
			if tc.path == "/debug/" && tc.method == "GET" {
				digest := sha256.Sum256([]byte(debugImportMap))
				hash := "'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'"
				csp := rr.Header().Get("Content-Security-Policy")
				if !strings.Contains(csp, hash) || strings.Contains(csp, "unsafe-inline") {
					t.Fatalf("incorrect import map CSP: %s", csp)
				}
				if !strings.Contains(rr.Body.String(), `<script type="importmap">`+debugImportMap+`</script>`) {
					t.Error("import map does not match CSP hash input")
				}
			}
		})
	}
}

func TestDebugPageAuthorization(t *testing.T) {
	handler := DebugHandler(Options{CSRFToken: testSecret})
	for _, token := range []string{"", "wrong", testSecret} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, remotePageRequest("/debug/?token="+token))
		if token == testSecret {
			if rr.Code != 200 || !strings.Contains(rr.Body.String(), testSecret) {
				t.Fatal("authenticated page unavailable")
			}
		} else if rr.Code != 401 || strings.Contains(rr.Body.String(), testSecret) {
			t.Fatal("unauthorized page disclosed secret")
		}
	}
}

// TestDebugBrowser uses the real embedded handler and explicit synthetic API
// evidence, so browser assertions exercise rendering, CSP and actual fetches.
func TestDebugBrowser(t *testing.T) {
	chrome := os.Getenv("DEBUG_CHROME")
	if chrome == "" {
		t.Skip("set DEBUG_CHROME to a Chrome executable for real browser verification")
	}
	handler := DebugHandler(Options{CSRFToken: testSecret})
	mux := http.NewServeMux()
	mux.Handle("/debug/", handler)
	mux.HandleFunc("/__agy/api/diagnostics/v1/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("x-codeium-csrf-token") != testSecret {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"availability":{"status":"error","reason":"fixture token missing"}}`))
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/__agy/api/diagnostics/v1/")
		out := map[string]any{"schemaVersion": "1", "generatedAt": "2026-12-06T14:00:00Z", "revision": "fixture-1", "scope": "process", "availability": map[string]any{"status": "available"}}
		if id := r.URL.Query().Get("conversation"); id != "" && id != "one" && id != "two" {
			w.WriteHeader(404)
			out["availability"] = map[string]any{"status": "error", "reason": "Conversation not found: " + id}
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		switch path {
		case "capabilities":
			out["backend"] = "fixture-local"
			out["views"] = map[string]any{}
		case "conversations":
			out["data"] = map[string]any{"items": []any{map[string]any{"id": "one", "title": "First fixture"}, map[string]any{"id": "two", "title": "Second fixture"}}}
		case "snapshot":
			if r.URL.Query().Get("conversation") == "one" {
				time.Sleep(200 * time.Millisecond)
			}
			out["scope"] = "conversation"
			out["data"] = map[string]any{"summary": map[string]any{"model": "fixture-model-" + r.URL.Query().Get("conversation"), "activeTokens": nil}, "context": map[string]any{"activeEstimate": nil, "providerUsage": nil, "contextWindow": map[string]any{"value": 100000, "provenance": "configured"}}}
		case "prompt":
			out["data"] = map[string]any{"sections": []any{map[string]any{"name": "Captured system", "bodyId": "body-1", "bytes": 48, "truncated": true}}, "tools": []any{}, "history": []any{}}
		case "trajectory":
			out["data"] = map[string]any{"items": []any{map[string]any{"id": "step-1", "summary": "Fixture step", "bodyId": "body-1"}}}
		case "wire":
			// Two conversation calls: the second only appended, so the prefix
			// stays reusable. Field names and shapes mirror the real handler so
			// the rendering assertions test the shipped component, not a guess.
			out["scope"] = "conversation"
			prologue := func() map[string]any {
				return map[string]any{"digest": "aaaa1111", "bytes": 120, "truncated": false}
			}
			out["data"] = map[string]any{
				"conversationId": r.URL.Query().Get("conversation"),
				"turns":          2, "retainedCalls": 2, "total": 2, "scope": "conversation",
				"items": []any{
					map[string]any{"index": 0, "kind": "conversation", "model": "fixture-model-one", "at": "2026-12-06T14:00:00Z", "invocation": 1, "system": prologue(), "tools": prologue(), "truncated": false,
						"messages": []any{map[string]any{"index": 0, "role": "user", "digest": "cccc3333", "bytes": 10, "truncated": false}}},
					map[string]any{"index": 1, "kind": "conversation", "model": "fixture-model-one", "at": "2026-12-06T14:00:05Z", "invocation": 3, "system": prologue(), "tools": prologue(), "truncated": false,
						"messages": []any{map[string]any{"index": 0, "role": "user", "digest": "cccc3333", "bytes": 10, "truncated": false}, map[string]any{"index": 1, "role": "assistant", "digest": "dddd4444", "bytes": 20, "truncated": false}, map[string]any{"index": 2, "role": "user", "digest": "eeee5555", "bytes": 10, "truncated": false}},
						"change":   map[string]any{"cachePrefix": "reusable", "reason": "earlier messages are unchanged and this call only appended", "appendOnly": true, "systemChanged": false, "toolsChanged": false, "prefixMessages": 1, "reusablePrefixMessages": 1, "prevMessages": 1, "nextMessages": 3, "addedMessages": 2, "firstDivergentMessage": nil}},
				},
				"measurement": map[string]any{"messages": "fixture"},
				"limits":      map[string]any{"retainedCalls": 64},
			}
		case "requests":
			out["data"] = map[string]any{"items": []any{map[string]any{"id": "generation-1:1", "method": "POST", "url": "https://fixture.invalid/llm", "status": 200}}, "statistics": map[string]any{"ttft": nil}}
		case "logs":
			out["data"] = map[string]any{"items": []any{map[string]any{"id": "line-1", "level": "INFO", "message": "Fixture log entry"}}}
		case "body":
			out["data"] = map[string]any{"text": "<img src=x onerror=\"globalThis.pwned=true\">\n{\"secret\":\"fixture only\"}", "truncated": true}
		case "requests/generation-1:1":
			out["data"] = map[string]any{"requestBody": "<script>globalThis.pwned=true</script>", "responseBody": "fixture response", "responseTruncated": true}
		default:
			w.WriteHeader(404)
			out["availability"] = map[string]any{"status": "error", "reason": "Unknown fixture endpoint: " + path}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("DEBUG_BROWSER_VERBOSE") != "" {
			t.Logf("fixture received %s %s", r.Method, r.URL.Path)
		}
		mux.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "debug/tests/browser.mjs")
	procgroup.Set(cmd)
	cmd.Cancel = func() error { return procgroup.Kill(cmd) }
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "DEBUG_TEST_URL="+server.URL+"/debug/?token="+testSecret)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser integration: %v\n%s", err, output)
	}
	fmt.Fprint(os.Stdout, string(output))
}

// TestDebugVendorManifest pins provenance hashes against embedded bytes; runtime
// never acquires dependencies, even when the network is unavailable.
func TestDebugVendorManifest(t *testing.T) {
	var manifest struct {
		Packages []struct {
			Name, Version, License, Source, SHA256 string
			Files                                  []struct{ Source, Path, SHA256 string }
		}
	}
	raw, err := debugFiles.ReadFile("debug/assets/vendor/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Packages) != 2 {
		t.Fatal("expected exactly two pinned upstream packages")
	}
	for _, pkg := range manifest.Packages {
		if !strings.HasPrefix(pkg.Source, "https://registry.npmjs.org/") || len(pkg.SHA256) != 64 || pkg.Version == "" || pkg.License == "" {
			t.Fatalf("incomplete source provenance: %+v", pkg)
		}
		for _, file := range pkg.Files {
			body, err := debugFiles.ReadFile("debug/assets/vendor/" + file.Path)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(body)
			if hex.EncodeToString(sum[:]) != file.SHA256 {
				t.Errorf("vendored %s no longer matches pinned source", file.Path)
			}
			if strings.HasSuffix(file.Path, ".js") && (strings.Contains(string(body), "from\"https:") || strings.Contains(string(body), "from 'https:")) {
				t.Errorf("external runtime import: %s", file.Path)
			}
		}
	}
}
