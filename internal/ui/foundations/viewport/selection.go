package viewport

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/ui/tuilib"
	"github.com/justwasm/pigasus/palette"
)

// SelHighlightOpen and SelHighlightClose wrap the selected cells in reverse video.
//
// Cycle 278: reverse video contrasts on every theme, and the selected slice is
// stripped of its inner SGRs before it is drawn, so no reset can punch through
// the cue.
const (
	SelHighlightOpen  = "\x1b[0m\x1b[7m"
	SelHighlightClose = "\x1b[0m"
)

// TextSelection tracks the active text selection across the transcript
// viewport. The input area's selection is owned separately by
// internal/ui/editor/selection.
type TextSelection struct {
	SelDragging bool
	SelStartRow int
	SelStartCol int
	SelEndRow   int
	SelEndCol   int
}

// ResetSelection clears the transcript viewport text selection.
func (s *TextSelection) ResetSelection() {
	s.SelDragging = false
	s.SelStartRow = 0
	s.SelStartCol = 0
	s.SelEndRow = 0
	s.SelEndCol = 0
}

// SelectionRange returns the normalized range (start <= end by row,
// ties broken by col) or (zero, zero, zero, zero, false) when no
// selection is active.
func SelectionRange(sr, sc, er, ec int, dragging bool) (int, int, int, int, bool) {
	if sr == 0 && sc == 0 && er == 0 && ec == 0 {
		return 0, 0, 0, 0, false
	}
	if !dragging && sr == er && sc == ec {
		// A click without a drag — no range to highlight.
		return 0, 0, 0, 0, false
	}
	if sr > er || (sr == er && sc > ec) {
		sr, sc, er, ec = er, ec, sr, sc
	}
	return sr, sc, er, ec, true
}

// SelectionText walks the visible transcript rows and emits the plain-text
// content of the highlighted range.
//
// ANSI escapes are stripped via ansi.Strip because the rows carry embedded colour
// codes that won't survive a raw byte copy to the clipboard. Newlines are kept as \n.
//
// The one exception is two rows that are pieces of the *same* hyperlink: they
// are one logical string, so they are joined without a newline, and the
// continuation row's indent — the layout's, not the link's — is dropped. A URL
// too long for the terminal is cut into chunks, one chunk per row, and every
// chunk carries the complete URL as its OSC 8 target (internal/urlchunk) —
// copying the rows that way is what makes the copy a URL and not a stack of
// lines.
func SelectionText(rows []string, sr, sc, er, ec int) string {
	if sr < 0 || sr >= len(rows) || er < 0 || er >= len(rows) {
		return ""
	}
	var out []byte
	for r := sr; r <= er; r++ {
		plain := ansi.Strip(rows[r])
		width := ansi.StringWidth(plain)
		from, to := 0, width
		if r == sr {
			from = tuilib.ClampInt(sc, 0, width)
		}
		if r == er {
			to = tuilib.ClampInt(ec+1, 0, width)
		}
		if from > to {
			from = to
		}
		text := ansi.Cut(plain, from, to)
		if r > sr {
			if sameLink(rows[r-1], rows[r]) || isPromptContinuation(rows[r-1], rows[r]) {
				text = strings.TrimLeft(text, " \t")
			}
		}
		out = append(out, text...)
		if r != er && !sameLink(rows[r], rows[r+1]) && !isPromptContinuation(rows[r], rows[r+1]) {
			out = append(out, '\n')
		}
	}
	return string(out)
}

// SelectionTextWithoutGutter is SelectionText for a numbered document:
// every row's first gutter cells are the line number and its padding, not
// the document, so they are dropped from the copy.
//
// The pointer's columns are relative to the drawn row, which includes the
// gutter. A column inside the gutter means "from the start of the text",
// and a column past it is shifted left by the gutter so the cut lands on
// the character the pointer was over. Without this, dragging from the left
// edge of a viewer pastes the numbers and the padding with the text.
func SelectionTextWithoutGutter(rows []string, sr, sc, er, ec, gutter int) string {
	if gutter <= 0 {
		return SelectionText(rows, sr, sc, er, ec)
	}
	shift := func(col int) int {
		if col <= gutter {
			return 0
		}
		return col - gutter
	}
	trimmed := make([]string, 0, er-sr+1)
	for r := sr; r <= er && r < len(rows); r++ {
		plain := ansi.Strip(rows[r])
		trimmed = append(trimmed, ansi.Cut(plain, gutter, ansi.StringWidth(plain)))
	}
	if len(trimmed) == 0 {
		return ""
	}
	return SelectionText(trimmed, 0, shift(sc), len(trimmed)-1, shift(ec))
}

