// Package checkpoint implements the reference's automatic context
// checkpoint (auto-compaction) policy.
//
// The actor asks this package before every model call. The policy decides
// whether the next call needs a fresh context, writes the continuation
// summary with the profile's strategy, and returns the reference's
// "# Resuming from a compaction" block. It never cancels a turn: a checkpoint
// is a step-boundary context replacement, and the turn continues.
package checkpoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/apierror"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/compaction"
	"github.com/justwasm/pigasus/internal/features/models/modelctx"
)

// EventPhase identifies the checkpoint progress an emitter receives.
type EventPhase string

const (
	// EventStart announces that a summary call began.
	EventStart EventPhase = "start"
	// EventEnd announces that the summary finished or was aborted.
	EventEnd EventPhase = "end"
)

// Event is one checkpoint progress event for a host's UI/wire layer.
type Event struct {
	Phase        EventPhase
	Reason       string
	Summary      string
	Resume       string
	Strategy     string
	Model        string
	Steps        int
	KeepRecent   int
	TokensBefore int
	TokensAfter  int
	ElapsedMS    int64
	Aborted      bool
	Sync         bool
}

// Emitter is a mutable event sink. A persistent policy keeps one emitter
// while the host swaps the callback for the current turn.
type Emitter struct {
	mu sync.Mutex
	fn func(Event)
}

// NewEmitter returns an emitter with no callback yet.
func NewEmitter() *Emitter { return &Emitter{} }

// Set installs the callback for the current turn.
func (e *Emitter) Set(fn func(Event)) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.fn = fn
	e.mu.Unlock()
}

// Emit forwards one event.
func (e *Emitter) Emit(ev Event) {
	if e == nil {
		return
	}
	e.mu.Lock()
	fn := e.fn
	e.mu.Unlock()
	if fn != nil {
		fn(ev)
	}
}

// Snapshot is the dynamic half of a checkpoint's resume block.
//
// The host supplies it per turn because the three sections describe live
// session state: the artifacts written so far, the background tasks still
// running, and the subagents spawned during the conversation. A host that has
// no such state leaves the fields empty and the sections are omitted.
type Snapshot struct {
	// Artifacts are the conversation's artifacts, in the order they should
	// be listed.
	Artifacts []compaction.ArtifactRef
	// RunningTasks are the background tasks still running.
	RunningTasks []compaction.TaskRef
	// Subagents is the conversation's subagent roster. Nil omits the
	// section.
	Subagents *compaction.SubagentSection
	// ParentMessages is a subagent's parent half, already rendered in the
	// reference's one-line message form. Non-empty replaces "# User
	// Requests" with "# Parent Agent Messages".
	ParentMessages []string
	// ParentMessagesMostRecent selects the capped preamble for
	// ParentMessages.
	ParentMessagesMostRecent bool
}

