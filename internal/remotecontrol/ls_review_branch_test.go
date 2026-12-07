package remotecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/dynamicpb"
)

// TestLSReviewBranchIncludesCommittedAndLiveChanges exercises the exact branch-view contract.
func TestLSReviewBranchIncludesCommittedAndLiveChanges(t *testing.T) {
	d, repo := reviewFixture(t)
	reviewWrite(t, repo, "tracked.txt", "base\n")
	reviewWrite(t, repo, "old.txt", "rename\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "branch", "-M", "main")
	base := reviewGit(t, repo, "rev-parse", "HEAD")
	reviewGit(t, repo, "checkout", "-qb", "feature")
	reviewWrite(t, repo, "committed.txt", "feature\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "feature")
	reviewGit(t, repo, "mv", "old.txt", "renamed.txt")
	reviewWrite(t, repo, "tracked.txt", "changed\n")
	reviewWrite(t, repo, "untracked.txt", "new\n")
	reviewGit(t, repo, "config", "diff.renames", "false")
	response := d.lsReviewVCSState(context.Background(), "")
	state := response["state"].(map[string]any)
	if state["targetBranch"] != "main" || state["mergeBaseCommitId"] != base {
		t.Fatal(state)
	}
	changes := state["branchChanges"].([]map[string]any)
	if len(changes) != 4 {
		t.Fatalf("branch changes: %+v", changes)
	}
	foundRename := false
	for _, change := range changes {
		if change["operation"] == 4 {
			foundRename = true
			if change["originalUri"] != lsReviewURI(repo+"/old.txt") {
				t.Fatal(change)
			}
		}
	}
	if !foundRename {
		t.Fatal("rename was lost")
	}
	stats := state["branchStats"].(map[string]any)
	if stats["additions"] != 3 || stats["deletions"] != 1 {
		t.Fatal(stats)
	}
	codec, err := lsproto.Shared()
	if err != nil {
		t.Fatal(err)
	}
	md, _ := codec.OutputMessage("WatchVersionControlState")
	raw, _ := json.Marshal(response)
	if err := protojson.Unmarshal(raw, dynamicpb.NewMessage(md)); err != nil {
		t.Fatalf("branch wire: %v: %s", err, raw)
	}
}

// TestLSReviewBranchAbsentWithoutBase avoids inventing a comparison for unborn or base branches.
func TestLSReviewBranchAbsentWithoutBase(t *testing.T) {
	d, repo := reviewFixture(t)
	for _, committed := range []bool{false, true} {
		if committed {
			reviewWrite(t, repo, "file.txt", "base\n")
			reviewGit(t, repo, "add", ".")
			reviewGit(t, repo, "commit", "-qm", "base")
			reviewGit(t, repo, "branch", "-M", "main")
		}
		state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
		if _, ok := state["mergeBaseCommitId"]; ok {
			t.Fatal(state)
		}
	}
}

// TestLSReviewBranchPrefersBaseOverPublishedFeature keeps pushed work visible in Branch mode.
func TestLSReviewBranchPrefersBaseOverPublishedFeature(t *testing.T) {
	d, repo := reviewFixture(t)
	reviewWrite(t, repo, "base.txt", "base\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	reviewGit(t, repo, "branch", "-M", "main")
	base := reviewGit(t, repo, "rev-parse", "HEAD")
	reviewGit(t, repo, "checkout", "-qb", "feature")
	reviewWrite(t, repo, "feature.txt", "published feature\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "feature")
	remote := t.TempDir()
	reviewGit(t, remote, "init", "--bare", "-q")
	reviewGit(t, repo, "remote", "add", "origin", remote)
	reviewGit(t, repo, "push", "-qu", "origin", "feature")
	state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	if state["targetBranch"] != "main" || state["mergeBaseCommitId"] != base || len(state["branchChanges"].([]map[string]any)) != 1 {
		t.Fatal(state)
	}
}

// TestLSReviewGitCanceledContext preserves cancellation instead of returning empty Git diagnostics.
func TestLSReviewGitCanceledContext(t *testing.T) {
	_, repo := reviewFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := lsReviewGit(ctx, repo, "status"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Git: %v", err)
	}
}
