package main

// policyprobe prints what the permission policy decides for a shell call under
// the current settings. It is the diagnostic for "the host ran the command
// without asking": either the policy says Allow (a settings/policy question) or
// it says Ask (a plumbing question), and those have nothing in common.

import (
	"fmt"
	"os"

	"github.com/justwasm/pigasus/internal/app/session/setup"
	"github.com/justwasm/pigasus/internal/core/settings"
	corehooks "github.com/justwasm/pigasus/internal/core/policy/hooks"
	"github.com/justwasm/pigasus/internal/core/policy/permissions"
)

var _ = corehooks.DecisionAllow

func main() {
	fmt.Println("settings file:", settings.Path())
	fmt.Printf("agentMode=%q toolPermission=%q\n", settings.String("agentMode"), settings.String("toolPermission"))
	p := setup.PolicyFrom("", false)
	fmt.Printf("policy: mode=%q toolPermission=%q strict=%v skip=%v sandbox=%v\n",
		p.Mode, p.ToolPermission, p.Strict, p.SkipPermissions, p.SandboxEnabled)
	for _, name := range []string{"run_command", "write_file", "read_file"} {
		fmt.Printf("  Decide(%s, \"echo hi\") = %v\n", name, p.Decide(permissions.Request{Tool: name, Target: "echo hi"}))
	}
	os.Exit(0)
}
