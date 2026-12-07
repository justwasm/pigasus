package debugpanel

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/core/wirehistory"
	"github.com/justwasm/pigasus/internal/ui/tuilib"
)

// wireHistoryFixture retains two actual model-call snapshots for UI tests.
func wireHistoryFixture(width int) WireHistoryState {
	store := wirehistory.New()
	input := wirehistory.Input{
		Model: "gemini-test", System: "stable system", Tools: []string{"[tool schema]"},
		Messages: [][2]string{{"user", "hello"}, {"model", "hi there"}},
	}
	store.Record("fixture", input)
	input.Messages = append(input.Messages, [2]string{"user", "second ask"})
	store.Record("fixture", input)
	calls, _, available := store.Calls("fixture")
	return WireHistoryState{Calls: calls, ToolCalls: 7, Available: available, Width: width}
}

// wireHistoryPanel builds a live seam over replaceable history facts.
func wireHistoryPanel(width, height int, state *WireHistoryState) *Panel {
	return New(Seams{
		WireHistory: func() ([]wirehistory.Call, int, bool) {
			return state.Calls, state.ToolCalls, state.Available
		},
		Width:  func() int { return width },
		Height: func() int { return height },
	})
}

// TestWireHistoryFrameShowsMeasuredCallsAndCaveats checks comparisons after a real fold action.
func TestWireHistoryFrameShowsMeasuredCallsAndCaveats(t *testing.T) {
	state := wireHistoryFixture(120)
	p := wireHistoryPanel(120, 24, &state)
	p.SetView(ViewWireHistory)
	got := strings.Join(plain(p.Lines()), "\n")
	for _, want := range []string{
		"Wire history", "2 retained calls", "7 tool-enabled calls total",
		"Call counts are not user turns", "no-tools does not imply compaction",
		"Prefix comparison is a cache heuristic", "Call #1", "conversation", "Call #2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered history is missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, wireHistoryCacheNote) {
		t.Errorf("the view is missing its exact cache caveat %q:\n%s", wireHistoryCacheNote, got)
	}
	// Comparisons are nested under the later call, so open that call before
	// checking the rendered comparison rather than expecting a closed outline
	// to show children.
	p.HandleKey(tea.Key{Code: tea.KeyDown})
	p.HandleKey(tea.Key{Code: tea.KeyEnter})
	got = strings.Join(plain(p.Lines()), "\n")
	for _, want := range []string{"append-only +1 messages", "candidate prefix: 2 messages"} {
		if !strings.Contains(got, want) {
			t.Errorf("expanded call comparison is missing %q:\n%s", want, got)
		}
	}
}

// TestWireHistoryReaderShowsRetainedBodyBeyondPreview checks rendered Unicode and copy fidelity.
func TestWireHistoryReaderShowsRetainedBodyBeyondPreview(t *testing.T) {
	const width, height = 48, 24
	text := strings.Repeat("α🙂 retained content ", 3) + "\nRETAINED_TAIL_終🙂"
	state := WireHistoryState{
		Available: true, Width: width,
		Calls: []wirehistory.Call{{
			Index: 4, Model: "gemini-test", Kind: wirehistory.KindNoTools,
			Messages: []wirehistory.Message{{Role: "user", Bytes: len(text), Text: text}},
		}},
	}
	p := wireHistoryPanel(width, height, &state)
	var copied string
	p.seams.Copy = func(text string) tea.Cmd { copied = text; return nil }
	p.SetView(ViewWireHistory)
	p.Lines()
	p.HandleKey(tea.Key{Code: tea.KeyEnter})
	// The first child is system, then tools, then the only retained message.
	for i := 0; i < 3; i++ {
		p.HandleKey(tea.Key{Code: tea.KeyDown})
	}
	p.HandleKey(tea.Key{Code: tea.KeyEnter})
	preview := assertWireHistoryFrame(t, p, width, height)
	if !strings.Contains(preview, "α🙂") || strings.Contains(preview, "RETAINED_TAIL") {
		t.Fatalf("inline preview is not shortened Unicode text:\n%s", preview)
	}
	if handled, _ := p.HandleKey(tea.Key{Code: 'v', Text: "v"}); !handled || !p.ReaderOpen() {
		t.Fatal("v did not open the retained message reader")
	}
	got := assertWireHistoryFrame(t, p, width, height)
	if !strings.Contains(got, "RETAINED_TAIL_終🙂") || !strings.Contains(got, "α🙂") {
		t.Errorf("the Unicode body or its retained tail is missing:\n%s", got)
	}
	p.HandleKey(tea.Key{Code: 'y', Text: "y"})
	if want := "#1 user:\n" + text; copied != want {
		t.Errorf("reader copied %q, want full retained body %q", copied, want)
	}
}

