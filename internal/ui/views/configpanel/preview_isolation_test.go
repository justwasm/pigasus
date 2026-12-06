package configpanel

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/justwasm/pigasus/palette"
)

// TestColorSchemePreviewReachesTheChrome pins that the preview is not
// confined to the card beside the options.
//
// 【一手】 agy 1.5.25 changelog: "Improved `/theme` so navigating options
// live-previews the hovered color scheme across the entire CLI without
// saving to disk and restores the previous scheme when you press `Esc`."
//
// The chrome is the host's, so the panel's job is to ask for it on every
// move: the seam must see the hovered scheme. The card is still drawn
// from the same hovered scheme by BuildPreviewLines, and both must move.
//
// This replaces the 1.5.18 regression test (`46_scheme_chrome_fixed`)
// that pinned the opposite: the chrome staying on the committed scheme
// while only the card moved. 1.5.25 changed that behaviour.
func TestColorSchemePreviewReachesTheChrome(t *testing.T) {
	testHome(t, map[string]any{"colorScheme": "light"})

	var applied []string
	p := New(Seams{ApplyTheme: func(scheme string) tea.Cmd {
		applied = append(applied, scheme)
		return nil
	}})
	p.SetCursor(rowIndex(t, p, "Color Scheme"))
	p.HandleKey(tea.Key{Code: tea.KeyEnter})
	if !p.SubmenuOpen() {
		t.Fatal("expected the submenu to be open")
	}

	// Walk from "light" (index 1) to "dark" (index 4).
	for i := 0; i < 3; i++ {
		p.HandleKey(tea.Key{Code: tea.KeyDown})
	}

	if len(applied) != 3 {
		t.Fatalf("each move must ask the host to repaint, got %v", applied)
	}
	if applied[len(applied)-1] != "dark" {
		t.Fatalf("the last preview = %q, want %q", applied[len(applied)-1], "dark")
	}

	// The card itself must still take the hovered scheme, or the preview
	// would be invisible inside the panel that owns it.
	if !strings.Contains(p.cardBytes(t), palette.Schemes["dark"].Border.Seq(false)) {
		t.Error("the preview card did not take the hovered scheme's border colour")
	}
}

// cardBytes is the panel's Color Scheme card as it renders now.
func (p *Panel) cardBytes(t *testing.T) string {
	t.Helper()
	row := p.Rows()[rowIndex(t, p, "Color Scheme")]
	return strings.Join(p.colorSchemePreviewLines(row, p.rawDisplayValue(row)), "\n")
}
