package agentserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestServerModelListingsUseHydrogen checks the protocol-visible model choices.
func TestServerModelListingsUseHydrogen(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	t.Setenv("OPENAGY_UNDOCUMENTED_MODELS", "")
	ahpRows := availableAHPModels()
	if len(ahpRows) == 0 || ahpRows[0].Id != "gemini-4-hydrogen-high" {
		t.Fatalf("AHP rows = %+v", ahpRows)
	}
	data, err := json.Marshal(buildV1ConfigOptions(&acpV1Session{session: &Session{}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"gemini-4-hydrogen-high", "gemini-4-hydrogen-sonar-high"} {
		if !strings.Contains(string(data), id) {
			t.Errorf("ACP choices missing %q: %s", id, data)
		}
	}
	if strings.Contains(string(data), "gemini-3.8-") {
		t.Errorf("ACP retired builtin: %s", data)
	}
	for _, row := range ahpRows {
		if strings.HasPrefix(row.Id, "gemini-3.8-") {
			t.Errorf("AHP retired builtin: %+v", row)
		}
	}
}
