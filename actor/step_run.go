package actor

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// This file is one step's lifetime: opening the stream, absorbing chunk by
// chunk, finalizing what the model said, then executing the tools it asked for
// and waiting for the user to approve them. A step is the unit that a turn
// repeats; the turn that repeats it lives in turn_run.go.

// stepRun accumulates one step while its stream is consumed. It owns every
// value a chunk can update, which is what keeps chunk handling from needing one
// parameter per accumulator.
type stepRun struct {
	index        int
	step         Step
	text         strings.Builder
	thought      strings.Builder
	usage        TokenUsage
	finishReason string
	interrupted  bool
	normalizer   *ThoughtNormalizer
}

// stepOnce runs one step and reports whether the turn takes another one.
//
// Only this function decides that a boundary has passed, which is why the step
// index lives in the caller: a step boundary is the only thing that advances it.
func (r *turnRun) stepOnce() bool {
	a := r.act

	// Claim the guidance this turn may consume, and the recovery instructions
	// the actor queued for itself. They travel separately because a human's
	// instruction and the actor's own "keep going" are different facts about
	// the turn, even though both reach the model as a user message.
	steer := a.drainSteer(r.h)
	recovery := a.drainRecovery()
	r.claimGuidance(steer, recovery)

	if !r.checkpoint() {
		return false
	}

	req, ok := r.buildRequest(steer, recovery)
	if !ok {
		return false
	}

	stream, stepCtx, stepCancel, verdict := r.openStream(req)
	switch verdict {
	case stepHalt:
		return false
	case stepBoundary:
		return true
	}

	sr := r.beginStep(steer, recovery)
	r.consume(stream, sr, stepCtx, stepCancel)

	if sr.interrupted {
		// Keep the partial step, so the model and the user see the same text,
		// then continue the same turn with the recovery instruction.
		r.finalizeStep(sr, stepOutcome{
			status:     StepInterrupted,
			reason:     string(StepInterrupted),
			keepOutput: true,
			pairCalls:  true,
		})
		r.depth++
		a.injectRecovery()
		return true
	}

	if r.err != nil {
		// Keep what the user already saw: a cancelled step's text stays in the
		// turn's final output, so the next turn starts from the transcript the
		// user is actually looking at. A step that produced nothing (for
		// example a non-transient Generate failure) is dropped instead.
		r.finalizeStep(sr, stepOutcome{dropCalls: true, dropIfEmpty: true, keepOutput: true})
		return false
	}

	if len(sr.step.ToolCalls) == 0 {
		r.finalizeStep(sr, stepOutcome{reason: "stop", keepOutput: true})

		// 1. In-flight steering guidance takes priority. Only guidance owned by
		// this turn forces another step: an instruction that arrived earlier
		// in this same step still has a boundary left to be consumed at.
		if a.steerClaimed(r.h) {
			return true
		}

		// 2. Auto-continue if generation was truncated by the length limit.
		if r.truncated(sr.finishReason) {
			if r.depth >= AutoContMaxDepth {
				r.status = TurnError
				r.err = fmt.Errorf("%w: model output kept truncating", ErrAutoContinueLimit)
				return false
			}
			r.depth++
			a.injectRecovery()
			return true
		}
		return false
	}

	r.execTools(sr)
	done := r.finalizeStep(sr, stepOutcome{pairCalls: true})
	if r.err != nil {
		return false
	}
	return !terminated(done)
}

// stepVerdict is what the loop learned when it asked the provider for a stream.
type stepVerdict int

const (
	// stepProceed means a stream is open and should be consumed.
	stepProceed stepVerdict = iota
	// stepBoundary means the failure was recoverable and under the ceiling, so
	// the turn takes another boundary with the recovery instruction.
	stepBoundary
	// stepHalt means the turn is over.
	stepHalt
)

