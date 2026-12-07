package conversations

// compact.go — `agy conversations compact`, added in 1.5.20.
//
// # What the reference does
//
// 1.5.20's first release note: "Added `agy conversations compact` to shrink
// idle saved conversations by deduplicating repeated turn metadata while
// keeping the original files as backups, with `--dry-run`, `--yes`, `--undo`,
// and `--delete-backups`."
//
// 【一手】 Measured on agy 1.5.20 against copies of a real store. The command
// selects conversations on two INDEPENDENT gates, and both had to be found by
// bisection because neither is mentioned in the release notes:
//
//   - IDLE: the conversation's `.db` must not have been modified in the last
//     10 minutes. A 9-minute-old file is skipped and an 11-minute-old one is
//     matched; the skip line names the window verbatim
//     (`Skipping 1 conversation(s) modified in the last 10m0s.`), which pins
//     the window as a fixed 10 minutes rather than a setting.
//   - SIZE: the conversation's `.db` must be at least 10 MiB. Bisected to the
//     page: 9.875 MiB (10,354,688 B) is skipped and 10.094 MiB (10,584,064 B)
//     is matched, so the threshold is exactly 10 MiB = 10,485,760 B.
//
// Conversations held by another process are skipped with their own line
// (`Skipping 1 conversation(s) open in another process.`), which is the same
// presence check `clean` already uses.
//
// # What it changes
//
// Measured by compacting a copy and diffing the file. On a 20.7 MB
// conversation (21,659,648 B → 17,465,344 B):
//
//   - every table keeps its ROW COUNT: steps 1613 → 1613, gen_metadata
//     506 → 506, executor_metadata 19 → 19;
//   - `executor_metadata`'s payload shrinks 352,496 → 203,644 B, and the rows
//     between the first and the last each lose bytes while rows 0 and 18 are
//     untouched — see dedupExecutorMetadata for the per-field rule;
//   - the freelist goes 31 pages → 0 AND `auto_vacuum` flips from 0 to 2
//     (INCREMENTAL), which means the reference does not vacuum in place: it
//     builds a new file and copies the data in. vacuumInto reproduces that,
//     and with it the exact page count (533) and file size.
//
// Both halves were recovered from the binary and from live captures; the
// payload half was originally left as a stated gap and has since been closed.
// `TestCompactPayloadMatchesReference` pins the per-row rule, and
// TestCompactRebuildsWithIncrementalAutoVacuum pins the file layout.

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"

	"github.com/justwasm/pigasus/internal/features/presence"
)

// CompactIdleWindow is how recently a conversation may have been touched and
// still be skipped.
//
// 【一手】 agy 1.5.20 prints `Skipping 1 conversation(s) modified in the last
// 10m0s.` for a file last written 9 minutes ago, and matches the same file at
// 11 minutes. The window is fixed.
const CompactIdleWindow = 10 * time.Minute

// CompactMinBytes is the smallest conversation the command will touch.
//
// 【一手】 agy 1.5.20, bisected on a copy of a real store: 10,354,688 B
// (9.875 MiB) is skipped, 10,584,064 B (10.094 MiB) is matched.
const CompactMinBytes = 10 * 1024 * 1024

// CompactOptions are the command's flags.
type CompactOptions struct {
	// DryRun previews without touching disk.
	DryRun bool
	// IDs names conversations explicitly. An explicit id bypasses the idle
	// and size gates — the reference compacts what you name — but not the
	// presence check.
	IDs []string
}

// CompactPlan is what `PlanCompact` selected.
type CompactPlan struct {
	// Matched is the conversations to compact, in print order: size
	// descending, id ascending on ties (the same order `clean` prints).
	Matched []Info
	// Bytes is the total to reclaim, summed over Matched.
	Bytes int64
	// SkippedRecent and SkippedOpen are the two skip counters. They are
	// printed only when non-zero, in this order, before the trailer.
	SkippedRecent int
	SkippedOpen   int
}

