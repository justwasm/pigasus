package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/core/cliflags"
	"github.com/justwasm/pigasus/internal/core/policy/trust"
	"github.com/justwasm/pigasus/internal/testguard"
)

// TestMain isolates provider and trust configuration for the command tests.
func TestMain(m *testing.M) { os.Exit(testguard.Run(m)) }

func TestTerminalProviderUsesWorkbenchEntry(t *testing.T) {
	spec := cliflags.TerminalSubcommand()
	var out bytes.Buffer
	if err := spec.Run(&out, []string{"--help"}); err != nil {
		t.Fatal(err)
	}
	// The help must state the entry and its real remaining limits: agent tabs
	// run actual sessions, while shell IPC/MCP control and history restore are
	// still missing.
	for _, want := range []string{"--workbench", "Alt+A agent", "history restore"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("help is missing %q: %s", want, out.String())
		}
	}
	if err := spec.Run(&out, []string{"--workbench", "--cwd", filepath.Join(t.TempDir(), "absent")}); err == nil || !strings.Contains(err.Error(), "workspace") {
		t.Fatalf("provider did not route through native entry: %v", err)
	}
}

func TestWorkbenchWorkspaceTrust(t *testing.T) {
	workspace := t.TempDir()
	var out bytes.Buffer
	if _, accepted, err := workbenchWorkspace(workspace, strings.NewReader("n"), &out); err != nil || accepted {
		t.Fatalf("denial accepted=%v err=%v", accepted, err)
	}
	if trusted, err := trust.IsWorkspaceTrusted(workspace); err != nil || trusted {
		t.Fatalf("denial persisted trust=%v err=%v", trusted, err)
	}
	cwd, accepted, err := workbenchWorkspace(workspace, strings.NewReader("y"), &out)
	if err != nil || !accepted {
		t.Fatalf("acceptance cwd=%q accepted=%v err=%v", cwd, accepted, err)
	}
	if trusted, err := trust.IsWorkspaceTrusted(cwd); err != nil || !trusted {
		t.Fatalf("acceptance did not persist trust=%v err=%v", trusted, err)
	}
	out.Reset()
	if _, accepted, err := workbenchWorkspace(workspace, strings.NewReader(""), &out); err != nil || !accepted || out.Len() != 0 {
		t.Fatalf("trusted path prompted: accepted=%v err=%v output=%q", accepted, err, out.String())
	}
}

func TestWorkbenchWorkspaceRejectsFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, accepted, err := workbenchWorkspace(path, strings.NewReader("y"), &bytes.Buffer{}); err == nil || accepted {
		t.Fatalf("file accepted=%v err=%v", accepted, err)
	}
}

func TestWorkbenchRefusesConfiguredHooks(t *testing.T) {
	workspace := t.TempDir()
	if err := checkWorkbenchHooks(workspace); err != nil {
		t.Fatal(err)
	}
	admin := filepath.Join(t.TempDir(), "admin_settings.json")
	if err := os.WriteFile(admin, []byte(`{"hooks":{"required":{"PreToolUse":[{"hooks":[{"command":"must-not-run"}]}]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTIGRAVITY_ADMIN_SETTINGS", admin)
	if err := checkWorkbenchHooks(workspace); err == nil || !strings.Contains(err.Error(), "hooks were not disabled") {
		t.Fatalf("required hooks silently omitted: %v", err)
	}
}
