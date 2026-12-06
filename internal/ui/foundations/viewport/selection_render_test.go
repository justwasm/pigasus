package viewport_test

import (
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/ui/foundations/viewport"
	"github.com/justwasm/pigasus/internal/ui/mdrender"
)

// renderedRows renders src the way the transcript does and splits it into
// rows, dropping only the trailing newline the renderer leaves behind.
func renderedRows(t *testing.T, src string, width int) []string {
	t.Helper()
	out := mdrender.RenderMarkdown(src, width)
	return strings.Split(strings.TrimRight(out, "\n"), "\n")
}

// TestCopyRoundTripsAWrappedParagraph is the end-to-end shape of the
// 1.5.25 fix: a paragraph the renderer wrapped is pasted back as the
// sentence it was, with the renderer's padding gone and the wrap points
// turned into the single spaces they consumed.
func TestCopyRoundTripsAWrappedParagraph(t *testing.T) {
	want := "This is a long prose paragraph that should wrap across several rows in the terminal when the width is narrow enough to force it."
	rows := renderedRows(t, want+"\n", 60)
	if len(rows) < 3 {
		t.Fatalf("the fixture did not wrap: %q", rows)
	}
	got := viewport.ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	if got != want {
		t.Fatalf("copy = %q\nwant %q", got, want)
	}
}

// TestCopyRoundTripsAWrappedURL pins the token half: a URL the renderer cut
// mid-token is pasted back as one URL, with no space where the cut was.
func TestCopyRoundTripsAWrappedURL(t *testing.T) {
	url := "https://example.com/a/very/long/path/that/keeps/going/and/going"
	want := "See " + url + " for the details."
	rows := renderedRows(t, want+"\n", 40)
	if len(rows) < 3 {
		t.Fatalf("the fixture did not wrap: %q", rows)
	}
	got := viewport.ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	if got != want {
		t.Fatalf("copy = %q\nwant %q", got, want)
	}
}

// TestCopyRoundTripsAProseThenURLParagraph pins the boundary this
// implementation first got wrong: a row can end exactly at the right edge
// without ending a word, so "the row is full" cannot decide the separator.
func TestCopyRoundTripsAProseThenURLParagraph(t *testing.T) {
	url := "https://example.com/a/very/long/path/that/keeps/going/and/going"
	want := "This is a long prose paragraph that should wrap across several rows in the terminal when the width is narrow enough. Also see " + url + " for the details."
	rows := renderedRows(t, want+"\n", 40)
	got := viewport.ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	if got != want {
		t.Fatalf("copy = %q\nwant %q", got, want)
	}
}

// TestCopyKeepsCodeIndentFromARealRender pins the margin half against the
// real renderer: the fence's body keeps its relative indentation and the
// document margin does not travel with it.
func TestCopyKeepsCodeIndentFromARealRender(t *testing.T) {
	src := "Before.\n\n```go\nfunc main() {\n\tif true {\n\t\twork()\n\t}\n}\n```\n\nAfter.\n"
	rows := renderedRows(t, src, 60)
	got := viewport.ConversationSelectionText(rows, 0, 0, len(rows)-1, 1<<20)
	for _, wantLine := range []string{"func main() {", "if true {", "work()", "}", "Before.", "After."} {
		if !strings.Contains(got, wantLine) {
			t.Fatalf("copy lost %q:\n%s", wantLine, got)
		}
	}
	// The margin is two cells; the fence body sits one level in from it, so
	// the copy must not start any line flush against a tab-indented body.
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "\t") {
			t.Fatalf("a line lost its code indentation level: %q", line)
		}
	}
	if strings.HasPrefix(got, "  ") {
		t.Fatalf("the document margin travelled with the copy: %q", got)
	}
}
