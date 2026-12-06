// mesh_engine.go — a turn engine whose conversation runs on a remote host.
//
// RemoteAgentEngine drives the cloud *agent proxy*; this drives a pigasus/agy
// *host* over the WebRTC mesh. Both implement the same contract — Turn returns a
// channel of agentlink frames — so the TUI renders a remote turn with no
// knowledge of which one it is talking to.
//
// The turn itself happens on the other machine: its workspace, its model, its
// tools. This side sends the prompt and turns the resulting trajectory into the
// frames the TUI already knows how to draw.
package agentturn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

// MeshEngine runs turns on a remote host over an authenticated mesh session.
type MeshEngine struct {
	conn *remotesession.Conn
	// host is the instance id being driven, for the status line.
	host string
	// workspace is the directory the remote conversation starts in; empty
	// means the host's own.
	workspace string
	// borrowed marks an engine built over a connection someone else owns, so
	// Close stops the turns without closing the session underneath.
	borrowed bool

	mu      sync.Mutex
	cascade string
	closed  bool
	cancel  context.CancelFunc
	// permHandler is where a parked turn's question goes. Nil means there is
	// nobody to ask, and the answer is a denial rather than silence.
	permHandler PermissionHandler
	// model overrides the host's default for the next turn, set by `/model`.
	model string
	// pendingSteer is guidance the next prompt carries; the host has no
	// steering RPC, so it cannot reach a turn already running.
	pendingSteer []string
	// turnSeq guards against an older turn clearing a newer turn's cancel.
	turnSeq uint64
}

var _ Engine = (*MeshEngine)(nil)

// NewMeshEngine connects to host and returns an engine over it.
//
// The connection is made here rather than on the first turn so a bad host fails
// before the TUI opens, with a message the user can act on.
func NewMeshEngine(ctx context.Context, host, workspace string) (*MeshEngine, error) {
	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: host})
	if err != nil {
		return nil, err
	}
	return &MeshEngine{conn: conn, host: conn.Host(), workspace: workspace}, nil
}

// NewMeshEngineOver builds an engine on a connection someone else already
// opened.
//
// A host grants one mesh session per (client, target) pair, so a session that
// drives turns *and* terminals has to share one handshake. The owner of the
// connection closes it; Close here stops the turns but leaves the session alone.
func NewMeshEngineOver(host string, conn *remotesession.Conn, workspace string) (*MeshEngine, error) {
	if conn == nil {
		return nil, errors.New("mesh engine: no connection")
	}
	return &MeshEngine{conn: conn, host: host, workspace: workspace, borrowed: true}, nil
}

// Host reports the instance id being driven, for a status line.
func (e *MeshEngine) Host() string {
	if e == nil {
		return ""
	}
	return e.host
}

// DefaultModel is empty: the model belongs to the remote host, which resolves
// it from its own settings. Reporting a local one would be a lie the status line
// would repeat.
func (e *MeshEngine) DefaultModel() string { return "" }

// CascadeID is the remote conversation's id, once a turn has started.
func (e *MeshEngine) CascadeID() string {
	if e == nil {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cascade
}

// CancelTurn stops the turn that is running, on both sides.
//
// Cancelling the local context stops this side's watcher, and the local turn
// ends — but the host keeps running the model and the tools, which is the
// expensive half and the half with side effects. So the host is told too, with
// CancelCascade against the conversation's cascade id. Measured before this:
// Esc stopped the UI and the host finished the turn anyway.
//
// A host that refuses the cancel is reported in the log, not to the user: the
// local turn is already stopped, and a toast about a remote refusal would be the
// only thing the user saw after asking for less.
func (e *MeshEngine) CancelTurn() bool {
	if e == nil {
		return false
	}
	e.mu.Lock()
	cascade := e.cascade
	cancel := e.cancel
	e.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	if cascade != "" && e.conn != nil {
		go func() {
			// The turn context is gone by now, so the cancel request carries
			// its own, short one: it asks the host to stop, it does not wait
			// for anything.
			ctx, done := context.WithTimeout(context.Background(), 15*time.Second)
			defer done()
			if err := e.conn.Cancel(ctx, cascade); err != nil && meshDebugLogf != nil {
				meshDebugLogf("mesh: cancel %s: %v", cascade, err)
			}
		}()
	}
	return true
}

// Close ends the mesh session, which releases the host's cloud slot.
func (e *MeshEngine) Close() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	cancel := e.cancel
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if e.borrowed {
		// The owner closes the session; closing it here would break the
		// terminal service sharing the same handshake.
		return nil
	}
	return e.conn.Close()
}

