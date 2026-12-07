package tui

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/ui/toolsteps"
	"github.com/justwasm/pigasus/internal/ui/views/askquestion"
	"github.com/justwasm/pigasus/internal/ui/views/permissionprompt"
	voiceviews "github.com/justwasm/pigasus/internal/ui/views/voice"
)

// closingEmbeddedEngine keeps a streamed turn alive until its context is cancelled.
type closingEmbeddedEngine struct {
	started   chan context.Context
	closes    atomic.Int32
	closed    chan struct{}
	closeGate <-chan struct{}
}

// Turn exposes a frame before waiting for cancellation of the owning tab.
func (e *closingEmbeddedEngine) Turn(ctx context.Context, _ agentturn.Turn) (<-chan agentlink.Frame, error) {
	frames := make(chan agentlink.Frame, 1)
	frames <- agentlink.Frame{Kind: agentlink.KindText, Text: "stream before close"}
	e.started <- ctx
	go func() { <-ctx.Done(); close(frames) }()
	return frames, nil
}

// Close records ownership teardown independently of per-turn cancellation.
func (e *closingEmbeddedEngine) Close() error {
	e.closes.Add(1)
	if e.closeGate != nil {
		<-e.closeGate
	}
	if e.closed != nil {
		close(e.closed)
	}
	return nil
}