// ConversationMargin is the Markdown renderer's document margin: every
// rendered row starts with this many cells of layout, not of text.
//
// The rows the full-screen conversation copies are the renderer's output
// (internal/ui/mdrender sets Glamour's Document Margin to 2), so a copy
// must drop it — otherwise pasted prose arrives indented by the layout and
// a code block's indentation looks two cells wider than it is.
const ConversationMargin = 2

// ConversationSelectionText is SelectionText for the full-screen
// conversation.
//
// Two things differ from a plain table of rows:
//
//   - the Markdown renderer's left margin is layout, so it is dropped from
//     the copy while the indentation *inside* the margin survives, which
//     is what keeps a code block's relative indentation;
//   - a paragraph the terminal soft-wrapped is one logical line, so its
//     rows are rejoined. The renderer pads every row on the right, so the
//     padding is dropped and one space stands in for the space the wrap
//     consumed — except where the wrap fell inside a token that may not be
//     split (a URL, a path), where the two halves are joined as they were.
//     A row that starts a new block (a bullet, a numbered item, a
//     heading, a table, a quote, a fence, a tool-step glyph) is never
//     joined to the row above it, and the renderer's blank row between
//     blocks still copies as a blank line.
//
// 【一手】 agy 1.5.25 changelog: "Fixed copying wrapped prose paragraphs
// and long URLs from the full-screen conversation inserting hard line
// breaks at terminal wrap boundaries instead of rejoining soft-wrapped
// text." and "Fixed copying text from the full-screen conversation
// including the Markdown renderer's leading left margin while preserving
// relative code indentation."
func ConversationSelectionText(rows []string, sr, sc, er, ec int) string {
	if sr < 0 || sr >= len(rows) || er < 0 || er >= len(rows) {
		return ""
	}
	var out []byte
	for r := sr; r <= er; r++ {
		plain := ansi.Strip(rows[r])
		width := ansi.StringWidth(plain)
		from, to := 0, width
		if r == sr {
			from = tuilib.ClampInt(sc, 0, width)
		}
		if r == er {
			to = tuilib.ClampInt(ec+1, 0, width)
		}
		if from > to {
			from = to
		}
		text := ansi.Cut(plain, from, to)
		if from == 0 {
			text = dropConversationMargin(text)
		}

		joinLink := r != er && sameLink(rows[r], rows[r+1])
		joinPrompt := r != er && isPromptContinuation(rows[r], rows[r+1])
		joinProse := r != er && joinsSoftWrappedProse(rows[r], rows[r+1])

		var separator string
		switch {
		case joinLink || joinPrompt:
			// A link chunk or a prompt continuation carries the layout's
			// indent, not the text's.
			text = strings.TrimLeft(text, " \t")
		case joinProse:
			text = strings.TrimRight(text, " ")
			separator = proseJoinSeparator(rows[r], rows[r+1])
		default:
			// No one continues this row, so its right-hand padding is
			// layout too. Trimming never empties a selection, though: a
			// drag across a blank stretch of a row still copies what is
			// there.
			if trimmed := strings.TrimRight(text, " "); trimmed != "" {
				text = trimmed
			}
		}
		out = append(out, text...)
		if separator != "" {
			out = append(out, separator...)
		}
		if r != er && !joinLink && !joinPrompt && !joinProse {
			out = append(out, '\n')
		}
	}
	return string(out)
}

// proseJoinSeparator returns what stands between two rows of the same
// paragraph: nothing when the renderer cut inside a token that cannot be
// split, one space otherwise.
//
// The renderer gives no marker for the cut point, so the two halves are
// what tells: a URL or an absolute path that continues across the boundary
// is one token, and putting a space in it would corrupt the address. Every
// other boundary is the space the wrap consumed — including the boundary
// where the row happens to end exactly at the right edge and carries no
// padding at all, which is why the row's fullness cannot be the signal.
func proseJoinSeparator(a, b string) string {
	last := lastToken(rowContentAfterMargin(a))
	first := firstToken(rowContentAfterMargin(b))
	if last == "" || first == "" {
		return " "
	}
	if isURLToken(last) || isPathToken(last) {
		return ""
	}
	return " "
}

