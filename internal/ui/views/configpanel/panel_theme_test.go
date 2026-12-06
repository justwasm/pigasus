package configpanel

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/justwasm/pigasus/palette"
)

// TestOpenColorScheme clears stale filtering and selects the persisted scheme.
func TestOpenColorScheme(t *testing.T) {
	testHome(t, map[string]any{"colorScheme": "tokyo night"})
	p := New(Seams{})
	p.HandleKey(tea.Key{Text: "not a setting"})
	p.OpenColorScheme()
	if p.Query() != "" || !p.SubmenuOpen() {
		t.Fatal("direct scheme entry did not replace the search with options")
	}
	view := strings.Join(p.Lines(50, 140), "\n")
	plain := stripANSI(view)
	if !strings.Contains(plain, "> tokyo night (current)") || strings.Contains(plain, "Search:") {
		t.Fatalf("direct picker did not select the persisted scheme:\n%s", plain)
	}
	if !strings.Contains(view, palette.TokyoNight.Border.Seq(false)+"╭") {
		t.Fatalf("direct picker omitted the Tokyo Night preview border: %q", view)
	}
	var absent *Panel
	absent.OpenColorScheme()
}