// Empty reports whether the plan selects nothing.
func (p CompactPlan) Empty() bool { return len(p.Matched) == 0 }

// PlanCompact selects conversations to compact against the wall clock.
func PlanCompact(rows []Info, opts CompactOptions) (CompactPlan, error) {
	return planCompactAt(rows, opts, time.Now())
}

// planCompactAt is PlanCompact with the clock supplied, so the idle gate can
// be tested without sleeping.
func planCompactAt(rows []Info, opts CompactOptions, now time.Time) (CompactPlan, error) {
	explicit, err := resolveIDs(rows, opts.IDs)
	if err != nil {
		return CompactPlan{}, err
	}

	rows = append([]Info(nil), rows...)
	SortPlan(rows)

	inUse := presence.HeldSet(storeRoot(), candidateIDs(rows))
	cutoff := now.Add(-CompactIdleWindow)

	var plan CompactPlan
	for _, row := range rows {
		// Subagents are compacted with their parent, never on their own:
		// the reference's plan prints main rows only.
		if row.Role == RoleSubagent {
			continue
		}
		if explicit[row.ID] {
			plan.Matched = append(plan.Matched, row)
			plan.Bytes += row.SizeBytes
			continue
		}
		if inUse[row.ID] {
			plan.SkippedOpen++
			continue
		}
		if row.ModTime.After(cutoff) {
			plan.SkippedRecent++
			continue
		}
		if row.SizeBytes < CompactMinBytes {
			continue
		}
		plan.Matched = append(plan.Matched, row)
		plan.Bytes += row.SizeBytes
	}
	return plan, nil
}

// RenderCompactPlan prints the plan.
//
// 【一手】 Byte-for-byte against agy 1.5.20. The table is FLAT and has no ROLE
// column — unlike `clean`, which nests subagents and carries one:
//
//	Matched 2 conversation(s) to compact (372.6 MB on disk):
//	  ID                                    SIZE      MODIFIED    TITLE
//	  5d8b143e-ab08-49d9-96cf-2ae2761bd2bf  273.3 MB  2026-11-29  (untitled)
//	  60df8fe9-3fef-97f8-8768-d78b54b49a00  99.3 MB   2026-11-29  (untitled)
//	Originals are kept as backups in <root>/conversations_precompact until you delete them.
//
//	Dry run only; no changes made.
//
// The skip lines are printed only when their counter is non-zero, and each
// ends the output on its own when nothing matched:
//
//	No conversations to compact.
//	Skipping 1 conversation(s) modified in the last 10m0s.
func RenderCompactPlan(w io.Writer, p CompactPlan, opts CompactOptions) {
	if p.Empty() {
		// 【一手】 Nothing matched prints only the two lines below. The
		// reference does NOT append "Dry run only; no changes made." here,
		// even when --dry-run was passed — measured on 1.5.20 against a store
		// whose only conversation was 9 minutes old:
		//
		//	No conversations to compact.
		//	Skipping 1 conversation(s) modified in the last 10m0s.
		fmt.Fprintln(w, "No conversations to compact.")
		printCompactSkips(w, p)
		return
	}

	fmt.Fprintf(w, "Matched %d conversation(s) to compact (%s on disk):\n",
		len(p.Matched), FormatBytes(p.Bytes))
	// Both the ID and the SIZE column size to the widest value printed, floor
	// the header word — the same rule `conversations list` uses. 【一手】
	// `273.3 MB` and `20.7 MB` print an 8-wide SIZE cell
	// (`SIZE      MODIFIED`) while `21.2 MB` prints 7 (`SIZE     MODIFIED`);
	// a 36-character id prints a 36-wide ID cell and `bbb` prints 3.
	idWidth := 2   // len("ID")
	sizeWidth := 4 // len("SIZE")
	for _, row := range p.Matched {
		if n := len(row.ID); n > idWidth {
			idWidth = n
		}
		if n := len(FormatBytes(row.SizeBytes)); n > sizeWidth {
			sizeWidth = n
		}
	}
	fmt.Fprintf(w, "  %-*s  %-*s  %-10s  %s\n", idWidth, "ID", sizeWidth, "SIZE", "MODIFIED", "TITLE")
	for _, row := range p.Matched {
		fmt.Fprintf(w, "  %-*s  %-*s  %-10s  %s\n",
			idWidth, row.ID,
			sizeWidth, FormatBytes(row.SizeBytes),
			row.ModTime.Format("2006-01-02"),
			compactTitle(row))
	}
	fmt.Fprintf(w, "Originals are kept as backups in %s until you delete them.\n",
		BackupDir(storeRoot()))
	printCompactSkips(w, p)
	if opts.DryRun {
		fmt.Fprintln(w, "\nDry run only; no changes made.")
	}
}

