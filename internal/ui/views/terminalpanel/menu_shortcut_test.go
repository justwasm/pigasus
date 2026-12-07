package terminalpanel_test

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/ui/views/terminalpanel"
)

// TestMenuShortcutPreservesAltM checks menu rendering and the actual PTY input.
func TestMenuShortcutPreservesAltM(t *testing.T) {
	var input []byte
	panel := terminalpanel.New(24, 100, terminalpanel.Seams{
		PassThroughEsc: true,
		WriteInput:     func(data []byte) error { input = append(input, data...); return nil },
	})
	panel.HandleKey(tea.Key{Code: 'm', Mod: tea.ModAlt, Text: "m"})
	frame := ansi.Strip(panel.Render())
	if panel.MenuOpen() || strings.Contains(frame, "Terminal Menu") {
		t.Fatalf("Alt+M opened menu: %s", frame)
	}
	if !bytes.Equal(input, []byte("\x1bm")) {
		t.Fatalf("PTY received %q, want ESC m", input)
	}
	if strings.Contains(frame, "Alt+M: Menu") || !strings.Contains(frame, "F10: Menu") {
		t.Fatalf("incorrect menu hint: %s", frame)
	}
	panel.HandleKey(tea.Key{Code: tea.KeyF10})
	if !panel.MenuOpen() || !strings.Contains(ansi.Strip(panel.Render()), "Terminal Menu") {
		t.Fatal("F10 failed to render menu")
	}
	if !bytes.Equal(input, []byte("\x1bm")) {
		t.Fatalf("F10 leaked to PTY: %q", input)
	}
}