// openStream asks the provider for one step's stream, retrying a recoverable
// failure a bounded number of times.
//
// A recoverable failure that exhausts the ceiling is not retried into a
// boundary: it becomes the turn's terminal error. A stream that never opened
// leaves no step behind, because nothing was generated.
func (r *turnRun) openStream(req GenerateRequest) (ResponseStream, context.Context, context.CancelFunc, stepVerdict) {
	a := r.act
	stepCtx, stepCancel := context.WithCancel(r.ctx)
	a.mu.Lock()
	a.stepCancel = stepCancel
	a.mu.Unlock()

	var stream ResponseStream
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		stream, err = r.cfg.Provider.Generate(stepCtx, req)
		if err == nil {
			break
		}
		if !shouldRecover(r.cfg, err) || r.ctx.Err() != nil {
			break
		}
		select {
		case <-r.ctx.Done():
		case <-time.After(time.Duration(100*(1<<attempt)) * time.Millisecond):
		}
	}
	if err == nil {
		return stream, stepCtx, stepCancel, stepProceed
	}

	a.mu.Lock()
	a.stepCancel = nil
	a.mu.Unlock()
	stepCancel()

	switch {
	case r.ctx.Err() != nil:
		r.status = TurnCancelled
		r.err = ErrTurnCancelled
	case shouldRecover(r.cfg, err) && r.depth < maxRecoveries(r.cfg):
		// The reference recovers a transport interruption with the same
		// recovery copy, on the same turn.
		r.depth++
		a.injectRecovery()
		return nil, nil, nil, stepBoundary
	case shouldRecover(r.cfg, err):
		r.status = TurnError
		r.err = fmt.Errorf("%w after %d attempts: %v", ErrAutoContinueLimit, r.depth, err)
		a.emitError(r.h, r.err)
	default:
		r.status = TurnError
		r.err = err
		a.emitError(r.h, err)
	}
	return nil, nil, nil, stepHalt
}

// beginStep stages the step record before its first chunk arrives, so a host
// snapshot taken mid-step sees the step in flight.
func (r *turnRun) beginStep(steer, recovery []string) *stepRun {
	step := Step{
		Index:       r.stepIndex,
		GlobalIndex: r.rec.StartStep + len(r.rec.Steps),
		Status:      StepRunning,
		Steer:       steer,
		Recovery:    recovery,
		ToolCalls:   make([]ToolCall, 0),
		ToolResults: make([]ToolResult, 0),
		StartedAt:   r.act.now(),
	}
	r.rec.Steps = append(r.rec.Steps, step)
	r.act.trajectory.updateTurn(r.rec)

	return &stepRun{
		index:      len(r.rec.Steps) - 1,
		step:       step,
		normalizer: NewThoughtNormalizer(),
	}
}

// consume drains the stream into the step until it ends or fails.
func (r *turnRun) consume(stream ResponseStream, sr *stepRun, stepCtx context.Context, stepCancel context.CancelFunc) {
	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			r.flush(sr)
			break
		}
		if err != nil {
			r.flush(sr)
			sr.interrupted = r.streamError(err, stepCtx)
			break
		}
		for _, nc := range sr.normalizer.Feed(chunk) {
			r.absorb(sr, nc)
		}
	}
	_ = stream.Close()

	a := r.act
	a.mu.Lock()
	a.stepCancel = nil
	a.mu.Unlock()
	stepCancel()
}

// flush emits whatever the normalizer held back when the stream ended.
func (r *turnRun) flush(sr *stepRun) {
	for _, chunk := range sr.normalizer.Flush() {
		r.absorb(sr, chunk)
	}
}

// streamError decides what a Recv failure means. It reports whether the partial
// step should be kept and the turn continued with the recovery instruction.
func (r *turnRun) streamError(err error, stepCtx context.Context) bool {
	switch {
	case r.ctx.Err() != nil:
		r.status = TurnCancelled
		r.err = ErrTurnCancelled
	case stepCtx.Err() != nil:
		// Step generation was cut short by a steering interruption; the turn
		// itself is healthy, so the step is simply finished.
	case shouldRecover(r.cfg, err):
		if r.depth < maxRecoveries(r.cfg) {
			return true
		}
		r.status = TurnError
		r.err = fmt.Errorf("%w after %d attempts: %v", ErrAutoContinueLimit, r.depth, err)
		r.act.emitError(r.h, r.err)
	default:
		r.status = TurnError
		r.err = err
		r.act.emitError(r.h, err)
	}
	return false
}

