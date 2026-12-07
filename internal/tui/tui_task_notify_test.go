// tui_task_notify_test.go — cycle 309: the delivery of a background task's
// notification into the turn loop.
//
// The reference tells the model that a background task is over: the
// notification is an agent message, and the agent picks it up and carries
// on. These tests pin the clone's side of that: the notification joins the
// session, reaches the model in the user-content position, and is stored
// as the reference's own system-message step.
package tui

import (
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/app/session/convstore"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
	"github.com/justwasm/pigasus/internal/ui/toolsteps"
)

// TestTheNotifierPutsTheNotificationInTheInbox pins the seam between the
// tools layer and the session: the runtime fires the notification, the
// session's inbox holds it until the next turn.
func TestTheNotifierPutsTheNotificationInTheInbox(t *testing.T) {
	prev := shell.SetTaskNotifier(nil)
	defer shell.SetTaskNotifier(prev)

	m := &RootModel{tasks: TasksModel{ctrl: taskregistry.NewController(nil)}}
	m.installTaskNotifier()

	shell.NotifyTaskForRegistry(m.tasks.reg, shell.TaskNotification{
		TaskID: "conv-1/task-1",
		Body:   "Task id \"conv-1/task-1\" finished with result:",
	})
	if m.tasks.ctrl.Inbox().Len() != 1 {
		t.Fatalf("the inbox holds %d notifications, want 1", m.tasks.ctrl.Inbox().Len())
	}
}

// TestTheNotificationReachesTheModelAsAUserTurn pins the delivery: the
// notification joins the session as a system message and reaches the model
// in the user-content position, without the <USER_REQUEST> envelope the
// reference wraps around what the user typed.
//
// The reference's own lead-in says the message "was not actually sent by
// the user" — which is why it travels where a user message travels.
func TestTheNotificationReachesTheModelAsAUserTurn(t *testing.T) {
	m := &RootModel{tasks: TasksModel{ctrl: taskregistry.NewController(nil)}}
	m.tasks.ctrl.Inbox().Add(taskregistry.TaskNotification{
		TaskID: "conv-1/task-1",
		Body:   "Task id \"conv-1/task-1\" finished with result:",
	})

	msgs := m.prepareStreamTurnMessages()
	if len(msgs) != 1 {
		t.Fatalf("the turn carries %d messages, want 1", len(msgs))
	}
	if msgs[0].Role != "user" {
		t.Errorf("the message's role is %q, want \"user\"", msgs[0].Role)
	}
	if !strings.Contains(msgs[0].Content, "<SYSTEM_MESSAGE>") {
		t.Errorf("the message does not carry the envelope:\n%s", msgs[0].Content)
	}
	if strings.Contains(msgs[0].Content, "<USER_REQUEST>") {
		t.Errorf("the message carries the user envelope:\n%s", msgs[0].Content)
	}
	// The session keeps the notification as a system message: the
	// reference stores it as its own step type.
	if len(m.SessionMessages()) != 1 || m.SessionMessages()[0].Role != "system" {
		t.Fatalf("the session does not keep the notification as a system message: %+v", m.SessionMessages())
	}
}

// TestTheNotificationIsStoredAsASystemNotice pins the trajectory: the
// reference stores a system message under its own step type,
// CORTEX_STEP_TYPE_SYSTEM_MESSAGE = 101.
func TestTheNotificationIsStoredAsASystemNotice(t *testing.T) {
	m := &RootModel{tasks: TasksModel{inbox: agentturn.NewTaskInbox()}}
	m.tasks.inbox.Add(shell.TaskNotification{
		TaskID: "conv-1/task-1",
		Body:   "Task id \"conv-1/task-1\" finished with result:",
	})
	m.drainTaskNotifications()

	steps := convstore.BuildSteps(m.trajectoryFacts())
	if len(steps) != 1 {
		t.Fatalf("the trajectory holds %d steps, want 1", len(steps))
	}
	if steps[0].Type != convstore.StepSystemNotice {
		t.Errorf("the step's type is %d, want %d", steps[0].Type, convstore.StepSystemNotice)
	}
	if !strings.Contains(steps[0].Text, "<SYSTEM_MESSAGE>") {
		t.Errorf("the step does not carry the envelope:\n%s", steps[0].Text)
	}
}

// TestANotificationStartsATurnWhenTheAgentIsIdle: the reference's agent
// picks the message up and carries on with its work — the clone starts a
// turn of its own rather than waiting for the user to type something.
func TestANotificationStartsATurnWhenTheAgentIsIdle(t *testing.T) {
	m := &RootModel{tasks: TasksModel{ctrl: taskregistry.NewController(nil)}}
	m.tasks.ctrl.Inbox().Add(taskregistry.TaskNotification{
		TaskID: "conv-1/task-1",
		Body:   "Task id \"conv-1/task-1\" finished with result:",
	})

	cmd := m.updateTaskNotificationMsg()
	if cmd == nil {
		t.Fatal("an idle agent did not start a turn for the notification")
	}
	if !m.conversation.streaming {
		t.Error("the turn was not marked as running")
	}
	if len(m.SessionMessages()) != 1 {
		t.Fatalf("the session holds %d messages, want 1", len(m.SessionMessages()))
	}
}

