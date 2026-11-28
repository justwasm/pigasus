package trust

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests pin the trust policy's two halves: what counts as trusted
// (registry.go) and what the startup gate does with that answer (prompt.go).
//
// The policy is a security boundary, so the assertions are about decisions,
// not about the settings file's shape: a path is trusted or it is not, the
// gate prompts or it does not. Every test isolates its settings file through
// OPENAGY_DATA_DIR, so the developer's real ~/.gemini/antigravity-cli is never
// read or written.

// isolate points the settings file at a fresh directory, so the test owns
// settings.json. It returns that directory.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("OPENAGY_DATA_DIR", dir)
	return dir
}

// seedSettings writes a settings.json holding the given trusted list beside
// whatever other fields the test needs.
func seedSettings(t *testing.T, dataDir string, raw string) {
	t.Helper()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dataDir, "settings.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
}

// --- IsWorkspaceTrusted: the read half ---

func TestUntrustedWhenSettingsMissing(t *testing.T) {
	isolate(t)
	// A fresh install has no settings.json. The gate must not treat a read
	// failure as trust, so this answers (false, nil) rather than an error.
	got, err := IsWorkspaceTrusted("/some/workspace")
	if err != nil {
		t.Fatalf("a missing settings file must not be an error: %v", err)
	}
	if got {
		t.Error("a missing settings file reported the workspace trusted")
	}
}

func TestTrustedWhenListed(t *testing.T) {
	dir := t.TempDir()
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"trustedWorkspaces":["`+dir+`"]}`)

	got, err := IsWorkspaceTrusted(dir)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if !got {
		t.Error("a listed workspace reported untrusted")
	}
}

func TestUntrustedWhenNotListed(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"trustedWorkspaces":["`+other+`"]}`)

	got, err := IsWorkspaceTrusted(dir)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if got {
		t.Error("an unlisted workspace reported trusted")
	}
}

// TestATrustedParentDoesNotTrustItsChildren pins the policy the doc spells out:
// the comparison is exact, so trusting /a does not trust /a/b. The reference
// adds each session cwd individually and never their parents, and a gate that
// walked upward would silently widen the boundary.
func TestATrustedParentDoesNotTrustItsChildren(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"trustedWorkspaces":["`+parent+`"]}`)

	got, err := IsWorkspaceTrusted(child)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if got {
		t.Error("a child of a trusted folder was trusted; the comparison must be exact")
	}
}

// TestATrustedChildDoesNotTrustItsParent is the other direction, and the one
// that matters more: a narrow grant must not widen to its parent.
func TestATrustedChildDoesNotTrustItsParent(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"trustedWorkspaces":["`+child+`"]}`)

	got, err := IsWorkspaceTrusted(parent)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if got {
		t.Error("the parent of a trusted folder was trusted")
	}
}

// TestCorruptSettingsIsUntrustedNotAnError records the fail-closed choice: a
// settings file that will not parse means "we cannot know", and the safe
// answer is to show the dialog rather than to trust or to abort startup.
func TestCorruptSettingsIsUntrustedNotAnError(t *testing.T) {
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{not json at all`)

	got, err := IsWorkspaceTrusted("/some/workspace")
	if err != nil {
		t.Fatalf("a corrupt settings file must not surface an error: %v", err)
	}
	if got {
		t.Error("a corrupt settings file reported the workspace trusted")
	}
}

// TestBOMInSettingsIsStripped covers the file a Windows editor writes. Without
// stripping, json.Unmarshal fails and a trusted workspace would re-prompt on
// every launch.
func TestBOMInSettingsIsStripped(t *testing.T) {
	dir := t.TempDir()
	dataDir := isolate(t)
	seedSettings(t, dataDir, "\ufeff"+`{"trustedWorkspaces":["`+dir+`"]}`)

	got, err := IsWorkspaceTrusted(dir)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if !got {
		t.Error("a BOM'd settings file lost its trusted list")
	}
}

// TestSymlinkedPathIsTrustedUnderBothSpellings covers the macOS /tmp case the
// doc names: /tmp/foo and /private/tmp/foo are one directory, so trusting one
// has to trust the other.
func TestSymlinkedPathIsTrustedUnderBothSpellings(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"trustedWorkspaces":["`+link+`"]}`)

	for _, p := range []string{link, real} {
		got, err := IsWorkspaceTrusted(p)
		if err != nil {
			t.Fatalf("IsWorkspaceTrusted(%q): %v", p, err)
		}
		if !got {
			t.Errorf("IsWorkspaceTrusted(%q) = false; a symlink and its target are one folder", p)
		}
	}
}

