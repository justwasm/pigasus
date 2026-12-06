package tui

// remote_diff_mesh_test.go — /diff over a mesh session.
//
// The invariant this file exists to hold: a mesh session must produce the panel's
// data from the trajectory, and must NOT report "remote agent: no engine" for a
// transport that never had a remote-agent engine to begin with.

import (
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

// TestMeshDiffFoldsFileChangeSteps pins the fold: one row per edited file, with
// the +/- counts taken from the renderer's markers.
func TestMeshDiffFoldsFileChangeSteps(t *testing.T) {
	traj := remotesession.Trajectory{Steps: []remotesession.Step{
		// A user prompt: no path, no diff — must be skipped, not counted as a
		// file named "hello there".
		{Index: 0, Text: "hello there", Output: ""},
		// A command: has output but its Text is a command line, not a URI.
		{Index: 1, Text: "go test ./...", Output: "ok   pkg 1.0s"},
		// Two edits to one file: the later step wins.
		{Index: 2, Text: "file:///w/a.go", Output: "+line one\n+line two\n-old\n context"},
		{Index: 3, Text: "file:///w/b.txt", Output: "+only"},
	}}

	cache := meshDiffFromTrajectory(traj)
	if cache == nil || !cache.loaded {
		t.Fatal("the cache is not marked loaded")
	}
	if got := len(cache.files); got != 2 {
		t.Fatalf("files = %d, want 2 (a.go and b.txt); keys %v", got, diffKeys(cache.files))
	}
	a, ok := cache.files["/w/a.go"]
	if !ok {
		t.Fatalf("a.go missing; keys %v", diffKeys(cache.files))
	}
	if a.added != 2 || a.deleted != 1 {
		t.Errorf("a.go counts = +%d/-%d, want +2/-1", a.added, a.deleted)
	}
	b := cache.files["/w/b.txt"]
	if b.added != 1 || b.deleted != 0 {
		t.Errorf("b.txt counts = +%d/-%d, want +1/-0", b.added, b.deleted)
	}
	if len(cache.codeLines["/w/a.go"]) == 0 {
		t.Error("a.go has no rendered body for the inline view")
	}
}

// TestMeshDiffSkipsDiffHeaders pins that --- / +++ are not counted as a deletion
// and an addition. Over-counting by two per file is the classic way this goes
// wrong.
func TestMeshDiffSkipsDiffHeaders(t *testing.T) {
	traj := remotesession.Trajectory{Steps: []remotesession.Step{
		{Index: 0, Text: "/w/f", Output: "--- a/f\n+++ b/f\n+added\n-removed"},
	}}
	cache := meshDiffFromTrajectory(traj)
	fd := cache.files["/w/f"]
	if fd.added != 1 || fd.deleted != 1 {
		t.Errorf("counts = +%d/-%d, want +1/-1 (headers must not count)", fd.added, fd.deleted)
	}
}

// TestMeshDiffEmptyTrajectoryIsAnEmptyPanel pins the no-turn case: an empty
// result, not an error and not a nil map the panel would have to guard.
func TestMeshDiffEmptyTrajectoryIsAnEmptyPanel(t *testing.T) {
	cache := meshDiffFromTrajectory(remotesession.Trajectory{})
	if cache == nil || !cache.loaded || len(cache.files) != 0 {
		t.Fatalf("empty trajectory gave %+v, want a loaded empty cache", cache)
	}
}

// TestNormaliseFileURI covers the scheme stripping the map keys rely on.
func TestNormaliseFileURI(t *testing.T) {
	cases := map[string]string{
		"file:///w/a.go":      "/w/a.go",
		"/w/a.go":             "/w/a.go",
		"file://host/share/x": "/share/x",
	}
	for in, want := range cases {
		if got := normaliseFileURI(in); got != want {
			t.Errorf("normaliseFileURI(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestLooksLikeFileURI pins the discriminator that keeps prose out of the panel.
func TestLooksLikeFileURI(t *testing.T) {
	yes := []string{"file:///w/a.go", "/w/a.go"}
	no := []string{"hello there", "go test ./...", "", "relative/a.go"}
	for _, s := range yes {
		if !looksLikeFileURI(s) {
			t.Errorf("looksLikeFileURI(%q) = false, want true", s)
		}
	}
	for _, s := range no {
		if looksLikeFileURI(s) {
			t.Errorf("looksLikeFileURI(%q) = true, want false", s)
		}
	}
}

// TestMeshSessionMessagesDoNotClaimTheHostIsEmpty is the point of the message
// change: neither answer may state a fact about the remote host that a mesh
// client cannot know.
func TestMeshSessionMessagesDoNotClaimTheHostIsEmpty(t *testing.T) {
	for name, msg := range map[string]string{
		"/plugin":      remotePluginUnsupported,
		"/permissions": remotePermissionsUnsupported,
	} {
		if strings.Contains(strings.ToLower(msg), "no plugins installed") {
			t.Errorf("%s still claims the host has no plugins", name)
		}
		// The replacement must say which transport works, or it is no more
		// useful than the wrong answer it replaced.
		if !strings.Contains(msg, "--remote-agent") {
			t.Errorf("%s does not name the transport that does support it: %q", name, msg)
		}
		if !strings.Contains(msg, "mesh") {
			t.Errorf("%s does not explain why this session cannot do it: %q", name, msg)
		}
	}
}

// diffKeys lists the cache's paths, for failure messages.
func diffKeys(m map[string]remoteFileDiff) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