// printCompactSkips writes the skip lines that follow a plan.
func printCompactSkips(w io.Writer, p CompactPlan) {
	if p.SkippedOpen > 0 {
		fmt.Fprintf(w, "Skipping %d conversation(s) open in another process.\n", p.SkippedOpen)
	}
	if p.SkippedRecent > 0 {
		fmt.Fprintf(w, "Skipping %d conversation(s) modified in the last %v.\n",
			p.SkippedRecent, CompactIdleWindow)
	}
}

// compactTitle is the TITLE cell: `(untitled)` when the index knows nothing,
// which is what the reference prints for a conversation with no summary.
func compactTitle(row Info) string {
	if row.Title == "" {
		return "(untitled)"
	}
	return row.Title
}

// BackupDir is where originals are kept: `<root>/conversations_precompact`.
//
// 【一手】 The path the reference prints verbatim, e.g.
// `/…/.gemini/antigravity-cli/conversations_precompact`.
func BackupDir(root string) string {
	return filepath.Join(root, "conversations_precompact")
}

// backupPath is the backup file for one conversation id.
func backupPath(root, id string) string {
	return filepath.Join(BackupDir(root), id+".db")
}

// ExecuteCompact moves each matched conversation's original into the backup
// directory and rewrites the live file compactly.
//
// See the file comment for exactly how far this tracks the reference: the
// backup, the directory, the vacuum-style rewrite and the reclaimed-bytes
// report are all measured behaviour; the per-row protobuf de-duplication is
// NOT reproduced, so a compacted file here is smaller than the original but
// not byte-identical to what the reference would have produced.
func ExecuteCompact(plan CompactPlan) (CompactResult, error) {
	root := storeRoot()
	if err := os.MkdirAll(BackupDir(root), 0o700); err != nil {
		return CompactResult{}, fmt.Errorf("create backup dir: %w", err)
	}
	var res CompactResult
	for _, row := range plan.Matched {
		before := row.SizeBytes
		after, err := compactOne(root, row.ID)
		if err != nil {
			return res, err
		}
		res.Rows = append(res.Rows, CompactRow{ID: row.ID, Before: before, After: after})
		res.BeforeBytes += before
		res.AfterBytes += after
		res.Count++
	}
	return res, nil
}

// CompactRow is one compacted conversation's before/after sizes.
type CompactRow struct {
	ID     string
	Before int64
	After  int64
}

// CompactResult summarises a run.
type CompactResult struct {
	Rows        []CompactRow
	Count       int
	BeforeBytes int64
	AfterBytes  int64
}

// compactOne backs up one conversation and rewrites it in place.
func compactOne(root, id string) (int64, error) {
	live := filepath.Join(root, "conversations", id+".db")
	if _, err := os.Stat(live); err != nil {
		return 0, fmt.Errorf("compact %s: %w", id, err)
	}
	if err := copyFile(live, backupPath(root, id)); err != nil {
		return 0, fmt.Errorf("backup %s: %w", id, err)
	}
	// The -wal/-shm siblings describe the pre-compact file; leaving them
	// beside a rewritten `.db` would let SQLite replay a stale log into it.
	// The reference's backup directory carries the `.db` and an empty `-wal`
	// (measured), so they are removed here after the copy.
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(filepath.Join(root, "conversations", id+".db"+suffix))
	}
	if err := dedupExecutormetadataTable(live); err != nil {
		return 0, fmt.Errorf("compact %s: %w", id, err)
	}
	if err := vacuumInto(live); err != nil {
		return 0, fmt.Errorf("compact %s: %w", id, err)
	}
	fi, err := os.Stat(live)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// RenderCompactResult prints what a non-dry run did.
