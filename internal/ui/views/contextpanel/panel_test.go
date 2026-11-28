package contextpanel

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/core/compaction"
)

// sgrPattern matches every ANSI SGR escape sequence.
var sgrPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// stripSGR removes the SGR escape sequences so a row can be compared as
// plain text.
func stripSGR(s string) string {
	return sgrPattern.ReplaceAllString(s, "")
}

// plainLines strips the SGR sequences off every row.
func plainLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = stripSGR(l)
	}
	return out
}

// containsLine reports whether the exact row is present.
func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}

// TestLinesEmptyLayout — the cycle-190 layout: the title row, the
// 44-cell grid with the model's descriptor, the percentage row, the
// "awaiting generation" placeholder, the three zeroed categories, the
// free-space row and the shared tail.
func TestLinesEmptyLayout(t *testing.T) {
	plain := plainLines(Lines(State{
		Mode:  ModeEmpty,
		Model: "Gemini 3.8 Flash (High)",
	}))
	if len(plain) != 19 {
		t.Fatalf("line count = %d, want 19\nplain:\n%s", len(plain), strings.Join(plain, "\n"))
	}
	if plain[0] != "└ Context Usage" {
		t.Errorf("row 0 = %q, want the title", plain[0])
	}
	if !strings.Contains(plain[1], "□ □ □ □ □") {
		t.Errorf("row 1 should have grid cells, got %q", plain[1])
	}
	if !strings.Contains(plain[1], "Gemini 3.8 Flash (High) · 0/1.0M tokens") {
		t.Errorf("row 1 should have the model descriptor, got %q", plain[1])
	}
	if !strings.Contains(plain[2], "(0.0%)") {
		t.Errorf("row 2 should show (0.0%%), got %q", plain[2])
	}
	if !strings.Contains(plain[3], "Auto-compact at server default") {
		t.Errorf("row 3 should show auto-compact server default, got %q", plain[3])
	}
	if !strings.Contains(plain[4], "AGY_CLI_AUTO_COMPACT_OVERRIDE") {
		t.Errorf("row 4 should show override hint, got %q", plain[4])
	}
	if !strings.Contains(plain[5], "awaiting generation") {
		t.Errorf("row 5 should say 'awaiting generation', got %q", plain[5])
	}
	if !strings.Contains(plain[6], "User messages: 0 tokens (0.0%)") {
		t.Errorf("row 6 = %q, want the zeroed user row", plain[6])
	}
	if !strings.Contains(plain[7], "Agent responses: 0 tokens (0.0%)") {
		t.Errorf("row 7 = %q, want the zeroed agent row", plain[7])
	}
	if !strings.Contains(plain[8], "Tool calls: 0 tokens (0.0%)") {
		t.Errorf("row 8 = %q, want the zeroed tool row", plain[8])
	}
	if !strings.Contains(plain[9], "1.0M (100.0%)") {
		t.Errorf("row 9 = %q, want the free-space row", plain[9])
	}
}

// TestLinesStreamingLayout — the in-flight layout (cycle 289): the
// "awaiting generation" placeholder and the user/agent/tool rows, but
// not the completed-turn categories.
func TestLinesStreamingLayout(t *testing.T) {
	plain := plainLines(Lines(State{
		Mode:  ModeStreaming,
		Model: "Gemini 3.8 Flash (High)",
		User:  6,
		Agent: 29,
	}))
	if len(plain) != 19 {
		t.Fatalf("line count = %d, want 19\nplain:\n%s", len(plain), strings.Join(plain, "\n"))
	}
	if !strings.Contains(plain[3], "Auto-compact at server default") {
		t.Errorf("row 3 = %q, want auto-compact row", plain[3])
	}
	if !strings.Contains(plain[5], "awaiting generation") {
		t.Errorf("row 5 = %q, want the awaiting-generation row", plain[5])
	}
	if strings.Contains(strings.Join(plain, "\n"), "Token usage by category") {
		t.Error("the in-flight layout rendered the completed-turn categories")
	}
	if !strings.Contains(plain[6], "User messages: 6 tokens (0.0%)") {
		t.Errorf("row 6 = %q, want the user row", plain[6])
	}
	if !strings.Contains(plain[7], "Agent responses: 29 tokens (0.0%)") {
		t.Errorf("row 7 = %q, want the agent row", plain[7])
	}
	if !strings.Contains(plain[8], "Tool calls: 0 tokens (0.0%)") {
		t.Errorf("row 8 = %q, want the tool row", plain[8])
	}
	if !strings.Contains(plain[9], "Free space: 1.0M (100.0%)") {
		t.Errorf("row 9 = %q, want the free-space row", plain[9])
	}
}