// TestUntraversablePathFallsBackToClean covers the documented fallback: a path
// that does not exist yet cannot be resolved, so the comparison falls back to
// filepath.Clean rather than failing.
func TestUntraversablePathFallsBackToClean(t *testing.T) {
	base := t.TempDir()
	missing := filepath.Join(base, "not-created-yet")
	dataDir := isolate(t)
	// The stored entry carries a redundant separator, which Clean removes.
	seedSettings(t, dataDir, `{"trustedWorkspaces":["`+base+`//not-created-yet"]}`)

	got, err := IsWorkspaceTrusted(missing)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if !got {
		t.Error("a not-yet-existing path did not match its Clean-ed form")
	}
}

// --- AddTrustedWorkspace: the write half ---

func TestAddCreatesTheFileWhenMissing(t *testing.T) {
	isolate(t)
	dir := t.TempDir()

	if err := AddTrustedWorkspace(dir); err != nil {
		t.Fatalf("AddTrustedWorkspace on a fresh install: %v", err)
	}
	got, err := IsWorkspaceTrusted(dir)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if !got {
		t.Error("the workspace was added but does not read back trusted")
	}
}

func TestAddIsIdempotent(t *testing.T) {
	isolate(t)
	dir := t.TempDir()

	for i := 0; i < 3; i++ {
		if err := AddTrustedWorkspace(dir); err != nil {
			t.Fatalf("AddTrustedWorkspace #%d: %v", i+1, err)
		}
	}
	list := LoadTrustedWorkspaces()
	if len(list) != 1 {
		t.Errorf("trustedWorkspaces has %d entries after three adds, want 1: %v", len(list), list)
	}
}

// TestAddPreservesTheOtherFields pins the "preserving every other field" claim:
// the settings file carries the user's model, permissions and colour scheme,
// and a trust write must not drop them.
func TestAddPreservesTheOtherFields(t *testing.T) {
	dir := t.TempDir()
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"colorScheme":"light","model":"opus","historySize":42}`)

	if err := AddTrustedWorkspace(dir); err != nil {
		t.Fatalf("AddTrustedWorkspace: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dataDir, "settings.json"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("settings.json is not JSON: %v", err)
	}
	for key, want := range map[string]any{
		"colorScheme": "light",
		"model":       "opus",
		"historySize": float64(42),
	} {
		if m[key] != want {
			t.Errorf("%s = %v, want %v (a trust write dropped it)", key, m[key], want)
		}
	}
	if _, ok := m["trustedWorkspaces"]; !ok {
		t.Error("trustedWorkspaces was not written")
	}
}

// TestAddKeepsExistingEntries covers the /add-dir case: a second directory must
// append, not replace.
func TestAddKeepsExistingEntries(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	isolate(t)

	if err := AddTrustedWorkspace(first); err != nil {
		t.Fatalf("add first: %v", err)
	}
	if err := AddTrustedWorkspace(second); err != nil {
		t.Fatalf("add second: %v", err)
	}

	list := LoadTrustedWorkspaces()
	if len(list) != 2 {
		t.Fatalf("got %d entries, want 2: %v", len(list), list)
	}
	if list[0] != first || list[1] != second {
		t.Errorf("order changed: %v", list)
	}
}

// TestAddRecoversFromACorruptFile: the TUI's accept handler must not fail
// silently on a file it cannot parse, or the next launch would re-prompt
// forever. The write replaces the unusable content with a usable map.
func TestAddRecoversFromACorruptFile(t *testing.T) {
	dir := t.TempDir()
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{broken`)

	if err := AddTrustedWorkspace(dir); err != nil {
		t.Fatalf("AddTrustedWorkspace on a corrupt file: %v", err)
	}
	got, err := IsWorkspaceTrusted(dir)
	if err != nil {
		t.Fatalf("IsWorkspaceTrusted: %v", err)
	}
	if !got {
		t.Error("the workspace was not persisted over a corrupt file")
	}
}

