package tui

// transcript_scroll_test.go — g/G in transcript mode.
//
// Reported: `G` does not scroll to the bottom in transcript mode. The bar
// advertises "g/G top/bottom", so the two keys are part of the surface and
// get their own test rather than riding on the key-routing one.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// transcriptScrollFixture builds a model whose conversation is far taller than
// the terminal, with transcript mode open.
func transcriptScrollFixture(t *testing.T) *RootModel {
	t.Helper()
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/tmp", true)
	lines := make([]string, 0, 80)
	for i := 0; i < 80; i++ {
		lines = append(lines, fmt.Sprintf("row %02d", i))
	}
	m.conversation.response = lines
	m.viewport.width, m.viewport.height = 100, 20
	// Warm the frame once so the viewport has measured its row budget.
	_ = plainView(m)
	m.openTranscriptMode()
	if !m.transcript().Browsing() {
		t.Fatal("transcript mode did not open")
	}
	return m
}

// TestTranscriptGScrollsToBottom pins `G`.
func TestTranscriptGScrollsToBottom(t *testing.T) {
	m := transcriptScrollFixture(t)

	// Scroll away from the bottom first, so "already at the bottom" cannot
	// make the assertion pass by accident.
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if m.viewport.autoScroll {
		t.Fatal("PageUp should have left auto-scroll")
	}
	if strings.Contains(plainView(m), "row 79") {
		t.Fatal("fixture sanity: the last row is still visible after PageUp")
	}

	m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	if !m.viewport.autoScroll {
		t.Errorf("`G` must re-arm auto-scroll (autoScroll=%v)", m.viewport.autoScroll)
	}
	if view := plainView(m); !strings.Contains(view, "row 79") {
		t.Errorf("`G` must scroll to the bottom; the last row is not on screen:\n%s", view)
	}
}

// TestTranscriptGScrollsToTop pins the other half of the pair.
func TestTranscriptGScrollsToTop(t *testing.T) {
	m := transcriptScrollFixture(t)
	if view := plainView(m); !strings.Contains(view, "row 79") {
		t.Fatalf("fixture sanity: the frame does not start at the bottom:\n%s", view)
	}
	m.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	if m.viewport.autoScroll {
		t.Error("`g` must leave auto-scroll")
	}
	if view := plainView(m); !strings.Contains(view, "row 00") {
		t.Errorf("`g` must scroll to the top; the first row is not on screen:\n%s", view)
	}
}

// TestTranscriptShiftGIsTheSameKey pins the delivery detail: a terminal that
// reports the shift modifier for an uppercase letter must still get the
// bottom jump. The bar's own wording ("g/G") promises the key, not the
// modifier state.
func TestTranscriptShiftGIsTheSameKey(t *testing.T) {
	m := transcriptScrollFixture(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if m.viewport.autoScroll {
		t.Fatal("PageUp should have left auto-scroll")
	}
	m.Update(tea.KeyPressMsg{Code: 'G', Text: "G", Mod: tea.ModShift})
	if view := plainView(m); !strings.Contains(view, "row 79") {
		t.Errorf("shift+G must scroll to the bottom:\n%s", view)
	}
}
