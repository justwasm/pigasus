package tui

// panels_transcript.go — the host's half of transcript mode, new at agy
// 1.5.19.
//
// # What it is
//
// 1.5.19's release notes:
//
//	Added transcript mode: press `Esc` twice on an empty prompt in
//	full-screen mode to browse the conversation, search it with `/`, and
//	jump between your prompts with `[` and `]`.
//
//	Added a quick way to rewind the conversation: in transcript mode,
//	press `r` to go back to a prompt and load it into the input box to
//	edit and resend, leaving your files untouched.
//
// # It is a mode, not a panel
//
// 【一手】 tuialign against agy 1.5.19 (with the reference's
// `cli-enable-transcript-mode` flag on) shows the conversation unchanged and
// exactly one row added, between the composer's bottom rule and the status
// row:
//
//	────────────────────────────────────────────────────────────────────
//	>
//	────────────────────────────────────────────────────────────────────
//	  transcript  ↑/↓ scroll · [ ] prev/next prompt · r rewind · / search · g/G top/bottom · esc close
//	? for shortcuts                                  Gemini 3.8 Flash · high
//
// So the host keeps the conversation, the scroll offset and the composer —
// which it already owns — and the panel (internal/ui/views/transcriptpanel)
// keeps the mode, the prompt selection and the bar's text.
//
// # What `r` does
//
// The same live run answers the question the earlier implementation guessed
// wrong: after `r` the newest exchange is *gone* from the conversation and the
// composer holds its prompt —
//
//	────────────────────────────────────────────────────────────────────
//	> second user prompt alpha
//	────────────────────────────────────────────────────────────────────
//
// which is `rewindToStep` followed by loading the prompt. That also matches
// the decompiled `model.(*ConversationModel).rewindFromTranscript`, which
// calls `rewindToStep` and then writes the prompt back into the input area.

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/justwasm/pigasus/internal/ui/views/transcriptpanel"
)

// transcript returns the mode's state, building it on first use.
func (m *RootModel) transcript() *transcriptpanel.Panel {
	if m.overlays.transcript == nil {
		m.overlays.transcript = transcriptpanel.New(transcriptpanel.Seams{
			// The search reads the same rows the conversation view draws,
			// so a hit is a row the user can be scrolled to.
			Lines: func() []string { return m.conversation.response },
		})
	}
	return m.overlays.transcript
}

// armTranscriptMode records the first Esc of the pair.
//
// 【一手】 The reference's single Esc on an empty prompt already draws the
// bar — "press esc again to browse or rewind" — so the arming is visible and
// not just an internal counter.
func (m *RootModel) armTranscriptMode() {
	m.transcript().Arm()
	m.invalidateViewCache()
}

// openTranscriptMode enters the mode with the conversation's prompts.
func (m *RootModel) openTranscriptMode() {
	m.transcript().Open(m.transcriptAnchors())
	m.prompt.transcriptArmed = false
	m.invalidateViewCache()
}

// closeTranscriptMode leaves the mode.
func (m *RootModel) closeTranscriptMode() {
	m.transcript().Close()
	m.prompt.transcriptArmed = false
	m.invalidateViewCache()
}

// transcriptAnchors reads the user prompts out of the rendered conversation.
//
// The rows are the ones the viewport already marks as the user's own
// (`userPromptRows`, the same list the sticky prompt header and PageUp's
// boundary snapping use), so a jump lands on the row the user is looking at
// rather than on a second rendering of the same step.
func (m *RootModel) transcriptAnchors() []transcriptpanel.Anchor {
	rows := m.viewport.userPromptRows
	if len(rows) == 0 {
		// No frame has been measured yet: measure one, so a mode opened
		// before the first paint still has its anchors.
		m.viewport.userPromptRows = m.viewport.rowsView.Prompt
		rows = m.viewport.userPromptRows
	}
	steps := m.RewindSteps()
	out := make([]transcriptpanel.Anchor, 0, len(rows))
	for i, row := range rows {
		preview := ""
		step := -1
		// Steps are newest first and the rows are oldest first. The anchor
		// carries the step's *list index*, which is what the rewind seam
		// takes.
		if j := len(steps) - 1 - i; j >= 0 && j < len(steps) {
			preview = strings.Join(strings.Fields(steps[j].Content), " ")
			step = j
		}
		out = append(out, transcriptpanel.Anchor{Line: row, Preview: preview, StepIndex: step})
	}
	return out
}

// handleTranscriptKey routes one key to the mode.
//
// It reports whether the mode claimed the key: a key it does not claim falls
// through to the ordinary conversation handlers, which is what keeps ctrl+c
// and the session's own shortcuts working while the mode is up.
func (m *RootModel) handleTranscriptKey(key tea.Key) (bool, tea.Cmd) {
	p := m.transcript()
	if !p.Browsing() {
		return false, nil
	}
	res := p.HandleKey(key, m.viewport.vpRows)
	if !res.Handled {
		return false, nil
	}
	m.invalidateViewCache()
	switch res.Action {
	case transcriptpanel.ActionClose:
		m.closeTranscriptMode()
	case transcriptpanel.ActionJumpTo:
		m.viewport.autoScroll = false
		m.viewport.scroll = res.Line
	case transcriptpanel.ActionScroll:
		m.scrollBy(res.Delta)
	case transcriptpanel.ActionTop:
		m.gotoTop()
	case transcriptpanel.ActionBottom:
		m.gotoBottom()
	case transcriptpanel.ActionRewind:
		m.rewindFromTranscript(res.Step)
	}
	return true, nil
}

// rewindFromTranscript rewinds to a step and loads its prompt into the
// composer — the reference's `rewindFromTranscript`.
//
// 【一手】 tuialign: after `r` the newest exchange is gone from the
// conversation and the composer holds its prompt. The rewind is the same
// `RewindPickStep` the /rewind panel uses, so the two surfaces cannot drift;
// the only extra work is the composer write.
//
// 【一手】 A rewind that removes nothing keeps the mode *open*: the same run
// shows the bar still on screen after `r` on the newest prompt (its step is
// the current turn, so there is nothing to truncate). Closing on that would
// drop the user out of the browser on a no-op.
func (m *RootModel) rewindFromTranscript(stepIndex int) {
	text, _ := m.promptTextForStep(stepIndex)
	removed := 0
	if stepIndex >= 0 {
		removed = m.RewindBeforePrompt(stepIndex)
	}
	if removed <= 0 {
		return
	}
	m.closeTranscriptMode()
	if text == "" {
		return
	}
	m.prompt.input.SetValue(text)
	m.prompt.SetInputCursorOffset(len(text))
	m.prompt.input.CursorEnd()
	if m.prompt.vimEng != nil {
		m.prompt.vimEng.SetTextKeepingPending(text)
		m.syncVimInput()
	}
	m.prompt.DisarmEsc()
}

// promptTextForStep returns the prompt text of the rewind step at the given
// index in the newest-first step list.
func (m *RootModel) promptTextForStep(stepIndex int) (string, bool) {
	steps := m.RewindSteps()
	if stepIndex < 0 || stepIndex >= len(steps) {
		return "", false
	}
	return steps[stepIndex].Content, true
}

// transcriptBarRow is the mode's one row, or "" when the mode is off.
func (m *RootModel) transcriptBarRow() string {
	return m.transcript().Bar(m.viewport.width)
}
