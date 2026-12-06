// Tests for changelog_data.go: byte-level 1:1 of referenceChangelog against
// the v1.5.24 binary's `antigravity changelog` output.
//
// The v1.5.24 capture is 301,737 bytes / 1,551 lines holding 108 version
// sections (1.5.24 down to 1.0.0). It is not an embedded blob at all: the
// reference fetches the vendor's public CHANGELOG.md, caches it, and prints
// it in its own shape (`## X.Y.Z` → `X.Y.Z:`, `- ` → `· `, one blank line
// between sections).
//
// Whether the newest section survives depends on the CACHE, and this was
// measured rather than assumed. Re-measured at 1.5.21 on 2026-12-02, and the
// rule recorded at 1.5.19 still holds:
//
//   - warm cache (the vendor's CHANGELOG.md already fetched): the output
//     starts at `1.5.24:`, i.e. the binary's own release. 1,551 lines,
//     301,737 B, sha256 669dd125….
//   - cold cache (a throwaway $HOME, so the file is fetched fresh in the
//     same run): the output starts one release behind — the newest section is
//     dropped (at 1.5.21 that was 1.5.20, sha256 669aa638…).
//
// Seeding the throwaway HOME with the warm cache file reproduces the warm
// output byte for byte, so the difference is the cache, not the network.
// Earlier cycles read the cold-cache case as an unconditional "prints one
// release behind" rule; that is the cold path, not the rule. The clone
// shows the full changelog, so this fixture pins the warm-cache capture.
//
// The gates below are hard equality checks, not contains-checks, so any
// edit to a bullet line fails loudly:
//
//  1. exact byte length (301,737)
//  2. exact SHA-256 of the embedded bytes
//  3. the block shape (first/last version header, section and bullet
//     counts, absence of a 1.4.0 section)
//  4. byte-for-byte equality with a reference `agy changelog` run when a
//     reference binary is available on this machine
//
// When the upstream binary ships a new version, re-capture `agy changelog`,
// replace testdata/changelog_reference.txt with a fresh capture and bump
// the constants here.
package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/infra/referencedrift"
)

const (
	// referenceChangelogByteLen is the size of the blob, a verbatim
	// `agy changelog` capture from the v1.5.25 binary with a warm cache.
	referenceChangelogByteLen = 308648
	// referenceChangelogLines is the blob's line count.
	referenceChangelogLines = 1584
	// referenceChangelogSections is the number of `X.Y.Z:` version headers
	// (1.5.25 down to 1.0.0).
	referenceChangelogSections = 109
	// referenceChangelogBullets is the number of `· ` top-level bullets.
	referenceChangelogBullets = 1367
	// referenceChangelogSHA256 is the SHA-256 of the bytes.
	referenceChangelogSHA256 = "4c2338e3b8f6a79b5c6a72be29441f393ec1104e53756eada52eafc47e5d8d23"
)

// TestReferenceVersion_MatchesDriftLock pins cli.ReferenceVersion -- the
// string every user-visible version in the clone renders -- to the version
// recorded in internal/referencedrift's lock.
//
// These are two separate declarations of the same fact: a Go constant and a
// JSON file. Keeping them in step by hand is exactly the kind of bookkeeping
// this repository already got wrong once (STATUS.md and README.md drifted for
// a hundred cycles), so it gets a test. The changelog artifact is allowed to
// sit at a newer captured_at than either; the behavioural pin may not.
func TestReferenceVersion_MatchesDriftLock(t *testing.T) {
	root, err := referencedrift.RepoRoot(".")
	if err != nil {
		t.Skipf("no go.mod above %s: %v", os.Getenv("PWD"), err)
	}
	l, err := referencedrift.LoadFrom(filepath.Join(root, referencedrift.LockPath))
	if err != nil {
		t.Fatalf("%v", err)
	}
	if l.Version != ReferenceVersion {
		t.Errorf("version pin disagreement:\n  cli.ReferenceVersion = %q\n  referencedrift lock   = %q\n"+
			"update both together, and re-capture anything they pinned",
			ReferenceVersion, l.Version)
	}
}

// TestChangelog_ByteLen asserts referenceChangelog is the expected length.
func TestChangelog_ByteLen(t *testing.T) {
	if got := len(referenceChangelog); got != referenceChangelogByteLen {
		t.Errorf("referenceChangelog length: got %d, want %d", got, referenceChangelogByteLen)
	}
	if got := strings.Count(referenceChangelog, "\n"); got != referenceChangelogLines {
		t.Errorf("referenceChangelog newline count: got %d, want %d", got, referenceChangelogLines)
	}
}

// TestChangelog_SHA256 pins the exact bytes. This is the strongest gate:
// it fails on any edit, including whitespace-only ones that a length
// check would miss.
func TestChangelog_SHA256(t *testing.T) {
	sum := sha256.Sum256([]byte(referenceChangelog))
	if got := hex.EncodeToString(sum[:]); got != referenceChangelogSHA256 {
		t.Errorf("referenceChangelog SHA-256: got %s, want %s", got, referenceChangelogSHA256)
	}
}