// Config is the per-turn checkpoint configuration.
type Config struct {
	// Model is the session model whose profile drives the policy.
	Model string
	// SystemPrompt is the normal Antigravity instruction set. The reference
	// keeps it as the summariser's system prompt (it sends no separate one).
	SystemPrompt string
	// ToolDeclarations is the serialized tool catalogue, used only for the
	// base-context estimate.
	ToolDeclarations []byte
	// Backend is the session transport. It is the fallback summariser.
	Backend backend.Client
	// BackendFor returns the transport for another model (SINGLE_PROMPT).
	// Nil means Backend.
	BackendFor func(model string) backend.Client
	// Artifacts are the conversation's current artifacts, rendered in the
	// checkpoint's resume block. A host that has no artifact layer leaves
	// this empty and the section is omitted.
	Artifacts []compaction.ArtifactRef
	// RunningTasks are the background tasks running at checkpoint time.
	// Empty omits the "# Running Background Tasks" section.
	RunningTasks []compaction.TaskRef
	// Subagents is the conversation's subagent snapshot section. Nil omits
	// "# Subagents".
	Subagents *compaction.SubagentSection
	// ParentMessages is a subagent's parent half (see Snapshot).
	ParentMessages []string
	// ParentMessagesMostRecent selects the capped preamble.
	ParentMessagesMostRecent bool
	// Snapshot supplies the dynamic sections per turn. Nil keeps the static
	// Artifacts/RunningTasks/Subagents above.
	Snapshot func() Snapshot
	// EnableSoftThreshold enables the token_threshold trigger. It is off by
	// default: the live 1.5.3 checkpoints observed on this machine were
	// hard-limit checkpoints at ~258k, not 50k soft checkpoints. The
	// threshold's consumer is still unlocated.
	EnableSoftThreshold bool
	// Emit receives start/end events. Nil is allowed.
	Emit func(Event)
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Policy is one session's checkpoint policy.
type Policy struct {
	cfg     Config
	profile modelctx.Profile
	limit   modelctx.Limit

	mu            sync.Mutex
	pending       *job
	priorRequests []string
	closed        bool
	baseCtx       context.Context
	baseCancel    context.CancelFunc

	snapMu sync.Mutex
	snap   Snapshot
}

// job is an in-flight summary. The snapshot is fixed at plan time so steps
// generated after it are never folded into a summary that lands later.
type job struct {
	model            string
	transcript       []backend.Message
	userRequests     []string
	included         int
	keepRecent       int
	keepInput        bool
	artifacts        []compaction.ArtifactRef
	runningTasks     []compaction.TaskRef
	subagents        *compaction.SubagentSection
	parentMessages   []string
	parentMostRecent bool
	includeLog       bool
	steps            int
	tokensBefore     int
	tokensAfter      int
	strategy         string
	reason           string
	sync             bool
	started          time.Time
	done             chan struct{}
	summary          compaction.Summary
	resume           string
	err              error
}

func resolveProfileAndLimit(model string) (modelctx.Profile, modelctx.Limit) {
	limit := modelctx.For(model)
	profile, ok := modelctx.ProfileFor(model)
	if !ok {
		defaultThreshold := limit.ContextWindow - limit.ReserveTokens
		if defaultThreshold <= 0 {
			defaultThreshold = 50000
		}
		threshold := defaultThreshold
		if cp, ok := modelctx.ConfiguredCompactThreshold(model); ok && cp > 0 {
			threshold = cp
		}
		profile = modelctx.Profile{
			Strategy:                   modelctx.StrategySameModel,
			MaxTokenLimit:              limit.ContextWindow,
			MaxOutputTokens:            limit.ReserveTokens,
			TokenThreshold:             threshold,
			Enabled:                    true,
			CheckpointModel:            model,
			IsSync:                     true,
			MaxUserRequests:            compaction.MaxUserRequests,
			MovingWindowSize:           1,
			UseModelReportedTokenCount: true,
		}
	}
	if ov, _, ok := modelctx.AutoCompactOverride(modelctx.PublishedContextWindow(model)); ok && ov > 0 {
		if pub := modelctx.PublishedContextWindow(model); pub > limit.ContextWindow {
			limit.ContextWindow = pub
		}
		profile.TokenThreshold = ov
	}
	return profile, limit
}

// New builds a policy for a model. A model without a catalogue profile gets a
// conservative fallback: hard-limit checkpoints only, with the session model.
func New(cfg Config) *Policy {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	profile, limit := resolveProfileAndLimit(cfg.Model)
	baseCtx, cancel := context.WithCancel(context.Background())
	return &Policy{
		cfg:        cfg,
		profile:    profile,
		limit:      limit,
		baseCtx:    baseCtx,
		baseCancel: cancel,
		snap: Snapshot{
			Artifacts:                cfg.Artifacts,
			RunningTasks:             cfg.RunningTasks,
			Subagents:                cfg.Subagents,
			ParentMessages:           cfg.ParentMessages,
			ParentMessagesMostRecent: cfg.ParentMessagesMostRecent,
		},
	}
}

// SetModel dynamically updates the policy's active model, profile, and context
// limit (e.g. when failover switches to a backup model mid-turn) while
// preserving priorRequests and snapshot state.
func (p *Policy) SetModel(model string) {
	if p == nil {
		return
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return
	}
	profile, limit := resolveProfileAndLimit(model)
	p.mu.Lock()
	p.cfg.Model = model
	p.profile = profile
	p.limit = limit
	p.mu.Unlock()
}

// Model returns the policy's current active model.
func (p *Policy) Model() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg.Model
}

