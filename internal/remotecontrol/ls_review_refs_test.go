package remotecontrol

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// reviewError asserts that a rejected mutation did not masquerade as success.
func reviewError(t *testing.T, d *Dispatcher, method string, req map[string]any) {
	t.Helper()
	params, _ := json.Marshal(req)
	if _, err := d.DispatchDirect(context.Background(), method, string(params)); err == nil {
		t.Fatalf("%s unexpectedly succeeded", method)
	}
}

func TestLSReviewPushAndCheckout(t *testing.T) {
	d, repo := reviewFixture(t)
	uri := reviewWrite(t, repo, "tracked.txt", "base\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "branch", "-M", "main")
	first := reviewGit(t, repo, "rev-parse", "HEAD")
	state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	if state["hasPushRemote"] != false {
		t.Fatal(state)
	}
	reviewError(t, d, "GitPush", nil)
	remote := t.TempDir()
	reviewGit(t, remote, "init", "--bare", "-q")
	reviewGit(t, repo, "remote", "add", "origin", remote)
	reviewCall(t, d, "GitPush", nil)
	if got := reviewGit(t, remote, "rev-parse", "refs/heads/main"); got != first {
		t.Fatalf("remote=%s want=%s", got, first)
	}
	state = d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	if state["hasPushRemote"] != true || state["upstreamBranch"] != "origin/main" || state["commitsAhead"] != 0 {
		t.Fatal(state)
	}
	reviewWrite(t, repo, "tracked.txt", "second\n")
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	second := reviewCall(t, d, "GitCommit", map[string]any{"message": "second"})["commitId"].(string)
	state = d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	commits := state["commits"].([]map[string]any)
	if len(commits) != 2 || commits[0]["parentIds"].([]string)[0] != first || state["commitsAhead"] != 1 {
		t.Fatal(state)
	}
	reviewCall(t, d, "GitPush", nil)
	if got := reviewGit(t, remote, "rev-parse", "refs/heads/main"); got != second {
		t.Fatal(got)
	}
	reviewWrite(t, repo, "tracked.txt", "keep local edits\n")
	reviewError(t, d, "CheckoutCommit", map[string]any{"commitId": first})
	if data, _ := os.ReadFile(filepath.Join(repo, "tracked.txt")); string(data) != "keep local edits\n" {
		t.Fatalf("overwrote edits: %q", data)
	}
	reviewCall(t, d, "GitDiscard", map[string]any{"uris": []string{uri}, "unstagedOnly": true})
	reviewCall(t, d, "CheckoutCommit", map[string]any{"commitId": first})
	if got := reviewGit(t, repo, "rev-parse", "HEAD"); got != first {
		t.Fatal(got)
	}
	reviewError(t, d, "GitPush", nil) // Detached HEAD must not choose a branch to publish.
	reviewError(t, d, "CheckoutCommit", map[string]any{"commitId": "--help"})
	reviewCall(t, d, "CheckoutCommit", map[string]any{"commitId": "main"})
	if got := reviewGit(t, repo, "symbolic-ref", "--short", "HEAD"); got != "main" {
		t.Fatal(got)
	}
}

func TestLSReviewMergeCommitDetails(t *testing.T) {
	d, repo := reviewFixture(t)
	reviewWrite(t, repo, "base.txt", "base\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "branch", "-M", "main")
	reviewGit(t, repo, "checkout", "-qb", "feature")
	reviewWrite(t, repo, "feature.txt", "feature\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "feature")
	reviewGit(t, repo, "checkout", "main")
	reviewWrite(t, repo, "main.txt", "main\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "main")
	reviewGit(t, repo, "merge", "--no-ff", "-m", "merge", "feature")
	details := reviewCall(t, d, "GetCommitDetails", map[string]any{"commitId": "HEAD"})
	if len(details["parentCommitIds"].([]any)) != 2 || len(details["changedFiles"].([]any)) != 1 {
		t.Fatal(details)
	}
	file := details["changedFiles"].([]any)[0].(map[string]any)
	if file["uri"] != lsReviewURI(filepath.Join(repo, "feature.txt")) {
		t.Fatal(file)
	}
}

func TestLSReviewUnsupportedMutations(t *testing.T) {
	d, _ := reviewFixture(t)
	for _, method := range []string{"GenerateCommitMessage", "JjCommit", "RepoCommit", "JjSync", "RepoUpload"} {
		_, rpcErr, ok := d.routeLSVCS(method, nil)
		if !ok || rpcErr == nil || rpcErr.Status != 12 {
			t.Fatalf("%s must not fake success: %v", method, rpcErr)
		}
	}
}

func TestLSReviewRenameSelection(t *testing.T) {
	d, repo := reviewFixture(t)
	reviewWrite(t, repo, "old.txt", "old\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "mv", "old.txt", "new.txt")
	uri := lsReviewURI(filepath.Join(repo, "new.txt"))
	reviewCall(t, d, "GitUnstage", map[string]any{"uris": []string{uri}})
	if got := reviewGit(t, repo, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("rename still staged: %s", got)
	}
	reviewGit(t, repo, "add", "-A")
	reviewCall(t, d, "GitDiscard", map[string]any{"uris": []string{uri}})
	if got := reviewGit(t, repo, "status", "--porcelain"); got != "" {
		t.Fatalf("partial rename discard: %s", got)
	}
	if data, err := os.ReadFile(filepath.Join(repo, "old.txt")); err != nil || string(data) != "old\n" {
		t.Fatalf("old file: %q %v", data, err)
	}
}

func TestLSReviewConflictState(t *testing.T) {
	d, repo := reviewFixture(t)
	reviewWrite(t, repo, "file.txt", "base\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "branch", "-M", "main")
	reviewGit(t, repo, "checkout", "-qb", "feature")
	reviewWrite(t, repo, "file.txt", "feature\n")
	reviewGit(t, repo, "commit", "-qam", "feature")
	reviewGit(t, repo, "checkout", "main")
	reviewWrite(t, repo, "file.txt", "main\n")
	reviewGit(t, repo, "commit", "-qam", "main")
	if _, err := lsReviewGit(context.Background(), repo, "merge", "feature"); err == nil {
		t.Fatal("expected a real merge conflict")
	}
	state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	conflict := state["conflictState"].(map[string]any)
	if conflict["inConflict"] != true || conflict["operation"] != 1 || len(conflict["conflicts"].([]map[string]any)) != 1 {
		t.Fatal(conflict)
	}
	if staged := state["stagedChanges"].([]map[string]any); len(staged) != 0 {
		t.Fatalf("unmerged index exposed as staged changes: %v", staged)
	}
	working := state["workingDirectoryChanges"].([]map[string]any)
	if len(working) != 1 || working[0]["uri"] != lsReviewURI(filepath.Join(repo, "file.txt")) {
		t.Fatalf("conflict missing from working changes: %v", working)
	}
}

func TestLSReviewDiscardRecreatedStagedDeletion(t *testing.T) {
	d, repo := reviewFixture(t)
	uri := reviewWrite(t, repo, "deleted.txt", "committed\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "rm", "deleted.txt")
	reviewWrite(t, repo, "deleted.txt", "untracked recreation\n")
	reviewCall(t, d, "GitDiscard", map[string]any{"uris": []string{uri}, "unstagedOnly": true})
	if _, err := os.Lstat(filepath.Join(repo, "deleted.txt")); !os.IsNotExist(err) {
		t.Fatalf("recreated worktree file still exists: %v", err)
	}
	if got := reviewGit(t, repo, "diff", "--cached", "--name-status"); got != "D\tdeleted.txt" {
		t.Fatalf("unstaged discard changed staged deletion: %q", got)
	}
}

func TestLSReviewCheckoutRevisionAndModes(t *testing.T) {
	d, repo := reviewFixture(t)
	reviewWrite(t, repo, "file.txt", "first\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "first")
	reviewGit(t, repo, "branch", "-M", "main")
	first := reviewGit(t, repo, "rev-parse", "HEAD")
	reviewWrite(t, repo, "file.txt", "second\n")
	reviewGit(t, repo, "commit", "-qam", "second")
	second := reviewGit(t, repo, "rev-parse", "HEAD")
	reviewError(t, d, "CheckoutCommit", map[string]any{"commitId": first, "mode": 2})
	if got := reviewGit(t, repo, "rev-parse", "HEAD"); got != second {
		t.Fatalf("unsupported mode changed HEAD: %s", got)
	}
	reviewCall(t, d, "CheckoutCommit", map[string]any{"commitId": "HEAD~1", "mode": "CHECKOUT_MODE_EDIT_IN_PLACE"})
	if got := reviewGit(t, repo, "rev-parse", "HEAD"); got != first {
		t.Fatalf("revision checkout: %s", got)
	}
	if _, err := lsReviewGit(context.Background(), repo, "symbolic-ref", "HEAD"); err == nil {
		t.Fatal("revision checkout should detach HEAD")
	}
	reviewCall(t, d, "CheckoutCommit", map[string]any{"commitId": "main", "mode": 1})
	if got := reviewGit(t, repo, "symbolic-ref", "--short", "HEAD"); got != "main" {
		t.Fatalf("local branch checkout: %s", got)
	}
	if got := reviewGit(t, repo, "rev-parse", "HEAD"); got != second {
		t.Fatalf("branch checkout: %s", got)
	}
}

func TestLSReviewRenameIgnoresUserDetectionConfig(t *testing.T) {
	d, repo := reviewFixture(t)
	oldURI := reviewWrite(t, repo, "old.txt", "same content\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "config", "status.renames", "false")
	reviewGit(t, repo, "config", "diff.renames", "false")
	reviewGit(t, repo, "mv", "old.txt", "new.txt")
	newURI := lsReviewURI(filepath.Join(repo, "new.txt"))
	state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	changes := state["stagedChanges"].([]map[string]any)
	if len(changes) != 1 || changes[0]["originalUri"] != oldURI || changes[0]["uri"] != newURI {
		t.Fatalf("rename detection followed user configuration: %v", changes)
	}
	if got := reviewContent(t, d, oldURI, "", true); got != "same content\n" {
		t.Fatal(got)
	}
	reviewCall(t, d, "GitUnstage", map[string]any{"uris": []string{newURI}})
	if got := reviewGit(t, repo, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("unstage left half a rename: %q", got)
	}
}
