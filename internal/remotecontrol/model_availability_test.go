package remotecontrol

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/catalog"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

// TestFallbackModelAvailability pins the built-in picker independently of host wiring.
func TestFallbackModelAvailability(t *testing.T) {
	t.Setenv(catalog.UndocumentedModelsEnv, "")
	for _, tc := range []struct {
		name string
		list func(string, string) ([]ModelInfo, error)
	}{
		{name: "unwired"},
		{name: "empty", list: func(string, string) ([]ModelInfo, error) { return nil, nil }},
		{name: "failed", list: func(string, string) ([]ModelInfo, error) { return nil, errors.New("unavailable") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{cfg: Config{ListBackend: ListBackend{Models: tc.list}}}
			rows := d.userStatusModels()
			seen := map[string]ModelInfo{}
			defaults := 0
			for _, row := range rows {
				if strings.HasPrefix(row.ID, "gemini-3.8-") {
					t.Errorf("retired model advertised: %s", row.ID)
				}
				if _, exists := seen[row.ID]; exists {
					t.Errorf("duplicate model: %s", row.ID)
				}
				seen[row.ID] = row
				if row.Default {
					defaults++
					if row.ID != "gemini-4-hydrogen-high" {
						t.Errorf("default = %q", row.ID)
					}
				}
			}
			if defaults != 1 {
				t.Errorf("default count = %d, want 1", defaults)
			}
			for _, id := range []string{
				"gemini-4-hydrogen-high", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-low", "gemini-4-hydrogen-xhigh",
				"gemini-4-hydrogen-sonar", "gemini-4-hydrogen-sonar-high", "gemini-4-hydrogen-sonar-medium", "gemini-4-hydrogen-sonar-low", "gemini-4-hydrogen-sonar-xhigh",
			} {
				row, ok := seen[id]
				if !ok || !row.EffortSupported {
					t.Errorf("missing adjustable model %q: %+v", id, row)
				}
			}
		})
	}
}

// TestFallbackSonarOptOutKeepsHydrogen preserves normal tiers when extra models are hidden.
func TestFallbackSonarOptOutKeepsHydrogen(t *testing.T) {
	t.Setenv(catalog.UndocumentedModelsEnv, "false")
	seen := map[string]bool{}
	for _, row := range (&Dispatcher{}).userStatusModels() {
		seen[row.ID] = true
		if strings.HasPrefix(row.ID, "gemini-4-hydrogen-sonar") {
			t.Errorf("Sonar advertised after opt-out: %q", row.ID)
		}
	}
	for _, id := range []string{"gemini-4-hydrogen-high", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-low", "gemini-4-hydrogen-xhigh"} {
		if !seen[id] {
			t.Errorf("normal Hydrogen tier absent: %q", id)
		}
	}
}

// TestHostCatalogueRemainsAuthoritative preserves explicitly configured rows.
func TestHostCatalogueRemainsAuthoritative(t *testing.T) {
	want := []ModelInfo{{ID: "gemini-3.8-flash-high", Label: "User endpoint", Default: true}}
	d := &Dispatcher{cfg: Config{ListBackend: ListBackend{Models: func(string, string) ([]ModelInfo, error) { return want, nil }}}}
	if got := d.userStatusModels(); !reflect.DeepEqual(got, want) {
		t.Fatalf("host catalogue = %+v, want %+v", got, want)
	}
}

// TestCascadeModelDefaults checks both cascade surfaces and explicit model precedence.
func TestCascadeModelDefaults(t *testing.T) {
	for _, tc := range []struct{ name, requested, pinned, want string }{
		{"default", "", "", "gemini-4-hydrogen-high"},
		{"pinned", "", "configured-model", "configured-model"},
		{"requested", "requested-model", "configured-model", "requested-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := buildSendPrompt(&cascades.Cascade{Model: tc.pinned}, &sendRemoteAgentCascadeMessageParams{Model: tc.requested})
			if p.Model != tc.want {
				t.Errorf("prompt model = %q, want %q", p.Model, tc.want)
			}
			d := &Dispatcher{cfg: Config{DefaultModel: tc.pinned}}
			if tc.requested != "" {
				d.cfg.Session = &SessionState{Model: tc.requested}
			}
			if got := d.buildLSCascadeOpts(&lsStartCascadeParams{}).Model; got != tc.want {
				t.Errorf("language-server model = %q, want %q", got, tc.want)
			}
		})
	}
}
