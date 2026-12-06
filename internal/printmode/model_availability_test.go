package printmode

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestInitialPrintModelSelection checks saved retirement fallback without rewriting explicit flags.
func TestInitialPrintModelSelection(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	for _, tc := range []struct {
		name, saved, flag, want, warning string
	}{
		{name: "default", want: "Gemini 4 Hydrogen (High)"},
		{name: "retired saved", saved: "gemini-3.8-flash-high", want: "Gemini 4 Hydrogen (High)", warning: "\"gemini-3.8-flash-high\" is no longer available. Using \"Gemini 4 Hydrogen (High)\".\n"},
		{name: "valid saved", saved: "gemini-4-hydrogen-low", want: "Gemini 4 Hydrogen (Low)"},
		{name: "explicit retired", saved: "gemini-4-hydrogen-low", flag: "gemini-3.8-flash-high", want: "gemini-3.8-flash-high"},
		{name: "explicit unknown", saved: "gemini-3.8-flash-high", flag: "unknown-model", want: "unknown-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("ANTIGRAVITY_HOME", home)
			data := []byte(`{"model":"` + tc.saved + `"}`)
			path := filepath.Join(home, "settings.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			var args []string
			if tc.flag != "" {
				args = []string{"--model", tc.flag}
			}
			var warning bytes.Buffer
			got := initialPrintModel(newStandardFlagSetForTest(t, args), &warning)
			if got != tc.want || warning.String() != tc.warning {
				t.Fatalf("selection = (%q, %q), want (%q, %q)", got, warning.String(), tc.want, tc.warning)
			}
			persisted, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(persisted, data) {
				t.Fatalf("saved model changed: %q, %v", persisted, err)
			}
		})
	}
}

// TestPrintExplicitInvalidModelRefused keeps the model command's explicit validation path intact.
func TestPrintExplicitInvalidModelRefused(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	for _, model := range []string{"gemini-3.8-flash-high", "unknown-model"} {
		t.Run(model, func(t *testing.T) {
			fs := newStandardFlagSetForTest(t, []string{"--model", model})
			res := dispatchPrintSlash("/model", fs)
			if !res.Handled || res.Err == nil {
				t.Fatalf("explicit selection was not refused: %+v", res)
			}
		})
	}
}
