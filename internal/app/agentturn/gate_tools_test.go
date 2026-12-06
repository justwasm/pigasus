package agentturn

// gate_tools_test.go — a host that spawns its own actor still gets the policy.
//
// `remote-control serve` builds an actor directly, with no Env to carry the
// policy. `GateTools` is what wraps its tools, and this pins that a
// request-review policy makes a shell call require approval — the thing that
// was missing: with no policy, `GatedTool.RequiresApproval` fell back to the
// raw tool's own answer and a command ran unguarded.

import (
	"context"
	"testing"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/policy/permissions"
)

// plainTool is a tool that never asks for approval on its own — which is what a
// shell tool does, and what made the missing policy invisible.
type plainTool struct{ name string }

func (p *plainTool) Name() string                     { return p.name }
func (p *plainTool) Description() string              { return "test tool" }
func (p *plainTool) Definition() actor.ToolDefinition { return actor.ToolDefinition{Name: p.name} }
func (p *plainTool) RequiresApproval(string) bool     { return false }
func (p *plainTool) Execute(context.Context, string) (actor.ToolResult, error) {
	return actor.ToolResult{Output: "ok"}, nil
}

func TestGateTools_RequestReviewAsksForCommands(t *testing.T) {
	policy := permissions.Policy{ToolPermission: permissions.ToolPermissionRequestReview}
	tools := GateTools([]actor.Tool{&plainTool{name: "run_command"}}, &policy)
	if len(tools) != 1 {
		t.Fatalf("tools = %d, want 1", len(tools))
	}
	if !tools[0].RequiresApproval(`{"CommandLine":"rm -rf /tmp/x"}`) {
		t.Error("request-review must ask before a shell command; without this a remote host runs it unguarded")
	}
}

func TestGateTools_NilPolicyLeavesToolsAlone(t *testing.T) {
	// A caller with no policy keeps the old behaviour rather than panicking.
	tools := GateTools([]actor.Tool{&plainTool{name: "run_command"}}, nil)
	if len(tools) != 1 || tools[0].RequiresApproval("{}") {
		t.Error("a nil policy must leave the tools untouched")
	}
}

func TestGateTools_AlwaysProceedDoesNotAsk(t *testing.T) {
	// The host's explicit "never ask" opt-out. `proceed-in-sandbox` is not
	// one: it still asks for a command the sandbox does not cover, which is
	// why the two are different settings.
	policy := permissions.Policy{ToolPermission: permissions.ToolPermissionAlwaysProceed}
	tools := GateTools([]actor.Tool{&plainTool{name: "run_command"}}, &policy)
	if tools[0].RequiresApproval(`{"CommandLine":"ls"}`) {
		t.Error("always-proceed must not ask; it is the user's explicit opt-out")
	}
}
