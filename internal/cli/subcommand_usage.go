// subcommand_usage.go — `pigasus usage` (agy 1.5.22 parity).
//
// agy 1.5.22 added a `usage` subcommand to read the account quota from the
// command line without starting a conversation. Its release notes pin the
// contract:
//
//	Added the `agy usage` subcommand to check account quota from the command
//	line without starting a conversation, matching `agy -p "/usage"` across
//	terminal, piped, and structured output with `--output-format` (`text`,
//	`json`, `stream-json`) and `--json`.
//
// 【一手】 Captured from the 1.5.22 binary and re-verified byte-identical
// against 1.5.23 (2026-12-03):
//
//	$ agy usage --help            # stderr, exit 0
//	Usage: agy usage [flags]
//
//	Show account quota usage
//
//	Flags:
//	  -h               Show help
//	  --help           Show help
//	  --json           Shorthand for --output-format json
//	  --output-format  Output format (text, json, stream-json)
//
//	$ agy usage                   # stdout, exit 0, one hu-row line per bucket
//	Gemini Models\tWeekly Limit Remaining\t100%\t2026-12-09T18:06:58Z
//	…
//
//	$ agy usage --output-format bogus   # stderr, exit 2
//	Error: unknown --output-format "bogus" (want text, json, or stream-json)
//
//	$ agy usage --bogus                 # stderr, exit 2 — the usage block, then
//	Usage: agy usage [flags]
//	…
//	Error: flags provided but not defined: -bogus
//
//	$ agy usage extra                   # stderr, exit 2
//	Error: unexpected arguments: [extra]
//
// The `--json` / `--output-format json` envelope is the same object
// `-p … --output-format json` prints, with `command.name = "usage"` and the
// quota payload under `command.data`; `stream-json` emits a `command_result`
// event followed by the `result` envelope. The payload shape itself lives in
// internal/features/auth (shared with the `/usage` slash command, because the
// release notes say the two answer identically).
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/justwasm/pigasus/internal/features/auth"
)

// usageBlock is the reference's `usage --help` block, byte for byte (stderr).
func usageBlock(n string) string {
	return "Usage: " + n + " usage [flags]\n" +
		"\n" +
		"Show account quota usage\n" +
		"\n" +
		"Flags:\n" +
		"  -h               Show help\n" +
		"  --help           Show help\n" +
		"  --json           Shorthand for --output-format json\n" +
		"  --output-format  Output format (text, json, stream-json)\n"
}

// usageFlags are the only flags `usage` accepts, in the reference's order.
func runUsage(j *JetskiCLI, args []string) error {
	usage := usageBlock(j.Name)

	format := "text"
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, inline := a, ""
		if eq := strings.IndexByte(a, '='); eq >= 0 {
			name, inline = a[:eq], a[eq+1:]
		}
		switch name {
		case "-h", "--help":
			fmt.Fprint(j.ErrOut, usage)
			return nil
		case "--json":
			format = "json"
		case "--output-format":
			v := inline
			if v == "" {
				if i+1 >= len(args) {
					return ExitCodeError(2, "Error: --output-format needs a value")
				}
				i++
				v = args[i]
			}
			format = v
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprint(j.ErrOut, usage)
				return ExitCodeError(2, "Error: flags provided but not defined: "+flagName(a))
			}
			positional = append(positional, a)
		}
	}
	if len(positional) > 0 {
		return ExitCodeError(2, fmt.Sprintf("Error: unexpected arguments: [%s]", strings.Join(positional, " ")))
	}
	switch format {
	case "text", "json", "stream-json":
	default:
		return ExitCodeError(2, fmt.Sprintf("Error: unknown --output-format %q (want text, json, or stream-json)", format))
	}

	// The reference refuses without a signed-in account rather than printing
	// the frozen capture, because a stale quota figure is worse than none.
	if !signedIn() {
		return ExitCodeError(1, "Error: Please sign in to view account usage. Launch the CLI without arguments to sign in.")
	}

	payload := auth.LiveOrStaticUsagePayload(context.Background())
	text := auth.FormatUsageText(payload)

	switch format {
	case "text":
		fmt.Fprint(j.Out, text)
	case "json":
		fmt.Fprintln(j.Out, usageEnvelopeJSON(text, payload))
	case "stream-json":
		fmt.Fprintln(j.Out, usageCommandResultJSON(payload))
		fmt.Fprintln(j.Out, usageEnvelopeJSON(text, payload))
	}
	return nil
}

// signedIn reports whether an account token is present. The reference's own
// wording for the unsigned case is "Please sign in to view account usage."
func signedIn() bool {
	tok, err := auth.LoadTokenUnified()
	if err == nil && tok != nil && tok.Token.AccessToken != "" {
		return true
	}
	tok, err = auth.LoadKeychainToken()
	return err == nil && tok != nil && tok.Token.AccessToken != ""
}

// usageEnvelopeJSON is the reference's `--output-format json` object, with the
// reference's field order: conversation_id, status, response, duration_seconds,
// num_turns, usage, command.
func usageEnvelopeJSON(text string, payload auth.UsagePayload) string {
	env := struct {
		ConversationID  string `json:"conversation_id"`
		Status          string `json:"status"`
		Response        string `json:"response"`
		DurationSeconds int    `json:"duration_seconds"`
		NumTurns        int    `json:"num_turns"`
		Usage           struct {
			InputTokens     int `json:"input_tokens"`
			OutputTokens    int `json:"output_tokens"`
			ThinkingTokens  int `json:"thinking_tokens"`
			CacheReadTokens int `json:"cache_read_tokens"`
			TotalTokens     int `json:"total_tokens"`
		} `json:"usage"`
		Command struct {
			Name string            `json:"name"`
			Data auth.UsagePayload `json:"data"`
		} `json:"command"`
	}{ConversationID: "", Status: "SUCCESS", Response: text}
	env.Command.Name = "usage"
	env.Command.Data = payload
	b, err := json.Marshal(env)
	if err != nil {
		return ""
	}
	return string(b)
}

// usageCommandResultJSON is the `stream-json` `command_result` event: the
// `command` member alone.
func usageCommandResultJSON(payload auth.UsagePayload) string {
	ev := struct {
		Event   string `json:"event"`
		Command struct {
			Name string            `json:"name"`
			Data auth.UsagePayload `json:"data"`
		} `json:"command"`
	}{Event: "command_result"}
	ev.Command.Name = "usage"
	ev.Command.Data = payload
	b, err := json.Marshal(ev)
	if err != nil {
		return ""
	}
	return string(b)
}
