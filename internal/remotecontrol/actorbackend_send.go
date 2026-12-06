// Package remotecontrol — actorbackend_send.go:
// SendStream implementation + per-turn drain helpers.
package remotecontrol

import (
	"context"
	"fmt"

	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

type turnResult struct {
	msgs []SessionMessage
	err  error
}

type drainState struct {
	result     cascades.Result
	doneReason string
	hasDone    bool
	err        error
	hasErr     bool
	cancelled  bool
	// lastUsage is the newest token count the session reported. The last one
	// wins: the actor reports per step, and the turn's cost is the sum it
	// carries at the end.
	lastUsage *SessionUsage
	// notices are the turn's user-facing notices (retries, recovery). They
	// are not part of the answer, so they travel beside it.
	notices []string
}

// thinkingSink is the optional half of EventSink a sink implements to receive
// streamed reasoning. It is separate because EventSink has implementations
// outside this package (and in tests) that predate thinking: breaking them to
// add a method nobody calls yet would be a churn for no gain.
type thinkingSink interface {
	OnThinkingDelta(cascade *cascades.Cascade, delta string)
}

// usageSink is the optional half of EventSink a sink implements to receive the
// turn's token accounting. Separate for the same reason as thinkingSink.
type usageSink interface {
	OnUsage(u *cascades.Usage)
}

// noticeSink is the optional half of EventSink a sink implements to receive
// the turn's notices (retries, recovery).
type noticeSink interface {
	OnNotice(text string)
}

// approvalSink is the optional half of EventSink a sink implements to publish a
// tool call that is waiting for the user's approval.
type approvalSink interface {
	OnApproval(a SessionApproval)
}

func deriveTurnCtx(ctx context.Context, opts cascades.SendOptions) (context.Context, context.CancelFunc) {
	if opts.Timeout <= 0 {
		return ctx, nil
	}
	return context.WithTimeout(ctx, opts.Timeout)
}

func (b *ActorBackend) startSession(turnCtx context.Context, promptText string, sess Session) (chan SessionEvent, chan turnResult, chan struct{}) {
	events := make(chan SessionEvent, 128)
	done := make(chan turnResult, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		msgs, err := sess.Send(turnCtx, promptText, events)
		done <- turnResult{msgs: msgs, err: err}
	}()
	return events, done, finished
}

func (b *ActorBackend) drainEvents(events chan SessionEvent, finished <-chan struct{}, turnCtx context.Context, sink cascades.EventSink) drainState {
	state := drainState{}
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return state
			}
			applyEvent(ev, &state, sink)
		case <-finished:
			drainRemaining(events, &state, sink)
			return state
		case <-turnCtx.Done():
			state.cancelled = true
		}
	}
}

func drainRemaining(events chan SessionEvent, state *drainState, sink cascades.EventSink) {
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}
			applyEvent(ev, state, sink)
		default:
			return
		}
	}
}

func applyEvent(ev SessionEvent, state *drainState, sink cascades.EventSink) {
	if state.cancelled {
		return
	}
	switch ev.Type {
	case SessionEventStart:
		if sink != nil {
			sink.OnState(nil, cascades.StateFrame{Phase: cascades.StatePhaseStarting})
		}
	case SessionEventTextDelta:
		if ev.Delta != "" {
			state.result.Reply += ev.Delta
			if sink != nil {
				sink.OnTextDelta(nil, ev.Delta)
			}
		}
	case SessionEventThought:
		// Thinking is streamed, not summarised: the local engine forwards
		// deltas and the client draws them as they arrive.
		if ev.Delta != "" {
			state.result.Reasoning += ev.Delta
			if ts, ok := sink.(thinkingSink); ok {
				ts.OnThinkingDelta(nil, ev.Delta)
			}
		}
	case SessionEventUsage:
		if ev.Usage != nil {
			state.lastUsage = ev.Usage
			// The sink writes it onto the trajectory so a client that shows
			// cost has something to read. Without this the host knew the
			// numbers and dropped them.
			if us, ok := sink.(usageSink); ok {
				us.OnUsage(&cascades.Usage{
					PromptTokens:     ev.Usage.PromptTokens,
					CompletionTokens: ev.Usage.CompletionTokens,
					TotalTokens:      ev.Usage.TotalTokens,
					ReasoningTokens:  ev.Usage.ReasoningTokens,
					CachedTokens:     ev.Usage.CachedTokens,
				})
			}
		}
	case SessionEventNotice:
		if ev.Notice != "" {
			state.notices = append(state.notices, ev.Notice)
			if ns, ok := sink.(noticeSink); ok {
				ns.OnNotice(ev.Notice)
			}
		}
	case SessionEventApproval:
		// The actor is parked until somebody answers. The sink publishes the
		// question as a waiting step and registers the answer channel, which
		// is what a client's reply resolves.
		if ev.Approval != nil {
			if as, ok := sink.(approvalSink); ok {
				as.OnApproval(*ev.Approval)
			}
		}
	case SessionEventToolStart:
		if sink != nil {
			sink.OnToolCallStart(nil, ev.ToolCall)
		}
	case SessionEventToolCall:
		state.result.ToolCalls = append(state.result.ToolCalls, ev.ToolCall)
		if sink != nil {
			sink.OnToolCall(nil, ev.ToolCall)
		}
	case SessionEventDone:
		state.hasDone = true
		state.doneReason = ev.StopReason
		if state.doneReason == "" {
			state.doneReason = cascades.StopReasonEndTurn
		}
	case SessionEventError:
		state.hasErr = true
		state.err = ev.Error
	}
}

