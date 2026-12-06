package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/justwasm/pigasus/internal/app/session/conversations"
)

// conversations_cmds.go — the `agy conversations` surface, new at 1.5.19.
//
// 【一手】 The reference gained exactly one `--help` row at 1.5.19:
//
//	conversations   Manage saved conversations (list, clean)
//
// with two subcommands and their flags. Every usage block below is the
// reference's own output, captured verbatim into
// internal/cli/testdata/help_reference_1.5.19.txt and pinned by
// help_golden_test.go; the table and summary strings the handlers print were
// captured the same way against a copy of a real store.

// usageConversations is the parent block.
func usageConversations(n string) string {
	return "Usage: " + n + " conversations <subcommand> [flags] [args]\n" +
		"\n" +
		"Available subcommands:\n" +
		"  list     List saved conversations and disk usage\n" +
		"  clean    Delete old or specific saved conversations\n" +
		"  compact  Shrink idle conversations, keeping the originals as backups\n" +
		"\n" +
		"Run \"" + n + " conversations <subcommand> --help\" for flags and examples.\n"
}

// usageConversationsList is the `list` block.
func usageConversationsList(n string) string {
	return "Usage: " + n + " conversations list [flags]\n" +
		"\n" +
		"List saved conversations and disk usage\n" +
		"\n" +
		"Flags:\n" +
		"  -h       Show help\n" +
		"  --help   Show help\n" +
		"  --limit  Maximum conversations to show (0 for all) (default 20)\n" +
		"  --sort   Sort order: size or age (default size)\n"
}

// usageConversationsClean is the `clean` block.
func usageConversationsClean(n string) string {
	return "Usage: " + n + " conversations clean [flags] [id...]\n" +
		"\n" +
		"Delete old or specific saved conversations\n" +
		"\n" +
		"Flags:\n" +
		"  --dry-run      Preview matched conversations without modifying disk\n" +
		"  -h             Show help\n" +
		"  --help         Show help\n" +
		"  --keep-recent  Always keep the N most recently modified conversations (default 0)\n" +
		"  --min-size     Match conversations at least this size (e.g. 50MB, 1GB)\n" +
		"  --older-than   Match conversations older than duration (e.g. 30d, 2w, 24h)\n" +
		"  -y             Short alias for --yes\n" +
		"  --yes          Skip confirmation prompt\n"
}

// conversationsSubcommand is the parser row.
func conversationsSubcommand() SubcommandSpec {
	return SubcommandSpec{
		Name:   "conversations",
		Short:  "Manage saved conversations (list, clean, compact)",
		HelpFn: usageConversations,
		RunJ:   runConversationsParent,
		Subs: []SubSubSpec{
			{Name: "list", Short: "List saved conversations and disk usage",
				RunJ: runConversationsList, HelpFn: usageConversationsList},
			{Name: "clean", Short: "Delete old or specific saved conversations",
				RunJ: runConversationsClean, HelpFn: usageConversationsClean},
			{Name: "compact", Short: "Shrink idle conversations, keeping the originals as backups",
				RunJ: runConversationsCompact, HelpFn: usageConversationsCompact},
		},
	}
}

// runConversationsParent prints the parent usage block when invoked bare,
// the way the reference's own parent commands do.
func runConversationsParent(j *JetskiCLI, args []string) error {
	out := j.Out
	if out == nil {
		out = os.Stdout
	}
	if len(args) > 0 {
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
	fmt.Fprint(out, usageConversations(progName(j)))
	return nil
}

// progName is the binary name the help blocks print.
func progName(j *JetskiCLI) string {
	if j != nil && j.Name != "" {
		return j.Name
	}
	return "agy"
}

// runConversationsList implements `conversations list`.
func runConversationsList(j *JetskiCLI, args []string) error {
	out := j.Out
	if out == nil {
		out = os.Stdout
	}
	opts := conversations.ListOptions{Limit: 20, Sort: conversations.SortSize}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			fmt.Fprint(out, usageConversationsList(progName(j)))
			return nil
		case "--limit":
			v, ok := nextArg(args, &i)
			if !ok {
				return fmt.Errorf("flag needs an argument: --limit")
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return fmt.Errorf("invalid --limit %q", v)
			}
			opts.Limit = n
		case "--sort":
			v, ok := nextArg(args, &i)
			if !ok {
				return fmt.Errorf("flag needs an argument: --sort")
			}
			key, err := conversations.ParseSortKey(v)
			if err != nil {
				return cliError(err)
			}
			opts.Sort = key
		default:
			return fmt.Errorf("unknown flag %q", args[i])
		}
	}

	rows, err := conversations.List(conversations.DefaultStore())
	if err != nil {
		return err
	}
	conversations.Sort(rows, opts.Sort)
	conversations.RenderList(out, rows, opts)
	return nil
}

