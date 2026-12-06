package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/compaction"
	"github.com/justwasm/pigasus/internal/core/tokenfmt"
	"github.com/justwasm/pigasus/internal/ui/panelregistry"
	"github.com/justwasm/pigasus/internal/ui/toolsteps"
	"github.com/justwasm/pigasus/internal/ui/views/debugpanel"
)

// TestLogsContextSharesActiveAccounting follows an automatic checkpoint and later turns.
func TestLogsContextSharesActiveAccounting(t *testing.T) {
	m := compactedModel(t, 2)
	m.viewport.height = 30
	m.recordTurnUsage(&backend.ChunkMeta{PromptTokens: 90000, CompletionTokens: 1200, CachedTokens: 60000})
	p := m.debugPanel()
	p.SetView(debugpanel.ViewContext)

	assertViews := func(t *testing.T) int {
		t.Helper()
		current, diagnostics := m.contextState(), m.debugContextState()
		if diagnostics.ActiveTokens == nil || *diagnostics.ActiveTokens != current.TotalUsed() {
			t.Fatalf("logs active tokens = %v, /context total = %d", diagnostics.ActiveTokens, current.TotalUsed())
		}
		if diagnostics.WindowTokens != current.ContextMax || diagnostics.AutoCompactTokens != current.AutoCompactTokens {
			t.Fatalf("context limits differ: logs=%+v /context=%+v", diagnostics, current)
		}
		if diagnostics.CompactJustHappened != current.CompactJustHappened {
			t.Fatal("compaction provenance differs")
		}
		frame := ansi.Strip(strings.Join(p.Lines(), "\n"))
		want := tokenfmt.K(current.TotalUsed()) + " / " + tokenfmt.K(current.ContextMax)
		if !strings.Contains(frame, want) || !strings.Contains(frame, "local estimate") {
			t.Fatalf("rendered /logs Context missing %q and its source:\n%s", want, frame)
		}
		if current.CompactJustHappened && !strings.Contains(frame, "estimated after compaction") {
			t.Fatalf("rendered header lacks post-compaction provenance:\n%s", frame)
		}
		p.SetView(debugpanel.ViewSummary)
		summary := ansi.Strip(strings.Join(p.Lines(), "\n"))
		if !strings.Contains(summary, want) || !strings.Contains(summary, "local estimate") {
			t.Fatalf("rendered Summary disagrees with /context %q:\n%s", want, summary)
		}
		p.SetView(debugpanel.ViewContext)
		return current.TotalUsed()
	}
	before := assertViews(t)
	m.conversation.streaming = true
	m.updateCompactEndMsg(compactEndMsg{
		Reason: "threshold", EndedAt: time.Now(), Summary: "short checkpoint",
		Resume: compaction.ResumingBlock([]string{"old prompt"}, "short checkpoint"),
		Steps:  2, TokensBefore: 90000, EstimatedTokensAfter: 1200,
	})
	t.Run("during compacted turn", func(t *testing.T) {
		if after := assertViews(t); after >= before/2 {
			t.Fatalf("active usage did not drop after compaction: %d -> %d", before, after)
		}
		if st := m.debugContextState(); st.LastPromptTokens != 90000 || st.LastCachedTokens != 60000 {
			t.Fatalf("compaction overwrote the provider report: %+v", st)
		}
	})
	m.Update(toolsteps.TurnDoneMsg{Reply: "continued after checkpoint"})
	t.Run("completed compacted turn", func(t *testing.T) { assertViews(t) })
	m.session.appendMessage(backend.Message{Role: "user", Content: "next question"})
	m.recordTurnUsage(&backend.ChunkMeta{PromptTokens: 4200, CompletionTokens: 200})
	m.Update(toolsteps.TurnDoneMsg{Reply: "next answer"})
	t.Run("next completed turn", func(t *testing.T) {
		assertViews(t)
		if st := m.debugContextState(); st.CompactJustHappened || st.LastPromptTokens != 4200 {
			t.Fatalf("next turn did not refresh report/provenance: %+v", st)
		}
	})
}

// TestStreamingContextCountsMirroredReplyOnce uses the real chunk ingress before and after compact.
func TestStreamingContextCountsMirroredReplyOnce(t *testing.T) {
	for _, compacted := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "compacted"}[compacted], func(t *testing.T) {
			m := mkPanel(panelregistry.Context, "/context", 0)
			m.viewport.width = 100
			m.viewport.height = 30
			m.conversation.streaming = true
			m.conversation.liveReplyIdx = -1
			m.conversation.replyStart = -1
			m.session.store.CompactJustHappened = compacted
			m.setSessionMessages([]backend.Message{{Role: "user", Content: "question"}, {Role: "assistant", Content: "older answer"}})
			m.updateBackendChunkMsg(backendChunkMsg("a streamed "))
			m.updateBackendChunkMsg(backendChunkMsg("answer"))
			want := backend.UserContentTokenCount("older answer") + backend.UserContentTokenCount("a streamed answer")
			if got := m.contextState().Agent; got != want {
				t.Fatalf("streaming assistant = %d, want one copy %d", got, want)
			}
			p := m.debugPanel()
			p.SetView(debugpanel.ViewContext)
			frame := ansi.Strip(strings.Join(p.Lines(), "\n"))
			if !strings.Contains(frame, "local estimate") {
				t.Fatalf("missing active-context provenance in rendered frame:\n%s", frame)
			}
			if got := *m.debugContextState().ActiveTokens; got != m.contextState().TotalUsed() {
				t.Fatalf("streaming Context disagrees: %d != %d", got, m.contextState().TotalUsed())
			}
		})
	}
}
