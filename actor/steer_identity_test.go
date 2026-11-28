package actor_test

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
)

// recordingProvider records every request and answers from a script.
type recordingProvider struct {
	mu       sync.Mutex
	requests []actor.GenerateRequest
	script   []func(req actor.GenerateRequest) (actor.ResponseStream, error)
}

func (p *recordingProvider) Generate(ctx context.Context, req actor.GenerateRequest) (actor.ResponseStream, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	idx := len(p.requests) - 1
	p.mu.Unlock()

	if idx < len(p.script) {
		return p.script[idx](req)
	}
	return &sliceStream{chunks: []actor.StreamChunk{{Delta: "ok", FinishReason: "stop"}}}, nil
}

func (p *recordingProvider) Requests() []actor.GenerateRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]actor.GenerateRequest(nil), p.requests...)
}

func (p *recordingProvider) Calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// textStream returns one delta and then blocks until released, so a test can
// steer while the step is still generating.
type textStream struct {
	delta   string
	release chan struct{}
	sent    bool
	ctx     context.Context
}

func (s *textStream) Recv() (actor.StreamChunk, error) {
	if !s.sent {
		s.sent = true
		return actor.StreamChunk{Delta: s.delta}, nil
	}
	select {
	case <-s.release:
		return actor.StreamChunk{}, io.EOF
	case <-s.ctx.Done():
		return actor.StreamChunk{}, s.ctx.Err()
	}
}

func (s *textStream) Close() error { return nil }

// blockingStream yields its chunks, then blocks on release before EOF, which
// is the window in which a user can still steer the open step.
type blockingStream struct {
	chunks  []actor.StreamChunk
	idx     int
	release chan struct{}
}

func (s *blockingStream) Recv() (actor.StreamChunk, error) {
	if s.idx < len(s.chunks) {
		c := s.chunks[s.idx]
		s.idx++
		return c, nil
	}
	<-s.release
	return actor.StreamChunk{}, io.EOF
}

func (s *blockingStream) Close() error { return nil }

func userTexts(req actor.GenerateRequest) string {
	var b strings.Builder
	for _, m := range req.Messages {
		if m.Role == actor.RoleUser {
			b.WriteString(m.Content)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// TestSteer_QueuedTurnGuidanceDiesWithIt pins the leak that made steer unsafe:
// guidance addressed to a turn that never ran used to stay in the actor's queue
// and be replayed to whatever turn came next. It must die with its own turn.
func TestSteer_QueuedTurnGuidanceDiesWithIt(t *testing.T) {
	release := make(chan struct{})
	provider := &recordingProvider{
		script: []func(actor.GenerateRequest) (actor.ResponseStream, error){
			func(req actor.GenerateRequest) (actor.ResponseStream, error) {
				return &textStream{delta: "first answer", release: release, ctx: context.Background()}, nil
			},
		},
	}

	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{Provider: provider}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	// Turn 1 holds the loop open so turn 2 stays queued.
	turn1, err := act.StartTurn(context.Background(), actor.TurnRequest{Prompt: "first question"})
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for provider.Calls() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("provider was never called")
		}
		time.Sleep(5 * time.Millisecond)
	}

	turn2, err := act.StartTurn(context.Background(), actor.TurnRequest{Prompt: "second question"})
	if err != nil {
		t.Fatalf("turn 2: %v", err)
	}

	// Steer the queued turn, then cancel it before it ever starts. The
	// guidance was addressed to a turn that will not run, so nobody may
	// consume it.
	if err := turn2.Steer("guidance for a turn that never runs"); err != nil {
		t.Fatalf("steer queued turn: %v", err)
	}
	if err := turn2.Cancel("cancelled before it started"); err != nil {
		t.Fatalf("cancel queued turn: %v", err)
	}

	close(release)
	for range turn1.Events() {
	}
	for range turn2.Events() {
	}
	if err := turn1.Err(); err != nil {
		t.Fatalf("turn 1 error: %v", err)
	}

	turn3, err := act.Prompt(context.Background(), "third question")
	if err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	for range turn3.Events() {
	}
	if err := turn3.Err(); err != nil {
		t.Fatalf("turn 3 error: %v", err)
	}

	reqs := provider.Requests()
	lastPrompt := userTexts(reqs[len(reqs)-1])
	if strings.Contains(lastPrompt, "never runs") {
		t.Errorf("guidance addressed to a cancelled turn leaked into a later turn:\n%s", lastPrompt)
	}
	if pending := act.PendingSteer(); len(pending) != 0 {
		t.Errorf("cancelled turn's guidance is still queued: %v", pending)
	}
}

// TestSteer_HandleTargetsItsOwnTurn pins that TurnHandle.Steer applies to the
// turn it was called on, and that the guidance reaches the next step of that
// same turn.
func TestSteer_HandleTargetsItsOwnTurn(t *testing.T) {
	// Step 1 emits a tool call and then blocks, which is the window a real
	// user steers in: the step is still open, the turn has a boundary left.
	step1 := &blockingStream{
		chunks:  []actor.StreamChunk{{Delta: "step one", ToolCalls: []actor.ToolCall{{ID: "c1", Name: "noop", Input: "{}"}}, FinishReason: "tool_calls"}},
		release: make(chan struct{}),
	}
	provider := &recordingProvider{
		script: []func(actor.GenerateRequest) (actor.ResponseStream, error){
			func(req actor.GenerateRequest) (actor.ResponseStream, error) { return step1, nil },
			func(req actor.GenerateRequest) (actor.ResponseStream, error) {
				return &sliceStream{chunks: []actor.StreamChunk{{Delta: "step two", FinishReason: "stop"}}}, nil
			},
		},
	}
	noop := actor.NewFuncTool("noop", "does nothing", func(ctx context.Context, input string) (string, error) {
		return "done", nil
	})

	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{
		Provider: provider,
		Tools:    []actor.Tool{noop},
	}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	turn, err := act.Prompt(context.Background(), "question")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}

	// Steer while step 1 is still open. The handle is the identity, so this
	// lands on this turn.
	deadline := time.Now().Add(2 * time.Second)
	for provider.Calls() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("provider was never called")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := turn.Steer("use bullets"); err != nil {
		t.Fatalf("handle steer: %v", err)
	}
	close(step1.release)

	for range turn.Events() {
	}
	if err := turn.Err(); err != nil {
		t.Fatalf("turn error: %v", err)
	}

	reqs := provider.Requests()
	if len(reqs) < 2 {
		t.Fatalf("expected 2 provider calls, got %d", len(reqs))
	}
	step2 := userTexts(reqs[1])
	if !strings.Contains(step2, "use bullets") {
		t.Errorf("handle steer did not reach step 2:\n%s", step2)
	}
}

