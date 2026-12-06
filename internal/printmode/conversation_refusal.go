package printmode

// conversation_refusal.go — a named conversation that does not exist is fatal
// in print mode, before any session is created.
//
// 【一手】 agy 1.5.20, all three output formats, against an id that is not in
// the store:
//
//	$ agy -p "hi" --conversation 00000000-…
//	error: conversation "00000000-…" not found          (stderr)
//	$ echo $?
//	1
//
//	$ agy -p "hi" --output-format json --conversation 00000000-…
//	(stderr) error: conversation "00000000-…" not found
//	(stdout) {"conversation_id":"00000000-…","status":"ERROR","response":"",
//	          "error":"conversation \"00000000-…\" not found",
//	          "duration_seconds":0.000160375,"num_turns":0,
//	          "usage":{…},"finished_reason":"error"}
//
//	$ agy --input-format stream-json --output-format stream-json --conversation 00000000-…
//	(stderr) error: conversation "00000000-…" not found
//	(stdout) {"event":"result","result":{…the same envelope…}}
//
// Two facts the captures pin, and that the clone got wrong:
//
//  1. It exits non-zero. The clone printed `warning:` and answered the
//     prompt, creating a NEW conversation — the failure the 1.5.20 release
//     notes call out ("silently starting a new conversation with exit code
//     0").
//  2. `conversation_id` in the envelope is the id the USER SUPPLIED, not a
//     fresh one. The clone generated a new UUID because it treated the empty
//     selection as "start fresh".
//
// The interactive surface is deliberately NOT covered: measured on the same
// binary, `agy --conversation <bad>` in a TUI warns once and opens the login
// screen, i.e. it continues with a fresh conversation. Print mode is where
// the reference refuses, so print mode is where this refuses.

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/core/cliflags"
)

// missingConversation returns the id the user named on the command line when
// that conversation does not exist, and "" otherwise.
//
// It reads the flags rather than the resolved Selection because the answer
// has to be available before the selection seeds anything, and because the
// question it asks ("was a conversation named, and is it absent?") is a
// property of the flags.
func missingConversation(fs *flag.FlagSet) string {
	id := cliflags.ResolveStringAlias(fs, "conversation", "resume", "r")
	id = strings.TrimSpace(id)
	if id == "" || convstore.FindConversation(id) != "" {
		return ""
	}
	return id
}

// refuseMissingConversation renders the reference's refusal for the requested
// output format and returns the fatal error.
//
// The returned error carries exit code 1 and the reference's exact wording;
// the dispatcher prints it to stderr as `error: <msg>` for every format,
// which is what the reference does too.
func refuseMissingConversation(w io.Writer, fs *flag.FlagSet, id string) error {
	msg := fmt.Sprintf("conversation %q not found", id)

	switch cliflags.StringValue(fs, "output-format") {
	case "json":
		if err := writeJSONLine(w, jsonEnvelope{
			ConversationID: id,
			Status:         printStatusError,
			Error:          msg,
			FinishedReason: finishedReasonError,
		}); err != nil {
			return err
		}
	case "stream-json":
		if err := writeJSONLine(w, jsonStreamEvent{
			Event: streamEventResult,
			Result: &jsonEnvelope{
				ConversationID: id,
				Status:         printStatusError,
				Error:          msg,
				FinishedReason: finishedReasonError,
			},
		}); err != nil {
			return err
		}
	}
	// text: nothing on stdout. All three formats put the line on stderr.
	return cli.ExitCodeError(1, "error: "+msg)
}
