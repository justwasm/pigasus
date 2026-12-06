package modelctx

import (
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestConfiguredTierLabelsKeepModelLimits covers the labels stored by the model picker.
func TestConfiguredTierLabelsKeepModelLimits(t *testing.T) {
	configtest.WriteProviders(t, `{"providers":{"fixture":{"type":"responses","models":[{"id":"custom-sol","name":"Custom Sol","model":"custom-sol","context_window":1050000,"default_max_tokens":128000,"compact_threshold":840000,"reasoning_efforts":["low","high","xhigh","max"]},{"id":"tagged-astra","name":"Custom (Astra)","context_window":1050000,"default_max_tokens":128000,"compact_threshold":840000,"reasoning_efforts":["high"]}]}}}`)
	for _, name := range []string{
		"custom-sol", "fixture/custom-sol-high", "Custom Sol",
		"Custom Sol (Low)", "Custom Sol (High)", "Custom Sol (XHigh)", "Custom Sol (Max)",
		"custom sol (high)", "fixture/Custom Sol (High)", "Custom (Astra) (High)",
	} {
		t.Run(name, func(t *testing.T) {
			if got := PublishedContextWindow(name); got != 1050000 {
				t.Errorf("published window = %d, want 1050000", got)
			}
			if got := For(name); got.ContextWindow != 1050000 || got.ReserveTokens != 128000 {
				t.Errorf("budget = %+v, want window 1050000 / reserve 128000", got)
			}
			if got, ok := ConfiguredCompactThreshold(name); !ok || got != 840000 {
				t.Errorf("compact threshold = %d, %v; want 840000, true", got, ok)
			}
		})
	}
}

// TestConfiguredBaseLabelWinsTierAlias preserves explicit labels on alias collisions.
func TestConfiguredBaseLabelWinsTierAlias(t *testing.T) {
	configtest.WriteProviders(t, `{"providers":{"fixture":{"type":"responses","models":[{"id":"custom-sol","name":"Custom Sol","context_window":1050000,"reasoning_efforts":["high"]},{"id":"explicit-high","name":"Custom Sol (High)","context_window":64000}]}}}`)
	if got := PublishedContextWindow("Custom Sol (High)"); got != 64000 {
		t.Fatalf("explicit base label window = %d, want 64000", got)
	}
}
