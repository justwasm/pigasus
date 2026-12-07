package terminalapp

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestCloseAllReleasesHostedAndShellTabsExactlyOnce(t *testing.T) {
	backend := newFakeBackend()
	m := NewModel(backend, Options{})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	info, err := m.CreateInitialSession()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.sessions[info.TerminalID].cancel = cancel
	m.sessions[info.TerminalID].streaming = true
	closed := 0
	for _, id := range []string{"first-agent", "second-agent"} {
		_, err := m.AddHostedTab(HostedTab{ID: id, Title: id, Model: &probeModel{name: id}, Close: func() { closed++ }})
		if err != nil {
			t.Fatal(err)
		}
	}
	if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "second-agent") {
		t.Fatalf("active hosted tab not rendered:\n%s", frame)
	}
	m.CloseAll()
	m.CloseAll()
	if closed != 2 {
		t.Fatalf("hosted teardown calls=%d, want 2", closed)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("shell stream was not cancelled")
	}
	if !backend.sessions[info.TerminalID].closed {
		t.Fatal("shell PTY not closed")
	}
	if len(m.hosted) != 0 || len(m.tabOrder) != 0 || len(m.pendingInit) != 0 || len(m.sessions) != 0 || len(m.order) != 0 || m.activeID != "" {
		t.Fatal("host retained closed tabs or initialization commands")
	}
	if frame := ansi.Strip(m.View().Content); strings.Contains(frame, "first-agent") || strings.Contains(frame, "second-agent") {
		t.Fatalf("closed tabs still rendered:\n%s", frame)
	}
}

func TestCloseAllDoesNotReleaseAlreadyClosedHostedTabAgain(t *testing.T) {
	m := NewModel(nil, Options{})
	closed := 0
	for _, id := range []string{"one", "two"} {
		if _, err := m.AddHostedTab(HostedTab{ID: id, Model: &probeModel{name: id}, Close: func() { closed++ }}); err != nil {
			t.Fatal(err)
		}
	}
	m.closeSession("one")
	m.CloseAll()
	m.CloseAll()
	if closed != 2 {
		t.Fatalf("teardown calls=%d, want 2", closed)
	}
}
