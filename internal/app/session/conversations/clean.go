package conversations

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/features/presence"
)

// PlanOptions is the `clean` command's flag set.
type PlanOptions struct {
	// DryRun previews without touching disk.
	DryRun bool
	// OlderThan matches conversations last modified longer ago than this.
	OlderThan time.Duration
	// HasOlderThan distinguishes "not set" from a zero duration.
	HasOlderThan bool
	// KeepRecent protects the N most recently modified conversations.
	// Zero protects none.
	KeepRecent int
	// MinSize matches conversations at least this large. Zero matches all.
	MinSize int64
	// IDs names conversations explicitly. A name may be a full id or an
	// unambiguous prefix.
	IDs []string
}

// Empty reports whether no filter was given at all. The reference refuses
// that case rather than defaulting to "delete everything":
//
//	Error: specify at least one filter (--older-than, --keep-recent, --min-size, or conversation IDs)
func (o PlanOptions) Empty() bool {
	return !o.HasOlderThan && o.KeepRecent <= 0 && o.MinSize <= 0 && len(o.IDs) == 0
}

// Plan is what a `clean` invocation would do.
type Plan struct {
	// Matched is every conversation selected for deletion, in print order:
	// each main row followed by its selected subagents.
	Matched []Info
	// MainCount and SubagentCount split Matched by role.
	MainCount     int
	SubagentCount int
	// Bytes is the total to reclaim.
	Bytes int64
}

// Empty reports whether the plan selects nothing.
func (p Plan) Empty() bool { return len(p.Matched) == 0 }

// BuildPlan selects conversations to delete.
//
// The selection rules, each verified against the 1.5.19 binary:
//
//   - A subagent is never selected on its own merit — it follows its parent.
//     `--min-size` on a small subagent of a large parent still deletes the
//     subagent, because the parent went.
//   - `--keep-recent N` protects the N most recently modified MAIN
//     conversations and everything beneath them. A protected parent's
//     subagents are protected with it.
//   - `--older-than D` and `--min-size S` must BOTH hold when both are given.
//   - Explicit IDs are additive: they are selected regardless of the other
//     filters, and an id that does not resolve is an error, not a silent
//     no-op.
func BuildPlan(rows []Info, opts PlanOptions) (Plan, error) {
	// Resolve explicit ids first so a typo fails before anything else.
	explicit, err := resolveIDs(rows, opts.IDs)
	if err != nil {
		return Plan{}, err
	}

	// Order a copy by recency for the keep-recent guard; the caller's slice
	// is left in its presentation order.
	byRecency := append([]Info(nil), rows...)
	sort.SliceStable(byRecency, func(a, b int) bool {
		if !byRecency[a].ModTime.Equal(byRecency[b].ModTime) {
			return byRecency[a].ModTime.After(byRecency[b].ModTime)
		}
		return byRecency[a].ID < byRecency[b].ID
	})
	protected := make(map[string]bool, opts.KeepRecent)
	for i := 0; i < opts.KeepRecent && i < len(byRecency); i++ {
		protected[byRecency[i].ID] = true
	}

	cutoff := time.Time{}
	if opts.HasOlderThan {
		cutoff = time.Now().Add(-opts.OlderThan)
	}

	// The plan prints size-descending with id-ascending ties, which is NOT
	// the order `list` uses — see SortPlan.
	rows = append([]Info(nil), rows...)
	SortPlan(rows)

	// A conversation another process is driving is never deleted, whatever
	// the filters say. See the `presence` package for the measurement: the
	// reference drops a locked conversation from the plan, and without this
	// check the clone deletes a conversation that is in use.
	inUse := presence.HeldSet(storeRoot(), candidateIDs(rows))

	var plan Plan
	for _, row := range rows {
		// A protected parent protects its subtree, and a locked parent does
		// too: its subagents belong to a running session.
		if inUse[row.ID] || anyHeldInSubtree(row, inUse) {
			continue
		}
		selectMain := explicit[row.ID] || (!protected[row.ID] && matches(row, opts, cutoff))
		if !selectMain {
			continue
		}
		plan.Matched = append(plan.Matched, withSelectedSubagents(row))
		plan.MainCount++
		// Count the whole subtree: a grandchild is a subagent too. On a real
		// store 162 rows sit at depth 1 and 86 at depth 2, so counting only
		// the immediate children reported 10 where the reference said 12.
		plan.SubagentCount += countSubagents(row.Subagents)
		plan.Bytes += row.TotalBytes()
	}
	return plan, nil
}

// matches applies the size and age filters to one row.
func matches(row Info, opts PlanOptions, cutoff time.Time) bool {
	if opts.HasOlderThan && !row.ModTime.Before(cutoff) {
		return false
	}
	if opts.MinSize > 0 && row.SizeBytes < opts.MinSize {
		return false
	}
	return true
}

