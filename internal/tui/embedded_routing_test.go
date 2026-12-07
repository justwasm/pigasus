package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
	"github.com/justwasm/pigasus/internal/ui/toolsteps"
)

func TestEmbeddedWorkbench_TwoTabsKeepStreamingAndCompletionWithOwner(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	host := terminalapp.NewModel(nil, terminalapp.Options{})
	host.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	events := make(chan terminalapp.HostedMsg, 32)
	roots := make([]*RootModel, 2)
	engines := make([]*gatedEmbeddedEngine, 2)
	for i, id := range []string{"first", "second"} {
		root := newRootModel(nil, "", "test-model", "", t.TempDir(), true)
		// These tests drive only turn/editor events, not the shared task registry.
		root.tasks.ctrl.SetOnChange(nil)
		root.tasks.ctrl.Close()
		engine := &gatedEmbeddedEngine{frames: make(chan agentlink.Frame)}
		root.turn.SetEngine(engine)
		embedded := &EmbeddedModel{RootModel: root}
		embedded.SetSend(func(msg tea.Msg) { events <- terminalapp.HostedMsg{ID: id, Msg: msg} })
		if _, err := host.AddHostedTab(terminalapp.HostedTab{ID: id, Title: id, Model: embedded}); err != nil {
			t.Fatal(err)
		}
		roots[i], engines[i] = root, engine
		t.Cleanup(func() {
			if engine.frames != nil {
				close(engine.frames)
			}
		})
	}

	focus := func(index int) {
		host.Update(tea.KeyPressMsg{Code: rune('1' + index), Mod: tea.ModAlt})
	}
	start := func(index int) <-chan tea.Msg {
		t.Helper()
		focus(index)
		roots[index].prompt.input.SetValue("prompt-" + []string{"first", "second"}[index])
		_, cmd := host.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("submit did not return a turn command")
		}
		batch, ok := cmd().(tea.BatchMsg)
		if !ok || len(batch) == 0 {
			t.Fatal("submit did not return its stream command batch")
		}
		// startModelTurn puts the stream first; credential refresh and spinner
		// commands are unrelated to this deterministic frame-routing check.
		completed := make(chan tea.Msg, 1)
		go func() { completed <- batch[0]() }()
		return completed
	}
	firstDone := start(0)
	secondDone := start(1)

	applyText := func(index int, text string) {
		t.Helper()
		select {
		case engines[index].frames <- agentlink.Frame{Kind: agentlink.KindText, Text: text}:
		case <-time.After(2 * time.Second):
			t.Fatal("turn did not consume text frame")
		}
		select {
		case event := <-events:
			if event.ID != []string{"first", "second"}[index] {
				t.Fatalf("stream frame belongs to %q, want tab %d", event.ID, index)
			}
			if _, cmd := host.Update(event); cmd != nil {
				host.Update(cmd())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("embedded stream did not reach its host")
		}
	}
	assertFrame := func(want, absent string) {
		t.Helper()
		frame := ansi.Strip(host.View().Content)
		if !strings.Contains(frame, want) || strings.Contains(frame, absent) {
			t.Fatalf("frame should contain %q but not %q:\n%s", want, absent, frame)
		}
	}

	applyText(0, "FIRST-LIVE")
	applyText(1, "SECOND-LIVE")
	assertFrame("SECOND-LIVE", "FIRST-LIVE")
	focus(0)
	assertFrame("FIRST-LIVE", "SECOND-LIVE")
	applyText(1, "-BACKGROUND")
	assertFrame("FIRST-LIVE", "SECOND-LIVE")
	focus(1)
	assertFrame("SECOND-LIVE-BACKGROUND", "FIRST-LIVE")

	// The first command finishes while the second tab owns focus. Its final
	// authoritative reply must still replace only the first tab's live text.
	engines[0].frames <- agentlink.Frame{Kind: agentlink.KindResult, Result: &agentlink.Result{Reply: "FIRST-FINAL"}}
	close(engines[0].frames)
	engines[0].frames = nil
	select {
	case msg := <-firstDone:
		event, ok := msg.(terminalapp.HostedMsg)
		if !ok || event.ID != "first" {
			t.Fatalf("first completion lost owner: %#v", msg)
		}
		if _, ok := event.Msg.(toolsteps.TurnDoneMsg); !ok {
			t.Fatalf("first command returned %T", event.Msg)
		}
		host.Update(event)
	case <-time.After(2 * time.Second):
		t.Fatal("first turn did not complete")
	}
	assertFrame("SECOND-LIVE-BACKGROUND", "FIRST-FINAL")
	focus(0)
	assertFrame("FIRST-FINAL", "SECOND-LIVE")
	if roots[0].conversation.streaming || !roots[1].conversation.streaming {
		t.Fatal("completion changed the wrong tab's streaming lifecycle")
	}

	close(engines[1].frames)
	engines[1].frames = nil
	select {
	case msg := <-secondDone:
		host.Update(msg)
	case <-time.After(2 * time.Second):
		t.Fatal("second turn did not complete")
	}
	assertFrame("FIRST-FINAL", "SECOND-LIVE")
	focus(1)
	assertFrame("SECOND-LIVE-BACKGROUND", "FIRST-FINAL")
}
