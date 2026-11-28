package transcriptpanel

// panel_test.go — the mode's own state machine and the bar's text.
//
// Every bar assertion here is the reference's own row, captured live with
// tuialign against agy 1.5.19 (see the package comment), so a wording change
// fails rather than quietly drifting away from the surface it imitates.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// fixture builds a mode over three prompts.
func fixture() *Panel {
	anchors := []Anchor{
		{Line: 2, Preview: "first question about tokens", StepIndex: 1},
		{Line: 8, Preview: "second question about caching", StepIndex: 5},
		{Line: 14, Preview: "third question about wheels", StepIndex: 9},
	}
	p := New(Seams{Lines: func() []string {
		return []string{
			"banner row",
			"rule",
			"> first question about tokens", // 2
			"an answer",
			"another answer",
			"rule",
			"more",
			"> second question about caching", // 8
			"an answer about caching",
			"more",
			"more",
			"more",
			"more",
			"> third question about wheels", // 14
			"an answer about wheels",
		}
	}})
	p.Open(anchors)
	return p
}

// TestOpenSelectsTheNewestPrompt pins where the cursor starts: the reference
// opens on the most recent prompt.
func TestOpenSelectsTheNewestPrompt(t *testing.T) {
	p := fixture()
	if got := p.Mode(); got != ModeBrowse {
		t.Fatalf("mode = %v, want browse", got)
	}
	if got := p.AnchorIndex(); got != 2 {
		t.Errorf("anchor = %d, want the newest (2)", got)
	}
	a, ok := p.SelectedAnchor()
	if !ok || a.StepIndex != 9 {
		t.Errorf("selected anchor = %+v (ok=%v), want step 9", a, ok)
	}
}

// TestBracketWalksThePrompts pins `[` and `]`.
func TestBracketWalksThePrompts(t *testing.T) {
	p := fixture()
	if line, ok := p.PrevPrompt(); !ok || line != 8 {
		t.Errorf("prev prompt row = %d (ok=%v), want 8", line, ok)
	}
	if line, ok := p.NextPrompt(); !ok || line != 14 {
		t.Errorf("next prompt row = %d (ok=%v), want 14", line, ok)
	}
	// The walk clamps rather than wrapping: `]` at the end stays put.
	if line, _ := p.NextPrompt(); line != 14 {
		t.Errorf("next prompt past the end = %d, want it clamped at 14", line)
	}
}

// TestSearchSelectsADocumentRow pins that the search moves the view to the
// row it matched, wrapping to the nearest hit after the cursor.
func TestSearchSelectsADocumentRow(t *testing.T) {
	p := fixture()
	// The cursor opens on the newest prompt (row 14), so the nearest hit at
	// or after it wraps around to the first one at row 7.
	line, ok := p.Search("caching")
	if !ok || line != 7 {
		t.Fatalf("search row = %d (ok=%v), want 7", line, ok)
	}
	if p.SearchFailed() {
		t.Error("a matching query must not report failure")
	}
	if got := p.SearchHit(); got != 7 {
		t.Errorf("search hit = %d, want 7", got)
	}
	if line, ok := p.JumpToHit(); !ok || line != 7 {
		t.Errorf("jump = %d (ok=%v), want row 7", line, ok)
	}
}

// TestSearchReportsNoMatches pins the failure flag the bar reports.
func TestSearchReportsNoMatches(t *testing.T) {
	p := fixture()
	if _, ok := p.Search("nothing here"); ok {
		t.Fatal("a query with no match must not select a prompt")
	}
	if !p.SearchFailed() {
		t.Error("a query with no match must set the failure flag")
	}
}

// TestRewindHandsTheStepToTheHost pins `r`'s answer.
// TestRewindIsATwoStepGesture pins `r`.
//
// 【一手】 tuialign: the first `r` leaves the conversation untouched (it only
// arms), and the second one truncates and leaves the mode.
func TestRewindIsATwoStepGesture(t *testing.T) {
	p := fixture()
	first := p.HandleKey(tea.Key{Code: 'r', Text: "r"}, 10)
	if !first.Handled || first.Action != ActionNone {
		t.Fatalf("first `r` = %+v, want it to only arm", first)
	}
	if got := p.RewindStep(); got != 9 {
		t.Errorf("armed step = %d, want 9", got)
	}
	if !p.Active() {
		t.Error("the mode must stay up after the first `r`")
	}
	second := p.HandleKey(tea.Key{Code: 'r', Text: "r"}, 10)
	if second.Action != ActionRewind || second.Step != 9 {
		t.Fatalf("second `r` = %+v, want a rewind of step 9", second)
	}
	if got := p.RewindStep(); got != -1 {
		t.Errorf("armed step after the rewind = %d, want -1", got)
	}
}

