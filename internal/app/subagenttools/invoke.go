package subagenttools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/justwasm/pigasus/actor"
	builtinsubagent "github.com/justwasm/pigasus/internal/app/subagent/builtin"
	"github.com/justwasm/pigasus/internal/app/tools/filesystem"
	"github.com/justwasm/pigasus/internal/app/tools/web"
)

// invokeTool is the full LLM-driven delegation tool.
type invokeTool struct {
	deps Deps
	defs *Store
}

func (t *invokeTool) Name() string        { return "invoke_subagent" }
func (t *invokeTool) Description() string { return invokeSubagentDescription("") }

func (t *invokeTool) RequiresApproval(_ string) bool { return false }

func (t *invokeTool) Definition() actor.ToolDefinition {
	return actor.ToolDefinition{
		Name:        "invoke_subagent",
		Description: invokeSubagentDescription(""),
		Parameters: map[string]any{
			"type": "OBJECT",
			"properties": map[string]any{
				"TypeName": map[string]any{
					"type":        "STRING",
					"description": "Type name of the subagent to invoke.",
				},
				"Role": map[string]any{
					"type":        "STRING",
					"description": "A 2-5 word description of the subagent's role. Should read similar to a job title, e.g. 'Codebase Researcher', 'Database Debugger', etc. Should also be detailed enough to distinguish between different subagents who might share similar purposes.",
				},
				"Prompt": map[string]any{
					"type":        "STRING",
					"description": "A clear, actionable task description for the subagent. Be specific about what the subagent should do and what information it should return.",
				},
				"Model": map[string]any{
					"type":        "STRING",
					"description": "Model for the subagent. 'inherit' (default): Uses your model. Default to 'inherit' unless the user explicitly requests a different model. 'flash_lite': The lightest, fastest model for trivial or high-volume tasks. 'flash': A lighter, faster model for simple tasks. 'pro': A larger model for complex work.",
					"enum": []string{
						"inherit",
						"flash_lite",
						"flash",
						"pro",
					},
				},
				"Workspace": map[string]any{
					"type":        "STRING",
					"description": "Workspace mode for the subagent. 'inherit' (default) uses the same workspace as the parent. 'branch' creates a new isolated workspace branched or cloned from the parent. 'share' creates a new workspace sharing the parent's underlying repository directory (similar to a git worktree or Mercurial 'hg share'), allowing independent branching without duplicating storage. If omitted, defaults to 'inherit'.",
				},
			},
			"required": []string{
				"TypeName",
				"Role",
				"Prompt",
			},
		},
	}
}

func invokeSubagentDescription(_ string) string {
	return "Launch a subagent. It runs in the background with its own prompt and sends you a message when it completes or needs guidance; there is no need to poll.\n\n" +
		"Guidelines:\n" +
		"* The subagent is identified by the conversationId returned; message it with the send_message tool.\n" +
		"* Multiple subagents may share a type name; each still gets a unique conversationId.\n" +
		"* If a task continues an existing subagent's work, message that subagent instead of launching a new one."
}

type invokeArgs struct {
	Prompt       string `json:"prompt"`
	PromptCap    string `json:"Prompt,omitempty"`
	AgentName    string `json:"agent_name,omitempty"`
	TypeName     string `json:"type_name,omitempty"`
	TypeNameCap  string `json:"TypeName,omitempty"`
	Role         string `json:"role,omitempty"`
	RoleCap      string `json:"Role,omitempty"`
	Model        string `json:"model,omitempty"`
	ModelCap     string `json:"Model,omitempty"`
	SystemPrompt string `json:"system_prompt,omitempty"`
	Worktree     string `json:"worktree,omitempty"`
	Workspace    string `json:"workspace,omitempty"`
	WorkspaceCap string `json:"Workspace,omitempty"`
}

