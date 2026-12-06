package conversations

// compact_test.go — the two gates and the wire shapes of
// `agy conversations compact`, pinned against 1.5.20 measurements.
//
// The measurements these tests encode, all first-hand on agy 1.5.20:
//
//	IDLE  a .db modified 9 min ago is skipped, 11 min ago is matched, and the
//	      skip line names the window as `10m0s`. So the window is exactly
//	      10 minutes.
//	SIZE  a .db of 10,354,688 B (9.875 MiB) is skipped; 10,584,064 B
//	      (10.094 MiB) is matched. So the floor is exactly 10 MiB.
//	PLAN  flat table, no ROLE column, size-descending with id-ascending ties.
//	EMPTY "No conversations to compact." plus the skip lines, and NO
//	      "Dry run only" trailer even under --dry-run.
//
// What these tests assert about a compacted FILE is the recovered rule, not
// byte-for-byte equality: the reference re-serialises `CascadeConfig` with
// randomised map iteration, so two runs of agy on the same input already
// differ in sha256 (same size). TestCompactDedupRule pins the per-row drop and
// TestCompactRebuildsWithIncrementalAutoVacuum pins the page layout that makes
// the SIZE match.

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// nowForTest is the reference clock the plans below are built against.
var nowForTest = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func compactRow(id string, size int64, age time.Duration, title string) Info {
	return Info{
		ID:        id,
		Title:     title,
		SizeBytes: size,
		ModTime:   nowForTest.Add(-age),
		Role:      RoleMain,
	}
}

// TestPlanCompact_IdleWindow pins the 10-minute gate on both sides.
func TestPlanCompact_IdleWindow(t *testing.T) {
	cases := []struct {
		name  string
		age   time.Duration
		want  int
		skips int
	}{
		{"just written", 0, 0, 1},
		{"9 minutes", 9 * time.Minute, 0, 1},
		{"9m59s", 9*time.Minute + 59*time.Second, 0, 1},
		{"10m1s", 10*time.Minute + time.Second, 1, 0},
		{"11 minutes", 11 * time.Minute, 1, 0},
		{"a day", 24 * time.Hour, 1, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows := []Info{compactRow("aaaabbbb-0000-4000-8000-000000000001", CompactMinBytes, c.age, "")}
			plan, err := planCompactAt(rows, CompactOptions{}, nowForTest)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(plan.Matched); got != c.want {
				t.Errorf("matched = %d, want %d", got, c.want)
			}
			if plan.SkippedRecent != c.skips {
				t.Errorf("SkippedRecent = %d, want %d", plan.SkippedRecent, c.skips)
			}
		})
	}
}

// TestPlanCompact_SizeFloor pins the 10 MiB gate on both sides of the exact
// byte the bisection found.
func TestPlanCompact_SizeFloor(t *testing.T) {
	cases := []struct {
		size int64
		want int
	}{
		{0, 0},
		{1024, 0},
		{CompactMinBytes - 1, 0}, // 10,485,759 B
		{10354688, 0},            // 9.875 MiB — measured skip
		{CompactMinBytes, 1},     // 10,485,760 B — exactly the floor
		{10584064, 1},            // 10.094 MiB — measured match
		{CompactMinBytes * 100, 1},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d", c.size), func(t *testing.T) {
			rows := []Info{compactRow("aaaabbbb-0000-4000-8000-000000000001", c.size, time.Hour, "")}
			plan, err := planCompactAt(rows, CompactOptions{}, nowForTest)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(plan.Matched); got != c.want {
				t.Errorf("size %d: matched = %d, want %d", c.size, got, c.want)
			}
		})
	}
}

