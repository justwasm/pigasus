package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// TestEmbeddedWorkbenchHistoryScroll checks the real hosted frame, not just
// scroll offsets: the host cannot provide native scrollback for an inline child.
func TestEmbeddedWorkbenchHistoryScroll(t *testing.T) {
	for _, mode := range []string{"default", "always", "never"} {
		t.Run(mode, func(t *testing.T) {
			seed := map[string]any{}
			if mode != "default" {
				seed["altScreenMode"] = mode
			}
			cycle196TestHome(t, seed)
			embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(embedded.Close)
			for i := 0; i < 80; i++ {
				embedded.conversation.response = append(embedded.conversation.response, fmt.Sprintf("history-row-%02d", i))
			}
			embedded.prompt.input.SetValue("composer-stays-visible")
			host := terminalapp.NewModel(nil, terminalapp.Options{})
			host.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: "agent", Title: "History agent", Model: embedded}); err != nil {
				t.Fatal(err)
			}
			frame := func() string { return embeddedWorkbenchFrame(t, host) }
			bottom := frame()
			if !strings.Contains(bottom, "history-row-79") || strings.Contains(bottom, "history-row-00") {
				t.Fatalf("initial frame is not at latest history:\n%s", bottom)
			}
			wheel := func(button tea.MouseButton) {
				host.Update(tea.MouseWheelMsg{X: 10, Y: 5, Button: button})
			}
			wheel(tea.MouseWheelUp)
			if got := frame(); got == bottom {
				t.Fatal("one wheel-up event did not change the rendered history")
			}
			for i := 0; i < 100; i++ {
				wheel(tea.MouseWheelUp)
				_ = frame()
			}
			if got := frame(); !strings.Contains(got, "history-row-00") || strings.Contains(got, "history-row-79") {
				t.Fatalf("wheel-up did not reach oldest history:\n%s", got)
			}
			for i := 0; i < 100; i++ {
				wheel(tea.MouseWheelDown)
				_ = frame()
			}
			if got := frame(); !strings.Contains(got, "history-row-79") {
				t.Fatalf("wheel-down did not restore latest history:\n%s", got)
			}
			// Changing standalone rendering preferences cannot remove the host's viewport.
			embedded.applyAltScreenLive("never")
			host.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
			pageUp := frame()
			if strings.Contains(pageUp, "history-row-79") {
				t.Fatalf("PageUp did not move away from latest history:\n%s", pageUp)
			}
			host.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
			if got := frame(); got == pageUp {
				t.Fatalf("PageDown did not advance the rendered history:\n%s", got)
			}
			// The scroll indicator changes the row budget away from the bottom,
			// so opposing page keys need not cover exactly the same distance.
			for i := 0; i < 10; i++ {
				host.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
				_ = frame()
			}
			if got := frame(); !strings.Contains(got, "history-row-79") {
				t.Fatalf("PageDown did not reach latest history:\n%s", got)
			}
		})
	}
}

// embeddedWorkbenchFrame checks the fixed host geometry and persistent chrome/composer.
func embeddedWorkbenchFrame(t *testing.T, host *terminalapp.Model) string {
	t.Helper()
	view := host.View()
	lines := strings.Split(view.Content, "\n")
	if !view.AltScreen || len(lines) != 24 {
		t.Fatalf("host frame: AltScreen=%v, rows=%d", view.AltScreen, len(lines))
	}
	for _, line := range lines {
		if width := ansi.StringWidth(line); width != 100 {
			t.Fatalf("host row width = %d, want 100", width)
		}
	}
	plain := ansi.Strip(view.Content)
	for _, want := range []string{"History agent", "composer-stays-visible"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("host frame missing %q:\n%s", want, plain)
		}
	}
	return plain
}

// BenchmarkEmbeddedWorkbenchScroll measures wheel forwarding and full host
// rendering with a warm transcript, including the off-screen history cost.
func BenchmarkEmbeddedWorkbenchScroll(b *testing.B) {
	for _, tc := range []struct {
		name     string
		steps    int
		position string
	}{
		{"short/top", 80, "top"},
		{"long/top", 5000, "top"},
		{"long/middle", 5000, "middle"},
		{"long/tail", 5000, "tail"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			m := warmModel(tc.steps, 4096)
			m.viewport.hosted = true
			host := terminalapp.NewModel(nil, terminalapp.Options{})
			host.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
			if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: "bench", Model: m}); err != nil {
				b.Fatal(err)
			}
			_ = host.View()
			maxScroll := len(m.viewport.rowsView.Rows) - m.viewport.vpRows
			switch tc.position {
			case "middle":
				m.scrollBy(maxScroll / 2)
			case "tail":
				m.scrollBy(maxScroll - 2)
			}
			_ = host.View()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				button := tea.MouseWheelDown
				if i%2 != 0 {
					button = tea.MouseWheelUp
				}
				host.Update(tea.MouseWheelMsg{X: 10, Y: 5, Button: button})
				_ = host.View()
			}
		})
	}
}
