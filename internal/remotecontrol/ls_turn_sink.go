// Package remotecontrol — ls_turn_sink.go: the sink that publishes a
// turn onto the trajectory while the model is still talking.
//
// The Web UI renders a conversation from the trajectory, so a turn that
// is only written when it ends is a turn the user watches nothing
// happen through. This sink writes every delta onto the trajectory as
// it arrives: the answer grows in place, the tool calls appear one by
// one, and the thinking becomes visible before the first word of the
// answer.
//
// 【一手】 the Web UI's planner-response renderer reads the thinking
// off the step (`rawThinking || thinking`) and the "Thought for Ns"
// label off `thinkingDuration.seconds`, and the live label counts
// from `metadata.viewableAt`. A step that is published only at the end
// of the turn shows all three at once — or none of them.
package remotecontrol

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

// lsStepStatusGenerating is exa.cortex_pb.CortexStepStatus.GENERATING —
// the step is still being written.
const lsStepStatusGenerating = 8

// lsTrajectorySink publishes a turn's steps onto the trajectory.
//
// One model message is one planner-response step: a tool call ends the
// message that asked for it, so the next message starts a new step.
// That is the order the reference's own trajectory has — the answer,
// then the tool call it triggered, then the next answer.
type lsTrajectorySink struct {
	inner cascades.EventSink
	traj  *lsTrajectory

	mu              sync.Mutex
	replyStep       int
	runningToolIdx  int
	runningStoreIdx int
	reply           strings.Builder
	thinking        strings.Builder
	// usage is the turn's token accounting, when the backend reported one.
	// It rides the planner-response step's metadata, which is where the Web
	// UI's renderer reads it.
	usage *cascades.Usage
	// notices are the turn's user-facing notices (retries, recovery), in
	// arrival order. They ride the answer step's metadata too.
	notices []string
	// pendingApprovalStep is the step index of a tool call waiting on the
	// user. -1 means none.
	pendingApprovalStep int
	// approvalHost is the registry an approval's answer arrives through, and
	// turnCtx is the turn it belongs to. Both are set by
	// SetApprovalTransport; a nil host means the answer cannot be received,
	// so an approval is denied rather than left on screen unanswered.
	approvalHost *lsInteractionHost
	turnCtx      context.Context
	viewable            time.Time
	thinkFrom           time.Time
	thinkTo             time.Time
	tools               int
	// stored holds the turn's steps in the shape the conversation
	// store keeps them. The store's rows are the reference's own, so
	// the turn is appended to them in the order the reference uses:
	// the answer, then the tool calls it triggered, then the next
	// answer.
	stored []convstore.Step
}

// newLSTrajectorySink returns a sink that writes onto traj and
// forwards every event to inner.
func newLSTrajectorySink(traj *lsTrajectory, inner cascades.EventSink) *lsTrajectorySink {
	return &lsTrajectorySink{
		traj:            traj,
		inner:           inner,
		replyStep:       -1,
		runningToolIdx:  -1,
		runningStoreIdx: -1,
	}
}

// OnState forwards the state frame.
func (s *lsTrajectorySink) OnState(cascade *cascades.Cascade, frame cascades.StateFrame) {
	if s.inner != nil {
		s.inner.OnState(cascade, frame)
	}
}

// OnTextDelta publishes the answer as it grows.
func (s *lsTrajectorySink) OnTextDelta(cascade *cascades.Cascade, delta string) {
	if s.inner != nil {
		s.inner.OnTextDelta(cascade, delta)
	}
	if delta == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reply.WriteString(delta)
	s.publishLocked(lsStepStatusGenerating, 0)
}

// OnThought publishes the thinking as it grows.
//
// The thinking is published before the first word of the answer, so
// the Web UI's collapsible panel opens on the model's reasoning and
// not on the answer.
func (s *lsTrajectorySink) OnThought(cascade *cascades.Cascade, text string) {
	if text == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.thinkFrom.IsZero() {
		s.thinkFrom = now
	}
	s.thinkTo = now
	s.thinking.WriteString(text)
	s.publishLocked(lsStepStatusGenerating, 0)
}

// OnThinkingDelta is OnThought under the name a streaming session uses.
//
// The two names exist because the local engine's sink writes thoughts and the
// remote session streams them; both end up on the same trajectory field, which
// is what a client reads as "the model's reasoning".
func (s *lsTrajectorySink) OnThinkingDelta(cascade *cascades.Cascade, delta string) {
	s.OnThought(cascade, delta)
}

