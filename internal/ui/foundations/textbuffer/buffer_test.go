package textbuffer

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The buffer's key vocabulary is the package's whole contract: which keys it
// claims and what each one does to the text. These tests drive HandleKey, the
// only door into the buffer, rather than the private helpers, so a change that
// reroutes a key through the wrong helper fails here.

// key builds a key with no modifier.
func key(code rune) tea.Key { return tea.Key{Code: code} }

// text builds a printable key, the way bubbletea delivers a typed character:
// Code carries the rune and Text carries it as a string.
func text(s string) tea.Key {
	r := []rune(s)
	if len(r) != 1 {
		panic("text() takes exactly one rune; use textAll for more")
	}
	return tea.Key{Code: r[0], Text: s}
}

// textAll builds a key whose Text is several runes, which is how a paste
// arrives.
func textAll(s string) tea.Key { return tea.Key{Text: s} }

// withMod builds a key with modifiers.
func withMod(code rune, mod tea.KeyMod) tea.Key { return tea.Key{Code: code, Mod: mod} }

// typed returns a buffer holding s with the cursor at the end, the state a
// panel is in after the user typed s.
func typed(t *testing.T, s string) *Buffer {
	t.Helper()
	b := New()
	b.SetValue(s)
	return &b
}

func TestZeroValueIsUsable(t *testing.T) {
	// The doc's claim: "The zero value is usable: it holds one empty line."
	// A Buffer declared as a struct field never passes through New, so this
	// is the state linecomments.Editor.Buffer starts in.
	var b Buffer

	if got := b.Value(); got != "" {
		t.Errorf("zero Value() = %q, want empty", got)
	}
	if rows := b.Rows(""); len(rows) != 1 {
		t.Fatalf("zero Rows() has %d rows, want 1 (the doc's empty line)", len(rows))
	}

	// The insert is what used to panic: lines was nil, so lines[row] was an
	// out-of-range index.
	if ok := b.HandleKey(text("a")); !ok {
		t.Error("zero HandleKey('a') = false, want true")
	}
	if got := b.Value(); got != "a" {
		t.Errorf("after typing on the zero value, Value() = %q, want %q", got, "a")
	}
}

func TestZeroValueRowsMarkTheCursor(t *testing.T) {
	var b Buffer
	rows := b.Rows("> ")
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	// An empty line with the cursor at column 0 renders the cursor's blank.
	if want := "> " + cursorOpen + " " + cursorClose; rows[0] != want {
		t.Errorf("row = %q, want %q", rows[0], want)
	}
}

// TestEnterIsNotTheBuffersKey pins the package's central claim: a bare Enter
// belongs to the panel, because only the panel knows what Enter means (save
// the comment, run the search). The buffer claims only the modified Enter.
func TestEnterIsNotTheBuffersKey(t *testing.T) {
	b := typed(t, "abc")

	if ok := b.HandleKey(key(tea.KeyEnter)); ok {
		t.Error("bare Enter was claimed, want released to the panel")
	}
	if got := b.Value(); got != "abc" {
		t.Errorf("bare Enter changed the text: %q", got)
	}
}

func TestModifiedEnterInsertsANewline(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  tea.KeyMod
	}{
		{"alt", tea.ModAlt},
		{"shift", tea.ModShift},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := typed(t, "ab")
			if ok := b.HandleKey(withMod(tea.KeyEnter, tc.mod)); !ok {
				t.Fatalf("%s+Enter was not claimed", tc.name)
			}
			if got, want := b.Value(), "ab\n"; got != want {
				t.Errorf("Value() = %q, want %q", got, want)
			}
			// The newline splits the line and the cursor starts the new one.
			if b.row != 1 || b.col != 0 {
				t.Errorf("cursor = (%d,%d), want (1,0)", b.row, b.col)
			}
		})
	}
}

func TestModifiedEnterSplitsAtTheCursor(t *testing.T) {
	b := typed(t, "abcd")
	// Move to the middle: four lefts put the cursor at column 0, so go from
	// the end with two.
	b.HandleKey(key(tea.KeyLeft))
	b.HandleKey(key(tea.KeyLeft))
	b.HandleKey(withMod(tea.KeyEnter, tea.ModAlt))

	if got, want := b.Value(), "ab\ncd"; got != want {
		t.Errorf("Value() = %q, want %q", got, want)
	}
	if b.row != 1 || b.col != 0 {
		t.Errorf("cursor = (%d,%d), want (1,0) — the tail starts the new line", b.row, b.col)
	}
}