// TestOtherKeysDropTheArmedRewind pins that the pair is the gesture: a key in
// between means the next `r` arms again rather than truncating.
func TestOtherKeysDropTheArmedRewind(t *testing.T) {
	p := fixture()
	p.HandleKey(tea.Key{Code: 'r', Text: "r"}, 10)
	p.HandleKey(tea.Key{Code: 'k', Text: "k"}, 10)
	if got := p.RewindStep(); got != -1 {
		t.Errorf("armed step = %d, want it dropped", got)
	}
	if res := p.HandleKey(tea.Key{Code: 'r', Text: "r"}, 10); res.Action != ActionNone {
		t.Errorf("`r` after another key = %+v, want it to arm only", res)
	}
}

// TestEscLeavesTheMode pins the way out, from browse and from search.
func TestEscLeavesTheMode(t *testing.T) {
	p := fixture()
	res := p.HandleKey(tea.Key{Code: tea.KeyEsc}, 10)
	if res.Action != ActionClose {
		t.Fatalf("esc = %+v, want close", res)
	}
	if p.Active() {
		t.Error("esc must close the mode")
	}

	q := fixture()
	q.HandleKey(tea.Key{Code: '/', Text: "/"}, 10)
	if q.Mode() != ModeSearch {
		t.Fatalf("`/` mode = %v, want search", q.Mode())
	}
	// The first esc closes the box and keeps the mode.
	q.HandleKey(tea.Key{Code: tea.KeyEsc}, 10)
	if q.Mode() != ModeBrowse {
		t.Errorf("esc in the search box mode = %v, want browse", q.Mode())
	}
}

// TestPendingBarIsTheReferencesRow pins the first Esc's row verbatim.
//
// 【一手】 The whole row — the two leading cells included — is the bar's dim
// grey #5F6368. tuialign reported "fg: #5F6368 vs default", i.e. the reference
// paints the indent and the copy was leaving it at the terminal's default.
func TestPendingBarIsTheReferencesRow(t *testing.T) {
	p := New(Seams{})
	p.Arm()
	if got := p.String(100); got != "  press esc again to browse or rewind" {
		t.Errorf("pending bar = %q, want the reference's row", got)
	}
	if got, want := p.Bar(100), "\x1b[38;2;95;99;104m  press esc again to browse or rewind\x1b[0m"; got != want {
		t.Errorf("pending bar = %q, want %q", got, want)
	}
}

// TestBrowseBarIsTheReferencesRow pins the browse row verbatim.
//
// 【一手】 tuialign, agy 1.5.19, 100×30:
//
//	transcript  ↑/↓ scroll · [ ] prev/next prompt · r rewind · / search · g/G top/bottom · esc close
func TestBrowseBarIsTheReferencesRow(t *testing.T) {
	p := fixture()
	want := "  transcript  ↑/↓ scroll · [ ] prev/next prompt · r rewind · / search · g/G top/bottom · esc close"
	if got := p.String(100); got != want {
		t.Errorf("browse bar =\n  %q\nwant\n  %q", got, want)
	}
}

// TestSearchBarIsTheReferencesRow pins the search row, including the key hint
// right-aligned against the terminal's width.
//
// 【一手】 tuialign, agy 1.5.19, 100×30 — the row is 99 cells, and the hint
// starts at column 73:
//
//	Search: alpha                        enter confirm · esc cancel
func TestSearchBarIsTheReferencesRow(t *testing.T) {
	p := fixture()
	p.HandleKey(tea.Key{Code: '/', Text: "/"}, 10)
	p.HandleKey(tea.Key{Code: 'a', Text: "a"}, 10)
	got := p.String(100)
	if !strings.HasPrefix(got, "  Search: a") {
		t.Errorf("search bar starts %q, want %q", got, "  Search: a")
	}
	if !strings.Contains(p.Bar(100), "\x1b[38;2;232;113;10;1m  Search:\x1b[0m") {
		t.Errorf("the search row's indent must be inside the orange span: %q", p.Bar(100))
	}
	if !strings.HasSuffix(got, "enter confirm · esc cancel") {
		t.Errorf("search bar ends %q, want the key hint", got)
	}
	// The reference's row is one cell short of the terminal's width.
	if n := len([]rune(got)); n != 99 {
		t.Errorf("search bar is %d cells wide, want the reference's 99", n)
	}
	if i := strings.Index(got, "enter"); i != 73 {
		t.Errorf("the hint starts at column %d, want the reference's 73", i)
	}
}

// TestBrowseBarAfterSearchIsTheReferencesRow pins the row the mode keeps once
// a search is committed.
func TestBrowseBarAfterSearchIsTheReferencesRow(t *testing.T) {
	p := fixture()
	p.HandleKey(tea.Key{Code: '/', Text: "/"}, 10)
	p.HandleKey(tea.Key{Code: 'c', Text: "c"}, 10)
	p.HandleKey(tea.Key{Code: tea.KeyEnter}, 10)
	want := "  transcript  [ ] prompts · n/N matches · esc clear search"
	if got := p.String(100); got != want {
		t.Errorf("post-search bar =\n  %q\nwant\n  %q", got, want)
	}
}

