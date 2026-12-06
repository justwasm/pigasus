package catalog

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestHydrogenAvailabilityWithoutCredentials pins normal Hydrogen independently of Sonar and auth.
func TestHydrogenAvailabilityWithoutCredentials(t *testing.T) {
	configtest.Isolate(t)
	for _, adc := range []string{"", "false", "true", "1"} {
		for _, key := range []string{"", "test-key"} {
			for _, sonar := range []string{"", "off"} {
				t.Run(adc+"/"+key+"/"+sonar, func(t *testing.T) {
					t.Setenv("AGY_ADC_AUTH", adc)
					t.Setenv("GEMINI_API_KEY", key)
					t.Setenv(UndocumentedModelsEnv, sonar)
					if DefaultModel != "Gemini 4 Hydrogen (High)" {
						t.Fatalf("DefaultModel = %q", DefaultModel)
					}
					if DefaultModelID != "gemini-4-hydrogen-high" || ModelSlug(DefaultModel) != DefaultModelID || CatalogueLabel(DefaultModelID) != DefaultModel {
						t.Fatalf("default ID %q and label %q do not agree", DefaultModelID, DefaultModel)
					}
					if got := ModelAvailable(SonarModelID); got != (sonar == "") {
						t.Errorf("Sonar available = %v with override %q", got, sonar)
					}
					for _, tier := range []string{"low", "medium", "high", "xhigh"} {
						id := "gemini-4-hydrogen-" + tier
						label := CatalogueLabel(id)
						if label == id || !ModelAvailable(label) {
							t.Fatalf("Hydrogen tier %q missing", id)
						}
						for _, name := range []string{id, label} {
							if got, err := ResolveModelSelection(name, ""); err != nil || got != id {
								t.Errorf("selection(%q) = %q, %v; want %q", name, got, err, id)
							}
							if got, from := ResolveEffectiveModel(name); got != label || from != "" {
								t.Errorf("effective(%q) = %q, %q", name, got, from)
							}
						}
						for _, base := range []string{"", "gemini-4-hydrogen"} {
							if got, err := ResolveModelSelection(base, tier); err != nil || got != id {
								t.Errorf("selection(%q, %q) = %q, %v; want %q", base, tier, got, err, id)
							}
						}
					}
					for _, name := range []string{"gemini-4-hydrogen", "Gemini 4 Hydrogen"} {
						if got, err := ResolveModelSelection(name, ""); err != nil || got != "gemini-4-hydrogen-high" {
							t.Errorf("selection(%q) = %q, %v", name, got, err)
						}
						if got, from := ResolveEffectiveModel(name); got != DefaultModel || from != "" {
							t.Errorf("effective(%q) = %q, %q", name, got, from)
						}
					}
				})
			}
		}
	}
}

// TestRetiredFlashUnavailable covers builtin lists, validation, efforts and saved settings.
func TestRetiredFlashUnavailable(t *testing.T) {
	names := []string{"gemini-3.8-flash", "Gemini 3.8 Flash"}
	for _, tier := range []string{"high", "medium", "low"} {
		names = append(names, "gemini-3.8-flash-"+tier, "Gemini 3.8 Flash ("+strings.ToUpper(tier[:1])+tier[1:]+")")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			withSettingsModel(t, name)
			t.Setenv("AGY_ADC_AUTH", "true")
			t.Setenv("GEMINI_API_KEY", "test-key")
			t.Setenv(UndocumentedModelsEnv, "on")
			for _, rows := range [][]ModelEntry{ReferenceModels(), ReferenceServedModels(), ModelCatalogue(), ModelCatalogueSnapshot()} {
				for _, row := range rows {
					if strings.HasPrefix(row.ID, "gemini-3.8-flash") || strings.HasPrefix(row.Label, "Gemini 3.8 Flash") {
						t.Errorf("retired builtin still listed: %+v", row)
					}
				}
			}
			if strings.Contains(AvailableModelsBlock(), "Gemini 3.8 Flash") {
				t.Error("available models advertises retired Flash")
			}
			if ModelAvailable(name) || CanonicalModelLabel(name) != "" || len(EffortTiersFor(name)) != 0 || EffortLabelFor(name, "high") != "" {
				t.Errorf("retired name %q still available", name)
			}
			for _, effort := range []string{"", "high"} {
				if got, err := ResolveModelSelection(name, effort); err == nil || got != "" {
					t.Errorf("selection(%q, %q) = %q, %v; want refusal", name, effort, got, err)
				}
			}
			for _, flag := range []string{"", name} {
				if got, from := ResolveEffectiveModel(flag); got != "Gemini 4 Hydrogen (High)" || from != name {
					t.Errorf("effective(%q) = %q, %q; want Hydrogen fallback from %q", flag, got, from, name)
				}
			}
		})
	}
}