func TestControlAndAltCharactersAreCommands(t *testing.T) {
	// A key with Text but a control or alt modifier is a shortcut, not text.
	// The buffer must decline it so the panel can run its binding.
	for _, tc := range []struct {
		name string
		mod  tea.KeyMod
	}{
		{"ctrl", tea.ModCtrl},
		{"alt", tea.ModAlt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := typed(t, "")
			k := tea.Key{Code: 'a', Text: "a", Mod: tc.mod}
			if ok := b.HandleKey(k); ok {
				t.Errorf("%s+a was claimed, want declined", tc.name)
			}
			if got := b.Value(); got != "" {
				t.Errorf("%s+a wrote text: %q", tc.name, got)
			}
		})
	}
}

func TestUnprintableKeyIsDeclined(t *testing.T) {
	b := typed(t, "")
	// No Text and no code the buffer knows: a function key, say.
	if ok := b.HandleKey(tea.Key{Code: tea.KeyF1}); ok {
		t.Error("F1 was claimed, want declined")
	}
}

// TestPastedTextIsInsertedRuneByRune covers a key whose Text carries more than
// one rune, which is how a paste arrives.
func TestPastedTextIsInsertedRuneByRune(t *testing.T) {
	b := typed(t, "")
	if ok := b.HandleKey(textAll("hello")); !ok {
		t.Fatal("paste was declined")
	}
	if got, want := b.Value(), "hello"; got != want {
		t.Errorf("Value() = %q, want %q", got, want)
	}
	if b.col != 5 {
		t.Errorf("cursor col = %d, want 5", b.col)
	}
}

func TestBackspaceDeletesBeforeTheCursor(t *testing.T) {
	b := typed(t, "abc")
	if ok := b.HandleKey(key(tea.KeyBackspace)); !ok {
		t.Fatal("Backspace was declined")
	}
	if got, want := b.Value(), "ab"; got != want {
		t.Errorf("Value() = %q, want %q", got, want)
	}
	if b.col != 2 {
		t.Errorf("cursor col = %d, want 2", b.col)
	}
}

// TestBackspaceAtColumnZeroDoesNotJoinLines pins a deliberate limit: the
// current implementation returns at column 0 instead of merging the line into
// the one above. If that changes, this test is where the decision is recorded.
func TestBackspaceAtColumnZeroDoesNotJoinLines(t *testing.T) {
	b := typed(t, "ab\ncd")
	// Put the cursor at the start of the second line.
	b.HandleKey(key(tea.KeyHome))
	if b.row != 1 || b.col != 0 {
		t.Fatalf("cursor = (%d,%d), want (1,0)", b.row, b.col)
	}

	b.HandleKey(key(tea.KeyBackspace))
	if got, want := b.Value(), "ab\ncd"; got != want {
		t.Errorf("Value() = %q, want %q — column 0 must not join lines", got, want)
	}
}

func TestDeleteRemovesAtTheCursor(t *testing.T) {
	b := typed(t, "abc")
	b.HandleKey(key(tea.KeyHome))
	if ok := b.HandleKey(key(tea.KeyDelete)); !ok {
		t.Fatal("Delete was declined")
	}
	if got, want := b.Value(), "bc"; got != want {
		t.Errorf("Value() = %q, want %q", got, want)
	}
	// Delete does not move the cursor.
	if b.col != 0 {
		t.Errorf("cursor col = %d, want 0", b.col)
	}
}

func TestDeleteAtEndOfLineIsANoOp(t *testing.T) {
	b := typed(t, "abc")
	b.HandleKey(key(tea.KeyDelete))
	if got, want := b.Value(), "abc"; got != want {
		t.Errorf("Value() = %q, want %q", got, want)
	}
}

func TestHorizontalArrowsCrossLineBoundaries(t *testing.T) {
	b := typed(t, "ab\ncd")

	// From the end of line 0, Right wraps to the start of line 1.
	b.HandleKey(key(tea.KeyUp))
	b.HandleKey(key(tea.KeyHome))
	if b.row != 0 || b.col != 0 {
		t.Fatalf("setup: cursor = (%d,%d), want (0,0)", b.row, b.col)
	}
	b.HandleKey(key(tea.KeyEnd))
	if b.col != 2 {
		t.Fatalf("End put the cursor at col %d, want 2", b.col)
	}
	b.HandleKey(key(tea.KeyRight))
	if b.row != 1 || b.col != 0 {
		t.Errorf("Right past the end of a line: cursor = (%d,%d), want (1,0)", b.row, b.col)
	}

	// And Left from the start of line 1 wraps back to the end of line 0.
	b.HandleKey(key(tea.KeyLeft))
	if b.row != 0 || b.col != 2 {
		t.Errorf("Left past the start of a line: cursor = (%d,%d), want (0,2)", b.row, b.col)
	}
}