// runConversationsClean implements `conversations clean`.
func runConversationsClean(j *JetskiCLI, args []string) error {
	out := j.Out
	if out == nil {
		out = os.Stdout
	}
	opts := conversations.PlanOptions{}
	yes := false
	var ids []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			fmt.Fprint(out, usageConversationsClean(progName(j)))
			return nil
		case "--dry-run":
			opts.DryRun = true
		case "-y", "--yes":
			yes = true
		case "--keep-recent":
			v, ok := nextArg(args, &i)
			if !ok {
				return fmt.Errorf("flag needs an argument: --keep-recent")
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return fmt.Errorf("invalid --keep-recent %q", v)
			}
			opts.KeepRecent = n
		case "--min-size":
			v, ok := nextArg(args, &i)
			if !ok {
				return fmt.Errorf("flag needs an argument: --min-size")
			}
			n, err := conversations.ParseByteSize(v)
			if err != nil {
				return cliError(err)
			}
			opts.MinSize = n
		case "--older-than":
			v, ok := nextArg(args, &i)
			if !ok {
				return fmt.Errorf("flag needs an argument: --older-than")
			}
			d, err := conversations.ParseDuration(v)
			if err != nil {
				return cliError(err)
			}
			opts.OlderThan = d
			opts.HasOlderThan = true
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag %q", args[i])
			}
			ids = append(ids, args[i])
		}
	}
	opts.IDs = ids

	if opts.Empty() {
		return cliError(fmt.Errorf("specify at least one filter (--older-than, --keep-recent, --min-size, or conversation IDs)"))
	}

	store := conversations.DefaultStore()
	// `clean` nests subagents under their parents; `list` does not.
	rows, err := conversations.ListTree(store)
	if err != nil {
		return err
	}
	plan, err := conversations.BuildPlan(rows, opts)
	if err != nil {
		return cliError(err)
	}
	conversations.RenderPlan(out, plan, opts)
	if plan.Empty() || opts.DryRun {
		return nil
	}

	if !yes {
		if !confirmDelete(out, plan) {
			fmt.Fprintln(out, "Cancelled.")
			return nil
		}
	}
	deleted, bytes, err := conversations.Execute(store, plan)
	if err != nil {
		return err
	}
	conversations.RenderDeleted(out, deleted, bytes)
	return nil
}