// OnUsage records the turn's token accounting on the trajectory step.
//
// Usage rides the planner-response step's metadata, which is where the Web UI's
// own renderer reads it. Without this a remote client shows no cost at all: the
// host knew the numbers and dropped them here.
func (s *lsTrajectorySink) OnUsage(u *cascades.Usage) {
	if u == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = &cascades.Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
		ReasoningTokens:  u.ReasoningTokens,
		CachedTokens:     u.CachedTokens,
	}
	s.publishLocked(lsStepStatusGenerating, 0)
}

// OnToolCallStart publishes the tool call as it begins executing.
//
// The tool call ends the message that asked for it, so the reply step
// is closed before the running tool step is appended. This marks the step
// as RUNNING so the Web UI displays its loading/spinner card.
func (s *lsTrajectorySink) OnToolCallStart(cascade *cascades.Cascade, call cascades.ToolCall) {
	if s.inner != nil {
		s.inner.OnToolCallStart(cascade, call)
	}
	if call.Name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.closeReplyLocked(lsStepStatusDone, s.thinkingDurationLocked())
	step := lsToolCallStepAt(lsStepStatusRunning, call.Name, string(call.Args), "")
	if s.traj != nil {
		s.runningToolIdx = s.traj.Append(step)
	}
	s.stored = append(s.stored, convstore.Step{
		Type:     convstore.StepToolCall,
		Status:   lsStepStatusRunning,
		ToolName: call.Name,
		ToolArgs: string(call.Args),
	})
	s.runningStoreIdx = len(s.stored) - 1
}

// OnToolCall publishes the tool call as it completes.
//
// If OnToolCallStart was previously called, the step is updated in place
// to DONE status with the tool's result, waking any waiting Web UI stream.
// Otherwise, the reply step is closed and a new completed step is appended.
func (s *lsTrajectorySink) OnToolCall(cascade *cascades.Cascade, call cascades.ToolCall) {
	if s.inner != nil {
		s.inner.OnToolCall(cascade, call)
	}
	if call.Name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.tools++
	if s.runningToolIdx >= 0 {
		step := lsToolCallStepAt(lsStepStatusDone, call.Name, string(call.Args), call.Result)
		if s.traj != nil {
			lsStampStepInfo(step, s.traj.conversationID, s.traj.trajectoryID, s.runningToolIdx)
			s.traj.Update(s.runningToolIdx, step)
		}
		if s.runningStoreIdx >= 0 && s.runningStoreIdx < len(s.stored) {
			s.stored[s.runningStoreIdx].Status = lsStepStatusDone
			s.stored[s.runningStoreIdx].ToolResult = call.Result
		}
		s.runningToolIdx = -1
		s.runningStoreIdx = -1
		return
	}

	s.closeReplyLocked(lsStepStatusDone, s.thinkingDurationLocked())
	if s.traj != nil {
		s.traj.Append(lsToolCallStep(call.Name, string(call.Args), call.Result))
	}
	s.stored = append(s.stored, convstore.Step{
		Type:       convstore.StepToolCall,
		Status:     lsStepStatusDone,
		ToolName:   call.Name,
		ToolArgs:   string(call.Args),
		ToolResult: call.Result,
	})
}

// OnError forwards the error.
func (s *lsTrajectorySink) OnError(cascade *cascades.Cascade, err error) {
	if s.inner != nil {
		s.inner.OnError(cascade, err)
	}
	// The failure step goes into the trajectory, which is the only channel a
	// mesh client reads. It used to be forwarded to `inner` only — a
	// websocket sink — so a remote client saw an empty trajectory and reported
	// "the turn produced no text" for a turn that had failed with "model … is
	// not configured". Measured 2026-12-01 against a host started without
	// providers.json.
	if err == nil || s.traj == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// There is no error step type in the trajectory the Web UI renders, so the
	// failure rides on a planner response: the answer slot is the one place a
	// client already reads. The text names the model and the file to fix,
	// because the error carries both.
	step := map[string]any{
		"type":   lsStepTypePlannerResponse,
		"status": lsStepStatusDone,
		"metadata": map[string]any{
			"source": lsStepSourceModel,
		},
		"plannerResponse": map[string]any{
			"response": err.Error(),
		},
	}
	if s.traj != nil {
		s.traj.Append(step)
	}
}

// OnUserInteraction forwards the interaction request.
func (s *lsTrajectorySink) OnUserInteraction(cascade *cascades.Cascade, intr *cascades.PendingInteraction) {
	if s.inner != nil {
		s.inner.OnUserInteraction(cascade, intr)
	}
}

