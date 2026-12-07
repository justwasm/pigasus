package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// TestWorkbenchFactoryScopesAsyncEvents covers tabs opened before and after bind.
func TestWorkbenchFactoryScopesAsyncEvents(t *testing.T) {
	factory := &agentTabFactory{cwd: t.TempDir(), model: "mock-model"}
	first, err := factory.open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(first.Close)
	var messages []tea.Msg
	factory.bind(func(msg tea.Msg) { messages = append(messages, msg) })
	second, err := factory.open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	host := terminalapp.NewModel(nil, terminalapp.Options{})
	host.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	for _, tab := range []terminalapp.HostedTab{first, second} {
		if _, err := host.AddHostedTab(tab); err != nil {
			t.Fatal(err)
		}
	}
	for i, text := range []string{"first-owned-event", "second-owned-event"} {
		factory.pending[i].model.Send(tea.PasteMsg{Content: text})
	}
	if len(messages) != 2 {
		t.Fatalf("factory sink received %d messages, want 2", len(messages))
	}
	for i, msg := range messages {
		owned, ok := msg.(terminalapp.HostedMsg)
		if !ok || owned.ID != []string{first.ID, second.ID}[i] {
			t.Fatalf("factory event %d lost ownership: %#v", i, msg)
		}
		host.Update(msg)
	}
	for i, want := range []string{"first-owned-event", "second-owned-event"} {
		host.Update(tea.KeyPressMsg{Code: rune('1' + i), Mod: tea.ModAlt})
		frame := ansi.Strip(host.View().Content)
		other := []string{"second-owned-event", "first-owned-event"}[i]
		if !strings.Contains(frame, want) || strings.Contains(frame, other) {
			t.Fatalf("tab %d rendered misrouted content:\n%s", i+1, frame)
		}
	}
}
