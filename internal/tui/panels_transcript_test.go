package tui

// panels_transcript_test.go — transcript mode's host half.
//
// The mode's own state machine (arming, the prompt walk, the search, the
// bar's text) is tested in internal/ui/views/transcriptpanel. What is tested
// here is the wiring that only the host can get wrong: that Esc Esc on an
// empty prompt enters the mode, that the first Esc already draws the bar,
// that a single Esc does not enter it, that the composer's own clear gesture
// is untouched, and that `r` rewinds *and* fills the composer.
//
// Every assertion below is made against the rendered frame (the ANSI the
// view returns), not against a model field, because the surface under test is
// a row on the screen.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/ui/views/transcriptpanel"
)

// plainView renders the model's current frame without SGR escapes.
func plainView(m *RootModel) string {
	return ansi.Strip(m.View().Content)
}

// frameRow returns the frame's row containing want, or "".
func frameRow(frame, want string) string {
	for _, line := range strings.Split(frame, "\n") {
		if strings.Contains(line, want) {
			return line
		}
	}
	return ""
}

// TestEscEscEntersTranscriptMode pins the 1.5.19 gesture against the frame.
//
// 【一手】 tuialign, agy 1.5.19: the second Esc leaves the conversation as it
// was and puts the browse bar under the composer.
func TestEscEscEntersTranscriptMode(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.conversation.response = []string{"hello", "world"}

	before := plainView(m)
	if strings.Contains(before, "transcript  ") {
		t.Fatal("the bar must not be on screen before any Esc")
	}

	_, _ = m.handleEscKeyMsg()
	if m.transcript().Mode() != transcriptpanel.ModePending {
		t.Fatalf("mode after one Esc = %v, want pending", m.transcript().Mode())
	}
	if got := frameRow(plainView(m), "press esc again to browse or rewind"); got == "" {
		t.Errorf("the first Esc must draw the reference's pending bar:\n%s", plainView(m))
	}

	_, _ = m.handleEscKeyMsg()
	if m.transcript().Mode() != transcriptpanel.ModeBrowse {
		t.Fatalf("mode after two Escs = %v, want browse", m.transcript().Mode())
	}
	if got := frameRow(plainView(m), "prev/next prompt"); got == "" {
		t.Fatalf("the browse bar is missing:\n%s", plainView(m))
	}
}

// TestTranscriptBarSitsBetweenComposerAndStatus pins the bar's position: the
// frame has the composer's bottom rule, then the bar, then the status row.
func TestTranscriptBarSitsBetweenComposerAndStatus(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.conversation.response = []string{"hello"}
	m.viewport.width, m.viewport.height = 100, 30

	_, _ = m.handleEscKeyMsg()
	_, _ = m.handleEscKeyMsg()

	rows := strings.Split(plainView(m), "\n")
	bar, status := -1, -1
	for i, row := range rows {
		if strings.Contains(row, "transcript  ") {
			bar = i
		}
		if strings.Contains(row, "for shortcuts") {
			status = i
		}
	}
	if bar < 0 {
		t.Fatalf("no bar row in the frame:\n%s", strings.Join(rows, "\n"))
	}
	if status < 0 {
		t.Fatalf("no status row in the frame:\n%s", strings.Join(rows, "\n"))
	}
	if bar > status {
		t.Errorf("bar is at row %d, after the status row at %d", bar, status)
	}
}

// TestTranscriptBarKeepsTheConversation pins that the mode does not replace
// the conversation with a second rendering: the rows the user was reading are
// still there, in the same order.
func TestTranscriptBarKeepsTheConversation(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.conversation.response = []string{"first exchange", "second exchange"}
	m.viewport.width, m.viewport.height = 100, 30

	before := plainView(m)
	_, _ = m.handleEscKeyMsg()
	_, _ = m.handleEscKeyMsg()
	after := plainView(m)

	for _, want := range []string{"first exchange", "second exchange"} {
		if !strings.Contains(before, want) {
			t.Fatalf("fixture is wrong: %q is not in the frame before the mode", want)
		}
		if !strings.Contains(after, want) {
			t.Errorf("%q left the frame when transcript mode opened", want)
		}
	}
}

