package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

// embeddedQuestionEngine asks through the actual turn context before exposing frames.
type embeddedQuestionEngine struct {
	prompt  string
	answers chan interaction.Answer
	frames  chan agentlink.Frame
}

// Turn exercises the interaction host installed by the normal or Thinker turn path.
func (e *embeddedQuestionEngine) Turn(ctx context.Context, _ agentturn.Turn) (<-chan agentlink.Frame, error) {
	host := interaction.HostFrom(ctx)
	if host == nil {
		return nil, errNoInteractiveHost
	}
	answer, err := host.Ask(ctx, interaction.Request{Kind: interaction.KindQuestion,
		Questions: []interaction.Question{{Prompt: e.prompt, Options: []string{"Tea", "Coffee"}}}})
	e.answers <- answer
	return e.frames, err
}

// Close satisfies the controlled engine lifecycle.
func (e *embeddedQuestionEngine) Close() error { return nil }

// embeddedQuestionWorkbench keeps asynchronous child messages owned by their tab.
type embeddedQuestionWorkbench struct {
	host    *terminalapp.Model
	events  chan terminalapp.HostedMsg
	roots   []*RootModel
	engines []*embeddedQuestionEngine
}

// newEmbeddedQuestionWorkbench builds two program-less children in a real workbench.
func newEmbeddedQuestionWorkbench(t *testing.T) *embeddedQuestionWorkbench {
	t.Helper()
	cycle196TestHome(t, map[string]any{})
	w := &embeddedQuestionWorkbench{events: make(chan terminalapp.HostedMsg, 32)}
	w.host = terminalapp.NewModel(nil, terminalapp.Options{})
	w.host.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	for _, id := range []string{"first", "second"} {
		root := newRootModel(nil, "", "test-model", "", t.TempDir(), true)
		root.tasks.ctrl.SetOnChange(nil)
		root.tasks.ctrl.Close()
		t.Cleanup(func() {
			root.tasks.ctrl.SetOnChange(nil)
			root.tasks.ctrl.Close()
			root.turn.CancelTurn()
		})
		engine := &embeddedQuestionEngine{prompt: id + " drink?", answers: make(chan interaction.Answer, 1), frames: make(chan agentlink.Frame, 4)}
		root.turn.SetEngine(engine)
		child := &EmbeddedModel{RootModel: root}
		child.SetSend(func(msg tea.Msg) { w.events <- terminalapp.HostedMsg{ID: id, Msg: msg} })
		if _, err := w.host.AddHostedTab(terminalapp.HostedTab{ID: id, Title: id, Model: child}); err != nil {
			t.Fatal(err)
		}
		if root.turn.Program() != nil {
			t.Fatal("embedded child owns a program")
		}
		w.roots = append(w.roots, root)
		w.engines = append(w.engines, engine)
	}
	return w
}

// focus switches tabs through the workbench's real key handler.
func (w *embeddedQuestionWorkbench) focus(index int) {
	w.host.Update(tea.KeyPressMsg{Code: rune('1' + index), Mod: tea.ModAlt})
}

// assertView checks the rendered host frame, not just a child's model state.
func (w *embeddedQuestionWorkbench) assertView(t *testing.T, want, absent string) {
	t.Helper()
	frame := ansi.Strip(w.host.View().Content)
	if !strings.Contains(frame, want) || strings.Contains(frame, absent) {
		t.Fatalf("frame must contain %q but not %q:\n%s", want, absent, frame)
	}
}

// applyEvent waits for one real asynchronous message and routes it via the host.
func (w *embeddedQuestionWorkbench) applyEvent(t *testing.T, owner string) {
	t.Helper()
	select {
	case event := <-w.events:
		if event.ID != owner {
			t.Fatalf("event belongs to %q, want %q", event.ID, owner)
		}
		w.host.Update(event)
	case <-time.After(2 * time.Second):
		t.Fatal("embedded event did not reach host")
	}
}

// start submits through the host and runs only the controlled stream command.
func (w *embeddedQuestionWorkbench) start(t *testing.T, index int) <-chan tea.Msg {
	t.Helper()
	w.focus(index)
	w.roots[index].prompt.input.SetValue("choose a drink")
	_, cmd := w.host.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("submit did not return a command")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("submit did not return stream batch")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- batch[0]() }()
	return done
}

// finish consumes the owner-tagged terminal result once the engine is released.
func (w *embeddedQuestionWorkbench) finish(t *testing.T, done <-chan tea.Msg, owner string) {
	t.Helper()
	select {
	case msg := <-done:
		event, ok := msg.(terminalapp.HostedMsg)
		if !ok || event.ID != owner {
			t.Fatalf("completion lost owner: %#v", msg)
		}
		w.host.Update(event)
	case <-time.After(2 * time.Second):
		t.Fatal("controlled question turn did not finish")
	}
}