func parseInvokeArgs(params json.RawMessage, deps Deps) (invokeArgs, error) {
	var args invokeArgs
	if err := json.Unmarshal(params, &args); err != nil {
		return invokeArgs{}, fmt.Errorf("invoke_subagent: parse args: %w", err)
	}
	args.Prompt = firstNonEmpty(args.Prompt, args.PromptCap)
	if args.Prompt == "" {
		return invokeArgs{}, errors.New("invoke_subagent: prompt is required")
	}
	args.Model = firstNonEmpty(args.Model, args.ModelCap)
	if args.Model == "inherit" {
		args.Model = ""
	}
	args.Workspace = firstNonEmpty(args.Workspace, args.WorkspaceCap)
	if strings.TrimSpace(args.Worktree) == "" && args.Workspace == "inherit" {
		args.Worktree = deps.CWD
	}
	args.TypeName = firstNonEmpty(args.TypeName, args.TypeNameCap, args.AgentName)
	args.Role = firstNonEmpty(args.Role, args.RoleCap)
	return args, nil
}

// researchSystemPrompt is the reference's research type's own
// instruction.
//
// 【一手】 the 1.4.6 capture describes the type as a "Research subagent
// with read-only tools for exploring the codebase, searching the web,
// and reading files".
const researchSystemPrompt = "You are a research subagent. You have read-only tools for exploring the codebase, searching the web, and reading files."

