package hooks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// orgAdminFile writes an admin_settings.json carrying a `hooks` section and
// points the clone's managed-settings path at it.
func orgAdminFile(t *testing.T, hooksSection string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "admin_settings.json")
	if err := os.WriteFile(path, []byte(`{"hooks":`+hooksSection+`}`), 0o600); err != nil {
		t.Fatalf("write admin settings: %v", err)
	}
	t.Setenv("ANTIGRAVITY_ADMIN_SETTINGS", path)
}

// TestLoadReadsOrganizationHooks pins the source: the managed
// admin_settings.json's `hooks` section is loaded, and every entry from it is
// marked Required. agy 1.5.25 keeps organization-required hooks fail-closed
// while user and workspace hooks fail open.
func TestLoadReadsOrganizationHooks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	orgAdminFile(t, `{"org-lint":{"PreToolUse":[{"matcher":"run_command","hooks":[{"command":"/usr/local/bin/org-lint"}]}]}}`)

	reg := Load(t.TempDir())
	if len(reg.Entries) != 1 {
		t.Fatalf("Load read %d entries, want 1: %+v", len(reg.Entries), reg.Entries)
	}
	e := reg.Entries[0]
	if e.Hook != "org-lint" || e.Event != EventPreToolUse {
		t.Errorf("entry = %+v, want the org's PreToolUse hook", e)
	}
	if !e.Required {
		t.Error("an entry from admin_settings.json must be marked Required")
	}
	foundAdminSource := false
	for _, src := range reg.Sources {
		if strings.Contains(src, "admin_settings.json") {
			foundAdminSource = true
		}
	}
	if !foundAdminSource {
		t.Errorf("sources = %v, want the admin source recorded", reg.Sources)
	}
}

// TestUserHooksAreNotRequired pins the other side: a user or workspace hook is
// never Required, so it still fails open.
func TestUserHooksAreNotRequired(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTIGRAVITY_ADMIN_SETTINGS", filepath.Join(home, "absent.json"))
	global := filepath.Join(home, ".gemini", "config")
	if err := os.MkdirAll(global, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(global, "hooks.json"), `{"mine":{"PreToolUse":[{"command":"./mine.sh"}]}}`)

	reg := Load(t.TempDir())
	if len(reg.Entries) != 1 {
		t.Fatalf("Load read %d entries, want 1", len(reg.Entries))
	}
	if reg.Entries[0].Required {
		t.Error("a user hook must not be Required")
	}
}

// TestRequiredHookFailsClosed pins the runtime rule: a required hook that
// cannot run denies the tool call, while the same failure from a user hook
// merely records a problem.
func TestRequiredHookFailsClosed(t *testing.T) {
	required := entry(`echo 'boom' >&2; exit 1`)
	required.Required = true
	out := testRuntime(required).Fire(context.Background(), EventPreToolUse, Input{})
	if out.Decision != DecisionDeny {
		t.Fatalf("decision = %q, want deny (a required hook fails closed)", out.Decision)
	}
	if len(out.Problems) == 0 || !strings.Contains(out.Problems[0], "boom") {
		t.Errorf("problems = %v, want the failure recorded", out.Problems)
	}
	if !strings.Contains(out.Reason, "required hook") {
		t.Errorf("reason = %q, want it to name the required hook", out.Reason)
	}

	// The identical command without Required stays fail-open.
	out = testRuntime(entry(`echo 'boom' >&2; exit 1`)).Fire(context.Background(), EventPreToolUse, Input{})
	if out.Decision != DecisionAllow {
		t.Errorf("decision = %q, want allow for a user hook (fail open)", out.Decision)
	}
}

// TestRequiredHookUnknownDecisionFailsClosed pins the second fail-closed path:
// an unusable answer from a required hook denies, while the same answer from a
// user hook is only logged.
func TestRequiredHookUnknownDecisionFailsClosed(t *testing.T) {
	required := entry(`echo '{"decision":"maybe"}'`)
	required.Required = true
	out := testRuntime(required).Fire(context.Background(), EventPreToolUse, Input{})
	if out.Decision != DecisionDeny {
		t.Fatalf("decision = %q, want deny for a required hook's unusable answer", out.Decision)
	}
	if !strings.Contains(out.Reason, "unusable decision") {
		t.Errorf("reason = %q, want it to name the unusable decision", out.Reason)
	}
}

// TestRequiredHookCannotBeWeakened pins the precedence: a required hook's deny
// survives a later auto-approval from another hook.
func TestRequiredHookCannotBeWeakened(t *testing.T) {
	deny := entry(`echo '{"decision":"deny","reason":"org policy"}'`)
	deny.Required = true
	deny.Hook = "org-police"
	approve := entry(`echo '{"decision":"auto_approve"}'`)
	approve.Hook = "helpful"
	out := testRuntime(deny, approve).Fire(context.Background(), EventPreToolUse, Input{})
	if out.Decision != DecisionDeny {
		t.Errorf("decision = %q, want the org's deny to survive", out.Decision)
	}
}