// SetSnapshot replaces the dynamic sections the next checkpoint renders.
//
// A persistent policy lives across turns and its host's session state changes
// between them; the host calls this before each turn (or at plan time) with
// the current artifacts, running tasks and subagent roster. The values are
// copied into the job when a checkpoint is planned, so a summary that lands
// later reports the state the checkpoint was taken at.
func (p *Policy) SetSnapshot(s Snapshot) {
	if p == nil {
		return
	}
	p.snapMu.Lock()
	p.snap = s
	p.snapMu.Unlock()
}

// SetPriorRequests seeds the request list a checkpoint carries.
//
// A host that rebuilt the actor after a manual compaction starts from a
// transcript whose only user message is the resume block. The original
// requests live in the persisted checkpoint, and the reference keeps them in
// every later checkpoint; this is the door the host uses to carry them across
// the rebuild.
func (p *Policy) SetPriorRequests(requests []string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.priorRequests = append([]string(nil), requests...)
	p.mu.Unlock()
}

// currentSnapshot copies the current dynamic sections.
func (p *Policy) currentSnapshot() Snapshot {
	p.snapMu.Lock()
	defer p.snapMu.Unlock()
	return Snapshot{
		Artifacts:                append([]compaction.ArtifactRef(nil), p.snap.Artifacts...),
		RunningTasks:             append([]compaction.TaskRef(nil), p.snap.RunningTasks...),
		Subagents:                p.snap.Subagents,
		ParentMessages:           append([]string(nil), p.snap.ParentMessages...),
		ParentMessagesMostRecent: p.snap.ParentMessagesMostRecent,
	}
}

// Close cancels an in-flight asynchronous summary.
func (p *Policy) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.baseCancel()
}

// Profile returns the resolved profile (for tests and diagnostics).
func (p *Policy) Profile() modelctx.Profile {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.profile
}

// Limit returns the resolved context budget.
func (p *Policy) Limit() modelctx.Limit {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limit
}

// BeforeStep is the actor's checkpoint callback.
func (p *Policy) BeforeStep(ctx context.Context, act *actor.Actor, probe actor.CheckpointProbe) (actor.CheckpointDecision, error) {
	if p == nil || act == nil {
		return actor.CheckpointDecision{}, nil
	}
	p.mu.Lock()
	enabled := p.profile.Enabled
	p.mu.Unlock()
	assistantLimit, _ := modelctx.ConfiguredCompactAssistantMessageThreshold(p.cfg.Model)
	if !enabled && assistantLimit <= 0 && probe.Rejected == nil {
		return actor.CheckpointDecision{}, nil
	}

	view := act.Trajectory().CheckpointView()
	p.refreshRequests(act)
	projected := p.projected(probe, view)
	if probe.Rejected != nil {
		return p.afterRejection(ctx, probe, view, projected)
	}
	countHit := assistantLimit > 0 && assistantMessages(view.Steps, view.Pending) >= assistantLimit
	hard := (enabled && p.hard(projected)) || countHit

	// Apply an asynchronous summary that finished since the last call.
	if decision, handled, err := p.takePending(ctx, hard, projected, view, assistantLimit); handled {
		return decision, err
	}

	if !countHit && (!enabled || !p.should(probe, projected, hard)) {
		return actor.CheckpointDecision{}, nil
	}

	plan, ok := p.plan(view, probe, projected, assistantLimit)
	if !ok {
		if countHit {
			return actor.CheckpointDecision{}, fmt.Errorf("%w: assistant history threshold reached with no foldable steps", actor.ErrCheckpointRequired)
		}
		return actor.CheckpointDecision{}, nil
	}
	if countHit {
		plan.reason = "assistant_messages"
	}

	// The reference's SAME_MODEL profiles are synchronous; a hard-limit call
	// or active-history count threshold must be synchronous regardless of the profile.
	if p.profile.IsSync || hard {
		return p.runSync(ctx, plan, hard, view, assistantLimit)
	}
	return p.startAsync(plan), nil
}