// TestPlanCompact_SubagentsFollowTheirParent pins that a subagent row is
// never selected on its own: the reference's plan prints main rows only.
func TestPlanCompact_SubagentsFollowTheirParent(t *testing.T) {
	parent := compactRow("aaaabbbb-0000-4000-8000-000000000001", CompactMinBytes, time.Hour, "")
	parent.Subagents = []Info{compactRow("aaaabbbb-0000-4000-8000-000000000002", CompactMinBytes*2, time.Hour, "")}
	plan, err := planCompactAt([]Info{parent}, CompactOptions{}, nowForTest)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Matched) != 1 || plan.Matched[0].ID != parent.ID {
		t.Fatalf("matched = %v, want only the parent", rowIDs(plan.Matched))
	}
	if plan.Bytes != parent.SizeBytes {
		t.Errorf("Bytes = %d, want the parent's own %d (subagents are not added)",
			plan.Bytes, parent.SizeBytes)
	}
}

func rowIDs(rows []Info) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

// TestRenderCompactPlan_Matched pins the matched table byte for byte.
//
// 【一手】 agy 1.5.20 on a two-conversation store:
//
//	Matched 2 conversation(s) to compact (372.6 MB on disk):
//	  ID                                    SIZE      MODIFIED    TITLE
//	  5d8b143e-ab08-49d9-96cf-2ae2761bd2bf  273.3 MB  2026-11-29  (untitled)
//	  60df8fe9-3fef-97f8-8768-d78b54b49a00  99.3 MB   2026-11-29  (untitled)
//	Originals are kept as backups in <root>/conversations_precompact until you delete them.
//
//	Dry run only; no changes made.
func TestRenderCompactPlan_Matched(t *testing.T) {
	rows := []Info{
		{ID: "5d8b143e-ab08-49d9-96cf-2ae2761bd2bf", SizeBytes: 286556160,
			ModTime: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)},
		{ID: "60df8fe9-3fef-97f8-8768-d78b54b49a00", SizeBytes: 104157184,
			ModTime: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)},
	}
	plan := CompactPlan{Matched: rows, Bytes: 286556160 + 104157184}

	var buf bytes.Buffer
	RenderCompactPlan(&buf, plan, CompactOptions{DryRun: true})

	root := StoreRoot()
	want := "Matched 2 conversation(s) to compact (372.6 MB on disk):\n" +
		"  ID                                    SIZE      MODIFIED    TITLE\n" +
		"  5d8b143e-ab08-49d9-96cf-2ae2761bd2bf  273.3 MB  2026-11-29  (untitled)\n" +
		"  60df8fe9-3fef-97f8-8768-d78b54b49a00  99.3 MB   2026-11-29  (untitled)\n" +
		"Originals are kept as backups in " + BackupDir(root) + " until you delete them.\n" +
		"\nDry run only; no changes made.\n"
	if got := buf.String(); got != want {
		t.Errorf("plan render:\n got %q\nwant %q", got, want)
	}
}

// TestRenderCompactPlan_EmptyOmitsDryRunTrailer pins the measured shape of the
// "nothing matched" case: two lines, no trailer.
func TestRenderCompactPlan_EmptyOmitsDryRunTrailer(t *testing.T) {
	plan := CompactPlan{SkippedRecent: 1}
	var buf bytes.Buffer
	RenderCompactPlan(&buf, plan, CompactOptions{DryRun: true})
	want := "No conversations to compact.\n" +
		"Skipping 1 conversation(s) modified in the last 10m0s.\n"
	if got := buf.String(); got != want {
		t.Errorf("empty render:\n got %q\nwant %q", got, want)
	}
}

// TestRenderCompactPlan_SkipLineOrder pins that the open-in-another-process
// line precedes the modified-in-the-last line, which is the order the
// reference's own format strings appear in its string table.
func TestRenderCompactPlan_SkipLineOrder(t *testing.T) {
	plan := CompactPlan{SkippedOpen: 1, SkippedRecent: 2}
	var buf bytes.Buffer
	RenderCompactPlan(&buf, plan, CompactOptions{})
	want := "No conversations to compact.\n" +
		"Skipping 1 conversation(s) open in another process.\n" +
		"Skipping 2 conversation(s) modified in the last 10m0s.\n"
	if got := buf.String(); got != want {
		t.Errorf("skip lines:\n got %q\nwant %q", got, want)
	}
}

