package modelctx

import (
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestConfiguredAssistantThreshold keeps the count trigger independent from token limits.
func TestConfiguredAssistantThreshold(t *testing.T) {
	configtest.WriteProviders(t, `{"providers":{"local":{"type":"responses","base_url":"https://synthetic.invalid/v1","models":[{"id":"enabled-count","name":"Count Model","compact_threshold":32000,"compact_assistant_message_threshold":80},{"id":"disabled-count"},{"id":"negative-count","compact_assistant_message_threshold":-1}]}}}`)
	for _, id := range []string{"enabled-count", "Count Model"} {
		got, ok := ConfiguredCompactAssistantMessageThreshold(id)
		if !ok || got != 80 {
			t.Fatalf("%q threshold=%d,%v", id, got, ok)
		}
	}
	got, ok := ConfiguredCompactThreshold("enabled-count")
	if !ok || got != 32000 {
		t.Fatalf("token threshold=%d,%v", got, ok)
	}
	for _, id := range []string{"disabled-count", "negative-count", "unknown"} {
		if got, ok := ConfiguredCompactAssistantMessageThreshold(id); ok || got != 0 {
			t.Fatalf("%q unexpectedly enabled: %d,%v", id, got, ok)
		}
	}
}
