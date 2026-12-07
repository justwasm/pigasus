package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	subagentquestions "github.com/justwasm/pigasus/internal/app/subagent/questions"
	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/ui/views/askquestion"
)

// TestAskQuestionModel_OwnsManagerAndPanel pins the ownership move: the
// pending-question manager and its picker hang off AskQuestionModel.
func TestAskQuestionModel_OwnsManagerAndPanel(t *testing.T) {
	m := diffTestModel()
	if m.askQuestion.manager != nil || m.askQuestion.panel != nil {
		t.Fatal("questions exist before construction")
	}
	m.askQuestion.manager = subagentquestions.NewManager(false)
	m.askQuestion.panel = m.newSubAgentQuestionPanel()
	if m.askQuestion.manager == nil || m.askQuestion.panel == nil {
		t.Fatal("the model did not keep the manager and panel")
	}
	if m.askQuestion.panel.Active() {
		t.Fatal("fresh picker is active")
	}
}

func testKeyPress(k string, code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{
		Code: code,
		Text: k,
	}
}

func TestAskQuestion_TUIInteraction_SingleSelect_KeyboardFlow(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	replyCh := make(chan []askquestion.Response, 1)

	// Send askQuestionOpenMsg
	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{
			{
				Question: "Which database?",
				Options:  []string{"PostgreSQL", "SQLite", "MySQL"},
			},
		},
		replyCh: replyCh,
	})

	if !m.askQuestion.Active() {
		t.Fatal("expected askQuestion to be active in input area")
	}

	// Verify view replaces composer
	body, _ := m.viewBody(nil)
	if !strings.Contains(body, "Which database?") {
		t.Fatalf("expected question in viewBody, got:\n%s", body)
	}
	if !strings.Contains(body, "PostgreSQL") || !strings.Contains(body, "SQLite") {
		t.Fatalf("expected options in viewBody, got:\n%s", body)
	}

	// Press '2' (SQLite)
	m.Update(testKeyPress("2", '2'))

	select {
	case resps := <-replyCh:
		if len(resps) != 1 {
			t.Fatalf("expected 1 response, got %d", len(resps))
		}
		if resps[0].FormattedAnswer() != "SQLite" {
			t.Errorf("got %q, want SQLite", resps[0].FormattedAnswer())
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reply")
	}

	if m.askQuestion.Active() {
		t.Error("expected askQuestion to be inactive after submission")
	}
}

func TestAskQuestion_TUIInteraction_MultiSelect_SpaceAndEnter(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	replyCh := make(chan []askquestion.Response, 1)

	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{
			{
				Question:      "Select tools",
				Options:       []string{"Git", "Docker", "Node"},
				IsMultiSelect: true,
			},
		},
		replyCh: replyCh,
	})

	if !m.askQuestion.Active() {
		t.Fatal("expected askQuestion to be active")
	}

	// Press '1' to toggle Git, and '3' to toggle Node
	m.Update(testKeyPress("1", '1'))
	m.Update(testKeyPress("3", '3'))

	// Press Enter to submit
	m.Update(testKeyPress("enter", tea.KeyEnter))

	select {
	case resps := <-replyCh:
		if len(resps) != 1 {
			t.Fatalf("expected 1 response, got %d", len(resps))
		}
		ans := resps[0].FormattedAnswer()
		if ans != "Git, Node" {
			t.Errorf("got %q, want 'Git, Node'", ans)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reply")
	}
}

func TestAskQuestion_TUIInteraction_WriteIn(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	replyCh := make(chan []askquestion.Response, 1)

	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{
			{
				Question: "Pick color",
				Options:  []string{"Red", "Blue"},
			},
		},
		replyCh: replyCh,
	})

	// Press '3' to jump to Write-in
	m.Update(testKeyPress("3", '3'))

	// Type "Magenta"
	for _, ch := range "Magenta" {
		m.Update(testKeyPress(string(ch), ch))
	}

	// Hit enter to submit write-in
	m.Update(testKeyPress("enter", tea.KeyEnter))

	select {
	case resps := <-replyCh:
		if len(resps) != 1 {
			t.Fatalf("expected 1 response, got %d", len(resps))
		}
		if resps[0].FormattedAnswer() != "Magenta" {
			t.Errorf("got %q, want Magenta", resps[0].FormattedAnswer())
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reply")
	}
}

