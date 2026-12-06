package modelctx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestHydrogenLimitsMatchCapturedFamily verifies the normal family, not Sonar's metadata.
func TestHydrogenLimitsMatchCapturedFamily(t *testing.T) {
	configtest.Isolate(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "devutils", "tuialign", "fixtures", "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Models map[string]struct {
			Enum   string `json:"model"`
			Input  int    `json:"maxTokens"`
			Output int    `json:"maxOutputTokens"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	family, ok := capture.Models["gemini-4-hydrogen-disabled"]
	if !ok || family.Enum != "MODEL_PLACEHOLDER_M529" || family.Input != 1_048_576 || family.Output != 262_144 {
		t.Fatalf("captured Hydrogen metadata changed: %+v", family)
	}
	doc := loadDocument(t)
	alias := doc.Models[family.Enum]
	if alias != "MODEL_PLACEHOLDER_M432" {
		t.Fatalf("Hydrogen family alias = %q", alias)
	}
	var text string
	if err := json.Unmarshal(doc.ModelProfiles[alias]["CASCADE_USE_EXPERIMENT_CHECKPOINTER"], &text); err != nil {
		t.Fatal(err)
	}
	payload := parsePayload(t, text)
	want := Limit{ContextWindow: int(payload.MaxTokenLimit), ReserveTokens: int(payload.MaxOutputTokens)}
	if want.ContextWindow != 512_000 || want.ReserveTokens != 32_768 {
		t.Fatalf("Hydrogen checkpoint changed: %+v", want)
	}
	for _, tier := range []struct{ id, label string }{{"", ""}, {"low", "Low"}, {"medium", "Medium"}, {"high", "High"}, {"xhigh", "XHigh"}} {
		id, label := "gemini-4-hydrogen", "Gemini 4 Hydrogen"
		if tier.id != "" {
			id += "-" + tier.id
			label += " (" + tier.label + ")"
		}
		row := catalogue[id]
		if row.enum != family.Enum || row.inputLimit != family.Input || row.outputCap != family.Output {
			t.Errorf("metadata(%q) = %+v, want captured Hydrogen family", id, row)
		}
		for _, name := range []string{id, label} {
			if got := For(name); got != want {
				t.Errorf("For(%q) = %+v; want %+v", name, got, want)
			}
			if got := PublishedContextWindow(name); got != family.Input {
				t.Errorf("published(%q) = %d; want %d", name, got, family.Input)
			}
			p, ok := ProfileFor(name)
			if !ok || p.MaxTokenLimit != want.ContextWindow || p.MaxOutputTokens != want.ReserveTokens || p.Strategy != StrategySameModel {
				t.Errorf("profile(%q) = %+v, %v", name, p, ok)
			}
		}
	}
}

// TestConfiguredRetiredModelOwnsItsBudget keeps historical profiles out of custom requests.
func TestConfiguredRetiredModelOwnsItsBudget(t *testing.T) {
	configtest.Isolate(t)
	configtest.WriteProviders(t, `{"providers":{"fixture":{"type":"responses","models":[{"id":"gemini-3.8-flash","name":"Custom Flash","context_window":1050000,"default_max_tokens":128000,"compact_threshold":840000,"reasoning_efforts":["low","high"],"reasoning_effort":"high"},{"id":"gemini-3.8-flash-high","name":"Gemini 3.8 Flash (High)","context_window":64000,"default_max_tokens":4096,"compact_threshold":48000}]}}}`)
	for _, tc := range []struct {
		name                       string
		window, reserve, threshold int
	}{
		{"gemini-3.8-flash", 1050000, 128000, 840000},
		{"gemini-3.8-flash-low", 1050000, 128000, 840000},
		{"Custom Flash (Low)", 1050000, 128000, 840000},
		{"fixture/gemini-3.8-flash-low", 1050000, 128000, 840000},
		{"gemini-3.8-flash-high", 64000, 4096, 48000},
		{"Gemini 3.8 Flash (High)", 64000, 4096, 48000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := For(tc.name); got.ContextWindow != tc.window || got.ReserveTokens != tc.reserve {
				t.Errorf("budget = %+v; want %d/%d", got, tc.window, tc.reserve)
			}
			if got := PublishedContextWindow(tc.name); got != tc.window {
				t.Errorf("published = %d; want %d", got, tc.window)
			}
			if got, ok := ConfiguredCompactThreshold(tc.name); !ok || got != tc.threshold {
				t.Errorf("threshold = %d, %v; want %d", got, ok, tc.threshold)
			}
			if p, ok := ProfileFor(tc.name); ok {
				t.Errorf("custom model inherited historical profile: %+v", p)
			}
		})
	}
}