// Finish closes the turn: the last reply step is marked done and the
// thinking duration is stamped on it.
//
// The result carries the tool calls the turn made. The ones the sink
// already published are not repeated; the ones it never saw — a
// backend that does not stream — are appended now.
func (s *lsTrajectorySink) Finish(res cascades.Result, duration time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runningToolIdx >= 0 {
		status := s.finishStatus()
		if s.runningStoreIdx >= 0 && s.runningStoreIdx < len(s.stored) {
			s.stored[s.runningStoreIdx].Status = int64(status)
			step := lsToolCallStepAt(status, s.stored[s.runningStoreIdx].ToolName, s.stored[s.runningStoreIdx].ToolArgs, s.stored[s.runningStoreIdx].ToolResult)
			if s.traj != nil {
				lsStampStepInfo(step, s.traj.conversationID, s.traj.trajectoryID, s.runningToolIdx)
				s.traj.Update(s.runningToolIdx, step)
			}
		}
		s.runningToolIdx = -1
		s.runningStoreIdx = -1
	}
	if s.reply.Len() == 0 && res.Reply != "" {
		s.reply.WriteString(lsStripThink(res.Reply))
	}
	for _, tc := range lsUnseenToolCalls(res.ToolCalls, s.tools) {
		if tc.Name == "" {
			continue
		}
		s.traj.Append(lsToolCallStep(tc.Name, string(tc.Args), tc.Result))
		s.stored = append(s.stored, convstore.Step{
			Type:       convstore.StepToolCall,
			Status:     lsStepStatusDone,
			ToolName:   tc.Name,
			ToolArgs:   string(tc.Args),
			ToolResult: tc.Result,
		})
	}
	s.closeReplyLocked(s.finishStatus(), duration)
}

// finishStatus is the status the turn's last step ends with.
//
// A turn the user stopped ends interrupted: the Web UI shows the badge
// "INTERRUPTED" instead of a finished answer that stops mid-sentence.
//
// The trajectory's flag is still set when the sink is finished with —
// the trajectory clears it only after the turn returned (see
// lsTrajectory.FinishTurn).
func (s *lsTrajectorySink) finishStatus() int {
	if s.traj != nil && s.traj.Interrupted() {
		return lsStepStatusInterrupted
	}
	return lsStepStatusDone
}

// lsUnseenToolCalls returns the tool calls the sink did not publish
// yet.
func lsUnseenToolCalls(calls []cascades.ToolCall, seen int) []cascades.ToolCall {
	if seen < 0 || seen >= len(calls) {
		return nil
	}
	return calls[seen:]
}

// closeReplyLocked marks the current reply step done and starts a new
// one for the next message.
func (s *lsTrajectorySink) closeReplyLocked(status int, duration time.Duration) {
	if s.replyStep < 0 {
		return
	}
	s.publishLocked(status, duration)
	thinking := strings.TrimSpace(s.thinking.String())
	if reply := strings.TrimSpace(s.reply.String()); reply != "" {
		s.stored = append(s.stored, convstore.Step{
			Type:   convstore.StepModelResponse,
			Status: lsStepStatusDone,
			Text:   reply,
			// The thinking and its duration go into the stored blob
			// as well: the reference stores both, and the Web UI
			// renders the "Thought for Ns" panel from them. A step
			// without them shows the answer alone once the page is
			// reloaded and the history comes from the store.
			Thinking:         thinking,
			ThinkingDuration: duration,
		})
	}
	s.replyStep = -1
	s.reply.Reset()
	s.thinking.Reset()
	s.viewable = time.Time{}
	s.thinkFrom = time.Time{}
	s.thinkTo = time.Time{}
}

// StoredSteps returns the turn's steps in the shape the conversation
// store keeps them, in the order the reference stores them.
//
// The user's own message is not part of it: the caller adds it, so
// that a turn whose model never answered still leaves the message
// behind.
func (s *lsTrajectorySink) StoredSteps() []convstore.Step {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]convstore.Step, len(s.stored))
	copy(out, s.stored)
	return out
}

// thinkingDurationLocked is how long the current message's thinking
// took.
func (s *lsTrajectorySink) thinkingDurationLocked() time.Duration {
	if s.thinkFrom.IsZero() || s.thinkTo.IsZero() {
		return 0
	}
	return s.thinkTo.Sub(s.thinkFrom)
}

// publishLocked writes the current reply step onto the trajectory —
// creating it the first time and replacing it afterwards.
//
// A zero duration leaves the thinking duration off the step: the Web
// UI counts the live label from `metadata.viewableAt` and only reads
// the duration once the step is done.
func (s *lsTrajectorySink) publishLocked(status int, duration time.Duration) {
	if s.traj == nil {
		return
	}
	reply := s.reply.String()
	thinking := strings.TrimSpace(s.thinking.String())
	if reply == "" && thinking == "" {
		return
	}
	if s.viewable.IsZero() {
		s.viewable = time.Now()
	}
	step := lsPlannerResponseStepAt(status, reply, thinking, duration, s.viewable)
	lsAttachUsage(step, s.usage)
	lsAttachNotices(step, s.notices)
	if s.replyStep < 0 {
		s.replyStep = s.traj.Append(step)
		return
	}
	s.traj.Update(s.replyStep, step)
}