// TestAddSkipsNonStringEntriesInAnExistingList: the array is read from a file a
// user may have edited, so a hand-written number or object must not break the
// append.
func TestAddSkipsNonStringEntriesInAnExistingList(t *testing.T) {
	dir := t.TempDir()
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"trustedWorkspaces":["/keep/me",42,{"x":1}]}`)

	if err := AddTrustedWorkspace(dir); err != nil {
		t.Fatalf("AddTrustedWorkspace: %v", err)
	}
	list := LoadTrustedWorkspaces()
	if len(list) != 2 {
		t.Fatalf("got %v, want the string entry kept and the new one appended", list)
	}
	if list[0] != "/keep/me" || list[1] != dir {
		t.Errorf("list = %v, want [/keep/me %s]", list, dir)
	}
}

// --- LoadTrustedWorkspaces ---

func TestLoadReturnsNilForMissingFile(t *testing.T) {
	isolate(t)
	if got := LoadTrustedWorkspaces(); got != nil {
		t.Errorf("LoadTrustedWorkspaces on a fresh install = %v, want nil", got)
	}
}

func TestLoadReturnsNilForCorruptFile(t *testing.T) {
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{broken`)
	if got := LoadTrustedWorkspaces(); got != nil {
		t.Errorf("LoadTrustedWorkspaces on a corrupt file = %v, want nil", got)
	}
}

func TestLoadReturnsTheListVerbatim(t *testing.T) {
	dataDir := isolate(t)
	seedSettings(t, dataDir, `{"trustedWorkspaces":["/a","/b"]}`)
	got := LoadTrustedWorkspaces()
	if len(got) != 2 || got[0] != "/a" || got[1] != "/b" {
		t.Errorf("LoadTrustedWorkspaces = %v, want [/a /b]", got)
	}
}

// --- RunTrustPrompt: what counts as consent ---

func TestRunTrustPromptAccepts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"lowercase y", "y"},
		{"uppercase Y", "Y"},
		{"carriage return", "\r"},
		{"newline", "\n"},
		{"space", " "},
		{"digit one", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := RunTrustPrompt("/tmp/ws", strings.NewReader(tc.input), &out)
			if err != nil {
				t.Fatalf("RunTrustPrompt: %v", err)
			}
			if got != Accept {
				t.Errorf("input %q gave %v, want Accept", tc.input, got)
			}
		})
	}
}

// TestRunTrustPromptDeniesEverythingElse is the security-relevant list: any
// other byte is a refusal, including the "n" the dialog offers and a bare EOF.
// A default that accepted an unrecognised key would be a gate that opens when
// the user meant to close it.
func TestRunTrustPromptDeniesEverythingElse(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"lowercase n", "n"},
		{"uppercase N", "N"},
		{"escape", "\x1b"},
		{"digit zero", "0"},
		{"digit two", "2"},
		{"arbitrary letter", "q"},
		{"empty input (EOF)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := RunTrustPrompt("/tmp/ws", strings.NewReader(tc.input), &out)
			if err != nil {
				t.Fatalf("RunTrustPrompt: %v", err)
			}
			if got != Deny {
				t.Errorf("input %q gave %v, want Deny", tc.input, got)
			}
		})
	}
}

// TestRunTrustPromptOnlyReadsOneByte: the dialog is a single keystroke, so a
// trailing newline from the terminal must not be consumed as a second answer.
func TestRunTrustPromptOnlyReadsOneByte(t *testing.T) {
	var out bytes.Buffer
	got, err := RunTrustPrompt("/tmp/ws", strings.NewReader("y\nn"), &out)
	if err != nil {
		t.Fatalf("RunTrustPrompt: %v", err)
	}
	if got != Accept {
		t.Errorf("got %v, want Accept from the first byte", got)
	}
}

// --- RenderTrustPrompt: the dialog's content ---

func TestRenderTrustPromptNamesTheFolder(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	if err := RenderTrustPrompt(dir, &out); err != nil {
		t.Fatalf("RenderTrustPrompt: %v", err)
	}
	s := out.String()

	if !strings.Contains(s, "Trust this folder?") {
		t.Errorf("the dialog does not ask the question:\n%s", s)
	}
	// The user has to see which folder they are trusting.
	if !strings.Contains(s, dir) {
		t.Errorf("the dialog does not name %q:\n%s", dir, s)
	}
	// "Esc/n = exit" is the promise that refusing is available.
	if !strings.Contains(s, "Esc/n") {
		t.Errorf("the dialog does not offer the refusal:\n%s", s)
	}
}

