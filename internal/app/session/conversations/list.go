package conversations

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
)

// Role is one row's place in a subagent tree.
type Role string

const (
	// RoleMain is a conversation the user started.
	RoleMain Role = "main"
	// RoleSubagent is a conversation a subagent ran. The reference only ever
	// deletes these together with their parent, never on their own.
	RoleSubagent Role = "subagent"
)

// Info is one conversation as `agy conversations` presents it.
//
// SizeBytes is the conversation's own `.db` file, NOT its -wal/-shm
// siblings and not its subagents. 【一手】 Measured on a copy of a real
// store: 1,122 `.db` files totalled 970.2 MiB where the binary printed
// `total 970.3 MB`, while `.db`+`-wal`+`-shm` totalled 981.0 MiB — so the
// reference sums the `.db` files alone.
type Info struct {
	// ID is the conversation id, the file's basename without `.db`.
	ID string
	// Title is the row label: the AI-written summary, else the raw first
	// user message, else `(untitled)`.
	Title string
	// SizeBytes is the conversation's total on-disk footprint: its `.db`
	// file plus any `.pb` sibling.
	//
	// 【一手】 The `.pb` sibling is part of the row's size, not a separate
	// entry: on a real store, `212c97fc-…` printed `687.1 KB` where its
	// `.db` alone is 384.0 KB and its `.pb` is 310,364 B — 384.0 + 303.1 =
	// 687.1. Three such conversations accounted for the whole 0.4 MB gap
	// between a `.db`-only total (969.9 MB) and the reference's own
	// (970.3 MB).
	SizeBytes int64
	// ModTime is the file's modification time — the MODIFIED column, and
	// what `--older-than` and `--keep-recent` measure.
	ModTime time.Time
	// Status is the short status word the STATUS column prints.
	//
	// 【一手】 It is NOT the index's `status` column. On a real store the
	// reference printed `idle` on all 1,120 rows, including the one row whose
	// index status is CASCADE_RUN_STATUS_RUNNING and the 150 whose status is
	// empty. Holding a BEGIN EXCLUSIVE lock on a conversation's `.db` from
	// another process did not change it either. The column therefore reflects
	// this process's own registry of live sessions, which a standalone
	// `conversations list` invocation never populates — hence `idle` on
	// every row. Earlier drafts of this file mapped the index enum onto the
	// column and printed a blank for an empty status; that was wrong, and
	// this field now carries the measured behaviour instead.
	Status string
	// ParentID is set for a subagent row.
	ParentID string
	// Role is RoleMain or RoleSubagent.
	Role Role
	// Subagents are this conversation's subagent conversations, nested.
	Subagents []Info
}

// TitleWidth is the TITLE column's width in runes. A longer title is cut and
// terminated with an ellipsis.
//
// 【一手】 Measured on a real store: the one title the reference truncated
// rendered as exactly 60 runes ending in `…`, e.g.
// `Count from 1 to 5, each number on a new line with bold **nu…`.
const TitleWidth = 60

// PlanTitleWidth is the TITLE column's width in `clean`'s plan table, which
// is narrower than `list`'s.
//
// 【一手】 The same three titles truncate at 60 runes in `list` and at 50 in
// `clean`: `Count from 1 to 5, each number on a new line with bold **nu…`
// versus `Count from 1 to 5, each number on a new line with…`.
const PlanTitleWidth = 50

// DisplayTitle is the row's TITLE cell.
//
// Two details are measured rather than assumed:
//
//   - Internal runs of whitespace are PRESERVED. A title stored as
//     `x  /learn  y  /goal` prints with its double spaces intact, so the
//     reference does not collapse fields the way a `strings.Fields` join
//     would.
//   - A title longer than TitleWidth is cut to TitleWidth-1 runes plus `…`,
//     counted in runes so a CJK title is not cut three bytes early.
//
// The empty title prints `(untitled)`.
func (i Info) DisplayTitle() string {
	t := strings.TrimSpace(i.Title)
	if t == "" {
		return "(untitled)"
	}
	return truncateRunes(t, TitleWidth)
}

