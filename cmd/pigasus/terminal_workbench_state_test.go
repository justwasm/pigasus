package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/justwasm/pigasus/internal/ui/terminalapp"
)

func TestWorkbenchStateRoundTripAndWorkspaceIsolation(t *testing.T) {
	t.Setenv("OPENAGY_CONFIG_HOME", t.TempDir())
	workspace := t.TempDir()
	want := terminalapp.Snapshot{
		ActiveID: "agent-1",
		Tabs: []terminalapp.TabSnapshot{
			{ID: "agent-1", Kind: "agent", Title: "agent 1", ConversationID: "conversation-1"},
			{ID: "shell-1", Kind: "shell", Title: "shell", Cwd: workspace, Scrollback: []byte("hello\r\n")},
		},
	}
	if err := saveWorkbenchState(workspace, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadWorkbenchState(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ActiveID != want.ActiveID || len(got.Tabs) != len(want.Tabs) || got.Tabs[0].ConversationID != "conversation-1" || string(got.Tabs[1].Scrollback) != "hello\r\n" {
		t.Fatalf("restored state = %+v", got)
	}
	other, err := loadWorkbenchState(t.TempDir())
	if err != nil || other != nil {
		t.Fatalf("other workspace state = %+v, err=%v", other, err)
	}
	info, err := os.Stat(workbenchStatePath(workspace))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("state file permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestWorkbenchStateRejectsMalformedJSON(t *testing.T) {
	t.Setenv("OPENAGY_CONFIG_HOME", t.TempDir())
	workspace := t.TempDir()
	path := workbenchStatePath(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadWorkbenchState(workspace); err == nil {
		t.Fatal("malformed workbench state was accepted")
	}
}
