package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/ui/mdrender"
	"github.com/justwasm/pigasus/internal/ui/panelregistry"
	"github.com/justwasm/pigasus/internal/ui/transcript"
	"github.com/justwasm/pigasus/palette"
)

// slashThemeModel isolates persisted settings and restores both live renderers.
func slashThemeModel(t *testing.T) (*RootModel, string) {
	t.Helper()
	previous, _ := palette.CurrentScheme()
	previousMarkdown := mdrender.CurrentColorScheme()
	t.Cleanup(func() {
		palette.SetScheme(previous)
		mdrender.SetColorScheme(previousMarkdown)
	})
	home := cycle196TestHome(t, map[string]any{"colorScheme": "light", "unrelated": "preserved"})
	m := newRootModel(&fakeClient{}, "test@example.com", "gemini-test", "Pro", t.TempDir(), true)
	m.viewport.width = 140
	m.viewport.height = 50
	m.applyThemeLive("light")
	return m, home
}

// TestSlashThemePicker pins the direct entry and the preview's rendered colors.
func TestSlashThemePicker(t *testing.T) {
	m, home := slashThemeModel(t)
	if handled, _ := m.handleSlashCommand("/theme"); !handled {
		t.Fatal("/theme was not handled")
	}
	if m.overlays.panel.kind != panelregistry.Config || !m.configPanel().SubmenuOpen() {
		t.Fatal("/theme did not open the Color Scheme submenu directly")
	}
	if len(m.conversation.response) != 0 {
		t.Fatalf("opening the picker wrote transcript rows: %v", m.conversation.response)
	}
	view := m.View()
	plain := ansi.Strip(view.Content)
	for _, want := range append(palette.SchemeNameList(), "Color Scheme", "> light (current)", "Save", "Cancel") {
		if !strings.Contains(plain, want) {
			t.Errorf("scheme picker omitted %q:\n%s", want, plain)
		}
	}
	if !strings.Contains(view.Content, palette.Light.Border.Seq(false)+"╭") {
		t.Fatalf("light preview border missing from rendered picker: %q", view.Content)
	}
	if view.Cursor != nil {
		t.Fatal("composer cursor is visible through the picker")
	}
	for i := 0; i < 3; i++ {
		if handled, _ := m.handlePanelKey(tea.Key{Code: tea.KeyDown}); !handled {
			t.Fatal("picker did not consume Down")
		}
	}
	hovered := m.View().Content
	if !strings.Contains(ansi.Strip(hovered), "> dark") || !strings.Contains(hovered, palette.Dark.Border.Seq(false)+"╭") {
		t.Fatalf("hover did not repaint the preview in dark colors: %q", hovered)
	}
	if got := mdrender.CurrentColorScheme(); got != "dark" {
		t.Fatalf("hover did not preview the hovered scheme, got %q", got)
	}
	if got := readCycle196Settings(t, home)["colorScheme"]; got != "light" {
		t.Fatalf("hover persisted scheme %v", got)
	}
	if handled, _ := m.handlePanelKey(tea.Key{Code: tea.KeyEsc}); !handled {
		t.Fatal("picker did not consume Esc")
	}
	if got := mdrender.CurrentColorScheme(); got != "light" {
		t.Fatalf("Esc did not restore the entry scheme, got %q", got)
	}
	if m.configPanel().SubmenuOpen() || !strings.Contains(ansi.Strip(m.View().Content), "Search:") {
		t.Fatal("Esc did not return to the settings list")
	}
	m.handlePanelKey(tea.Key{Code: tea.KeyEsc})
	response := strings.Join(m.conversation.response, "\n")
	if !strings.Contains(ansi.Strip(response), "Exited /theme command") || strings.Contains(ansi.Strip(response), "Exited /config command") {
		t.Fatalf("theme picker dismissal lost its command identity: %s", response)
	}
	m.handleSlashCommand("/theme")
	for i := 0; i < 3; i++ {
		m.handlePanelKey(tea.Key{Code: tea.KeyDown})
	}
	if handled, cmd := m.handlePanelKey(tea.Key{Code: tea.KeyEnter}); !handled || cmd == nil {
		t.Fatal("scheme selection did not request a repaint")
	}
	if got := readCycle196Settings(t, home)["colorScheme"]; got != "dark" {
		t.Fatalf("selected scheme = %v, want dark", got)
	}
	if got := mdrender.CurrentColorScheme(); got != "dark" {
		t.Fatalf("selected markdown scheme = %q, want dark", got)
	}
}