// resolve turns the request into the delegation to run.
//
// handled is true when the request was answered without a delegation:
// a built-in type runs its own handler, and a type the conversation
// cannot reach is refused with the reference's own sentence.
//
// The type decides the tool set, and that is the reference's
// authorization model:
//
//   - a type the conversation defined runs under the grant its
//     definition recorded;
//   - `self` inherits the parent's full configuration — its tools, its
//     system prompt and its model;
//   - `research` runs on the read-only research set;
//   - an unnamed request runs on the base set every subagent gets.
func (t *invokeTool) resolve(ctx context.Context, args invokeArgs) (Invocation, bool, actor.ToolResult, error) {
	typeName := strings.TrimSpace(args.TypeName)
	switch typeName {
	case "":
		// The reference's own declaration lists TypeName as required,
		// so an unnamed request is the clone's leniency. It runs on the
		// reference's base set: the research tools and the messaging
		// tool.
		inv := t.invocation(args, Grant{}, grantedToolSet(t.deps, t.defs, Grant{}))
		inv.SystemPrompt = t.resolveSystemPrompt(args, t.deps.parentPrompt())
		return inv, false, actor.ToolResult{}, nil
	case "self":
		// The reference's self type: "inherits the parent agent's full
		// configuration including tools, system prompt, and model". The
		// parent's prompt is used as it is — the role prefix does not
		// apply, because self *is* the parent.
		inv := t.invocation(args, Grant{}.All(), selfToolSet(t.deps, t.defs))
		inv.SystemPrompt = t.deps.parentPrompt()
		inv.InheritPrompt = true
		return inv, false, actor.ToolResult{}, nil
	case "research":
		inv := t.invocation(args, Grant{}, grantedToolSet(t.deps, t.defs, Grant{}))
		inv.SystemPrompt = t.resolveSystemPrompt(args, researchSystemPrompt)
		return inv, false, actor.ToolResult{}, nil
	case string(builtinsubagent.KindDeepCoder):
		inv := t.invocation(args, Grant{}.All(), selfToolSet(t.deps, t.defs))
		inv.SystemPrompt = t.resolveSystemPrompt(args, builtinsubagent.DeepCoderCoordinatorPrompt(2))
		if inv.Role == "" {
			inv.Role = builtinsubagent.RoleDeepCoder
		}
		return inv, false, actor.ToolResult{}, nil
	case string(builtinsubagent.KindDeepCoderWorkerL0):
		inv := t.invocation(args, Grant{Write: true, MCP: true}, grantedToolSet(t.deps, t.defs, Grant{Write: true, MCP: true}))
		inv.SystemPrompt = t.resolveSystemPrompt(args, builtinsubagent.DeepCoderWorkerL0Prompt)
		if inv.Role == "" {
			inv.Role = builtinsubagent.RoleDeepCoderWorkerL0
		}
		return inv, false, actor.ToolResult{}, nil
	case string(builtinsubagent.KindDeepCoderImprovementWorker):
		inv := t.invocation(args, Grant{Write: true, MCP: true}, grantedToolSet(t.deps, t.defs, Grant{Write: true, MCP: true}))
		inv.SystemPrompt = t.resolveSystemPrompt(args, builtinsubagent.DeepCoderImprovementWorkerPrompt)
		if inv.Role == "" {
			inv.Role = builtinsubagent.RoleDeepCoderImprovementWorker
		}
		return inv, false, actor.ToolResult{}, nil
	case string(builtinsubagent.KindDeepInvestigator):
		inv := t.invocation(args, Grant{MCP: true, Subagent: true}, grantedToolSet(t.deps, t.defs, Grant{MCP: true, Subagent: true}))
		inv.SystemPrompt = t.resolveSystemPrompt(args, builtinsubagent.DeepInvestigatorCoordinatorPrompt(2))
		if inv.Role == "" {
			inv.Role = builtinsubagent.RoleDeepInvestigator
		}
		return inv, false, actor.ToolResult{}, nil
	case string(builtinsubagent.KindDeepInvestigatorWorkerL0):
		inv := t.invocation(args, Grant{MCP: true}, grantedToolSet(t.deps, t.defs, Grant{MCP: true}))
		inv.SystemPrompt = t.resolveSystemPrompt(args, builtinsubagent.DeepInvestigatorWorkerL0Prompt)
		if inv.Role == "" {
			inv.Role = builtinsubagent.RoleDeepInvestigatorWorkerL0
		}
		return inv, false, actor.ToolResult{}, nil
	case string(builtinsubagent.KindDeepInvestigatorImprovementWorker):
		inv := t.invocation(args, Grant{MCP: true}, grantedToolSet(t.deps, t.defs, Grant{MCP: true}))
		inv.SystemPrompt = t.resolveSystemPrompt(args, builtinsubagent.DeepInvestigatorImprovementWorkerPrompt)
		if inv.Role == "" {
			inv.Role = builtinsubagent.RoleDeepInvestigatorImprovementWorker
		}
		return inv, false, actor.ToolResult{}, nil
	case string(builtinsubagent.KindImageGenerator):
		if t.deps.Provider != nil && t.deps.ImageGenerator != nil {
			inv := t.invocation(args, Grant{}, imageGeneratorToolSet(t.deps))
			if inv.Worktree == "" {
				inv.Worktree = t.deps.CWD
			}
			inv.SystemPrompt = t.resolveSystemPrompt(args, builtinsubagent.ImageGeneratorInstructions)
			if inv.Role == "" {
				inv.Role = "Image Generator"
			}
			return inv, false, actor.ToolResult{}, nil
		}
	}
	if twRole, ok := builtinsubagent.LookupTeamworkRole(typeName); ok {
		grant := Grant{
			Write:    twRole.CanWrite,
			MCP:      twRole.CanMCP,
			Subagent: twRole.CanSubagent,
		}
		var tools []actor.Tool
		if twRole.CanSubagent {
			tools = selfToolSet(t.deps, t.defs)
		} else {
			tools = grantedToolSet(t.deps, t.defs, grant)
		}
		inv := t.invocation(args, grant, tools)
		inv.SystemPrompt = t.resolveSystemPrompt(args, twRole.SystemPrompt)
		if inv.Role == "" {
			inv.Role = twRole.Role
		}
		return inv, false, actor.ToolResult{}, nil
	}
	if def, ok := t.definition(typeName); ok {
		inv := t.invocation(args, def.Grant, grantedToolSet(t.deps, t.defs, def.Grant))
		inv.SystemPrompt = t.resolveSystemPrompt(args, t.deps.parentPrompt())
		return inv, false, actor.ToolResult{}, nil
	}
	if _, ok := t.builtinRegistry().Spec(typeName); ok {
		res, err := invokeBuiltinSubagent(ctx, t.builtinRegistry(), typeName, args.Prompt)
		return Invocation{}, true, res, err
	}
	text := resultStamp(time.Now()) + fmt.Sprintf("Encountered error in tool execution: subagent %q not found or not allowed to be invoked", typeName)
	return Invocation{}, true, actor.ToolResult{
		Output: text,
	}, nil
}