// TestCompactIdleWindowText pins the window's rendering, because the skip line
// interpolates it with %v and a change of type or value would silently alter
// the line.
func TestCompactIdleWindowText(t *testing.T) {
	if got := fmt.Sprintf("%v", CompactIdleWindow); got != "10m0s" {
		t.Errorf("CompactIdleWindow renders %q, want %q", got, "10m0s")
	}
	if CompactMinBytes != 10*1024*1024 {
		t.Errorf("CompactMinBytes = %d, want %d", CompactMinBytes, 10*1024*1024)
	}
}

// TestBackupPaths pins the backup directory and file naming.
func TestBackupPaths(t *testing.T) {
	root := "/tmp/store"
	if got, want := BackupDir(root), filepath.Join(root, "conversations_precompact"); got != want {
		t.Errorf("BackupDir = %q, want %q", got, want)
	}
	if got, want := backupPath(root, "abc"), filepath.Join(root, "conversations_precompact", "abc.db"); got != want {
		t.Errorf("backupPath = %q, want %q", got, want)
	}
}

// TestCompactSizeColumnIsAdaptive pins the SIZE column width rule, which cost
// a first attempt because a fixed width is right for one store and wrong for
// the next.
//
// 【一手】 agy 1.5.20:
//
//	273.3 MB / 20.7 MB  ->  "  ID …  SIZE      MODIFIED    TITLE"  (8 + 2 sep)
//	21.2 MB             ->  "  ID …  SIZE     MODIFIED    TITLE"   (7 + 2 sep)
func TestCompactSizeColumnIsAdaptive(t *testing.T) {
	// want is the header from SIZE through MODIFIED, verbatim. The spaces
	// between them are `(width - len("SIZE")) + 2`.
	cases := []struct {
		name string
		size int64
		want string
	}{
		{"21.2 MB (7)", 22212608, "SIZE     MODIFIED"},
		{"20.7 MB (7)", 21659648, "SIZE     MODIFIED"},
		{"273.3 MB (8)", 286556160, "SIZE      MODIFIED"},
		{"9.9 MB (6)", 10354688, "SIZE    MODIFIED"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			row := Info{ID: "aaaabbbb-0000-4000-8000-000000000001",
				SizeBytes: c.size, ModTime: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)}
			var buf bytes.Buffer
			RenderCompactPlan(&buf, CompactPlan{Matched: []Info{row}, Bytes: c.size}, CompactOptions{})
			header := strings.Split(buf.String(), "\n")[1]
			if !strings.Contains(header, c.want) {
				t.Errorf("header = %q, want it to contain %q", header, c.want)
			}
		})
	}
}
// TestCompactDedupRule pins the per-field rule recovered from the reference.
//
// 【一手】 Recovered from two real conversations compacted by agy 1.5.20 and
// diffed against their `conversations_precompact/` originals (19 rows and 74
// rows; 93 rows in total, zero contradictions). The rule is POSITIONAL, which
// is the part a first attempt got wrong: it is not "have I seen this value
// anywhere before" but "does this row repeat the row IMMEDIATELY BEFORE it",
// and the first and last rows are never touched.
//
// That distinction is visible in the 74-row sample: row 62 carries exactly the
// same loaded_customizations as row 0, yet keeps it, because row 61 differs.
func TestCompactDedupRule(t *testing.T) {
	// Two rows whose fields are laid out as the reference's are. Keys are the
	// varint encodings of (field<<3)|2: field 16 -> 0x82 0x01, field 18 ->
	// 0x92 0x01, with the payload length following.
	mk := func(f16, f18 []byte) []byte {
		var out []byte
		out = append(out, 0x08, 0x01)                      // field 1 varint, filler
		out = append(out, 0x82, 0x01, byte(len(f16)))      // field 16
		out = append(out, f16...)
		if f18 != nil {
			out = append(out, 0x92, 0x01, byte(len(f18))) // field 18
			out = append(out, f18...)
		}
		return out
	}
	// 【一手】 the exact payload both samples carry for field 16: 14 B, which
	// the reference shrinks to the 2 B `1a 00` (outer length 0x0e -> 0x02).
	full16, err := hex.DecodeString("0a0a1a080a060800180128021a00")
	if err != nil {
		t.Fatal(err)
	}
	if len(full16) != 14 {
		t.Fatalf("fixture is %d bytes, want the measured 14", len(full16))
	}
	rowA := mk(full16, []byte("customization-set-A"))

	t.Run("repeated f18 is dropped and f16 shrinks", func(t *testing.T) {
		prev := executorMetadataFields(rowA)
		got, changed := dedupExecutorMetadata(rowA, prev)
		if !changed {
			t.Fatal("identical row reported no change; the rule is previous-row equality")
		}
		f := executorMetadataFields(got)
		if _, ok := f[executorLoadedCustomizationsField]; ok {
			t.Error("field 18 survived on a repeat; the reference drops it")
		}
		if want := shrunkAgentConfigResolution; !bytes.Equal(f[executorAgentConfigResolutionFld], want) {
			t.Errorf("field 16 = %x, want %x", f[executorAgentConfigResolutionFld], want)
		}
	})

	t.Run("a row differing in both fields is left alone", func(t *testing.T) {
		// Both fields must differ for the row to be untouched: f18 differing
		// alone is not enough, because f16 repeats.
		other16, err := hex.DecodeString("0a0a1a080a06080018012803" + "1a00")
		if err != nil {
			t.Fatal(err)
		}
		other := mk(other16, []byte("customization-set-B"))
		prev := executorMetadataFields(other)
		got, changed := dedupExecutorMetadata(rowA, prev)
		if changed {
			t.Fatalf("row differing from prev reported a change: %x", got)
		}
	})

	t.Run("f16 repeats while f18 differs: only f16 shrinks", func(t *testing.T) {
		other := mk(full16, []byte("customization-set-B"))
		prev := executorMetadataFields(other)
		got, changed := dedupExecutorMetadata(mk(full16, []byte("customization-set-C")), prev)
		if !changed {
			t.Fatal("no change reported")
		}
		f := executorMetadataFields(got)
		if _, ok := f[executorLoadedCustomizationsField]; !ok {
			t.Error("field 18 was dropped even though its value does not repeat")
		}
		if want := shrunkAgentConfigResolution; !bytes.Equal(f[executorAgentConfigResolutionFld], want) {
			t.Error("field 16 did not shrink even though its value repeats")
		}
	})
}

