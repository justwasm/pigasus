package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/policy/permissions"
	"github.com/justwasm/pigasus/internal/ui/views/permissionprompt"
)

func TestPermissionPrompt_HostBasicLifecycle(t *testing.T) {
	req := permissionprompt.Request{
		Tool:    "run_command",
		Command: "cargo build --release",
	}

	prompt := NewPrompt(req)
	if !prompt.IsOpen() {
		t.Fatalf("expected prompt to be open initially")
	}

	// Verify request retrieval
	if prompt.Request().CommandStr() != "cargo build --release" {
		t.Errorf("prompt.Request().CommandStr() = %q", prompt.Request().CommandStr())
	}

	// Render view
	view := prompt.View()
	if !strings.Contains(view, "Command") && !strings.Contains(view, "cargo build --release") {
		t.Errorf("view missing tool name:\n%s", view)
	}

	// Resolve with ApproveOnce
	res := permissionprompt.Result{
		Decision: permissionprompt.DecisionApproveOnce,
	}
	prompt.Resolve(res)

	if prompt.IsOpen() {
		t.Errorf("expected prompt to be closed after Resolve")
	}

	// Verify Done channel
	select {
	case got := <-prompt.Done():
		if got.Decision != permissionprompt.DecisionApproveOnce {
			t.Errorf("got decision %v, want ApproveOnce", got.Decision)
		}
	default:
		t.Fatalf("expected result on Done channel")
	}
}

