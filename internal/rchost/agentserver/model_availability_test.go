package agentserver

import (
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestRemoteAgentModelAvailability checks defaults and retirement without constructing a transport.
func TestRemoteAgentModelAvailability(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	t.Setenv("OPENAGY_MODEL", "")
	t.Setenv("OPENAGY_UNDOCUMENTED_MODELS", "")
	if got := DefaultModel(); got != "gemini-4-hydrogen-high" {
		t.Fatalf("server default = %q", got)
	}
	cfg, err := ParseConfig(nil, nil)
	if err != nil || cfg.Model != "gemini-4-hydrogen-high" {
		t.Fatalf("parsed default = %+v, %v", cfg, err)
	}
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"", "gemini-4-hydrogen-high", true},
		{"gemini-4-hydrogen-low", "gemini-4-hydrogen-low", true},
		{"Gemini 4 Hydrogen (Sonar) (High)", "gemini-4-hydrogen-sonar-high", true},
		{"gemini-3.8-flash-high", "gemini-3.8-flash-high", false},
	} {
		got, reference, ok := resolveAgentModel(tc.in)
		if got != tc.want || ok != tc.ok || reference != tc.ok {
			t.Errorf("resolve(%q) = (%q, %v, %v)", tc.in, got, reference, ok)
		}
	}
	t.Setenv("OPENAGY_MODEL", "custom-model")
	if got := DefaultModel(); got != "custom-model" {
		t.Errorf("explicit environment = %q", got)
	}
}