func emitResultToSink(state *drainState, turn turnResult, sink cascades.EventSink) {
	if state.cancelled && !state.hasDone && !state.hasErr {
		return
	}
	if !state.hasDone && !state.hasErr && turn.err == nil {
		state.hasDone = true
		state.doneReason = cascades.StopReasonEndTurn
		if state.result.Reply == "" && len(turn.msgs) > 0 {
			state.result.Reply = extractAssistantText(turn.msgs)
		}
	}
	switch {
	case state.hasDone:
		stopReason := mapStopReason(state.doneReason)
		state.result.StopReason = stopReason
		if sink != nil {
			sink.OnState(nil, cascades.StateFrame{Phase: cascades.StatePhaseDone, StopReason: stopReason})
			if turn.err != nil {
				sink.OnError(nil, turn.err)
			} else if failure := actorTurnFailure(turn.msgs); failure != nil {
				sink.OnError(nil, failure)
			}
		}
	case state.hasErr:
		if sink != nil {
			msg := "actor: upstream stream failed"
			if state.err != nil {
				msg = state.err.Error()
			}
			sink.OnError(nil, fmt.Errorf("%s", msg))
		}
	default:
		if sink != nil {
			if turn.err != nil {
				sink.OnError(nil, turn.err)
			} else {
				sink.OnError(nil, ErrSessionClosed)
			}
		}
	}
}

func assembleStreamResult(state drainState, turn turnResult, turnCtx context.Context) (cascades.Result, error) {
	if state.cancelled && !state.hasDone && !state.hasErr {
		return state.result, turnCtx.Err()
	}
	// The turn's own failure wins over every "done" signal. A backend that
	// cannot run sends SessionEventError and then completes its channel, which
	// marks the drain done — and a done-with-no-error answers nil, turning a
	// failed turn into an empty one. Measured 2026-12-01: a host with no
	// providers.json reported "the turn produced no text" instead of the
	// model's name.
	if turn.err != nil {
		return state.result, turn.err
	}
	if failure := actorTurnFailure(turn.msgs); failure != nil {
		return state.result, failure
	}
	if state.hasErr {
		return state.result, state.err
	}
	if state.result.Usage == nil && state.lastUsage != nil {
		// The turn's accounting rides out with its result: the sink had the
		// deltas live, and the result is what a stored turn keeps.
		state.result.Usage = &cascades.Usage{
			PromptTokens:     state.lastUsage.PromptTokens,
			CompletionTokens: state.lastUsage.CompletionTokens,
			TotalTokens:      state.lastUsage.TotalTokens,
			ReasoningTokens:  state.lastUsage.ReasoningTokens,
			CachedTokens:     state.lastUsage.CachedTokens,
		}
	}
	switch {
	case state.hasDone:
		if state.result.Reply == "" && len(turn.msgs) > 0 {
			state.result.Reply = extractAssistantText(turn.msgs)
		}
		return state.result, nil
	default:
		if len(turn.msgs) > 0 {
			return state.result, nil
		}
		return state.result, ErrSessionClosed
	}
}

// SendStream implements cascades.StreamingBackend.
func (b *ActorBackend) SendStream(ctx context.Context, prompt cascades.Prompt, sink cascades.EventSink, opts cascades.SendOptions) (cascades.Result, error) {
	if b == nil || b.SessionFactory == nil {
		return cascades.Result{}, ErrNilSessionFactory
	}

	turnCtx, cancel := deriveTurnCtx(ctx, opts)
	if cancel != nil {
		defer cancel()
	}

	sess, err := b.SessionFactory(turnCtx, prompt, opts)
	if err != nil {
		return cascades.Result{}, fmt.Errorf("actor: session factory: %w", err)
	}
	defer func() {
		_ = sess.Close()
	}()

	events, done, finished := b.startSession(turnCtx, prompt.Text, sess)
	state := b.drainEvents(events, finished, turnCtx, sink)
	turn := <-done

	emitResultToSink(&state, turn, sink)
	return assembleStreamResult(state, turn, turnCtx)
}
