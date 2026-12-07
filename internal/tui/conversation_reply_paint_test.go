package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	sp "charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/ui/toolsteps"
)

// newReplyPaintModel isolates persistence and fixes the viewport used by assertions.
func newReplyPaintModel(t *testing.T) *RootModel {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	m := newRootModel(nil, "", "Gemini 3.8 Flash (High)", "", home, true)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

// TestReplyPaintBurst checks actual frames, not just pending timer bookkeeping.
func TestReplyPaintBurst(t *testing.T) {
	m := newReplyPaintModel(t)
	m.Update(backendChunkMsg("first"))
	if !strings.Contains(ansi.Strip(m.View().Content), "first") {
		t.Fatal("first delta was not rendered immediately")
	}
	m.conversation.replyPaint.last = time.Now().Add(time.Hour)
	before := m.View().Content
	_, cmd := m.Update(backendChunkMsg(" **second**"))
	if cmd == nil {
		t.Fatal("burst did not arm a repaint")
	}
	generation := m.conversation.replyPaint.generation
	_, extra := m.Update(backendChunkMsg(" third"))
	if extra != nil {
		t.Fatal("burst armed more than one repaint")
	}
	if got := m.View().Content; got != before {
		t.Fatal("buffered chunk rebuilt the frame before its repaint")
	}
	m.Update(sp.TickMsg{})
	if strings.Contains(ansi.Strip(m.View().Content), "second") {
		t.Fatal("animation tick bypassed the pending markdown deadline")
	}
	if got := m.conversation.liveReplyBuf; got != "first **second** third" {
		t.Fatalf("reply lost text: %q", got)
	}
	if got := m.session.messages()[m.conversation.liveReplyIdx].Content; got != m.conversation.liveReplyBuf {
		t.Fatalf("session lost text: %q", got)
	}
	m.Update(replyPaintMsg{generation: generation})
	frame := m.View().Content
	if !strings.Contains(ansi.Strip(frame), "first second third") {
		t.Fatalf("timer did not paint the complete reply:\n%s", ansi.Strip(frame))
	}
	if !strings.Contains(frame, "\x1b[") {
		t.Fatal("paint lost ANSI styling")
	}
	m.Update(replyPaintMsg{generation: generation})
	if got := m.View().Content; got != frame {
		t.Fatal("stale timer changed the rendered frame")
	}
}

// TestReplyPaintFlushBeforeTool verifies row ordering across a delayed repaint.
func TestReplyPaintFlushBeforeTool(t *testing.T) {
	m := newReplyPaintModel(t)
	m.Update(backendChunkMsg("first"))
	m.conversation.replyPaint.last = time.Now().Add(time.Hour)
	m.Update(backendChunkMsg(" last-delta"))
	generation := m.conversation.replyPaint.generation
	m.Update(toolsteps.ToolRunningMsg{Step: toolsteps.NewRunningStep("read_file", json.RawMessage(`{"AbsolutePath":"/example"}`))})
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "first last-delta") {
		t.Fatalf("tool boundary dropped pending text:\n%s", frame)
	}
	before := m.View().Content
	m.Update(replyPaintMsg{generation: generation})
	if got := m.View().Content; got != before {
		t.Fatal("old timer repainted over tool rows")
	}
}

// BenchmarkReplyPaintBurst compares equal input with and without paint coalescing.
func BenchmarkReplyPaintBurst(b *testing.B) {
	for _, coalesce := range []bool{false, true} {
		name := "render-each-chunk"
		if coalesce {
			name = "coalesced"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			chunk := strings.Repeat("a **styled** word ", 8) + "\n\n"
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				m := newRootModel(nil, "", "Gemini 3.8 Flash (High)", "", b.TempDir(), true)
				m.viewport.width = 80
				b.StartTimer()
				for j := 0; j < 64; j++ {
					if !coalesce {
						m.conversation.replyPaint.last = time.Time{}
					}
					m.updateBackendChunkMsg(backendChunkMsg(chunk))
				}
				m.flushReplyPaint()
			}
		})
	}
}

// TestReplyPaintStaleTimerAfterSteer cannot repaint a successor reply early.
func TestReplyPaintStaleTimerAfterSteer(t *testing.T) {
	m := newReplyPaintModel(t)
	m.Update(backendChunkMsg("before"))
	m.conversation.replyPaint.last = time.Now().Add(time.Hour)
	m.Update(backendChunkMsg(" steer-tail"))
	stale := replyPaintMsg{generation: m.conversation.replyPaint.generation}
	m.Update(steerAppliedMsg{instruction: "change direction"})
	m.Update(backendChunkMsg("after"))
	m.conversation.replyPaint.last = time.Now().Add(time.Hour)
	m.Update(backendChunkMsg(" new-tail"))
	current := replyPaintMsg{generation: m.conversation.replyPaint.generation}
	before := m.View().Content
	m.Update(stale)
	if got := m.View().Content; got != before {
		t.Fatal("old reply timer repainted successor early")
	}
	m.Update(current)
	frame := ansi.Strip(m.View().Content)
	for _, text := range []string{"before steer-tail", "change direction", "after new-tail"} {
		if !strings.Contains(frame, text) {
			t.Fatalf("steer boundary lost %q:\n%s", text, frame)
		}
	}
}

// TestReplyPaintCadence pins the cooldown with an injected scheduling instant.
func TestReplyPaintCadence(t *testing.T) {
	m := newReplyPaintModel(t)
	m.Update(backendChunkMsg("first"))
	state := &m.conversation.replyPaint
	state.last = time.Unix(100, 0)
	state.cooldown = 4 * replyPaintInterval
	before := m.View().Content
	m.conversation.AppendReplyChunk(" delayed")
	cmd := m.queueReplyPaint(state.last.Add(replyPaintInterval))
	if cmd == nil {
		t.Fatal("expensive render cooldown was ignored")
	}
	if got := m.View().Content; got != before {
		t.Fatal("cooldown rendered before deadline")
	}
	m.queueReplyPaint(state.last.Add(state.cooldown))
	if !strings.Contains(ansi.Strip(m.View().Content), "first delayed") {
		t.Fatal("cooldown deadline did not paint latest reply")
	}
}

// TestReplyPaintCompletionAndDiscard keeps deferred deltas out of later turns.
func TestReplyPaintCompletionAndDiscard(t *testing.T) {
	for _, discard := range []bool{false, true} {
		t.Run(map[bool]string{false: "completion", true: "discard"}[discard], func(t *testing.T) {
			m := newReplyPaintModel(t)
			m.Update(backendChunkMsg("first"))
			m.conversation.replyPaint.last = time.Now().Add(time.Hour)
			m.Update(backendChunkMsg(" final-tail"))
			stale := replyPaintMsg{generation: m.conversation.replyPaint.generation}
			if discard {
				m.conversation.discardTurn = true
				m.Update(stale)
				if strings.Contains(ansi.Strip(m.View().Content), "final-tail") {
					t.Fatal("discarded delta became visible")
				}
			} else {
				m.Update(toolsteps.TurnDoneMsg{Reply: "first final-tail"})
				if !strings.Contains(ansi.Strip(m.View().Content), "first final-tail") {
					t.Fatal("completion lost last delta")
				}
			}
			before := m.View().Content
			m.Update(stale)
			if got := m.View().Content; got != before {
				t.Fatal("completed/discarded reply timer changed frame")
			}
		})
	}
}
