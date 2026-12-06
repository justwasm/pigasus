// subcommand_rc_connect.go — `pigasus remote-control connect`.
//
// Connects to a host from `remote-control list` and runs a conversation *there*,
// rendering it here. The turn — model call, tools, workspace — happens on the
// remote machine; this process only starts it, sends into it, and reads the
// trajectory back. That is what the web dashboard does when it opens
// antigravity.google.com/r/<instance>.
//
//	pigasus remote-control connect my-host                  # interactive
//	pigasus remote-control connect my-host -m "say READY"    # one message
//
// Exit codes: 0 ok, 1 connection or turn failure, 2 usage.
package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/core/registry"
	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

func usageRCConnect(name string) string {
	return fmt.Sprintf(`Usage: %s remote-control connect <host> [flags]

Open a conversation on a remote host and drive it from here.

The host is one from `+"`%s remote-control list`"+` — a name, a unique name
prefix, or an instance id. The turn runs on that machine: its workspace, its
model, its tools. This side sends the message and reads the answer back.

Interactive mode opens the full TUI with that host selected, so the screen is
the same as any other session — only the conversation is remote.

Flags:
  -m, --message   Send one message and print the reply, then exit
  --cwd           Workspace URI or path on the remote host, for -m (default: the host's)
  --connect-time  How long to wait for the mesh handshake (default 90s)
  --turn-time     How long one turn may take, for -m (default 10m)
  -h, --help      Show help
`, name, name)
}

func runRCConnect(j *JetskiCLI, args []string) error {
	usage := usageRCConnect(j.Name)
	var (
		host      string
		message   string
		hasMsg    bool
		cwd       string
		connectIn = 90 * time.Second
		turnIn    = 10 * time.Minute
	)
	for i := 0; i < len(args); i++ {
		a, val, hasVal := args[i], "", false
		if eq := strings.IndexByte(a, '='); eq >= 0 {
			val, a, hasVal = a[eq+1:], a[:eq], true
		}
		next := func() (string, bool) {
			if hasVal {
				return val, true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch a {
		case "-h", "--help":
			fmt.Fprint(j.ErrOut, usage)
			return nil
		case "-m", "--message":
			v, ok := next()
			if !ok {
				return ExitCodeError(2, "Error: --message needs a value")
			}
			message, hasMsg = v, true
		case "--cwd":
			v, ok := next()
			if !ok {
				return ExitCodeError(2, "Error: --cwd needs a value")
			}
			cwd = v
		case "--connect-time", "--turn-time":
			v, ok := next()
			if !ok {
				return ExitCodeError(2, fmt.Sprintf("Error: %s needs a duration", a))
			}
			d, err := time.ParseDuration(v)
			if err != nil {
				return ExitCodeError(2, fmt.Sprintf("Error: %s: %v", a, err))
			}
			if a == "--connect-time" {
				connectIn = d
			} else {
				turnIn = d
			}
		default:
			if strings.HasPrefix(a, "-") {
				return ExitCodeError(2, fmt.Sprintf("Error: unknown flag %q", a))
			}
			if host != "" {
				return ExitCodeError(2, "Error: only one host may be given")
			}
			host = a
		}
	}
	if host == "" {
		fmt.Fprint(j.ErrOut, usage)
		return ExitCodeError(2, "Error: a host is required")
	}

	// Ctrl-C ends the session cleanly rather than leaving the host's slot held.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if !hasMsg {
		// Interactive: hand off to the real TUI, with this host selected.
		//
		// `connect` used to read lines here and print replies, which made it a
		// REPL rather than the interface the web dashboard is: no transcript, no
		// panels, no slash commands. The TUI already knows how to run a remote
		// conversation (--remote-host), so the interactive path is that TUI with
		// the host pre-selected — one entry point, the same screen.
		//
		// The hand-off must not open a session of its own. The cloud grants one
		// mesh session per (client, target) pair, and the TUI dials its own when
		// it needs one: a probe connection here would hold that slot, and the
		// TUI's dial would then answer FAILED_PRECONDITION — measured, the TUI
		// rendered "⚠ Remote host unreachable … the host is not accepting a
		// session right now" while the host was perfectly healthy. So the
		// interactive path dials nothing; connect errors surface in the TUI's
		// own warning card, which names the host and the next step.
		return runConnectTUI(j, host)
	}

	// No timeout context here. remotesession.Connect bounds the handshake itself
	// and keeps the session on the caller's context, so a cancel here would kill
	// the channel it just built — measured: StartCascade reached the host, the
	// host answered in the same millisecond, and the reply never arrived.
	// Closing the session is what releases the host's slot.
	conn, err := remotesession.Connect(ctx, remotesession.Config{
		Host:    host,
		Timeout: connectIn,
		Logf:    connectDialLogf(j),
	})
	if err != nil {
		return ExitCodeError(1, fmt.Sprintf("Error: cannot connect to %q: %v", host, err))
	}
	defer conn.Close()
	fmt.Fprintf(j.ErrOut, "connected to %s\n", conn.Host())

	startCtx, cancelStart := context.WithTimeout(ctx, connectIn)
	cascadeID, err := conn.Start(startCtx, cwd)
	cancelStart()
	if err != nil {
		return ExitCodeError(1, fmt.Sprintf("Error: cannot start a conversation: %v", err))
	}

	turnCtx, cancel := context.WithTimeout(ctx, turnIn)
	defer cancel()
	// The turn runs on the host; this side watches its trajectory. The watcher
	// is what turns a tool call into a line here while the tool is still
	// running, instead of printing the answer alone after the fact.
	sent := conn.SendAsync(turnCtx, cascadeID, message)
	events := conn.WatchTurn(turnCtx, cascadeID, sent)
	var reply string
	for ev := range events {
		switch ev.Kind {
		case remotesession.TurnEventStep:
			step := ev.Step
			switch {
			case step.IsTool() && step.Done():
				fmt.Fprintf(j.ErrOut, "  • %s %s\n", meshStepLabel(step), firstLine(step.Text))
			case step.IsPlannerResponse() && step.Text != "":
				reply = step.Text
			}
		case remotesession.TurnEventDone:
			if ev.Err != nil {
				return ExitCodeError(1, fmt.Sprintf("Error: %v", ev.Err))
			}
		}
	}
	// The watcher reports a partial planner response; the trajectory holds the
	// whole answer once the host has finished writing it.
	if final, err := conn.Reply(turnCtx, cascadeID); err == nil && final != "" {
		reply = final
	}
	if reply == "" {
		// An empty reply is a real outcome, not a failure to hide: the turn
		// ran and produced no text. Saying so beats printing nothing.
		fmt.Fprintln(j.Out, "(the turn produced no text)")
		return nil
	}
	fmt.Fprintln(j.Out, reply)
	return nil
}

// meshStepLabel names a tool step's row on the terminal.
func meshStepLabel(step remotesession.Step) string {
	if step.ToolName != "" {
		return step.ToolName
	}
	name := strings.TrimPrefix(step.TypeName, "CORTEX_STEP_TYPE_")
	if name == "" {
		name = "tool"
	}
	return strings.ToLower(name)
}

// firstLine keeps a tool row to one line.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 100 {
		s = s[:100] + "…"
	}
	return s
}

