package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

func TestExecCallback_EditorReturnStaysWithOwningTab(t *testing.T) {
	host := terminalapp.NewModel(nil, terminalapp.Options{})
	host.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	events := make(chan terminalapp.HostedMsg, 1)
	var first *RootModel
	for _, id := range []string{"first", "second"} {
		root := newRootModel(nil, "", "", "", t.TempDir(), true)
		// These tests drive only turn/editor events, not the shared task registry.
		root.tasks.ctrl.SetOnChange(nil)
		root.tasks.ctrl.Close()
		root.prompt.input.SetValue(id + "-draft")
		embedded := &EmbeddedModel{RootModel: root}
		embedded.SetSend(func(msg tea.Msg) { events <- terminalapp.HostedMsg{ID: id, Msg: msg} })
		if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: id, Title: id, Model: embedded}); err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = root
		}
	}
	path := filepath.Join(t.TempDir(), "edited-prompt")
	if err := os.WriteFile(path, []byte("FIRST-EDITED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	callback := first.execCallback(func(err error) tea.Msg {
		return editorFinishedMsg{err: err, tempPath: path}
	})
	// A replacement sink must not steal a subprocess already started by a tab.
	replacement := make(chan tea.Msg, 1)
	first.turn.SetSend(func(msg tea.Msg) { replacement <- msg })
	if msg := callback(nil); msg != nil {
		t.Fatalf("callback returned an unscoped runtime message: %T", msg)
	}
	select {
	case event := <-events:
		if event.ID != "first" {
			t.Fatalf("editor callback belongs to %q, want first", event.ID)
		}
		host.Update(event)
	default:
		t.Fatal("editor callback did not use the originating sink")
	}
	select {
	case msg := <-replacement:
		t.Fatalf("callback used the replacement sink: %T", msg)
	default:
	}
	view := ansi.Strip(host.View().Content)
	if !strings.Contains(view, "second-draft") || strings.Contains(view, "FIRST-EDITED") {
		t.Fatalf("editor callback changed the active tab:\n%s", view)
	}
	host.Update(tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt})
	view = ansi.Strip(host.View().Content)
	if !strings.Contains(view, "FIRST-EDITED") || strings.Contains(view, "first-draft") || strings.Contains(view, "second-draft") {
		t.Fatalf("editor callback did not update only its owner's composer:\n%s", view)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("editor completion failed to remove prompt scratch file: %v", err)
	}
}

func TestExecCallback_NoHostAndNilCallbacks(t *testing.T) {
	root := newRootModel(nil, "", "", "", t.TempDir(), true)
	// These tests drive only turn/editor events, not the shared task registry.
	root.tasks.ctrl.SetOnChange(nil)
	root.tasks.ctrl.Close()
	callback := root.execCallback(func(err error) tea.Msg { return editorFinishedMsg{err: err} })
	if msg, ok := callback(os.ErrPermission).(editorFinishedMsg); !ok || msg.err != os.ErrPermission {
		t.Fatal("no-host callback did not preserve its returned message")
	}
	delivered := make(chan tea.Msg, 1)
	root.turn.SetSend(func(msg tea.Msg) { delivered <- msg })
	if root.execCallback(nil) != nil {
		t.Fatal("nil callback was not preserved")
	}
	if msg := root.execCallback(func(error) tea.Msg { return nil })(nil); msg != nil {
		t.Fatal("nil callback result was not preserved")
	}
	select {
	case msg := <-delivered:
		t.Fatalf("nil callback result delivered %T", msg)
	default:
	}
}
