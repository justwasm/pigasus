package actor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// This file is one turn's mutable state and lifecycle: arming it, deciding
// whether it runs another step, building each request, releasing the run, and
// closing it out with a record. The step it produces per iteration lives in
// step_run.go; the loop that drives it lives in loop.go.

// turnRun is one turn's mutable state: what it has produced, what ended it, and
// the handle and record it reports through.
type turnRun struct {
	act *Actor
	h   *TurnHandle
	cfg TurnConfig
	rec *TurnRecord

	ctx       context.Context
	cancel    context.CancelFunc
	stopWatch func() bool

	start     time.Time
	input     string
	out       strings.Builder
	usage     TokenUsage
	status    TurnStatus
	err       error
	stepIndex int
	depth     int // how many times this turn has recovered so far
	// rejectedRetry reports that a provider rejection was already answered
	// with a checkpoint in this turn.
	rejectedRetry bool
	// retryStep reports that a history-limit refusal arrived while the stream
	// was open and the context has been folded, so the step runs again.
	retryStep bool
}

// beginTurn arms a turn: it rejects one cancelled while queued, builds the turn
// context, publishes the cancel funcs the control plane uses, and stages the
// turn record so a host snapshot taken while it runs sees the in-flight turn.
//
// It reports false when the turn never starts, in which case the handle is
// already finished.
func (a *Actor) beginTurn(env *turnEnvelope) (*turnRun, bool) {
	h := env.handle
	startTime := a.now()

	a.mu.Lock()
	wasCancelled := h != nil && h.cancelled
	reason := ""
	if wasCancelled {
		reason = h.cancelReason
	}
	a.mu.Unlock()
	if wasCancelled {
		h.emit(Event{
			Type:      EventCancelled,
			ActorID:   a.id,
			Timestamp: a.now(),
			Error:     reason,
			Err:       ErrTurnCancelled,
		})
		a.finishTurn(h, ErrTurnCancelled)
		return nil, false
	}

	// The caller's context is turn-scoped but not turn-fatal: one caller timing
	// out must not cancel another caller's turn, so its cancellation reaches
	// the turn through the handle (watchContext) and the loop only inherits the
	// actor's own lifetime.
	baseCtx := a.ctx
	if env.ctx != nil {
		baseCtx = context.WithoutCancel(env.ctx)
	}
	turnCtx, turnCancel := context.WithCancel(baseCtx)
	var stopWatch func() bool
	if env.ctx != nil {
		stopWatch = context.AfterFunc(a.ctx, turnCancel)
	}

	a.mu.Lock()
	a.current = h
	a.turnCancel = turnCancel
	a.mu.Unlock()

	if err := a.fsm.Transition(StateRunning, ""); err != nil {
		a.releaseRun(h, turnCancel, stopWatch)
		a.emitError(h, err)
		a.finishTurn(h, err)
		return nil, false
	}

	h.emit(Event{
		Type:      EventTurnStarted,
		ActorID:   a.id,
		Timestamp: startTime,
	})

	rec := &TurnRecord{
		ID:          fmt.Sprintf("turn_%d", a.trajectory.TotalTurns()+1),
		StartStep:   a.trajectory.TotalSteps(),
		Model:       env.config.Model,
		CreatedAt:   startTime,
		Input:       env.prompt,
		InputImages: cloneImageParts(env.images),
		Steps:       make([]Step, 0),
		Status:      TurnRunning,
	}
	a.trajectory.beginTurn(rec)

	return &turnRun{
		act:       a,
		h:         h,
		cfg:       env.config,
		rec:       rec,
		ctx:       turnCtx,
		cancel:    turnCancel,
		stopWatch: stopWatch,
		start:     startTime,
		input:     env.prompt,
		status:    TurnDone,
	}, true
}

// releaseRun clears the actor's bookkeeping for a turn that will not run.
func (a *Actor) releaseRun(h *TurnHandle, turnCancel context.CancelFunc, stopWatch func() bool) {
	if stopWatch != nil {
		stopWatch()
	}
	a.mu.Lock()
	a.current = nil
	a.turnCancel = nil
	a.stepCancel = nil
	a.mu.Unlock()
	turnCancel()
}

// release tears the turn down on every exit path. It runs after the loop has
// stopped, so the cancel funcs it clears cannot still be racing the loop.
func (r *turnRun) release() {
	r.act.releaseRun(r.h, r.cancel, r.stopWatch)
}