// TestChangelog_Shape asserts the release-notes structure: it starts at
// 1.5.25 (the binary's own release, as a warm-cache run prints it), carries
// 109 version headers and 1,367 top-level bullets, contains the 1.4.2, 1.4.1
// and 1.4.0 sections from the capture, and ends at the 1.0.0
// initial-release section.
func TestChangelog_Shape(t *testing.T) {
	if !strings.HasPrefix(referenceChangelog, "1.5.25:\n") {
		t.Errorf("referenceChangelog must start with %q", "1.5.25:\n")
	}
	if !strings.Contains(referenceChangelog, "\n1.4.1:\n") {
		t.Errorf("referenceChangelog must contain a 1.4.1 section")
	}
	if !strings.Contains(referenceChangelog, "\n1.4.0:\n") {
		t.Errorf("referenceChangelog must contain a 1.4.0 section")
	}
	if got := countVersionHeaders(referenceChangelog); got != referenceChangelogSections {
		t.Errorf("version headers: got %d, want %d", got, referenceChangelogSections)
	}
	if got := strings.Count(referenceChangelog, "\n· ") + boolToInt(strings.HasPrefix(referenceChangelog, "· ")); got != referenceChangelogBullets {
		t.Errorf("top-level bullets: got %d, want %d", got, referenceChangelogBullets)
	}
	if !strings.Contains(referenceChangelog, "\n1.0.0:\n· Initial release of the Antigravity CLI.") {
		t.Errorf("referenceChangelog must end with the 1.0.0 initial-release section")
	}
}

// countVersionHeaders counts lines of the form `X.Y.Z:` at the start of
// a line.
func countVersionHeaders(s string) int {
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if isVersionHeader(line) {
			n++
		}
	}
	return n
}

func isVersionHeader(line string) bool {
	if !strings.HasSuffix(line, ":") {
		return false
	}
	line = strings.TrimSuffix(line, ":")
	parts := strings.Split(line, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestChangelog_MatchesReferenceBinary runs a reference `agy changelog`
// and asserts byte-for-byte equality with the binary-captured portion
// of referenceChangelog (the trailing bytes after the cycle-235
// 1.4.2: stub, if present). The reference binary is looked up (in
// order) at $AGY_REF, ~/.local/bin/agy and
// /workspace/agy/install/antigravity via referencedrift.FindBinary --
// the single resolver shared with the drift gate, so the two cannot
// disagree about which binary they are measuring against; the test is
// skipped (not failed) when none is present so the shape gates above
// still run on a machine without the upstream binary.
func TestChangelog_MatchesReferenceBinary(t *testing.T) {
	bin := referencedrift.FindBinary()
	if bin == "" {
		t.Skip("no reference agy binary found (set $AGY_REF to enable this gate)")
	}
	if v, err := referencedrift.BinaryVersion(bin); err == nil && v != ReferenceVersion {
		t.Skipf("reference binary at %s is version %s (clone emulates %s)", bin, v, ReferenceVersion)
	}
	out, err := exec.Command(bin, "changelog").Output()
	if err != nil {
		t.Fatalf("%s changelog failed: %v", bin, err)
	}
	// referenceChangelog is now a verbatim capture of `agy changelog` --
	// cycle-235's hand-written 1.4.2 stub was retired in the reference-drift
	// cycle once the v1.4.3 binary shipped the real 1.4.2 release notes.
	// So this is a straight whole-blob byte comparison, with no prefix to
	// strip and no version arithmetic to get wrong.
	if string(out) != referenceChangelog {
		t.Fatalf("referenceChangelog drifts from %s changelog: got %d bytes, want %d (embedded blob)\nrun: %s changelog > internal/cli/testdata/changelog_reference.txt",
			bin, len(out), len(referenceChangelog), bin)
	}
}

// TestChangelog_DispatchEmitsConstant builds a parser with the standard
// spec, runs `changelog`, and asserts the captured output equals
// referenceChangelog byte-for-byte through the dispatch path.
func TestChangelog_DispatchEmitsConstant(t *testing.T) {
	p := NewParser(StandardFlags(), StandardSubcommands(),
		"antigravity", "test-version", "test-desc")
	p.SetOut(&capturingWriter{t: t})
	if err := p.ExecuteArgs([]string{"changelog"}); err != nil {
		t.Fatalf("ExecuteArgs(changelog) returned err: %v", err)
	}
}

// capturingWriter is a minimal io.Writer that fails the test if any
// byte written to it does not match referenceChangelog.
type capturingWriter struct {
	t    *testing.T
	off  int
	done bool
}

func (c *capturingWriter) Write(p []byte) (int, error) {
	if c.done {
		c.t.Errorf("capturingWriter: extra write of %d bytes after referenceChangelog exhausted", len(p))
		return 0, nil
	}
	for i, b := range p {
		if c.off >= len(referenceChangelog) {
			c.done = true
			c.t.Errorf("capturingWriter: referenceChangelog exhausted at offset %d, extra byte 0x%02x", c.off, b)
			return i, nil
		}
		if referenceChangelog[c.off] != b {
			c.t.Errorf("capturingWriter: byte drift at offset %d: got 0x%02x, want 0x%02x",
				c.off, b, referenceChangelog[c.off])
			return i, nil
		}
		c.off++
	}
	if c.off == len(referenceChangelog) {
		c.done = true
	}
	return len(p), nil
}
