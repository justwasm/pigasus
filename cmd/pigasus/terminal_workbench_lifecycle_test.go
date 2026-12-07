package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

func TestWorkbenchFactoryDropsClosedBindings(t *testing.T) {
	for _, bindFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "bind-after-close", true: "bind-before-open"}[bindFirst], func(t *testing.T) {
			factory := &agentTabFactory{cwd: t.TempDir(), model: "mock-model"}
			messages := 0
			send := func(tea.Msg) { messages++ }
			if bindFirst {
				factory.bind(send)
			}
			host := terminalapp.NewModel(nil, terminalapp.Options{})
			for range 8 {
				tab, err := factory.open()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := host.AddHostedTab(tab); err != nil {
					tab.Close()
					t.Fatal(err)
				}
				embedded := factory.pending[0].model
				host.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModAlt})
				tab.Close()
				if len(factory.pending) != 0 {
					t.Fatalf("factory retained %d closed bindings", len(factory.pending))
				}
				factory.bind(send)
				if embedded.Send != nil {
					embedded.Send(tea.PasteMsg{Content: "late event"})
				}
			}
			if messages != 0 {
				t.Fatalf("closed sessions emitted %d messages", messages)
			}
			tab, err := factory.open()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := host.AddHostedTab(tab); err != nil {
				tab.Close()
				t.Fatal(err)
			}
			host.CloseAll()
			if len(factory.pending) != 0 {
				t.Fatal("CloseAll retained a factory binding")
			}
		})
	}
}