// OnApproval publishes a tool call the policy wants approved as a step that is
// waiting on the user, and registers the entry the answer RPC resolves.
//
// This used to append the step and stop there. Nothing was in the pending
// registry, so the client's answer — which names the trajectory and the step
// index — found no entry and got "Interaction not found", while the actor stayed
// parked for ever: a turn that hangs with a card on screen and no way to answer
// it. Rendering a prompt is half the job; the prompt has to be answerable.
//
// The answer travels back by the closure the session put on the approval, not
// by this sink: the sink has the trajectory and the cascade, the session has the
// actor that is parked. The goroutine below is what joins the two, and it is a
// goroutine because this method runs on the turn's only event reader — blocking
// here would stop the events the answer produces.
func (s *lsTrajectorySink) OnApproval(a SessionApproval) {
	if s.traj == nil {
		return
	}
	req := interaction.Request{
		Kind:     interaction.KindPermission,
		ToolName: a.ToolName,
		Action:   a.ToolName,
		Target:   a.Target,
		Reason:   a.Reason,
	}
	s.mu.Lock()
	host := s.approvalHost
	ctx := s.turnCtx
	s.mu.Unlock()
	if host == nil || ctx == nil {
		// No registry to answer through: say so rather than leave a card that
		// cannot be clicked. Denying is the safe half and the user can redo.
		if a.Answer != nil {
			a.Answer(false, "the host has no permission transport; the call was denied")
		}
		return
	}
	index, intr, err := host.BeginAt(req, s.traj.Snapshot().TrajectoryID)
	if err != nil {
		if a.Answer != nil {
			a.Answer(false, err.Error())
		}
		return
	}
	s.mu.Lock()
	s.pendingApprovalStep = index
	s.mu.Unlock()
	go s.awaitApproval(ctx, host, index, intr, req, a)
}

// awaitApproval blocks on the user's answer and hands it to the parked actor.
func (s *lsTrajectorySink) awaitApproval(ctx context.Context, host *lsInteractionHost, index int, intr *cascades.PendingInteraction, req interaction.Request, a SessionApproval) {
	ans, cue, err := host.wait(ctx, intr, req)
	approved := false
	feedback := ""
	switch {
	case err != nil:
		feedback = err.Error()
	case ans.Cancelled:
		feedback = "the user dismissed the prompt"
	default:
		approved = ans.Allowed
		feedback = ans.Text
	}
	if a.Answer != nil {
		a.Answer(approved, feedback)
	}
	host.complete(index, req, cue, ans)
}

// SetApprovalTransport gives the sink the registry an approval's answer arrives
// through, and the turn's context so a cancelled turn releases the wait.
func (s *lsTrajectorySink) SetApprovalTransport(ctx context.Context, host *lsInteractionHost) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approvalHost = host
	s.turnCtx = ctx
}

// OnNotice records a notice the user should see: a retry, a recovery, anything
// that is not part of the answer. It rides the answer step's metadata, which is
// where a client reads it.
func (s *lsTrajectorySink) OnNotice(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = append(s.notices, text)
	s.publishLocked(lsStepStatusGenerating, 0)
}

// lsAttachNotices puts the turn's notices on a planner-response step.
func lsAttachNotices(step map[string]any, notices []string) {
	if len(notices) == 0 {
		return
	}
	meta, _ := step["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		step["metadata"] = meta
	}
	list := make([]map[string]any, 0, len(notices))
	for _, n := range notices {
		list = append(list, map[string]any{"kind": "notice", "text": n})
	}
	meta["notices"] = list
}

// lsAttachUsage puts the turn's token accounting on a planner-response step.
//
// The numbers ride `metadata.usage`, the field the Web UI's own renderer reads;
// a client that shows cost reads them from there. Nothing is written when the
// backend reported none, so "no usage" stays distinguishable from "zero".
func lsAttachUsage(step map[string]any, u *cascades.Usage) {
	if u == nil {
		return
	}
	meta, _ := step["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		step["metadata"] = meta
	}
	meta["usage"] = map[string]any{
		"promptTokens":     u.PromptTokens,
		"completionTokens": u.CompletionTokens,
		"totalTokens":      u.TotalTokens,
		"reasoningTokens":  u.ReasoningTokens,
		"cachedTokens":     u.CachedTokens,
	}
}