func TestPermissionPrompt_HostWaitContextCancel(t *testing.T) {
	prompt := NewPrompt(permissionprompt.Request{
		Tool: "run_command",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	res, err := prompt.Wait(ctx)
	if err == nil {
		t.Fatalf("expected error from cancelled context")
	}
	if res.Decision != permissionprompt.DecisionDeny {
		t.Errorf("expected DecisionDeny on context cancellation, got %v", res.Decision)
	}
	if prompt.IsOpen() {
		t.Errorf("expected prompt to be closed after cancellation")
	}
}

func TestPermissionPrompt_HostKeyHandling(t *testing.T) {
	prompt := NewPrompt(permissionprompt.Request{
		Tool:    "run_command",
		Command: "git reset --hard",
	})

	// Send 'y'
	res, handled := prompt.HandleKey(tea.Key{Code: 'y', Text: "y"})
	if !handled {
		t.Fatalf("expected 'y' to be handled")
	}
	if res.Decision != permissionprompt.DecisionApproveOnce {
		t.Errorf("res.Decision = %v, want ApproveOnce", res.Decision)
	}

	// Wait should return immediately with the result
	waitRes, err := prompt.Wait(context.Background())
	if err != nil {
		t.Fatalf("unexpected Wait error: %v", err)
	}
	if waitRes.Decision != permissionprompt.DecisionApproveOnce {
		t.Errorf("waitRes = %v, want ApproveOnce", waitRes)
	}
}

func TestPermissionPrompt_StateManagerQueue(t *testing.T) {
	state := NewPermissionPromptState()
	defer state.Reset()

	req1 := permissionprompt.Request{Tool: "tool1", Command: "cmd1"}
	req2 := permissionprompt.Request{Tool: "tool2", Command: "cmd2"}

	p1 := state.Raise(req1)
	p2 := state.Raise(req2)

	if state.Active() != p1 {
		t.Fatalf("expected p1 to be active initially")
	}
	if state.QueueLen() != 1 {
		t.Errorf("expected queue length 1, got %d", state.QueueLen())
	}

	// Approve p1
	state.HandleKey(tea.Key{Code: 'y', Text: "y"})

	if p1.IsOpen() {
		t.Errorf("expected p1 to be closed")
	}

	// p2 should now automatically become active!
	if state.Active() != p2 {
		t.Fatalf("expected p2 to be active after p1 resolved")
	}
	if state.QueueLen() != 0 {
		t.Errorf("expected queue to be empty, got %d", state.QueueLen())
	}

	// Reject p2 with feedback 'd'
	state.HandleKey(tea.Key{Code: 'd', Text: "d"})
	if !p2.Model().IsFeedbackMode() {
		t.Fatalf("expected p2 to be in feedback mode")
	}

	// Type reason
	state.HandleKey(tea.Key{Code: 'o', Text: "o"})
	state.HandleKey(tea.Key{Code: 'k', Text: "k"})
	state.HandleKey(tea.Key{Code: tea.KeyEnter})

	if p2.IsOpen() {
		t.Errorf("expected p2 to be closed after feedback submit")
	}

	res, _ := p2.Model().Result()
	if res.Decision != permissionprompt.DecisionFeedback || res.Feedback != "ok" {
		t.Errorf("p2 result = %v, want feedback 'ok'", res)
	}

	if state.Active() != nil {
		t.Errorf("expected no active prompt after queue empty")
	}
}

func TestPermissionPrompt_RootModelSeams(t *testing.T) {
	m := &RootModel{}

	DefaultPermissionPrompts.Reset()
	defer DefaultPermissionPrompts.Reset()

	if m.hasActivePermissionPrompt() {
		t.Fatalf("expected no active prompt initially")
	}

	p := m.raisePermissionPrompt(permissionprompt.Request{
		Tool:    "write_file",
		Path:    "/tmp/test.go",
		Command: "",
	})

	if !m.hasActivePermissionPrompt() {
		t.Fatalf("expected active prompt after raise")
	}
	if m.activePermissionPrompt() != p {
		t.Errorf("m.activePermissionPrompt() != p")
	}

	// Handle 'n' (deny)
	res, handled := m.handlePermissionKey(tea.Key{Code: 'n', Text: "n"})
	if !handled || res.Decision != permissionprompt.DecisionDeny {
		t.Errorf("res = %v, handled = %v", res, handled)
	}

	if m.hasActivePermissionPrompt() {
		t.Errorf("expected prompt to be closed after deny")
	}
}

// TestPermissionPromptSessionIsolation drives every approval adapter through two
// roots, asserting the rendered frames and the resulting execution decisions.
func TestPermissionPromptSessionIsolation(t *testing.T) {
	for _, adapter := range []string{"local", "acp", "remote"} {
		t.Run(adapter, func(t *testing.T) {
			t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
			t.Setenv("HOME", t.TempDir())
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			roots := []*RootModel{
				newPermissionTestRoot(t),
				newPermissionTestRoot(t),
			}
			commands := []string{"echo session_alpha", "echo session_beta"}
			type outcome struct {
				approved bool
				err      error
			}
			results := make([]chan outcome, len(roots))
			for i, m := range roots {
				// Prime the frame cache before the asynchronous raise.
				_ = m.View()
				results[i] = make(chan outcome, 1)
				request := permissionAdapter(m, adapter, commands[i])
				go func(i int) {
					approved, err := request(ctx)
					results[i] <- outcome{approved, err}
				}(i)
			}
			for i, m := range roots {
				waitForPermissionPrompt(t, m.permissionPrompts())
				frame := plainView(m)
				if !strings.Contains(frame, commands[i]) || strings.Contains(frame, commands[1-i]) {
					t.Fatalf("root %d rendered another session's prompt or lost its own:\n%s", i, frame)
				}
			}
			roots[0].Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
			select {
			case got := <-results[0]:
				if got.err != nil || !got.approved {
					t.Fatalf("first root approval = %+v", got)
				}
			case <-ctx.Done():
				t.Fatal("first root's approval never returned")
			}
			select {
			case got := <-results[1]:
				t.Fatalf("approval leaked to the second session: %+v", got)
			default:
			}
			if frame := plainView(roots[1]); !strings.Contains(frame, commands[1]) {
				t.Fatalf("first approval dismissed the second root's frame:\n%s", frame)
			}
			roots[1].Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
			select {
			case got := <-results[1]:
				if got.err != nil || got.approved {
					t.Fatalf("second root denial = %+v", got)
				}
			case <-ctx.Done():
				t.Fatal("second root's denial never returned")
			}
			for i, m := range roots {
				if frame := plainView(m); strings.Contains(frame, commands[i]) {
					t.Fatalf("resolved prompt still rendered in root %d:\n%s", i, frame)
				}
			}
		})
	}
}

// TestPermissionPromptQueuedCancellation removes cancelled waiters before the
// active prompt advances, rather than promoting a closed modal over the queue.
func TestPermissionPromptQueuedCancellation(t *testing.T) {
	state := NewPermissionPromptState()
	t.Cleanup(state.Reset)
	first := state.Raise(permissionprompt.Request{Command: "first"})
	cancelled := state.Raise(permissionprompt.Request{Command: "cancelled"})
	last := state.Raise(permissionprompt.Request{Command: "last"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := cancelled.Wait(ctx)
	if !errors.Is(err, context.Canceled) || res.IsApproved() {
		t.Fatalf("cancelled waiter = %+v, %v", res, err)
	}
	first.Resolve(permissionprompt.Result{Decision: permissionprompt.DecisionApproveOnce})
	if frame := state.View(); !strings.Contains(frame, "last") || strings.Contains(frame, "cancelled") {
		t.Fatalf("queue did not advance to the live prompt:\n%s", frame)
	}
	state.HandleKey(tea.Key{Code: 'n', Text: "n"})
	if res := <-last.Done(); res.IsApproved() {
		t.Fatalf("last prompt was not denied: %+v", res)
	}
	if state.Active() != nil || state.QueueLen() != 0 {
		t.Fatal("cancelled prompt remained in the queue")
	}
}

// TestPermissionPromptResetDeniesAll exercises reset while both active and
// queued waiters exist, including the callbacks that acquire the state lock.
func TestPermissionPromptResetDeniesAll(t *testing.T) {
	state := NewPermissionPromptState()
	prompts := []*Prompt{
		state.Raise(permissionprompt.Request{Command: "active"}),
		state.Raise(permissionprompt.Request{Command: "queued"}),
	}
	done := make(chan struct{})
	go func() { state.Reset(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Reset deadlocked while resolving prompts")
	}
	for _, p := range prompts {
		if res := <-p.Done(); res.IsApproved() {
			t.Fatalf("Reset approved a pending request: %+v", res)
		}
	}
	if frame := state.View(); frame != "" {
		t.Fatalf("Reset left a prompt on screen: %s", frame)
	}
	state.Reset()
}

// TestPermissionPromptConcurrentCancelRender covers the UI/context boundary:
// cancellation must not race with rendering or modal key input.
func TestPermissionPromptConcurrentCancelRender(t *testing.T) {
	for range 30 {
		state := NewPermissionPromptState()
		p := state.Raise(permissionprompt.Request{Command: "cancel safely"})
		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = p.Wait(ctx) }()
		cancel()
		for range 3 {
			_ = state.Lines(80)
			_ = state.View()
			state.HandleKey(tea.Key{Code: 'n', Text: "n"})
		}
		wg.Wait()
		state.Reset()
	}
}

// permissionAdapter prepares each production adapter before starting a worker,
// leaving only the blocking permission request on the worker goroutine.
func permissionAdapter(m *RootModel, adapter, command string) func(context.Context) (bool, error) {
	switch adapter {
	case "local":
		m.session.policy = &permissions.Policy{Strict: true}
		runner := m.permissionRunnerFor(nil)
		inner := &recordingRunner{}
		runner.inner = inner
		args, _ := json.Marshal(map[string]string{"command": command})
		return func(ctx context.Context) (bool, error) {
			_, err := runner.Run(ctx, backend.ToolCall{Name: "run_command", Arguments: args})
			return len(inner.ran) == 1, err
		}
	case "acp":
		bridge := m.newTurnBridge()
		return func(ctx context.Context) (bool, error) {
			decision, err := bridge.handleACPPermission(ctx, agentturn.PermissionRequest{
				Title: "run_command", RawInput: command,
				Options: []agentturn.PermissionOption{
					{ID: "allow", Name: "Allow Once", Kind: "allow_once"},
					{ID: "deny", Name: "Deny", Kind: "deny"},
				},
			})
			return decision.Approved, err
		}
	default:
		return func(ctx context.Context) (bool, error) {
			answer, err := m.handleRemoteInteraction(ctx, agentturn.RemoteInteraction{
				Kind:     agentturn.RemoteInteractionPermission,
				ToolName: "run_command", Target: command,
			})
			return answer.Allowed, err
		}
	}
}

// TestPermissionPromptStandaloneCompatibility keeps the public helper state
// independent from zero-value root sessions, including direct model decisions.
func TestPermissionPromptStandaloneCompatibility(t *testing.T) {
	DefaultPermissionPrompts.Reset()
	t.Cleanup(DefaultPermissionPrompts.Reset)
	m := &RootModel{}
	standalone := RaisePermissionPrompt(permissionprompt.Request{Command: "standalone"})
	if ActivePermissionPrompt() != standalone || m.hasActivePermissionPrompt() {
		t.Fatal("standalone approval state leaked into a root")
	}
	root := m.raisePermissionPrompt(permissionprompt.Request{Command: "root"})
	t.Cleanup(m.permissionPrompts().Reset)
	HandlePermissionPromptKey(tea.Key{Code: 'y', Text: "y"})
	if got := <-standalone.Done(); !got.IsApproved() || !root.IsOpen() {
		t.Fatalf("standalone approval affected root: %+v", got)
	}
	root.Model().HandleKey(tea.Key{Code: 'n', Text: "n"})
	select {
	case got := <-root.Done():
		if got.IsApproved() {
			t.Fatalf("direct model denial returned approval: %+v", got)
		}
	default:
		t.Fatal("direct model decision did not notify the prompt")
	}
}

// TestPermissionPromptSessionCancelAndQueue pins session-local promotion and
// reset against actual root frames while another session remains pending.
func TestPermissionPromptSessionCancelAndQueue(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	first := newPermissionTestRoot(t)
	other := newPermissionTestRoot(t)
	active := first.raisePermissionPrompt(permissionprompt.Request{Command: "active_alpha"})
	queued := first.raisePermissionPrompt(permissionprompt.Request{Command: "queued_alpha"})
	isolated := other.raisePermissionPrompt(permissionprompt.Request{Command: "isolated_beta"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result, err := active.Wait(ctx); !errors.Is(err, context.Canceled) || result.IsApproved() {
		t.Fatalf("active cancellation = %+v, %v", result, err)
	}
	if frame := plainView(first); !strings.Contains(frame, "queued_alpha") || strings.Contains(frame, "active_alpha") {
		t.Fatalf("cancelled modal blocked the queued prompt:\n%s", frame)
	}
	first.permissionPrompts().Reset()
	if result := <-queued.Done(); result.IsApproved() {
		t.Fatalf("reset approved the queued request: %+v", result)
	}
	if frame := plainView(first); strings.Contains(frame, "queued_alpha") {
		t.Fatalf("reset left queued modal on screen:\n%s", frame)
	}
	if frame := plainView(other); !strings.Contains(frame, "isolated_beta") {
		t.Fatalf("another session's cancellation/reset removed the modal:\n%s", frame)
	}
	other.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if result := <-isolated.Done(); !result.IsApproved() {
		t.Fatalf("other session lost its approval: %+v", result)
	}
}

// newPermissionTestRoot bounds the frame and releases its registry subscription.
func newPermissionTestRoot(t *testing.T) *RootModel {
	t.Helper()
	m := newRootModel(&fakeClient{}, "u@t", "m", "t", "/", true)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	t.Cleanup(m.tasks.ctrl.Close)
	t.Cleanup(m.permissionPrompts().Reset)
	return m
}

// TestPermissionPromptCloseRejectsLateRequests pins the teardown race: a worker
// reaching Raise after close cannot reopen a modal or obtain approval.
func TestPermissionPromptCloseRejectsLateRequests(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	closed := newPermissionTestRoot(t)
	other := newPermissionTestRoot(t)
	active := closed.raisePermissionPrompt(permissionprompt.Request{Command: "closed_active"})
	queued := closed.raisePermissionPrompt(permissionprompt.Request{Command: "closed_queued"})
	isolated := other.raisePermissionPrompt(permissionprompt.Request{Command: "still_pending"})
	closed.permissionPrompts().Close()
	closed.permissionPrompts().Close()
	closed.permissionPrompts().Reset()
	late := closed.raisePermissionPrompt(permissionprompt.Request{
		Command: "late_request",
		Options: []permissionprompt.PermissionOption{{ID: "reject", Title: "Reject", Kind: "deny"}},
	})
	for _, p := range []*Prompt{active, queued, late} {
		select {
		case res := <-p.Done():
			if res.Decision != permissionprompt.DecisionDeny {
				t.Fatalf("closed state approved request: %+v", res)
			}
			if p == late && res.OptionID != "reject" {
				t.Fatalf("late denial lost wire option: %+v", res)
			}
		default:
			t.Fatal("closed state left a request waiting")
		}
	}
	if frame := plainView(closed); strings.Contains(frame, "closed_active") || strings.Contains(frame, "closed_queued") || strings.Contains(frame, "late_request") {
		t.Fatalf("closed session rendered a permission modal:\n%s", frame)
	}
	if frame := plainView(other); !strings.Contains(frame, "still_pending") {
		t.Fatalf("closing another session dismissed its permission modal:\n%s", frame)
	}
	other.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if res := <-isolated.Done(); !res.IsApproved() {
		t.Fatalf("other session's approval was lost: %+v", res)
	}
}

// TestPermissionPromptConcurrentCloseRaise covers the two possible acquisition
// orders between teardown and a worker publishing its permission request.
func TestPermissionPromptConcurrentCloseRaise(t *testing.T) {
	for range 30 {
		state := NewPermissionPromptState()
		ready := make(chan *Prompt, 1)
		go func() { ready <- state.Raise(permissionprompt.Request{Command: "racing close"}) }()
		state.Close()
		p := <-ready
		select {
		case res := <-p.Done():
			if res.IsApproved() {
				t.Fatalf("close race approved request: %+v", res)
			}
		case <-time.After(time.Second):
			t.Fatal("close race orphaned a prompt")
		}
		if state.HasActive() || state.QueueLen() != 0 {
			t.Fatal("close race retained a permission modal")
		}
	}
}