// TestCompactRebuildsWithIncrementalAutoVacuum pins the file-layout half.
//
// An in-place VACUUM reproduces the payload drop but leaves the wrong page
// count, because the reference builds the new file with `auto_vacuum =
// INCREMENTAL` (adding one ptrmap page). On the 20.7 MB sample that is the
// whole difference: 533 pages / 17,465,344 B versus 532 / 17,432,576 B.
//
// 【一手】 agy 1.5.20: original auto_vacuum=0, compacted output auto_vacuum=2.
func TestCompactRebuildsWithIncrementalAutoVacuum(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.db")
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA page_size = 32768"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE t(x BLOB)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO t VALUES (zeroblob(200000))"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM t"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	if err := vacuumInto(path); err != nil {
		t.Fatal(err)
	}

	db, err = sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var autoVacuum int
	if err := db.QueryRow("PRAGMA auto_vacuum").Scan(&autoVacuum); err != nil {
		t.Fatal(err)
	}
	if autoVacuum != 2 {
		t.Errorf("auto_vacuum = %d, want 2 (INCREMENTAL); the reference's rebuilt file carries 2", autoVacuum)
	}
	var freelist int
	if err := db.QueryRow("PRAGMA freelist_count").Scan(&freelist); err != nil {
		t.Fatal(err)
	}
	if freelist != 0 {
		t.Errorf("freelist_count = %d, want 0", freelist)
	}
	if _, err := os.Stat(path + ".compact-tmp"); !os.IsNotExist(err) {
		t.Error("temporary rebuild file was left behind")
	}
}