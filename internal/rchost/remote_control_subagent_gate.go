package rchost

import (
	"context"
	"encoding/json"

	"github.com/justwasm/pigasus/internal/app/session/setup"
	"github.com/justwasm/pigasus/internal/app/subagenttools"
	"github.com/justwasm/pigasus/internal/app/toolrunner"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/core/policy/permissions"
)

// remoteSubagentGate applies the parent's policy to every child tool call.
// Child actors cannot answer their own permission requests.
type remoteSubagentGate struct {
	policy         *permissions.Policy
	host           interaction.Host
	workspace      string
	conversationID string
}

// Decide forwards Ask to the existing host and fails closed without an answer.
func (g *remoteSubagentGate) Decide(ctx context.Context, name string, args json.RawMessage) subagenttools.GateDecision {
	call := backend.ToolCall{Name: name, Arguments: args}
	decision := toolrunner.Decide(g.policy, setup.SandboxFrom(false, g.workspace, g.conversationID), call)
	if decision.Allow {
		return subagenttools.GateDecision{Allow: true}
	}
	if decision.Ask && g.host != nil {
		answer, err := g.host.Ask(ctx, interaction.Request{Kind: interaction.KindPermission, ToolName: name, Action: name, Target: toolrunner.ToolTarget(call), ArgsJSON: string(args), Reason: decision.Reason})
		if err == nil && answer.Allowed && !answer.Cancelled && ctx.Err() == nil {
			return subagenttools.GateDecision{Allow: true}
		}
	}
	return subagenttools.GateDecision{Reason: decision.Reason}
}