// TestWireHistoryRetainedBodyMarksTruncation inspects both the outline and reader frame.
func TestWireHistoryRetainedBodyMarksTruncation(t *testing.T) {
	state := WireHistoryState{
		Available: true,
		Calls: []wirehistory.Call{{
			Index: 2, Model: "test", Kind: wirehistory.KindNoTools, Truncated: true,
			Messages: []wirehistory.Message{{
				Role: "user", Bytes: 100, Text: "bounded prefix", Truncated: true,
			}},
		}},
	}
	p := wireHistoryPanel(160, 24, &state)
	p.SetView(ViewWireHistory)
	p.Lines()
	p.HandleKey(tea.Key{Code: tea.KeyEnter})
	outline := assertWireHistoryFrame(t, p, 160, 24)
	for _, want := range []string{"message list truncated", "body truncated"} {
		if !strings.Contains(outline, want) {
			t.Errorf("outline does not expose %q:\n%s", want, outline)
		}
	}
	for i := 0; i < 3; i++ {
		p.HandleKey(tea.Key{Code: tea.KeyDown})
	}
	p.HandleKey(tea.Key{Code: 'v', Text: "v"})
	frame := assertWireHistoryFrame(t, p, 160, 24)
	for _, want := range []string{"message list truncated", "body truncated", "unavailable tails cannot be read or copied", "bounded prefix"} {
		if !strings.Contains(frame, want) {
			t.Errorf("reader does not disclose %q:\n%s", want, frame)
		}
	}
}

// TestWireHistoryFrameFitsNarrowWidths checks closed, expanded and reader frames.
func TestWireHistoryFrameFitsNarrowWidths(t *testing.T) {
	for _, width := range []int{12, 24, 32, 40, 60, 80} {
		for _, height := range []int{8, 14, 24} {
			state := wireHistoryFixture(width)
			state.Calls[0].Messages[0].Text = strings.Repeat("界🙂é", 30)
			p := wireHistoryPanel(width, height, &state)
			p.SetView(ViewWireHistory)
			assertWireHistoryFrame(t, p, width, height)
			p.HandleKey(tea.Key{Code: 'o', Text: "o"})
			assertWireHistoryFrame(t, p, width, height)
			p.HandleKey(tea.Key{Code: 'v', Text: "v"})
			assertWireHistoryFrame(t, p, width, height)
		}
	}
}

// assertWireHistoryFrame checks terminal cells and returns the actually rendered plain text.
func assertWireHistoryFrame(t *testing.T, p *Panel, width, height int) string {
	t.Helper()
	lines := p.Lines()
	if len(lines) != height {
		t.Errorf("at %dx%d frame has %d rows", width, height, len(lines))
	}
	for i, row := range lines {
		if !utf8.ValidString(row) {
			t.Errorf("at %dx%d row %d is invalid UTF-8: %q", width, height, i, row)
		}
		if got := ansi.StringWidth(row); got > width {
			t.Errorf("at %dx%d row %d uses %d cells: %q", width, height, i, got, ansi.Strip(row))
		}
	}
	return strings.Join(plain(lines), "\n")
}

// TestWireHistoryPromptAndWireAliasesAreSeparate preserves the legacy Prompt route.
func TestWireHistoryPromptAndWireAliasesAreSeparate(t *testing.T) {
	for word, want := range map[string]View{
		"wire": ViewWireHistory, "prompt": ViewWire, "payload": ViewWire, "next": ViewWire,
	} {
		if got, ok := ViewByName(word); !ok || got != want {
			t.Errorf("ViewByName(%q) = (%v, %v), want (%v, true)", word, got, ok, want)
		}
	}
	if ViewCount() != 7 || View(ViewCount()-1).Name() != "Wire" {
		t.Errorf("wire history is not the seventh Wire tab: count=%d last=%q", ViewCount(), View(ViewCount()-1).Name())
	}
}