// invocation assembles the delegation request: the prompt, the model
// and the tool set the type's grant allows.
func (t *invokeTool) invocation(args invokeArgs, grant Grant, toolSet []actor.Tool) Invocation {
	return Invocation{
		Prompt:   args.Prompt,
		Model:    args.Model,
		Worktree: args.Worktree,
		Grant:    grant,
		Tools:    toolSet,
		TypeName: strings.TrimSpace(args.TypeName),
		Role:     args.Role,
	}
}

// resolveSystemPrompt computes the subagent's system prompt.
//
// The order is the call's own override, then the definition's prompt,
// then the type's base (the parent's prompt, or the research type's own
// instruction). The role prefix goes on top of whichever of those the
// call resolved to.
func (t *invokeTool) resolveSystemPrompt(args invokeArgs, base string) string {
	systemPrompt := args.SystemPrompt
	if def, ok := t.definition(args.TypeName); ok && def.SystemPrompt != "" {
		systemPrompt = def.SystemPrompt
	}
	if systemPrompt == "" {
		systemPrompt = base
	}
	return rolePrompt(args, systemPrompt)
}

// definition looks a type up in the conversation's definition store.
//
// The reference's own built-in types are never in it, and a definition
// of the same name does not shadow them: `self` and `research` are the
// reference's, and the switch in resolve has already answered for them.
func (t *invokeTool) definition(typeName string) (Invocation, bool) {
	switch typeName {
	case "", "self", "research",
		"DeepCoder", "DeepCoderWorkerL0", "DeepCoderImprovementWorker",
		"DeepInvestigator", "DeepInvestigatorWorkerL0", "DeepInvestigatorImprovementWorker":
		return Invocation{}, false
	}
	if _, ok := builtinsubagent.LookupTeamworkRole(typeName); ok {
		return Invocation{}, false
	}
	if t.defs == nil {
		return Invocation{}, false
	}
	def, ok := t.defs.Get(typeName)
	return def, ok
}

// rolePrompt puts the role prefix on top of a prompt.
//
// The prefix is the clone's own reconstruction of what the reference
// does with the call's `Role` ("A 2-5 word description of the
// subagent's role"), and it does not apply to `self` — that type *is*
// the parent.
func rolePrompt(args invokeArgs, prompt string) string {
	if args.Role == "" {
		return prompt
	}
	if prompt != "" {
		return "You are a subagent acting as: " + args.Role + ".\n\n" + prompt
	}
	return "You are a subagent acting as: " + args.Role + "."
}

func invokeSuccessResult(res Result) (actor.ToolResult, error) {
	body := map[string]any{
		"ok":          true,
		"subagent_id": res.SubagentID,
		"text":        res.Text,
		"duration_ms": res.Duration.Milliseconds(),
	}
	if res.SessionID != "" {
		body["session_id"] = res.SessionID
	}
	encoded, _ := json.Marshal(body)
	return actor.ToolResult{
		Output: string(encoded),
	}, nil
}

func invokeErrorResult(res Result, err error) (actor.ToolResult, error) {
	body := map[string]any{
		"ok":          false,
		"error":       err.Error(),
		"subagent_id": res.SubagentID,
	}
	if res.SessionID != "" {
		body["session_id"] = res.SessionID
	}
	body["duration_ms"] = res.Duration.Milliseconds()
	encoded, _ := json.Marshal(body)
	return actor.ToolResult{
		Output: string(encoded),
		Error:  err.Error(),
	}, nil
}

func (t *invokeTool) isActorSubagentType(name string) bool {
	switch name {
	case "self", "research",
		string(builtinsubagent.KindDeepCoder),
		string(builtinsubagent.KindDeepCoderWorkerL0),
		string(builtinsubagent.KindDeepCoderImprovementWorker),
		string(builtinsubagent.KindDeepInvestigator),
		string(builtinsubagent.KindDeepInvestigatorWorkerL0),
		string(builtinsubagent.KindDeepInvestigatorImprovementWorker):
		return true
	case string(builtinsubagent.KindImageGenerator):
		return t.deps.Provider != nil && t.deps.ImageGenerator != nil
	}
	if _, ok := builtinsubagent.LookupTeamworkRole(name); ok {
		return true
	}
	if t.defs != nil {
		if _, ok := t.defs.Get(name); ok {
			return true
		}
	}
	return false
}