// TestSteer_ClosedHandleIsRejected pins that steering a finished turn reports
// the turn is gone instead of accepting guidance nobody will read.
func TestSteer_ClosedHandleIsRejected(t *testing.T) {
	provider := &recordingProvider{}
	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{Provider: provider}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	turn, err := act.Prompt(context.Background(), "hello")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for range turn.Events() {
	}

	if err := turn.Steer("too late"); err == nil {
		t.Error("steering a finished turn reported success")
	}
	if pending := act.PendingSteer(); len(pending) != 0 {
		t.Errorf("rejected steer left %v pending", pending)
	}
}

// TestSteer_RecoveryIsNotRecordedAsUserGuidance pins that the actor's own
// recovery instruction is recorded as a recovery, not as a steer, so a reader
// can tell what the user said from what the loop said to itself.
func TestSteer_RecoveryIsNotRecordedAsUserGuidance(t *testing.T) {
	provider := &recordingProvider{
		script: []func(actor.GenerateRequest) (actor.ResponseStream, error){
			func(req actor.GenerateRequest) (actor.ResponseStream, error) {
				return &errorAfterDeltaStream{delta: "half", err: errTransient{}}, nil
			},
		},
	}

	act, err := actor.Spawn(actor.Config{Default: actor.TurnConfig{Provider: provider}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	turn, err := act.Prompt(context.Background(), "hello")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	for range turn.Events() {
	}

	turns := act.Trajectory().Turns()
	if len(turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(turns))
	}
	if len(turns[0].Steers) != 0 {
		t.Errorf("recovery was recorded as user guidance: %v", turns[0].Steers)
	}
	if len(turns[0].Recoveries) == 0 {
		t.Error("recovery instruction was not recorded on the turn")
	}
	if turns[0].Recoveries[0] != actor.StreamInterruptedMessage {
		t.Errorf("recovery = %q, want %q", turns[0].Recoveries[0], actor.StreamInterruptedMessage)
	}

	// It must still reach the model, as a plain user message.
	reqs := provider.Requests()
	if len(reqs) < 2 {
		t.Fatalf("expected 2 provider calls, got %d", len(reqs))
	}
	if !strings.Contains(userTexts(reqs[1]), actor.StreamInterruptedMessage) {
		t.Errorf("recovery instruction did not reach step 2:\n%s", userTexts(reqs[1]))
	}
}

type errTransient struct{}

func (errTransient) Error() string { return "connection reset by peer" }
