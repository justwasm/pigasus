package rchost

// prompt_rules_test.go — a remote session builds the same rule-aware prompt the
// TUI does.
//
// `remote-control serve` is the third caller of agyprompt.Build (the TUI and
// the agent server are the others), and it was the only one that never set
// Options.UserRules. A user's workspace AGENTS.md and any enabled plugin's
// rules/ were therefore invisible to a remote turn — silently, because the
// prompt still built and the session still worked; it just had no rules in it.
//
// Measured 2026-12-02 with oil-oil/agy-fast-io installed: DiscoverUserRules
// found its 4,623-byte rules/AGENTS.md, Build carried it when UserRules was set
// (12,211 -> 17,236 bytes), and this path produced the 12,211-byte prompt with
// no <RULE[ block at all. These tests pin the wiring, not the plugin.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/app/prompt/agyprompt"
)

// pluginHome builds the layout agyprompt walks:
//
//	<root>/.gemini/                       plugin rule root's parent
//	<root>/.gemini/antigravity-cli/       app data dir
//	<root>/.gemini/config/plugins/<n>/    an installed plugin
//
// It returns the workspace and the app data dir.
func pluginHome(t *testing.T, ruleBody string) (workspace, appData string) {
	t.Helper()
	root := t.TempDir()
	gemini := filepath.Join(root, ".gemini")
	appData = filepath.Join(gemini, "antigravity-cli")
	plugin := filepath.Join(gemini, "config", "plugins", "fast-io")

	for _, dir := range []string{appData, filepath.Join(plugin, "rules")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(plugin, "plugin.json"), []byte(`{"name":"fast-io"}`), 0o644); err != nil {
		t.Fatalf("plugin.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "rules", "AGENTS.md"), []byte(ruleBody), 0o644); err != nil {
		t.Fatalf("rules/AGENTS.md: %v", err)
	}
	workspace = filepath.Join(root, "ws")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatalf("ws: %v", err)
	}
	return workspace, appData
}

// promptFor builds the prompt through the PRODUCTION function the session
// calls. An earlier version of this test re-derived the prompt itself, so
// deleting the UserRules line from remote_control_session.go left it green —
// a test that proved nothing about the path it claimed to cover.
func promptFor(workspace, appData string) string {
	return buildRemoteSystemPrompt(workspace, appData, "conv-proof")
}

// TestRemoteSessionPromptCarriesPluginRules is the regression: a plugin whose
// whole content is a rule must reach a remote turn's prompt.
func TestRemoteSessionPromptCarriesPluginRules(t *testing.T) {
	const marker = "FASTIO-RULE-MARKER-9f3c"
	workspace, appData := pluginHome(t, "# fast-io\n\n"+marker+"\n")

	// The loader sees it.
	rules := agyprompt.DiscoverUserRules(workspace, appData)
	var found bool
	for _, r := range rules {
		if strings.Contains(r.Content, marker) {
			found = true
		}
	}
	if !found {
		t.Fatalf("DiscoverUserRules did not see the plugin rule (%d rule(s))", len(rules))
	}

	// And the prompt built the way the session builds it carries it.
	prompt := promptFor(workspace, appData)
	if !strings.Contains(prompt, marker) {
		t.Fatal("the remote session's prompt does not carry the plugin rule")
	}
	if !strings.Contains(prompt, "<RULE[") {
		t.Error("the prompt has no <RULE[ block at all")
	}
}

// TestRemoteSessionPromptCarriesWorkspaceAgentsMd is the other half: the
// workspace's own AGENTS.md is a rule too, and it was lost the same way.
func TestRemoteSessionPromptCarriesWorkspaceAgentsMd(t *testing.T) {
	const marker = "WORKSPACE-AGENTS-MARKER-77b1"
	workspace, appData := pluginHome(t, "# plugin rule\n")

	// An AGENTS.md at the workspace root.
	if err := os.WriteFile(filepath.Join(workspace, "AGENTS.md"), []byte("# rules\n\n"+marker+"\n"), 0o644); err != nil {
		t.Fatalf("workspace AGENTS.md: %v", err)
	}

	prompt := promptFor(workspace, appData)
	if !strings.Contains(prompt, marker) {
		t.Fatal("the remote session's prompt does not carry the workspace AGENTS.md")
	}
}

// TestRemoteSessionPromptWithoutRulesStaysClean is the control: with no rules
// installed and no AGENTS.md, nothing is invented.
func TestRemoteSessionPromptWithoutRulesStaysClean(t *testing.T) {
	const marker = "FASTIO-RULE-MARKER-9f3c"
	workspace, appData := pluginHome(t, "# something\n")

	// Remove the plugin entirely.
	plugin := filepath.Join(filepath.Dir(appData), "config", "plugins", "fast-io")
	if err := os.RemoveAll(plugin); err != nil {
		t.Fatalf("remove plugin: %v", err)
	}

	prompt := promptFor(workspace, appData)
	if strings.Contains(prompt, marker) {
		t.Error("a removed plugin's rule is still in the prompt")
	}
	if strings.Contains(prompt, "<RULE[") {
		t.Error("the prompt has a <RULE[ block with no rules installed")
	}
}
