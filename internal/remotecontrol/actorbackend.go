// Package remotecontrol — actorbackend.go: the production
// MessageBackend that replaces StubBackend at the cascade seam.
package remotecontrol

import (
	"context"
	"errors"

	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

// SessionEventType classifies observable occurrences emitted during a session turn.
type SessionEventType string

const (
	SessionEventStart     SessionEventType = "start"
	SessionEventTextDelta SessionEventType = "text_delta"
	SessionEventThought   SessionEventType = "thought"
	SessionEventToolStart SessionEventType = "tool_start"
	SessionEventToolCall  SessionEventType = "tool_call"
	SessionEventUsage     SessionEventType = "usage"
	SessionEventNotice    SessionEventType = "notice"
	// SessionEventApproval is a tool call the permission policy wants the
	// user to approve before it runs. It is not a notice: the turn is parked
	// until an answer arrives, so a client that ignores it hangs the turn.
	SessionEventApproval SessionEventType = "approval"
	SessionEventDone     SessionEventType = "done"
	SessionEventError    SessionEventType = "error"
)

// SessionEvent represents an event frame emitted by a Session.
type SessionEvent struct {
	Type       SessionEventType
	Delta      string
	ToolCall   cascades.ToolCall
	StopReason string
	Error      error
	// Usage rides a usage event; the host's actor reports token counts per
	// step and this is what carries them out to a client that shows cost.
	Usage *SessionUsage
	// Notice rides a notice event: retries, recovery, anything the user
	// should see but that is not part of the answer.
	Notice string
	// Approval rides an approval event: a tool call the policy wants the user
	// to approve. The turn is parked until the session is answered, so the
	// sink must turn this into a prompt the user can act on.
	Approval *SessionApproval
}

// SessionApproval is one tool call waiting on the user.
type SessionApproval struct {
	// ToolCallID is what the answer must name; the actor only accepts a
	// decision for the call it is waiting on.
	ToolCallID string
	ToolName   string
	// Target is what the call would touch: the command line, the path.
	Target string
	// Reason is the host's own wording of the question.
	Reason string
	// Answer delivers the user's decision to the parked turn. The sink that
	// publishes the card calls this once the client answered.
	//
	// It is a field rather than an interface method because the session is
	// the only thing that knows how to reach its own actor: the sink has the
	// trajectory and the cascade, not the actor. A nil Answer means nothing
	// can be answered (a fake session in a test), which is not the same as
	// "denied".
	Answer func(approved bool, feedback string)
}

// SessionUsage is a turn's token accounting, in the terms a transcript shows.
type SessionUsage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	ReasoningTokens  int
	CachedTokens     int
}

// SessionMessage is an assistant turn outcome message.
type SessionMessage struct {
	Role         string
	Content      string
	ToolCalls    []cascades.ToolCall
	StopReason   string
	ErrorMessage string
}

// Session is the abstract seam ActorBackend.SessionFactory produces.
type Session interface {
	Send(ctx context.Context, prompt string, events chan<- SessionEvent) ([]SessionMessage, error)
	Close() error
}

// SessionFactory is the seam ActorBackend uses to mint a fresh Session per SendStream call.
type SessionFactory func(ctx context.Context, prompt cascades.Prompt, opts cascades.SendOptions) (Session, error)

// ActorBackend is the production MessageBackend + cascades.StreamingBackend.
type ActorBackend struct {
	SessionFactory SessionFactory
}

// PiagentBackend is an alias for ActorBackend for backward compatibility.
type PiagentBackend = ActorBackend

var (
	_ cascades.Backend          = (*ActorBackend)(nil)
	_ cascades.StreamingBackend = (*ActorBackend)(nil)
)

// Send implements MessageBackend.
func (b *ActorBackend) Send(ctx context.Context, prompt cascades.Prompt) (cascades.Result, error) {
	return b.SendStream(ctx, prompt, nil, cascades.SendOptions{})
}

var ErrNilSessionFactory = errors.New("actor: SessionFactory is nil")
var ErrSessionClosed = errors.New("actor: session event channel closed without done")