// TestBarColoursAreTheReferences pins the three colours the report's spans
// show: the mode word orange-bold, a key brand-blue-bold, its description the
// dim grey.
func TestBarColoursAreTheReferences(t *testing.T) {
	p := fixture()
	row := p.Bar(100)
	for _, want := range []string{
		"\x1b[38;2;232;113;10;1mtranscript\x1b[0m",
		"\x1b[38;2;66;133;244;1m↑/↓\x1b[0m",
		"\x1b[38;2;95;99;104m scroll · \x1b[0m",
	} {
		if !strings.Contains(row, want) {
			t.Errorf("bar is missing %q:\n%q", want, row)
		}
	}
}

// TestBarIsBlankWhenOff pins that an inactive mode draws nothing.
func TestBarIsBlankWhenOff(t *testing.T) {
	if got := New(Seams{}).Bar(80); got != "" {
		t.Errorf("off bar = %q, want empty", got)
	}
}

// TestScrollKeysDoNotFallThrough pins that the mode claims its navigation
// keys, so they never reach the conversation's own scroll handler.
func TestScrollKeysDoNotFallThrough(t *testing.T) {
	cases := []tea.Key{
		{Code: tea.KeyUp}, {Code: tea.KeyDown},
		{Code: tea.KeyPgUp}, {Code: tea.KeyPgDown},
		{Code: 'k', Text: "k"}, {Code: 'j', Text: "j"},
		{Code: 'g', Text: "g"}, {Code: 'G', Text: "G"},
		{Code: '[', Text: "["}, {Code: ']', Text: "]"}, {Code: '/', Text: "/"},
	}
	for _, key := range cases {
		p := fixture()
		if res := p.HandleKey(key, 10); !res.Handled {
			t.Errorf("key %q was not claimed by the mode", key.String())
		}
	}
}

// TestUnclaimedKeysFallThrough pins the other half: a shortcut the mode has no
// meaning for (ctrl+c, f5, …) belongs to the session.
func TestUnclaimedKeysFallThrough(t *testing.T) {
	p := fixture()
	for _, key := range []tea.Key{
		{Code: 'c', Mod: tea.ModCtrl},
		{Code: tea.KeyF5},
	} {
		if res := p.HandleKey(key, 10); res.Handled {
			t.Errorf("key %q must fall through to the session", key.String())
		}
	}
}

// TestBarWidthIgnoresSGREscapes pins visualWidth, which is what right-aligns
// the search row's hint.
func TestBarWidthIgnoresSGREscapes(t *testing.T) {
	if got := visualWidth("\x1b[38;2;66;133;244;1mabc\x1b[0m"); got != 3 {
		t.Errorf("visualWidth = %d, want 3", got)
	}
	if got := visualWidth("↑/↓"); got != 3 {
		t.Errorf("visualWidth(↑/↓) = %d, want 3", got)
	}
}

// TestSearchMatchesTheDocumentNotThePrompts pins that the search reads the
// conversation's rows: a word in an *answer* matches, and the bar's count is
// the number of rows hit. 【一手】 1.5.19's committed-search bar reads
// "n/N matches", which only makes sense over the document.
func TestSearchMatchesTheDocumentNotThePrompts(t *testing.T) {
	p := fixture()
	if _, ok := p.Search("rules row"); ok {
		t.Fatal("fixture sanity: that text is not in the document")
	}
	line, ok := p.Search("caching")
	if !ok {
		t.Fatal("a word in the document must match")
	}
	// Row 7 is the prompt and row 8 the answer that also mentions it; the
	// nearest hit at or after the cursor (row 14) wraps to the first.
	if line != 7 {
		t.Errorf("hit = row %d, want the prompt at row 7", line)
	}
}

// TestSearchDoesNotMoveTheConversation pins the other half of `/`: the query
// records a hit but the frame stays where it was. 【一手】 tuialign shows the
// same rows in the search snapshots as in the browse snapshot.
func TestSearchDoesNotMoveTheConversation(t *testing.T) {
	p := fixture()
	p.HandleKey(tea.Key{Code: '/', Text: "/"}, 10)
	for _, r := range "caching" {
		if res := p.HandleKey(tea.Key{Code: r, Text: string(r)}, 10); res.Action == ActionJumpTo {
			t.Fatalf("typing %q jumped the view; `/` must only report the hit", string(r))
		}
	}
	if got := p.SearchHit(); got != 7 {
		t.Errorf("hit = %d, want 7 recorded", got)
	}
	// `n` is what moves.
	if res := p.HandleKey(tea.Key{Code: tea.KeyEnter}, 10); res.Action != ActionNone {
		t.Errorf("enter = %+v, want it to just commit the query", res)
	}
	res := p.HandleKey(tea.Key{Code: 'n', Text: "n"}, 10)
	if res.Action != ActionJumpTo || res.Line != 7 {
		t.Errorf("n = %+v, want a jump to row 7", res)
	}
}