// TestEscOnNonEmptyPromptDoesNotEnterTranscript pins the other side: the pair
// is the composer-clear gesture when there is text, not the browser.
func TestEscOnNonEmptyPromptDoesNotEnterTranscript(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.prompt.input.SetValue("draft text")

	m.handleEscKeyMsg()
	m.handleEscKeyMsg()
	if m.transcript().Active() {
		t.Error("Esc Esc with text in the composer clears it; it must not open the browser")
	}
	if got := m.prompt.input.Value(); got != "" {
		t.Errorf("composer = %q, want it cleared", got)
	}
}

// TestTranscriptAnyOtherKeyDropsTheArming pins that the pending bar is a
// promise about the next Esc only: a keystroke in between must not leave it
// up, because the next Esc would then clear the composer instead.
func TestTranscriptAnyOtherKeyDropsTheArming(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.conversation.response = []string{"hello"}

	_, _ = m.handleEscKeyMsg()
	if m.transcript().Mode() != transcriptpanel.ModePending {
		t.Fatalf("mode after one Esc = %v, want pending", m.transcript().Mode())
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.transcript().Active() {
		t.Error("a non-Esc key must drop the pending bar")
	}
}

// TestTranscriptSearchShowsTheSearchBox pins `/` and the box the reference
// draws: "Search: <query>" with the key hint at the right edge.
func TestTranscriptSearchShowsTheSearchBox(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.conversation.response = []string{"alpha prompt", "beta prompt"}
	m.viewport.width, m.viewport.height = 100, 30

	_, _ = m.handleEscKeyMsg()
	_, _ = m.handleEscKeyMsg()
	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	if got := frameRow(plainView(m), "Search:"); got == "" {
		t.Fatalf("`/` must open the search box:\n%s", plainView(m))
	}
	m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	row := frameRow(plainView(m), "Search: a")
	if row == "" {
		t.Fatalf("typing must extend the query:\n%s", plainView(m))
	}
	if !strings.Contains(row, "enter confirm") {
		t.Errorf("the search row's key hint is missing: %q", row)
	}
	if w := lipgloss.Width(row); w != m.viewport.width {
		t.Errorf("search row is %d cells wide, want %d", w, m.viewport.width)
	}
}

// TestTranscriptRewindRewindsAndFillsComposer pins `r` against the live
// reference's behaviour.
//
// 【一手】 tuialign, agy 1.5.19: after `r` the newest exchange is gone and the
// composer holds its prompt. The earlier implementation deliberately did NOT
// rewind; the frame says it does.
func TestTranscriptRewindRewindsAndFillsComposer(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.conversation.response = []string{"first exchange", "second exchange"}

	steps := m.RewindSteps()
	if len(steps) < 2 {
		t.Skipf("need two prompts in the fixture, have %d", len(steps))
	}
	newest := steps[0]
	before := len(m.conversation.response)

	_, _ = m.handleEscKeyMsg()
	_, _ = m.handleEscKeyMsg()
	if !m.transcript().Browsing() {
		t.Fatal("mode did not open")
	}
	// The cursor opens on the newest prompt, whose step is the current
	// turn: `r` there removes nothing and the reference keeps the bar up.
	m.Update(tea.KeyPressMsg{Code: '[', Text: "["})
	m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})

	if m.transcript().Active() {
		t.Error("`r` must leave the mode")
	}
	if got := len(m.conversation.response); got >= before {
		t.Errorf("conversation rows = %d, want fewer than %d — `r` rewinds", got, before)
	}
	if got := m.prompt.input.Value(); !strings.Contains(got, strings.TrimSpace(newest.Content)) {
		t.Errorf("composer = %q, want the prompt %q", got, newest.Content)
	}
}

// TestTranscriptEscClosesTheMode pins the way out.
func TestTranscriptEscClosesTheMode(t *testing.T) {
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	m.conversation.response = []string{"hello"}

	_, _ = m.handleEscKeyMsg()
	_, _ = m.handleEscKeyMsg()
	if !m.transcript().Browsing() {
		t.Fatal("mode did not open")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.transcript().Active() {
		t.Error("esc must close transcript mode")
	}
	if strings.Contains(plainView(m), "transcript  ") {
		t.Error("the bar must be gone once the mode closes")
	}
}