// TestLinesLiveLayout — the completed-turn layout (cycle 224): every
// category the reference's documentation names, in its order, the
// "Token usage by category" preamble and the free-space row.
func TestLinesLiveLayout(t *testing.T) {
	plain := plainLines(Lines(State{
		Mode:           ModeLive,
		Model:          "Gemini 3.8 Flash (High)",
		User:           1000,
		Agent:          475,
		Tool:           168,
		SystemPrompt:   100,
		SystemTools:    50,
		SystemOverhead: 40,
		Rules:          30,
		Skills:         20,
		Subagents:      10,
		Workflows:      5,
		Plugins:        4,
		MCPTools:       3,
		SystemMessages: 2,
	}))
	if len(plain) != 30 {
		t.Fatalf("line count = %d, want 30\nplain:\n%s", len(plain), strings.Join(plain, "\n"))
	}
	if !strings.Contains(plain[1], "Gemini 3.8 Flash (High) · 1.9k/1.0M tokens") {
		t.Errorf("row 1 = %q, want the used/1.0M descriptor", plain[1])
	}
	if !strings.Contains(plain[2], "(0.2%)") {
		t.Errorf("row 2 = %q, want the used percentage", plain[2])
	}
	if !strings.Contains(plain[3], "Auto-compact at server default") {
		t.Errorf("row 3 = %q, want auto-compact row", plain[3])
	}
	if !strings.Contains(plain[5], "Token usage by category") {
		t.Errorf("row 5 = %q, want the category preamble", plain[5])
	}
	want := []string{
		"◉ User messages: 1.0k tokens (0.1%)",
		"◉ Agent responses: 475 tokens (0.0%)",
		"◉ Tool calls: 168 tokens (0.0%)",
		"⛁ System prompt: 100 tokens (0.0%)",
		"⛁ System tools: 50 tokens (0.0%)",
		"⛁ System overhead: 40 tokens (0.0%)",
		"⛁ Rules: 30 tokens (0.0%)",
		"⛁ Skills: 20 tokens (0.0%)",
		"⛁ Subagents: 10 tokens (0.0%)",
		"⛁ Workflows: 5 tokens (0.0%)",
		"⛁ Plugins: 4 tokens (0.0%)",
		"⛁ MCP tools: 3 tokens (0.0%)",
		"◉ System messages: 2 tokens (0.0%)",
		"□ Free space: 1.0M (99.8%)",
	}
	for i, w := range want {
		if !strings.Contains(plain[6+i], w) {
			t.Errorf("row %d = %q, want %q", 6+i, plain[6+i], w)
		}
	}
}

func TestLinesAutoCompactThresholdAndOverride(t *testing.T) {
	plainDefault := plainLines(Lines(State{
		Mode:              ModeEmpty,
		Model:             "Gemini 3.8 Flash (High)",
		AutoCompactTokens: 256_000,
	}))
	if !strings.Contains(plainDefault[3], "Auto-compact at 256.0k tokens") {
		t.Errorf("row 3 = %q, want Auto-compact at 256.0k tokens", plainDefault[3])
	}
	if strings.Contains(strings.Join(plainDefault, "\n"), "overridden by") {
		t.Errorf("unexpected override note in non-overridden state")
	}

	plainOverride := plainLines(Lines(State{
		Mode:                    ModeEmpty,
		Model:                   "Gemini 3.8 Flash (High)",
		AutoCompactTokens:       800_000,
		AutoCompactOverrideSpec: "800K",
	}))
	if !strings.Contains(plainOverride[3], "Auto-compact at 800.0k tokens (overridden by AGY_CLI_AUTO_COMPACT_OVERRIDE=800K)") {
		t.Errorf("row 3 = %q, want overridden auto-compact row", plainOverride[3])
	}
}