// afterRejection answers a model call the provider refused.
//
// Only one rejection class is recognised: the history is too long. The
// context is then folded as far as it goes, synchronously, regardless of
// whether the profile or the count trigger is enabled — the user is already at
// the wall, and a threshold that was going to fire later cannot help now.
//
// Anything else — an unrelated 400, a failure with nothing left to fold, a
// summary that fails — returns no decision, which leaves the actor holding the
// provider's own error. That is deliberate: inventing a checkpoint for a
// request the provider rejected for another reason would replace history and
// still fail.
//
// 【一手】 xingchi's Responses endpoint answers `400
// session_turn_limit_exceeded` at 100 assistant messages (99 -> 200, 100 and
// 101 -> 400; commit b18004e8). The token/count triggers are both opt-in, so
// a session that reached the cap before they were configured had no path back
// into the turn.
func (p *Policy) afterRejection(ctx context.Context, probe actor.CheckpointProbe, view actor.CheckpointView, projected int) (actor.CheckpointDecision, error) {
	if !apierror.IsHistoryLimitErr(probe.Rejected) {
		return actor.CheckpointDecision{}, nil
	}
	// A retained tail must not carry a single assistant message: the
	// request that was just refused held all of them.
	plan, ok := p.plan(view, probe, projected, foldEveryAssistantMessage)
	if !ok {
		return actor.CheckpointDecision{}, nil
	}
	plan.reason = "history_rejected"
	plan.sync = true
	return p.runForced(ctx, plan)
}

// foldEveryAssistantMessage is the count the rejection path plans with: the
// planner retains assistant messages while the tail is at or above it, so one
// means "retain none".
const foldEveryAssistantMessage = 1

// runForced writes the summary and applies it, or reports that nothing could
// be written.
func (p *Policy) runForced(ctx context.Context, j *job) (actor.CheckpointDecision, error) {
	p.emitStart(j)
	p.summarize(ctx, j)
	if j.err != nil {
		p.emitEnd(j, j.err)
		return actor.CheckpointDecision{}, nil
	}
	decision := p.decision(j, j.tokensBefore)
	p.emitEnd(j, nil)
	return decision, nil
}

// takePending applies (or reports) an asynchronous summary.
func (p *Policy) takePending(ctx context.Context, hard bool, projected int, view actor.CheckpointView, assistantLimit int) (actor.CheckpointDecision, bool, error) {
	p.mu.Lock()
	j := p.pending
	if j == nil {
		p.mu.Unlock()
		return actor.CheckpointDecision{}, false, nil
	}
	select {
	case <-j.done:
		p.pending = nil
		p.mu.Unlock()
		if j.err != nil {
			p.emitEnd(j, j.err)
			if hard {
				return actor.CheckpointDecision{}, true, fmt.Errorf("%w: %v", actor.ErrCheckpointRequired, j.err)
			}
			return actor.CheckpointDecision{}, true, nil
		}
		if err := validateAssistantCut(j.included, view, assistantLimit); err != nil {
			p.emitEnd(j, err)
			return actor.CheckpointDecision{}, true, err
		}
		decision := p.decision(j, projected)
		p.emitEnd(j, nil)
		return decision, true, nil
	default:
		p.mu.Unlock()
		if hard {
			select {
			case <-j.done:
				return p.takePending(ctx, hard, projected, view, assistantLimit)
			case <-ctx.Done():
				return actor.CheckpointDecision{}, true, ctx.Err()
			case <-p.baseCtx.Done():
				return actor.CheckpointDecision{}, true, actor.ErrCheckpointRequired
			}
		}
		return actor.CheckpointDecision{}, true, nil
	}
}

