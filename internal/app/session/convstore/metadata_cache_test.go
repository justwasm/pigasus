package convstore_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
)

func storeTestFixture(t *testing.T, ids ...string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "conversations"), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "transcript.db"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	for _, id := range ids {
		if err := os.WriteFile(filepath.Join(dir, "conversations", id+".db"), fixture, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func writeTestCache(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cache", name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	fixtureID = "cafe0000-0000-4000-8000-000000000001"
	otherID   = "cafe0000-0000-4000-8000-000000000009"
)

func TestResolveSelection_FlagExisting(t *testing.T) {
	storeTestFixture(t, fixtureID)
	var warn strings.Builder
	sel := convstore.ResolveSelection(fixtureID, false, "/tmp", &warn)
	if sel.ID != fixtureID || sel.Source != "flag" {
		t.Fatalf("selection = %+v", sel)
	}
	if warn.String() != "" {
		t.Fatalf("unexpected warning: %q", warn.String())
	}
	if sel.Store == nil || sel.Store.ID != fixtureID {
		t.Errorf("store not loaded: %+v", sel.Store)
	}
	if sel.PriorUserTurns != 2 {
		t.Errorf("PriorUserTurns = %d, want 2", sel.PriorUserTurns)
	}
}

func TestResolveSelection_FlagMissing(t *testing.T) {
	storeTestFixture(t, fixtureID)
	var warn strings.Builder
	sel := convstore.ResolveSelection("cafe0000-dead-beef-0000-000000000000", false, "/tmp", &warn)
	if sel.ID != "" || sel.Store != nil {
		t.Fatalf("expected empty selection, got %+v", sel)
	}
	if !strings.Contains(warn.String(), "warning: conversation") {
		t.Errorf("missing warning: %q", warn.String())
	}
}

func TestResolveSelection_ContinueFromCache(t *testing.T) {
	dir := storeTestFixture(t, fixtureID)
	writeTestCache(t, dir, "last_conversations.json", `{"/workspace/demo": "`+fixtureID+`"}`)
	sel := convstore.ResolveSelection("", true, "/workspace/demo", io.Discard)
	if sel.ID != fixtureID || sel.Source != "continue" {
		t.Fatalf("selection = %+v, want %s via continue", sel, fixtureID)
	}
}

func TestResolveSelection_ContinueAncestorFallback(t *testing.T) {
	dir := storeTestFixture(t, fixtureID)
	writeTestCache(t, dir, "last_conversations.json", `{"/workspace": "`+fixtureID+`"}`)
	sel := convstore.ResolveSelection("", true, "/workspace/sub/dir", io.Discard)
	if sel.ID != fixtureID || sel.Source != "continue" {
		t.Fatalf("selection = %+v, want %s via continue", sel, fixtureID)
	}
}

// A truncated id prints the same single warning and nothing else.
//
// 【一手】 This test used to pin a uuid-shape diagnostic and a did-you-mean
// hint. The 1.5.20 reference does neither: `agy -p --conversation cafe0000`
// prints exactly one line (`warning: conversation "cafe0000" not found`, no
// UUID note) and `--conversation <real prefix>` prints the same line rather
// than resolving the prefix. The hints were invented here, so they were
// removed and this test now pins their absence.
func TestResolveSelection_IncompleteIDWarnsOnceAndHintsNothing(t *testing.T) {
	storeTestFixture(t, fixtureID)
	var warn strings.Builder
	// fixtureID is "cafe0000-0000-4000-8000-000000000001".
	// Truncate by 1 character: 35 chars.
	truncated := fixtureID[:len(fixtureID)-1]
	sel := convstore.ResolveSelection(truncated, false, "/tmp", &warn)
	if sel.ID != "" || sel.Store != nil {
		t.Fatalf("expected empty selection, got %+v", sel)
	}

	got := warn.String()
	want := fmt.Sprintf("warning: conversation %q not found\n", truncated)
	if got != want {
		t.Errorf("warning output:\n got %q\nwant %q (no UUID diagnostic, no hint)", got, want)
	}
	for _, invented := range []string{
		"is not a complete UUID",
		"did you mean",
		"matching prefix",
	} {
		if strings.Contains(got, invented) {
			t.Errorf("the reference prints no %q line; got: %s", invented, got)
		}
	}
}

// A prefix of a conversation that exists is NOT resolved: the reference
// reports it not found. Only `agy conversations` subcommands accept prefixes.
//
// 【一手】 2026-11-20, agy 1.5.20: `--conversation 00196fc9` against a store
// where `00196fc9-5c95-4984-9d10-cd5cd7f467e3` exists prints
// `warning: conversation "00196fc9" not found` and starts a new conversation.
func TestResolveSelection_PrefixIsNotResolved(t *testing.T) {
	storeTestFixture(t, fixtureID)
	var warn strings.Builder
	sel := convstore.ResolveSelection(fixtureID[:8], false, "/tmp", &warn)
	if sel.ID != "" || sel.Store != nil {
		t.Fatalf("a prefix must not resolve, got %+v", sel)
	}
	if want := fmt.Sprintf("warning: conversation %q not found\n", fixtureID[:8]); warn.String() != want {
		t.Errorf("warning:\n got %q\nwant %q", warn.String(), want)
	}
}