// candidateIDs is every id the plan could select, subagents included.
func candidateIDs(rows []Info) []string {
	var out []string
	var walk func([]Info)
	walk = func(in []Info) {
		for _, r := range in {
			out = append(out, r.ID)
			walk(r.Subagents)
		}
	}
	walk(rows)
	return out
}

// anyHeldInSubtree reports whether any of a row's subagents is locked.
//
// A subagent's lock means its parent's session is still running it, so the
// parent must not be deleted either — deleting the parent takes the whole
// tree on disk.
func anyHeldInSubtree(row Info, held map[string]bool) bool {
	for _, s := range row.Subagents {
		if held[s.ID] || anyHeldInSubtree(s, held) {
			return true
		}
	}
	return false
}

// countSubagents counts a row's whole descendant subtree.
func countSubagents(subs []Info) int {
	n := len(subs)
	for _, s := range subs {
		n += countSubagents(s.Subagents)
	}
	return n
}

// withSelectedSubagents copies the row with its subagents attached. Every
// subagent goes with its parent — a parent's deletion takes the whole tree
// on disk, so printing a partial tree would understate what is reclaimed.
func withSelectedSubagents(row Info) Info {
	out := row
	out.Subagents = append([]Info(nil), row.Subagents...)
	return out
}

// resolveIDs maps each requested id or prefix onto a row. A prefix that
// matches more than one conversation is an error: deleting an ambiguous
// match is how the wrong conversation gets removed.
func resolveIDs(rows []Info, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	all := flatten(rows)
	for _, want := range ids {
		want = strings.TrimSpace(want)
		if want == "" {
			continue
		}
		var hit []string
		for _, r := range all {
			if r.ID == want {
				hit = []string{r.ID}
				break
			}
			if strings.HasPrefix(r.ID, want) {
				hit = append(hit, r.ID)
			}
		}
		switch {
		case len(hit) == 1:
			out[hit[0]] = true
		case len(hit) == 0:
			return nil, fmt.Errorf("conversation %q not found", want)
		default:
			return nil, fmt.Errorf("conversation %q is ambiguous (%d matches)", want, len(hit))
		}
	}
	return out, nil
}

// flatten returns every row, subagents included.
func flatten(rows []Info) []Info {
	var out []Info
	var walk func([]Info)
	walk = func(in []Info) {
		for _, r := range in {
			out = append(out, r)
			walk(r.Subagents)
		}
	}
	walk(rows)
	return out
}

// RenderPlan writes the plan table, in the reference's own shape.
//
// 【一手】 The geometry was measured byte by byte on a real store. The ID
// column is 44 characters wide INCLUDING any tree prefix, so SIZE starts at
// column 46 for a main row (`  ` + 44) and for a subagent row (`  ├─ ` + 36 +
// 5 pad). That is why a child's ID is padded to 36 and a main row's to 44:
// the connector occupies part of the same field rather than shifting the
// columns right. Getting this wrong moves SIZE, MODIFIED and ROLE on every
// row, which is what a 222-line diff on a 110-row plan looks like.
func RenderPlan(w io.Writer, p Plan, opts PlanOptions) {
	if p.Empty() {
		fmt.Fprintln(w, "No conversations matched.")
		return
	}
	switch {
	case p.SubagentCount > 0:
		fmt.Fprintf(w, "Matched %d main conversation(s) and %d subagent(s) to delete (%s on disk):\n",
			p.MainCount, p.SubagentCount, FormatBytes(p.Bytes))
	default:
		fmt.Fprintf(w, "Matched %d conversation(s) to delete (%s on disk):\n",
			p.MainCount, FormatBytes(p.Bytes))
	}
	// `ID` sits at column 2, not 0: the header carries the same two-space
	// left margin the rows do.
	//
	// ID, SIZE and ROLE all size to the widest value PRINTED, floor the
	// header word — the same rule `conversations list` and `compact` use.
	// 【一手】 agy 1.5.20: a single-row plan with a `390.6 KB` conversation
	// prints `ID … SIZE      MODIFIED    ROLE  TITLE`, i.e. an 8-wide SIZE and
	// a 4-wide ROLE, while the clone used to hard-code 10 and 8 and printed
	// two extra spaces in each.
	col := planColumnWidths(p)
	fmt.Fprintf(w, "  %-*s  %-*s  %-10s  %-*s  %s\n",
		col.id, "ID", col.size, "SIZE", "MODIFIED", col.role, "ROLE", "TITLE")
	for _, row := range p.Matched {
		// The SIZE cell is the row's own footprint; the subtree total shows
		// up only in the "(%s with subagents)" title suffix.
		writePlanRow(w, row, "", row.SizeBytes, col)
		writeSubagentRows(w, row.Subagents, "", col)
	}
	if opts.DryRun {
		fmt.Fprintln(w, "\nDry run only; no changes made.")
	}
}

