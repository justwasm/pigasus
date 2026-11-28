// Package transcriptpanel is the state of the reference's transcript mode —
// the conversation browser agy 1.5.19 opens with `Esc` twice on an empty
// prompt.
//
// # What it is
//
// 1.5.19's release notes describe the surface in two sentences:
//
//	Added transcript mode: press `Esc` twice on an empty prompt in
//	full-screen mode to browse the conversation, search it with `/`, and
//	jump between your prompts with `[` and `]`.
//
//	Added a quick way to rewind the conversation: in transcript mode,
//	press `r` to go back to a prompt and load it into the input box to
//	edit and resend, leaving your files untouched.
//
// # What it is not
//
// It is not a panel. 【一手】 tuialign, 100×30, agy 1.5.19 with the
// `cli-enable-transcript-mode` experiment flag on: the conversation stays
// exactly where it was and the mode is announced by *one row* inserted
// between the composer's bottom rule and the status row —
//
//	────────────────────────────────────────────────────────────────────
//	>
//	────────────────────────────────────────────────────────────────────
//	  transcript  ↑/↓ scroll · [ ] prev/next prompt · r rewind · / search · g/G top/bottom · esc close
//	? for shortcuts                                  Gemini 3.8 Flash · high
//
// The earlier implementation here was a full-screen overlay with its own
// document, which replaced the conversation with a second rendering of it.
// The frames say otherwise, so the panel is now a state machine with no
// document of its own: the host keeps the conversation, the scroll offset
// and the composer, and this package answers the mode, the selection and the
// one row that says what the keys do.
//
// # Evidence
//
// 【一手】 The four bar rows below are the reference's own, captured live:
//
//	press esc again to browse or rewind                      (after one Esc)
//	transcript  ↑/↓ scroll · [ ] prev/next prompt · r rewind · / search · g/G top/bottom · esc close
//	Search: alpha                        enter confirm · esc cancel
//	transcript  [ ] prompts · n/N matches · esc clear search
//
// 【一手】 The colours are the report's spans: the mode word is #E8710A
// bold, a key is #4285F4 bold, and its description is #5F6368. The pending
// row is the exception — it is unstyled, which the tuialign colour diff
// reported as "fg: #5F6368 vs default" until the styling was dropped.
//
// 【反编译】 model.(*ConversationModel).handleTranscriptDoubleEsc keeps a
// counter, arms it on the first Esc and enters the mode on the second;
// .handleTranscriptMode maps the keys (`[`/`]` → jumpToAdjacentPrompt,
// `/` → openTranscriptSearch, `r` → rewindFromTranscript, esc →
// exitTranscriptMode); .rewindFromTranscript calls rewindToStep and then
// loads the prompt back into the composer. The search itself is
// `InFileSearchModel` over the message list, i.e. over the *rendered rows*,
// which is why the search here matches lines rather than prompt titles.
package transcriptpanel

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Mode is the transcript surface's current state.
type Mode int

const (
	// ModeOff is the ordinary conversation: no bar, no mode.
	ModeOff Mode = iota
	// ModePending is the window between the first Esc and the second:
	// the bar says "press esc again to browse or rewind".
	ModePending
	// ModeBrowse is transcript mode proper: keys navigate.
	ModeBrowse
	// ModeSearch is transcript mode with the search box open.
	ModeSearch
)

// The reference's own colours for the bar. They are literals rather than
// palette slots because the reference hard-codes them: the mode word is the
// same orange under every colour scheme.
const (
	barOrangeOpen = "\x1b[38;2;232;113;10;1m"
	barKeyOpen    = "\x1b[38;2;66;133;244;1m"
	barTextOpen   = "\x1b[38;2;95;99;104m"
	// barQueryOpen is the search box's caret cell. 【一手】 The report's
	// markup carries a one-cell span of this colour right after the query
	// (`Search: alpha<span #E5E5E5> </span>`), and tuialign reports
	// "fg: #E5E5E5 vs default" when it is missing. It is also reverse-video
	// (the capture emits SGR 7), which the report's CSS does not show but
	// the cell comparison does — the storybook snapshot pins both.
	barQueryOpen = "\x1b[38;2;229;229;229;7m"
	barClose     = "\x1b[0m"
)