func TestEmbeddedCloseCancelsStreamingTurn(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(embedded.Close)
	m := embedded.RootModel
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	engine := &closingEmbeddedEngine{started: make(chan context.Context, 1), closed: make(chan struct{})}
	m.turn.SetEngine(engine)
	messages := make(chan tea.Msg, 16)
	embedded.SetSend(func(msg tea.Msg) { messages <- msg })
	cmd := m.streamPrompt("test")
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var ctx context.Context
	select {
	case ctx = <-engine.started:
	case <-time.After(2 * time.Second):
		t.Fatal("turn did not start")
	}
	select {
	case msg := <-messages:
		m.Update(msg)
	case <-time.After(2 * time.Second):
		t.Fatal("turn did not stream before close")
	}
	if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "stream before close") {
		t.Fatalf("missing live output before close:\n%s", frame)
	}
	embedded.Close()
	embedded.Close()
	select {
	case <-ctx.Done():
	default:
		t.Fatal("close did not cancel the running turn")
	}
	select {
	case msg := <-done:
		if _, ok := msg.(toolsteps.TurnDoneMsg); !ok {
			t.Fatalf("turn completion = %T", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("streaming command remained blocked after close")
	}
	select {
	case <-engine.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("engine was not reclaimed")
	}
	if n := engine.closes.Load(); n != 1 {
		t.Fatalf("engine closes = %d, want 1", n)
	}
	if m.tasks.ctrl.Subscribed() {
		t.Fatal("task controller retained its subscription")
	}
	embedded.Send(tea.PasteMsg{Content: "late"})
	embedded.SetSend(func(tea.Msg) { t.Error("closed session rebound to host") })
	embedded.Send(tea.PasteMsg{Content: "late after rebind"})
	select {
	case msg := <-messages:
		t.Fatalf("closed session emitted %T", msg)
	default:
	}
}

func TestEmbeddedCloseDismissesQuestionAndKeepsIndependentTasks(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(embedded.Close)
	m := embedded.RootModel
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	reg := taskregistry.New()
	id := reg.Register(&taskregistry.Task{Name: "independent", Kind: taskregistry.KindSubagent, State: taskregistry.StateRunning})
	m.tasks.ctrl.Close()
	m.tasks.ctrl.SetRegistry(reg)
	m.startTasksSubscription()
	cancelCalls := 0
	m.tasks.cancel = func() { cancelCalls++ }
	controlStops := 0
	m.remote.SetControl(func() { controlStops++ }, nil)
	registry := m.ensureSubagentRegistry()
	captureStops := 0
	m.audio.Surface = voiceviews.New(voiceviews.Seams{CancelDictation: func() { captureStops++ }})
	messages := make(chan tea.Msg, 1)
	embedded.SetSend(func(msg tea.Msg) { messages <- msg })
	answered := make(chan []askquestion.Response, 1)
	go func() {
		responses, _ := askThroughProgram(context.Background(), embedded.Send, []askquestion.Question{{Question: "Close this question?", Options: []string{"yes", "no"}}})
		answered <- responses
	}()
	select {
	case msg := <-messages:
		m.Update(msg)
	case <-time.After(2 * time.Second):
		t.Fatal("question did not reach host")
	}
	if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "Close this question?") {
		t.Fatalf("missing active question:\n%s", frame)
	}
	embedded.Close()
	embedded.Close()
	select {
	case responses := <-answered:
		if len(responses) != 1 || !responses[0].Skipped {
			t.Fatalf("question response = %#v", responses)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("question waiter remained blocked after close")
	}
	if m.askQuestion.Active() || m.tasks.ctrl.Subscribed() {
		t.Fatal("question or subscription survived close")
	}
	if controlStops != 1 {
		t.Fatalf("remote-control stops = %d, want 1", controlStops)
	}
	if registry.NotifyParent("independent", "late notification") {
		t.Fatal("closed session retained subagent notification callback")
	}
	if captureStops != 1 || cancelCalls != 1 {
		t.Fatalf("capture stops=%d legacy subscription cancels=%d, want 1 each", captureStops, cancelCalls)
	}
	if reg.CountRunning() != 1 || reg.Get(id).State != taskregistry.StateRunning {
		t.Fatal("closing a tab killed independent background work")
	}
}

// TestEmbeddedCloseDeniesOwnedPermissions covers the intersection of session
// approval isolation and teardown without denying another tab's request.
func TestEmbeddedCloseDeniesOwnedPermissions(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(embedded.Close)
	embedded.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	other := &RootModel{}
	t.Cleanup(other.permissionPrompts().Reset)
	unrelated := other.raisePermissionPrompt(permissionprompt.Request{Command: "other tab"})
	prompts := []*Prompt{
		embedded.raisePermissionPrompt(permissionprompt.Request{Command: "owned active approval"}),
		embedded.raisePermissionPrompt(permissionprompt.Request{Command: "owned queued approval"}),
	}
	if frame := ansi.Strip(embedded.View().Content); !strings.Contains(frame, "owned active approval") {
		t.Fatalf("owned approval was not rendered:\n%s", frame)
	}
	embedded.Close()
	prompts = append(prompts, embedded.raisePermissionPrompt(permissionprompt.Request{Command: "owned late approval"}))
	for _, prompt := range prompts {
		select {
		case result := <-prompt.Done():
			if result.IsApproved() {
				t.Fatal("closing a session approved its pending request")
			}
		case <-time.After(time.Second):
			t.Fatal("closing a session left an approval waiter blocked")
		}
	}
	if embedded.hasActivePermissionPrompt() || embedded.permissionPrompts().QueueLen() != 0 {
		t.Fatal("closed session retained permission state")
	}
	if frame := ansi.Strip(embedded.View().Content); strings.Contains(frame, "owned active approval") || strings.Contains(frame, "owned late approval") {
		t.Fatalf("closed approval still rendered:\n%s", frame)
	}
	if !unrelated.IsOpen() || !strings.Contains(other.permissionPrompts().View(), "other tab") {
		t.Fatal("closing one session dismissed another session's approval")
	}
}

// TestEmbeddedCloseDoesNotWaitForEngineExit models an engine awaiting a UI send.
func TestEmbeddedCloseDoesNotWaitForEngineExit(t *testing.T) {
	cycle196TestHome(t, map[string]any{})
	embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Backend: &fakeClient{}})
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(gate) }) }
	t.Cleanup(unblock)
	engine := &closingEmbeddedEngine{closed: make(chan struct{}), closeGate: gate}
	embedded.turn.SetEngine(engine)
	closed := make(chan struct{})
	go func() { embedded.Close(); embedded.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("tab close blocked waiting for engine exit")
	}
	if embedded.tasks.ctrl.Subscribed() {
		t.Fatal("blocking engine prevented subscription teardown")
	}
	select {
	case <-engine.closed:
		t.Fatal("engine unexpectedly exited before its gate opened")
	default:
	}
	unblock()
	select {
	case <-engine.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("detached engine was not reclaimed")
	}
	if n := engine.closes.Load(); n != 1 {
		t.Fatalf("engine close calls=%d, want 1", n)
	}
}