// connectDialLogf is the dial's own log line, armed by PIGASUS_DEBUG_MESH.
//
// The dial picks the *client* half of the mesh from the account's instances,
// and that choice is invisible otherwise — which cost an hour: the client was
// the real `antigravity-desktop` app (its "offer" reaches the host, the host
// answers, and the answer goes to a signaling queue that app never drains), so
// the host logged "offer received" and the dial timed out with "no answer".
// Same knob as the daemon's mesh log, because it is the same question.
func connectDialLogf(j *JetskiCLI) func(string, ...any) {
	if os.Getenv("PIGASUS_DEBUG_MESH") == "" {
		return nil
	}
	logf := func(format string, args ...any) {
		fmt.Fprintf(j.ErrOut, "remote-control connect: %s\n", fmt.Sprintf(format, args...))
	}
	// The turn watcher's per-step line rides the same switch: "the tool row
	// never appeared" has two very different causes — the host published no
	// such step, or this side failed to map it — and one line per step tells
	// them apart.
	agentturn.SetMeshDebugLogf(logf)
	return logf
}

// runConnectTUI opens the interactive TUI with the host pre-selected.
//
// It dials nothing itself; the TUI's own mesh connection is the one session
// this connect gets. See the caller for why a probe connection here would
// break it.
func runConnectTUI(j *JetskiCLI, host string) error {
	runner := registry.GetTUIRunner()
	if runner == nil {
		return ExitCodeError(1, "Error: this build has no interactive TUI; use -m to send one message")
	}
	// The TUI reads the session's flags the same way `pigasus tui` does, so the
	// set has to carry the standard table; the host is then parsed in as if the
	// user had typed it.
	fs := NewFlagSet("remote-control connect", append(StandardFlags(), ExtraFlags()...))
	fs.SetOutput(j.ErrOut)
	argv := []string{"--remote-host", host}
	if err := fs.Parse(argv); err != nil {
		return ExitCodeError(2, fmt.Sprintf("Error: %v", err))
	}
	return runner(j.Out, fs)
}
