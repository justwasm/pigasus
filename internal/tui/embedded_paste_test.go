package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// TestEmbeddedWorkbenchPaste checks all text paste routes in the actual hosted composer.
func TestEmbeddedWorkbenchPaste(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  tea.Msg
	}{
		{"super-v", tea.KeyPressMsg{Code: 'v', Mod: tea.ModSuper}},
		{"ctrl-v", tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl}},
		{"bracketed", tea.PasteMsg{Content: "粘贴-first\r\nsecond-line"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cycle196TestHome(t, map[string]any{})
			withClipboard(t, func() string { return "粘贴-first\r\nsecond-line" })
			embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(embedded.Close)
			embedded.prompt.input.SetValue("existing-")
			embedded.prompt.input.CursorEnd()
			host := terminalapp.NewModel(nil, terminalapp.Options{})
			host.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: "agent", Title: "Paste agent", Model: embedded}); err != nil {
				t.Fatal(err)
			}

			host.Update(tc.msg)
			view := host.View()
			childView := embedded.View()
			if view.KeyboardEnhancements != childView.KeyboardEnhancements || view.DisableBracketedPasteMode != childView.DisableBracketedPasteMode {
				t.Fatal("host changed the composer's keyboard or bracketed-paste protocol settings")
			}
			frame := ansi.Strip(view.Content)
			for _, want := range []string{"Paste agent", "existing-粘贴-first", "second-line"} {
				if !strings.Contains(frame, want) {
					t.Fatalf("hosted frame missing %q after %s:\n%s", want, tc.name, frame)
				}
			}
			if got := embedded.prompt.input.Value(); got != "existing-粘贴-first\nsecond-line" {
				t.Fatalf("composer = %q; paste must insert once and normalize CRLF", got)
			}
			if embedded.conversation.streaming || len(embedded.conversation.response) != 0 {
				t.Fatal("paste submitted a turn instead of leaving a draft")
			}
		})
	}
}
