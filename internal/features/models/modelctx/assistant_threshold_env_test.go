package modelctx

import (
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestAssistantThresholdEnvOverrideIsTheCatalogueDoor pins the escape hatch a
// catalogue model needs: providers.json only holds models the user configured,
// so without an environment variable a session on a catalogue model has no way
// to turn the count trigger on.
func TestAssistantThresholdEnvOverrideIsTheCatalogueDoor(t *testing.T) {
	t.Setenv("OPENAGY_COMPACT_ASSISTANT_MESSAGE_THRESHOLD", "90")
	got, ok := ConfiguredCompactAssistantMessageThreshold("gemini-3.8-flash-high")
	if !ok || got != 90 {
		t.Fatalf("catalogue model threshold = (%d, %v), want (90, true)", got, ok)
	}
}

// TestAssistantThresholdEnvWinsOverTheModel pins the precedence.
func TestAssistantThresholdEnvWinsOverTheModel(t *testing.T) {
	t.Setenv("OPENAGY_COMPACT_ASSISTANT_MESSAGE_THRESHOLD", "90")
	configtest.WriteProviders(t, `{"providers":{"local":{"type":"responses","base_url":"https://synthetic.invalid/v1","models":[{"id":"env-test","compact_assistant_message_threshold":40}]}}}`)
	got, ok := ConfiguredCompactAssistantMessageThreshold("env-test")
	if !ok || got != 90 {
		t.Fatalf("threshold = (%d, %v), want the env value (90, true)", got, ok)
	}
}

// TestAssistantThresholdEnvOffAndGarbage pins that a zero or unparsable value
// is not a threshold: the setting stays off rather than becoming 0-means-every-call.
func TestAssistantThresholdEnvOffAndGarbage(t *testing.T) {
	for _, raw := range []string{"0", "-5", "ninety", ""} {
		t.Setenv("OPENAGY_COMPACT_ASSISTANT_MESSAGE_THRESHOLD", raw)
		got, ok := ConfiguredCompactAssistantMessageThreshold("gemini-3.8-flash-high")
		if ok || got != 0 {
			t.Errorf("raw %q gave (%d, %v), want off", raw, got, ok)
		}
	}
}