func TestAskQuestion_TUIInteraction_EscSkips(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	replyCh := make(chan []askquestion.Response, 1)

	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{
			{
				Question: "Optional question",
				Options:  []string{"Yes", "No"},
			},
		},
		replyCh: replyCh,
	})

	// Hit Esc to skip
	m.Update(testKeyPress("esc", tea.KeyEsc))

	select {
	case resps := <-replyCh:
		if len(resps) != 1 {
			t.Fatalf("expected 1 response, got %d", len(resps))
		}
		if !resps[0].Skipped || resps[0].FormattedAnswer() != "User Skipped" {
			t.Errorf("got %+v, want User Skipped", resps[0])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reply")
	}
}

// TestAskQuestion_HidesTheComposerCursor pins the view contract: while
// the question form replaces the composer on option rows the real terminal
// cursor is hidden, and when typing a custom write-in answer the hardware
// cursor tracks the write-in editing position (for IME composition).
func TestAskQuestion_HidesTheComposerCursor(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	replyCh := make(chan []askquestion.Response, 1)
	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{{
			Question: "Which database?",
			Options:  []string{"PostgreSQL", "SQLite"},
		}},
		replyCh: replyCh,
	})

	if v := m.View(); v.Cursor != nil {
		t.Fatalf("cursor = %+v, want nil while the question replaces the composer", v.Cursor)
	}
	if m.isViewCacheValid() {
		t.Error("the view cache is valid while the question is active")
	}

	m.Update(testKeyPress("3", '3')) // write-in row
	v := m.View()
	if v.Cursor == nil {
		t.Fatal("cursor = nil in the write-in state, want hardware cursor tracking write-in position")
	}
	startX := v.Cursor.Position.X
	if startX != 2 {
		t.Fatalf("write-in cursor X = %d, want 2", startX)
	}
	m.Update(testKeyPress("a", 'a'))
	m.Update(testKeyPress("b", 'b'))
	v2 := m.View()
	if v2.Cursor == nil || v2.Cursor.Position.X != startX+2 {
		t.Fatalf("write-in cursor after typing 'ab' = %+v, want X=%d", v2.Cursor, startX+2)
	}
}

// TestAskQuestion_PasteGoesToWriteIn pins the paste route: PasteMsg
// reaches the write-in textarea and never the hidden composer.
func TestAskQuestion_PasteGoesToWriteIn(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	replyCh := make(chan []askquestion.Response, 1)
	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{{
			Question: "Pick a colour",
			Options:  []string{"Red", "Blue"},
		}},
		replyCh: replyCh,
	})

	m.Update(testKeyPress("3", '3')) // write-in row
	m.Update(tea.PasteMsg{Content: "hello"})

	if got := m.prompt.input.Value(); got != "" {
		t.Fatalf("the hidden composer received the paste: %q", got)
	}

	m.Update(testKeyPress("enter", tea.KeyEnter))
	select {
	case resps := <-replyCh:
		if len(resps) != 1 || resps[0].FormattedAnswer() != "hello" {
			t.Errorf("responses = %+v, want hello", resps)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the pasted answer")
	}
}