// runSync writes the summary on the turn's context.
func (p *Policy) runSync(ctx context.Context, j *job, hard bool, view actor.CheckpointView, assistantLimit int) (actor.CheckpointDecision, error) {
	j.sync = true
	p.emitStart(j)
	p.summarize(ctx, j)
	if j.err != nil {
		p.emitEnd(j, j.err)
		if hard {
			return actor.CheckpointDecision{}, fmt.Errorf("%w: %v", actor.ErrCheckpointRequired, j.err)
		}
		return actor.CheckpointDecision{}, nil
	}
	if err := validateAssistantCut(j.included, view, assistantLimit); err != nil {
		p.emitEnd(j, err)
		return actor.CheckpointDecision{}, err
	}
	decision := p.decision(j, j.tokensBefore)
	p.emitEnd(j, nil)
	return decision, nil
}

// startAsync runs the summary in the background and returns no decision yet.
func (p *Policy) startAsync(j *job) actor.CheckpointDecision {
	p.mu.Lock()
	if p.pending != nil || p.closed {
		p.mu.Unlock()
		return actor.CheckpointDecision{}
	}
	p.pending = j
	p.mu.Unlock()

	p.emitStart(j)
	go func() {
		p.summarize(p.baseCtx, j)
		close(j.done)
	}()
	return actor.CheckpointDecision{}
}

func (p *Policy) summarize(ctx context.Context, j *job) {
	client := p.cfg.Backend
	if p.cfg.BackendFor != nil {
		if c := p.cfg.BackendFor(j.model); c != nil {
			client = c
		}
	}
	if client == nil {
		j.err = errors.New("checkpoint: no backend")
		return
	}
	attempts := 0
	if p.profile.RetryMaxRetries > 0 {
		attempts = p.profile.RetryMaxRetries
	}
	// A count-triggered summary is meant to get ahead of a remote history cap.
	// Replaying the same summary payload after rejection cannot make progress.
	if j.reason == "assistant_messages" {
		attempts = 0
	}
	delay := time.Duration(p.profile.RetryInitialSleepMS) * time.Millisecond
	if delay <= 0 {
		delay = time.Second
	}
	mult := p.profile.RetryMultiplier
	if mult <= 0 {
		mult = 2
	}
	for attempt := 0; ; attempt++ {
		summary, err := compaction.ComputeSummaryAuto(ctx, client, j.model, p.cfg.SystemPrompt, j.transcript)
		if err == nil {
			j.summary = summary
			j.resume = compaction.ResumeBlock(compaction.ResumeOptions{
				UserRequests:             j.userRequests,
				Summary:                  summary.Text,
				Artifacts:                j.artifacts,
				IncludeConversationLog:   j.includeLog,
				RunningTasks:             j.runningTasks,
				Subagents:                j.subagents,
				ParentMessages:           j.parentMessages,
				ParentMessagesMostRecent: j.parentMostRecent,
			})
			j.tokensAfter = compaction.EstimateTokens(j.resume) +
				compaction.ContextOverheadTokens(p.cfg.SystemPrompt, p.cfg.ToolDeclarations)
			return
		}
		j.err = err
		if attempt >= attempts || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = time.Duration(float64(delay) * mult)
	}
}