// confirmDelete asks the reference's own question.
//
//	Proceed to delete 4 main conversation(s) and 0 subagent(s)? [y/N]:
//
// The prompt is only asked when stdin is a terminal-less stream that can
// answer; otherwise the answer is "no", the same as pressing Enter.
func confirmDelete(out io.Writer, plan conversations.Plan) bool {
	if plan.SubagentCount > 0 {
		fmt.Fprintf(out, "Proceed to delete %d main conversation(s) and %d subagent(s)? [y/N]: ",
			plan.MainCount, plan.SubagentCount)
	} else {
		fmt.Fprintf(out, "Proceed to delete %d conversation(s)? [y/N]: ", plan.MainCount)
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(out)
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	fmt.Fprintln(out)
	return ans == "y" || ans == "yes"
}

// cliError prefixes a handler error the way the reference prints it.
//
// 【一手】 Every `conversations` failure the reference produces starts with
// `Error: ` — `Error: invalid byte size "hello" (examples: 10MB, 500KB,
// 1GB)`, `Error: specify at least one filter (…)`, `Error: conversation
// "x" not found`. The prefix is part of the message the user sees, so it is
// carried here rather than left to the host, which prints handler errors
// bare.
func cliError(err error) error {
	if err == nil {
		return nil
	}
	if strings.HasPrefix(err.Error(), "Error: ") {
		return err
	}
	return fmt.Errorf("Error: %w", err)
}

// nextArg consumes the value that follows a flag.
func nextArg(args []string, i *int) (string, bool) {
	if *i+1 >= len(args) {
		return "", false
	}
	*i++
	return args[*i], true
}

// usageConversationsCompact is the `compact` block.
//
// 【一手】 agy 1.5.20, `agy conversations compact --help`, byte for byte.
func usageConversationsCompact(n string) string {
	return "Usage: " + n + " conversations compact [flags] [id...]\n" +
		"\n" +
		"Shrink idle conversations, keeping the originals as backups\n" +
		"\n" +
		"Flags:\n" +
		"  --delete-backups  Delete pre-compact backups (all, or only the given IDs)\n" +
		"  --dry-run         Preview matched conversations without modifying disk\n" +
		"  -h                Show help\n" +
		"  --help            Show help\n" +
		"  --undo            Restore the given conversations from their pre-compact backups\n" +
		"  -y                Short alias for --yes\n" +
		"  --yes             Skip confirmation prompt\n"
}

// runConversationsCompact implements `conversations compact`.
func runConversationsCompact(j *JetskiCLI, args []string) error {
	out := j.Out
	if out == nil {
		out = os.Stdout
	}
	var opts conversations.CompactOptions
	yes, undo, deleteBackups := false, false, false
	var ids []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			fmt.Fprint(out, usageConversationsCompact(progName(j)))
			return nil
		case "--dry-run":
			opts.DryRun = true
		case "-y", "--yes":
			yes = true
		case "--undo":
			undo = true
		case "--delete-backups":
			deleteBackups = true
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag %q", args[i])
			}
			ids = append(ids, args[i])
		}
	}
	opts.IDs = ids

	root := conversations.StoreRoot()

	if deleteBackups {
		n, err := conversations.DeleteBackups(root, ids)
		if err != nil {
			return cliError(err)
		}
		if n == 0 {
			fmt.Fprintln(out, "No backups to delete.")
			return nil
		}
		fmt.Fprintf(out, "Deleted %d backup(s).\n", n)
		return nil
	}

	if undo {
		if len(ids) == 0 {
			return cliError(fmt.Errorf("--undo needs at least one conversation ID"))
		}
		restored, err := conversations.UndoCompact(ids)
		if err != nil {
			return cliError(err)
		}
		for _, id := range restored {
			fmt.Fprintf(out, "Restored %s.\n", id)
		}
		return nil
	}

	rows, err := conversations.List(conversations.DefaultStore())
	if err != nil {
		return err
	}
	plan, err := conversations.PlanCompact(rows, opts)
	if err != nil {
		return cliError(err)
	}
	conversations.RenderCompactPlan(out, plan, opts)
	if plan.Empty() || opts.DryRun {
		return nil
	}

	if !yes {
		if !confirmCompact(out, plan) {
			fmt.Fprintln(out, "Cancelled.")
			return nil
		}
	}
	res, err := conversations.ExecuteCompact(plan)
	if err != nil {
		return err
	}
	conversations.RenderCompactResult(out, res, progName(j))
	return nil
}

// confirmCompact asks before rewriting anything, in the shape `clean` uses.
func confirmCompact(out io.Writer, plan conversations.CompactPlan) bool {
	fmt.Fprintf(out, "Proceed to compact %d conversation(s)? [y/N]: ", len(plan.Matched))
	var answer string
	if _, err := fmt.Fscan(os.Stdin, &answer); err != nil {
		return false
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}
