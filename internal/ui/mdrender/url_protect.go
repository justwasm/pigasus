// url_protect.go — keep a URL that fits on one line from being split at a
// hyphen.
//
// Glamour wraps a paragraph with lipgloss.Wrap, whose break points include
// the hyphen. A URL is one word to CommonMark but many to that wrapper, so
// "https://example.com/some-path-with-hyphens" is cut after "with-" even
// when the whole URL would fit on the next line.
//
// 【一手】 agy 1.5.25 changelog: "Fixed Markdown URLs splitting across
// lines at hyphens or punctuation when they fit on one line, keeping links
// intact and clickable in terminals without hyperlink support."
//
// The fix is a two-pass one:
//
//  1. before rendering, a URL that fits in the renderable width has its
//     hyphens replaced by U+2011 NON-BREAKING HYPHEN, which the wrapper
//     treats as an ordinary word character;
//  2. after rendering, every U+2011 is turned back into "-", so the text,
//     the OSC 8 target and any copied URL are byte-identical to the source.
//
// A URL that does not fit is left alone: it has to break somewhere, and
// breaking it at a hyphen is the best place.
package mdrender

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// nonBreakingHyphen is the placeholder used while rendering. It is one
// cell wide, so it does not change the measured width of the URL.
const nonBreakingHyphen = "\u2011"

// protectFittingURLHyphens replaces the hyphens inside URLs that fit in
// one line with a non-breaking hyphen.
func protectFittingURLHyphens(src string, width int) string {
	limit := usableURLWidth(width)
	if limit <= 0 || !strings.Contains(src, "://") {
		return src
	}
	var b strings.Builder
	b.Grow(len(src))
	inFence := false
	for _, line := range splitKeepingNewline(src) {
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			b.WriteString(line)
			continue
		}
		if inFence {
			b.WriteString(line)
			continue
		}
		b.WriteString(protectURLHyphensInLine(line, limit))
	}
	return b.String()
}

// unprotectURLHyphens turns the placeholders back into hyphens after the
// renderer has wrapped the text.
func unprotectURLHyphens(rendered string) string {
	if !strings.Contains(rendered, nonBreakingHyphen) {
		return rendered
	}
	return strings.ReplaceAll(rendered, nonBreakingHyphen, "-")
}

// usableURLWidth is the number of cells glamour gives a paragraph inside
// the document margin (2 cells on each side).
func usableURLWidth(width int) int {
	if width <= 0 {
		width = 80
	}
	if width <= 4 {
		return 0
	}
	return width - 4
}

// protectURLHyphensInLine protects the bare URLs of one line. A URL inside
// an inline code span keeps its hyphens: code is verbatim, and changing it
// would change what the user is told to run.
func protectURLHyphensInLine(line string, limit int) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		start := urlStartAt(line, i)
		if start < 0 {
			b.WriteByte(line[i])
			i++
			continue
		}
		end := urlEnd(line, start)
		url := line[start:end]
		if inInlineCode(line, start) || isLinkDestination(line, start) || ansi.StringWidth(url) > limit {
			b.WriteString(url)
			i = end
			continue
		}
		b.WriteString(strings.ReplaceAll(url, "-", nonBreakingHyphen))
		i = end
	}
	return b.String()
}

// urlStartAt returns the index of a scheme prefix at or after i, or -1.
func urlStartAt(line string, i int) int {
	for _, scheme := range []string{"https://", "http://"} {
		if strings.HasPrefix(line[i:], scheme) {
			// A prefix glued to a preceding word is not a URL.
			if i > 0 && isURLWordByte(line[i-1]) {
				return -1
			}
			return i
		}
	}
	return -1
}

// urlEnd returns the index one past the URL's last byte. A URL ends at
// whitespace, at the angle bracket of an autolink, or at a quoting
// delimiter; punctuation such as a trailing period stays with the URL,
// because it is indistinguishable from a path character without parsing.
func urlEnd(line string, start int) int {
	i := start
	for i < len(line) {
		c := line[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' ||
			c == '<' || c == '>' || c == '"' || c == '\'' || c == '`' {
			break
		}
		i++
	}
	return i
}

// inInlineCode reports whether position pos sits inside a single-backtick
// span on this line.
func inInlineCode(line string, pos int) bool {
	backticks := 0
	for i := 0; i < pos && i < len(line); i++ {
		if line[i] == '`' {
			backticks++
		}
	}
	return backticks%2 == 1
}

// isLinkDestination reports whether the URL at start is a Markdown link
// destination — "](" immediately precedes it. The destination is not
// rendered as text, so its hyphens never reach the wrapper's break points,
// and rewriting them would only risk a percent-encoded OSC 8 target.
func isLinkDestination(line string, start int) bool {
	return start >= 2 && line[start-2:start] == "]("
}

// isURLWordByte reports whether b can be part of the word a URL is glued
// to. A URL always starts a word; "xhttps://…" is prose, not a link.
func isURLWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// splitKeepingNewline splits src into lines that keep their trailing "\n",
// so the returned concatenation is src.
func splitKeepingNewline(src string) []string {
	if src == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			out = append(out, src[start:i+1])
			start = i + 1
		}
	}
	if start < len(src) {
		out = append(out, src[start:])
	}
	return out
}