// TestLinesLiveLayoutHidesZeroCategories — a category that consumes no
// tokens is not a row: the reference's documentation says the remaining
// rows appear only when that category is consuming tokens.
func TestLinesLiveLayoutHidesZeroCategories(t *testing.T) {
	plain := plainLines(Lines(State{
		Mode:         ModeLive,
		Model:        "Gemini 3.8 Flash (High)",
		User:         1000,
		Agent:        475,
		Tool:         168,
		SystemPrompt: 100,
		SystemTools:  50,
	}))
	joined := strings.Join(plain, "\n")
	for _, gone := range []string{"Skills:", "Subagents:", "Workflows:", "Plugins:", "MCP tools:", "System messages:", "System overhead:", "Rules:"} {
		if strings.Contains(joined, gone) {
			t.Errorf("the live layout rendered the empty category %q", gone)
		}
	}
	for _, kept := range []string{"User messages:", "Agent responses:", "Tool calls:", "System prompt:", "System tools:", "Free space:"} {
		if !strings.Contains(joined, kept) {
			t.Errorf("the live layout dropped the row %q", kept)
		}
	}
}

// TestLinesCheckpointBufferRow — the checkpoint buffer is tracked
// outside the grid: its row sits below the grid's rows and above the
// shared tail, and it carries no percentage.
func TestLinesCheckpointBufferRow(t *testing.T) {
	plain := plainLines(Lines(State{
		Mode:             ModeLive,
		Model:            "Gemini 3.8 Flash (High)",
		User:             1000,
		Agent:            475,
		Tool:             168,
		SystemPrompt:     100,
		SystemTools:      50,
		Skills:           20,
		Subagents:        10,
		CheckpointBuffer: 1234,
	}))
	want := "⊠ Checkpoint buffer: 1.2k tokens (not counted in usage)"
	idx := -1
	for i, l := range plain {
		if strings.Contains(l, "Checkpoint buffer") {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("the panel rendered no checkpoint row:\n%s", strings.Join(plain, "\n"))
	}
	if !strings.Contains(plain[idx], want) {
		t.Errorf("row %d = %q, want %q", idx, plain[idx], want)
	}
	// The row is below the grid and above the tail.
	if !strings.Contains(plain[idx-1], "Free space:") {
		t.Errorf("row %d = %q, want the free-space row above the checkpoint row", idx-1, plain[idx-1])
	}
	// The estimate note closes the descriptor block, so it follows the
	// checkpoint row and precedes the blank line that opens the tail.
	rest := plain[idx+1:]
	for len(rest) > 0 && strings.Contains(rest[0], "Estimated ·") {
		rest = rest[1:]
	}
	if len(rest) < 2 || rest[0] != "" || !strings.Contains(rest[1], "System files · auto-loaded") {
		t.Errorf("tail after the checkpoint row = %q, want a blank line then the system files",
			rest)
	}
}

// TestLinesTail — the shared bottom of every layout: the auto-loaded
// system files, the Related rows and the scroll legend.
func TestLinesTail(t *testing.T) {
	tail := plainLines(TailLines())
	want := []string{
		"",
		"System files · auto-loaded",
		" └ ~/.gemini/GEMINI.md",
		" └ ~/.gemini/skills/",
		" └ ~/.gemini/antigravity/skills/",
		" └ .agents/agents/",
		"",
		"Related: /artifact · /skill · /rewind",
	}
	if len(tail) != len(want)+1 {
		t.Fatalf("tail length = %d, want %d (the rows plus the legend)", len(tail), len(want)+1)
	}
	for i, w := range want {
		if tail[i] != w {
			t.Errorf("tail row %d = %q, want %q", i, tail[i], w)
		}
	}
	if !strings.Contains(tail[len(tail)-1], "↑/↓ Scroll") {
		t.Errorf("legend = %q, want the scroll hint", tail[len(tail)-1])
	}
}

// TestLinesNondescriptorRowsUnchanged — the rows that do not carry
// token counts (title, system-files block, Related line, legend) are
// identical between the empty and the completed-turn layouts.
func TestLinesNondescriptorRowsUnchanged(t *testing.T) {
	ep := plainLines(Lines(State{Mode: ModeEmpty, Model: "Gemini 3.8 Flash (High)"}))
	lp := plainLines(Lines(State{Mode: ModeLive, Model: "Gemini 3.8 Flash (High)"}))
	for _, want := range []string{
		"System files · auto-loaded",
		" └ ~/.gemini/GEMINI.md",
		" └ ~/.gemini/skills/",
		" └ ~/.gemini/antigravity/skills/",
		" └ .agents/agents/",
		"Related: /artifact · /skill · /rewind",
	} {
		if !containsLine(ep, want) || !containsLine(lp, want) {
			t.Errorf("row %q missing from one layout (empty=%v live=%v)",
				want, containsLine(ep, want), containsLine(lp, want))
		}
	}
	if ep[0] != lp[0] || ep[len(ep)-1] != lp[len(lp)-1] {
		t.Errorf("title/legend differ: empty=%q/%q live=%q/%q",
			ep[0], ep[len(ep)-1], lp[0], lp[len(lp)-1])
	}
}

// TestLinesPercentagePadding — cycle 190 records that the (0.0%) row
// uses a 6-space pad (one column further right than the other rows).
// Cycle 224 preserves that quirk on the completed-turn layout too:
// counting the spaces between the rightmost `□` and the leading `(` of
// the percentage row must be exactly 6 (the descriptor rows keep their
// 5-space pad).
func TestLinesPercentagePadding(t *testing.T) {
	for _, mode := range []Mode{ModeStreaming, ModeLive} {
		plain := plainLines(Lines(State{Mode: mode, Model: "M"}))
		padSpaces := spacesBetweenLastCellAndParen(plain[2])
		if padSpaces != 6 {
			t.Errorf("mode %v: row 2 padding = %d, want 6: %q", mode, padSpaces, plain[2])
		}
	}
}

// TestEstimateNoteNamesTheDivisor — the completed-turn layout says what
// its rows are worth.
//
// Every row the ModeLive layout prints divides a byte count by a flat
// divisor; none of them is a provider report. The descriptor block's
// header is the reference's own "Token usage by category", which claims no
// accuracy, and the streaming/empty layouts already say "Estimated usage
// (awaiting generation)" — so before this note existed the completed turn
// was the only layout that showed arithmetic without saying so.
func TestEstimateNoteNamesTheDivisor(t *testing.T) {
	plain := plainLines(Lines(State{
		Mode:         ModeLive,
		Model:        "Gemini 3.8 Flash (High)",
		User:         1000,
		Agent:        475,
		SystemPrompt: 100,
	}))
	note := -1
	for i, l := range plain {
		if strings.Contains(l, "Estimated ·") {
			note = i
			break
		}
	}
	if note < 0 {
		t.Fatalf("the completed-turn layout rendered no estimate note:\n%s", strings.Join(plain, "\n"))
	}
	if !strings.Contains(plain[note], fmt.Sprintf("%d bytes/token", compaction.BytesPerToken)) {
		t.Errorf("note = %q, want it to name the %d bytes/token divisor",
			plain[note], compaction.BytesPerToken)
	}
	// It qualifies the usage total, so it must carry no token count of its
	// own — a number here would be one more invented figure.
	if strings.Contains(plain[note], " tokens") {
		t.Errorf("note = %q, want no token count of its own", plain[note])
	}
	// It belongs to the descriptor block: after Free space, before the tail.
	freeIdx := -1
	for i, l := range plain {
		if strings.Contains(l, "Free space:") {
			freeIdx = i
			break
		}
	}
	if freeIdx < 0 || note != freeIdx+1 {
		t.Errorf("note at row %d, want it directly below the free-space row %d", note, freeIdx)
	}
	// The two other layouts already announce their estimates; the note is
	// specific to the completed turn.
	for _, mode := range []Mode{ModeEmpty, ModeStreaming} {
		for _, l := range plainLines(Lines(State{Mode: mode, Model: "M"})) {
			if strings.Contains(l, "Estimated ·") {
				t.Errorf("mode %v rendered the completed-turn estimate note: %q", mode, l)
			}
		}
	}
}

// TestEstimateNoteDoesNotMoveTheGrid — the note is a plain line, not a
// category.
//
// A Category becomes a grid row, and GridRowFilled paints from
// `fill[i*cols]`, so adding one as a row would slide every usage cell down
// a row. This pins that the grid`s fill sequence is unchanged by the note.
func TestEstimateNoteDoesNotMoveTheGrid(t *testing.T) {
	st := State{
		Mode:  ModeLive,
		Model: "M",
		User:  400_000,
		Agent: 200_000,
		Tool:  100_000,
	}
	withNote := plainLines(Lines(st))

	// Every line but the note must be exactly what the layout produced
	// before the note existed. Dropping the one line that names the divisor
	// reconstructs that baseline without a toggle flag.
	withoutNote := make([]string, 0, len(withNote))
	note := -1
	for i, l := range withNote {
		if strings.Contains(l, "Estimated ·") {
			note = i
			continue
		}
		withoutNote = append(withoutNote, l)
	}
	if note < 0 {
		t.Fatal("no estimate note")
	}

	// The grid is the descriptor block, and each usage row carries a fill
	// painted from `fill[i*cols]`. Appending the note *inside* the row
	// slice enlarges totalDots; ProportionalFill then redistributes every
	// cell and each usage row shifts. The golden snapshot caught that, so
	// this compares the painted grid against the note-free baseline cell by
	// cell — a note that rejoins the block changes a cell and fails here.
	// Build the block the layout produced before the note existed, from the
	// same primitives and with totalDots computed over the usage rows only.
	// This is an independent oracle: if the note rejoins the row slice, the
	// real totalDots grows, ProportionalFill redistributes, and the painted
	// rows stop matching this reconstruction.
	ctxMax := st.ContextMax
	if ctxMax <= 0 {
		ctxMax = MaxContextTokens
	}
	cols := ColsFor(st.Width)
	cats := st.breakdown().Categories()
	total := 0
	for _, c := range cats {
		total += c.Tokens
	}
	used, free := ClampedUsage(ctxMax, total)
	oldRows := insertAutoCompactRows(
		LiveRowsWithPreambleAndCheckpoint(st.Model, used, free, ctxMax, cats, "Token usage by category", st.CheckpointBuffer),
		st.AutoCompactTokens,
		st.AutoCompactOverrideSpec,
	)
	oldFill := ProportionalFill(cats, ctxMax, len(oldRows)*cols)
	if len(oldFill) == 0 {
		oldFill = LiveFill(cats)
	}
	want := plainLines(RenderGridLines(oldRows, oldFill, cols))

	got := plainLines(st.gridLines())
	// got is want plus the note line.
	if len(got) != len(want)+1 {
		t.Fatalf("grid lines = %d, want %d usage rows plus the note", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("usage row %d changed when the note was added:\n  expected: %q\n  got:      %q",
				i, want[i], got[i])
		}
	}

	freeRow := -1
	for i, l := range withNote {
		if strings.Contains(l, "Free space:") {
			freeRow = i
		}
	}
	if note != freeRow+1 {
		t.Errorf("note at %d, free space at %d: the note must sit on the line below the grid", note, freeRow)
	}
}

// spacesBetweenLastCellAndParen returns the number of spaces between
// the rightmost `□` in `row` and the leading `(` of the percentage.
// Cycle 190 records 6 for the percentage row and 5 for descriptor
// rows; cycle 224 must keep both.
func spacesBetweenLastCellAndParen(row string) int {
	idx := strings.LastIndex(row, "□")
	if idx < 0 {
		return -1
	}
	tail := row[idx+len("□"):]
	n := 0
	for n < len(tail) && tail[n] == ' ' {
		n++
	}
	return n
}