// absorb folds one normalized chunk into the step and emits what it carries.
func (r *turnRun) absorb(sr *stepRun, chunk StreamChunk) {
	if chunk.FinishReason != "" {
		sr.finishReason = chunk.FinishReason
	}
	if chunk.Thought != "" {
		sr.thought.WriteString(chunk.Thought)
		ev := chunk.ThoughtEvent
		if ev == nil {
			ev = &ThoughtEvent{Source: ThoughtSourceGeneric, Content: chunk.Thought}
		}
		r.h.emit(Event{
			Type:         EventThought,
			ActorID:      r.act.id,
			Timestamp:    r.act.now(),
			Thought:      chunk.Thought,
			ThoughtEvent: ev,
		})
	}
	if chunk.Delta != "" {
		sr.text.WriteString(chunk.Delta)
		r.h.emit(Event{
			Type:      EventDelta,
			ActorID:   r.act.id,
			Timestamp: r.act.now(),
			Delta:     chunk.Delta,
		})
	}
	if len(chunk.ToolCalls) > 0 {
		sr.step.ToolCalls = append(sr.step.ToolCalls, chunk.ToolCalls...)
	}
	if chunk.Usage != nil {
		sr.usage.Add(chunk.Usage)
		r.usage.Add(chunk.Usage)
		r.h.emit(Event{
			Type:      EventUsage,
			ActorID:   r.act.id,
			Timestamp: r.act.now(),
			Usage:     chunk.Usage,
		})
	}
}

// stepOutcome says how a step's terminal state differs from the default. The
// zero value derives the status from the turn's outcome and records the step
// without adding its text to the turn's final output.
type stepOutcome struct {
	// status overrides the derived status, for a step that ended in a state the
	// turn outcome does not describe (an interruption).
	status StepStatus
	// reason is the finish reason to record when the model gave none.
	reason string
	// keepOutput appends the step's text to the turn's final output.
	keepOutput bool
	// dropCalls discards tool calls and results from a response that was cut
	// short, so they are never executed or resent (AGY 1.5.14).
	dropCalls bool
	// dropIfEmpty removes the step when it carries nothing the user saw, which
	// is what a call that failed before emitting text looks like.
	dropIfEmpty bool
	// pairCalls adds a synthetic result for each tool call that never ran, so
	// the transcript never holds an assistant call without its result.
	pairCalls bool
}

// finalizeStep records a step's terminal state and stages it into the
// trajectory. Every exit from a step funnels through here, so the ways a step
// can end cannot drift apart.
func (r *turnRun) finalizeStep(sr *stepRun, o stepOutcome) Step {
	step := sr.step
	step.Delta = sr.text.String()
	step.Thought = sr.thought.String()

	switch {
	case o.status != "":
		step.Status = o.status
	case r.err != nil:
		step.Status = stepStatusFor(r.status)
	default:
		step.Status = StepDone
	}
	step.FinishReason = firstNonEmpty(sr.finishReason, firstNonEmpty(o.reason, string(step.Status)))
	step.CompletedAt = r.act.now()
	step.Usage = tokenUsagePtr(sr.usage)

	if o.dropCalls {
		step.ToolCalls = nil
		step.ToolResults = nil
	}
	if o.pairCalls {
		step = pairMissingCalls(step)
	}

	if o.dropIfEmpty && !hasStepContent(step) {
		r.rec.Steps = r.rec.Steps[:sr.index]
		r.act.trajectory.updateTurn(r.rec)
		return step
	}

	r.rec.Steps[sr.index] = step
	if o.keepOutput {
		r.out.WriteString(step.Delta)
	}
	r.act.trajectory.updateTurn(r.rec)
	return step
}

// execTools runs the step's tool calls in order. A call that is not registered
// or not approved still produces a result, so the model always sees an answer
// for every call it made.
func (r *turnRun) execTools(sr *stepRun) {
	a := r.act
	for _, call := range sr.step.ToolCalls {
		if r.ctx.Err() != nil {
			r.status = TurnCancelled
			r.err = ErrTurnCancelled
			return
		}
		r.h.emit(Event{
			Type:      EventToolCallStarted,
			ActorID:   a.id,
			Timestamp: a.now(),
			ToolCall:  &call,
		})

		tool, exists := r.cfg.tools.Get(call.Name)
		if !exists {
			r.recordToolResult(sr, call, ToolResult{
				ToolCallID: call.ID,
				Error:      fmt.Sprintf("tool %q not registered", call.Name),
			})
			continue
		}

		if tool.RequiresApproval(call.Input) {
			approved, feedback, ok := r.awaitApproval(call)
			if !ok {
				return
			}
			if !approved {
				r.recordToolResult(sr, call, ToolResult{
					ToolCallID: call.ID,
					Error:      fmt.Sprintf("execution denied by user: %s", feedback),
				})
				continue
			}
		}

		callCtx := ContextWithToolCallID(r.ctx, call.ID)
		callCtx = ContextWithToolStepIndex(callCtx, sr.step.GlobalIndex)
		res, execErr := tool.Execute(callCtx, call.Input)
		res.ToolCallID = call.ID
		if execErr != nil && res.Error == "" {
			res.Error = execErr.Error()
		}
		r.recordToolResult(sr, call, res)
	}
}