// lastToken returns the text after the final space.
func lastToken(s string) string {
	if i := strings.LastIndexByte(s, ' '); i >= 0 {
		return s[i+1:]
	}
	return s
}

// firstToken returns the text before the first space.
func firstToken(s string) string {
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i]
	}
	return s
}

// isURLToken reports whether s is a scheme-prefixed address.
func isURLToken(s string) bool {
	for _, scheme := range []string{"https://", "http://", "ftp://", "file://", "ssh://", "git://"} {
		if strings.HasPrefix(s, scheme) {
			return true
		}
	}
	return false
}

// isPathToken reports whether s is an absolute or home-relative path.
// A prose word does not end in "/" and does not start with one, so the
// check stays narrow enough not to glue two words together.
func isPathToken(s string) bool {
	if !strings.Contains(s, "/") {
		return false
	}
	for _, prefix := range []string{"/", "~/", "./", "../"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// dropConversationMargin removes up to ConversationMargin leading spaces,
// leaving everything after it — the code indentation, the list marker —
// untouched.
func dropConversationMargin(s string) string {
	i := 0
	for i < len(s) && i < ConversationMargin && s[i] == ' ' {
		i++
	}
	return s[i:]
}

// joinsSoftWrappedProse reports whether row b continues a paragraph that
// row a started, rather than starting a block of its own.
//
// The renderer wraps a paragraph onto as many rows as it needs and puts a
// blank row between blocks, so two consecutive prose rows are one
// paragraph. A row whose content starts one level deeper is code (or a
// nested continuation) and keeps its newline; a row that opens a new block
// does too.
func joinsSoftWrappedProse(a, b string) bool {
	if !isConversationProse(a) || !isConversationProse(b) {
		return false
	}
	// A heading, a table row or a quote is a block on its own: nothing
	// wraps out of it, and nothing wraps into it. A bullet or a numbered
	// item does wrap, so it may own continuation rows while still
	// starting a line of its own.
	if startsStructuralBlock(rowContentAfterMargin(a)) {
		return false
	}
	return !startsConversationBlock(rowContentAfterMargin(b))
}

// isConversationProse reports whether the row is prose: it begins exactly
// at the document margin with a non-space cell, so it is neither blank,
// nor indented into a code block or a nested list.
func isConversationProse(row string) bool {
	content := rowContentAfterMargin(row)
	return content != "" && content[0] != ' '
}

// rowContentAfterMargin returns the row's text with the document margin
// and its colour sequences removed.
func rowContentAfterMargin(row string) string {
	return dropConversationMargin(ansi.Strip(row))
}

// startsConversationBlock reports whether rendered content opens a new
// Markdown block whose first row must not be joined to the row above.
func startsConversationBlock(content string) bool {
	if content == "" {
		return true
	}
	return startsStructuralBlock(content) || startsListItem(content)
}

// startsStructuralBlock reports whether rendered content is a block that
// neither wraps into the row above nor wraps onto the row below.
func startsStructuralBlock(content string) bool {
	switch {
	case strings.HasPrefix(content, "#"):
		return true
	case strings.HasPrefix(content, ">"), strings.HasPrefix(content, "│"), strings.HasPrefix(content, "|"):
		return true
	case strings.HasPrefix(content, "```"), strings.HasPrefix(content, "~~~"):
		return true
	// The tool-step and notice glyphs lead a row of their own: two detail
	// rows are two lines, not one wrapped sentence.
	case strings.HasPrefix(content, "⎿"), strings.HasPrefix(content, "⏺"),
		strings.HasPrefix(content, "✓"), strings.HasPrefix(content, "✗"),
		strings.HasPrefix(content, "❯"), strings.HasPrefix(content, "▸"),
		strings.HasPrefix(content, "⚠"):
		return true
	}
	return false
}

// startsListItem reports whether rendered content begins a bullet or an
// ordered item.
func startsListItem(content string) bool {
	switch {
	case strings.HasPrefix(content, "•"), strings.HasPrefix(content, "◦"):
		return true
	case strings.HasPrefix(content, "- "), strings.HasPrefix(content, "* "), strings.HasPrefix(content, "+ "):
		return true
	}
	return startsNumberedItem(content)
}

// startsNumberedItem reports whether content begins an ordered-list item
// such as "1. text" or "2) text".
func startsNumberedItem(content string) bool {
	i := 0
	for i < len(content) && content[i] >= '0' && content[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(content) {
		return false
	}
	if content[i] != '.' && content[i] != ')' {
		return false
	}
	i++
	return i < len(content) && content[i] == ' '
}

// isPromptContinuation reports whether row b is a soft-wrapped continuation of user prompt row a.
// In AGY 1.5.12: copying a long prompt with the mouse in altscreen mode no longer puts a line break
// wherever the prompt wrapped on screen; a prompt you sent now copies as you typed it without soft-wrap newlines.
func isPromptContinuation(a, b string) bool {
	if !IsUserPromptRow(a) && !isIndentedPromptContinuation(a) {
		return false
	}
	if IsUserPromptRow(b) {
		return false
	}
	return isIndentedPromptContinuation(b)
}

func isIndentedPromptContinuation(row string) bool {
	plain := ansi.Strip(row)
	if strings.HasPrefix(plain, "  ") && len(strings.TrimSpace(plain)) > 0 {
		return strings.HasPrefix(row, palette.UserFgBoldOpen) ||
			strings.HasPrefix(row, palette.WarningBlueOpen) ||
			strings.HasPrefix(row, "\x1b[38;2;38;139;210")
	}
	return false
}

// sameLink reports whether two rows are pieces of the same hyperlink.
//
// A row that is a piece of a hyperlink carries the *complete* link as
// its target — the URL chunk rows do (internal/urlchunk) — so the
// target names the logical string the row belongs to.
func sameLink(a, b string) bool {
	ta := linkTarget(a)
	return ta != "" && ta == linkTarget(b)
}

// linkTarget returns the OSC 8 target of a row, or "" when the row is
// not a hyperlink.
func linkTarget(row string) string {
	const open = "\x1b]8;;"
	i := strings.Index(row, open)
	if i < 0 {
		return ""
	}
	rest := row[i+len(open):]
	// The target ends at the string terminator: ST (ESC \) or BEL.
	if j := strings.Index(rest, "\x1b\\"); j >= 0 {
		return rest[:j]
	}
	if j := strings.Index(rest, "\x07"); j >= 0 {
		return rest[:j]
	}
	return ""
}

// ApplySelectionHighlight returns the given transcript row with selection
// cells re-coloured. Rows outside the selection range are returned untouched.
func ApplySelectionHighlight(row string, sr, sc, er, ec, rowIdx int) string {
	if rowIdx < sr || rowIdx > er {
		return row
	}
	rowWidth := ansi.StringWidth(row)
	if rowWidth == 0 {
		return row
	}
	from := 0
	to := rowWidth
	if rowIdx == sr {
		from = sc
	}
	if rowIdx == er {
		to = ec + 1
	}
	if from > rowWidth {
		from = rowWidth
	}
	if to > rowWidth {
		to = rowWidth
	}
	if from >= to {
		return row
	}
	return ApplySelectionHighlightToRow(row, from, to)
}

// ApplySelectionHighlightToRow highlights the cell range [fromCell, toCell] in reverse video.
func ApplySelectionHighlightToRow(row string, fromCell, toCell int) string {
	rowWidth := ansi.StringWidth(row)
	if rowWidth == 0 || fromCell >= toCell {
		return row
	}
	if fromCell > rowWidth {
		fromCell = rowWidth
	}
	if toCell > rowWidth {
		toCell = rowWidth
	}
	if fromCell >= toCell {
		return row
	}
	prefix := ansi.Cut(row, 0, fromCell)
	selected := ansi.Strip(ansi.Cut(row, fromCell, toCell))
	suffix := ansi.Cut(row, toCell, rowWidth)
	return prefix + SelHighlightOpen + selected + SelHighlightClose + suffix
}

// SelectionPass applies the highlight to every row in the visible transcript.
func SelectionPass(rows []string, sr, sc, er, ec int, active bool) []string {
	if !active {
		return rows
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = ApplySelectionHighlight(r, sr, sc, er, ec, i)
	}
	return out
}