// TestConfiguredRetiredFlashPreserved ensures retirement applies only to builtins.
func TestConfiguredRetiredFlashPreserved(t *testing.T) {
	for _, tc := range []struct {
		id, label string
		tiers     []string
	}{
		{"gemini-3.8-flash", "Gemini 3.8 Flash", nil},
		{"gemini-3.8-flash-high", "Gemini 3.8 Flash (High)", nil},
		{"gemini-3.8-flash", "Custom Flash", []string{"low", "high"}},
		{"custom-flash", "Gemini 3.8 Flash (High)", nil},
	} {
		t.Run(tc.id+"/"+tc.label, func(t *testing.T) {
			withSettingsModel(t, tc.id)
			model := map[string]any{"id": tc.id, "name": tc.label, "model": "upstream-flash"}
			wantID, wantLabel := tc.id, tc.label
			if len(tc.tiers) > 0 {
				model["reasoning_efforts"] = tc.tiers
				model["reasoning_effort"] = "low"
				wantID += "-low"
				wantLabel += " (Low)"
			}
			body, err := json.Marshal(map[string]any{"providers": map[string]any{"custom": map[string]any{
				"type": "openai", "base_url": "https://host/v1", "models": []any{model},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			configtest.WriteProviders(t, string(body))
			if got, err := ResolveModelSelection(tc.id, ""); err != nil || got != wantID {
				t.Errorf("configured selection = %q, %v; want %q", got, err, wantID)
			}
			for _, flag := range []string{tc.id, ""} {
				if got, from := ResolveEffectiveModel(flag); got != wantLabel || from != "" {
					t.Errorf("configured effective(%q) = %q, %q; want %q", flag, got, from, wantLabel)
				}
			}
			if !ModelAvailable(wantID) || CatalogueLabel(wantID) != wantLabel {
				t.Errorf("configured model missing: %q / %q", wantID, wantLabel)
			}
			if !reflect.DeepEqual(EffortTiersFor(tc.id), tc.tiers) {
				t.Errorf("configured efforts = %v; want %v", EffortTiersFor(tc.id), tc.tiers)
			}
			if len(tc.tiers) > 0 {
				if got, err := ResolveModelSelection(tc.id, "high"); err != nil || got != tc.id+"-high" {
					t.Errorf("configured effort selection = %q, %v", got, err)
				}
			}
		})
	}
}

// TestQualifiedBuiltinCollisionKeepsDestination preserves explicit provider selection.
func TestQualifiedBuiltinCollisionKeepsDestination(t *testing.T) {
	configtest.Isolate(t)
	configtest.WriteProviders(t, `{"providers":{"fixture":{"type":"openai","models":[{"id":"gemini-4-hydrogen","name":"Gemini 4 Hydrogen","model":"custom-hydrogen","reasoning_efforts":["low","high"],"reasoning_effort":"low"}]},"plain":{"type":"openai","models":[{"id":"gemini-4-hydrogen-high","name":"Gemini 4 Hydrogen (High)","model":"plain-hydrogen"}]}}}`)
	for _, tc := range []struct{ name, want string }{
		{"fixture/gemini-4-hydrogen-high", "fixture/gemini-4-hydrogen-high"},
		{"fixture/gemini-4-hydrogen", "fixture/gemini-4-hydrogen-low"},
		{"plain/gemini-4-hydrogen-high", "plain/gemini-4-hydrogen-high"},
		{"gemini-4-hydrogen-high", DefaultModel},
		{"Gemini 4 Hydrogen (High)", DefaultModel},
	} {
		if got := CanonicalModelLabel(tc.name); got != tc.want {
			t.Errorf("canonical(%q) = %q; want %q", tc.name, got, tc.want)
		}
		if got, from := ResolveEffectiveModel(tc.name); got != tc.want || from != "" {
			t.Errorf("effective(%q) = %q, %q; want %q", tc.name, got, from, tc.want)
		}
	}
}