// TestSlashThemeArgument pins multiword names, persistence and visible repaint.
func TestSlashThemeArgument(t *testing.T) {
	for _, scheme := range palette.SchemeNameList() {
		t.Run(scheme, func(t *testing.T) {
			m, home := slashThemeModel(t)
			m.conversation.response = append(m.conversation.response, transcript.UserPromptRow("Theme repaint sentinel"))
			if handled, cmd := m.handleSlashCommand("/theme " + scheme); !handled || cmd == nil {
				t.Fatal("scheme argument did not request an immediate repaint")
			}
			stored := readCycle196Settings(t, home)
			if stored["colorScheme"] != scheme || stored["unrelated"] != "preserved" {
				t.Fatalf("settings after /theme = %#v", stored)
			}
			if got := mdrender.CurrentColorScheme(); got != scheme || m.viewport.colorScheme != scheme {
				t.Fatalf("live scheme = %q / %q, want %q", got, m.viewport.colorScheme, scheme)
			}
			colors, _ := palette.SchemeByName(scheme)
			if !strings.Contains(m.conversation.response[0], palette.SeqWith(colors.UserFg, "1")) {
				t.Fatalf("existing prompt did not repaint: %q", m.conversation.response[0])
			}
			view := m.View().Content
			if !strings.Contains(ansi.Strip(view), "Color scheme set to "+scheme) {
				t.Fatalf("confirmation missing from rendered view: %q", view)
			}
		})
	}
}

// TestSlashThemeCanonicalName checks the argument's case and edge whitespace.
func TestSlashThemeCanonicalName(t *testing.T) {
	m, home := slashThemeModel(t)
	m.handleSlashCommand("/theme   TOKYO NIGHT  ")
	if got := readCycle196Settings(t, home)["colorScheme"]; got != "tokyo night" {
		t.Fatalf("persisted scheme = %v, want canonical tokyo night", got)
	}
}

// TestSlashThemeUnknown leaves the current scheme and settings untouched.
func TestSlashThemeUnknown(t *testing.T) {
	m, home := slashThemeModel(t)
	before := readCycle196Settings(t, home)
	if handled, cmd := m.handleSlashCommand("/theme NOT A SCHEME"); !handled || cmd != nil {
		t.Fatal("unknown scheme was not consumed without repaint")
	}
	if got := readCycle196Settings(t, home); !reflect.DeepEqual(got, before) {
		t.Fatalf("invalid theme changed settings from %#v to %#v", before, got)
	}
	if got, _ := palette.CurrentScheme(); got != "light" || m.viewport.colorScheme != "light" || mdrender.CurrentColorScheme() != "light" {
		t.Fatalf("invalid theme changed live scheme to %q / %q / %q", got, m.viewport.colorScheme, mdrender.CurrentColorScheme())
	}
	view := ansi.Strip(m.View().Content)
	want := "Unknown color scheme \"NOT A SCHEME\" (available: " + strings.Join(palette.SchemeNameList(), ", ") + ")"
	if !strings.Contains(strings.Join(m.conversation.response, "\n"), "NOT A SCHEME") || !strings.Contains(view, "Unknown color scheme") {
		t.Fatalf("unknown scheme feedback missing from view: %q; want %q", view, want)
	}
	if got := ansi.Strip(strings.Join(m.conversation.response, "\n")); !strings.Contains(got, want) {
		t.Fatalf("unknown scheme diagnostic = %q, want %q", got, want)
	}
}

// TestSlashThemeSaveFailure never reports success or applies an unpersisted theme.
func TestSlashThemeSaveFailure(t *testing.T) {
	m, _ := slashThemeModel(t)
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTIGRAVITY_HOME", blocked)
	if handled, cmd := m.handleSlashCommand("/theme dark"); !handled || cmd != nil {
		t.Fatal("failed persistence was not consumed without repaint")
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Failed to save color scheme:") || strings.Contains(view, "Color scheme set to dark") {
		t.Fatalf("save failure not reported accurately in rendered view: %s", view)
	}
	if m.viewport.colorScheme != "light" || mdrender.CurrentColorScheme() != "light" {
		t.Fatal("save failure changed the live theme")
	}
}