// writeSubagentRows draws the tree with the reference's box-drawing
// connectors: `├─` for every child but the last, `└─` for the last. Each
// level adds three characters of indent, so a grandchild's connector starts
// at column 5.
func writeSubagentRows(w io.Writer, subs []Info, indent string, col planColumns) {
	// Children print size-descending at EVERY depth, the same key the plan's
	// top level uses.
	//
	// 【一手】 The reference's tree is 4.7, 4.4, 4.0, 3.4, 1.2 MB down one
	// level and 5.0, 4.5 MB down the next — not id order, which would put
	// `1b624cbd` and `20ebc3c3` ahead of `8774a49b`.
	kids := append([]Info(nil), subs...)
	SortPlan(kids)
	subs = kids
	for i, s := range subs {
		conn := "├─"
		if i == len(subs)-1 {
			conn = "└─"
		}
		writePlanRow(w, s, indent+conn+" ", s.SizeBytes, col)
		writeSubagentRows(w, s.Subagents, indent+"   ", col)
	}
}

// writePlanRow writes one row. The ID field is 44 wide including the prefix,
// so the prefix is padded into the same field the bare id would occupy.
func writePlanRow(w io.Writer, row Info, prefix string, size int64, col planColumns) {
	title := row.PlanTitle()
	if row.Role == RoleMain && row.HasSubagents() {
		title = fmt.Sprintf("%s (%s with subagents)", title, FormatBytes(row.TotalBytes()))
	}
	idField := prefix + row.ID
	fmt.Fprintf(w, "  %-*s  %-*s  %-10s  %-*s  %s\n",
		col.id, idField,
		col.size, FormatBytes(size),
		row.ModTime.Format("2006-01-02"),
		col.role, string(row.Role),
		title,
	)
}

// planColumns are the three adaptive column widths `RenderPlan` uses.
type planColumns struct {
	id, size, role int
}

// planColumnWidths measures the widest value each adaptive column will print,
// over the whole tree, with the header word as the floor.
func planColumnWidths(p Plan) planColumns {
	col := planColumns{id: 2, size: 4, role: 4} // "ID", "SIZE", "ROLE"
	var walk func(rows []Info)
	walk = func(rows []Info) {
		for _, row := range rows {
			// The ID column measures the bare id only: the tree connectors
			// live INSIDE that field for subagent rows, they do not widen it.
			// 【一手】 a plan whose ids are all 36 characters prints a 36-wide
			// ID column whether or not the plan has a subagent tree under it.
			if n := len(row.ID); n > col.id {
				col.id = n
			}
			if n := len(FormatBytes(row.SizeBytes)); n > col.size {
				col.size = n
			}
			if n := len(string(row.Role)); n > col.role {
				col.role = n
			}
			walk(row.Subagents)
		}
	}
	walk(p.Matched)
	return col
}

// Execute removes every conversation in the plan.
//
// The order is depth-first, children before parents: a subagent's files are
// independent of its parent's, but deleting the parent first would leave the
// store momentarily claiming a parent that is gone while its children
// remain, which is the state the index's own consistency rules forbid.
func Execute(st Store, p Plan) (deleted int, bytes int64, err error) {
	var walk func(rows []Info) error
	walk = func(rows []Info) error {
		for _, row := range rows {
			if werr := walk(row.Subagents); werr != nil {
				return werr
			}
			if derr := st.Delete(row.ID); derr != nil {
				return fmt.Errorf("delete %s: %w", row.ID, derr)
			}
			deleted++
			bytes += row.SizeBytes
		}
		return nil
	}
	if err := walk(p.Matched); err != nil {
		return deleted, bytes, err
	}
	// A deleted conversation's pre-compact backup goes with it.
	//
	// 【一手】 1.5.20's first release note: "`agy conversations clean` removes
	// backups alongside deleted conversations." Measured: with a
	// conversations_precompact/<id>.db beside a matching conversation, `clean
	// --yes --min-size 1KB` leaves the backup directory EMPTY. The reference
	// says nothing about it in the plan or the summary — the only evidence is
	// the directory afterwards — so this deletes them quietly, and a missing
	// backup is not an error.
	for _, row := range p.Matched {
		removeBackupTree(row)
	}
	return deleted, bytes, nil
}

// removeBackupTree drops the pre-compact backup for a conversation and, for a
// main row, for every subagent beneath it.
func removeBackupTree(row Info) {
	_ = os.Remove(backupPath(storeRoot(), row.ID))
	for _, sub := range row.Subagents {
		removeBackupTree(sub)
	}
}

// RenderDeleted writes the post-delete summary.
//
//	Deleted 4 conversation(s), reclaimed 960.0 KB.
func RenderDeleted(w io.Writer, deleted int, bytes int64) {
	fmt.Fprintf(w, "Deleted %d conversation(s), reclaimed %s.\n", deleted, FormatBytes(bytes))
}

// DefaultStore is the on-disk store the CLI uses.
func DefaultStore() Store { return diskStore{} }

// diskStore is the production Store: the reference's own config directory.
type diskStore struct{}
