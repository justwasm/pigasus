package rchost

import (
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestRemoteHostHydrogenDefaults checks the live host listing rather than the dispatcher's fallback.
func TestRemoteHostHydrogenDefaults(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	t.Setenv("OPENAGY_MODEL", "")
	t.Setenv("OPENAGY_UNDOCUMENTED_MODELS", "")
	if got := resolveModelName(""); got != "gemini-4-hydrogen-high" {
		t.Fatalf("default = %q", got)
	}
	rows, err := hostListModels("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	defaults := 0
	for _, row := range rows {
		seen[row.ID] = true
		if strings.HasPrefix(row.ID, "gemini-3.8-") {
			t.Errorf("retired builtin: %q", row.ID)
		}
		if row.Default {
			defaults++
			if row.ID != "gemini-4-hydrogen-high" {
				t.Errorf("default row = %q", row.ID)
			}
		}
	}
	if defaults != 1 {
		t.Errorf("default count = %d, want 1", defaults)
	}
	for _, id := range []string{"gemini-4-hydrogen-high", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-low", "gemini-4-hydrogen-xhigh", "gemini-4-hydrogen-sonar", "gemini-4-hydrogen-sonar-high"} {
		if !seen[id] {
			t.Errorf("missing %q", id)
		}
	}
	t.Setenv("OPENAGY_MODEL", "custom-model")
	if got := resolveModelName(""); got != "custom-model" {
		t.Errorf("environment override = %q", got)
	}
	if got := resolveModelName("requested-model"); got != "requested-model" {
		t.Errorf("requested model = %q", got)
	}
}
