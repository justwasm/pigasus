package tui

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/ui/toolsteps"
)

// gatedEmbeddedEngine leaves completion under the test's control.
type gatedEmbeddedEngine struct {
	frames chan agentlink.Frame
}

// Turn exposes frames without closing the turn until the test releases it.
func (e *gatedEmbeddedEngine) Turn(context.Context, agentturn.Turn) (<-chan agentlink.Frame, error) {
	return e.frames, nil
}

// Close satisfies the turn engine lifecycle.
func (e *gatedEmbeddedEngine) Close() error { return nil }

func TestEmbeddedBridge_StreamsBeforeTurnCompletion(t *testing.T) {
	m := newRootModel(nil, "", "test-model", "", t.TempDir(), true)
	// These tests drive only turn/editor events, not the shared task registry.
	m.tasks.ctrl.SetOnChange(nil)
	m.tasks.ctrl.Close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	engine := &gatedEmbeddedEngine{frames: make(chan agentlink.Frame)}
	m.turn.SetEngine(engine)
	embedded := &EmbeddedModel{RootModel: m}
	messages := make(chan tea.Msg, 16)
	embedded.SetSend(func(msg tea.Msg) { messages <- msg })
	if m.turn.Program() != nil {
		t.Fatal("embedded fixture unexpectedly owns a program")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge := m.newTurnBridge()
	completed := make(chan tea.Msg, 1)
	go func() {
		completed <- bridge.RunTurn(ctx, "test-model", []backend.Message{{Role: "user", Content: "test"}})
	}()
	t.Cleanup(func() {
		if engine.frames != nil {
			close(engine.frames)
		}
	})

	applyFrame := func(frame agentlink.Frame, wantMessages int, wantText string) {
		t.Helper()
		select {
		case engine.frames <- frame:
		case <-time.After(2 * time.Second):
			t.Fatal("engine did not consume frame")
		}
		for range wantMessages {
			select {
			case msg := <-messages:
				if _, cmd := m.Update(msg); cmd != nil {
					m.Update(cmd())
				}
			case <-completed:
				t.Fatal("turn completed before its stream was closed")
			case <-time.After(2 * time.Second):
				t.Fatalf("embedded sink did not receive live %s frame", frame.Kind)
			}
		}
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, wantText) {
			t.Fatalf("live view missing %q before completion:\n%s", wantText, view)
		}
		select {
		case <-completed:
			t.Fatal("turn completed while frame stream is still open")
		default:
		}
	}

	applyFrame(agentlink.Frame{Kind: agentlink.KindThought, Text: "Inspecting the embedded stream"}, 2, "Inspecting the embedded stream")
	applyFrame(agentlink.Frame{Kind: agentlink.KindThought, Text: "\nChecking the next chunk"}, 1, "Checking the next chunk")
	args := `{"CommandLine":"echo streamed-tool"}`
	applyFrame(agentlink.Frame{Kind: agentlink.KindTool, Tool: &agentlink.Tool{Phase: agentlink.ToolStart, Name: "run_command", Args: args}}, 1, "echo streamed-tool")
	m.Update(ctrlKey('o'))
	applyFrame(agentlink.Frame{Kind: agentlink.KindTool, Tool: &agentlink.Tool{Phase: agentlink.ToolEnd, Name: "run_command", Args: args, Result: "streamed-tool-result"}}, 1, "streamed-tool-result")
	applyFrame(agentlink.Frame{Kind: agentlink.KindText, Text: "First live reply"}, 1, "First live reply")
	applyFrame(agentlink.Frame{Kind: agentlink.KindText, Text: " and second chunk"}, 1, "First live reply and second chunk")

	engine.frames <- agentlink.Frame{Kind: agentlink.KindResult, Result: &agentlink.Result{Reply: "First live reply and second chunk"}}
	// The engine needs to close before the bridge can return its final message.
	close(engine.frames)
	engine.frames = nil
	select {
	case msg := <-completed:
		done, ok := msg.(toolsteps.TurnDoneMsg)
		if !ok || done.Reply != "First live reply and second chunk" || len(done.Steps) != 2 {
			t.Fatalf("final message = %#v", msg)
		}
		m.Update(done)
	case <-time.After(2 * time.Second):
		t.Fatal("bridge did not complete after closing the frame stream")
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"First live reply and second chunk", "streamed-tool-result", "Inspecting the embedded stream"} {
		if strings.Count(view, want) != 1 {
			t.Fatalf("final view must contain %q exactly once:\n%s", want, view)
		}
	}
}

func TestEmbeddedBridge_NoHostRetainsBatchResult(t *testing.T) {
	args := `{"CommandLine":"echo batch-tool"}`
	engine := &mockBridgeEngine{frames: []agentlink.Frame{
		{Kind: agentlink.KindThought, Text: "Batch reasoning"},
		{Kind: agentlink.KindTool, Tool: &agentlink.Tool{Phase: agentlink.ToolStart, Name: "run_command", Args: args}},
		{Kind: agentlink.KindTool, Tool: &agentlink.Tool{Phase: agentlink.ToolEnd, Name: "run_command", Args: args, Result: "batch-tool-result"}},
		{Kind: agentlink.KindText, Text: "Batch reply"},
	}}
	m := newRootModel(nil, "", "test-model", "", t.TempDir(), true)
	// These tests drive only turn/editor events, not the shared task registry.
	m.tasks.ctrl.SetOnChange(nil)
	m.tasks.ctrl.Close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m.Update(ctrlKey('o'))
	m.turn.SetEngine(engine)
	msg := m.newTurnBridge().RunTurn(context.Background(), "test-model", nil)
	done, ok := msg.(toolsteps.TurnDoneMsg)
	if !ok || done.Reply != "Batch reply" || done.Reasoning != "Batch reasoning" || len(done.Steps) != 2 {
		t.Fatalf("batch result = %#v", msg)
	}
	if len(m.conversation.response) != 0 {
		t.Fatal("no-host turn unexpectedly rendered live rows")
	}
	m.Update(done)
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Batch reply", "Batch reasoning", "batch-tool-result"} {
		if strings.Count(view, want) != 1 {
			t.Fatalf("batch view must contain %q exactly once:\n%s", want, view)
		}
	}
}

func TestTurnCollector_EmbeddedCompactionAndNotices(t *testing.T) {
	var messages []tea.Msg
	collector := &turnCollector{send: func(msg tea.Msg) { messages = append(messages, msg) }}
	collector.compact(&agentlink.Compact{Phase: agentlink.CompactStart, Reason: "threshold"})
	collector.compact(&agentlink.Compact{Phase: agentlink.CompactEnd, Reason: "threshold", Aborted: true})
	for _, kind := range []agentlink.NoticeKind{
		agentlink.NoticeAutoCont, agentlink.NoticeEligibility, agentlink.NoticeSteerApplied,
		agentlink.NoticeModelRetry, agentlink.NoticeFailover,
	} {
		collector.notice(&agentlink.Notice{Kind: kind, Text: "notice"})
	}
	want := []tea.Msg{compactStartMsg{}, compactEndMsg{}, autoContBannerMsg{}, eligibilityNoticeMsg{}, steerAppliedMsg{}, modelRetryStatusMsg{}, failoverNoticeMsg{}}
	if len(messages) != len(want) {
		t.Fatalf("embedded messages = %d, want %d", len(messages), len(want))
	}
	for i, msg := range messages {
		if reflect.TypeOf(msg) != reflect.TypeOf(want[i]) {
			t.Errorf("message %d = %T, want %T", i, msg, want[i])
		}
	}
}