// TestRenderTrustPromptAbbreviatesHome keeps a long path readable: a folder
// under $HOME renders with ~, the way the reference's dialog does.
func TestRenderTrustPromptAbbreviatesHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory")
	}
	var out bytes.Buffer
	if err := RenderTrustPrompt(home, &out); err != nil {
		t.Fatalf("RenderTrustPrompt: %v", err)
	}
	s := out.String()
	if !strings.Contains(s, "~") {
		t.Errorf("a path under $HOME was not abbreviated:\n%s", s)
	}
	// The absolute home path must not appear verbatim beside the ~ form.
	if strings.Contains(s, home+"/") {
		t.Errorf("the dialog carries both the ~ form and the absolute path:\n%s", s)
	}
}

// --- Gate: which of the three routes skip the prompt ---

// gateFlags builds a FlagSet with the --trust-cwd hook declared, optionally set.
func gateFlags(t *testing.T, set bool) *flag.FlagSet {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.Bool("trust-cwd", false, "test hook")
	if set {
		if err := fs.Parse([]string{"--trust-cwd"}); err != nil {
			t.Fatalf("parse: %v", err)
		}
	}
	return fs
}

func TestGateSkipsPromptWhenTrustCwdFlagIsSet(t *testing.T) {
	isolate(t)
	_, skip, err := Gate(gateFlags(t, true))
	if err != nil {
		t.Fatalf("Gate: %v", err)
	}
	if !skip {
		t.Error("--trust-cwd did not skip the prompt")
	}
}

func TestGatePromptsWhenFlagIsDeclaredButUnset(t *testing.T) {
	isolate(t)
	t.Setenv("OPENAGY_TRUST", "")
	_, skip, err := Gate(gateFlags(t, false))
	if err != nil {
		t.Fatalf("Gate: %v", err)
	}
	if skip {
		t.Error("a declared-but-unset flag skipped the prompt")
	}
}

// TestGateSkipsPromptForABooleanEnvValue covers the four spellings the env hook
// accepts.
func TestGateSkipsPromptForABooleanEnvValue(t *testing.T) {
	for _, v := range []string{"1", "true", "always", "all", "TRUE", "Always"} {
		t.Run(v, func(t *testing.T) {
			isolate(t)
			t.Setenv("OPENAGY_TRUST", v)
			_, skip, err := Gate(gateFlags(t, false))
			if err != nil {
				t.Fatalf("Gate: %v", err)
			}
			if !skip {
				t.Errorf("OPENAGY_TRUST=%q did not skip the prompt", v)
			}
		})
	}
}

