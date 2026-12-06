package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/internal/core/wirelog"
	"github.com/justwasm/pigasus/internal/ui/panelregistry"
	"github.com/justwasm/pigasus/internal/ui/tuilib"
)

// TestRequestsEnterAndPrettyThroughHost exercises the same key path as the terminal.
func TestRequestsEnterAndPrettyThroughHost(t *testing.T) {
	previous := wirelog.Shared()
	store := wirelog.New(4)
	wirelog.SetShared(store)
	t.Cleanup(func() { wirelog.SetShared(previous) })
	const body = `{"model":"fixture","input":{"text":"hello"}}`
	store.Add(wirelog.Record{Seq: 7, Method: "POST", Path: "/responses", Status: 200, RequestBody: body})
	m := mkPanel(panelregistry.None, "", 0)
	m.viewport.width, m.viewport.height = 140, 60
	if !m.openSlashPanelArgs("logs", "requests") {
		t.Fatal("Requests did not open")
	}
	m.View()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	frame := m.View().Content
	if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Requests") || strings.Contains(frame, tuilib.TabBarActiveOpen+"Summary") {
		t.Fatalf("Enter changed the active tab:\n%s", frame)
	}
	if plain := ansi.Strip(frame); !strings.Contains(plain, `"model": "fixture",`) || !strings.Contains(plain, "p pretty") {
		t.Fatalf("request reader body or pretty option missing:\n%s", plain)
	}
	for _, key := range []tea.Key{{Code: tea.KeyEnter}, {Code: 'x', Text: "x"}} {
		m.Update(tea.KeyPressMsg(key))
		if got := m.View().Content; got != frame {
			t.Fatalf("unbound reader key changed host frame:\n%s", got)
		}
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'p', Text: "p"}))
	raw := ansi.Strip(m.View().Content)
	if !strings.Contains(raw, body) {
		t.Fatalf("pretty toggle did not restore raw request:\n%s", raw)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'p', Text: "p"}))
	pretty := ansi.Strip(m.View().Content)
	if !strings.Contains(pretty, `"model": "fixture",`) || strings.Contains(pretty, body) {
		t.Fatalf("pretty key did not indent the request:\n%s", pretty)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	frame = m.View().Content
	if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Requests") || strings.Contains(ansi.Strip(frame), "request body") {
		t.Fatalf("Esc did not return to Requests list:\n%s", frame)
	}
}
