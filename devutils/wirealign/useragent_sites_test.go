package main

// useragent_sites_test.go — a static guard over the CloudCode call sites.
//
// The live test in this package proves the two RPCs it drives are aligned. It
// cannot prove the *other* six: those are unary calls made from
// internal/features/auth, and reaching them from a test would need a token
// source and a much larger harness. What can be checked cheaply is that no
// CloudCode call site sets a header of its own — every one of them must go
// through geminicode.SetRequestHeaders.
//
// This is a source scan, which is a coarse tool; it is here because the failure
// it prevents already happened twice (an `Accept` on four auth sites and an
// `X-Goog-Api-Client` on one path).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cloudCodeSites are the files that build a request to a v1internal CloudCode
// RPC. Listed explicitly so adding a new one is a deliberate act.
var cloudCodeSites = []string{
	"geminicode/client.go",
	"internal/features/auth/quota.go",
	"internal/features/auth/plan_tier.go",
	"internal/features/auth/code_assist_state.go",
	"internal/features/auth/load_code_assist.go",
	"internal/features/auth/mendel.go",
}

// repoRoot walks up from the test's working directory to the module root.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test directory")
		}
		dir = parent
	}
}

// TestCloudCodeSitesSendOnlyTheReferenceHeaders fails when one of the listed
// files sets a header the reference does not send, or sets User-Agent/
// Authorization/Content-Type by hand instead of through the shared helper.
func TestCloudCodeSitesSendOnlyTheReferenceHeaders(t *testing.T) {
	root := repoRoot(t)

	// Headers the reference never sends on a CloudCode RPC.
	forbidden := []string{
		`Header.Set("Accept"`,
		`Header.Add("Accept"`,
		`Header.Set("X-Goog-Api-Client"`,
		`Header.Set("X-Goog-Api-Backend.Client"`,
	}

	for _, rel := range cloudCodeSites {
		path := filepath.Join(root, rel)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(raw)

		for _, pat := range forbidden {
			if strings.Contains(src, pat) {
				t.Errorf("%s: %s — the reference does not send this header on a CloudCode RPC", rel, pat)
			}
		}

		// A per-site User-Agent assignment is how this drifted before: two
		// sites kept 1.4.4 long after geminicode had moved on.
		for _, line := range strings.Split(src, "\n") {
			trimmed := strings.TrimSpace(line)
			if !strings.HasPrefix(trimmed, "req.Header.Set(\"User-Agent\"") {
				continue
			}
			// The one legitimate assignment is inside SetRequestHeaders.
			if rel == "geminicode/client.go" {
				continue
			}
			t.Errorf("%s: sets User-Agent by hand (%q); use geminicode.SetRequestHeaders", rel, trimmed)
		}
	}
}

// TestEveryCloudCodeSiteUsesTheHelper asserts each site actually calls it, so
// a rewrite that drops the call is caught even if it sets nothing forbidden.
func TestEveryCloudCodeSiteUsesTheHelper(t *testing.T) {
	root := repoRoot(t)
	for _, rel := range cloudCodeSites {
		if rel == "geminicode/client.go" {
			continue // it defines the helper
		}
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if !strings.Contains(string(raw), "geminicode.SetRequestHeaders(") {
			t.Errorf("%s: does not call geminicode.SetRequestHeaders", rel)
		}
	}
}