// TestWireHistoryRefreshesFromLiveSeam observes background additions without a keypress.
func TestWireHistoryRefreshesFromLiveSeam(t *testing.T) {
	state := wireHistoryFixture(100)
	state.Calls = state.Calls[:1]
	p := wireHistoryPanel(100, 24, &state)
	p.SetView(ViewWireHistory)
	if got := strings.Join(plain(p.Lines()), "\n"); !strings.Contains(got, "Call #1") || strings.Contains(got, "Call #2") {
		t.Fatalf("initial rendered history does not match its one-call state:\n%s", got)
	}

	state.Calls = append(state.Calls, wireHistoryFixture(100).Calls[1])
	got := strings.Join(plain(p.Lines()), "\n")
	if !strings.Contains(got, "Call #2") {
		t.Errorf("render did not pick up the new retained call:\n%s", got)
	}
}

// TestWireHistoryMouseAndSeventhKeyRoute checks actual active styles, press/release and tab hits.
func TestWireHistoryMouseAndSeventhKeyRoute(t *testing.T) {
	state := wireHistoryFixture(120)
	p := wireHistoryPanel(120, 24, &state)
	p.Lines()
	p.HandleKey(tea.Key{Code: '7', Text: "7"})
	frame := strings.Join(p.Lines(), "\n")
	if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Wire") || !strings.Contains(ansi.Strip(frame), "▸ Call #1") {
		t.Fatalf("key 7 did not paint the active Wire history outline:\n%s", frame)
	}
	row := -1
	for i, line := range plain(p.Lines()) {
		if strings.Contains(line, "▸ Call #1") {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatal("the first folded call was not rendered")
	}
	if handled, _ := p.Click(row, 8); !handled {
		t.Fatal("mouse press on a rendered call was not handled")
	}
	if got := assertWireHistoryFrame(t, p, 120, 24); !strings.Contains(got, "▸ Call #1") || strings.Contains(got, "system ·") {
		t.Fatalf("mouse press folded the call before release:\n%s", got)
	}
	if handled, _ := p.Act(); !handled {
		t.Fatal("mouse release on a call was not handled")
	}
	if got := assertWireHistoryFrame(t, p, 120, 24); !strings.Contains(got, "▾ Call #1") || !strings.Contains(got, "system ·") {
		t.Fatalf("mouse release did not paint the expanded call:\n%s", got)
	}
	for _, view := range []View{ViewWire, ViewWireHistory} {
		found := false
		for _, span := range p.barSpans {
			if span.Index != int(view) {
				continue
			}
			found = true
			if handled, _ := p.Click(0, span.Start); !handled {
				t.Fatalf("click on %s tab was not handled", view.Name())
			}
			break
		}
		if !found {
			t.Fatalf("%s tab has no painted click span", view.Name())
		}
		if got := strings.Join(p.Lines(), "\n"); !strings.Contains(got, tuilib.TabBarActiveOpen+view.Name()) {
			t.Errorf("click on %s did not paint its active tab:\n%s", view.Name(), got)
		}
	}
}

// TestWireHistoryReaderSurvivesRefresh keeps its opened body when retained calls advance.
func TestWireHistoryReaderSurvivesRefresh(t *testing.T) {
	state := wireHistoryFixture(120)
	next := state.Calls[1]
	state.Calls = state.Calls[:1]
	p := wireHistoryPanel(120, 40, &state)
	p.SetView(ViewWireHistory)
	p.Lines()
	p.HandleKey(tea.Key{Code: 'v', Text: "v"})
	before := assertWireHistoryFrame(t, p, 120, 40)
	if !strings.Contains(before, "Call #1") || !strings.Contains(before, "stable system") {
		t.Fatalf("call reader is missing the opened call and its body:\n%s", before)
	}

	// Simulate retention eviction during reading, including the host registry's
	// RowCount read. The reader must not jump to a newer call with another ID.
	state.Calls = []wirehistory.Call{next}
	p.Invalidate()
	p.RowCount()
	if after := assertWireHistoryFrame(t, p, 120, 40); after != before {
		t.Errorf("history refresh replaced the open reader:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	p.HandleKey(tea.Key{Code: tea.KeyEsc})
	list := assertWireHistoryFrame(t, p, 120, 40)
	if strings.Contains(list, "Call #1") || !strings.Contains(list, "Call #2") {
		t.Fatalf("return from reader did not show the refreshed retained window:\n%s", list)
	}
	p.HandleKey(tea.Key{Code: 'v', Text: "v"})
	if got := assertWireHistoryFrame(t, p, 120, 40); !strings.Contains(got, "Call #2") || !strings.Contains(got, "second ask") {
		t.Errorf("reader did not open the new retained call:\n%s", got)
	}
}
