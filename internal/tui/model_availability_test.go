package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/features/models/catalog"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestRetiredSavedModelRendersFallbackWarning checks the saved-selection and rendered warning path.
func TestRetiredSavedModelRendersFallbackWarning(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_HOME", home)
	t.Setenv("AGY_ADC_AUTH", "")
	t.Setenv("GEMINI_API_KEY", "")
	if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte(`{"model":"gemini-3.8-flash-high"}`), 0600); err != nil {
		t.Fatal(err)
	}
	model, from := catalog.ResolveEffectiveModel("")
	if model != "Gemini 4 Hydrogen (High)" || from != "gemini-3.8-flash-high" {
		t.Fatalf("saved model resolved to (%q, %q)", model, from)
	}
	m := newRootModel(&fakeClient{}, "u@t", model, "test", t.TempDir(), true)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.session.fallbackFrom, m.session.fallbackTo = from, model
	m.gotoTop()
	content := ansi.Strip(m.View().Content)
	want := `"gemini-3.8-flash-high" is no longer available. Using "Gemini 4 Hydrogen (High)".`
	if !strings.Contains(content, want) {
		t.Fatalf("fallback warning missing from rendered view:\n%s", content)
	}
}

// TestRootModelDefaultUsesHydrogen checks both the displayed and wire defaults.
func TestRootModelDefaultUsesHydrogen(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	t.Setenv("AGY_ADC_AUTH", "")
	t.Setenv("GEMINI_API_KEY", "")
	m := newRootModel(&fakeClient{}, "u@t", "", "test", t.TempDir(), true)
	if got := catalog.ModelSlug(m.turnModel()); got != "gemini-4-hydrogen-high" {
		t.Fatalf("turn model = %q, want gemini-4-hydrogen-high", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if content := ansi.Strip(m.View().Content); !strings.Contains(content, "Gemini 4 Hydrogen") {
		t.Fatalf("Hydrogen missing from rendered view:\n%s", content)
	}
}
