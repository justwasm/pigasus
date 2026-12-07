package rchost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/agentbrowser"
	"github.com/justwasm/pigasus/configdir"
	"github.com/justwasm/pigasus/internal/app/agenttools"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/app/prompt/agyprompt"
	"github.com/justwasm/pigasus/internal/app/session/setup"
	"github.com/justwasm/pigasus/internal/app/subagenttools"
	taskregistry "github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/toolrunner"
	"github.com/justwasm/pigasus/internal/app/tools/surface"
	"github.com/justwasm/pigasus/internal/app/tools/tasks"
	terminaltool "github.com/justwasm/pigasus/internal/app/tools/terminal"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/features/checkpoint"
	"github.com/justwasm/pigasus/internal/features/tools/skills/pigasusskills"
	"github.com/justwasm/pigasus/internal/infra/backend/backendselect"
	"github.com/justwasm/pigasus/internal/infra/terminalmgr"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

type RemoteCascadeOptions struct {
	SubagentRegistry func(string) (*subagenttools.Registry, *taskregistry.Registry)
	Backend          backend.Client
	BackendFactory   func(string) backend.Client
	Workspace        string
	AgentDir         string
	Browser          *agentbrowser.Broker
	// InteractionHost answers ask_question / ask_permission from the
	// remote transport. Nil keeps the tools' headless behaviour.
	InteractionHost interaction.Host
	// ObserveRequest receives the actual provider projection at each model call.
	// Observers must not mutate the request or interrupt the turn.
	ObserveRequest func(conversationID string, req actor.GenerateRequest, contextWindow int)
	// ObserveExecution receives the execution facts the diagnostics surface
	// reports (turn boundaries, provider usage, applied checkpoints). Nil leaves
	// the surface reporting those facts as uncaptured.
	ObserveExecution func(conversationID string, ev remotecontrol.DiagnosticsExecution)
}

type browserActorTool struct {
	tool *agentbrowser.Tool
	decl agentbrowser.Declaration
}

func (b *browserActorTool) Name() string        { return b.decl.Name }
func (b *browserActorTool) Description() string { return b.decl.Description }
func (b *browserActorTool) Definition() actor.ToolDefinition {
	var params map[string]any
	if len(b.decl.Parameters) > 0 {
		_ = json.Unmarshal(b.decl.Parameters, &params)
	}
	return actor.ToolDefinition{
		Name:        b.decl.Name,
		Description: b.decl.Description,
		Parameters:  params,
	}
}
func (b *browserActorTool) RequiresApproval(input string) bool { return false }
func (b *browserActorTool) Execute(ctx context.Context, input string) (actor.ToolResult, error) {
	res, err := b.tool.Execute(ctx, json.RawMessage(input))
	if err != nil {
		return actor.ToolResult{Error: err.Error()}, nil
	}
	if !res.OK && res.ErrorCode != "" {
		return actor.ToolResult{Error: fmt.Sprintf("[%s] %s", res.ErrorCode, res.Text)}, nil
	}
	return actor.ToolResult{Output: res.Text}, nil
}

type remoteCascadeSession struct {
	opts   RemoteCascadeOptions
	prompt cascades.Prompt
	sOpts  cascades.SendOptions
}

func (s *remoteCascadeSession) Close() error {
	return nil
}