// Anchor is one user prompt's position in the conversation.
type Anchor struct {
	// Line is the prompt's own row in the rendered conversation, which is
	// what `[` and `]` scroll to.
	Line int
	// Preview is the prompt's one-line text, used by the tests and the
	// rewind echo.
	Preview string
	// StepIndex is the prompt's index in the session's newest-first rewind
	// step list, which is what `r` hands to the host.
	StepIndex int
}

// Seams are the host's answers the mode cannot answer itself.
type Seams struct {
	// Lines returns the conversation's rendered rows, top to bottom. The
	// search matches against these, which is what the reference's in-file
	// search model reads.
	Lines func() []string
}

// Action is what a key asked the host to do.
type Action int

const (
	// ActionNone is "the panel consumed the key, nothing to do".
	ActionNone Action = iota
	// ActionClose leaves transcript mode.
	ActionClose
	// ActionJumpTo moves the view to a conversation row.
	ActionJumpTo
	// ActionScroll moves the view by N rows.
	ActionScroll
	// ActionTop and ActionBottom are g/G.
	ActionTop
	ActionBottom
	// ActionRewind rewinds to a step and loads its prompt into the composer.
	ActionRewind
)

// KeyResult is a key's answer: what to do, and with what argument.
type KeyResult struct {
	// Handled reports whether the mode claimed the key. A key the mode
	// does not claim falls through to the ordinary conversation keys.
	Handled bool
	Action  Action
	// Line is ActionJumpTo's target row; Delta is ActionScroll's amount;
	// Step is ActionRewind's step index.
	Line  int
	Delta int
	Step  int
}

// Panel is transcript mode's state.
type Panel struct {
	seams Seams

	mode  Mode
	query string
	// failed records that the query matched nothing, which the reference
	// reports rather than silently doing nothing.
	failed bool
	// anchor is the index into the anchor list the cursor sits on, or -1.
	anchor int
	// searchHit is the row the query's nearest hit sits on. `/` must not
	// move the conversation, only report where the hits are.
	searchHit int
	// rewindStep is the step the first `r` selected, or -1. 【一手】 The
	// reference arms on the first `r` and rewinds on the second: its frames
	// show the conversation untouched after one press and truncated after
	// two.
	rewindStep int
	// anchors is a snapshot taken when the mode opened, so a key answered
	// mid-frame cannot see a list the host is in the middle of rebuilding.
	anchors []Anchor
}

// New builds an off panel.
func New(seams Seams) *Panel {
	return &Panel{seams: seams, anchor: -1, searchHit: -1, rewindStep: -1}
}

// Active reports whether the mode owns the screen's bottom bar.
func (p *Panel) Active() bool {
	return p != nil && p.mode != ModeOff
}

// Browsing reports whether keys are being consumed by the mode.
func (p *Panel) Browsing() bool {
	return p != nil && (p.mode == ModeBrowse || p.mode == ModeSearch)
}

// Mode reports the current state.
func (p *Panel) Mode() Mode {
	if p == nil {
		return ModeOff
	}
	return p.mode
}

// Query is the search string.
func (p *Panel) Query() string {
	if p == nil {
		return ""
	}
	return p.query
}

// SearchFailed reports whether the last search found nothing.
func (p *Panel) SearchFailed() bool {
	return p != nil && p.failed
}

// AnchorIndex is the selected prompt, or -1.
func (p *Panel) AnchorIndex() int {
	if p == nil {
		return -1
	}
	return p.anchor
}

// SearchHit is the row the query's nearest hit sits on, or -1.
func (p *Panel) SearchHit() int {
	if p == nil {
		return -1
	}
	return p.searchHit
}

// Arm records the first Esc of the pair: the bar starts telling the user
// what the second one does.
func (p *Panel) Arm() {
	if p == nil {
		return
	}
	p.mode = ModePending
}

// Open enters transcript mode on the newest prompt, which is where the
// reference puts the cursor: pressing Esc twice mid-session shows the most
// recent exchange first.
func (p *Panel) Open(anchors []Anchor) {
	if p == nil {
		return
	}
	p.mode = ModeBrowse
	p.clearSearch()
	p.rewindStep = -1
	p.anchors = anchors
	if len(anchors) == 0 {
		p.anchor = -1
		return
	}
	p.anchor = len(anchors) - 1
}