// assertAnswer observes the engine's actual interaction result.
func (w *embeddedQuestionWorkbench) assertAnswer(t *testing.T, index int, want string, cancelled bool) {
	t.Helper()
	select {
	case answer := <-w.engines[index].answers:
		if answer.Cancelled != cancelled || len(answer.Answers) != 1 || answer.Answers[0] != want {
			t.Fatalf("engine answer = %#v, want %q cancelled=%v", answer, want, cancelled)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("engine did not receive its question answer")
	}
}

func TestEmbeddedWorkbench_QuestionAnswersStayWithOwningTurn(t *testing.T) {
	w := newEmbeddedQuestionWorkbench(t)
	firstDone := w.start(t, 0)
	w.applyEvent(t, "first")
	w.assertView(t, "first drink?", "second drink?")
	secondDone := w.start(t, 1)
	w.applyEvent(t, "second")
	w.assertView(t, "second drink?", "first drink?")
	w.focus(0)
	w.assertView(t, "first drink?", "second drink?")
	w.host.Update(testKeyPress("2", '2'))
	w.assertAnswer(t, 0, "Coffee", false)
	w.focus(1)
	w.assertView(t, "second drink?", "first drink?")
	w.host.Update(testKeyPress("1", '1'))
	w.assertAnswer(t, 1, "Tea", false)
	for i, done := range []<-chan tea.Msg{firstDone, secondDone} {
		close(w.engines[i].frames)
		w.finish(t, done, []string{"first", "second"}[i])
	}
}

func TestEmbeddedWorkbench_QuestionCancellationStaysWithOwningTurn(t *testing.T) {
	w := newEmbeddedQuestionWorkbench(t)
	done := w.start(t, 0)
	w.applyEvent(t, "first")
	w.focus(1)
	w.assertView(t, "second", "first drink?")
	w.focus(0)
	w.assertView(t, "first drink?", "second drink?")
	w.host.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	w.assertAnswer(t, 0, "User Skipped", true)
	close(w.engines[0].frames)
	w.finish(t, done, "first")
	if strings.Contains(ansi.Strip(w.host.View().Content), "first drink?") {
		t.Fatal("cancelled question remains in rendered frame")
	}
}

func TestEmbeddedWorkbench_ThinkerQuestionsAndLiveEvents(t *testing.T) {
	w := newEmbeddedQuestionWorkbench(t)
	w.focus(0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		answer string
		err    error
	}
	done := make(chan result, 1)
	progress := make(chan string, 4)
	go func() {
		answer, err := w.roots[0].RunThinkerTaskWithContext(ctx, "choose a drink", func(note string) { progress <- note })
		done <- result{answer: answer, err: err}
	}()
	w.focus(1)
	w.applyEvent(t, "first")
	w.assertView(t, "second", "first drink?")
	w.focus(0)
	w.assertView(t, "first drink?", "second drink?")
	w.host.Update(testKeyPress("2", '2'))
	w.assertAnswer(t, 0, "Coffee", false)
	for _, step := range []struct {
		frame agentlink.Frame
		count int
		text  string
	}{
		{agentlink.Frame{Kind: agentlink.KindThought, Text: "THINKER-THOUGHT"}, 2, "THINKER-THOUGHT"},
		{agentlink.Frame{Kind: agentlink.KindTool, Tool: &agentlink.Tool{Phase: agentlink.ToolStart, Name: "run_command", Args: `{"CommandLine":"echo THINKER-TOOL"}`}}, 1, "echo THINKER-TOOL"},
		{agentlink.Frame{Kind: agentlink.KindText, Text: "THINKER-LIVE"}, 1, "THINKER-LIVE"},
	} {
		w.engines[0].frames <- step.frame
		for range step.count {
			w.applyEvent(t, "first")
		}
		w.assertView(t, step.text, "second drink?")
		select {
		case result := <-done:
			t.Fatalf("Thinker finished before frame stream closed: %#v", result)
		default:
		}
	}
	select {
	case note := <-progress:
		if note == "" {
			t.Fatal("Thinker tool did not produce a progress note")
		}
	case <-time.After(time.Second):
		t.Fatal("Thinker tool did not report progress")
	}
	w.engines[0].frames <- agentlink.Frame{Kind: agentlink.KindResult, Result: &agentlink.Result{Reply: "THINKER-FINAL"}}
	close(w.engines[0].frames)
	select {
	case result := <-done:
		if result.err != nil || result.answer != "THINKER-FINAL" {
			t.Fatalf("Thinker result = %#v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Thinker did not finish")
	}
}

// TestEmbeddedWorkbench_TurnCancellationDismissesOnlyOwner exercises context
// cancellation, not just the form's Escape dismissal, while another tab is focused.
func TestEmbeddedWorkbench_TurnCancellationDismissesOnlyOwner(t *testing.T) {
	w := newEmbeddedQuestionWorkbench(t)
	done := w.start(t, 0)
	w.applyEvent(t, "first")
	w.assertView(t, "first drink?", "second drink?")
	w.focus(1)
	if !w.roots[0].turn.CancelTurn() {
		t.Fatal("question turn was not cancellable")
	}
	w.applyEvent(t, "first")
	w.assertView(t, "second", "first drink?")
	w.focus(0)
	if view := ansi.Strip(w.host.View().Content); strings.Contains(view, "first drink?") {
		t.Fatalf("cancelled form still rendered:\n%s", view)
	}
	select {
	case answer := <-w.engines[0].answers:
		if !answer.Cancelled {
			t.Fatalf("engine answer after turn cancellation = %#v", answer)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not release engine interaction")
	}
	w.finish(t, done, "first")
	close(w.engines[0].frames)
}