func (s *remoteCascadeSession) Send(ctx context.Context, promptText string, events chan<- remotecontrol.SessionEvent) ([]remotecontrol.SessionMessage, error) {
	modelName := resolveModelName(s.prompt.Model)
	var be backend.Client
	if s.opts.BackendFactory != nil {
		be = s.opts.BackendFactory(modelName)
	} else {
		be = s.opts.Backend
	}
	if be == nil {
		be = backend.NewMock()
	}
	var provider actor.Provider = agentturn.NewBackendProviderAdapter(be, modelName)

	convID := s.prompt.ConversationID
	if convID == "" {
		convID = agyprompt.NewConversationID()
	}

	imageProvider := surface.ImageProviderFromBackend(backendselect.ImageGeneratorFor(be))
	catalog := surface.RuntimeCatalog(s.opts.Workspace)
	surface.ConfigureConversation(catalog, convID)
	surface.ConfigureImageGenerator(catalog, imageProvider)
	host := interaction.HostFrom(ctx)
	if host == nil {
		host = s.opts.InteractionHost
	}
	if host != nil {
		// The interactive tools are the only ones that need the
		// transport: re-register them so their calls park on the host
		// instead of answering for themselves.
		catalog.Register(&tasks.AskQuestion{Host: host})
		catalog.Register(&tasks.AskPermission{Host: host})
		catalog.Register(&tasks.AskCustomPermission{Host: host})
	}
	catalogTools := agenttools.MainAgentTools(catalog)
	var subRegistry *subagenttools.Registry
	var subTasks *taskregistry.Registry
	if s.opts.SubagentRegistry != nil {
		subRegistry, subTasks = s.opts.SubagentRegistry(convID)
	}
	permPolicy := setup.PolicyFrom("", false)
	subTools := subagenttools.Tools(subagenttools.Deps{
		PermissionGateFor: func(worktree string) subagenttools.BeforeToolCallGate {
			return &remoteSubagentGate{policy: &permPolicy, host: host, workspace: worktree, conversationID: convID}
		},
		SystemPrompt:   func() string { return buildRemoteSystemPrompt(s.opts.Workspace, s.opts.AgentDir, convID) },
		Registry:       subRegistry,
		Tasks:          subTasks,
		Provider:       provider,
		Backend:        be,
		Model:          modelName,
		CWD:            s.opts.Workspace,
		AgentDir:       s.opts.AgentDir,
		ConversationID: convID,
		Catalogue:      catalogTools,
		ImageGenerator: imageProvider,
	})

	termBackend, termClose := terminalmgr.ResolveBackend(s.opts.Workspace, nil)
	defer termClose()
	termTool := &terminaltool.Tool{Manager: termBackend}
	catalog.Register(termTool)

	allTools := make([]actor.Tool, 0, len(catalogTools)+len(subTools)+2)
	allTools = append(allTools, catalogTools...)
	allTools = append(allTools, subTools...)
	allTools = append(allTools, agenttools.AdaptTool(termTool, terminaltool.MinimalDecl()))
	if s.opts.Browser != nil {
		allTools = append(allTools, &browserActorTool{
			tool: agentbrowser.NewTool(s.opts.Browser, agentbrowser.Options{
				RootConversationID: func() string { return convID },
				CascadeID:          func() string { return convID },
				OwnerID:            convID,
			}),
			decl: agentbrowser.ToolDeclaration(),
		})
	}

	_, _ = pigasusskills.Install(configdir.Dir())
	sysPrompt := buildRemoteSystemPrompt(s.opts.Workspace, s.opts.AgentDir, convID)

	// The permission policy the host's own settings describe. Without it
	// every tool call runs unguarded: `GatedTool.RequiresApproval` falls back
	// to the raw tool's answer, and a shell tool's answer is "no approval
	// needed" — so a host in request-review mode executed commands silently
	// and no prompt ever reached the client.
	//
	// Measured 2026-12-01: `remote-control serve` never called
	// `setup.PolicyFrom` at all; only the agent server did. The daemon was
	// serving turns with no policy in the picture.
	allTools = agentturn.GateTools(allTools, &permPolicy)

	var decls []actor.ToolDefinition
	for _, t := range allTools {
		decls = append(decls, t.Definition())
	}
	toolDecls, _ := json.Marshal(decls)
	policy := checkpoint.New(checkpoint.Config{
		Model:            modelName,
		SystemPrompt:     sysPrompt,
		ToolDeclarations: toolDecls,
		Backend:          s.opts.Backend,
		BackendFor:       s.opts.BackendFactory,
	})

	defer policy.Close()

	if s.opts.ObserveRequest != nil {
		// Children share the underlying provider, not this conversation's capture.
		provider = &observingProvider{Provider: provider, conversationID: convID, observe: s.opts.ObserveRequest, contextWindow: func() int { return policy.Limit().ContextWindow }}
	}
	act, err := actor.Spawn(actor.Config{
		ID: convID,
		Default: actor.TurnConfig{
			SystemPrompt: sysPrompt,
			Model:        modelName,
			Provider:     provider,
			Tools:        allTools,
		},
	})
	if err != nil {
		events <- remotecontrol.SessionEvent{Type: remotecontrol.SessionEventError, Error: err}
		return nil, err
	}
	defer act.Close()

	seedCascadeHistory(act, s.prompt.History)

	events <- remotecontrol.SessionEvent{Type: remotecontrol.SessionEventStart}

	var replyBuf strings.Builder
	var toolCalls []cascades.ToolCall
	drainDone := make(chan struct{})
	turnDone := make(chan struct{})
	var turnDoneOnce sync.Once
	signalDone := func() { turnDoneOnce.Do(func() { close(turnDone) }) }
	s.reportTurnStart(convID)
	turn, startErr := act.StartTurn(ctx, actor.TurnRequest{
		Prompt: promptText,
		TurnConfig: actor.TurnConfig{
			Checkpoint: func(stepCtx context.Context, probe actor.CheckpointProbe) (actor.CheckpointDecision, error) {
				decision, err := policy.BeforeStep(stepCtx, act, probe)
				if err == nil && decision.Apply && s.opts.ObserveExecution != nil {
					s.opts.ObserveExecution(convID, remotecontrol.DiagnosticsExecution{
						Kind: remotecontrol.DiagnosticsCompactionApplied,
						Compaction: &remotecontrol.DiagnosticsCompaction{
							Reason:       decision.Reason,
							TokensBefore: decision.TokensBefore,
							TokensAfter:  decision.TokensAfter,
							Model:        decision.Model,
						},
					})
				}
				return decision, err
			},
		},
	})
	if startErr != nil {
		s.reportTurnEnd(convID, nil, startErr)
		events <- remotecontrol.SessionEvent{
			Type:  remotecontrol.SessionEventError,
			Error: startErr,
		}
		act.Close()
		return nil, startErr
	}

	go func() {
		defer close(drainDone)
		for ev := range turn.Events() {
			switch ev.Type {
			case actor.EventDelta:
				if ev.Delta != "" {
					replyBuf.WriteString(ev.Delta)
					events <- remotecontrol.SessionEvent{
						Type:  remotecontrol.SessionEventTextDelta,
						Delta: ev.Delta,
					}
				}
			case actor.EventThought:
				// The model's reasoning, forwarded as it arrives: a remote
				// client draws the same thinking row a local one does. It
				// used to be dropped here, so the row never appeared.
				if ev.Thought != "" {
					events <- remotecontrol.SessionEvent{
						Type:  remotecontrol.SessionEventThought,
						Delta: ev.Thought,
					}
				}
			case actor.EventUsage:
				if ev.Usage != nil {
					if s.opts.ObserveExecution != nil {
						s.opts.ObserveExecution(convID, remotecontrol.DiagnosticsExecution{
							Kind: remotecontrol.DiagnosticsUsageReported,
							Usage: &remotecontrol.DiagnosticsUsage{
								PromptTokens:     ev.Usage.PromptTokens,
								CompletionTokens: ev.Usage.OutputTokens,
								TotalTokens:      ev.Usage.TotalTokens,
								ReasoningTokens:  ev.Usage.ThoughtsTokens,
								CachedTokens:     ev.Usage.CachedTokens,
							},
						})
					}
					events <- remotecontrol.SessionEvent{
						Type: remotecontrol.SessionEventUsage,
						Usage: &remotecontrol.SessionUsage{
							PromptTokens:     ev.Usage.PromptTokens,
							CompletionTokens: ev.Usage.OutputTokens,
							TotalTokens:      ev.Usage.TotalTokens,
							ReasoningTokens:  ev.Usage.ThoughtsTokens,
							CachedTokens:     ev.Usage.CachedTokens,
						},
					}
				}
			case actor.EventApprovalRequired:
				// The policy wants the user's approval before this call runs,
				// and the actor is parked on `approvalWake` until it gets one.
				// Forwarding the event is what turns that park into a prompt a
				// remote client can answer. This case did not exist, so a host
				// in request-review mode never asked: the turn looked like it
				// ran, and the user never saw the question.
				//
				// The answer reaches the actor through the closure below, and
				// the closure is called by whoever answers the client's card —
				// not here. Parking this goroutine on the answer would stop the
				// turn's only event reader, so the events the answer produces
				// would never be read: the turn would deadlock on its own
				// answer.
				if ev.ToolCall != nil {
					target := toolrunner.ToolTarget(backend.ToolCall{Name: ev.ToolCall.Name, Arguments: json.RawMessage(ev.ToolCall.Input)})
					callID := ev.ToolCall.ID
					events <- remotecontrol.SessionEvent{
						Type: remotecontrol.SessionEventApproval,
						Approval: &remotecontrol.SessionApproval{
							ToolCallID: callID,
							ToolName:   ev.ToolCall.Name,
							Target:     target,
							Reason:     "Approve '" + ev.ToolCall.Name + "' on '" + target + "'?",
							Answer: func(approved bool, feedback string) {
								if approved {
									// The actor is about to release the call;
									// the tool's own pipeline asks the same
									// question again at Execute time and has
									// nobody to ask, so the approval has to
									// reach the gate that will run it. Without
									// this the user says yes and the call comes
									// back "denied".
									for _, t := range allTools {
										if g, ok := t.(*agentturn.GatedTool); ok && g.Name() == ev.ToolCall.Name {
											g.AllowOnce(ev.ToolCall.Input)
											break
										}
									}
								}
								if err := act.Approve(callID, approved, feedback); err != nil {
									log.Printf("rchost: approval for %s: %v", callID, err)
								}
							},
						},
					}
				}
			case actor.EventRecoveryApplied, actor.EventSteerApplied:
				// Notices are what the user sees while a turn recovers; they
				// are not part of the answer and must not stop it.
				notice := strings.TrimSpace(ev.Recovery)
				if notice == "" {
					notice = strings.TrimSpace(ev.SteerInstruction)
				}
				if notice != "" {
					events <- remotecontrol.SessionEvent{
						Type:   remotecontrol.SessionEventNotice,
						Notice: notice,
					}
				}
			case actor.EventToolCallStarted:
				if ev.ToolCall != nil {
					raw := []byte(ev.ToolCall.Input)
					if len(raw) == 0 {
						raw = []byte("{}")
					}
					events <- remotecontrol.SessionEvent{
						Type: remotecontrol.SessionEventToolStart,
						ToolCall: cascades.ToolCall{
							Name: ev.ToolCall.Name,
							Args: raw,
						},
					}
				}
			case actor.EventToolCallFinished:
				if ev.ToolCall != nil {
					raw := []byte(ev.ToolCall.Input)
					if len(raw) == 0 {
						raw = []byte("{}")
					}
					out := ""
					ok := true
					if ev.ToolResult != nil {
						out = ev.ToolResult.Output
						ok = ev.ToolResult.Error == ""
					}
					tc := cascades.ToolCall{
						Name:   ev.ToolCall.Name,
						Args:   raw,
						Result: out,
						OK:     ok,
					}
					toolCalls = append(toolCalls, tc)
					events <- remotecontrol.SessionEvent{
						Type:     remotecontrol.SessionEventToolCall,
						ToolCall: tc,
					}
				}
			case actor.EventTurnCompleted, actor.EventCancelled:
				signalDone()
			case actor.EventError:
				if ev.Error != "" {
					events <- remotecontrol.SessionEvent{
						Type:  remotecontrol.SessionEventError,
						Error: errors.New(ev.Error),
					}
				}
				signalDone()
			}
		}
	}()

	select {
	case <-ctx.Done():
		_ = act.CancelTurn("context cancelled")
		select {
		case <-turnDone:
		case <-time.After(2 * time.Second):
		}
	case <-turnDone:
	}

	act.Close()
	<-drainDone

	s.reportTurnEnd(convID, turn, nil)

	stopReason := cascades.StopReasonEndTurn
	events <- remotecontrol.SessionEvent{
		Type:       remotecontrol.SessionEventDone,
		StopReason: stopReason,
	}

	msg := remotecontrol.SessionMessage{
		Role:       "assistant",
		Content:    replyBuf.String(),
		ToolCalls:  toolCalls,
		StopReason: stopReason,
	}
	return []remotecontrol.SessionMessage{msg}, nil
}