// Close leaves the mode and clears everything it armed.
func (p *Panel) Close() {
	if p == nil {
		return
	}
	p.mode = ModeOff
	p.clearSearch()
	p.rewindStep = -1
	p.anchors = nil
	p.anchor = -1
}

// SetAnchors refreshes the prompt list — a resize or a rewind changes the
// rows the anchors point at.
func (p *Panel) SetAnchors(anchors []Anchor) {
	if p == nil {
		return
	}
	p.anchors = anchors
	if p.anchor >= len(anchors) {
		p.anchor = len(anchors) - 1
	}
}

// SelectedAnchor returns the prompt the cursor sits on.
func (p *Panel) SelectedAnchor() (Anchor, bool) {
	if p == nil || p.anchor < 0 || p.anchor >= len(p.anchors) {
		return Anchor{}, false
	}
	return p.anchors[p.anchor], true
}

// NextPrompt moves to the following prompt and reports its row.
//
// `]` moves forward in time; with no prompt selected it selects the oldest
// one. The reference's jumpToAdjacentPrompt is the same walk.
func (p *Panel) NextPrompt() (int, bool) {
	if p == nil || len(p.anchors) == 0 {
		return 0, false
	}
	if p.anchor < 0 {
		p.anchor = 0
	} else if p.anchor+1 < len(p.anchors) {
		p.anchor++
	}
	return p.anchors[p.anchor].Line, true
}

// PrevPrompt moves to the preceding prompt and reports its row.
func (p *Panel) PrevPrompt() (int, bool) {
	if p == nil || len(p.anchors) == 0 {
		return 0, false
	}
	if p.anchor < 0 {
		p.anchor = 0
	} else if p.anchor > 0 {
		p.anchor--
	}
	return p.anchors[p.anchor].Line, true
}

// lines is the conversation's rendered document.
func (p *Panel) lines() []string {
	if p == nil || p.seams.Lines == nil {
		return nil
	}
	return p.seams.Lines()
}

// clearSearch drops the query and its hits.
func (p *Panel) clearSearch() {
	p.query = ""
	p.failed = false
	p.searchHit = -1
}

// RewindStep is the step the first `r` selected, or -1.
func (p *Panel) RewindStep() int {
	if p == nil {
		return -1
	}
	return p.rewindStep
}

// Search matches the query against the conversation's rows and records the
// nearest hit at or after the cursor, wrapping.
//
// 【一手】 `/` does *not* move the conversation: the tuialign frames show the
// same rows before and after the box opens, and the bar only reports the hit.
// Moving is `n`/`N`'s job (`jumpToTranscriptMatch` in the reference).
func (p *Panel) Search(query string) (int, bool) {
	if p == nil {
		return 0, false
	}
	p.query = query
	p.failed = false
	p.searchHit = -1
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return 0, false
	}
	from := 0
	if a, ok := p.SelectedAnchor(); ok {
		from = a.Line
	}
	var hits []int
	for i, line := range p.lines() {
		if strings.Contains(strings.ToLower(stripSGR(line)), needle) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		p.failed = true
		return 0, false
	}
	// The nearest hit at or after the cursor, wrapping — FindNearest.
	hit := hits[0]
	for _, row := range hits {
		if row >= from {
			hit = row
			break
		}
	}
	p.searchHit = hit
	return hit, true
}

// JumpToHit moves the view to the recorded hit and reports its row.
func (p *Panel) JumpToHit() (int, bool) {
	if p == nil || p.searchHit < 0 {
		return 0, false
	}
	return p.searchHit, true
}

