package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/core/tokenfmt"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
	"github.com/justwasm/pigasus/internal/ui/views/debugpanel"
)

// TestContextViewsKeepConfiguredTierWindow verifies the actual diagnostic frames.
func TestContextViewsKeepConfiguredTierWindow(t *testing.T) {
	configtest.WriteProviders(t, `{"providers":{"fixture":{"type":"responses","models":[{"id":"custom-sol","name":"Custom Sol","context_window":1050000,"default_max_tokens":128000,"reasoning_efforts":["low","high","max"]}]}}}`)
	m := seedRootModel()
	m.viewport.width, m.viewport.height = 120, 40
	p := m.debugPanel()
	for _, label := range []string{"Custom Sol (Low)", "Custom Sol (High)", "Custom Sol (Max)"} {
		m.session.model = label
		if got := m.contextUsageState().ContextMax; got != 1050000 {
			t.Fatalf("/context window for %q = %d, want 1050000", label, got)
		}
		if got := m.debugContextState().WindowTokens; got != 1050000 {
			t.Fatalf("/logs window for %q = %d, want 1050000", label, got)
		}
		for _, view := range []debugpanel.View{debugpanel.ViewContext, debugpanel.ViewSummary} {
			p.SetView(view)
			frame := ansi.Strip(strings.Join(p.Lines(), "\n"))
			if !strings.Contains(frame, "/ "+tokenfmt.K(1050000)) {
				t.Fatalf("view %v for %q lacks configured window:\n%s", view, label, frame)
			}
		}
	}
}
