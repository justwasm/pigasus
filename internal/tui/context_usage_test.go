package tui

import (
	"testing"

	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/ui/views/statusline"
)

func TestContextUsedPercent_MultiTurnDoesNotBalloon(t *testing.T) {
	m := &RootModel{
		session: sessionState{model: "gpt-oss-120b"},
	}

	// Active context is independent of aggregate usage across model calls.
	m.setSessionMessages([]backend.Message{{Role: "user", Content: "current prompt"}})
	usage := m.contextUsageState()
	want := statusline.ContextUsedPercent(usage.TotalUsed(), usage.ContextMax)
	m.recordTurnUsage(&backend.ChunkMeta{PromptTokens: 10000, CompletionTokens: 500})
	pct1 := m.contextUsage()
	if pct1 != want {
		t.Fatalf("turn 1 pct = %v, want active accounting %v", pct1, want)
	}

	// Session billing grows, but the active context remains unchanged.
	for i := 0; i < 30; i++ {
		m.recordTurnUsage(&backend.ChunkMeta{PromptTokens: 10000, CompletionTokens: 500})
	}

	pct30 := m.contextUsage()
	if pct30 != want {
		t.Fatalf("turn 30 pct = %v, want unchanged active accounting %v", pct30, want)
	}

	// Status row default: 0 (no percent in status row, matching reference agy 1.4.7/1.5.0)
	s := m.statusRowState()
	if s.ContextUsedPercent != 0 {
		t.Errorf("statusRowState().ContextUsedPercent = %v, want 0 by default", s.ContextUsedPercent)
	}

	// Opt-in via environment variable
	t.Setenv("PIGASUS_STATUS_SHOW_CONTEXT", "1")
	sOpt := m.statusRowState()
	if sOpt.ContextUsedPercent != want {
		t.Errorf("opt-in context percent = %v, want active accounting %v", sOpt.ContextUsedPercent, want)
	}
}
