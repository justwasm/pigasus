package agyproxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/catalog"
)

// TestBridgeHydrogenModels pins default availability and the independent Sonar opt-out.
func TestBridgeHydrogenModels(t *testing.T) {
	for _, tc := range []struct {
		name, gate string
		sonar      bool
	}{
		{"default", "", true},
		{"sonar-disabled", "false", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(catalog.UndocumentedModelsEnv, tc.gate)
			s, err := New(Config{Addr: "127.0.0.1:0"})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			s.handleModelsList(w, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", w.Code)
			}
			var body struct {
				Object string `json:"object"`
				Data   []struct {
					ID      string `json:"id"`
					Object  string `json:"object"`
					OwnedBy string `json:"owned_by"`
				} `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Object != "list" || len(body.Data) == 0 || body.Data[0].ID != "gemini-4-hydrogen-high" {
				t.Fatalf("unexpected catalog: %+v", body)
			}
			seen := map[string]int{}
			for _, m := range body.Data {
				seen[m.ID]++
				if strings.HasPrefix(m.ID, "gemini-3.8-") {
					t.Errorf("retired built-in advertised: %q", m.ID)
				}
				if (m.ID == "gemini-4-hydrogen" || strings.HasPrefix(m.ID, "gemini-4-hydrogen-")) && (m.OwnedBy != "google" || m.Object != "model") {
					t.Errorf("bad Hydrogen metadata: %+v", m)
				}
			}
			for _, id := range []string{"gemini-4-hydrogen", "gemini-4-hydrogen-high", "gemini-4-hydrogen-medium", "gemini-4-hydrogen-low", "gemini-4-hydrogen-xhigh", "claude-sonnet-4-6"} {
				if seen[id] != 1 {
					t.Errorf("%s count = %d, want 1", id, seen[id])
				}
			}
			wantSonar := 0
			if tc.sonar {
				wantSonar = 1
			}
			for _, id := range []string{"gemini-4-hydrogen-sonar", "gemini-4-hydrogen-sonar-high", "gemini-4-hydrogen-sonar-medium", "gemini-4-hydrogen-sonar-low", "gemini-4-hydrogen-sonar-xhigh"} {
				if seen[id] != wantSonar {
					t.Errorf("%s count = %d, want %d", id, seen[id], wantSonar)
				}
			}
		})
	}
}