// reportTurnStart records that a turn began, for the diagnostics surface.
//
// It is reported before the turn is started, not after: a turn that never got
// going is still a turn the user asked for, and the surface has to be able to
// say so instead of showing nothing happened.
func (s *remoteCascadeSession) reportTurnStart(convID string) {
	if s.opts.ObserveExecution == nil {
		return
	}
	s.opts.ObserveExecution(convID, remotecontrol.DiagnosticsExecution{Kind: remotecontrol.DiagnosticsTurnStarted})
}

// reportTurnEnd records how a turn finished. startErr is the failure that kept
// the turn from starting; otherwise the handle carries the outcome.
func (s *remoteCascadeSession) reportTurnEnd(convID string, turn *actor.TurnHandle, startErr error) {
	if s.opts.ObserveExecution == nil {
		return
	}
	ev := remotecontrol.DiagnosticsExecution{Kind: remotecontrol.DiagnosticsTurnEnded, Status: remotecontrol.DiagnosticsTurnCompleted}
	switch {
	case startErr != nil:
		ev.Status, ev.Err = remotecontrol.DiagnosticsTurnFailed, startErr
	case turn != nil && turn.Err() != nil:
		ev.Err = turn.Err()
		ev.Status = remotecontrol.DiagnosticsTurnFailed
		if errors.Is(ev.Err, actor.ErrTurnCancelled) || errors.Is(ev.Err, context.Canceled) {
			ev.Status = remotecontrol.DiagnosticsTurnCancelled
		}
	}
	s.opts.ObserveExecution(convID, ev)
}

