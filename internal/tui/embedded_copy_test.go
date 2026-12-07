package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// workbenchCopyModel hosts the real composer with the entry host's one-row chrome.
func workbenchCopyModel(t *testing.T, text string) (*terminalapp.Model, *RootModel) {
	t.Helper()
	cycle196TestHome(t, map[string]any{})
	embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(embedded.Close)
	root := embedded.RootModel
	root.prompt.input.SetValue(text)
	host := terminalapp.NewModel(nil, terminalapp.Options{})
	t.Cleanup(host.CloseAll)
	host.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: "agent", Title: "Copy agent", Model: root}); err != nil {
		t.Fatal(err)
	}
	return host, root
}

// TestEmbeddedWorkbenchCopiesSelectedText waits for a copy key; mouse events
// alone must preserve the clipboard, even for a nonempty highlighted selection.
func TestEmbeddedWorkbenchCopiesSelectedText(t *testing.T) {
	for _, tc := range []struct {
		name, text, want, highlight string
		startX, endX, endRow        int
	}{
		{"forward", "hello world", "hello", "hello", 2, 7, 0},
		{"reverse", "hello world", "hello", "hello", 7, 2, 0},
		{"unicode", "你好 world", "你好", "你好", 2, 6, 0},
		{"multiline", "hello\nworld", "hello\nworld", "hello", 2, 7, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, root := workbenchCopyModel(t, tc.text)
			writes := recordClipboard(t)
			y := root.prompt.promptScreenY + 1
			host.Update(tea.MouseClickMsg{X: tc.startX, Y: y, Button: tea.MouseLeft})
			host.Update(tea.MouseMotionMsg{X: tc.endX, Y: y + tc.endRow})
			if len(*writes) != 0 {
				t.Fatalf("unfinished drag changed clipboard: %q", *writes)
			}
			_, cmd := host.Update(tea.MouseReleaseMsg{X: tc.endX, Y: y + tc.endRow, Button: tea.MouseLeft})
			if cmd != nil || len(*writes) != 0 {
				t.Fatalf("mouse release copied without a key: command=%v writes=%q", cmd != nil, *writes)
			}
			_, cmd = host.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
			if !reflect.DeepEqual(*writes, []string{tc.want}) {
				t.Fatalf("Ctrl+C clipboard writes = %q, want [%q]", *writes, tc.want)
			}
			assertWorkbenchClipboardCommand(t, cmd, tc.want)
			if frame := host.View().Content; !strings.Contains(frame, "\x1b[7m"+tc.highlight) {
				t.Fatalf("copied selection lost its rendered highlight: %q", frame)
			}
			if got := root.prompt.input.Value(); got != tc.text {
				t.Fatalf("copy edited composer to %q, want %q", got, tc.text)
			}
		})
	}
}

// TestEmbeddedWorkbenchCtrlCopyInVim keeps selection copy ahead of Vim editing.
func TestEmbeddedWorkbenchCtrlCopyInVim(t *testing.T) {
	host, root := workbenchCopyModel(t, "hello world")
	root.SetVimMode(true)
	writes := recordClipboard(t)
	root.prompt.BeginSelection(0)
	root.prompt.DragSelection(5)
	root.prompt.EndSelection(5, true)
	_, cmd := host.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	assertWorkbenchClipboardCommand(t, cmd, "hello")
	if !reflect.DeepEqual(*writes, []string{"hello"}) {
		t.Fatalf("Ctrl+C clipboard writes = %q, want [hello]", *writes)
	}
	if root.display.exitConfirm || root.ComposerValue() != "hello world" {
		t.Fatal("copy armed exit confirmation or edited the composer")
	}
	if frame := host.View().Content; !strings.Contains(frame, "\x1b[7mhello") || !strings.Contains(frame, "Copied 5 characters") {
		t.Fatalf("missing copied highlight or notice: %q", frame)
	}
}

// TestEmbeddedWorkbenchClickDoesNotCopy excludes empty and cancelled selections.
func TestEmbeddedWorkbenchClickDoesNotCopy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		endX   int
		button tea.MouseButton
	}{
		{"click", 2, tea.MouseLeft},
		{"cancelled", 7, tea.MouseRight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, root := workbenchCopyModel(t, "hello world")
			writes := recordClipboard(t)
			y := root.prompt.promptScreenY + 1
			host.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
			host.Update(tea.MouseMotionMsg{X: tc.endX, Y: y})
			_, cmd := host.Update(tea.MouseReleaseMsg{X: tc.endX, Y: y, Button: tc.button})
			if cmd != nil || len(*writes) != 0 {
				t.Fatalf("empty/cancelled selection copied: cmd=%v writes=%q", cmd != nil, *writes)
			}
		})
	}
}

// assertWorkbenchClipboardCommand checks that the host did not scope away OSC52.
func assertWorkbenchClipboardCommand(t *testing.T, cmd tea.Cmd, want string) {
	t.Helper()
	if cmd == nil {
		t.Fatal("copy produced no terminal clipboard command")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("copy command must include clipboard output and notice expiry, got %#v", batch)
	}
	if got, expected := batch[0](), tea.SetClipboard(want)(); !reflect.DeepEqual(got, expected) {
		t.Fatalf("host clipboard command = %#v, want %#v", got, expected)
	}
}

// TestEmbeddedWorkbenchCopiesOnlyOnKeyPress excludes key-up events reported by
// enhanced keyboards: releasing C must neither copy nor masquerade as a press.
func TestEmbeddedWorkbenchCopiesOnlyOnKeyPress(t *testing.T) {
	host, root := workbenchCopyModel(t, "hello world")
	writes := recordClipboard(t)
	y := root.prompt.promptScreenY + 1
	host.Update(tea.MouseClickMsg{X: 2, Y: y, Button: tea.MouseLeft})
	host.Update(tea.MouseMotionMsg{X: 7, Y: y})
	host.Update(tea.MouseReleaseMsg{X: 7, Y: y, Button: tea.MouseLeft})
	_, cmd := host.Update(tea.KeyReleaseMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd != nil || len(*writes) != 0 {
		t.Fatalf("key release copied: command=%v writes=%q", cmd != nil, *writes)
	}
	_, cmd = host.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	assertWorkbenchClipboardCommand(t, cmd, "hello")
	host.Update(tea.KeyReleaseMsg{Code: 'c', Mod: tea.ModCtrl})
	host.Update(tea.KeyReleaseMsg{Code: 'c'})
	if !reflect.DeepEqual(*writes, []string{"hello"}) {
		t.Fatalf("press/release writes = %q, want [hello]", *writes)
	}
	if got := root.prompt.input.Value(); got != "hello world" {
		t.Fatalf("key-up edited composer to %q", got)
	}
	if frame := host.View().Content; !strings.Contains(frame, "\x1b[7mhello") {
		t.Fatalf("key-up changed the rendered selection: %q", frame)
	}
}