// TestAskQuestion_CtrlCPreservesAnsweredQuestions pins the dismissal
// path: Ctrl+C keeps the answers already given and marks the rest
// skipped instead of reporting every question as skipped.
func TestAskQuestion_CtrlCPreservesAnsweredQuestions(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	replyCh := make(chan []askquestion.Response, 1)
	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{
			{Question: "One?", Options: []string{"A", "B"}},
			{Question: "Two?", Options: []string{"C", "D"}},
		},
		replyCh: replyCh,
	})

	m.Update(testKeyPress("1", '1')) // answer Q1 = A, advance to Q2
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))

	select {
	case resps := <-replyCh:
		if len(resps) != 2 {
			t.Fatalf("responses = %d, want 2", len(resps))
		}
		if got := resps[0].FormattedAnswer(); got != "A" {
			t.Errorf("Q1 = %q, want A", got)
		}
		if !resps[1].Skipped {
			t.Errorf("Q2 = %+v, want skipped", resps[1])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the cancelled form")
	}
	if m.askQuestion.Active() {
		t.Error("the question form is still active after Ctrl+C")
	}
}

// TestAskQuestion_ResizeUpdatesTheFormWidth pins that a terminal resize
// reaches the question model instead of leaving the old layout behind.
func TestAskQuestion_ResizeUpdatesTheFormWidth(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	replyCh := make(chan []askquestion.Response, 1)
	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{{
			Question: "Which database?",
			Options:  []string{"PostgreSQL", "SQLite"},
		}},
		replyCh: replyCh,
	})

	if got := m.askQuestion.model.Width(); got != 80 {
		t.Fatalf("width = %d, want 80", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if got := m.askQuestion.model.Width(); got != 120 {
		t.Errorf("width after resize = %d, want 120", got)
	}
}

// TestAskQuestion_SecondRequestDismissesTheFirst pins that a second
// ask_question cannot orphan the first caller: the open form is
// dismissed with its partial answers and the new one takes over.
func TestAskQuestion_SecondRequestDismissesTheFirst(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	firstCh := make(chan []askquestion.Response, 1)
	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{
			{Question: "One?", Options: []string{"A", "B"}},
			{Question: "Two?", Options: []string{"C", "D"}},
		},
		replyCh: firstCh,
	})
	m.Update(testKeyPress("1", '1')) // answer Q1 = A

	secondCh := make(chan []askquestion.Response, 1)
	m.Update(askQuestionOpenMsg{
		questions: []askquestion.Question{{Question: "Three?", Options: []string{"E", "F"}}},
		replyCh:   secondCh,
	})

	select {
	case resps := <-firstCh:
		if len(resps) != 2 || resps[0].FormattedAnswer() != "A" || !resps[1].Skipped {
			t.Errorf("the dismissed form returned %+v, want A + skipped", resps)
		}
	default:
		t.Fatal("the first caller was orphaned")
	}
	if !m.askQuestion.Active() {
		t.Error("the second question is not active")
	}
}

// TestSubagentQuestion_WriteInHardwareCursor verifies that typing a custom
// write-in answer in the subagent question panel exposes the hardware cursor
// at the write-in textarea's editing position (for IME composition).
func TestSubagentQuestion_WriteInHardwareCursor(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.askQuestion.manager.Enqueue("subagent-1", "Which port?", []string{"8080", "9090"})
	m.askQuestion.panel.SetScope("subagent-1")
	m.askQuestion.panel.Toggle()

	if !m.askQuestion.panel.Active() {
		t.Fatal("expected subagent question panel to be active")
	}
	if v := m.View(); v.Cursor != nil {
		t.Fatalf("cursor = %+v, want nil while navigating options", v.Cursor)
	}

	// Move option cursor past the 2 options to the Write-in row and press 'e' to activate inline write-in.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	m.Update(testKeyPress("e", 'e'))

	if !m.askQuestion.panel.WriteInActive() {
		t.Fatal("expected subagent question write-in to be active")
	}
	v := m.View()
	if v.Cursor == nil {
		t.Fatal("cursor = nil in subagent write-in state, want hardware cursor")
	}
	startX := v.Cursor.Position.X
	if startX != 6 {
		t.Fatalf("subagent write-in cursor X = %d, want 6", startX)
	}
	m.Update(testKeyPress("3", '3'))
	m.Update(testKeyPress("0", '0'))
	v2 := m.View()
	if v2.Cursor == nil || v2.Cursor.Position.X != startX+2 {
		t.Fatalf("subagent write-in cursor after typing '30' = %+v, want X=%d", v2.Cursor, startX+2)
	}
}

