// gate_approval_test.go — the two gates must agree.
//
// A gated tool is consulted twice per call:
//
//   - `RequiresApproval`, by the actor, which parks the turn and asks the user;
//   - the toolrunner pipeline inside `Execute`, which decides again and has
//     nobody to ask, so its Ask means "denied".
//
// The user's approval therefore has to reach the second gate, or the answer is
// thrown away. Measured 2026-12-02 on a live host: the card was answered
// "allow" and the tool result still read "Permission prompt … was denied".
package agentturn

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/policy/permissions"
)

// shellTool is a minimal stand-in for run_command: it records that it ran.
type shellTool struct {
	ran    bool
	output string
}

func (s *shellTool) Name() string        { return "run_command" }
func (s *shellTool) Description() string { return "run a command" }
func (s *shellTool) Definition() actor.ToolDefinition {
	return actor.ToolDefinition{Name: s.Name()}
}
func (s *shellTool) RequiresApproval(string) bool { return false }
func (s *shellTool) Execute(_ context.Context, _ string) (actor.ToolResult, error) {
	s.ran = true
	return actor.ToolResult{Output: "PERMPROBE_OK"}, nil
}

// reviewPolicy is the host's shape for a settings file that asks about a shell
// command: `strict`. (With `request-review` the resolved mode for a settings
// file with no saved agentMode is auto, and auto approves a safe command —
// official-docs/settings.md: "strict and always-proceed … override auto mode".
// So `strict` is the one mode whose question a host has to be able to answer.)
func reviewPolicy() permissions.Policy {
	return permissions.Policy{
		Mode:           permissions.ModeAuto,
		ToolPermission: permissions.ToolPermissionStrict,
	}
}

// TestApprovedCallRuns — the actor asked, the user said yes, the call runs.
func TestApprovedCallRuns(t *testing.T) {
	inner := &shellTool{}
	p := reviewPolicy()
	gated := NewGatedTool(inner, &p, nil)

	input := `{"CommandLine":"echo PERMPROBE_OK"}`
	if !gated.RequiresApproval(input) {
		t.Fatal("strict must ask before a shell command")
	}
	// What the approval path does when the user answers "allow".
	gated.AllowOnce(input)

	res, err := gated.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !inner.ran {
		t.Fatalf("the approved call did not run; result = %+v", res)
	}
	if res.Error != "" {
		t.Fatalf("the approved call reported an error: %q", res.Error)
	}
	if res.Output != "PERMPROBE_OK" {
		t.Errorf("output = %q", res.Output)
	}
}

// TestUnapprovedCallIsDenied — without an approval the pipeline refuses, which
// is the safe half: nobody answered, so nothing runs.
func TestUnapprovedCallIsDenied(t *testing.T) {
	inner := &shellTool{}
	p := reviewPolicy()
	gated := NewGatedTool(inner, &p, nil)

	input := `{"CommandLine":"echo PERMPROBE_OK"}`
	res, err := gated.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if inner.ran {
		t.Fatal("an unapproved call ran: the pipeline's Ask became an allow")
	}
	if res.Error == "" && res.Output == "" {
		t.Error("a refused call produced no explanation for the model")
	}
}

// TestApprovalIsConsumedOnce — the approval covers the call it was given for,
// not every later call with the same text.
func TestApprovalIsConsumedOnce(t *testing.T) {
	inner := &shellTool{}
	p := reviewPolicy()
	gated := NewGatedTool(inner, &p, nil)
	input := `{"CommandLine":"echo PERMPROBE_OK"}`

	gated.AllowOnce(input)
	if _, err := gated.Execute(context.Background(), input); err != nil {
		t.Fatalf("first Execute: %v", err)
	}
	inner.ran = false
	if _, err := gated.Execute(context.Background(), input); err != nil {
		t.Fatalf("second Execute: %v", err)
	}
	if inner.ran {
		t.Fatal("one approval authorised two calls")
	}
}

// TestApprovalKeyIsTheCall — an approval for one command does not authorise a
// different one, even on the same tool.
func TestApprovalKeyIsTheCall(t *testing.T) {
	inner := &shellTool{}
	p := reviewPolicy()
	gated := NewGatedTool(inner, &p, nil)

	gated.AllowOnce(`{"CommandLine":"echo one"}`)
	if _, err := gated.Execute(context.Background(), `{"CommandLine":"rm -rf /tmp/x"}`); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if inner.ran {
		t.Fatal("an approval for one command authorised another")
	}
}

// TestGatedToolNamesItself guards the row a client draws: the wrapper must not
// change the tool's name, or the transcript names a tool the model never asked
// for.
func TestGatedToolNamesItself(t *testing.T) {
	inner := &shellTool{}
	p := reviewPolicy()
	gated := NewGatedTool(inner, &p, nil)
	if gated.Name() != "run_command" {
		t.Errorf("Name = %q", gated.Name())
	}
	if _, err := json.Marshal(gated.Definition()); err != nil {
		t.Errorf("Definition: %v", err)
	}
}
