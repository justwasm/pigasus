package conversations

// clean_backup_test.go — 1.5.20's first release note, second half:
// "`agy conversations clean` removes backups alongside deleted conversations."
//
// 【一手】 agy 1.5.20: with `conversations_precompact/<id>.db` beside a
// matching conversation, `clean --yes --min-size 1KB` leaves the backup
// directory EMPTY. The reference says nothing about it in the plan or in the
// summary — the only evidence is the directory afterwards, which is why the
// clone deletes them quietly and why this test asserts the directory rather
// than any output.

import (
	"os"
	"path/filepath"
	"testing"
)

const cleanBackupTestID = "aaaabbbb-0000-4000-8000-000000000001"

// cleanBackupStore lays out a store with one conversation and its backup.
func cleanBackupStore(t *testing.T) (root, backupFile string) {
	t.Helper()
	root = t.TempDir()
	t.Setenv("OPENAGY_DATA_DIR", "")
	t.Setenv("ANTIGRAVITY_DATA_DIR", "")
	t.Setenv("ANTIGRAVITY_HOME", root)

	live := filepath.Join(root, "conversations")
	backups := BackupDir(root)
	for _, d := range []string{live, backups} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(live, cleanBackupTestID+".db"), []byte("live"), 0o644); err != nil {
		t.Fatal(err)
	}
	backupFile = filepath.Join(backups, cleanBackupTestID+".db")
	if err := os.WriteFile(backupFile, []byte("backup"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, backupFile
}

// TestCleanRemovesBackups pins that a cleaned conversation's backup goes too.
func TestCleanRemovesBackups(t *testing.T) {
	_, backupFile := cleanBackupStore(t)

	removeBackupTree(Info{ID: cleanBackupTestID})

	if _, err := os.Stat(backupFile); !os.IsNotExist(err) {
		t.Errorf("the backup survived clean; stat err = %v", err)
	}
}

// TestCleanRemovesSubagentBackups pins that the backup of a subagent beneath a
// cleaned parent goes with it: `clean` deletes whole subtrees, so their
// backups cannot be left orphaned behind.
func TestCleanRemovesSubagentBackups(t *testing.T) {
	root, _ := cleanBackupStore(t)
	const subID = "aaaabbbb-0000-4000-8000-000000000002"
	subBackup := filepath.Join(BackupDir(root), subID+".db")
	if err := os.WriteFile(subBackup, []byte("sub backup"), 0o644); err != nil {
		t.Fatal(err)
	}

	parent := Info{
		ID:        cleanBackupTestID,
		Subagents: []Info{{ID: subID, Role: RoleSubagent}},
	}
	removeBackupTree(parent)

	if _, err := os.Stat(subBackup); !os.IsNotExist(err) {
		t.Errorf("the subagent's backup survived clean; stat err = %v", err)
	}
}

// TestCleanToleratesAMissingBackup pins that a conversation with no backup is
// not an error: most conversations were never compacted.
func TestCleanToleratesAMissingBackup(t *testing.T) {
	root, backupFile := cleanBackupStore(t)
	if err := os.Remove(backupFile); err != nil {
		t.Fatal(err)
	}
	// The backup dir now exists but is empty; removing must be a no-op.
	removeBackupTree(Info{ID: cleanBackupTestID})
	if _, err := os.Stat(BackupDir(root)); err != nil {
		t.Errorf("the backup directory should still exist: %v", err)
	}
}
