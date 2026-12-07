package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
	"github.com/justwasm/pigasus/internal/ui/views/statusline"
)

// TestComposerCopyNotice checks the rendered bottom row in both entry hosts.
func TestComposerCopyNotice(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		for _, tc := range []struct {
			name, text, notice string
		}{
			{"ascii", "hello world!", "Copied 12 characters"},
			{"unicode", "你好🌍", "Copied 3 characters"},
			{"multiline", "hi\n世界", "Copied 5 characters"},
		} {
			name := "plain/" + tc.name
			if hosted {
				name = "workbench/" + tc.name
			}
			t.Run(name, func(t *testing.T) {
				host, root := workbenchCopyModel(t, tc.text)
				var model tea.Model = host
				if !hosted {
					model = root
				}
				writes := recordClipboard(t)
				root.prompt.BeginSelection(0)
				root.prompt.DragSelection(len(tc.text))
				root.prompt.EndSelection(len(tc.text), true)
				if frame := model.View().Content; strings.Contains(frame, "Copied ") {
					t.Fatalf("selection alone showed a copy notice: %q", frame)
				}
				model.Update(tea.KeyReleaseMsg{Code: 'c', Mod: tea.ModCtrl})
				if len(*writes) != 0 || strings.Contains(model.View().Content, "Copied ") {
					t.Fatal("key release copied or showed a copy notice")
				}
				_, cmd := model.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
				assertWorkbenchClipboardCommand(t, cmd, tc.text)
				if len(*writes) != 1 || (*writes)[0] != tc.text {
					t.Fatalf("clipboard writes = %q, want [%q]", *writes, tc.text)
				}
				lines := strings.Split(ansi.Strip(model.View().Content), "\n")
				if bottom := strings.TrimSpace(lines[len(lines)-1]); bottom != tc.notice {
					t.Fatalf("bottom row = %q, want %q", bottom, tc.notice)
				}
				if root.display.exitConfirm || root.ComposerValue() != tc.text {
					t.Fatal("copy armed exit confirmation or edited the composer")
				}
			})
		}
	}
}

// TestComposerCopyNoticeExpiry restores a custom footer and ignores stale timers.
func TestComposerCopyNoticeExpiry(t *testing.T) {
	host, root := workbenchCopyModel(t, "hello")
	root.statusLine.cfg = statusline.Config{Enabled: true, Command: "unused-test-command"}
	root.statusLine.EnsureExternalState().SetRendered("CUSTOM-FOOTER", nil)
	root.prompt.BeginSelection(0)
	root.prompt.DragSelection(5)
	root.prompt.EndSelection(5, true)
	recordClipboard(t)
	key := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	host.Update(key)
	oldGeneration := root.display.transientNoticeGen
	_, cmd := host.Update(key)
	batch := cmd().(tea.BatchMsg)
	host.Update(terminalapp.HostedMsg{ID: "agent", Msg: copyNoticeExpiredMsg{generation: oldGeneration}})
	if frame := host.View().Content; !strings.Contains(frame, "Copied 5 characters") || strings.Contains(frame, "CUSTOM-FOOTER") {
		t.Fatalf("stale timer removed the new notice or exposed the custom footer: %q", frame)
	}
	// Run the actual timer command, including the host's owner scoping.
	host.Update(batch[1]())
	if frame := host.View().Content; strings.Contains(frame, "Copied ") || !strings.Contains(frame, "CUSTOM-FOOTER") {
		t.Fatalf("notice did not expire back to custom footer: %q", frame)
	}
}

// TestComposerCopyNoticeExpiresDuringLogin keeps modal input ownership from eating timers.
func TestComposerCopyNoticeExpiresDuringLogin(t *testing.T) {
	host, root := workbenchCopyModel(t, "hello")
	recordClipboard(t)
	root.prompt.BeginSelection(0)
	root.prompt.DragSelection(5)
	root.prompt.EndSelection(5, true)
	host.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	root.auth.Begin()
	root.auth.login.Width, root.auth.login.Height = 100, 29
	host.Update(terminalapp.HostedMsg{ID: "agent", Msg: copyNoticeExpiredMsg{generation: root.display.transientNoticeGen}})
	if !root.auth.Active() {
		t.Fatal("notice timer dismissed the login dialog")
	}
	host.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	frame := host.View().Content
	if root.auth.Active() || strings.Contains(frame, "Copied ") {
		t.Fatalf("login consumed notice expiry or failed to dismiss: %q", frame)
	}
}

// TestComposerCopyNoticeYieldsToExitConfirmation keeps the exit warning visible.
func TestComposerCopyNoticeYieldsToExitConfirmation(t *testing.T) {
	host, root := workbenchCopyModel(t, "hello")
	recordClipboard(t)
	root.prompt.BeginSelection(0)
	root.prompt.DragSelection(5)
	root.prompt.EndSelection(5, true)
	key := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	host.Update(key)
	host.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	host.Update(key)
	frame := ansi.Strip(host.View().Content)
	if !root.display.exitConfirm || !strings.Contains(frame, "press ctrl+c again to exit") || strings.Contains(frame, "Copied ") {
		t.Fatalf("copy notice hid exit confirmation: %q", frame)
	}
}