// recordToolResult appends a result and announces it.
func (r *turnRun) recordToolResult(sr *stepRun, call ToolCall, res ToolResult) {
	sr.step.ToolResults = append(sr.step.ToolResults, res)
	r.h.emit(Event{
		Type:       EventToolCallFinished,
		ActorID:    r.act.id,
		Timestamp:  r.act.now(),
		ToolCall:   &call,
		ToolResult: &res,
	})
}

// awaitApproval blocks until the call is approved, denied, cancelled or the
// actor shuts down. It reports false when the turn must stop, in which case
// r.err is set.
func (r *turnRun) awaitApproval(call ToolCall) (approved bool, feedback string, ok bool) {
	a := r.act
	if err := a.fsm.Transition(StateWaitingApproval, call.ID); err != nil {
		r.status = TurnError
		r.err = err
		return false, "", false
	}

	// Drop anything a previous wait left behind. A duplicate Approve can only
	// target the call that is waiting now (the state check rejects everything
	// else), so this drain makes a stale decision impossible to consume.
	select {
	case <-a.approvalWake:
	default:
	}
	a.mu.Lock()
	a.pendingApproval = nil
	a.mu.Unlock()

	r.h.emit(Event{
		Type:      EventApprovalRequired,
		ActorID:   a.id,
		Timestamp: a.now(),
		ToolCall:  &call,
	})

	select {
	case <-r.ctx.Done():
		r.status = TurnCancelled
		r.err = ErrTurnCancelled
		return false, "", false
	case <-a.ctx.Done():
		r.status = TurnCancelled
		r.err = ErrActorClosed
		return false, "", false
	case <-a.approvalWake:
		a.mu.Lock()
		decision := a.pendingApproval
		a.pendingApproval = nil
		a.mu.Unlock()
		if decision != nil && decision.toolCallID == call.ID {
			approved = decision.approved
			feedback = decision.feedback
		} else {
			// A decision for another call is never applied.
			feedback = "approval id mismatch"
		}
	}

	// Transition back to running.
	_ = a.fsm.Transition(StateRunning, "")
	return approved, feedback, true
}

// truncated reports whether the model stopped because it hit the output cap.
func (r *turnRun) truncated(finishReason string) bool {
	if finishReason != "length" && finishReason != "MAX_TOKENS" {
		return false
	}
	return r.act.config.AutoContinueEnabled()
}

// terminated reports whether a tool result asked the turn to stop.
func terminated(step Step) bool {
	for _, res := range step.ToolResults {
		if res.Terminate {
			return true
		}
	}
	return false
}

// hasStepContent reports whether a partial step carries anything the user saw.
func hasStepContent(step Step) bool {
	return step.Delta != "" || step.Thought != "" || len(step.ToolCalls) > 0
}

// stepStatusFor maps a turn outcome to the step status of a partial step.
func stepStatusFor(turnStatus TurnStatus) StepStatus {
	if turnStatus == TurnCancelled {
		return StepCancelled
	}
	return StepError
}

// firstNonEmpty returns a when set, else b.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// tokenUsagePtr copies a step's own usage; a zero count is nil.
func tokenUsagePtr(u TokenUsage) *TokenUsage {
	if u == (TokenUsage{}) {
		return nil
	}
	cp := u
	return &cp
}

// pairMissingCalls adds a synthetic result for every tool call that was
// streamed but never executed, so the conversation never carries an assistant
// tool call without its result.
func pairMissingCalls(step Step) Step {
	if len(step.ToolCalls) == 0 {
		return step
	}
	done := make(map[string]bool, len(step.ToolResults))
	for _, res := range step.ToolResults {
		done[res.ToolCallID] = true
	}
	for _, call := range step.ToolCalls {
		if done[call.ID] {
			continue
		}
		step.ToolResults = append(step.ToolResults, ToolResult{
			ToolCallID: call.ID,
			Error:      "not executed: step " + string(step.Status),
		})
	}
	return step
}

// lastStepCopy returns a copy of the most recent step, or nil.
func lastStepCopy(steps []Step) *Step {
	if len(steps) == 0 {
		return nil
	}
	cp := cloneStep(steps[len(steps)-1])
	return &cp
}
