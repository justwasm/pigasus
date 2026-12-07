package remotecontrol

import (
	"context"
	"strings"
)

// lsReviewDiffChanges adapts Git's name-status records to the shared change parser.
func lsReviewDiffChanges(repo string, out []byte) []map[string]any {
	changes := []map[string]any{}
	records := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(records); i++ {
		code := records[i]
		if code == "" {
			continue
		}
		i++
		path, original := records[i], ""
		if (code[0] == 'R' || code[0] == 'C') && i+1 < len(records) {
			original = path
			i++
			path = records[i]
		}
		status := string([]byte{code[0], ' ', ' '}) + path + "\x00"
		if original != "" {
			status += original + "\x00"
		}
		parsed, _ := lsReviewChanges(repo, []byte(status))
		changes = append(changes, parsed...)
	}
	return changes
}

// lsReviewBranchTarget selects an existing local base without contacting remotes.
func lsReviewBranchTarget(ctx context.Context, repo string, state map[string]any) (string, string) {
	current, _ := state["currentRef"].(string)
	candidates := []string{}
	if out, err := lsReviewGit(ctx, repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		candidates = append(candidates, strings.TrimSpace(string(out)))
	}
	candidates = append(candidates, "main", "master")
	if upstream, _ := state["upstreamBranch"].(string); upstream != "" {
		candidates = append(candidates, upstream)
	}
	for _, candidate := range candidates {
		if candidate == current {
			continue
		}
		if id, err := lsReviewCommitID(ctx, repo, candidate); err == nil {
			return candidate, id
		}
	}
	return "", ""
}

// lsReviewBranchState compares the branch point with the live worktree, as the UI does.
func lsReviewBranchState(ctx context.Context, repo string, state map[string]any, working []map[string]any) {
	target, id := lsReviewBranchTarget(ctx, repo, state)
	if id == "" {
		return
	}
	out, err := lsReviewGit(ctx, repo, "merge-base", "HEAD", id)
	if err != nil {
		return
	}
	base := strings.TrimSpace(string(out))
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "-z", "--find-renames"}
	out, err = lsReviewGit(ctx, repo, append(args, "--name-status", base, "--")...)
	if err != nil {
		return
	}
	changes := lsReviewDiffChanges(repo, out)
	seen := map[string]bool{}
	for _, change := range changes {
		seen[change["uri"].(string)] = true
	}
	for _, change := range working {
		uri := change["uri"].(string)
		if change["operation"] == 1 && !seen[uri] {
			changes = append(changes, map[string]any{"uri": uri, "operation": 1})
			seen[uri] = true
		}
	}
	out, err = lsReviewGit(ctx, repo, append(args, "--numstat", base, "--")...)
	if err != nil {
		return
	}
	state["targetBranch"] = target
	state["mergeBaseCommitId"] = base
	state["branchChanges"] = changes
	state["branchStats"] = lsReviewApplyStats(repo, changes, out, true)
}
