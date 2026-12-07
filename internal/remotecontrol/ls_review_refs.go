package remotecontrol

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/justwasm/pigasus/internal/remotecontrol/rpc"
)

// lsReviewUnsupported reports missing capabilities instead of acknowledging work never done.
func lsReviewUnsupported(method string) *rpc.ErrorBody {
	return &rpc.ErrorBody{Code: -32601, Status: 12, Message: method + " is not supported by the local Review backend"}
}

// lsReviewConfig reads optional Git settings without inventing defaults.
func lsReviewConfig(ctx context.Context, repo, key string) string {
	out, err := lsReviewGit(ctx, repo, "config", "--get", key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// lsReviewPushRemote selects only a configured remote for the current branch.
func lsReviewPushRemote(ctx context.Context, repo, branch string) string {
	out, err := lsReviewGit(ctx, repo, "remote")
	if err != nil {
		return ""
	}
	remotes := strings.Fields(string(out))
	for _, candidate := range []string{
		lsReviewConfig(ctx, repo, "branch."+branch+".pushRemote"),
		lsReviewConfig(ctx, repo, "remote.pushDefault"),
		lsReviewConfig(ctx, repo, "branch."+branch+".remote"), "origin",
	} {
		for _, remote := range remotes {
			if candidate == remote {
				return remote
			}
		}
	}
	if len(remotes) == 1 {
		return remotes[0]
	}
	return ""
}

// lsReviewRemoteState exposes real push availability and locally known tracking counts.
func lsReviewRemoteState(ctx context.Context, repo string, state map[string]any) {
	branch, _ := state["currentRef"].(string)
	state["hasPushRemote"] = branch != "" && lsReviewPushRemote(ctx, repo, branch) != ""
	out, err := lsReviewGit(ctx, repo, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	if err != nil {
		return
	}
	state["upstreamBranch"] = strings.TrimSpace(string(out))
	if out, err := lsReviewGit(ctx, repo, "rev-list", "--left-right", "--count", "HEAD...@{upstream}"); err == nil {
		counts := strings.Fields(string(out))
		if len(counts) == 2 {
			state["commitsAhead"], _ = strconv.Atoi(counts[0])
			state["commitsBehind"], _ = strconv.Atoi(counts[1])
		}
	}
}

// lsReviewHistory loads a bounded local history with real parent links.
func lsReviewHistory(ctx context.Context, repo string) []map[string]any {
	commits := []map[string]any{}
	out, err := lsReviewGit(ctx, repo, "log", "-50", "--format=%H%x00%P%x00%an%x00%ae%x00%at%x00%s%x00%b%x00")
	if err != nil {
		return commits
	}
	parts := strings.Split(string(out), "\x00")
	for i := 0; i+6 < len(parts); i += 7 {
		stamp, _ := strconv.ParseInt(parts[i+4], 10, 64)
		commits = append(commits, map[string]any{
			"id": strings.TrimSpace(parts[i]), "parentIds": strings.Fields(parts[i+1]),
			"timestampMs": strconv.FormatInt(stamp*1000, 10),
			"author":      map[string]any{"name": parts[i+2], "email": parts[i+3]},
			"message":     map[string]any{"subject": parts[i+5], "description": strings.TrimSpace(parts[i+6])},
		})
	}
	return commits
}

// lsReviewPush pushes only the current branch, without force or interactive credential prompts.
func lsReviewPush(ctx context.Context, repo string) (any, *rpc.ErrorBody, bool) {
	out, err := lsReviewGit(ctx, repo, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return nil, rpc.InvalidParams("push requires a local branch"), true
	}
	branch := strings.TrimSpace(string(out))
	remote := lsReviewPushRemote(ctx, repo, branch)
	if remote == "" {
		return nil, rpc.InvalidParams("no push remote is configured"), true
	}
	destination := "refs/heads/" + branch
	if lsReviewConfig(ctx, repo, "branch."+branch+".remote") == remote {
		if merge := lsReviewConfig(ctx, repo, "branch."+branch+".merge"); strings.HasPrefix(merge, "refs/heads/") {
			destination = merge
		}
	}
	if _, err := lsReviewGit(ctx, repo, "push", "--set-upstream", "--", remote, "HEAD:"+destination); err != nil {
		return nil, rpc.InternalError(err.Error()), true
	}
	return map[string]any{"pushMode": "push"}, nil, true
}

// lsReviewCheckout uses a normal non-forced checkout so local edits cannot be overwritten.
func lsReviewCheckout(ctx context.Context, repo string, req lsReviewRequest) (any, *rpc.ErrorBody, bool) {
	mode := strings.Trim(string(req.Mode), `"`)
	if mode != "" && mode != "0" && mode != "1" && mode != "CHECKOUT_MODE_UNSPECIFIED" && mode != "CHECKOUT_MODE_EDIT_IN_PLACE" {
		return nil, rpc.InvalidParams(fmt.Sprintf("unsupported checkout mode %q", mode)), true
	}
	commit, err := lsReviewCommitID(ctx, repo, req.CommitID)
	if err != nil {
		return nil, rpc.InvalidParams(err.Error()), true
	}
	// Only an exact local branch name should attach HEAD. Other revision
	// expressions (including @{-1}) must use the commit we already resolved,
	// rather than letting checkout interpret them as a different operation.
	args := []string{"checkout", "--no-guess"}
	if _, err := lsReviewGit(ctx, repo, "show-ref", "--verify", "--quiet", "refs/heads/"+req.CommitID); err == nil {
		args = append(args, req.CommitID)
	} else {
		args = append(args, "--detach", commit)
	}
	if _, err := lsReviewGit(ctx, repo, append(args, "--")...); err != nil {
		return nil, rpc.InternalError(err.Error()), true
	}
	return map[string]any{}, nil, true
}

// lsReviewConflicts exposes unmerged index paths so actions cannot hide a merge conflict.
func lsReviewConflicts(ctx context.Context, repo string) map[string]any {
	files := []map[string]any{}
	out, err := lsReviewGit(ctx, repo, "diff", "--name-only", "--diff-filter=U", "-z")
	if err == nil {
		for _, path := range strings.Split(string(out), "\x00") {
			if path != "" {
				files = append(files, map[string]any{"uri": lsReviewURI(filepath.Join(repo, path))})
			}
		}
	}
	operation := 0
	if len(files) > 0 {
		if dir, err := lsReviewGit(ctx, repo, "rev-parse", "--absolute-git-dir"); err == nil {
			for _, marker := range []struct {
				path      string
				operation int
			}{{"rebase-merge", 2}, {"rebase-apply", 2}, {"CHERRY_PICK_HEAD", 3}, {"MERGE_HEAD", 1}} {
				if _, err := os.Stat(filepath.Join(strings.TrimSpace(string(dir)), marker.path)); err == nil {
					operation = marker.operation
					break
				}
			}
		}
	}
	return map[string]any{"inConflict": len(files) > 0, "conflicts": files, "operation": operation}
}

// lsReviewRenamePaths keeps both halves of a staged rename in one selected operation.
func lsReviewRenamePaths(ctx context.Context, repo string, paths []string) []string {
	out, err := lsReviewGit(ctx, repo, "status", "--porcelain=v1", "-z", "--find-renames", "--untracked-files=no")
	if err != nil {
		return paths
	}
	staged, _ := lsReviewChanges(repo, out)
	selected := map[string]bool{}
	for _, path := range paths {
		selected[path] = true
	}
	for _, change := range staged {
		original, ok := change["originalUri"].(string)
		if !ok || change["operation"] != 4 {
			continue
		}
		before, err := lsReviewRelative(repo, original)
		if err != nil {
			continue
		}
		after, err := lsReviewRelative(repo, change["uri"].(string))
		if err != nil || (!selected[before] && !selected[after]) {
			continue
		}
		for _, path := range []string{before, after} {
			if !selected[path] {
				selected[path] = true
				paths = append(paths, path)
			}
		}
	}
	return paths
}

// lsReviewCommitDiffArgs compares merges to their first parent, and root commits to an empty tree.
func lsReviewCommitDiffArgs(ctx context.Context, repo, commit, format string) []string {
	args := []string{"diff-tree", "--root", "--no-commit-id", "-r", "--no-ext-diff", "--no-textconv", "-z", "--find-renames", format}
	if out, err := lsReviewGit(ctx, repo, "rev-list", "--parents", "-n", "1", commit); err == nil {
		if fields := strings.Fields(string(out)); len(fields) > 1 {
			args = append(args, fields[1])
		}
	}
	return append(args, commit)
}
