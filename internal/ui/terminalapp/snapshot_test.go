package terminalapp

import (
	"bytes"
	"testing"
)

func TestSnapshotRestoresShellTabOutputAndSelection(t *testing.T) {
	backend := newFakeBackend()
	model := NewModel(backend, Options{Cwd: t.TempDir()})
	info, err := model.RestoreShellTab(TabSnapshot{
		ID: "old-shell", Kind: "shell", Title: "work", Cwd: "/workspace",
		Scrollback: []byte("previous output\r\n$ "),
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := model.sessions[info.TerminalID].panel.Render(); !bytes.Contains([]byte(got), []byte("previous output")) {
		t.Fatalf("restored panel does not contain saved output: %q", got)
	}

	snapshot := model.Snapshot()
	if snapshot.ActiveID != info.TerminalID || len(snapshot.Tabs) != 1 {
		t.Fatalf("snapshot selection/tabs = %q/%d", snapshot.ActiveID, len(snapshot.Tabs))
	}
	got := snapshot.Tabs[0]
	if got.Kind != "shell" || got.Title != "work" || got.Cwd != "/workspace" || !bytes.Equal(got.Scrollback, []byte("previous output\r\n$ ")) {
		t.Fatalf("snapshot tab = %+v", got)
	}
	model.CloseAll()
	afterClose := model.Snapshot()
	if afterClose.ActiveID != snapshot.ActiveID || len(afterClose.Tabs) != len(snapshot.Tabs) || !bytes.Equal(afterClose.Tabs[0].Scrollback, snapshot.Tabs[0].Scrollback) {
		t.Fatalf("snapshot lost during teardown: %+v", afterClose)
	}
}