func imageGeneratorToolSet(deps Deps) []actor.Tool {
	return []actor.Tool{
		adaptSubagentTool(&web.GenerateImage{
			Workspace:      deps.CWD,
			ConversationID: deps.ConversationID,
			Provider:       deps.ImageGenerator,
		}),
		adaptSubagentTool(&filesystem.ViewFile{
			Workspace: deps.CWD,
		}),
		&sendMessageTool{registry: deps.Registry, owner: deps.ConversationID},
	}
}

// Execute launches the delegation and returns the reference's
// acknowledgement.
func (t *invokeTool) Execute(ctx context.Context, input string) (actor.ToolResult, error) {
	args, err := parseInvokeArgs([]byte(input), t.deps)
	if err != nil {
		return actor.ToolResult{Error: err.Error()}, err
	}
	if name := strings.TrimSpace(args.AgentName); name != "" && !t.isActorSubagentType(name) {
		return invokeBuiltinSubagent(ctx, t.builtinRegistry(), name, args.Prompt)
	}
	inv, handled, res, err := t.resolve(ctx, args)
	if handled {
		return res, err
	}
	launched, err := Launch(ctx, inv, t.deps)
	if err != nil {
		return invokeErrorResult(Result{}, err)
	}
	return actor.ToolResult{
		Output: launched.Acknowledgement.Text(),
	}, nil
}

// builtinRegistry resolves builtin handlers from the originating session.
func (t *invokeTool) builtinRegistry() *builtinsubagent.Registry {
	if t.deps.Builtins != nil {
		return t.deps.Builtins
	}
	return builtinSubagentRegistry()
}

func invokeBuiltinSubagent(ctx context.Context, reg *builtinsubagent.Registry, name, prompt string) (actor.ToolResult, error) {
	res, err := reg.Invoke(ctx, name, prompt)
	if err != nil {
		body := map[string]any{
			"ok":         false,
			"agent_name": name,
			"error":      err.Error(),
		}
		encoded, _ := json.Marshal(body)
		return actor.ToolResult{
			Output: string(encoded),
			Error:  err.Error(),
		}, nil
	}
	body := map[string]any{
		"ok":            true,
		"agent_name":    name,
		"text":          res.Text,
		"path":          res.Path,
		"mime_type":     res.MIMEType,
		"bytes":         res.Bytes,
		"deterministic": res.Deterministic,
	}
	encoded, _ := json.Marshal(body)
	return actor.ToolResult{
		Output: string(encoded),
	}, nil
}

var (
	builtinRegistryOnce = new(sync.Once)
	builtinRegistry     *builtinsubagent.Registry
	builtinRegistryMu   sync.Mutex
)

func builtinSubagentRegistry() *builtinsubagent.Registry {
	builtinRegistryOnce.Do(func() {
		builtinRegistry = builtinsubagent.Default()
	})
	// The lock matters: a session installs its own registry (the browser
	// agent's handler carries that turn's model and services), and a
	// tool call reads the registry while the next turn installs one.
	builtinRegistryMu.Lock()
	defer builtinRegistryMu.Unlock()
	return builtinRegistry
}

func SetBuiltinSubagentRegistry(r *builtinsubagent.Registry) {
	builtinRegistryMu.Lock()
	defer builtinRegistryMu.Unlock()
	// The lazy default must not overwrite a registry a session has
	// already installed. Marking the Once as done *before* the
	// assignment is what makes that true: without it, the first read
	// after this call would seed the default and silently drop the
	// session's registry — a browser agent installed at session setup
	// would simply never be routed to.
	builtinRegistryOnce.Do(func() {})
	builtinRegistry = r
}

func BuiltinSubagentCatalog() string {
	reg := builtinSubagentRegistry()
	if reg == nil {
		return ""
	}
	return reg.Catalog()
}