func seedCascadeHistory(act *actor.Actor, turns []cascades.HistoryTurn) {
	if act == nil || len(turns) == 0 {
		return
	}
	messages := make([]actor.ConversationMessage, 0, len(turns))
	for _, t := range turns {
		switch strings.ToLower(strings.TrimSpace(t.Role)) {
		case "tool":
			messages = append(messages,
				actor.ConversationMessage{Role: actor.RoleAssistant, ToolCalls: []actor.ToolCall{{ID: t.ToolID, Name: t.ToolName, Input: t.ToolArgs}}},
				actor.ConversationMessage{Role: actor.RoleTool, Content: t.Text, ToolCallID: t.ToolID, ToolName: t.ToolName},
			)
		case "assistant":
			messages = append(messages, actor.ConversationMessage{Role: actor.RoleAssistant, Content: t.Text})
		default:
			messages = append(messages, actor.ConversationMessage{Role: actor.RoleUser, Content: t.Text})
		}
	}
	act.Trajectory().SeedHistory(messages)
}

func NewRemoteCascadeSession(opts RemoteCascadeOptions) remotecontrol.SessionFactory {
	return func(ctx context.Context, prompt cascades.Prompt, sOpts cascades.SendOptions) (remotecontrol.Session, error) {
		return &remoteCascadeSession{
			opts:   opts,
			prompt: prompt,
			sOpts:  sOpts,
		}, nil
	}
}