// plan snapshots the transcript and the cut. It returns false when there is
// nothing to summarize.
func (p *Policy) plan(view actor.CheckpointView, probe actor.CheckpointProbe, projected, assistantLimit int) (*job, bool) {
	keep := p.profile.MovingWindowSize
	if keep < 0 {
		keep = 0
	}
	if keep > len(view.Steps) {
		keep = len(view.Steps)
	}
	cut := len(view.Steps) - keep
	// A count threshold must make progress even with an oversized moving
	// window. Keep complete steps so tool calls and results stay paired.
	remaining := assistantMessages(view.Steps[cut:], view.Pending)
	for assistantLimit > 0 && remaining >= assistantLimit && cut < len(view.Steps) {
		remaining -= assistantMessageCount(view.Steps[cut].Messages)
		cut++
		keep--
	}
	if assistantLimit > 0 && remaining >= assistantLimit {
		return nil, false
	}
	if cut <= 0 {
		// A hard limit cannot keep the moving window if that leaves
		// nothing to summarize: fold every completed step instead.
		if p.hard(projected) {
			cut = len(view.Steps)
			keep = 0
		}
		if cut <= 0 {
			return nil, false
		}
	}
	folded := view.Steps[:cut]
	transcript := make([]actor.ConversationMessage, 0, len(folded)+1)
	if view.Resume != "" {
		transcript = append(transcript, actor.ConversationMessage{Role: actor.RoleUser, Content: view.Resume})
	}
	transcript = append(transcript, flatten(folded)...)
	if len(transcript) == 0 {
		return nil, false
	}
	msgs := toBackend(transcript)
	limit := p.profile.MaxUserRequests
	if limit <= 0 {
		limit = compaction.MaxUserRequests
	}
	requests := append([]string(nil), p.priorRequests...)
	requests = append(requests, compaction.UserRequests(toBackend(flatten(folded)), limit)...)
	if len(requests) > limit {
		requests = requests[len(requests)-limit:]
	}
	summaryModel := p.summaryModel()
	steps := cut
	snap := p.currentSnapshot()
	return &job{
		model:            summaryModel,
		transcript:       msgs,
		userRequests:     requests,
		included:         folded[len(folded)-1].GlobalIndex,
		keepRecent:       keep,
		keepInput:        len(view.Pending) > 0,
		artifacts:        snap.Artifacts,
		runningTasks:     snap.RunningTasks,
		subagents:        snap.Subagents,
		parentMessages:   snap.ParentMessages,
		parentMostRecent: snap.ParentMessagesMostRecent,
		includeLog:       p.profile.IncludeConversationLog,
		steps:            steps,
		tokensBefore:     projected,
		strategy:         p.profile.Strategy,
		reason:           "threshold",
		started:          p.cfg.Now(),
		done:             make(chan struct{}),
	}, true
}

// assistantMessages counts active history messages, including tool-only assistant
// messages. This conservative local metric is not a serialized protocol count.
func assistantMessages(steps []actor.CheckpointStep, pending []actor.ConversationMessage) int {
	count := 0
	for _, step := range steps {
		count += assistantMessageCount(step.Messages)
	}
	return count + assistantMessageCount(pending)
}

// assistantMessageCount counts roles without treating parallel tool calls as replies.
func assistantMessageCount(messages []actor.ConversationMessage) int {
	count := 0
	for _, message := range messages {
		if message.Role == actor.RoleAssistant {
			count++
		}
	}
	return count
}

// validateAssistantCut checks the retained tail before publishing a summary or
// mutating policy state, including steps produced after an async job was planned.
func validateAssistantCut(included int, view actor.CheckpointView, limit int) error {
	if limit <= 0 {
		return nil
	}
	var tail []actor.CheckpointStep
	for _, step := range view.Steps {
		if step.GlobalIndex > included {
			tail = append(tail, step)
		}
	}
	if assistantMessages(tail, view.Pending) >= limit {
		return fmt.Errorf("%w: compacted assistant history still reaches configured threshold", actor.ErrCheckpointRequired)
	}
	return nil
}

