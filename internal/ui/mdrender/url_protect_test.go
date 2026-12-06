package mdrender

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// plainLines renders src and returns the colour-stripped rows.
func plainLines(t *testing.T, src string, width int) []string {
	t.Helper()
	out := RenderMarkdown(src, width)
	var rows []string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		rows = append(rows, ansi.Strip(l))
	}
	return rows
}

func rowsContaining(rows []string, needle string) int {
	for i, r := range rows {
		if strings.Contains(r, needle) {
			return i
		}
	}
	return -1
}

// TestURLThatFitsIsNotSplitAtHyphens is the 1.5.25 fix: the URL is one
// token, so it moves to the next line whole instead of being cut after
// "with-".
func TestURLThatFitsIsNotSplitAtHyphens(t *testing.T) {
	src := "Please see https://example.com/some-path-with-hyphens and-more for details.\n"
	rows := plainLines(t, src, 60)
	row := rowsContaining(rows, "https://example.com/some-path-with-hyphens")
	if row < 0 {
		t.Fatalf("the URL was split across rows: %q", rows)
	}
	for _, r := range rows {
		if strings.HasPrefix(strings.TrimSpace(r), "hyphens") {
			t.Fatalf("the URL was still cut at a hyphen: %q", rows)
		}
	}
}

// TestURLTextKeepsItsHyphens pins that the placeholder is restored: the
// rendered text must contain real hyphens, not U+2011.
func TestURLTextKeepsItsHyphens(t *testing.T) {
	src := "See https://example.com/some-path-with-hyphens now.\n"
	out := RenderMarkdown(src, 60)
	if strings.Contains(out, nonBreakingHyphen) {
		t.Fatalf("rendered output kept the non-breaking placeholder: %q", ansi.Strip(out))
	}
	if !strings.Contains(ansi.Strip(out), "some-path-with-hyphens") {
		t.Fatalf("hyphens were not restored: %q", ansi.Strip(out))
	}
}

// TestURLTooLongForOneLineStillWraps pins the "when they fit on one line"
// qualifier: a URL wider than the renderable width has to break, and the
// protection must not make it overflow.
func TestURLTooLongForOneLineStillWraps(t *testing.T) {
	src := "See https://example.com/some-path-with-hyphens/and-more-stuff?q=1 now.\n"
	rows := plainLines(t, src, 40)
	if len(rows) < 3 {
		t.Fatalf("a too-long URL stopped wrapping: %q", rows)
	}
	joined := strings.Join(rows, "\n")
	if strings.Contains(joined, nonBreakingHyphen) {
		t.Fatalf("output kept a placeholder: %q", joined)
	}
}

// TestURLLikeTextInCodeIsVerbatim pins that code is untouched: a fenced or
// inline code span keeps the URL exactly as written, hyphens included.
func TestURLLikeTextInCodeIsVerbatim(t *testing.T) {
	src := "Run `curl https://example.com/some-path-with-hyphens` first.\n\n```sh\ncurl https://example.com/a-b-c/d-e-f\n```\n"
	rows := plainLines(t, src, 60)
	joined := strings.Join(rows, "\n")
	if strings.Contains(joined, nonBreakingHyphen) {
		t.Fatalf("code kept a placeholder: %q", joined)
	}
	if !strings.Contains(rows[rowsContaining(rows, "curl https://example.com/a-b-c/d-e-f")], "a-b-c/d-e-f") {
		t.Fatalf("fenced code changed: %q", rows)
	}
}

// TestURLInALinkDestinationIsNotRewritten pins that only visible URLs are
// protected: a "[text](url)" destination is not rendered, so rewriting its
// hyphens could only corrupt the link target.
func TestURLInALinkDestinationIsNotRewritten(t *testing.T) {
	src := "Read [the docs](https://example.com/a-b-c/d-e-f) today.\n"
	got := protectFittingURLHyphens(src, 80)
	if strings.Contains(got, nonBreakingHyphen) {
		t.Fatalf("a link destination was rewritten: %q", got)
	}
}

// TestProtectionRoundTripsThroughThePlaceholder pins the two passes on
// their own, without the renderer in between.
func TestProtectionRoundTripsThroughThePlaceholder(t *testing.T) {
	src := "See https://example.com/some-path-with-hyphens now.\n"
	protected := protectFittingURLHyphens(src, 80)
	if !strings.Contains(protected, nonBreakingHyphen) {
		t.Fatalf("a fitting URL was not protected: %q", protected)
	}
	if restored := unprotectURLHyphens(protected); restored != src {
		t.Fatalf("round trip = %q, want %q", restored, src)
	}
}

// TestURLEndsAtAnAngleBracket pins the autolink shape: the closing ">" of
// "<url>" is not part of the URL and must survive unchanged.
func TestURLEndsAtAnAngleBracket(t *testing.T) {
	src := "See <https://example.com/a-b-c> now.\n"
	got := protectFittingURLHyphens(src, 80)
	if !strings.Contains(got, ">") || !strings.Contains(got, nonBreakingHyphen) {
		t.Fatalf("autolink protection = %q", got)
	}
	if strings.Contains(got, "a"+nonBreakingHyphen+"b"+nonBreakingHyphen+"c"+nonBreakingHyphen) {
		t.Fatalf("the closing bracket was treated as URL text: %q", got)
	}
}