// PlanTitle is DisplayTitle at `clean`'s narrower width.
func (i Info) PlanTitle() string {
	t := strings.TrimSpace(i.Title)
	if t == "" {
		return "(untitled)"
	}
	return truncateRunes(t, PlanTitleWidth)
}

// truncateRunes cuts s to at most width runes, ending in an ellipsis when it
// had to cut.
func truncateRunes(s string, width int) string {
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	return string(r[:width-1]) + "…"
}

// TotalBytes is this conversation plus everything beneath it.
func (i Info) TotalBytes() int64 {
	n := i.SizeBytes
	for _, s := range i.Subagents {
		n += s.TotalBytes()
	}
	return n
}

// HasSubagents reports whether the row owns any subagent conversation.
func (i Info) HasSubagents() bool { return len(i.Subagents) > 0 }

// Store is the part of the conversation store this package reads. It exists
// so the policy below can be tested without a real store on disk.
type Store interface {
	// Root is the store directory (the one holding conversations/ and
	// conversation_summaries.db).
	Root() string
	// Summaries returns one row per indexed conversation.
	Summaries() ([]convstore.Summary, error)
	// SubagentParents maps a subagent conversation id to its parent id.
	SubagentParents() (map[string]string, error)
	// Delete removes one conversation's files.
	Delete(id string) error
}

// StatusIdle is the STATUS column's value for a conversation no live session
// in this process is driving.
//
// The reference's own string table carries `idle` immediately beside its
// `sort`/`size`/`main` literals — the same cluster as the `list` flags — which
// is consistent with it being this column's word rather than an index enum.
const StatusIdle = "idle"

// List builds the rows `agy conversations list` prints.
//
// 【一手】 `list` prints a FLAT table: on a real store its 1,120 rows contain
// no tree connectors at all, and every subagent conversation appears as its
// own row. That is the opposite of `clean`, which nests them — so the two
// commands share the scan and differ in presentation. Getting this wrong is
// visible immediately: nesting in `list` drops 12 of 1,120 rows.
//
// A conversation the index does not know is still listed — it is a file the
// user can resume, and the reference lists it with `(untitled)` — because
// `list` is about disk usage, not about the index.
func List(st Store) ([]Info, error) {
	root := st.Root()
	sums, err := st.Summaries()
	if err != nil {
		return nil, err
	}
	// The parent link lives on the index row itself
	// (`parent_conversation_id`), not in the subagent metadata files: the
	// index has 248 rows carrying it on a real store, and the row for a
	// known subagent (8774a49b) points at its parent (5d8b143e) there.
	parents := make(map[string]string, len(sums))
	byID := make(map[string]convstore.Summary, len(sums))
	for _, s := range sums {
		byID[s.ConversationID] = s
		if s.ParentConversationID != "" && s.ParentConversationID != s.ConversationID {
			parents[s.ConversationID] = s.ParentConversationID
		}
	}

	infos, err := scanFiles(root, byID, parents)
	if err != nil {
		return nil, err
	}
	return infos, nil
}

// ListTree is List with the subagent rows nested under their parents — the
// shape `clean` prints. `list` uses the flat List.
func ListTree(st Store) ([]Info, error) {
	flat, err := List(st)
	if err != nil {
		return nil, err
	}
	return nest(flat), nil
}

// scanFiles stats every conversation file under root/conversations.
func scanFiles(root string, byID map[string]convstore.Summary, parents map[string]string) ([]Info, error) {
	dir := filepath.Join(root, "conversations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Info, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".db")
		fi, err := e.Info()
		if err != nil {
			continue
		}
		info := Info{
			ID:        id,
			SizeBytes: fi.Size() + sidecarSize(dir, id),
			ModTime:   fi.ModTime(),
			Role:      RoleMain,
		}
		if parent, ok := parents[id]; ok && parent != "" && parent != id {
			info.ParentID = parent
			info.Role = RoleSubagent
		}
		if s, ok := byID[id]; ok {
			info.Title = firstNonEmpty(s.Title, s.Preview)
		}
		info.Status = StatusIdle
		out = append(out, info)
	}
	return out, nil
}