// HandleKey routes one key.
//
// Pending mode: an Esc opens the mode; any other key drops the arming, so a
// stray keystroke does not leave the bar promising something the next Esc will
// not do.
func (p *Panel) HandleKey(key tea.Key, height int) KeyResult {
	if p == nil || p.mode == ModeOff {
		return KeyResult{}
	}
	if p.mode == ModePending {
		p.mode = ModeOff
		return KeyResult{Handled: true}
	}
	if p.mode == ModeSearch {
		return p.handleSearchKey(key)
	}
	if key.Code == tea.KeyEsc {
		p.Close()
		return KeyResult{Handled: true, Action: ActionClose}
	}
	step := 1
	if height > 1 {
		step = height - 1
	}
	switch key.Code {
	case tea.KeyUp:
		return KeyResult{Handled: true, Action: ActionScroll, Delta: -1}
	case tea.KeyDown:
		return KeyResult{Handled: true, Action: ActionScroll, Delta: 1}
	case tea.KeyPgUp:
		return KeyResult{Handled: true, Action: ActionScroll, Delta: -step}
	case tea.KeyPgDown:
		return KeyResult{Handled: true, Action: ActionScroll, Delta: step}
	case tea.KeyEnter:
		return KeyResult{Handled: true}
	}
	// Text keys belong to the mode unless a *real* chord claims them:
	// ctrl+c, alt+… and the function keys are the session's. Shift is not a
	// chord here — a terminal may deliver "G" as Code 'G' with ModShift, and
	// the bar promises the key "g/G", not a modifier state. Dropping the key
	// on shift is what let the letter fall through into the composer.
	if key.Text == "" || key.Mod.Contains(tea.ModCtrl) || key.Mod.Contains(tea.ModAlt) {
		return KeyResult{}
	}
	// Any key other than a repeated `r` drops the armed rewind: the pair is
	// the gesture, exactly like the Esc pair that opens the mode.
	if key.Text != "r" {
		p.rewindStep = -1
	}
	switch key.Text {
	case "k":
		return KeyResult{Handled: true, Action: ActionScroll, Delta: -1}
	case "j":
		return KeyResult{Handled: true, Action: ActionScroll, Delta: 1}
	case "[":
		if line, ok := p.PrevPrompt(); ok {
			return KeyResult{Handled: true, Action: ActionJumpTo, Line: line}
		}
		return KeyResult{Handled: true}
	case "]":
		if line, ok := p.NextPrompt(); ok {
			return KeyResult{Handled: true, Action: ActionJumpTo, Line: line}
		}
		return KeyResult{Handled: true}
	case "g":
		return KeyResult{Handled: true, Action: ActionTop}
	case "G":
		return KeyResult{Handled: true, Action: ActionBottom}
	case "/":
		p.mode = ModeSearch
		p.clearSearch()
		return KeyResult{Handled: true}
	case "r":
		a, ok := p.SelectedAnchor()
		if !ok {
			return KeyResult{Handled: true}
		}
		// 【一手】 The first `r` only arms: the reference's frames show the
		// conversation untouched and the bar unchanged after one press. The
		// second press performs the rewind, which truncates and leaves the
		// mode.
		if p.rewindStep != a.StepIndex {
			p.rewindStep = a.StepIndex
			return KeyResult{Handled: true}
		}
		p.rewindStep = -1
		return KeyResult{Handled: true, Action: ActionRewind, Step: a.StepIndex}
	case "n", "N":
		// The reference's n/N jump to the search match. With one query and
		// one hit there is nowhere else to go, so the jump is the hit.
		if line, ok := p.JumpToHit(); ok {
			return KeyResult{Handled: true, Action: ActionJumpTo, Line: line}
		}
		return KeyResult{Handled: true}
	}
	return KeyResult{Handled: true}
}

// handleSearchKey routes a key while the search box is open.
func (p *Panel) handleSearchKey(key tea.Key) KeyResult {
	switch key.Code {
	case tea.KeyEsc:
		// esc cancel: the box closes and the selection stays where it was.
		p.mode = ModeBrowse
		p.clearSearch()
		return KeyResult{Handled: true}
	case tea.KeyEnter:
		// enter confirm: the query stays, the box closes, and the bar
		// reports "n/N matches · esc clear search".
		p.mode = ModeBrowse
		return KeyResult{Handled: true}
	case tea.KeyBackspace:
		if r := []rune(p.query); len(r) > 0 {
			p.Search(string(r[:len(r)-1]))
		} else {
			p.Search("")
		}
		return KeyResult{Handled: true}
	}
	if key.Text != "" {
		p.Search(p.query + key.Text)
	}
	return KeyResult{Handled: true}
}