func TestHorizontalArrowsStopAtTheBufferEnds(t *testing.T) {
	b := typed(t, "ab")
	b.HandleKey(key(tea.KeyHome))
	b.HandleKey(key(tea.KeyLeft))
	if b.row != 0 || b.col != 0 {
		t.Errorf("Left at the buffer start: cursor = (%d,%d), want (0,0)", b.row, b.col)
	}

	b.HandleKey(key(tea.KeyEnd))
	b.HandleKey(key(tea.KeyRight))
	if b.row != 0 || b.col != 2 {
		t.Errorf("Right at the buffer end: cursor = (%d,%d), want (0,2)", b.row, b.col)
	}
}

// TestVerticalArrowsClampTheColumn covers the case that makes vertical movement
// usable: moving from a long line to a short one must not leave the cursor
// past the short line's end.
func TestVerticalArrowsClampTheColumn(t *testing.T) {
	b := typed(t, "abcdef\nxy")
	// Cursor is at the end of line 1 (col 2). Go up to line 0, col 2.
	b.HandleKey(key(tea.KeyUp))
	if b.row != 0 || b.col != 2 {
		t.Fatalf("Up: cursor = (%d,%d), want (0,2)", b.row, b.col)
	}
	b.HandleKey(key(tea.KeyEnd))
	if b.col != 6 {
		t.Fatalf("End: col = %d, want 6", b.col)
	}

	// Down to the short line: the column must clamp to its length, not stay
	// at 6.
	b.HandleKey(key(tea.KeyDown))
	if b.row != 1 {
		t.Errorf("Down: row = %d, want 1", b.row)
	}
	if b.col != 2 {
		t.Errorf("Down onto a short line: col = %d, want 2 (clamped)", b.col)
	}
}

func TestVerticalArrowsStopAtTheBufferEnds(t *testing.T) {
	b := typed(t, "a\nb")
	b.HandleKey(key(tea.KeyUp))
	b.HandleKey(key(tea.KeyUp))
	if b.row != 0 {
		t.Errorf("Up at the top: row = %d, want 0", b.row)
	}
	b.HandleKey(key(tea.KeyDown))
	b.HandleKey(key(tea.KeyDown))
	if b.row != 1 {
		t.Errorf("Down at the bottom: row = %d, want 1", b.row)
	}
}

func TestHomeAndEnd(t *testing.T) {
	b := typed(t, "abc")
	b.HandleKey(key(tea.KeyHome))
	if b.col != 0 {
		t.Errorf("Home: col = %d, want 0", b.col)
	}
	b.HandleKey(key(tea.KeyEnd))
	if b.col != 3 {
		t.Errorf("End: col = %d, want 3", b.col)
	}
}

// TestRowsMarksTheCursorInReverseVideo asserts the rendered bytes, not the
// buffer's row and col: the panel draws these strings, so the escape sequence
// is the contract.
func TestRowsMarksTheCursorInReverseVideo(t *testing.T) {
	b := typed(t, "abc")
	b.HandleKey(key(tea.KeyHome))

	rows := b.Rows("")
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	want := cursorOpen + "a" + cursorClose + "bc"
	if rows[0] != want {
		t.Errorf("row = %q, want %q", rows[0], want)
	}
	// The marks are the reverse-video pair the package declares.
	if !strings.HasPrefix(want, "\x1b[7m") || !strings.Contains(want, "\x1b[27m") {
		t.Fatalf("the test's own expectation drifted from the escape codes: %q", want)
	}
}

func TestRowsMarksABlankAtTheEndOfTheLine(t *testing.T) {
	// A cursor at the end of the text still has to be visible, so it marks a
	// space rather than nothing.
	b := typed(t, "ab")
	rows := b.Rows("")
	want := "ab" + cursorOpen + " " + cursorClose
	if rows[0] != want {
		t.Errorf("row = %q, want %q", rows[0], want)
	}
}

