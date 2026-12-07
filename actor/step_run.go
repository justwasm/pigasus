package actor

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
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

	if r.retryStep {
		// The provider refused the request for carrying too much history, and
		// the refusal arrived inside an open stream. The context is already
		// folded, so the refused step is discarded and the same step runs again
		// on the new context: the retry regenerates whatever this one produced,
		// and a refusal is a request-validation failure that carries nothing.
		//
		// This is deliberately not the interrupted path below: no continuation
		// copy is queued, because nothing was interrupted.
		r.retryStep = false
		r.finalizeStep(sr, stepOutcome{dropCalls: true, dropIfEmpty: true})
		return true
	}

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
	case r.recoverRejectedCall(err):
		// The provider refused the request for carrying too much history and
		// the policy replaced the context; retry the step on the new one.
		// This is tried before the transport-recovery cases: replaying the
		// same too-long request would only be refused again.
		return nil, nil, nil, stepBoundary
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
	case r.recoverRejectedCall(err):
		// The history-limit refusal can also arrive after the stream opened: the
		// gateway reports a refused request as an SSE error frame, and xingchi's
		// Responses endpoint answers `response.failed` with
		// `context_length_exceeded` on an already-open 200 stream. The policy
		// folded the context, so the step is retried rather than failing a turn
		// whose only problem was the size of what it sent.
		r.retryStep = true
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

	// A step the model produced without saying or asking anything is not a
	// step: it has no text, no reasoning and no tool call, so every reader of
	// the trajectory — the TUI's transcript, the Web UI's conversation, the
	// replay that builds the next turn's context — has to special-case a blank
	// row that means nothing.
	//
	// This used to be gated on o.dropIfEmpty, which only the error exit set, so
	// a clean stream that produced no content was recorded. Measured
	// 2026-12-02 on a live remote host: a turn whose permission card was
	// answered "deny" carried an empty planner-response step between the user
	// message and the tool step.
	//
	// An interrupted or errored step keeps its place: o.status is set by those
	// exits, and the user is owed the row that says the turn stopped there.
	emptyStep := !hasStepContent(step) && o.status == ""
	if emptyStep {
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

// execTools runs the step's tool calls.
//
// The calls a model emits in one step are usually independent — "read these
// four files", "grep these three patterns" — and running them one after another
// is pure latency: the model already decided it needed all of them, and nothing
// downstream requires the first to finish before the second starts. So a batch
// runs concurrently, and the results are stored in the model's own order.
//
// Two things keep this safe:
//
//   - **Approval is serial.** `awaitApproval` drives the actor's state machine
//     (StateWaitingApproval -> approve/deny) and parks on a single
//     `approvalWake` channel, so it can only ever ask about one call at a time.
//     A call that needs approval therefore runs as a barrier: the batch drains,
//     the question is asked, and the next batch starts after the answer. A step
//     whose calls all ask degrades to the old sequential behaviour.
//   - **Failures are reported in order.** The first error in the model's order
//     becomes the turn's error, not whichever goroutine happened to finish
//     first, so a cancelled or failing turn reports the same call it always did.
//
// # What it deliberately does not do
//
// **It does not serialise shell commands.** Two `run_command` calls in one step
// now overlap, so two commands that write the same file race, and the last
// writer wins. Measured 2026-12-02 (actor/concurrent_shell_test.go): two
// commands writing one path both ran, the file held the second one's value.
//
// That is a deliberate choice, reviewed and kept, not an oversight:
//
//   - The executor cannot know which paths a command touches — it is a string
//     handed to a shell — so the only way to make it safe is to serialise every
//     command, which gives back the whole win (8 x 300 ms: 301 ms parallel vs
//     2.407 s serial).
//   - A model that needs two commands ordered already has to emit them in
//     separate steps; emitting them together is the model saying it wants them
//     together. Same contract as a user typing both into a terminal.
//   - The failure mode is "later write wins", the same as two shell panes —
//     not corruption, not a hang.
//
// If that trade is ever revisited, the honest alternative is to keep only the
// read-only tools concurrent; it is recorded in docs/guide/performance.md so the
// decision is not silently re-litigated.
//
// A call that is not registered or not approved still produces a result, so the
// model always sees an answer for every call it made.
func (r *turnRun) execTools(sr *stepRun) {
	a := r.act

	// results[i] is the outcome of ToolCalls[i]. Written by one goroutine per
	// index, read only after every goroutine has finished.
	results := make([]*toolOutcome, len(sr.step.ToolCalls))

	for start := 0; start < len(sr.step.ToolCalls); {
		if r.ctx.Err() != nil {
			r.status = TurnCancelled
			r.err = ErrTurnCancelled
			return
		}

		// Batch: the maximal run of calls from `start` that need no approval.
		end := start
		for end < len(sr.step.ToolCalls) {
			tool, exists := r.cfg.tools.Get(sr.step.ToolCalls[end].Name)
			if exists && tool.RequiresApproval(sr.step.ToolCalls[end].Input) {
				break
			}
			end++
		}

		if end > start {
			r.runBatchConcurrently(sr, start, end, results)
			if r.ctx.Err() != nil {
				r.status = TurnCancelled
				r.err = ErrTurnCancelled
				return
			}
		}
		if end >= len(sr.step.ToolCalls) {
			break
		}

		// The barrier call: ask, then run it alone.
		call := sr.step.ToolCalls[end]
		r.h.emit(Event{
			Type:      EventToolCallStarted,
			ActorID:   a.id,
			Timestamp: a.now(),
			ToolCall:  &call,
		})
		approved, feedback, ok := r.awaitApproval(call)
		if !ok {
			return
		}
		if !approved {
			results[end] = &toolOutcome{result: ToolResult{
				ToolCallID: call.ID,
				Error:      fmt.Sprintf("execution denied by user: %s", feedback),
				// A gated call always runs alone, so its batch is itself.
				BatchIndex: 0,
				BatchSize:  1,
			}}
			start = end + 1
			continue
		}
		tool, _ := r.cfg.tools.Get(call.Name)
		results[end] = r.executeOne(sr, call, tool)
		start = end + 1
	}

	// Store the results in the model's order, then report the first failure.
	for _, out := range results {
		if out == nil {
			continue
		}
		sr.step.ToolResults = append(sr.step.ToolResults, out.result)
		r.h.emit(Event{
			Type:       EventToolCallFinished,
			ActorID:    a.id,
			Timestamp:  a.now(),
			ToolCall:   &out.call,
			ToolResult: &out.result,
		})
	}
}

// toolOutcome is one call's result, held until the batch finishes so the
// results can be stored in the model's order.
type toolOutcome struct {
	call   ToolCall
	result ToolResult
}

// runBatchConcurrently runs ToolCalls[start:end] — a run that needs no
// approval — in parallel.
//
// The calls are claimed through a shared cursor rather than a fixed split, so
// the goroutines do not have to know each other's cost: an expensive first call
// does not leave the others waiting for a worker that was given nothing.
func (r *turnRun) runBatchConcurrently(sr *stepRun, start, end int, results []*toolOutcome) {
	const maxWorkers = 8
	n := end - start
	workers := n
	if workers > maxWorkers {
		workers = maxWorkers
	}
	// OPENAGY_SERIAL_TOOLS=1 forces the pre-419f78c6 behaviour.
	//
	// This exists so the parallel change can be *measured* against the code it
	// replaced without building two binaries: the same binary, one environment
	// variable, and the only difference between the arms is whether a batch
	// overlaps. A comparison built from two checkouts would confound the
	// change with anything else that moved between them.
	if os.Getenv("OPENAGY_SERIAL_TOOLS") != "" {
		workers = 1
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	next := start
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= end {
					return
				}
				call := sr.step.ToolCalls[i]
				r.h.emit(Event{
					Type:      EventToolCallStarted,
					ActorID:   r.act.id,
					Timestamp: r.act.now(),
					ToolCall:  &call,
				})
				tool, exists := r.cfg.tools.Get(call.Name)
				if !exists {
					results[i] = &toolOutcome{call: call, result: ToolResult{
						ToolCallID: call.ID,
						Error:      fmt.Sprintf("tool %q not registered", call.Name),
					}}
					continue
				}
				out := r.executeOne(sr, call, tool)
				out.result.BatchIndex = i - start
				// The batch's real width, not the slice's length: with
				// OPENAGY_SERIAL_TOOLS the calls are still one slice but they
				// run one at a time, and a view that showed "3 in parallel"
				// would be lying about what happened.
				out.result.BatchSize = workers
				results[i] = out
			}
		}()
	}
	wg.Wait()
}

// executeOne runs one call and returns its outcome. It is the body the
// sequential path and the concurrent path share, so both report a call the same
// way.
func (r *turnRun) executeOne(sr *stepRun, call ToolCall, tool Tool) *toolOutcome {
	callCtx := ContextWithToolCallID(r.ctx, call.ID)
	callCtx = ContextWithToolStepIndex(callCtx, sr.step.GlobalIndex)
	started := r.act.now()
	res, execErr := tool.Execute(callCtx, call.Input)
	res.ToolCallID = call.ID
	if execErr != nil && res.Error == "" {
		res.Error = execErr.Error()
	}
	res.StartedAt = started
	res.FinishedAt = r.act.now()
	return &toolOutcome{call: call, result: res}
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
