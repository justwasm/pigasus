package main

// slashprompts_binary_test.go — re-derive every slash-prompt pin from the
// installed reference binary.
//
// # Why this exists
//
// slashprompts.go and slashprompts_reference.go carry two kinds of claim:
//
//	1. the *text* of each prompt (the pins), and
//	2. the *evidence* for it — a file offset, a byte count, a fill argument.
//
// checkSlashPrompt only tests (1), and only against the clone. Nothing tested
// (2). That is how a cycle-387 review found `0x3ee0d64` and `1,965 B` still
// quoted for /learn after the binary had moved both: the numbers read as
// measurements but had become folklore, and a reader had no way to tell.
//
// This test closes that hole by measuring. It opens the reference binary, finds
// each literal by its wrapper tag, applies the same strip/fill transformation
// the pins document, and requires the result to equal the pin — and requires
// the quoted offset and span to equal what it just measured. A version bump
// that moves the string table now fails here with the new numbers in the
// message, instead of leaving a stale comment to be believed.
//
// # What it deliberately does not do
//
// It does not run the reference. Reading its string table proves the text the
// binary *carries*; whether a given command puts that text on the wire is a
// behavioural claim, and the live half of that lives elsewhere (the NotSent
// entries here, internal/tui/slash_*_test.go, and the tuialign scenarios).
// Keeping the two apart is the point: this test cannot be fooled by an account
// whose admin controls happen to disable a command, and the behavioural tests
// cannot be fooled by a literal that exists but is unreachable.

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// binaryPrompt is one literal to recover from the reference binary.
type binaryPrompt struct {
	// Command is the slash command, without the leading slash.
	Command string
	// Open and Close are the wrapper tags. Empty Open means the literal is
	// shipped bare and Want is the exact byte run at Offset.
	Open, Close string
	// Offset is the file offset the docs quote, measured at 1.5.24.
	Offset int64
	// Span is the whole literal including both tags (or the bare run).
	Span int
	// TrimLead is how many leading bytes of the body the pin drops. 1.5.24
	// ships <LEARN> and <GRILL_ME> with a newline immediately inside the
	// opening tag; the pins start at "The", so they drop it.
	TrimLead int
	// Fill are the substitutions the reference performs before sending.
	Fill []string
	// Want is the pinned body the clone must match.
	Want string
}

// binaryPrompts is the measurement table. Every number here was read off the
// 1.5.25 binary (262,077,584 B, SHA-256
// da2e790b0ee453a3ad5f2325afacc88d9fc1ff3136e377113ab2edaf15c3edb5).
// The bodies and spans did NOT move from 1.5.24; every offset did, because the
// 1.5.25 build is 26.6 MB larger and each literal sits later in the file. The
// test re-reads them so they cannot quietly become wrong.
func binaryPrompts() []binaryPrompt {
	filledSentence := "Check the `agy-customizations` skill in the skills section " +
		"(including its relevant guide) and inspect existing workspace rules/skills " +
		"to follow their exact schema, frontmatter, directory conventions, and " +
		"size/budget limits."
	return []binaryPrompt{
		{
			Command:  "learn",
			Open:     "<LEARN>",
			Close:    "</LEARN>",
			Offset:   0x4772f2a,
			Span:     1973,
			TrimLead: 1,
			// The template spells step 1 as `1. %s`; the reference fills it
			// with the sentence above. 1.5.18 spelled the sentence inline, so
			// the *filled* body is unchanged across the two releases.
			Fill: []string{"1. %s", "1. " + filledSentence},
			Want: LearnPromptReference,
		},
		{
			Command:  "grill-me",
			Open:     "<GRILL_ME>",
			Close:    "</GRILL_ME>",
			Offset:   0x46f8b22,
			Span:     491,
			TrimLead: 1,
			Want:     GrillMePromptReference,
		},
		{
			Command: "plan",
			Open:    "<PLAN>",
			Close:   "</PLAN>",
			Offset:  0x480a38d,
			Span:    3735,
			Want:    PlanPromptReference,
		},
		{
			Command: "teamwork",
			Open:    "<TEAMWORK>",
			Close:   "</TEAMWORK>",
			Offset:  0x472bbae,
			Span:    1093,
			Fill: []string{
				"%[1]s", "invoke_subagent",
				"%[2]s", "sentinel",
			},
			Want: TeamworkPromptReference,
		},
		{
			Command: "goal",
			Offset:  0x46fc331,
			Span:    535,
			Want:    GoalPromptReference,
		},
		{
			Command: "schedule",
			Offset:  0x46718c3,
			Span:    74,
			Want:    SchedulePromptReference,
		},
	}
}