func TestRowsMarksOnlyTheCursorsLine(t *testing.T) {
	b := typed(t, "ab\ncd")
	b.HandleKey(key(tea.KeyUp))
	b.HandleKey(key(tea.KeyHome))

	rows := b.Rows("")
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}
	if !strings.Contains(rows[0], cursorOpen) {
		t.Errorf("the cursor's line is unmarked: %q", rows[0])
	}
	if strings.Contains(rows[1], cursorOpen) {
		t.Errorf("a line without the cursor is marked: %q", rows[1])
	}
}

func TestRowsCarryThePanelsPrefix(t *testing.T) {
	b := typed(t, "a\nb")
	rows := b.Rows("> ")
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}
	for i, r := range rows {
		if !strings.HasPrefix(r, "> ") {
			t.Errorf("row %d = %q, want the %q prefix", i, r, "> ")
		}
	}
}

// TestWideRunesOccupyOneColumnEach records the buffer's column model: a rune is
// a column, whatever its display width. The panels do their own width
// accounting; the buffer's cursor indexes runes.
func TestWideRunesOccupyOneColumnEach(t *testing.T) {
	b := typed(t, "日本語")
	if b.col != 3 {
		t.Fatalf("after SetValue, col = %d, want 3 runes", b.col)
	}

	b.HandleKey(key(tea.KeyHome))
	b.HandleKey(key(tea.KeyRight))
	if b.col != 1 {
		t.Errorf("Right over one wide rune: col = %d, want 1", b.col)
	}

	rows := b.Rows("")
	// The cursor marks the second rune, so the first must survive intact.
	if !strings.Contains(rows[0], "日") {
		t.Errorf("the first rune was mangled: %q", rows[0])
	}
	if !strings.Contains(rows[0], cursorOpen+"本"+cursorClose) {
		t.Errorf("the cursor is not on the second rune: %q", rows[0])
	}
}

func TestCombiningMarksAreSeparateColumns(t *testing.T) {
	// "e" + U+0301 is two runes. The buffer counts two columns; that is its
	// model, and the test records it rather than asserting a rendering rule.
	b := typed(t, "e\u0301")
	if b.col != 2 {
		t.Errorf("col = %d, want 2 runes", b.col)
	}
}

func TestSetValuePutsTheCursorAtTheEnd(t *testing.T) {
	b := New()
	b.SetValue("ab\ncde")
	if got, want := b.Value(), "ab\ncde"; got != want {
		t.Errorf("Value() = %q, want %q", got, want)
	}
	if b.row != 1 || b.col != 3 {
		t.Errorf("cursor = (%d,%d), want (1,3)", b.row, b.col)
	}
}

func TestSetValueSplitsOnNewlines(t *testing.T) {
	b := New()
	b.SetValue("a\n\nb")
	rows := b.Rows("")
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3 (the empty line is a line)", len(rows))
	}
	if got, want := b.Value(), "a\n\nb"; got != want {
		t.Errorf("round trip: Value() = %q, want %q", got, want)
	}
}

func TestValueRoundTripsThroughSetValue(t *testing.T) {
	for _, s := range []string{"", "a", "a\nb", "a\n\nb", "\n", "\n\n", "trailing\n"} {
		b := New()
		b.SetValue(s)
		if got := b.Value(); got != s {
			t.Errorf("SetValue(%q).Value() = %q", s, got)
		}
	}
}

func TestResetEmptiesTheBuffer(t *testing.T) {
	b := typed(t, "ab\ncd")
	b.Reset()
	if got := b.Value(); got != "" {
		t.Errorf("Value() = %q, want empty", got)
	}
	if b.row != 0 || b.col != 0 {
		t.Errorf("cursor = (%d,%d), want (0,0)", b.row, b.col)
	}
	if rows := b.Rows(""); len(rows) != 1 {
		t.Errorf("got %d rows after Reset, want 1", len(rows))
	}
}

// TestNilReceiverIsInert covers the five guards the methods open with: a nil
// *Buffer is a valid "there is no buffer" value, so the methods answer instead
// of dereferencing. nilguard reports these as unprotected without this test.
func TestNilReceiverIsInert(t *testing.T) {
	var b *Buffer

	if got := b.Value(); got != "" {
		t.Errorf("nil Value() = %q, want empty", got)
	}
	if rows := b.Rows("> "); rows != nil {
		t.Errorf("nil Rows() = %v, want nil", rows)
	}
	if ok := b.HandleKey(text("a")); ok {
		t.Error("nil HandleKey() = true, want false")
	}
	// Reset and SetValue are void; the assertion is that they do not panic.
	b.Reset()
	b.SetValue("a")
}