// refreshRequests carries the user requests a previous checkpoint already
// captured. The trajectory keeps them; a new policy (or a new turn) must not
// drop them from the next resume block.
func (p *Policy) refreshRequests(act *actor.Actor) {
	cps := act.Trajectory().Checkpoints()
	if len(cps) == 0 {
		return
	}
	p.mu.Lock()
	p.priorRequests = append([]string(nil), cps[len(cps)-1].UserRequests...)
	p.mu.Unlock()
}

func (p *Policy) summaryModel() string {
	if p.profile.UseLastPlannerModel || p.profile.Strategy == modelctx.StrategySameModel {
		return p.cfg.Model
	}
	if p.profile.CheckpointModel != "" {
		if id, ok := modelctx.ModelForEnum(p.profile.CheckpointModel); ok {
			return id
		}
	}
	return p.cfg.Model
}

func (p *Policy) decision(j *job, projected int) actor.CheckpointDecision {
	p.mu.Lock()
	p.priorRequests = append([]string(nil), j.userRequests...)
	p.mu.Unlock()
	resume := j.resume
	if resume == "" {
		resume = compaction.ResumeBlock(compaction.ResumeOptions{
			UserRequests:             j.userRequests,
			Summary:                  j.summary.Text,
			Artifacts:                j.artifacts,
			IncludeConversationLog:   j.includeLog,
			RunningTasks:             j.runningTasks,
			Subagents:                j.subagents,
			ParentMessages:           j.parentMessages,
			ParentMessagesMostRecent: j.parentMostRecent,
		})
	}
	after := j.tokensAfter
	if after <= 0 {
		after = compaction.EstimateTokens(resume)
	}
	return actor.CheckpointDecision{
		Apply:               true,
		ResumeText:          resume,
		Summary:             j.summary.Text,
		UserRequests:        append([]string(nil), j.userRequests...),
		Model:               j.model,
		Strategy:            j.strategy,
		Reason:              j.reason,
		IncludedThroughStep: j.included,
		KeepRecent:          j.keepRecent,
		KeepInput:           j.keepInput,
		TokensBefore:        projected,
		TokensAfter:         after,
		StepsSummarized:     j.steps,
		Sync:                j.sync,
	}
}

func (p *Policy) projected(probe actor.CheckpointProbe, view actor.CheckpointView) int {
	viewMsgs := make([]actor.ConversationMessage, 0, len(view.Steps)+1)
	if view.Resume != "" {
		viewMsgs = append(viewMsgs, actor.ConversationMessage{Role: actor.RoleUser, Content: view.Resume})
	}
	viewMsgs = append(viewMsgs, flatten(view.Steps)...)
	estimated := projectionTokens(append(viewMsgs, view.Pending...), p.cfg.SystemPrompt, p.cfg.ToolDeclarations)
	if p.profile.UseModelReportedTokenCount && probe.LastStep != nil && probe.LastStep.Usage != nil {
		reported := probe.LastStep.Usage.PromptTokens + probe.LastStep.Usage.OutputTokens
		if reported == 0 && probe.LastStep.Usage.TotalTokens > 0 {
			reported = probe.LastStep.Usage.TotalTokens
		}
		if reported > 0 {
			if len(view.Pending) > 0 {
				reported += compaction.TranscriptTokens(toBackend(view.Pending))
			}
			return reported
		}
	}
	return estimated
}

func (p *Policy) hard(projected int) bool {
	threshold := p.limit.ContextWindow - p.limit.ReserveTokens
	if ov, _, ok := modelctx.AutoCompactOverride(modelctx.PublishedContextWindow(p.cfg.Model)); ok && ov > 0 && ov > threshold {
		threshold = ov
	}
	return threshold > 0 && projected > threshold
}