// Bar renders the mode's one row, or "" when the mode is off.
//
// width is the terminal's width; the search row right-aligns its key hint
// against it, which is what puts "enter confirm · esc cancel" at the far edge
// in the reference's frame.
func (p *Panel) Bar(width int) string {
	if p == nil || p.mode == ModeOff {
		return ""
	}
	switch p.mode {
	case ModePending:
		// 【一手】 The pending row's *whole* line is the bar's dim grey —
		// including the two leading cells, which the report's span covers
		// ("  <span #5F6368>press esc…"): tuialign reported
		// "fg: #5F6368 vs default" for as long as the indent was unstyled.
		return barTextOpen + "  press esc again to browse or rewind" + barClose
	case ModeSearch:
		// 【一手】 The search row's indent *is* inside the orange span: the
		// report carries "<span orange>&nbsp;&nbsp;Search:</span>", and
		// tuialign reports "fg: #E8710A vs default" when the indent is left
		// uncoloured. The browse row's indent is the opposite (see below).
		left := barOrangeOpen + "  Search:" + barClose + " " + p.query
		if p.failed {
			left += barTextOpen + "  (no matches)" + barClose
		}
		right := barKeyOpen + "enter" + barClose + barTextOpen + " confirm · " + barClose +
			barKeyOpen + "esc" + barClose + barTextOpen + " cancel" + barClose
		// The first cell after the query is the box's caret, which the
		// reference colours #E5E5E5; it is the first cell of the gap, not
		// an extra one.
		caret := barQueryOpen + " " + barClose
		return joinBar(left+caret, right, width)
	}
	if p.query != "" {
		right := barKeyOpen + "[ ]" + barClose + barTextOpen + " prompts · " + barClose +
			barKeyOpen + "n/N" + barClose + barTextOpen + " matches · " + barClose +
			barKeyOpen + "esc" + barClose + barTextOpen + " clear search" + barClose
		return "  " + barOrangeOpen + "transcript" + barClose + "  " + right
	}
	hints := [][2]string{
		{"↑/↓", " scroll · "},
		{"[ ]", " prev/next prompt · "},
		{"r", " rewind · "},
		{"/", " search · "},
		{"g/G", " top/bottom · "},
		{"esc", " close"},
	}
	var b strings.Builder
	b.WriteString("  " + barOrangeOpen + "transcript" + barClose + "  ")
	for _, h := range hints {
		b.WriteString(barKeyOpen + h[0] + barClose + barTextOpen + h[1] + barClose)
	}
	return b.String()
}

// joinBar puts right at the far edge of the bar, with at least one cell
// between the halves.
//
// 【一手】 The reference's search row is one cell narrower than the terminal:
// at 100 columns it is 99 cells long, with "enter confirm · esc cancel"
// starting at column 73. Matching the frame means padding to width-1 — the
// tuialign diff showed the extra cell as a text mismatch.
func joinBar(left, right string, width int) string {
	pad := width - 1 - visualWidth(left) - visualWidth(right)
	if pad < 1 {
		pad = 1
	}
	return left + strings.Repeat(" ", pad) + right
}

// visualWidth counts the row's cells, ignoring SGR escapes.
func visualWidth(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= '@' && s[j] <= '~') {
				j++
			}
			i = j + 1
			continue
		}
		if s[i] < 0x80 {
			n++
			i++
			continue
		}
		_, size := decodeRune(s[i:])
		n++
		i += size
	}
	return n
}

// decodeRune returns the rune and its UTF-8 size.
func decodeRune(s string) (rune, int) {
	for size := 1; size <= 4 && size <= len(s); size++ {
		if size < len(s) && s[size]&0xc0 == 0x80 {
			continue
		}
		return []rune(s[:size])[0], size
	}
	return rune(s[0]), 1
}

// String is the bar's plain text, for tests and for the non-tty path.
func (p *Panel) String(width int) string {
	return stripSGR(p.Bar(width))
}

// stripSGR drops SGR escapes.
func stripSGR(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= '@' && s[j] <= '~') {
				j++
			}
			i = j + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// Describe renders the mode for a log line.
func (p *Panel) Describe() string {
	if p == nil {
		return "off"
	}
	switch p.mode {
	case ModePending:
		return "pending"
	case ModeBrowse:
		return fmt.Sprintf("browse(anchor=%d/%d, hit=%d)", p.anchor, len(p.anchors), p.searchHit)
	case ModeSearch:
		return fmt.Sprintf("search(%q, hit=%d)", p.query, p.searchHit)
	}
	return "off"
}
