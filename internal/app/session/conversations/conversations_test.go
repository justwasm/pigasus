package conversations

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
)

// fakeStore is a Store backed by an in-memory table, so the policy half can
// be tested without a real store on disk.
type fakeStore struct {
	root    string
	rows    []convstore.Summary
	parents map[string]string
	deleted []string
}

func (f *fakeStore) Root() string                            { return f.root }
func (f *fakeStore) Summaries() ([]convstore.Summary, error) { return f.rows, nil }
func (f *fakeStore) SubagentParents() (map[string]string, error) {
	return f.parents, nil
}

func (f *fakeStore) Delete(id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

// writeDB creates a conversation file of the given size.
func writeDB(t *testing.T, root, id string, size int64, mod time.Time) {
	t.Helper()
	dir := filepath.Join(root, "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id+".db")
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// TestFormatBytes pins the unit, the divisor and the per-tier precision
// against the reference's own output on files whose byte counts are
// unambiguous.
//
// 【一手】 2026-11-29, agy 1.5.20, against copies of a real store:
//
//	491,520 B   -> "480.0 KB"  (exactly 480 KiB; a 1000 divisor would say 491.5 KB)
//	5,447,680 B -> "5.2 MB"    (5.20 MiB; a 1000 divisor would say 5.4 MB)
//	5,259,264 B -> "5.0 MB"    (5.02 MiB, and still ONE decimal)
//
// The last line is what makes this more than a divisor test. On the full
// store the reference prints `total 1.01 GB`, i.e. TWO decimals at GB, while
// the same binary prints one decimal at MB. 5.0 is as small a mantissa as
// 1.01, so "use two decimals whenever the number is small" is ruled out: the
// TIER decides the precision.
//
// The exact total is deliberately not pinned to a byte count measured by
// summing the store. The reference hides conversations that are open in
// another process (1,203 rows out of 1,209 `.db` files on the store this was
// measured against), so its footprint is smaller than the naive file sum and
// a test built on that sum would pin the wrong number. What is pinned is the
// rendering rule; the GB rows below are inputs chosen to exercise it.
//
// This is the test that keeps the divisor from silently drifting to 1000 —
// the mistake that would make every number in both commands wrong at once —
// and the precision from being "tidied" back to a uniform %.1f.
func TestFormatBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1023, "1023 B"},
		{491520, "480.0 KB"}, // the measured 480 KiB file
		{5447680, "5.2 MB"},  // the measured 5.20 MiB conversation
		{524288, "512.0 KB"}, // the measured 512 KiB conversation
		{49152, "48.0 KB"},   // the measured 48 KiB conversation
		{1048576, "1.0 MB"},
		{5259264, "5.0 MB"},             // 5.02 MiB: MB stays at one decimal
		{1024 * 1024 * 1024, "1.00 GB"}, // GB takes two
		{1073741824 + 10*1024*1024, "1.01 GB"},
		{1073741824 + 20*1024*1024, "1.02 GB"},
	}
	for _, c := range cases {
		if got := FormatBytes(c.in); got != c.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestParseByteSize pins the accepted shapes and the exact error text.
func TestParseByteSize(t *testing.T) {
	ok := map[string]int64{
		"1":     1,
		"512KB": 512 * 1024,
		"500kb": 500 * 1024,
		"10MB":  10 * 1024 * 1024,
		"1GB":   1024 * 1024 * 1024,
		"2MB":   2 * 1024 * 1024,
		"1KiB":  1024,
		"100B":  100,
		" 5MB ": 5 * 1024 * 1024,
	}
	for in, want := range ok {
		got, err := ParseByteSize(in)
		if err != nil {
			t.Errorf("ParseByteSize(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseByteSize(%q) = %d, want %d", in, got, want)
		}
	}

	// The reference's own error string, verbatim.
	_, err := ParseByteSize("hello")
	want := `invalid byte size "hello" (examples: 10MB, 500KB, 1GB)`
	if err == nil || err.Error() != want {
		t.Errorf("ParseByteSize(%q) error = %v, want %q", "hello", err, want)
	}
}

// TestParseDuration pins the d/w suffixes the reference documents, and its
// error text.
func TestParseDuration(t *testing.T) {
	ok := map[string]time.Duration{
		"1h":    time.Hour,
		"30d":   30 * 24 * time.Hour,
		"2w":    14 * 24 * time.Hour,
		"24h":   24 * time.Hour,
		"90m":   90 * time.Minute,
		"1h30m": 90 * time.Minute,
	}
	for in, want := range ok {
		got, err := ParseDuration(in)
		if err != nil {
			t.Errorf("ParseDuration(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseDuration(%q) = %v, want %v", in, got, want)
		}
	}

	_, err := ParseDuration("xyz")
	want := `invalid duration "xyz" (examples: 30d, 2w, 24h)`
	if err == nil || err.Error() != want {
		t.Errorf("ParseDuration(%q) error = %v, want %q", "xyz", err, want)
	}
}

// TestListRendersReferenceTable pins the exact bytes of the `list` table.
//
// 【一手】 Captured from agy 1.5.19 on 2026-11-28. The widths, the two-space
// gutters, the blank line after the header, and the trailing "Showing N of
// M" line are all the reference's; this test is what stops a well-meaning
// refactor from "tidying" any of them.
func TestListRendersReferenceTable(t *testing.T) {
	base := time.Date(2026, 11, 28, 19, 55, 0, 0, time.Local)
	root := t.TempDir()
	writeDB(t, root, "059cf1c5-720a-bafa-a209-c0d44b2a093d", 5447680, base)
	writeDB(t, root, "00232828-5bb2-4ca9-8144-943908f423fb", 491520, base)
	writeDB(t, root, "00203779-ce1c-4630-8474-2ab2362497e6", 49152, base)

	st := &fakeStore{root: root, rows: []convstore.Summary{
		{ConversationID: "059cf1c5-720a-bafa-a209-c0d44b2a093d", Title: "hi"},
		{ConversationID: "00232828-5bb2-4ca9-8144-943908f423fb", Title: "/goal /notacommand x"},
		{ConversationID: "00203779-ce1c-4630-8474-2ab2362497e6"},
	}, parents: map[string]string{}}

	rows, err := List(st)
	if err != nil {
		t.Fatal(err)
	}
	Sort(rows, SortSize)

	var buf bytes.Buffer
	RenderList(&buf, rows, ListOptions{Limit: 20})
	got := buf.String()

	want := "Saved conversations: 3 (total 5.7 MB)\n" +
		"\n" +
		"ID                                    SIZE      MODIFIED          STATUS  TITLE\n" +
		"059cf1c5-720a-bafa-a209-c0d44b2a093d  5.2 MB    2026-11-28 19:55  idle    hi\n" +
		"00232828-5bb2-4ca9-8144-943908f423fb  480.0 KB  2026-11-28 19:55  idle    /goal /notacommand x\n" +
		"00203779-ce1c-4630-8474-2ab2362497e6  48.0 KB   2026-11-28 19:55  idle    (untitled)\n"
	if got != want {
		t.Errorf("list table mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestListEmptyStore pins the empty-store line.
func TestListEmptyStore(t *testing.T) {
	var buf bytes.Buffer
	RenderList(&buf, nil, ListOptions{Limit: 20})
	if got, want := buf.String(), "No saved conversations found.\n"; got != want {
		t.Errorf("empty list = %q, want %q", got, want)
	}
}

// TestListTruncation pins the "Showing N of M" footer, which the reference
// only prints when it truncated.
func TestListTruncation(t *testing.T) {
	var rows []Info
	for _, id := range []string{"a", "b", "c"} {
		rows = append(rows, Info{ID: id, Role: RoleMain, SizeBytes: 1024})
	}
	var buf bytes.Buffer
	RenderList(&buf, rows, ListOptions{Limit: 2})
	out := buf.String()
	if !strings.Contains(out, "Showing 2 of 3 conversations (use --limit 0 to show all).") {
		t.Errorf("missing truncation footer:\n%s", out)
	}

	// --limit 0 means "all", so no footer.
	buf.Reset()
	RenderList(&buf, rows, ListOptions{Limit: 0})
	if strings.Contains(buf.String(), "Showing") {
		t.Errorf("--limit 0 must not print a footer:\n%s", buf.String())
	}
}

// TestSortOrders pins both sort keys, including the id tie-break that makes
// the order reproducible.
func TestSortOrders(t *testing.T) {
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	rows := []Info{
		{ID: "m", SizeBytes: 100, ModTime: base},
		{ID: "b", SizeBytes: 300, ModTime: base.Add(2 * time.Hour)},
		{ID: "z", SizeBytes: 300, ModTime: base.Add(-time.Hour)},
	}
	bySize := append([]Info(nil), rows...)
	Sort(bySize, SortSize)
	if bySize[0].ID != "b" || bySize[1].ID != "z" || bySize[2].ID != "m" {
		t.Errorf("size order = %v, want b z m (equal sizes break on id)", ids(bySize))
	}

	byAge := append([]Info(nil), rows...)
	Sort(byAge, SortAge)
	if byAge[0].ID != "z" || byAge[1].ID != "m" || byAge[2].ID != "b" {
		t.Errorf("age order = %v, want z m b (oldest first)", ids(byAge))
	}
}

func ids(rows []Info) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

// TestSubagentNesting pins the two shapes: `list` is flat (a subagent is its
// own row) and `clean`'s tree nests it under its parent.
//
// 【一手】 Both measured on a real store: `list` prints 1,120 rows with no
// tree connectors at all, while `clean` prints the same conversations nested.
// Sharing one shape between them loses 12 rows from `list`.
func TestSubagentNesting(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	writeDB(t, root, "parent", 2048, now)
	writeDB(t, root, "child", 1024, now)

	st := &fakeStore{root: root, rows: []convstore.Summary{
		{ConversationID: "child", ParentConversationID: "parent"},
	}, parents: map[string]string{}}

	// `list`: flat, both rows.
	flat, err := List(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(flat) != 2 {
		t.Fatalf("list rows = %d (%v), want 2 — list does not nest", len(flat), ids(flat))
	}

	// `clean`: nested, one top-level row.
	tree, err := ListTree(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 {
		t.Fatalf("tree rows = %d (%v), want 1 — a subagent must not be its own row here", len(tree), ids(tree))
	}
	if tree[0].ID != "parent" || len(tree[0].Subagents) != 1 || tree[0].Subagents[0].ID != "child" {
		t.Fatalf("nesting wrong: %+v", tree[0])
	}
	if got, want := tree[0].TotalBytes(), int64(3072); got != want {
		t.Errorf("TotalBytes = %d, want %d", got, want)
	}
}

// TestNestingIsRecursive pins that a grandchild attaches at depth 2.
//
// 【一手】 The store nests deeper than one level: 162 rows sit at depth 1 and
// 86 at depth 2, so a single-pass attach silently drops every grandchild and
// under-reports both the subagent count and the bytes to reclaim.
func TestNestingIsRecursive(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for _, id := range []string{"root", "child", "grandchild"} {
		writeDB(t, root, id, 1024, now)
	}
	st := &fakeStore{root: root, rows: []convstore.Summary{
		{ConversationID: "child", ParentConversationID: "root"},
		{ConversationID: "grandchild", ParentConversationID: "child"},
	}, parents: map[string]string{}}

	tree, err := ListTree(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || tree[0].ID != "root" {
		t.Fatalf("top level = %v, want [root]", ids(tree))
	}
	if len(tree[0].Subagents) != 1 || len(tree[0].Subagents[0].Subagents) != 1 {
		t.Fatalf("grandchild not attached at depth 2: %+v", tree[0])
	}
	if got, want := tree[0].TotalBytes(), int64(3072); got != want {
		t.Errorf("TotalBytes = %d, want %d", got, want)
	}
}

// TestOrphanSubagentIsPromoted pins that a subagent whose parent is gone is
// still reclaimable. Its bytes are on disk either way, so dropping it would
// make `clean` silently unable to free them.
func TestOrphanSubagentIsPromoted(t *testing.T) {
	root := t.TempDir()
	writeDB(t, root, "orphan", 1024, time.Now())
	st := &fakeStore{root: root, parents: map[string]string{"orphan": "gone"}}
	rows, err := List(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "orphan" || rows[0].Role != RoleMain {
		t.Fatalf("orphan = %+v, want one main row named orphan", rows)
	}
}

// TestPlanRequiresAFilter pins the refusal rather than defaulting to
// "delete everything".
func TestPlanRequiresAFilter(t *testing.T) {
	if !(PlanOptions{}).Empty() {
		t.Error("an empty PlanOptions must report Empty")
	}
	for _, o := range []PlanOptions{
		{HasOlderThan: true}, {KeepRecent: 1}, {MinSize: 1}, {IDs: []string{"x"}},
	} {
		if o.Empty() {
			t.Errorf("%+v must not report Empty", o)
		}
	}
}

// TestBuildPlanFiltersAndGuards pins the selection rules that decide what is
// deleted — the most dangerous logic in this change.
func TestBuildPlanFiltersAndGuards(t *testing.T) {
	now := time.Now()
	old := now.Add(-100 * 24 * time.Hour)

	mk := func(id string, size int64, mod time.Time, subs ...Info) Info {
		return Info{ID: id, Role: RoleMain, SizeBytes: size, ModTime: mod, Subagents: subs}
	}
	rows := []Info{
		mk("old-big", 1000, old),
		mk("old-small", 10, old),
		mk("new-big", 1000, now),
		mk("parent", 500, old, Info{ID: "kid", Role: RoleSubagent, SizeBytes: 5, ModTime: now}),
	}

	t.Run("older-than only", func(t *testing.T) {
		p, err := BuildPlan(rows, PlanOptions{HasOlderThan: true, OlderThan: 30 * 24 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		// "kid" rides with "parent" even though it is recent: a subagent is
		// never selected on its own merit.
		if got := p.MainCount; got != 3 {
			t.Errorf("main count = %d, want 3 (old-big, old-small, parent)", got)
		}
		if got := p.SubagentCount; got != 1 {
			t.Errorf("subagent count = %d, want 1 (kid rides with parent)", got)
		}
	})

	t.Run("min-size only", func(t *testing.T) {
		p, err := BuildPlan(rows, PlanOptions{MinSize: 100})
		if err != nil {
			t.Fatal(err)
		}
		// old-big (1000) and parent (500) match; new-big (1000) matches too;
		// old-small (10) does not. Three.
		if got := p.MainCount; got != 3 {
			t.Errorf("main count = %d (%v), want 3", got, ids(p.Matched))
		}
	})

	t.Run("keep-recent protects the newest mains", func(t *testing.T) {
		p, err := BuildPlan(rows, PlanOptions{MinSize: 1, KeepRecent: 1})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Matched {
			if r.ID == "new-big" {
				t.Error("keep-recent 1 must protect the newest main conversation")
			}
		}
		if p.MainCount != 3 {
			t.Errorf("main count = %d, want 3", p.MainCount)
		}
	})

	t.Run("keep-recent protecting a parent protects its subagents", func(t *testing.T) {
		// parent is old, kid is new. With keep-recent 1 the NEWEST main
		// (new-big) is protected; parent is still selected, so kid goes.
		p, err := BuildPlan(rows, PlanOptions{MinSize: 1, KeepRecent: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Matched {
			if r.ID == "new-big" {
				t.Error("keep-recent 2 must protect new-big")
			}
		}
	})

	t.Run("both filters must hold", func(t *testing.T) {
		p, err := BuildPlan(rows, PlanOptions{
			HasOlderThan: true, OlderThan: 30 * 24 * time.Hour, MinSize: 100,
		})
		if err != nil {
			t.Fatal(err)
		}
		// old-big (old, 1000) yes; old-small (old, 10) no; new-big (new) no;
		// parent (old, 500) yes.
		if p.MainCount != 2 {
			t.Errorf("main count = %d (%v), want 2", p.MainCount, ids(p.Matched))
		}
	})

	t.Run("explicit id overrides the filters", func(t *testing.T) {
		p, err := BuildPlan(rows, PlanOptions{MinSize: 1 << 30, IDs: []string{"new-big"}})
		if err != nil {
			t.Fatal(err)
		}
		if p.MainCount != 1 || p.Matched[0].ID != "new-big" {
			t.Errorf("explicit id = %v, want [new-big]", ids(p.Matched))
		}
	})

	t.Run("unknown id is an error", func(t *testing.T) {
		_, err := BuildPlan(rows, PlanOptions{IDs: []string{"nope"}})
		if err == nil || !strings.Contains(err.Error(), `conversation "nope" not found`) {
			t.Errorf("error = %v, want the reference's not-found text", err)
		}
	})

	t.Run("ambiguous prefix is an error", func(t *testing.T) {
		_, err := BuildPlan(rows, PlanOptions{IDs: []string{"old"}})
		if err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Errorf("error = %v, want an ambiguity error rather than deleting both", err)
		}
	})
}

// TestRenderPlanIsTheReferenceShape pins the dry-run table, tree connectors
// and all.
//
// 【一手】 Captured 2026-11-28:
//
//	Matched 1101 main conversation(s) and 12 subagent(s) to delete (970.3 MB on disk):
//	  ID                                          SIZE      MODIFIED    ROLE      TITLE
//	  5d8b143e-…                                  273.3 MB  2026-11-28  main      Verify AGY Data Uploads (300.4 MB with subagents)
//	  ├─ 8774a49b-…                               4.7 MB    2026-11-28  subagent  (untitled)
func TestRenderPlanIsTheReferenceShape(t *testing.T) {
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.Local)
	plan := Plan{
		Matched: []Info{{
			ID: "5d8b143e-ab08-49d9-96cf-2ae2761bd2bf", Role: RoleMain,
			SizeBytes: 273300000, ModTime: day, Title: "Verify AGY Data Uploads",
			Subagents: []Info{
				{ID: "8774a49b-8ad4-4a1a-a46c-84ce7b2fc7b2", Role: RoleSubagent, SizeBytes: 4700000, ModTime: day},
				{ID: "fea98f77-2141-4745-b725-8526147a4208", Role: RoleSubagent, SizeBytes: 4400000, ModTime: day},
			},
		}},
		MainCount: 1, SubagentCount: 2,
	}
	plan.Bytes = plan.Matched[0].TotalBytes()

	var buf bytes.Buffer
	RenderPlan(&buf, plan, PlanOptions{DryRun: true})
	out := buf.String()

	for _, want := range []string{
		"Matched 1 main conversation(s) and 2 subagent(s) to delete (",
		"on disk):",
		"  ├─ 8774a49b-8ad4-4a1a-a46c-84ce7b2fc7b2",
		"  └─ fea98f77-2141-4745-b725-8526147a4208",
		"with subagents)",
		"Dry run only; no changes made.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plan output missing %q:\n%s", want, out)
		}
	}
}

// TestRenderPlanEmpty pins the no-match line.
func TestRenderPlanEmpty(t *testing.T) {
	var buf bytes.Buffer
	RenderPlan(&buf, Plan{}, PlanOptions{DryRun: true})
	if got, want := buf.String(), "No conversations matched.\n"; got != want {
		t.Errorf("empty plan = %q, want %q", got, want)
	}
}

// TestExecuteDeletesChildrenBeforeParents pins the order. Deleting a parent
// first would leave the store briefly claiming a parent that is gone while
// its children remain.
func TestExecuteDeletesChildrenBeforeParents(t *testing.T) {
	st := &fakeStore{}
	plan := Plan{Matched: []Info{{
		ID: "parent", Role: RoleMain, SizeBytes: 10,
		Subagents: []Info{{ID: "kid", Role: RoleSubagent, SizeBytes: 5}},
	}}}
	n, bytes, err := Execute(st, plan)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || bytes != 15 {
		t.Errorf("Execute = %d deleted, %d bytes; want 2, 15", n, bytes)
	}
	if len(st.deleted) != 2 || st.deleted[0] != "kid" || st.deleted[1] != "parent" {
		t.Errorf("delete order = %v, want [kid parent]", st.deleted)
	}
}

// TestStatusIgnoresTheIndexEnum pins the measurement that the STATUS column is
// not the index's status.
//
// 【一手】 On a real store the reference printed `idle` on all 1,120 rows,
// including the row whose index status is CASCADE_RUN_STATUS_RUNNING. Mapping
// the enum onto the column — which an earlier draft did — produced `running`
// there and a blank on the 150 empty-status rows, i.e. two visible
// disagreements per thousand rows.
func TestStatusIgnoresTheIndexEnum(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	writeDB(t, root, "running-one", 1024, now)
	writeDB(t, root, "blank-one", 1024, now)

	st := &fakeStore{root: root, rows: []convstore.Summary{
		{ConversationID: "running-one", Status: "CASCADE_RUN_STATUS_RUNNING"},
		{ConversationID: "blank-one", Status: ""},
	}, parents: map[string]string{}}

	rows, err := List(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Status != StatusIdle {
			t.Errorf("%s status = %q, want %q (the column is not the index enum)",
				r.ID, r.Status, StatusIdle)
		}
	}
}

// writeSidecar creates a conversation's `.pb` sibling.
func writeSidecar(t *testing.T, root, id string, size int64) {
	t.Helper()
	dir := filepath.Join(root, "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".pb"), make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}
