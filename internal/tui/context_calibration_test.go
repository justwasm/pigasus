package tui

import (
	"testing"

	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/tokenfmt"
	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// TestCalibrationUsesOneExchange never pairs turn-aggregate usage with one request's bytes.
func TestCalibrationUsesOneExchange(t *testing.T) {
	previous := wirelog.Shared()
	wirelog.SetShared(wirelog.New(4))
	t.Cleanup(func() { wirelog.SetShared(previous); tokenfmt.ResetSessionReconciler() })
	for _, reported := range []int{0, 10000} {
		t.Run(tokenfmt.K(reported), func(t *testing.T) {
			tokenfmt.ResetSessionReconciler()
			wirelog.Shared().Reset()
			wirelog.Shared().Add(wirelog.Record{RequestBytes: 30000, PromptTokens: reported, CompletionTokens: 500})
			m := &RootModel{}
			m.recordTurnUsage(&backend.ChunkMeta{PromptTokens: 2400000, CompletionTokens: 13700})
			_, actual, _, output, _ := tokenfmt.SessionAlignment()
			if actual != reported {
				t.Fatalf("calibration recorded %d input tokens, want exchange count %d", actual, reported)
			}
			if reported > 0 && output != 500 {
				t.Fatalf("calibration output = %d, want exchange output 500", output)
			}
			prompt, completion := m.sessionTokenTotals()
			if prompt != 2400000 || completion != 13700 {
				t.Fatalf("billing totals altered: %d/%d", prompt, completion)
			}
		})
	}
}
