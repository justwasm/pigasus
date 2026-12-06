package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/core/wirelog"
	"github.com/justwasm/pigasus/internal/ui/panelregistry"
	"github.com/justwasm/pigasus/internal/ui/tuilib"
)

// TestRequestsPerformanceThroughHost pins the actual host frame and Enter path.
func TestRequestsPerformanceThroughHost(t *testing.T) {
	previous := wirelog.Shared()
	store := wirelog.New(4)
	wirelog.SetShared(store)
	t.Cleanup(func() { wirelog.SetShared(previous) })
	store.Add(wirelog.Record{
		Method: "POST", Path: "/responses", Status: 200,
		Duration: 3 * time.Second, TTFB: 10 * time.Millisecond,
		FirstToken: time.Second, CompletionTokens: 100,
	})
	m := mkPanel(panelregistry.None, "", 0)
	m.viewport.width, m.viewport.height = 140, 60
	if !m.openSlashPanelArgs("logs", "requests") {
		t.Fatal("Requests did not open")
	}
	frame := m.View().Content
	if !strings.Contains(frame, tuilib.TabBarActiveOpen+"Requests") {
		t.Fatalf("Requests is not active:\n%s", frame)
	}
	plain := ansi.Strip(frame)
	for _, want := range []string{"TTFT avg 1.00 s", "P95 1.00 s", "~50.0 tok/s", "weighted (n=1)", "not conversation-filtered"} {
		if !strings.Contains(plain, want) {
			t.Errorf("host performance missing %q:\n%s", want, plain)
		}
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	plain = ansi.Strip(m.View().Content)
	for _, want := range []string{"first model output", "provider completion tokens / (took - TTFT)", "10 ms (HTTP headers; not TTFT)"} {
		if !strings.Contains(plain, want) {
			t.Errorf("exchange reader missing %q:\n%s", want, plain)
		}
	}
}
