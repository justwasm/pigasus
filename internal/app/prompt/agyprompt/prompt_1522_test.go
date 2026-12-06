package agyprompt

// prompt_1522_test.go — the sections agy 1.5.22 added to the prompt, pinned
// against the bytes measured from a live 1.5.22 request.
//
// The full prompt is not pinned here: a real capture carries the machine's own
// user rules and paths, which do not belong in a fixture. What IS pinned is
// the part that is reference-authored and machine-independent — the three
// declarative-mixin sections that ride inside <guidelines>, and the
// <cli_overrides> section — by exact body and SHA-256.

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestPrompt1522Sections(t *testing.T) {
	// referenceSections maps a tag to the body length and SHA-256 measured from
	// a live agy 1.5.22 request (`/tmp/capws` turn, 2026-12-03).
	referenceSections := map[string]struct {
		bytes int
		sha   string
	}{
		"efficient_code_reading": {743, "f35128d26befad18"},
		"code_quality":           {965, "7029078893877dac"},
		"final_answer_accuracy":  {1297, "2aba5715c99ced7f"},
		"cli_overrides":          {340, "fa562f86161fd56c"},
	}

	got := Build(DefaultOptions("/tmp/ws", "/tmp/agent", "00000000-0000-0000-0000-000000000000"))

	for tag, want := range referenceSections {
		start := strings.Index(got, "<"+tag+">")
		if start < 0 {
			t.Errorf("<%s> is missing from the prompt", tag)
			continue
		}
		end := strings.Index(got[start:], "</"+tag+">")
		if end < 0 {
			t.Errorf("<%s> is not closed", tag)
			continue
		}
		body := got[start+len(tag)+2 : start+end]
		if len(body) != want.bytes {
			t.Errorf("<%s> body = %d B, want %d", tag, len(body), want.bytes)
		}
		sum := sha256.Sum256([]byte(body))
		if got := hex.EncodeToString(sum[:])[:16]; got != want.sha {
			t.Errorf("<%s> body sha256[..8] = %s, want %s", tag, got, want.sha)
		}
	}
}

// TestPrompt1522Order pins where the new sections sit.
//
// Measured: the three mixin sections ride INSIDE <guidelines>, in the order
// efficient_code_reading, code_quality, final_answer_accuracy, and
// <cli_overrides> sits between </user_rules> and <user_information>.
func TestPrompt1522Order(t *testing.T) {
	o := DefaultOptions("/tmp/ws", "/tmp/agent", "00000000-0000-0000-0000-000000000000")
	o.UserRules = []UserRule{{Path: "/tmp/ws/AGENTS.md", Label: "AGENTS.md", Content: "- a rule\n"}}
	got := Build(o)

	ordered := []string{
		"<guidelines>",
		"Follow these behavioral guidelines at all times:",
		"<efficient_code_reading>",
		"<code_quality>",
		"<final_answer_accuracy>",
		"</guidelines>",
		"<communication_style>",
		"</user_rules>",
		"<cli_overrides>",
		"</cli_overrides>",
		"<user_information>",
	}
	prev := -1
	for _, needle := range ordered {
		i := strings.Index(got, needle)
		if i < 0 {
			t.Fatalf("%q is missing", needle)
		}
		if i <= prev {
			t.Errorf("%q appears before the token it should follow", needle)
		}
		prev = i
	}
}