//
// 【一手】 agy 1.5.20, with one conversation:
//
//	  41347961-…  20.7 MB -> 16.7 MB
//	Compacted 1 conversation(s): 20.7 MB -> 16.7 MB; the 20.7 MB of originals stay in backups.
//	Undo:           agy conversations compact --undo <id>
//	Delete backups: agy conversations compact --delete-backups
func RenderCompactResult(w io.Writer, res CompactResult, prog string) {
	for _, row := range res.Rows {
		fmt.Fprintf(w, "  %-36s  %s -> %s\n", row.ID,
			FormatBytes(row.Before), FormatBytes(row.After))
	}
	fmt.Fprintf(w, "Compacted %d conversation(s): %s -> %s; the %s of originals stay in backups.\n",
		res.Count, FormatBytes(res.BeforeBytes), FormatBytes(res.AfterBytes),
		FormatBytes(res.BeforeBytes))
	fmt.Fprintf(w, "Undo:           %s conversations compact --undo <id>\n", prog)
	fmt.Fprintf(w, "Delete backups: %s conversations compact --delete-backups\n", prog)
}

// UndoCompact restores conversations from their backups.
//
// 【一手】 The reference's `--undo` is described in its own help as "Restore
// the given conversations from their pre-compact backups" and its trailer as
// `agy conversations compact --undo <id>`, so it takes explicit ids.
func UndoCompact(ids []string) ([]string, error) {
	root := storeRoot()
	var restored []string
	for _, raw := range ids {
		id, err := resolveBackupID(root, raw)
		if err != nil {
			return restored, err
		}
		src := backupPath(root, id)
		if _, err := os.Stat(src); err != nil {
			return restored, fmt.Errorf("no backup for conversation %q", raw)
		}
		live := filepath.Join(root, "conversations", id+".db")
		if err := copyFile(src, live); err != nil {
			return restored, fmt.Errorf("restore %s: %w", id, err)
		}
		for _, suffix := range []string{"-wal", "-shm"} {
			_ = os.Remove(live + suffix)
		}
		if err := os.Remove(src); err != nil {
			return restored, fmt.Errorf("remove backup %s: %w", id, err)
		}
		restored = append(restored, id)
	}
	return restored, nil
}

// resolveBackupID accepts a full id or an unambiguous prefix of one, the same
// way `--conversation` does NOT but `conversations` subcommands do.
func resolveBackupID(root, raw string) (string, error) {
	entries, err := os.ReadDir(BackupDir(root))
	if err != nil {
		return "", fmt.Errorf("no backups found in %s", BackupDir(root))
	}
	var matches []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".db")
		if id == raw {
			return id, nil
		}
		if strings.HasPrefix(id, raw) {
			matches = append(matches, id)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("no backup for conversation %q", raw)
	default:
		sort.Strings(matches)
		return "", fmt.Errorf("conversation %q is ambiguous (%d matches)", raw, len(matches))
	}
}

// ListBackups returns the ids that currently have a backup.
func ListBackups(root string) ([]string, error) {
	entries, err := os.ReadDir(BackupDir(root))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		ids = append(ids, strings.TrimSuffix(e.Name(), ".db"))
	}
	sort.Strings(ids)
	return ids, nil
}

