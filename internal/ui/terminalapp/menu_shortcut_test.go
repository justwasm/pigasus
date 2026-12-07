package terminalapp

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestAltMReachesChildSession keeps the alternate-send chord out of host chrome.
func TestAltMReachesChildSession(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		name := "PTY"
		if hosted {
			name = "agent"
		}
		t.Run(name, func(t *testing.T) {
			backend := newFakeBackend()
			host := NewModel(backend, Options{})
			host.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			probe := &probeModel{name: "agent"}
			terminalID := ""
			if hosted {
				if _, err := host.AddHostedTab(HostedTab{ID: "agent", Title: "agent", Model: probe}); err != nil {
					t.Fatal(err)
				}
			} else {
				info, err := host.CreateInitialSession()
				if err != nil {
					t.Fatal(err)
				}
				terminalID = info.TerminalID
			}
			host.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModAlt, Text: "m"})
			frame := ansi.Strip(host.View().Content)
			if host.MenuOpen() || strings.Contains(frame, "Terminal Menu") {
				t.Fatalf("Alt+M opened menu: %s", frame)
			}
			if hosted {
				if len(probe.keys) != 1 || probe.keys[0] != "m" {
					t.Fatalf("agent received %v, want the forwarded m key", probe.keys)
				}
			} else if got := backend.writtenBytes(terminalID); !bytes.Equal(got, []byte("\x1bm")) {
				t.Fatalf("PTY received %q, want ESC m", got)
			}
			host.Update(tea.KeyPressMsg{Code: tea.KeyF10})
			if !host.MenuOpen() || !strings.Contains(ansi.Strip(host.View().Content), "Terminal Menu") {
				t.Fatal("F10 failed to render menu")
			}
			if hosted && len(probe.keys) != 1 {
				t.Fatalf("F10 leaked to agent: %v", probe.keys)
			}
			if !hosted && !bytes.Equal(backend.writtenBytes(terminalID), []byte("\x1bm")) {
				t.Fatal("F10 leaked to PTY")
			}
		})
	}
}
