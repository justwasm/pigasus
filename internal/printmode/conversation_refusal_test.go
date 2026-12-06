package printmode

// conversation_refusal_test.go — the three wire shapes a missing
// `--conversation` produces, pinned against 1.5.20 captures.
//
// 【一手】 agy 1.5.20:
//
//	text          stderr `error: conversation "<id>" not found`, exit 1
//	json          stdout one bare envelope, same stderr line, exit 1
//	stream-json   stdout {"event":"result","result":<envelope>}, same line, exit 1
//
// The envelope's `conversation_id` is the id the USER supplied. The clone
// used to mint a fresh UUID here and answer the prompt, which is the bug the
// 1.5.20 release notes describe.
//
// `duration_seconds` is NOT asserted for equality: the reference prints the
// run's elapsed time (0.00016 s), which is not reproducible. What is asserted
// is that the member is present at the same position in the object, so a
// consumer parsing this shape finds it.

import (
	"bytes"
	"flag"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/cli"
)

const missingConvID = "00000000-0000-0000-0000-000000000000"

// refusalFlags builds a flag set shaped like a print-mode invocation.
func refusalFlags(t *testing.T, format string) *flag.FlagSet {
	t.Helper()
	fs := flag.NewFlagSet("agy", flag.ContinueOnError)
	fs.String("conversation", "", "")
	fs.String("resume", "", "")
	fs.String("r", "", "")
	fs.String("output-format", "text", "")
	if err := fs.Parse([]string{"--conversation", missingConvID, "--output-format", format}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	return fs
}

// TestRefuseMissingConversation_Text pins the text path: nothing on stdout,
// and an error whose message is the reference's stderr line.
func TestRefuseMissingConversation_Text(t *testing.T) {
	var stdout bytes.Buffer
	err := refuseMissingConversation(&stdout, refusalFlags(t, "text"), missingConvID)
	if err == nil {
		t.Fatal("a missing conversation must be fatal in print mode")
	}
	if stdout.Len() != 0 {
		t.Errorf("text mode writes nothing to stdout, got %q", stdout.String())
	}
	const want = `error: conversation "` + missingConvID + `" not found`
	if err.Error() != want {
		t.Errorf("error:\n got %q\nwant %q", err.Error(), want)
	}
}

// TestRefuseMissingConversation_JSON pins the bare-envelope shape.
func TestRefuseMissingConversation_JSON(t *testing.T) {
	var stdout bytes.Buffer
	if err := refuseMissingConversation(&stdout, refusalFlags(t, "json"), missingConvID); err == nil {
		t.Fatal("expected an error")
	}
	got := stdout.String()
	want := `{"conversation_id":"` + missingConvID + `","status":"ERROR","response":"",` +
		`"error":"conversation \"` + missingConvID + `\" not found",` +
		`"duration_seconds":0,"num_turns":0,` +
		`"usage":{"input_tokens":0,"output_tokens":0,"thinking_tokens":0,` +
		`"cache_read_tokens":0,"total_tokens":0},"finished_reason":"error"}` + "\n"
	if got != want {
		t.Errorf("envelope:\n got %s\nwant %s", got, want)
	}
}

// TestRefuseMissingConversation_StreamJSON pins the wrapped-event shape.
func TestRefuseMissingConversation_StreamJSON(t *testing.T) {
	var stdout bytes.Buffer
	if err := refuseMissingConversation(&stdout, refusalFlags(t, "stream-json"), missingConvID); err == nil {
		t.Fatal("expected an error")
	}
	got := stdout.String()
	want := `{"event":"result","result":{"conversation_id":"` + missingConvID + `",` +
		`"status":"ERROR","response":"",` +
		`"error":"conversation \"` + missingConvID + `\" not found",` +
		`"duration_seconds":0,"num_turns":0,` +
		`"usage":{"input_tokens":0,"output_tokens":0,"thinking_tokens":0,` +
		`"cache_read_tokens":0,"total_tokens":0},"finished_reason":"error"}}` + "\n"
	if got != want {
		t.Errorf("event:\n got %s\nwant %s", got, want)
	}
}

// TestRefuseMissingConversation_ExitCode pins that all three formats exit 1.
func TestRefuseMissingConversation_ExitCode(t *testing.T) {
	for _, format := range []string{"text", "json", "stream-json"} {
		var stdout bytes.Buffer
		err := refuseMissingConversation(&stdout, refusalFlags(t, format), missingConvID)
		if err == nil {
			t.Fatalf("%s: expected an error", format)
		}
		code, ok := cli.ExitCodeOf(err)
		if !ok || code != 1 {
			t.Errorf("%s: exit code = %d (found=%v), want 1", format, code, ok)
		}
	}
}

// TestRefuseMissingConversation_InterpolatesID checks the id is the caller's,
// not a fresh UUID — the specific regression the release notes name.
func TestRefuseMissingConversation_InterpolatesID(t *testing.T) {
	const other = "cafe0000-dead-beef-0000-000000000000"
	var stdout bytes.Buffer
	err := refuseMissingConversation(&stdout, refusalFlags(t, "json"), other)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(stdout.String(), other) {
		t.Errorf("the envelope must carry the supplied id %q, got %s", other, stdout.String())
	}
	if !strings.Contains(err.Error(), other) {
		t.Errorf("the stderr line must carry the supplied id %q, got %q", other, err.Error())
	}
}

// TestMissingConversation_IgnoresUnnamed covers the case that must NOT
// refuse: no conversation named at all.
func TestMissingConversation_IgnoresUnnamed(t *testing.T) {
	fs := flag.NewFlagSet("agy", flag.ContinueOnError)
	fs.String("conversation", "", "")
	fs.String("resume", "", "")
	fs.String("r", "", "")
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if got := missingConversation(fs); got != "" {
		t.Errorf("an unnamed conversation must not refuse, got %q", got)
	}
}