// TestANotificationWaitsWhileATurnIsRunning: a turn that is already in
// flight is not interrupted; the notification is delivered by the next one.
func TestANotificationWaitsWhileATurnIsRunning(t *testing.T) {
	m := &RootModel{tasks: TasksModel{ctrl: taskregistry.NewController(nil)}, conversation: ConversationModel{streaming: true}}
	m.tasks.ctrl.Inbox().Add(taskregistry.TaskNotification{
		TaskID: "conv-1/task-1",
		Body:   "Task id \"conv-1/task-1\" finished with result:",
	})

	if cmd := m.updateTaskNotificationMsg(); cmd != nil {
		t.Error("a running turn was interrupted by the notification")
	}
	if m.tasks.ctrl.Inbox().Len() != 1 {
		t.Errorf("the inbox holds %d notifications, want 1", m.tasks.ctrl.Inbox().Len())
	}
}

// TestNotificationDeliveredBeforeUserTurn verifies that task notifications
// are delivered to the session before the user's turn prompt, ensuring the
// model treats the user prompt as the active instruction.
func TestNotificationDeliveredBeforeUserTurn(t *testing.T) {
	m := newSlashModel(t)
	if m.tasks.ctrl == nil {
		m.tasks.ctrl = taskregistry.NewController(nil)
	}
	m.tasks.ctrl.Inbox().Add(taskregistry.TaskNotification{
		TaskID: "conv-1/task-1",
		Body:   "Task id \"conv-1/task-1\" finished with result:\nok",
	})

	m.startModelTurn("what is the current status?")

	if len(m.SessionMessages()) != 2 {
		t.Fatalf("expected 2 session messages (system notification then user prompt), got %d", len(m.SessionMessages()))
	}
	if m.SessionMessages()[0].Role != "system" || !strings.Contains(m.SessionMessages()[0].Content, "conv-1/task-1") {
		t.Errorf("expected session[0] to be task notification system message, got: %+v", m.SessionMessages()[0])
	}
	if m.SessionMessages()[1].Role != "user" || !strings.Contains(m.SessionMessages()[1].Content, "what is the current status?") {
		t.Errorf("expected session[1] to be user prompt, got: %+v", m.SessionMessages()[1])
	}
}

// TestUnappliedSteerPromotedToQueue verifies that mid-stream prompts that were
// buffered as steer instructions but unapplied by turn completion are promoted
// to StreamQueue and executed in the next turn instead of being lost.
func TestUnappliedSteerPromotedToQueue(t *testing.T) {
	m := newSlashModel(t)
	m.session.store.SendingMessages = []string{"unapplied user instruction"}

	m.updateTurnDoneMsg(toolsteps.TurnDoneMsg{Reply: "finished step"})

	if len(m.session.store.SendingMessages) != 0 {
		t.Errorf("expected SendingMessages to be cleared, got: %v", m.session.store.SendingMessages)
	}
	if len(m.session.store.StreamQueue) != 0 {
		t.Errorf("expected StreamQueue to be dequeued for next turn, got: %v", m.session.store.StreamQueue)
	}
	if !m.conversation.streaming {
		t.Errorf("expected next turn to start streaming for the unapplied instruction")
	}
	if len(m.SessionMessages()) == 0 || m.SessionMessages()[len(m.SessionMessages())-1].Content != "unapplied user instruction" {
		t.Errorf("expected unapplied instruction to be active turn prompt, got session: %+v", m.SessionMessages())
	}
}

// TestFlushNextQueued_PicksUpTaskCtrlInbox verifies that flushNextQueued seamlessly
// starts a notification turn when subagent/task notifications arrived into taskCtrl.Inbox()
// during a turn (or after auto-compaction), preventing the agent from stalling into idle.
func TestFlushNextQueued_PicksUpTaskCtrlInbox(t *testing.T) {
	m := newSlashModel(t)
	if m.tasks.ctrl == nil {
		m.tasks.ctrl = taskregistry.NewController(nil)
	}
	m.tasks.ctrl.Inbox().Add(taskregistry.TaskNotification{
		TaskID: "subagent-101",
		Body:   "Subagent subagent-101 completed the translation task",
	})

	cmd := m.flushNextQueued("")
	if cmd == nil {
		t.Fatalf("expected flushNextQueued to return a non-nil Cmd to process taskCtrl.Inbox() notification")
	}
	if !m.conversation.streaming {
		t.Errorf("expected engine to be streaming for notification turn")
	}
}

// TestSubagentNotifyParentWiresToInboxAndWakesTUI verifies that ensureSubagentRegistry
// wires NotifyParent to the session's inbox even on pre-existing registries, and that
// when a subagent finishes and reports to parent, the parent inbox receives it and
// initiates a notification turn.
func TestSubagentNotifyParentWiresToInboxAndWakesTUI(t *testing.T) {
	m := newSlashModel(t)
	if m.tasks.ctrl == nil {
		m.tasks.ctrl = taskregistry.NewController(nil)
	}

	reg := m.ensureSubagentRegistry()
	if reg == nil {
		t.Fatal("expected non-nil registry")
	}

	ok := reg.NotifyParent("child-789", "Weather in Shanghai is 18C, clear sky")
	if !ok {
		t.Fatal("expected NotifyParent to return true when notify handler is installed")
	}

	if !m.hasPendingTaskNotifications() {
		t.Fatal("expected pending task notifications in inbox")
	}

	cmd := m.updateTaskNotificationMsg()
	if cmd == nil {
		t.Fatal("expected updateTaskNotificationMsg to start a notification turn")
	}
	if !m.conversation.streaming {
		t.Error("expected conversation to be streaming for notification turn")
	}

	msgs := m.prepareStreamTurnMessages()
	found := false
	for _, msg := range msgs {
		if strings.Contains(msg.Content, "Weather in Shanghai is 18C, clear sky") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected prepared stream messages to include subagent report, got: %+v", msgs)
	}
}