// Turn sends one prompt to the remote host and streams the answer back.
func (e *MeshEngine) Turn(ctx context.Context, t Turn) (<-chan agentlink.Frame, error) {
	if e == nil || e.conn == nil {
		return nil, errors.New("mesh engine: not connected")
	}
	prompt := lastUserPrompt(t.History)
	if prompt == "" {
		return nil, errors.New("mesh engine: empty prompt")
	}

	turnCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		cancel()
		return nil, errors.New("mesh engine: closed")
	}
	e.turnSeq++
	seq := e.turnSeq
	e.cancel = cancel
	e.mu.Unlock()

	out := make(chan agentlink.Frame, 64)
	go func() {
		defer close(out)
		defer func() {
			e.mu.Lock()
			if e.turnSeq == seq {
				e.cancel = nil
			}
			e.mu.Unlock()
			cancel()
		}()
		e.runTurn(turnCtx, prompt, t.History, out)
	}()
	return out, nil
}

// ExecuteAction runs an engine action: `/model`, steering, cancel.
//
// These used to be answered by silence. `EngineBridge.Dispatch` type-asserts
// the optional interface and, when it is missing, returns nil — so `/model` on a
// remote session reported success and changed nothing. Reporting the action
// here is what makes the picker's answer true.
func (e *MeshEngine) ExecuteAction(ctx context.Context, action string, args string) (ActionResult, error) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "model":
		model := strings.TrimSpace(args)
		if model == "" {
			return ActionResult{Success: true, Message: "Model unchanged"}, nil
		}
		e.mu.Lock()
		e.model = model
		e.mu.Unlock()
		return ActionResult{Success: true, Message: fmt.Sprintf("Model set to %s", model)}, nil
	case "steer":
		if err := e.Steer(args); err != nil {
			return ActionResult{Success: false, Message: err.Error()}, err
		}
		return ActionResult{Success: true, Message: "Steering guidance queued"}, nil
	case "cancel":
		if e.CancelTurn() {
			return ActionResult{Success: true, Message: "Turn cancelled"}, nil
		}
		return ActionResult{Success: true, Message: "No active turn to cancel"}, nil
	}
	return ActionResult{Success: true, Message: "Action processed by mesh engine"}, nil
}

// Steer queues guidance for the next message.
//
// The host's LanguageServerService has no steering RPC — the Web UI steers a
// *local* turn through its own websocket, and nothing equivalent crosses the
// mesh. So guidance is held here and prepended to the next prompt: the model
// sees it before it acts, which is the part that matters. It cannot change a
// turn that is already running, and saying so would be a lie.
func (e *MeshEngine) Steer(instruction string) error {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return errors.New("agentturn: steer instruction cannot be empty")
	}
	e.mu.Lock()
	e.pendingSteer = append(e.pendingSteer, instruction)
	e.mu.Unlock()
	return nil
}

// PendingSteer returns the guidance waiting for the next turn.
func (e *MeshEngine) PendingSteer() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.pendingSteer...)
}

// PopSteer removes and returns the newest waiting instruction.
func (e *MeshEngine) PopSteer() (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.pendingSteer) == 0 {
		return "", false
	}
	last := e.pendingSteer[len(e.pendingSteer)-1]
	e.pendingSteer = e.pendingSteer[:len(e.pendingSteer)-1]
	return last, true
}

// ClearSteer drops the waiting guidance and reports what it dropped.
func (e *MeshEngine) ClearSteer() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	cleared := e.pendingSteer
	e.pendingSteer = nil
	return cleared
}

// SetPermissionHandler installs the host's prompt. An engine that ignores this
// cannot answer a parked turn, so the host would hang on the first request.
func (e *MeshEngine) SetPermissionHandler(h PermissionHandler) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.permHandler = h
	e.mu.Unlock()
}