// nest attaches every subagent row under its parent, recursively, and
// returns the main rows.
//
// The store nests deeper than one level: on a real index 162 rows sit at
// nesting_depth 1 and 86 at depth 2, so a single-pass attach drops every
// grandchild. An orphan (a subagent whose parent is not on disk) is promoted
// to a main row rather than dropped — its bytes are on disk either way, and
// `clean` must be able to reclaim them.
func nest(flat []Info) []Info {
	children := make(map[string][]Info)
	byID := make(map[string]bool, len(flat))
	for _, i := range flat {
		byID[i.ID] = true
	}
	var roots []Info
	for _, i := range flat {
		if i.Role == RoleSubagent && byID[i.ParentID] && i.ParentID != i.ID {
			children[i.ParentID] = append(children[i.ParentID], i)
			continue
		}
		i.Role = RoleMain
		i.ParentID = ""
		roots = append(roots, i)
	}
	var attach func(nodes []Info) []Info
	attach = func(nodes []Info) []Info {
		out := make([]Info, len(nodes))
		for idx, n := range nodes {
			kids := children[n.ID]
			n.Subagents = attach(kids)
			out[idx] = n
		}
		return out
	}
	return attach(roots)
}

// sidecarSize returns the size of a conversation's `.pb` sibling, or 0 when
// it has none.
//
// The `.pb` file carries the conversation's trajectory summary; the reference
// counts it as part of the conversation it belongs to, so a row's SIZE and
// the list's total both include it.
func sidecarSize(dir, id string) int64 {
	fi, err := os.Stat(filepath.Join(dir, id+".pb"))
	if err != nil || fi.IsDir() {
		return 0
	}
	return fi.Size()
}

// firstNonEmpty returns the first non-empty trimmed string.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// SortKey is the `--sort` value.
type SortKey string

const (
	// SortSize is the default: biggest first.
	SortSize SortKey = "size"
	// SortAge is oldest first.
	SortAge SortKey = "age"
)

// ParseSortKey validates a `--sort` argument.
func ParseSortKey(s string) (SortKey, error) {
	switch SortKey(strings.ToLower(strings.TrimSpace(s))) {
	case "", SortSize:
		return SortSize, nil
	case SortAge:
		return SortAge, nil
	default:
		return "", fmt.Errorf("invalid --sort %q (want size or age)", s)
	}
}

// Sort orders rows in place.
//
// Ties break on modification time, newest first, and only then on id.
//
// 【一手】 The tie-break is measured, not guessed. On a real store the
// reference printed five 576.0 KB conversations in the order
// 6486ea39, d32cb324, be05c7e5, 524e359a, efa140c3, whose `.db` mtimes are
// 19:55:56.276612, .205436, .202303, .202007, .201730 — strictly newest
// first. An id-ascending tie-break (the obvious choice) put them in a
// different order and produced a 2,118-line diff on a 1,122-row store.
func Sort(infos []Info, key SortKey) {
	for i := range infos {
		Sort(infos[i].Subagents, key)
	}
	sort.SliceStable(infos, func(a, b int) bool {
		x, y := infos[a], infos[b]
		switch key {
		case SortAge:
			if !x.ModTime.Equal(y.ModTime) {
				return x.ModTime.Before(y.ModTime)
			}
		default:
			if x.SizeBytes != y.SizeBytes {
				return x.SizeBytes > y.SizeBytes
			}
			if !x.ModTime.Equal(y.ModTime) {
				return x.ModTime.After(y.ModTime)
			}
		}
		return x.ID < y.ID
	})
}

// ListOptions is the `list` command's flag set.
type ListOptions struct {
	// Limit caps the rows printed; 0 means every row.
	Limit int
	// Sort is the ordering key.
	Sort SortKey
}

