package rchost

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/core/policy/permissions"
)

type childPermissionHost struct {
	answer   interaction.Answer
	err      error
	requests []interaction.Request
}

// Ask records the exact request that would reach the web permission card.
func (h *childPermissionHost) Ask(_ context.Context, req interaction.Request) (interaction.Answer, error) {
	h.requests = append(h.requests, req)
	return h.answer, h.err
}

func TestWebSubagentPermissionGate(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	for _, tc := range []struct {
		name         string
		deny         bool
		allowRule    bool
		cancelled    bool
		host         bool
		allowed      bool
		failed       bool
		wantAllow    bool
		wantRequests int
	}{
		{name: "deny cannot be approved", deny: true, allowRule: true, host: true, allowed: true},
		{name: "allow does not prompt", allowRule: true, wantAllow: true},
		{name: "dismissal is not approval", host: true, allowed: true, cancelled: true, wantRequests: 1},
		{name: "ask without host fails closed"},
		{name: "ask reaches web card", host: true, allowed: true, wantAllow: true, wantRequests: 1},
		{name: "rejected permission", host: true, wantRequests: 1},
		{name: "interaction error", host: true, failed: true, wantRequests: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := permissions.Rule{Tool: "run_command", Pattern: "*"}
			policy := permissions.Policy{Ask: []permissions.Rule{rule}}
			if tc.allowRule {
				policy.Ask = nil
				policy.Allow = []permissions.Rule{rule}
			}
			if tc.deny {
				policy.Deny = []permissions.Rule{rule}
			}
			host := &childPermissionHost{answer: interaction.Answer{Allowed: tc.allowed, Cancelled: tc.cancelled}}
			if tc.failed {
				host.err = errors.New("disconnected")
			}
			gate := &remoteSubagentGate{policy: &policy, workspace: t.TempDir(), conversationID: "parent"}
			if tc.host {
				gate.host = host
			}
			args := json.RawMessage(`{"CommandLine":"echo child"}`)
			got := gate.Decide(context.Background(), "run_command", args)
			if got.Allow != tc.wantAllow || len(host.requests) != tc.wantRequests {
				t.Fatalf("decision=%+v requests=%+v", got, host.requests)
			}
			if len(host.requests) > 0 {
				req := host.requests[0]
				if req.Kind != interaction.KindPermission || req.ToolName != "run_command" || req.ArgsJSON != string(args) {
					t.Fatalf("wrong card: %+v", req)
				}
			}
		})
	}
}
