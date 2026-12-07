package terminalapp

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// pasteProbe records concrete messages and returns a command for pasted content.
type pasteProbe struct {
	messages []tea.Msg
}

// Init starts the probe without a background command.
func (p *pasteProbe) Init() tea.Cmd { return nil }

// Update records input and exposes whether the host preserves paste commands.
func (p *pasteProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	p.messages = append(p.messages, msg)
	if paste, ok := msg.(tea.PasteMsg); ok {
		return p, func() tea.Msg { return pasteResult(paste.Content) }
	}
	return p, nil
}

// View renders an inert hosted body.
func (p *pasteProbe) View() tea.View { return tea.NewView("paste probe") }

type pasteResult string

// TestHostedPasteMessagesReachActiveTab pins paste delivery and clipboard-response transparency.
func TestHostedPasteMessagesReachActiveTab(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  tea.Msg
	}{
		{"bracketed", tea.PasteMsg{Content: "粘贴\nsecond line"}},
		{"empty-media-probe", tea.PasteMsg{}},
		{"clipboard-response", tea.ClipboardMsg{Content: "clipboard response", Selection: 'c'}},
		{"super-v", tea.KeyPressMsg{Code: 'v', Mod: tea.ModSuper}},
		{"super-c-release", tea.KeyReleaseMsg{Code: 'c', Mod: tea.ModSuper}},
		{"alt-n-release", tea.KeyReleaseMsg{Code: 'n', Mod: tea.ModAlt}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := tc.msg
			m := NewModel(nil, Options{})
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
			inactive, active := &pasteProbe{}, &pasteProbe{}
			for _, tab := range []HostedTab{{ID: "inactive", Model: inactive}, {ID: "active", Model: active}} {
				if _, err := m.AddHostedTab(tab); err != nil {
					t.Fatal(err)
				}
			}
			inactive.messages, active.messages = nil, nil
			_, cmd := m.Update(msg)
			if !reflect.DeepEqual(active.messages, []tea.Msg{msg}) {
				t.Fatalf("active tab received %#v, want %#v", active.messages, msg)
			}
			if len(inactive.messages) != 0 {
				t.Fatalf("paste leaked to inactive tab: %#v", inactive.messages)
			}
			if paste, ok := msg.(tea.PasteMsg); ok {
				if cmd == nil {
					t.Fatal("host discarded the hosted paste command")
				}
				m.Update(cmd())
				if got := active.messages[len(active.messages)-1]; got != pasteResult(paste.Content) {
					t.Fatalf("paste command delivered %#v, want %q", got, paste.Content)
				}
			}
		})
	}
}

// TestShellPasteKeepsBracketedEncoding pins the existing PTY paste route.
func TestShellPasteKeepsBracketedEncoding(t *testing.T) {
	backend := newFakeBackend()
	m := NewModel(backend, Options{Cwd: t.TempDir()})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	session, err := m.CreateInitialSession()
	if err != nil {
		t.Fatal(err)
	}
	probe := &pasteProbe{}
	if _, err := m.AddHostedTab(HostedTab{ID: "agent", Model: probe}); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt})
	probe.messages = nil
	m.Update(tea.PasteMsg{Content: "echo 粘贴\nnext"})
	var output strings.Builder
	for _, data := range backend.sessions[session.TerminalID].writes {
		output.Write(data)
	}
	if got, want := output.String(), "\x1b[200~echo 粘贴\nnext\x1b[201~"; got != want {
		t.Fatalf("PTY paste = %q, want %q", got, want)
	}
	if len(probe.messages) != 0 {
		t.Fatalf("shell paste reached hosted tab: %#v", probe.messages)
	}
}