// aborted records a cancellation signalled before a step starts. A cancelled
// turn keeps the steps it already took.
func (r *turnRun) aborted() bool {
	select {
	case <-r.ctx.Done():
		r.status = TurnCancelled
		r.err = ErrTurnCancelled
	case <-r.act.ctx.Done():
		r.status = TurnCancelled
		r.err = ErrActorClosed
	default:
	}
	return r.err != nil
}

// claimGuidance records and announces the guidance this step will carry.
func (r *turnRun) claimGuidance(steer, recovery []string) {
	if len(steer) > 0 {
		r.rec.Steers = append(r.rec.Steers, steer...)
		for _, instr := range steer {
			r.h.emit(Event{
				Type:             EventSteerApplied,
				ActorID:          r.act.id,
				Timestamp:        r.act.now(),
				SteerInstruction: instr,
				Metadata:         map[string]any{"step_index": r.stepIndex},
			})
		}
	}
	if len(recovery) > 0 {
		r.rec.Recoveries = append(r.rec.Recoveries, recovery...)
		for _, instr := range recovery {
			r.h.emit(Event{
				Type:      EventRecoveryApplied,
				ActorID:   r.act.id,
				Timestamp: r.act.now(),
				Recovery:  instr,
				Metadata:  map[string]any{"step_index": r.stepIndex},
			})
		}
	}
}

// checkpoint asks the host whether the next call needs a fresh context. The
// callback only inspects; the actor applies its decision here.
//
// It reports false when the turn must stop, in which case r.err is set.
func (r *turnRun) checkpoint() bool {
	if r.cfg.Checkpoint == nil {
		return true
	}
	decision, err := r.cfg.Checkpoint(r.ctx, r.checkpointProbe(nil))
	switch {
	case err != nil && (r.ctx.Err() != nil || errors.Is(err, context.Canceled)):
		r.status = TurnCancelled
		r.err = ErrTurnCancelled
	case err != nil && errors.Is(err, ErrCheckpointRequired):
		r.status = TurnError
		r.err = err
		r.act.emitError(r.h, err)
	case err != nil:
		// A soft checkpoint failure leaves the full context in place; the next
		// call may still fit, and a hard failure surfaces as
		// ErrCheckpointRequired.
	case decision.Apply && decision.ResumeText != "":
		r.applyCheckpoint(decision)
	}
	return r.err == nil
}

// checkpointProbe builds the question the policy answers. rejected is the
// error a model call failed with, or nil before a call.
func (r *turnRun) checkpointProbe(rejected error) CheckpointProbe {
	return CheckpointProbe{
		TurnID:          r.rec.ID,
		StepIndex:       r.stepIndex,
		GlobalStepIndex: r.rec.StartStep + len(r.rec.Steps),
		Model:           r.cfg.Model,
		LastStep:        lastStepCopy(r.rec.Steps),
		TurnUsage:       r.usage,
		Rejected:        rejected,
	}
}

// applyCheckpoint records a checkpoint boundary and tells the host about it.
func (r *turnRun) applyCheckpoint(decision CheckpointDecision) {
	cp := r.act.trajectory.recordCheckpoint(Checkpoint{
		TurnID:              r.rec.ID,
		IncludedThroughStep: decision.IncludedThroughStep,
		KeepRecent:          decision.KeepRecent,
		KeepInput:           decision.KeepInput,
		ResumeText:          decision.ResumeText,
		Summary:             decision.Summary,
		UserRequests:        append([]string(nil), decision.UserRequests...),
		Model:               decision.Model,
		Strategy:            decision.Strategy,
		TokensBefore:        decision.TokensBefore,
		TokensAfter:         decision.TokensAfter,
		StepsSummarized:     decision.StepsSummarized,
		Sync:                decision.Sync,
	})
	r.h.emit(Event{
		Type:       EventCheckpoint,
		ActorID:    r.act.id,
		Timestamp:  r.act.now(),
		Checkpoint: &cp,
	})
}

