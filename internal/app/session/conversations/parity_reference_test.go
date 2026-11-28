package conversations

// parity_reference_test.go — the two facts from the 1.5.19 differential run
// that a unit test can hold without shipping a real store.
//
// The differential itself was run on 2026-11-28 against a copy of a real
// store (1,122 conversation files, 476 subagent metadata files) and reached
// byte-for-byte agreement with the reference on both commands: 1,122 `list`
// rows and the 110-row `clean` tree. That store holds the user's own
// conversations, so its captured output is NOT in the repository — the
// evidence for it is the cycle report, and these tests pin the two rules
// that the differential exposed, because both are counter-intuitive enough
// that the next person will otherwise "fix" them.

import (
	"testing"
	"time"
)

// TestPlanAndListUseDifferentTieBreaks pins the single most surprising
// measurement of the 1.5.19 work.
//
// On one store, the group of 704.0 KB conversations prints:
//
//	list : 8d7a322c, f8fd1001, e344ffc8   (mtime descending)
//	clean: 8d7a322c, e344ffc8, f8fd1001   (id ascending)
//
// All six of `clean`'s tie groups were id-ascending; only three of
// `list`'s thirteen were. A single shared comparator therefore cannot
// reproduce both, and collapsing them into one — the obvious tidy-up —
// reintroduces a 30-line diff on a 110-row plan.
func TestPlanAndListUseDifferentTieBreaks(t *testing.T) {
	base := time.Date(2026, 11, 28, 19, 55, 56, 0, time.UTC)
	// Same size, three different mtimes: 8d7a322c newest, e344ffc8 oldest.
	rows := []Info{
		{ID: "e344ffc8", SizeBytes: 720896, ModTime: base.Add(736 * time.Microsecond / 1000)},
		{ID: "8d7a322c", SizeBytes: 720896, ModTime: base.Add(225 * time.Millisecond)},
		{ID: "f8fd1001", SizeBytes: 720896, ModTime: base.Add(744 * time.Millisecond)},
	}

	byList := append([]Info(nil), rows...)
	Sort(byList, SortSize)
	if got := ids(byList); got[0] != "f8fd1001" || got[2] != "e344ffc8" {
		t.Errorf("list tie order = %v, want newest-mtime first (f8fd1001 … e344ffc8)", got)
	}

	byPlan := append([]Info(nil), rows...)
	SortPlan(byPlan)
	if got := ids(byPlan); got[0] != "8d7a322c" || got[1] != "e344ffc8" || got[2] != "f8fd1001" {
		t.Errorf("plan tie order = %v, want id ascending (8d7a322c e344ffc8 f8fd1001)", got)
	}
}

// TestSizesHaveTwoDifferentTitleWidths pins that `list` truncates at 60
// runes and `clean` at 50.
//
// The same three titles truncated differently in the two tables:
//
//	list : Count from 1 to 5, each number on a new line with bold **nu…
//	clean: Count from 1 to 5, each number on a new line with…
//
// Using one width for both makes three rows disagree in each command.
func TestSizesHaveTwoDifferentTitleWidths(t *testing.T) {
	long := "Count from 1 to 5, each number on a new line with bold **number**"
	row := Info{Title: long}

	if got := len([]rune(row.DisplayTitle())); got != TitleWidth {
		t.Errorf("DisplayTitle length = %d, want %d", got, TitleWidth)
	}
	if got := len([]rune(row.PlanTitle())); got != PlanTitleWidth {
		t.Errorf("PlanTitle length = %d, want %d", got, PlanTitleWidth)
	}
	if TitleWidth == PlanTitleWidth {
		t.Error("the two tables use different widths; one shared constant cannot reproduce both")
	}
}

// TestRowSizeIncludesThePbSidecar pins that a conversation's reported size
// includes its `.pb` sibling.
//
// Measured: on a real store the three conversations carrying a `.pb` printed
// 687.1 KB, 440.2 KB and 439.6 KB where their `.db` files alone are 384.0 KB.
// Counting only `.db` under-reported the list total by exactly the `.pb`
// bytes (969.9 MB vs the reference's 970.3 MB), which is how the bug was
// found.
func TestRowSizeIncludesThePbSidecar(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	writeDB(t, root, "with-pb", 393216, now) // 384.0 KB
	writeSidecar(t, root, "with-pb", 310364)

	st := &fakeStore{root: root, parents: map[string]string{}}
	rows, err := List(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if got, want := rows[0].SizeBytes, int64(393216+310364); got != want {
		t.Errorf("SizeBytes = %d, want %d (.db + .pb)", got, want)
	}
	if got, want := FormatBytes(rows[0].SizeBytes), "687.1 KB"; got != want {
		t.Errorf("rendered size = %q, want %q — the measured reference value", got, want)
	}
}