// BackupBytes is the disk the backups occupy — the number `conversations list`
// now reports (1.5.20's first bullet: "`agy conversations list` now reports
// backup disk usage").
func BackupBytes(root string) int64 {
	entries, err := os.ReadDir(BackupDir(root))
	if err != nil {
		return 0
	}
	var n int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// DeleteBackups removes every backup, or only those for the given ids.
func DeleteBackups(root string, ids []string) (int, error) {
	if len(ids) == 0 {
		existing, err := ListBackups(root)
		if err != nil {
			return 0, err
		}
		ids = existing
	}
	n := 0
	for _, raw := range ids {
		id, err := resolveBackupID(root, raw)
		if err != nil {
			return n, err
		}
		if err := os.Remove(backupPath(root, id)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// copyFile copies src to dst, creating dst with the source's permissions.
// copyFile copies a conversation database into the backup directory.
//
// It does NOT copy the file byte by byte: a conversation can be written by a
// live process, so a plain `io.Copy` can capture a torn state — measured once
// as a backup holding 2 fewer `steps` rows than the source, because the copy
// raced a WAL write. VACUUM INTO takes a consistent snapshot instead, which is
// also what makes the backup a valid database even when the source had a
// non-empty log.
func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dst)

	db, err := sql.Open("sqlite3", "file:"+src+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("VACUUM INTO '" + strings.ReplaceAll(dst, "'", "''") + "'"); err != nil {
		return err
	}
	return nil
}

// vacuumInto rebuilds a SQLite database, which is what drops the pages a
// rewrite frees.
//
// 【一手】 Measured on the reference's output: a compacted conversation's
// freelist goes from 31 pages to 0 while its row counts are unchanged, its
// page_size stays 32,768, and — this is the part an in-place VACUUM gets
// wrong — its `auto_vacuum` flips from 0 (none, what the original had) to
// 2 (incremental). See the pragma for what that costs in pages.
//
// So the reference does not vacuum in place: it builds a NEW database with
// its own pragmas and copies the data in. That writes one extra ptrmap page,
// which is exactly the 32,768-byte difference observed between the two
// implementations (533 pages vs 532) with identical row payloads.
func vacuumInto(path string) error {
	tmp := path + ".compact-tmp"
	_ = os.Remove(tmp)

	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		return err
	}
	defer db.Close()

	// Both pragmas are applied to the SOURCE connection; VACUUM INTO then
	// builds the destination file with them. Setting them on the destination
	// has no effect, because VACUUM INTO writes the whole database itself.
	//
	// 【一手】 page_size is NOT fixed: the reference keeps whatever the source
	// had. Conversations created by the CLI carry 32,768 while ones written by
	// the IDE carry 4,096, and forcing 32,768 on a 4,096-byte source produced a
	// file 860,160 B smaller than the reference's.
	var pageSize int
	if err := db.QueryRow("PRAGMA page_size").Scan(&pageSize); err != nil {
		os.Remove(tmp)
		return err
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA page_size = %d", pageSize)); err != nil {
		os.Remove(tmp)
		return err
	}
	if _, err := db.Exec("PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
		os.Remove(tmp)
		return err
	}
	if _, err := db.Exec("VACUUM INTO '" + strings.ReplaceAll(tmp, "'", "''") + "'"); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// dedupExecutorMetadata drops a repeated protobuf field from every
// ExecutorMetadata row after its FIRST appearance, which is what 1.5.20's
// "deduplicating repeated turn metadata" means at the byte level.
//
// # Why this is a raw protobuf walk and not a typed one
//
// The clone has no generated binding for `exa.cortex_pb.ExecutorMetadata`
// (the `trajectory` proto), and adding one for this single transformation
// would be a large amount of generated code to maintain against a schema the
// reference owns. The operation only needs to find one top-level field and
// drop it, so it walks the wire format directly: every protobuf message is a
// sequence of `<varint key><payload>`, where the key's low 3 bits are the wire
// type. That is enough to copy, skip, or omit a field without knowing what it
// means.
//
// # The rule, measured
//
// 【一手】 Recovered by compacting copies of two real conversations with agy
// 1.5.20 (19 rows / 21,659,648 B and 74 rows / 52,072,448 B) and diffing
// `executor_metadata` in `conversations_precompact/` against the compacted
// file. Both samples agree on all 93 rows:
//
//   - The FIRST row and the LAST row are never modified.
//
//   - Every other row is compared FIELD BY FIELD against the row
//     immediately before it, using the previous row's ORIGINAL bytes:
//
//     field 18 (`loaded_customizations`):   equal to prev -> DROPPED
//     field 16 (`agent_config_resolution`): equal to prev -> SHRUNK to `1a 00`
//
// The per-row comparison (not a global "seen anywhere") is what makes the
// middle rows of a long run collapse while a late row that restores an
// earlier value still keeps it: in the 74-row sample row 62 carries the same
// loaded_customizations as row 0, yet keeps it, because row 61 differs.
//
// Field 16 is never dropped: it is replaced by a minimal message keeping only
// its `contrib_variant_metadata` sub-field as an empty value (`1a 00`). That
// is `8201 02 1a00` on the wire, i.e. length 5 instead of 17.
//
// # What this does NOT reproduce
//
// `CascadeConfig` (field 10) is re-serialised by the reference on every
// rewritten row, and that re-serialisation is NOT deterministic: compacting
// the same conversation twice with agy yields the same file SIZE but a
// different sha256, and only 2 of 19 rows come out byte-identical. The
// differing bytes are a reordering of the repeated `dynamic_workspace_uris`
// entries — i.e. Go's randomised map iteration over a repeated field.
//
// So byte-for-byte equality with the reference is not achievable here, and
// this code does not pretend to it. What IS reproduced, and what the tests
// pin, is the stable part: the per-row payload drop (f18 removed, f16 shrunk
// to 5 B) and therefore the resulting file size.
const (
	executorLoadedCustomizationsField = 18
	executorAgentConfigResolutionFld  = 16
)

// shrunkAgentConfigResolution is what field 16 becomes when it repeats the
// previous row's value: `1a 00`, i.e. only sub-field 3
// (`contrib_variant_metadata`) present with an empty payload.
var shrunkAgentConfigResolution = []byte{0x1a, 0x00}

// dedupExecutorMetadata rewrites one ExecutorMetadata row, applying the two
// measured rules above.
//
// prev holds the ORIGINAL field payloads of the row immediately before this
// one, keyed by field number. A nil prev means "this is the first row", which
// the reference never modifies.
func dedupExecutorMetadata(row []byte, prev map[uint64][]byte) ([]byte, bool) {
	out := make([]byte, 0, len(row))
	changed := false
	i := 0
	for i < len(row) {
		fieldStart := i
		key, n, ok := readVarint(row, i)
		if !ok {
			return row, false // malformed: leave the row alone
		}
		i = n
		keyEnd := i
		fieldNum := key >> 3
		wireType := key & 7

		// payloadStart begins at the length prefix for wire type 2; it moves
		// past that prefix so comparisons look at the value itself. Without
		// this, two different values that happen to share a length would be
		// compared including the prefix.
		payloadStart := i
		switch wireType {
		case 0: // varint
			_, n, ok := readVarint(row, i)
			if !ok {
				return row, false
			}
			i = n
		case 1: // 64-bit
			i += 8
		case 2: // length-delimited
			l, n, ok := readVarint(row, i)
			if !ok {
				return row, false
			}
			payloadStart = n
			i = n + int(l)
		case 5: // 32-bit
			i += 4
		default:
			return row, false // groups / unknown: leave the row alone
		}
		if i > len(row) {
			return row, false
		}

		if wireType != 2 {
			out = append(out, row[fieldStart:i]...)
			continue
		}
		switch fieldNum {
		case executorLoadedCustomizationsField:
			// Rule 1: drop the field when it repeats the previous row's value.
			if prev != nil && bytes.Equal(prev[fieldNum], row[payloadStart:i]) {
				changed = true
				continue // drop this field, keep walking
			}
		case executorAgentConfigResolutionFld:
			// Rule 2: keep the field, but replace a repeated value with the
			// minimal message the reference writes.
			if prev != nil && bytes.Equal(prev[fieldNum], row[payloadStart:i]) {
				// Copy the field key, then a FRESH length prefix for the
				// shrunk body. payloadStart is past the old prefix, so
				// re-emitting row[fieldStart:payloadStart] would leave the
				// stale length in place.
				out = append(out, row[fieldStart:keyEnd]...)
				out = append(out, byte(len(shrunkAgentConfigResolution)))
				out = append(out, shrunkAgentConfigResolution...)
				changed = true
				continue
			}
		}
		out = append(out, row[fieldStart:i]...)
	}
	if !changed {
		return row, false
	}
	return out, true
}

// readVarint decodes a protobuf base-128 varint at d[i], returning the value
// and the index just past it.
func readVarint(d []byte, i int) (uint64, int, bool) {
	var v uint64
	var shift uint
	for {
		if i >= len(d) {
			return 0, i, false
		}
		b := d[i]
		i++
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return v, i, true
		}
		shift += 7
		if shift >= 64 {
			return 0, i, false
		}
	}
}

// fingerprint identifies a field payload for the "have I seen this exact
// value" test. It is a hash rather than the bytes themselves so the map stays
// executorMetadataFields returns the length-delimited field payloads of one
// ExecutorMetadata row, keyed by field number. Only the two fields the rule
// cares about are kept, so a row carrying megabytes of unrelated data does not
// get copied into the comparison map.
//
// A row that does not parse returns nil, which makes every comparison against
// it false: the reference leaves unparseable rows alone.
func executorMetadataFields(row []byte) map[uint64][]byte {
	out := map[uint64][]byte{}
	i := 0
	for i < len(row) {
		key, n, ok := readVarint(row, i)
		if !ok {
			return nil
		}
		i = n
		fieldNum := key >> 3
		wireType := key & 7
		payloadStart := i
		switch wireType {
		case 0:
			_, n, ok := readVarint(row, i)
			if !ok {
				return nil
			}
			i = n
		case 1:
			i += 8
		case 2:
			l, n, ok := readVarint(row, i)
			if !ok {
				return nil
			}
			payloadStart = n
			i = n + int(l)
		case 5:
			i += 4
		default:
			return nil
		}
		if i > len(row) {
			return nil
		}
		if wireType == 2 &&
			(fieldNum == executorLoadedCustomizationsField || fieldNum == executorAgentConfigResolutionFld) {
			out[fieldNum] = row[payloadStart:i]
		}
	}
	return out
}

// dedupExecutormetadataTable applies the measured dedup rule to every row of
// `executor_metadata`, then writes the rows that changed back.
//
// The rule is positional, not a global "seen anywhere": each row is compared
// against the row IMMEDIATELY BEFORE it, and the first and last rows are never
// touched (see dedupExecutorMetadata).
func dedupExecutormetadataTable(path string) error {
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		return err
	}
	defer db.Close()

	rows, err := db.Query("SELECT idx, data FROM executor_metadata ORDER BY idx")
	if err != nil {
		// A conversation that never ran an executor has no such table; that
		// is not a compaction failure.
		return nil
	}
	type record struct {
		idx  int64
		data []byte
	}
	var all []record
	for rows.Next() {
		var r record
		if err := rows.Scan(&r.idx, &r.data); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	// The reference never touches the first or the last row, and compares
	// each remaining row against the previous row's ORIGINAL bytes (not the
	// compacted ones, and not "any row seen so far").
	var updates []record
	var prev map[uint64][]byte
	for pos, r := range all {
		if pos == 0 || pos == len(all)-1 {
			prev = executorMetadataFields(r.data)
			continue
		}
		if next, changed := dedupExecutorMetadata(r.data, prev); changed {
			updates = append(updates, record{idx: r.idx, data: next})
		}
		prev = executorMetadataFields(r.data)
	}

	if len(updates) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare("UPDATE executor_metadata SET data = ? WHERE idx = ?")
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, u := range updates {
		if _, err := stmt.Exec(u.data, u.idx); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}
