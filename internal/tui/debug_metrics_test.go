package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirelog"
	"github.com/justwasm/pigasus/internal/ui/panelregistry"
	"github.com/justwasm/pigasus/internal/ui/views/debugpanel"
)

// TestDebugClientActivityCountsStoredRepliesNotToolOnlyGenerations pins the
// narrower trajectory scope rather than claiming a count of all model calls.
func TestDebugClientActivityCountsStoredRepliesNotToolOnlyGenerations(t *testing.T) {
	m := mkPanel(panelregistry.Debug, "/debug", 0)
	m.setSessionMessages([]backend.Message{
		{Role: "user", Content: "synthetic task"},
		{Role: "assistant", ToolCalls: []backend.ToolCall{{ID: "c1", Name: "synthetic"}}},
		{Role: "tool", ToolCallID: "c1", Content: "synthetic result"},
		{Role: "assistant", Content: "synthetic reply"},
		{Role: "system", Content: "synthetic notification"},
		{Role: "user", Content: "synthetic follow-up"},
	})
	activity := m.debugClientActivity()
	if activity.UserInputs != 2 || activity.ModelReplies != 1 {
		t.Fatalf("activity=%+v, want 2 input records and 1 stored reply record", activity)
	}
}

// TestDebugWireTickRefreshesCompletedExchangeMetadata drives the host's live
// tick and rendered frame with unchanged history and request byte counts.
func TestDebugWireTickRefreshesCompletedExchangeMetadata(t *testing.T) {
	previous := wirelog.Shared()
	store := wirelog.New(2)
	wirelog.SetShared(store)
	t.Cleanup(func() { wirelog.SetShared(previous) })

	m := mkPanel(panelregistry.Debug, "/debug", 0)
	m.viewport.width = 120
	m.viewport.height = 30
	m.setSessionMessages([]backend.Message{{Role: "user", Content: "synthetic task"}})
	m.debugPanel().SetView(debugpanel.ViewWire)
	store.Add(wirelog.Record{RequestBytes: 100, PayloadStats: wirelog.PayloadStats{Protocol: "responses", InputItems: 7, Messages: 7}})
	before := ansi.Strip(m.View().Content)
	if !strings.Contains(before, "Responses input[]: 7 items") {
		t.Fatalf("initial rendered frame lacks builder counts:\n%s", before)
	}
	store.Add(wirelog.Record{RequestBytes: 100, PayloadStats: wirelog.PayloadStats{Protocol: "responses", InputItems: 11, Messages: 11}})
	if _, cmd := m.Update(debugpanel.TickMsg{}); cmd == nil {
		t.Fatal("live refresh did not schedule the next tick")
	}
	after := ansi.Strip(m.View().Content)
	if !strings.Contains(after, "Responses input[]: 11 items") || strings.Contains(after, "Responses input[]: 7 items") {
		t.Fatalf("tick reused old request metrics:\n%s", after)
	}
	store.Add(wirelog.Record{RequestBytes: 100, PayloadStats: wirelog.PayloadStats{Protocol: "openai"}})
	m.Update(debugpanel.TickMsg{})
	after = ansi.Strip(m.View().Content)
	if !strings.Contains(after, "Responses input[]: unavailable") || strings.Contains(after, "Responses input[]: 11 items") {
		t.Fatalf("provider change reused older Responses metrics:\n%s", after)
	}
}
