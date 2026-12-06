package viewport

import "testing"

// TestConversationCopyDropsTheMarginAndKeepsCodeIndent is the 1.5.25
// margin fix: the Markdown renderer's two-cell document margin is layout,
// so the copy starts at the text, while a code block's indentation inside
// that margin survives.
func TestConversationCopyDropsTheMarginAndKeepsCodeIndent(t *testing.T) {
	rows := []string{
		"  prose line                         ",
		"",
		"    func main() {",
		"      nested();",
		"    }",
	}
	got := ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	want := "prose line\n\n  func main() {\n    nested();\n  }"
	if got != want {
		t.Fatalf("copy = %q, want %q", got, want)
	}
}

// TestConversationCopyRejoinsSoftWrappedProse pins the other half of the
// same 1.5.25 fix: a paragraph the terminal wrapped is one logical line,
// and the renderer's own trailing space is the word separator.
func TestConversationCopyRejoinsSoftWrappedProse(t *testing.T) {
	rows := []string{
		"  A paragraph that wraps ",
		"  across three rows ",
		"  and ends here.",
	}
	got := ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	want := "A paragraph that wraps across three rows and ends here."
	if got != want {
		t.Fatalf("copy = %q, want %q", got, want)
	}
}

// TestConversationCopyKeepsListItemsApart pins that rejoining stops at a
// block boundary: two bullets are two lines even though the renderer puts
// no blank row between them.
func TestConversationCopyKeepsListItemsApart(t *testing.T) {
	rows := []string{
		"  • first item",
		"  • second item",
		"  1. first numbered",
		"  2. second numbered",
		"  # Heading",
		"  body under the heading",
	}
	got := ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	want := "• first item\n• second item\n1. first numbered\n2. second numbered\n# Heading\nbody under the heading"
	if got != want {
		t.Fatalf("copy = %q, want %q", got, want)
	}
}

// TestConversationCopyJoinsAWrappedBullet pins that a bullet's own
// continuation still rejoins: the block start begins a line, it does not
// forbid the line from wrapping.
func TestConversationCopyJoinsAWrappedBullet(t *testing.T) {
	rows := []string{
		"  • an item long enough to wrap ",
		"  onto the next row.",
		"  • next item",
	}
	got := ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	want := "• an item long enough to wrap onto the next row.\n• next item"
	if got != want {
		t.Fatalf("copy = %q, want %q", got, want)
	}
}

// TestConversationCopyPreservesABlankLine pins that the renderer's blank
// row between blocks copies as a blank line, not as a paragraph join.
func TestConversationCopyPreservesABlankLine(t *testing.T) {
	rows := []string{
		"  first paragraph",
		"",
		"  second paragraph",
	}
	got := ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	want := "first paragraph\n\nsecond paragraph"
	if got != want {
		t.Fatalf("copy = %q, want %q", got, want)
	}
}

// TestConversationCopyRespectsAMidRowStart pins that a selection that
// begins inside a row keeps its column: the margin is dropped only when
// the selection includes it.
func TestConversationCopyRespectsAMidRowStart(t *testing.T) {
	rows := []string{
		"  hello world",
	}
	got := ConversationSelectionText(rows, 0, 8, 0, 12)
	if got != "world" {
		t.Fatalf("copy = %q, want %q", got, "world")
	}
}

// TestConversationCopyKeepsToolDetailRowsApart pins that the transcript's
// own glyphs end a block: two `⎿` detail rows are two lines even though the
// renderer puts no blank row between them.
func TestConversationCopyKeepsToolDetailRowsApart(t *testing.T) {
	rows := []string{
		"  ⏺ Read(file.go)",
		"  ⎿  Read 12 lines",
		"  ⎿  error: no such file",
		"  ⚠ warning: kept",
	}
	got := ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	want := "⏺ Read(file.go)\n⎿  Read 12 lines\n⎿  error: no such file\n⚠ warning: kept"
	if got != want {
		t.Fatalf("copy = %q, want %q", got, want)
	}
}

// TestConversationCopyTrimsTheRightHandPadding pins that the renderer's
// padding to the terminal width is not copied when the selection runs to
// the end of the last row.
func TestConversationCopyTrimsTheRightHandPadding(t *testing.T) {
	rows := []string{
		"  short line                    ",
	}
	got := ConversationSelectionText(rows, 0, 0, 0, 1<<20)
	if got != "short line" {
		t.Fatalf("copy = %q, want %q", got, "short line")
	}
}
