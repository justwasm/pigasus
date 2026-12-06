package geminicode

import (
	"net/http"
	"sort"
	"strings"
	"testing"
)

// TestSetRequestHeadersWritesExactlyTheReferenceSet pins the header builder to
// the capture: the reference sends Content-Type, Authorization, User-Agent (and
// the transport adds Accept-Encoding and Content-Length) — nothing else.
//
// 【一手】 2026-12-06, agy 1.5.25 against wirealign's mock, one header set
// across all eight RPCs it calls:
//
//	Accept-Encoding=gzip | Authorization=<token> | Content-Length=<len> |
//	Content-Type=application/json | User-Agent=antigravity/cli/1.5.25 (…)
//
// The two names this repository used to add — `Accept` and
// `X-Goog-Api-Client` — were drift. This test fails if either comes back.
func TestSetRequestHeadersWritesExactlyTheReferenceSet(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1internal:loadCodeAssist", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	SetRequestHeaders(req, "test-token")

	var got []string
	for name := range req.Header {
		got = append(got, http.CanonicalHeaderKey(name))
	}
	sort.Strings(got)

	want := []string{"Authorization", "Content-Type", "User-Agent"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("header names = %v\nwant %v\n\n"+
			"The reference sends only these three; Accept-Encoding and Content-Length "+
			"come from the transport. Adding a fourth name here is drift.", got, want)
	}
	if v := req.Header.Get("User-Agent"); v != UserAgent() {
		t.Errorf("User-Agent = %q, want %q", v, UserAgent())
	}
	if v := req.Header.Get("Authorization"); v != "Bearer test-token" {
		t.Errorf("Authorization = %q", v)
	}
}

// TestSetRequestHeadersLeavesNoStaleAccept is the narrow regression: `Accept`
// was set by four CloudCode call sites long after the reference had stopped
// sending it.
func TestSetRequestHeadersLeavesNoStaleAccept(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://example.invalid/x", nil)
	// A caller that already set Accept must not keep it.
	req.Header.Set("Accept", "application/json")
	SetRequestHeaders(req, "tok")
	if got := req.Header.Get("Accept"); got != "" {
		t.Errorf("Accept survived: %q", got)
	}
	if got := req.Header.Get("X-Goog-Api-Client"); got != "" {
		t.Errorf("X-Goog-Api-Client was written: %q", got)
	}
}

// TestRequestHeaderNamesMatchesTheBuilder keeps the exported name list honest:
// it is what the wirealign test compares the reference against.
func TestRequestHeaderNamesMatchesTheBuilder(t *testing.T) {
	names := RequestHeaderNames()
	sort.Strings(names)
	want := []string{"Accept-Encoding", "Authorization", "Content-Length", "Content-Type", "User-Agent"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("RequestHeaderNames() = %v, want %v", names, want)
	}
}

// TestTokenlessRequestOmitsAuthorization pins the loadCodeAssist-before-login
// shape: no token, no header (rather than "Bearer ").
func TestTokenlessRequestOmitsAuthorization(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://example.invalid/x", nil)
	SetRequestHeaders(req, "")
	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("Authorization = %q, want absent", got)
	}
}