// recoverRejectedCall offers a failed model call to the checkpoint seam.
//
// A provider that refuses a request because the conversation history is too
// long ends the turn unless something shrinks the context first. The policy is
// the only part that knows which rejections mean that, so it receives the
// error and may answer with a checkpoint; when it does, the step is retried on
// the new context.
//
// It is tried once per turn. A second rejection after a successful fold means
// the retained context is not the problem, and retrying would only produce the
// same answer.
func (r *turnRun) recoverRejectedCall(err error) bool {
	if r.cfg.Checkpoint == nil || r.rejectedRetry {
		return false
	}
	decision, cerr := r.cfg.Checkpoint(r.ctx, r.checkpointProbe(err))
	if cerr != nil || !decision.Apply || decision.ResumeText == "" {
		return false
	}
	r.rejectedRetry = true
	r.applyCheckpoint(decision)
	return true
}

// buildRequest materializes the conversation for the next model call. The
// staged turn is materialized along with history, honoring compaction, pruning
// and the token budget.
func (r *turnRun) buildRequest(steer, recovery []string) (GenerateRequest, bool) {
	bm := r.cfg.Budget
	if bm == nil {
		bm = DefaultBudgetManager()
	}
	history, err := bm.MaterializeContext(r.ctx, ContextRequest{
		Trajectory:          r.act.trajectory,
		TurnRecord:          r.rec,
		Input:               r.input,
		SteerInstructions:   steer,
		RecoveryInstruction: recovery,
		Model:               r.cfg.Model,
		MaxInputTokens:      r.cfg.MaxInputTokens,
		ToolPruningTurns:    r.cfg.ToolPruningTurns,
	})
	if err != nil {
		r.status = TurnError
		r.err = err
		r.act.emitError(r.h, err)
		return GenerateRequest{}, false
	}
	return GenerateRequest{
		Model:        r.cfg.Model,
		SystemPrompt: r.cfg.SystemPrompt,
		Messages:     history,
		Tools:        r.cfg.tools.Definitions(),
		Temperature:  r.cfg.Temperature,
		MaxTokens:    r.cfg.MaxTokens,
	}, true
}

// finish finalises the turn record, reports the outcome and closes the handle.
func (r *turnRun) finish() {
	a := r.act
	completedAt := a.now()
	r.rec.CompletedAt = completedAt
	r.rec.FinalOutput = r.out.String()
	r.rec.Status = r.status
	if r.err != nil {
		r.rec.Error = r.err.Error()
	}
	r.rec.Usage = r.usage

	a.trajectory.completeTurn(r.rec)

	_ = a.fsm.Transition(StateIdle, "")

	summary := &TurnSummary{
		Status:         r.status,
		Output:         r.rec.FinalOutput,
		StepsCount:     len(r.rec.Steps),
		Duration:       completedAt.Sub(r.start),
		TotalTokens:    r.usage.TotalTokens,
		PromptTokens:   r.usage.PromptTokens,
		OutputTokens:   r.usage.OutputTokens,
		ThoughtsTokens: r.usage.ThoughtsTokens,
		CachedTokens:   r.usage.CachedTokens,
	}

	evType := EventTurnCompleted
	if r.status == TurnCancelled {
		evType = EventCancelled
	}
	r.h.emit(Event{
		Type:        evType,
		ActorID:     a.id,
		Timestamp:   completedAt,
		TurnSummary: summary,
		Error:       r.rec.Error,
		Err:         r.err,
	})

	a.finishTurn(r.h, r.err)
}

// injectRecovery queues the reference's verbatim recovery instruction for the
// next step boundary.
func (a *Actor) injectRecovery() {
	a.mu.Lock()
	a.pendingRecovery = append(a.pendingRecovery, StreamInterruptedMessage)
	a.mu.Unlock()
}

// drainRecovery claims the recovery instructions the loop queued for itself.
func (a *Actor) drainRecovery() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.pendingRecovery) == 0 {
		return nil
	}
	taken := a.pendingRecovery
	a.pendingRecovery = nil
	return taken
}

// discardRecovery drops recovery instructions the loop queued for a step it
// will not run, so they cannot reappear in a later turn.
//
// Unlike steer this queue needs no owner: only the loop injects into it, only
// for the turn it is currently running, and turns run one at a time. Clearing
// it from finishTurn therefore only ever clears the ending turn's own
// instructions.
func (a *Actor) discardRecovery() {
	a.mu.Lock()
	a.pendingRecovery = nil
	a.mu.Unlock()
}

// steerClaimed reports whether this turn still owns guidance that a further
// step boundary can consume.
func (a *Actor) steerClaimed(h *TurnHandle) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, e := range a.pendingSteer {
		if e.turn == h {
			return true
		}
	}
	return false
}