// TestSlashPromptPinsMatchBinary re-derives each pin from the reference binary.
//
// It skips when no binary is present, the same way the live tuialign suite
// does: the pin is still worth having on a machine without the reference, and
// the skip is reported rather than silently passing.
func TestSlashPromptPinsMatchBinary(t *testing.T) {
	bin := referenceBinary(t)
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatalf("read %s: %v", bin, err)
	}

	for _, bp := range binaryPrompts() {
		t.Run(bp.Command, func(t *testing.T) {
			got, off, span := recoverLiteral(t, data, bp)

			if span != bp.Span {
				t.Errorf("span moved: measured %d B at 0x%x, docs quote %d B",
					span, off, bp.Span)
			}
			if off != bp.Offset {
				t.Errorf("offset moved: measured 0x%x, docs quote 0x%x",
					off, bp.Offset)
			}
			if got == bp.Want {
				return
			}
			if n := len(got); n != len(bp.Want) {
				t.Errorf("body differs in length: binary %d B, pin %d B", n, len(bp.Want))
			}
			if i := firstDifference(got, bp.Want); i >= 0 {
				t.Errorf("body differs at byte %d:\n  binary …%s…\n  pin    …%s…",
					i, quoteNear(got, i), quoteNear(bp.Want, i))
			}
		})
	}
}

// TestSlashPromptPinsAreUnique guards the recovery method itself. Every lookup
// below uses the first occurrence of a tag or a bare run; if the reference ever
// carries two, "the first one" stops being "the literal" and the offsets above
// would be measuring a different string than the one the pins came from.
func TestSlashPromptPinsAreUnique(t *testing.T) {
	bin := referenceBinary(t)
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatalf("read %s: %v", bin, err)
	}
	for _, bp := range binaryPrompts() {
		t.Run(bp.Command, func(t *testing.T) {
			if bp.Open != "" {
				if n := bytes.Count(data, []byte(bp.Open)); n != 1 {
					t.Errorf("%s occurs %d times, want exactly 1", bp.Open, n)
				}
				return
			}
			if n := bytes.Count(data, []byte(bp.Want)); n != 1 {
				t.Errorf("bare literal occurs %d times, want exactly 1", n)
			}
		})
	}
}

// recoverLiteral locates one literal and returns the pin-shaped body plus the
// measured offset and span.
func recoverLiteral(t *testing.T, data []byte, bp binaryPrompt) (body string, off int64, span int) {
	t.Helper()

	if bp.Open == "" {
		// A bare literal: the pin *is* the run, so its position is found by
		// searching for the pin text itself.
		i := bytes.Index(data, []byte(bp.Want))
		if i < 0 {
			t.Fatalf("bare literal not found in the binary")
		}
		return bp.Want, int64(i), len(bp.Want)
	}

	open := []byte(bp.Open)
	closeTag := []byte(bp.Close)
	i := bytes.Index(data, open)
	if i < 0 {
		t.Fatalf("%s not found in the binary", bp.Open)
	}
	j := bytes.Index(data[i+len(open):], closeTag)
	if j < 0 {
		t.Fatalf("%s has no closing %s", bp.Open, bp.Close)
	}
	bodyStart := i + len(open)
	bodyEnd := bodyStart + j

	raw := string(data[bodyStart:bodyEnd])
	if bp.TrimLead > len(raw) {
		t.Fatalf("TrimLead %d exceeds body %d B", bp.TrimLead, len(raw))
	}
	out := raw[bp.TrimLead:]
	for k := 0; k+1 < len(bp.Fill); k += 2 {
		out = replaceAll(out, bp.Fill[k], bp.Fill[k+1])
	}
	return out, int64(i), bodyEnd + len(closeTag) - i
}

// referenceBinary resolves the reference binary, skipping when absent.
//
// AGY_REAL_BIN wins so a caller can point at an archived build; otherwise the
// installed path is used. The harness must never fall back to a *clone* binary
// here — a pin checked against the clone is the tautology this file exists to
// avoid.
func referenceBinary(t *testing.T) string {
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
	p := filepath.Join(home, ".local", "bin", "agy")
	if _, err := os.Stat(p); err != nil {
		t.Skipf("no reference binary at %s; set AGY_REAL_BIN", p)
	}
	return p
}

// replaceAll is strings.ReplaceAll without importing strings for one call in a
// file whose job is byte comparison.
func replaceAll(s, old, new string) string {
	if old == "" {
		return s
	}
	var b bytes.Buffer
	for {
		i := indexOf(s, old)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(new)
		s = s[i+len(old):]
	}
}

func indexOf(s, sub string) int {
	n := len(sub)
	if n == 0 {
		return 0
	}
	for i := 0; i+n <= len(s); i++ {
		if s[i:i+n] == sub {
			return i
		}
	}
	return -1
}

// TestEveryPinnedSpecHasABinaryPrompt is the guard on the table itself: a spec
// added to AllSlashPrompts without an entry here would never be re-measured.
func TestEveryPinnedSpecHasABinaryPrompt(t *testing.T) {
	covered := make(map[string]bool, len(binaryPrompts()))
	for _, bp := range binaryPrompts() {
		covered[bp.Command] = true
	}
	for _, spec := range AllSlashPrompts() {
		// /boost has no literal to recover: its body is the owl prompt, not a
		// tag in this string table, and the pin asserts the disabled
		// behaviour rather than text.
		if spec.Command == "boost" {
			continue
		}
		if !covered[spec.Command] {
			t.Errorf("/%s is pinned in AllSlashPrompts but has no binaryPrompt entry: "+
				"its literal is never re-measured", spec.Command)
		}
	}
}