// RenderList writes the `list` table exactly as the reference does.
//
// The layout was captured from the 1.5.19 binary; the widths are the
// reference's own (36-char id, 9-char size, 16-char modified, 6-char status).
func RenderList(w io.Writer, rows []Info, opts ListOptions) {
	if len(rows) == 0 {
		fmt.Fprintln(w, "No saved conversations found.")
		return
	}
	var total int64
	for _, r := range rows {
		total += r.SizeBytes
	}
	fmt.Fprintf(w, "Saved conversations: %d (total %s)\n\n", len(rows), FormatBytes(total))

	limit := opts.Limit
	if limit <= 0 || limit > len(rows) {
		limit = len(rows)
	}
	// BOTH the ID and SIZE columns are as wide as the widest value PRINTED,
	// with the header word as the floor — neither is a fixed width.
	//
	// 【一手】 agy 1.5.20. SIZE: a lone `20.7 MB` row prints a 7-wide cell
	// (`SIZE     MODIFIED`) while a store whose widest value is `273.3 MB`
	// prints 8 (`SIZE      MODIFIED`). ID: a store whose only id is `bbb`
	// prints a 3-wide cell (`ID   SIZE`) while a real 36-character UUID prints
	// 36 (`ID                                    SIZE`). A fixed width is wrong in
	// both directions on both columns.
	idWidth := 2   // len("ID")
	sizeWidth := 4 // len("SIZE")
	for _, r := range rows[:limit] {
		if n := len(r.ID); n > idWidth {
			idWidth = n
		}
		if n := len(FormatBytes(r.SizeBytes)); n > sizeWidth {
			sizeWidth = n
		}
	}
	fmt.Fprintf(w, "%-*s  %-*s  %-16s  %-6s  %s\n", idWidth, "ID", sizeWidth, "SIZE", "MODIFIED", "STATUS", "TITLE")

	for _, r := range rows[:limit] {
		fmt.Fprintf(w, "%-*s  %-*s  %-16s  %-6s  %s\n",
			idWidth, r.ID,
			sizeWidth, FormatBytes(r.SizeBytes),
			r.ModTime.Format("2006-01-02 15:04"),
			r.Status,
			r.DisplayTitle(),
		)
	}
	if limit < len(rows) {
		fmt.Fprintf(w, "\nShowing %d of %d conversations (use --limit 0 to show all).\n", limit, len(rows))
	}
	// 【一手】 1.5.20 appends this trailer when pre-compact backups exist, and
	// ONLY then. It is not folded into the total above: with a 4.8 MB backup
	// beside a 20.7 MB conversation the header still read `(total 20.7 MB)`.
	// Shape, measured verbatim:
	//
	//	1 pre-compact backup(s) use 4.8 MB in /…/conversations_precompact.
	//	Undo:           agy conversations compact --undo <id>
	//	Delete backups: agy conversations compact --delete-backups
	if ids, err := ListBackups(storeRoot()); err == nil && len(ids) > 0 {
		fmt.Fprintf(w, "\n%d pre-compact backup(s) use %s in %s.\n",
			len(ids), FormatBytes(BackupBytes(storeRoot())), BackupDir(storeRoot()))
		fmt.Fprintln(w, "Undo:           agy conversations compact --undo <id>")
		fmt.Fprintln(w, "Delete backups: agy conversations compact --delete-backups")
	}
}

// SortPlan orders rows the way `clean` prints them: size descending, ties on
// id ascending.
//
// This is a DIFFERENT tie-break from Sort's. 【一手】 Measured on the same
// store, the 704.0 KB group prints as 8d7a322c, f8fd1001, e344ffc8 in `list`
// (mtime descending: .224633, .743781, .735551) but as 8d7a322c, e344ffc8,
// f8fd1001 in `clean` (id ascending). All six of `clean`'s tie groups are
// id-ascending, while only three of `list`'s thirteen are, so one shared
// comparator cannot produce both orders.
func SortPlan(infos []Info) {
	sort.SliceStable(infos, func(a, b int) bool {
		if infos[a].SizeBytes != infos[b].SizeBytes {
			return infos[a].SizeBytes > infos[b].SizeBytes
		}
		return infos[a].ID < infos[b].ID
	})
}
