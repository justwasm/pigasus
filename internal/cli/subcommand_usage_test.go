// subcommand_usage_test.go — `pigasus usage` (agy 1.5.22 parity).
//
// The cases below are the reference's own behaviour, captured 【一手】 from
// the 1.5.22 binary (see subcommand_usage.go for the transcript):
//
//   - `usage --help` and `usage -h` print the block on stderr and exit 0;
//   - `usage --output-format bogus` exits 2 with the unknown-format line;
//   - `usage --bogus` prints the block then the undefined-flag line, exit 2;
//   - `usage extra` exits 2 with the unexpected-arguments line.
//
// The signed-in payload needs a live account, so these tests pin the surface
// that answers without one: the help block, the error lines and exit codes,
// and that `usage` is a visible row.
package cli

import (
	"strings"
	"testing"
)

// TestUsageSubcommand_HelpBlock pins the block and that it goes to stderr.
func TestUsageSubcommand_HelpBlock(t *testing.T) {
	out, errb, code := runJetski(t, "usage", "--help")
	if code != 0 {
		t.Fatalf("usage --help exit = %d, want 0", code)
	}
	if out != "" {
		t.Errorf("usage --help stdout = %q, want empty", out)
	}
	want := "Usage: antigravity usage [flags]\n" +
		"\n" +
		"Show account quota usage\n" +
		"\n" +
		"Flags:\n" +
		"  -h               Show help\n" +
		"  --help           Show help\n" +
		"  --json           Shorthand for --output-format json\n" +
		"  --output-format  Output format (text, json, stream-json)\n"
	if errb != want {
		t.Errorf("usage --help stderr mismatch\n got: %q\nwant: %q", errb, want)
	}
	if _, errb, _ := runJetski(t, "usage", "-h"); errb != want {
		t.Errorf("usage -h stderr = %q, want the same block", errb)
	}
}

// TestUsageSubcommand_UnknownOutputFormat pins the reference's exit-2 line.
func TestUsageSubcommand_UnknownOutputFormat(t *testing.T) {
	out, errb, code := runJetski(t, "usage", "--output-format", "bogus")
	if code != 2 {
		t.Fatalf("usage --output-format bogus exit = %d, want 2", code)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	want := "Error: unknown --output-format \"bogus\" (want text, json, or stream-json)\n"
	if errb != want {
		t.Errorf("stderr = %q, want %q", errb, want)
	}
}

// TestUsageSubcommand_UndefinedFlag pins the block-then-error shape, exit 2.
func TestUsageSubcommand_UndefinedFlag(t *testing.T) {
	_, errb, code := runJetski(t, "usage", "--bogus")
	if code != 2 {
		t.Fatalf("usage --bogus exit = %d, want 2", code)
	}
	if !strings.HasPrefix(errb, "Usage: antigravity usage [flags]\n") {
		t.Errorf("usage --bogus stderr does not start with the block:\n%q", errb)
	}
	if !strings.HasSuffix(errb, "Error: flags provided but not defined: -bogus\n") {
		t.Errorf("usage --bogus stderr does not end with the undefined-flag line:\n%q", errb)
	}
}

// TestUsageSubcommand_UnexpectedArgument pins the bare positional rejection.
func TestUsageSubcommand_UnexpectedArgument(t *testing.T) {
	_, errb, code := runJetski(t, "usage", "extra")
	if code != 2 {
		t.Fatalf("usage extra exit = %d, want 2", code)
	}
	want := "Error: unexpected arguments: [extra]\n"
	if errb != want {
		t.Errorf("stderr = %q, want %q", errb, want)
	}
}

// TestUsageSubcommand_IsVisible pins that `usage` is not hidden — it is a real
// row in the reference's --help (a 1.5.22 addition).
func TestUsageSubcommand_IsVisible(t *testing.T) {
	found := false
	for _, s := range StandardSubcommands() {
		if s.Name == "usage" {
			found = true
			if s.Hidden {
				t.Error("the usage subcommand must be visible")
			}
			if s.Short != "Show account quota usage" {
				t.Errorf("usage short = %q, want the reference's row text", s.Short)
			}
		}
	}
	if !found {
		t.Fatal("the usage subcommand is missing")
	}
}