// handleInteraction asks the user, then tells the host the answer.
//
// The host is *parked* while this runs: the turn does not advance until the
// answer arrives. A handler that fails or is absent therefore has to answer
// something — silence would leave the remote turn hung — so a missing handler
// denies, which is the safe half of the choice and the one the user can redo.
func (e *MeshEngine) handleInteraction(ctx context.Context, cascade string, intr *remotesession.PendingInteraction) {
	e.mu.Lock()
	h := e.permHandler
	e.mu.Unlock()

	decision := PermissionDecision{}
	if h != nil {
		req := PermissionRequest{
			Title:   intr.Title,
			Options: meshPermissionOptions(intr),
		}
		if intr.Prompt != "" {
			req.Title = intr.Prompt
		}
		if d, err := h(ctx, req); err == nil {
			decision = d
		}
	} else if meshDebugLogf != nil {
		meshDebugLogf("mesh: %s %q needs an answer but no permission handler is installed; denying", intr.Kind, intr.Prompt)
	}

	answer := meshInteractionAnswer(intr, decision)
	actx, done := context.WithTimeout(context.Background(), 20*time.Second)
	defer done()
	if err := e.conn.AnswerInteractionAt(actx, cascade, intr.TrajectoryID, intr.StepIndex, intr.ID, answer); err != nil {
		if meshDebugLogf != nil {
			meshDebugLogf("mesh: answer %s:%d: %v", intr.TrajectoryID, intr.StepIndex, err)
		}
	}
}

// meshPermissionOptions is what the modal lists: the host's own options when it
// names any, otherwise the two the host accepts for a permission request.
func meshPermissionOptions(intr *remotesession.PendingInteraction) []PermissionOption {
	if len(intr.Options) > 0 {
		out := make([]PermissionOption, 0, len(intr.Options))
		for _, o := range intr.Options {
			out = append(out, PermissionOption{ID: o.ID, Name: o.Name, Kind: o.Kind})
		}
		return out
	}
	return []PermissionOption{
		{ID: "allow", Name: "Allow", Kind: "allow"},
		{ID: "deny", Name: "Deny", Kind: "deny"},
	}
}

