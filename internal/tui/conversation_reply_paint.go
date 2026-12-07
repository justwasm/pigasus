package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

const replyPaintInterval = 50 * time.Millisecond

// replyPaintState keeps at most one delayed repaint armed for a reply.
type replyPaintState struct {
	last       time.Time
	cooldown   time.Duration
	pending    bool
	generation uint64
}

// replyPaintMsg identifies the delayed repaint that scheduled it.
type replyPaintMsg struct{ generation uint64 }

// queueReplyPaint renders the first delta immediately and coalesces bursts.
func (m *RootModel) queueReplyPaint(now time.Time) tea.Cmd {
	state := &m.conversation.replyPaint
	if m.conversation.liveTextLines == 0 || now.Sub(state.last) >= max(replyPaintInterval, state.cooldown) {
		state.pending = false
		state.generation++
		m.paintReplyFrame()
		return nil
	}
	if state.pending {
		return nil
	}
	state.pending = true
	state.generation++
	generation := state.generation
	return tea.Tick(max(replyPaintInterval, state.cooldown)-now.Sub(state.last), func(time.Time) tea.Msg {
		return replyPaintMsg{generation: generation}
	})
}

// updateReplyPaint ignores timers superseded by a lifecycle event or repaint.
func (m *RootModel) updateReplyPaint(msg replyPaintMsg) {
	state := &m.conversation.replyPaint
	if !state.pending || msg.generation != state.generation {
		return
	}
	m.flushReplyPaint()
}

// flushReplyPaint paints buffered deltas before another event changes row indexes.
func (m *RootModel) flushReplyPaint() {
	state := &m.conversation.replyPaint
	if !state.pending {
		return
	}
	state.pending = false
	state.generation++
	if m.conversation.replyStart < 0 || m.conversation.liveReplyBuf == "" || m.conversation.discardTurn {
		return
	}
	m.paintReplyFrame()
}

// paintReplyFrame leaves a cooldown after expensive markdown work, rather than
// letting a render slower than the frame interval saturate the event loop.
func (m *RootModel) paintReplyFrame() {
	start := time.Now()
	m.renderLiveReply()
	state := &m.conversation.replyPaint
	state.last = time.Now()
	state.cooldown = 3 * state.last.Sub(start)
}