// TestGateEnvAcceptsAParentPath pins the prefix rule the env hook applies: a
// path grant covers the tree under it. This is deliberately wider than the
// settings list, and the test records that difference rather than asserting one
// rule for both.
func TestGateEnvAcceptsAParentPath(t *testing.T) {
	isolate(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(cwd)
	t.Setenv("OPENAGY_TRUST", parent)

	_, skip, gErr := Gate(gateFlags(t, false))
	if gErr != nil {
		t.Fatalf("Gate: %v", gErr)
	}
	if !skip {
		t.Errorf("OPENAGY_TRUST=%q (a parent of the cwd) did not skip the prompt", parent)
	}
}

// TestGateEnvRejectsAnUnrelatedPath is the other half: a grant for a directory
// the cwd is not under must not skip.
func TestGateEnvRejectsAnUnrelatedPath(t *testing.T) {
	isolate(t)
	t.Setenv("OPENAGY_TRUST", filepath.Join(t.TempDir(), "elsewhere"))

	_, skip, err := Gate(gateFlags(t, false))
	if err != nil {
		t.Fatalf("Gate: %v", err)
	}
	if skip {
		t.Error("an unrelated OPENAGY_TRUST path skipped the prompt")
	}
}

// TestGateEnvRejectsAPrefixThatIsNotASeparatorBoundary: /a/bc must not count as
// "under" /a/b. A bare HasPrefix would say it does.
func TestGateEnvRejectsAPrefixThatIsNotASeparatorBoundary(t *testing.T) {
	base := t.TempDir()
	granted := filepath.Join(base, "b")
	decoy := filepath.Join(base, "bc")
	if err := os.MkdirAll(granted, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(decoy, 0o755); err != nil {
		t.Fatal(err)
	}

	// Probe the comparison the way Gate does, on the two paths directly.
	if cleanGranted, cleanDecoy := canonicalisePath(granted), canonicalisePath(decoy); cleanDecoy == cleanGranted ||
		strings.HasPrefix(cleanDecoy, cleanGranted+string(filepath.Separator)) {
		t.Errorf("/a/bc was treated as under /a/b: %q vs %q", cleanDecoy, cleanGranted)
	}
}

func TestGateSkipsPromptWhenSettingsListTheWorkspace(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dataDir := isolate(t)
	t.Setenv("OPENAGY_TRUST", "")
	seedSettings(t, dataDir, `{"trustedWorkspaces":["`+canonicalisePath(cwd)+`"]}`)

	_, skip, gErr := Gate(gateFlags(t, false))
	if gErr != nil {
		t.Fatalf("Gate: %v", gErr)
	}
	if !skip {
		t.Error("a listed workspace did not skip the prompt")
	}
}

// TestGatePromptsForAnUnlistedWorkspace is the default path: no flag, no env,
// not in the list.
func TestGatePromptsForAnUnlistedWorkspace(t *testing.T) {
	isolate(t)
	t.Setenv("OPENAGY_TRUST", "")

	_, skip, err := Gate(gateFlags(t, false))
	if err != nil {
		t.Fatalf("Gate: %v", err)
	}
	if skip {
		t.Error("an untrusted, unflaggged workspace skipped the prompt")
	}
}

// TestGateReturnsTheCanonicalCwd: the caller persists what Gate returns, so it
// has to be the canonical form or the next launch would compare a different
// string.
func TestGateReturnsTheCanonicalCwd(t *testing.T) {
	isolate(t)
	t.Setenv("OPENAGY_TRUST", "")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, _, gErr := Gate(gateFlags(t, false))
	if gErr != nil {
		t.Fatalf("Gate: %v", gErr)
	}
	if got != canonicalisePath(cwd) {
		t.Errorf("Gate returned %q, want the canonical %q", got, canonicalisePath(cwd))
	}
}

func TestGateHandlesANilFlagSet(t *testing.T) {
	isolate(t)
	t.Setenv("OPENAGY_TRUST", "")
	// A nil FlagSet means "no flags to consult"; that must not panic.
	if _, _, err := Gate(nil); err != nil {
		t.Fatalf("Gate(nil): %v", err)
	}
}

// TestGateIsFailClosedWhenTheReadFails is the security assertion that matters
// most. If the trust list cannot be read, the gate must show the dialog rather
// than answer "trusted".
func TestGateIsFailClosedWhenTheReadFails(t *testing.T) {
	// A directory where settings.json should be: ReadFile fails with
	// something that is neither IsNotExist nor a parse error.
	dataDir := isolate(t)
	if err := os.MkdirAll(filepath.Join(dataDir, "settings.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAGY_TRUST", "")

	_, skip, err := Gate(gateFlags(t, false))
	if err == nil {
		t.Fatal("a settings path that cannot be read as a file did not surface an error")
	}
	if skip {
		t.Error("the gate skipped the prompt on a read failure; it must fail closed")
	}
}

// failingWriter fails every write, standing in for a closed stdout.
type failingWriter struct{}

func (failingWriter) Write(p []byte) (int, error) {
	return 0, os.ErrClosed
}

// TestRunTrustPromptPropagatesARenderFailure: if the dialog cannot be drawn the
// caller must learn that, not receive a decision the user never made.
func TestRunTrustPromptPropagatesARenderFailure(t *testing.T) {
	got, err := RunTrustPrompt("/tmp/ws", strings.NewReader("y"), failingWriter{})
	if err == nil {
		t.Fatal("a failed render did not surface an error")
	}
	if got != Deny {
		t.Errorf("got %v on a failed render, want Deny", got)
	}
}

// TestRenderTrustPromptPropagatesAWriteFailure covers RenderTrustPrompt's own
// error return, which RunTrustPrompt's check depends on.
func TestRenderTrustPromptPropagatesAWriteFailure(t *testing.T) {
	if err := RenderTrustPrompt("/tmp/ws", failingWriter{}); err == nil {
		t.Error("RenderTrustPrompt ignored a write failure")
	}
}

// --- Result's zero value ---

// TestZeroResultIsNotAccept: Deny is 2 and Accept is 1, so the zero Result is
// neither. That is worth knowing before someone returns a bare Result{} on an
// error path and reads it as consent.
func TestZeroResultIsNotAccept(t *testing.T) {
	var zero Result
	if zero == Accept {
		t.Error("the zero Result equals Accept; an uninitialised value would read as consent")
	}
}