// meshInteractionAnswer renders the host's `response` for a decision.
//
// The shape is the host's own decoder (`lsAnswerFromResponse`): the body is an
// `exa.cortex_pb.CascadeUserInteraction` whose oneof member is at the top
// level. A permission answer is `{"permission":{"allow":<bool>}}` — the decoder
// reads `permission.allow`, not an option id — and a question answer is
// `{"askQuestion":{"responses":[{"question":…, "writeInResponse":…}]}}`. Getting
// this wrong is not a UI problem: the host stays parked until it decodes.
func meshInteractionAnswer(intr *remotesession.PendingInteraction, d PermissionDecision) string {
	if intr.Kind == "permission" {
		body := map[string]any{
			"permission": map[string]any{
				"allow": d.Approved || strings.EqualFold(strings.TrimSpace(d.OptionID), "allow") || strings.EqualFold(strings.TrimSpace(d.OptionID), "proceed"),
			},
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return "{}"
		}
		return string(raw)
	}
	text := d.Feedback
	if text == "" && d.Approved {
		text = "yes"
	}
	body := map[string]any{
		"askQuestion": map[string]any{
			"responses": []map[string]any{{
				"question":        intr.Prompt,
				"writeInResponse": text,
			}},
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// runTurn performs start/send/watch and writes the turn's events to out.
//
// The host runs the whole turn, so the client learns what happened by watching
// the conversation's trajectory while the send is in flight: the watcher turns
// each new step into the frame the TUI already draws. That is what makes a tool
// row appear while the tool is still running, and the answer grow in place
// instead of arriving in one lump.
//
// A step the watcher cannot map is dropped rather than guessed at: a wrong row
// is worse than a missing one.
func (e *MeshEngine) runTurn(ctx context.Context, prompt string, history []agentlink.Message, out chan<- agentlink.Frame) {
	e.mu.Lock()
	cascade := e.cascade
	e.mu.Unlock()

	// A conversation is created on the first turn and reused afterwards, so a
	// follow-up message continues it on the host.
	if cascade == "" {
		id, err := e.conn.Start(ctx, e.workspace)
		if err != nil {
			emitMeshError(out, err)
			return
		}
		e.mu.Lock()
		e.cascade = id
		e.mu.Unlock()
		cascade = id
	}

	// The send blocks for the whole turn on the host, so it runs beside the
	// watcher rather than in front of it.
	e.mu.Lock()
	model := e.model
	steer := append([]string(nil), e.pendingSteer...)
	e.pendingSteer = nil
	e.mu.Unlock()
	if len(steer) > 0 {
		// The host has no steering RPC, so guidance rides the prompt. It
		// cannot reach a turn already running; it reaches the next one, which
		// is the honest half of the feature.
		prompt = "Guidance from the user:\n- " + strings.Join(steer, "\n- ") + "\n\n" + prompt
	}
	sent := e.conn.SendAsyncWithHistory(ctx, remotesession.SendTurnRequest{
		CascadeID: cascade,
		Text:      prompt,
		Model:     model,
		History:   meshHistory(history),
	})
	events := e.conn.WatchTurn(ctx, cascade, sent)

	var reply, lastThinking string
	// answered remembers which prompts this turn has already handled: the
	// watcher re-emits a changed step, and the host's prompt step can change
	// (its metadata fills in) without being a second question.
	answered := map[string]bool{}
	for ev := range events {
		switch ev.Kind {
		case remotesession.TurnEventStep:
			// A step carrying a prompt stops the turn until someone answers.
			// Ignoring it hangs the turn, so it is handed to the host's
			// permission handler before the row is drawn: the modal the user
			// sees is what unblocks the host.
			//
			// The test is `Interaction != nil`, not `Waiting()`: the clone's
			// own host stamps the prompt's step with a status the reference
			// does not use for this, and a client that only recognised
			// WAITING hung every request-review turn with the card on screen.
			if intr := ev.Step.Interaction; intr != nil {
				key := intr.TrajectoryID + ":" + strconv.Itoa(intr.StepIndex)
				if !answered[key] {
					answered[key] = true
					e.handleInteraction(ctx, cascade, intr)
				}
				continue
			}
			reply, lastThinking = emitMeshStep(out, ev.Step, reply, lastThinking)
		case remotesession.TurnEventDone:
			if ev.Err != nil {
				emitMeshError(out, ev.Err)
				return
			}
		}
	}

	// The watcher's own stream is the source of truth for the turn's end, but
	// the answer it reported may be a partial planner response. Re-reading the
	// trajectory here is what makes the final text whole: the host publishes
	// the last chunk just before the handler returns.
	if final, err := e.conn.Reply(ctx, cascade); err == nil && final != "" && final != reply {
		reply = final
	}
	select {
	case out <- agentlink.Frame{Kind: agentlink.KindResult, Result: &agentlink.Result{Reply: reply}}:
	default:
	}
}

// meshHistory is the conversation as this side knows it, in the host's terms.
//
// Only the user and assistant text is sent: the host rebuilds the prompt and
// the tool steps are its own (it ran them). The last user message is the one
// being sent, so it is left out — sending it twice would duplicate the turn.
func meshHistory(history []agentlink.Message) []remotesession.HistoryTurn {
	if len(history) == 0 {
		return nil
	}
	// Drop the trailing user message: it is the prompt.
	end := len(history)
	if end > 0 && history[end-1].Role == "user" {
		end--
	}
	out := make([]remotesession.HistoryTurn, 0, end)
	for i := 0; i < end; i++ {
		text := strings.TrimSpace(history[i].Content)
		if text == "" {
			continue
		}
		switch history[i].Role {
		case "user", "assistant":
			out = append(out, remotesession.HistoryTurn{Role: history[i].Role, Text: text})
		}
	}
	return out
}

// thinkingDelta is the part of the reasoning the client has not seen.
//
// The trajectory carries the whole thinking so far, and the TUI's collector
// appends what it is given. Sending the whole thing per poll would repeat it.
// A host that rewrote its thinking (rather than extending it) reports the new
// text from scratch, which this handles by sending everything.
func thinkingDelta(full, last string) string {
	if full == "" || full == last {
		return ""
	}
	if strings.HasPrefix(full, last) {
		return full[len(last):]
	}
	return full
}

// emitMeshStep turns one trajectory step into the frame the TUI draws, and
// returns the planner text reported so far.
//
// A planner response carries the answer, and the TUI replaces its text on every
// text frame, so only the step's current text is sent — the collector resets
// before writing. A tool step is reported once, when it finishes, because a
// running tool has no result to show and the TUI's row is what carries the
// result.
func emitMeshStep(out chan<- agentlink.Frame, step remotesession.Step, reply, lastThinking string) (string, string) {
	if meshDebugLogf != nil {
		meshDebugLogf("mesh: step %d type=%d/%s status=%d tool=%t planner=%t text=%q",
			step.Index, step.Type, step.TypeName, step.Status, step.IsTool(), step.IsPlannerResponse(), truncateForLog(step.Text, 80))
	}
	switch {
	case step.IsPlannerResponse():
		// The collector's thoughtDelta *accumulates* (`WriteString`), so a
		// whole-block thinking would be appended again on every poll and the
		// row would grow a duplicate per 300 ms. Only the part the client has
		// not seen is sent.
		if delta := thinkingDelta(step.Thinking, lastThinking); delta != "" {
			select {
			case out <- agentlink.Frame{Kind: agentlink.KindThought, Text: delta}:
			default:
			}
			lastThinking = step.Thinking
		}
		// The turn's cost rides the answer step; a client that shows spend
		// has nothing to show without it.
		if step.Usage != nil {
			select {
			case out <- agentlink.Frame{Usage: &agentlink.Usage{
				PromptTokens:     step.Usage.PromptTokens,
				CompletionTokens: step.Usage.CompletionTokens,
				TotalTokens:      step.Usage.TotalTokens,
				ReasoningTokens:  step.Usage.ReasoningTokens,
				CachedTokens:     step.Usage.CachedTokens,
			}}:
			default:
			}
		}
		// Notices are the host's own messages to the user (a retry, a
		// recovery). They ride the answer step because the host has no
		// separate step for them.
		for _, notice := range step.Notices {
			select {
			case out <- agentlink.Frame{
				Kind:   agentlink.KindNotice,
				Notice: &agentlink.Notice{Kind: agentlink.NoticeAutoCont, Text: notice},
			}:
			default:
			}
		}
		if step.Text != "" {
			select {
			case out <- agentlink.Frame{Kind: agentlink.KindText, Text: step.Text}:
			default:
			}
			return step.Text, lastThinking
		}
		return reply, lastThinking
	case step.IsTool():
		// Two phases, like the local engine: the row appears when the tool
		// starts and is filled in when it ends. Emitting only the end — which
		// this did — leaves the transcript empty for as long as the tool runs,
		// so a 90-second command looks like a hung turn.
		phase := agentlink.ToolStart
		result := ""
		if step.Done() {
			phase = agentlink.ToolEnd
			result = step.Output
		}
		select {
		case out <- agentlink.Frame{
			Kind: agentlink.KindTool,
			Tool: &agentlink.Tool{
				Phase:  phase,
				Name:   meshToolName(step),
				Args:   step.Text,
				Result: result,
				Err:    step.Err,
			},
		}:
		default:
		}
	}
	return reply, lastThinking
}

// meshDebugLogf is the watcher's own diagnostic line, armed by PIGASUS_DEBUG_MESH.
//
// A step the watcher drops is invisible otherwise, and "the tool row never
// appeared" has two very different causes: the host published no such step, or
// this side failed to map it. One line per step tells them apart.
var meshDebugLogf func(format string, args ...any)

// SetMeshDebugLogf arms the per-step diagnostic. Nil disarms it.
func SetMeshDebugLogf(f func(format string, args ...any)) { meshDebugLogf = f }

// truncateForLog keeps one log line to a readable width.
func truncateForLog(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// meshToolName is the row's title: the host's own tool name when it names one,
// otherwise the step kind, which is what the user can act on.
func meshToolName(step remotesession.Step) string {
	if step.ToolName != "" {
		return step.ToolName
	}
	if step.TypeName != "" {
		return step.TypeName
	}
	return "tool"
}

func emitMeshError(out chan<- agentlink.Frame, err error) {
	msg := err.Error()
	if strings.Contains(msg, "Precondition check failed") {
		// The actionable half of this error is never in the message: the host
		// is already serving a session, or a previous one was not released.
		msg = "the remote host is busy with another session; close the other one or retry in a moment (" + msg + ")"
	}
	select {
	case out <- agentlink.Frame{Kind: agentlink.KindResult, Error: msg}:
	default:
	}
}
