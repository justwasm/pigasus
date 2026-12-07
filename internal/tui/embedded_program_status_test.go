package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/ui/terminalapp"
	"github.com/justwasm/pigasus/internal/ui/views/programstatus"
)

// TestEmbeddedProgramStatusIndicators checks real roots in the shared tab chrome.
func TestEmbeddedProgramStatusIndicators(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	t.Setenv(programstatus.EnvOSC7501, "on")
	host := terminalapp.NewModel(nil, terminalapp.Options{})
	host.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	roots := make([]*EmbeddedModel, 0, 2)
	for _, id := range []string{"first", "second"} {
		embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(embedded.Close)
		roots = append(roots, embedded)
		if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: id, Title: id, Status: "idle", Model: embedded.RootModel}); err != nil {
			t.Fatal(err)
		}
	}
	roots[0].conversation.streaming = true
	roots[1].display.lastTurnOutcome = tea.ProgramStateDone
	view := host.View()
	top := ansi.Strip(strings.Split(view.Content, "\n")[0])
	if !strings.Contains(top, "first ◌") || !strings.Contains(top, "second •") || !strings.Contains(top, "done") {
		t.Fatalf("real agent status missing from chrome: %q", top)
	}
	if view.ProgramStatus == nil || view.ProgramStatus.State != tea.ProgramStateDone {
		t.Fatalf("active status not propagated to outer terminal: %+v", view.ProgramStatus)
	}
	roots[0].conversation.streaming = false
	roots[0].display.lastTurnOutcome = tea.ProgramStateError
	top = ansi.Strip(strings.Split(host.View().Content, "\n")[0])
	if !strings.Contains(top, "first × ×") {
		t.Fatalf("background completion not rendered: %q", top)
	}
	t.Setenv(programstatus.EnvOSC7501, "off")
	view = host.View()
	top = ansi.Strip(strings.Split(view.Content, "\n")[0])
	if strings.Contains(top, "first × ×") || strings.Contains(top, "second •") || view.ProgramStatus != nil {
		t.Fatalf("disabled reports still rendered: %q / %+v", top, view.ProgramStatus)
	}
}
