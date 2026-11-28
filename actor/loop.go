package actor

import (
	"context"
	"strings"
)

// This file is the actor's turn orchestration: the mailbox loop that pulls
// turns off the queue, the turn sequence itself (a turn is a run of steps), and
// the decision of whether a failure is worth recovering from. The mutable state
// of a turn lives in turn_run.go; the mutable state of a step in step_run.go.

// turnEnvelope is the mailbox representation of a submitted turn: its prompt
// plus the configuration captured when it was submitted.
type turnEnvelope struct {
	handle *TurnHandle
	config TurnConfig
	prompt string
	images []ImagePart
	ctx    context.Context
}

func (a *Actor) loop() {
	defer close(a.done)

	for {
		select {
		case <-a.ctx.Done():
			a.finishPending(ErrActorClosed)
			return
		case env := <-a.mailbox:
			a.executeTurn(env)
		}
	}
}

// finishPending closes every handle still waiting in the mailbox. It runs when
// the loop stops, so a queued turn never leaves a caller waiting on Done.
func (a *Actor) finishPending(err error) {
	a.mu.Lock()
	pending := make([]*TurnHandle, 0, len(a.pending))
	for h := range a.pending {
		pending = append(pending, h)
		delete(a.pending, h)
	}
	a.mu.Unlock()

	for _, h := range pending {
		h.seal()
		h.complete(err)
	}
}

// StreamInterruptedMessage is the verbatim recovery instruction injected
// when a model stream is truncated or interrupted.
const StreamInterruptedMessage = "The stream was interrupted. Please continue the task you were working on."

// isTransientNetworkError identifies recoverable socket / connection errors.
func isTransientNetworkError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	transientPhrases := []string{
		"broken pipe",
		"software caused connection abort",
		"network is down",
		"network is unreachable",
		"http2: client connection lost",
		"http2: stream closed",
		"http2: client disconnected",
		"connection reset by peer",
		"connection refused",
		"connection timed out",
		"operation timed out",
		"connection dropped",
		"unexpected eof",
	}
	for _, phrase := range transientPhrases {
		if strings.Contains(msg, phrase) {
			return true
		}
	}
	return false
}

func shouldRecover(cfg TurnConfig, err error) bool {
	if err == nil {
		return false
	}
	if isTransientNetworkError(err) {
		return true
	}
	if cfg.ShouldRecover != nil {
		return cfg.ShouldRecover(err)
	}
	return false
}

func maxRecoveries(cfg TurnConfig) int {
	if cfg.MaxRecoveries > 0 {
		return cfg.MaxRecoveries
	}
	return AutoContMaxDepth
}

// AutoContMaxDepth bounds how many times a turn recovers from a truncated or
// interrupted generation. The reference uses the same ceiling (3): after that
// the turn fails and the user decides what to do.
const AutoContMaxDepth = 3

// executeTurn runs one submitted turn to completion.
//
// A turn is a sequence of steps, and a step is one model call plus the tool
// calls it produced. The loop keeps stepping while the model asks for tools,
// while the user's guidance still has a boundary left to land on, or while the
// output was truncated.
func (a *Actor) executeTurn(env *turnEnvelope) {
	r, ok := a.beginTurn(env)
	if !ok {
		return
	}
	defer r.release()

	for !r.aborted() {
		if !r.stepOnce() {
			break
		}
		r.stepIndex++
	}
	r.finish()
}

// finishTurn removes the turn from the actor's bookkeeping and closes its
// handle. The loop is the only caller (or StartTurn when the turn never
// started), so the handle is finished exactly once.
//
// Sealing and the leftover drain live here rather than at the turn's tail
// because every exit path runs through them, including the early return for a
// turn cancelled while it was still queued.
func (a *Actor) finishTurn(h *TurnHandle, err error) {
	if h == nil {
		return
	}
	h.seal()
	a.discardSteer(h)
	a.discardRecovery()

	a.mu.Lock()
	delete(a.pending, h)
	a.mu.Unlock()
	h.complete(err)
}

func (a *Actor) emitError(h *TurnHandle, err error) {
	if err == nil {
		return
	}
	h.emit(Event{
		Type:      EventError,
		ActorID:   a.id,
		Timestamp: a.now(),
		Error:     err.Error(),
		Err:       err,
	})
}