func (p *Policy) should(probe actor.CheckpointProbe, projected int, hard bool) bool {
	// The reference's step filter refuses to checkpoint right after a
	// user-input or model-response step. A hard limit overrides it: without
	// the override the next call cannot fit.
	gate := probe.LastStep != nil &&
		(len(probe.LastStep.ToolCalls) > 0 || len(probe.LastStep.ToolResults) > 0)
	if !gate && !hard {
		return false
	}
	if hard {
		return true
	}
	hasCustom := false
	threshold := 0
	if cp, ok := modelctx.ConfiguredCompactThreshold(p.cfg.Model); ok && cp > 0 {
		hasCustom = true
		threshold = cp
	}
	if envVal := os.Getenv("OPENAGY_COMPACT_TOKEN_THRESHOLD"); envVal != "" {
		if val, err := strconv.Atoi(envVal); err == nil && val > 0 {
			hasCustom = true
			threshold = val
		}
	}
	if ov, _, ok := modelctx.AutoCompactOverride(modelctx.PublishedContextWindow(p.cfg.Model)); ok && ov > 0 {
		hasCustom = true
		threshold = ov
	}
	if !hasCustom && !p.cfg.EnableSoftThreshold {
		return false
	}
	if threshold <= 0 {
		threshold = p.profile.TokenThreshold
	}
	if threshold <= 0 {
		threshold = 50000
	}
	return threshold > 0 && projected >= threshold
}

func (p *Policy) emitStart(j *job) {
	if p.cfg.Emit == nil {
		return
	}
	p.cfg.Emit(Event{
		Phase:        EventStart,
		Reason:       j.reason,
		Strategy:     j.strategy,
		Model:        j.model,
		Steps:        j.steps,
		KeepRecent:   j.keepRecent,
		TokensBefore: j.tokensBefore,
		Sync:         j.sync,
	})
}

func (p *Policy) emitEnd(j *job, err error) {
	if p.cfg.Emit == nil {
		return
	}
	elapsed := p.cfg.Now().Sub(j.started).Milliseconds()
	if elapsed <= 0 {
		elapsed = 1
	}
	ev := Event{
		Phase:        EventEnd,
		Reason:       j.reason,
		Strategy:     j.strategy,
		Model:        j.model,
		Steps:        j.steps,
		KeepRecent:   j.keepRecent,
		TokensBefore: j.tokensBefore,
		TokensAfter:  j.tokensAfter,
		ElapsedMS:    elapsed,
		Sync:         j.sync,
	}
	if err != nil {
		ev.Aborted = true
	} else {
		ev.Summary = j.summary.Text
		ev.Resume = j.resume
	}
	p.cfg.Emit(ev)
}

func flatten(steps []actor.CheckpointStep) []actor.ConversationMessage {
	var out []actor.ConversationMessage
	for _, st := range steps {
		out = append(out, st.Messages...)
	}
	return out
}

// EstimateProjectionTokens applies the checkpoint text estimator to an actual
// provider projection. The completeness flag is false for images: their token
// cost is provider-specific and must not be presented as full context occupancy.
func EstimateProjectionTokens(req actor.GenerateRequest) (tokens int, complete bool) {
	declarations, err := json.Marshal(req.Tools)
	if err != nil {
		return 0, false
	}
	tokens = projectionTokens(req.Messages, req.SystemPrompt, declarations)
	for _, msg := range req.Messages {
		if len(msg.Images) > 0 {
			return tokens, false
		}
	}
	return tokens, true
}

// projectionTokens shares the exact byte-count arithmetic with checkpointing.
func projectionTokens(messages []actor.ConversationMessage, system string, declarations []byte) int {
	return compaction.TranscriptTokens(toBackend(messages)) + compaction.ContextOverheadTokens(system, declarations)
}

func toBackend(msgs []actor.ConversationMessage) []backend.Message {
	out := make([]backend.Message, 0, len(msgs))
	for _, m := range msgs {
		b := backend.Message{
			Role:       string(m.Role),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			Name:       m.ToolName,
		}
		for _, tc := range m.ToolCalls {
			b.ToolCalls = append(b.ToolCalls, backend.ToolCall{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: json.RawMessage(tc.Input),
			})
		}
		out = append(out, b)
	}
	return out
}