// buildRemoteSystemPrompt renders the system prompt a remote turn runs on.
//
// It is a function rather than inline code so the prompt a *remote* session
// actually builds can be asserted on, instead of a test re-deriving it and
// proving nothing about this path.
//
// The rule wiring is the part that was missing: this is the third caller of
// agyprompt.Build (the TUI and the agent server are the others) and it was the
// only one that never set Options.UserRules. A user's workspace AGENTS.md and
// every enabled plugin's rules/ were therefore invisible to a remote turn —
// silently, because the prompt still built and the session still worked, it
// just had no rules in it. Measured 2026-12-02 with oil-oil/agy-fast-io
// installed: DiscoverUserRules found its 4,623-byte rules/AGENTS.md, Build
// carried it when UserRules was set (12,211 -> 17,236 bytes), and this path
// produced the 12,211-byte prompt with no <RULE[...] block at all.
func buildRemoteSystemPrompt(workspace, agentDir, convID string) string {
	promptOpts := agyprompt.DefaultOptions(workspace, agentDir, convID)
	skillPaths := agyprompt.AgySkillPaths(agentDir, workspace)
	if dir := pigasusskills.SkillsDir(configdir.Dir()); dir != "" {
		skillPaths = append(skillPaths, dir)
	}
	promptOpts.Skills = agyprompt.DiscoverSkills(skillPaths)
	promptOpts.UserRules = agyprompt.DiscoverUserRules(workspace, agentDir)
	return agyprompt.Build(promptOpts)
}