// TestAskQuestion_ExpiredCancelKeepsSuccessor pins cancellation to the request
// that emitted it, even when another question opened before delivery.
func TestAskQuestion_ExpiredCancelKeepsSuccessor(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	events := make(chan tea.Msg, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := askThroughProgram(ctx, func(msg tea.Msg) { events <- msg }, []askquestion.Question{{Question: "Expired?", Options: []string{"A", "B"}}})
		done <- err
	}()
	select {
	case msg := <-events:
		m.Update(msg)
	case <-time.After(time.Second):
		t.Fatal("first question did not open")
	}
	cancel()
	var expired tea.Msg
	select {
	case expired = <-events:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not reach sender")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not release caller")
	}
	m.Update(expired)
	if view := m.View().Content; strings.Contains(view, "Expired?") {
		t.Fatalf("matching cancellation left form visible:\n%s", view)
	}
	successor := make(chan []askquestion.Response, 1)
	m.Update(askQuestionOpenMsg{questions: []askquestion.Question{{Question: "Successor?", Options: []string{"C", "D"}}}, replyCh: successor})
	m.Update(expired)
	if view := m.View().Content; !strings.Contains(view, "Successor?") || strings.Contains(view, "Expired?") {
		t.Fatalf("delayed cancellation changed successor view:\n%s", view)
	}
	m.Update(testKeyPress("2", '2'))
	select {
	case responses := <-successor:
		if len(responses) != 1 || responses[0].FormattedAnswer() != "D" {
			t.Fatalf("successor response = %#v", responses)
		}
	case <-time.After(time.Second):
		t.Fatal("successor was dismissed by an expired cancellation")
	}
}

// TestTurnInteractionHost_NoSenderRetainsHeadlessCancellation prevents a
// program-less and sender-less host from hanging an interaction.
func TestTurnInteractionHost_NoSenderRetainsHeadlessCancellation(t *testing.T) {
	for _, model := range []*RootModel{nil, {}} {
		answer, err := model.turnInteractionHost().Ask(context.Background(), interaction.Request{Kind: interaction.KindQuestion, Questions: []interaction.Question{{Prompt: "No host?"}}})
		if err != nil || !answer.Cancelled {
			t.Fatalf("headless answer = %#v, err = %v", answer, err)
		}
	}
}

// TestTurnInteractionHost_ResolvesSenderWhenAsked covers tools registered before
// either a standalone program or embedding host attaches its message sink.
func TestTurnInteractionHost_ResolvesSenderWhenAsked(t *testing.T) {
	m := newRootModelForSubagentQuestion(t)
	m.tasks.ctrl.SetOnChange(nil)
	m.tasks.ctrl.Close()
	t.Cleanup(func() {
		m.tasks.ctrl.SetOnChange(nil)
		m.tasks.ctrl.Close()
	})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	host := m.turnInteractionHost()
	m.turn.SetSend(func(msg tea.Msg) {
		m.Update(msg)
		if !strings.Contains(m.View().Content, "Attached later?") {
			t.Fatal("late-attached sender did not render the question")
		}
		m.Update(testKeyPress("2", '2'))
	})
	request := interaction.Request{Kind: interaction.KindQuestion, Questions: []interaction.Question{{Prompt: "Attached later?", Options: []string{"A", "B"}}}}
	answer, err := host.Ask(context.Background(), request)
	if err != nil || answer.Cancelled || len(answer.Answers) != 1 || answer.Answers[0] != "B" {
		t.Fatalf("late-attached answer = %#v, err = %v", answer, err)
	}
	m.turn.SetSend(nil)
	answer, err = host.Ask(context.Background(), request)
	if err != nil || !answer.Cancelled {
		t.Fatalf("detached answer = %#v, err = %v", answer, err)
	}
}
