package remotecontrol

// Review uses the reference bundle's VCS strategy and proto-JSON contract.
// Keep Git behind argv (never a shell), and resolve every file against the
// workspace repository before any operation can change the index or worktree.
import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/remotecontrol/rpc"
	"github.com/justwasm/pigasus/procgroup"
)

type lsReviewRequest struct {
	WorkspaceURI string          `json:"workspaceUri"`
	URI          string          `json:"uri"`
	URIs         []string        `json:"uris"`
	CommitID     string          `json:"commitId"`
	Message      string          `json:"message"`
	Staged       bool            `json:"staged"`
	Amend        bool            `json:"amend"`
	UnstagedOnly bool            `json:"unstagedOnly"`
	Mode         json.RawMessage `json:"mode"`
}

func lsReviewGit(ctx context.Context, repo string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	argv := append([]string{"-C", repo, "--no-optional-locks", "-c", "core.quotepath=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", argv...)
	procgroup.Set(cmd)
	cmd.Cancel = func() error { return procgroup.Kill(cmd) }
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("git %s: %w", args[0], ctx.Err())
		}
		return nil, fmt.Errorf("git %s: %s: %w", args[0], strings.TrimSpace(stderr.String()), err)
	}
	return out, nil
}

func lsReviewPath(raw string) (string, error) {
	if strings.HasPrefix(raw, "file:") {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.Path == "" {
			return "", fmt.Errorf("invalid local file URI")
		}
		raw = u.Path
	}
	if raw == "" || strings.IndexByte(raw, 0) >= 0 || !filepath.IsAbs(raw) {
		return "", fmt.Errorf("an absolute local path is required")
	}
	return filepath.Clean(raw), nil
}

func lsReviewWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (d *Dispatcher) lsReviewRepo(ctx context.Context, requested string) (string, error) {
	base, err := lsReviewPath(d.effectiveWorkspace())
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	path := base
	if requested != "" {
		path, err = lsReviewPath(requested)
		if err != nil {
			return "", err
		}
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		if !lsReviewWithin(base, path) {
			return "", fmt.Errorf("workspace is outside the active workspace")
		}
	}
	out, err := lsReviewGit(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	repo := strings.TrimSpace(string(out))
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}
	if !lsReviewWithin(base, repo) {
		return "", fmt.Errorf("repository root is outside the active workspace")
	}
	return repo, nil
}

func lsReviewURI(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

func lsReviewRelative(repo, uri string) (string, error) {
	path, err := lsReviewPath(uri)
	if err != nil {
		return "", err
	}
	// Resolve parent directories, not the final symlink: Git operates on the
	// link itself, but a symlinked directory must not escape the workspace.
	parent := filepath.Dir(path)
	for {
		real, resolveErr := filepath.EvalSymlinks(parent)
		if resolveErr == nil {
			if !lsReviewWithin(repo, real) {
				return "", fmt.Errorf("file parent is outside the workspace repository")
			}
			suffix, err := filepath.Rel(parent, path)
			if err != nil {
				return "", err
			}
			path = filepath.Join(real, suffix)
			break
		}
		if !os.IsNotExist(resolveErr) || parent == filepath.Dir(parent) {
			return "", fmt.Errorf("cannot resolve file parent: %w", resolveErr)
		}
		parent = filepath.Dir(parent)
	}
	if !lsReviewWithin(repo, path) || path == repo {
		return "", fmt.Errorf("file is outside the workspace repository")
	}
	if info, err := os.Lstat(path); err == nil && info.IsDir() {
		return "", fmt.Errorf("a file URI is required, not a directory")
	}
	rel, err := filepath.Rel(repo, path)
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.EqualFold(part, ".git") {
			return "", fmt.Errorf("Git administrative files cannot be changed through Review")
		}
	}
	return filepath.ToSlash(rel), err
}

// lsReviewChanges parses -z output; filenames may contain spaces, tabs, newlines
// and Git pathspec metacharacters. Rename source names occupy a separate record.
func lsReviewChanges(repo string, status []byte) ([]map[string]any, []map[string]any) {
	staged, working := []map[string]any{}, []map[string]any{}
	records := strings.Split(string(status), "\x00")
	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) < 4 || record[:2] == "!!" {
			continue
		}
		x, y, path := record[0], record[1], record[3:]
		// Unmerged XY pairs describe index stages, not ordinary staged and
		// unstaged edits. Keep the path in the working list so the bundle can
		// intersect it with conflictState.conflicts and display the conflict.
		unmerged := strings.Contains(" DD AU UD UA DU AA UU ", " "+record[:2]+" ")
		if unmerged {
			x, y = ' ', 'M'
			if record[:2] == "DD" {
				y = 'D'
			}
		}
		original := ""
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			if i+1 < len(records) {
				i++
				original = records[i]
			}
		}
		entry := func(code byte) map[string]any {
			op := 2
			switch code {
			case 'A', '?':
				op = 1
			case 'D':
				op = 3
			case 'R':
				op = 4
			case 'C':
				op = 5
			}
			m := map[string]any{"uri": lsReviewURI(filepath.Join(repo, path)), "operation": op}
			if original != "" && (code == 'R' || code == 'C') {
				m["originalUri"] = lsReviewURI(filepath.Join(repo, original))
			}
			return m
		}
		if x != ' ' && x != '?' {
			staged = append(staged, entry(x))
		}
		if y != ' ' {
			working = append(working, entry(y))
		}
	}
	return staged, working
}

// lsReviewIndexHashes gives staged diffs stable, content-addressed cache keys.
func lsReviewIndexHashes(ctx context.Context, repo string, changes []map[string]any) {
	out, err := lsReviewGit(ctx, repo, "ls-files", "--stage", "-z")
	if err != nil {
		return
	}
	hashes := map[string]string{}
	for _, row := range strings.Split(string(out), "\x00") {
		header, path, ok := strings.Cut(row, "\t")
		fields := strings.Fields(header)
		if ok && len(fields) == 3 && fields[2] == "0" {
			hashes[lsReviewURI(filepath.Join(repo, path))] = fields[1]
		}
	}
	for _, change := range changes {
		uri := change["uri"].(string)
		hash := hashes[uri]
		if hash == "" {
			hash = fmt.Sprintf("deleted-%x", sha256.Sum256([]byte(uri)))
		}
		change["contentHash"] = hash
	}
}

func lsReviewStats(ctx context.Context, repo string, cached bool, changes []map[string]any, revision ...string) map[string]any {
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z", "--find-renames"}
	if len(revision) > 0 {
		args = lsReviewCommitDiffArgs(ctx, repo, revision[0], "--numstat")
	} else if cached {
		args = append(args, "--cached")
	}
	out, _ := lsReviewGit(ctx, repo, args...)
	return lsReviewApplyStats(repo, changes, out, len(revision) == 0 && !cached)
}

// lsReviewApplyStats joins Git's NUL-delimited numstat output to changed files.
func lsReviewApplyStats(repo string, changes []map[string]any, out []byte, includeUntracked bool) map[string]any {
	stats := map[string][2]int{}
	rows := strings.Split(string(out), "\x00")
	for i := 0; i < len(rows); i++ {
		parts := strings.SplitN(rows[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(rows) {
			i += 2 // -z rename records contain separate source and destination.
			path = rows[i]
		}
		add, _ := strconv.Atoi(parts[0])
		del, _ := strconv.Atoi(parts[1])
		stats[lsReviewURI(filepath.Join(repo, path))] = [2]int{add, del}
	}
	additions, deletions := 0, 0
	for _, change := range changes {
		uri := change["uri"].(string)
		pair, tracked := stats[uri]
		if includeUntracked && !tracked && change["operation"] == 1 {
			if path, err := lsReviewRelative(repo, uri); err == nil {
				path = filepath.Join(repo, path)
				if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() <= 8<<20 {
					if data, err := os.ReadFile(path); err == nil && !strings.ContainsRune(string(data), 0) {
						pair[0] = strings.Count(string(data), "\n")
						if len(data) > 0 && data[len(data)-1] != '\n' {
							pair[0]++
						}
					}
				}
			}
		}
		change["stats"] = map[string]any{"additions": pair[0], "deletions": pair[1]}
		additions += pair[0]
		deletions += pair[1]
	}
	return map[string]any{"additions": additions, "deletions": deletions}
}

func (d *Dispatcher) lsReviewVCSState(ctx context.Context, workspace string) map[string]any {
	repo, err := d.lsReviewRepo(ctx, workspace)
	if err != nil {
		return map[string]any{"state": map[string]any{"vcsType": 0}}
	}
	out, err := lsReviewGit(ctx, repo, "status", "--porcelain=v1", "-z", "--find-renames", "--untracked-files=all")
	if err != nil {
		return map[string]any{"state": map[string]any{"vcsType": 0}}
	}
	staged, working := lsReviewChanges(repo, out)
	lsReviewIndexHashes(ctx, repo, staged)
	state := map[string]any{
		"vcsType": 4, "repoPath": repo,
		"stagedChanges": staged, "workingDirectoryChanges": working,
		"stagedStats":           lsReviewStats(ctx, repo, true, staged),
		"workingDirectoryStats": lsReviewStats(ctx, repo, false, working),
		"conflictState":         lsReviewConflicts(ctx, repo),
	}
	if branch, err := lsReviewGit(ctx, repo, "symbolic-ref", "--short", "HEAD"); err == nil {
		state["currentRef"] = strings.TrimSpace(string(branch))
	}
	lsReviewRemoteState(ctx, repo, state)
	lsReviewBranchState(ctx, repo, state, working)
	if head, err := lsReviewGit(ctx, repo, "rev-parse", "--verify", "HEAD"); err == nil {
		id := strings.TrimSpace(string(head))
		state["activeCommitId"] = id
		state["commits"] = lsReviewHistory(ctx, repo)
	}
	return map[string]any{"state": state}
}

func (d *Dispatcher) streamReviewVersionControlState(ctx context.Context, payload string, emit func(json.RawMessage) error) (bool, error) {
	var req lsReviewRequest
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return true, fmt.Errorf("invalid VCS request: %w", err)
		}
	}
	var previous string
	for {
		if ctx.Err() != nil {
			return true, nil
		}
		frame, err := marshalAnswer("WatchVersionControlState", d.lsReviewVCSState(ctx, req.WorkspaceURI))
		if err != nil {
			return true, err
		}
		if string(frame) != previous {
			if err := emit(frame); err != nil {
				return true, err
			}
			previous = string(frame)
		}
		if !lsSleep(ctx, lsStreamPoll) {
			return true, nil
		}
	}
}

// lsReviewCommitID resolves only commit objects, never command options or paths.
func lsReviewCommitID(ctx context.Context, repo, id string) (string, error) {
	if id == "" || strings.HasPrefix(id, "-") || strings.ContainsAny(id, ":\x00\r\n") {
		return "", fmt.Errorf("commit id is required")
	}
	out, err := lsReviewGit(ctx, repo, "rev-parse", "--verify", "--end-of-options", id+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("unknown commit id")
	}
	return strings.TrimSpace(string(out)), nil
}

func (d *Dispatcher) handleLSReviewVCS(method string, params json.RawMessage) (any, *rpc.ErrorBody, bool) {
	var req lsReviewRequest
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, rpc.InvalidParams(err.Error()), true
		}
	}
	ctx := context.Background()
	repo, err := d.lsReviewRepo(ctx, req.WorkspaceURI)
	if err != nil {
		return nil, rpc.InvalidParams(err.Error()), true
	}
	paths := make([]string, 0, len(req.URIs))
	for _, uri := range req.URIs {
		path, err := lsReviewRelative(repo, uri)
		if err != nil {
			return nil, rpc.InvalidParams(err.Error()), true
		}
		// A deleted directory can still match every indexed descendant even
		// with literal pathspecs. Whole-file actions must never recurse through
		// a missing directory supplied as a file URI.
		if out, err := lsReviewGit(ctx, repo, "--literal-pathspecs", "ls-files", "-z", "--", path); err != nil {
			return nil, rpc.InternalError(err.Error()), true
		} else {
			for _, indexed := range strings.Split(string(out), "\x00") {
				if indexed != "" && indexed != path {
					return nil, rpc.InvalidParams("a file URI is required, not a directory"), true
				}
			}
		}
		if kind, err := lsReviewGit(ctx, repo, "cat-file", "-t", "HEAD:"+path); err == nil && strings.TrimSpace(string(kind)) == "tree" {
			return nil, rpc.InvalidParams("a file URI is required, not a directory"), true
		}
		// --literal-pathspecs prevents names such as :(glob)** from widening
		// an operation beyond the files the user selected.
		paths = append(paths, path)
	}
	if len(paths) > 0 && (strings.EqualFold(method, "gitunstage") || (!req.UnstagedOnly && (strings.EqualFold(method, "gitdiscard") || strings.EqualFold(method, "discardfilechanges")))) {
		paths = lsReviewRenamePaths(ctx, repo, paths)
	}
	run := func(args ...string) (any, *rpc.ErrorBody, bool) {
		if _, err := lsReviewGit(ctx, repo, append([]string{"--literal-pathspecs"}, args...)...); err != nil {
			return nil, rpc.InternalError(err.Error()), true
		}
		return map[string]any{}, nil, true
	}
	switch strings.ToLower(method) {
	case "gitpush":
		return lsReviewPush(ctx, repo)
	case "checkoutcommit":
		return lsReviewCheckout(ctx, repo, req)
	case "gitstage", "gitunstage", "gitdiscard", "discardfilechanges":
		if len(paths) == 0 {
			return nil, rpc.InvalidParams("at least one file URI is required"), true
		}
		switch strings.ToLower(method) {
		case "gitstage":
			return run(append([]string{"add", "--"}, paths...)...)
		case "gitunstage":
			if _, err := lsReviewGit(ctx, repo, "rev-parse", "--verify", "HEAD"); err != nil {
				return run(append([]string{"rm", "--cached", "-f", "--ignore-unmatch", "--"}, paths...)...)
			}
			return run(append([]string{"restore", "--staged", "--"}, paths...)...)
		default:
			// Restore tracked files and remove only selected untracked files.
			// Classify first, so an invalid tracked restore cannot be hidden by clean.
			tracked, untracked, added := []string{}, []string{}, []string{}
			for _, path := range paths {
				_, indexErr := lsReviewGit(ctx, repo, "--literal-pathspecs", "ls-files", "--error-unmatch", "--", path)
				_, headErr := lsReviewGit(ctx, repo, "cat-file", "-e", "HEAD:"+path)
				switch {
				case req.UnstagedOnly && indexErr != nil:
					// A staged deletion may have an untracked recreation.
					// Discard only that file, preserving the index deletion.
					untracked = append(untracked, path)
				case headErr == nil:
					tracked = append(tracked, path)
				case indexErr == nil && req.UnstagedOnly:
					tracked = append(tracked, path)
				case indexErr == nil:
					added = append(added, path)
				default:
					untracked = append(untracked, path)
				}
			}
			if len(tracked) > 0 {
				args := []string{"restore", "--worktree"}
				if !req.UnstagedOnly {
					args = append(args, "--source=HEAD", "--staged")
				}
				if _, e, _ := run(append(append(args, "--"), tracked...)...); e != nil {
					return nil, e, true
				}
			}
			if len(added) > 0 {
				if _, e, _ := run(append([]string{"rm", "-f", "--"}, added...)...); e != nil {
					return nil, e, true
				}
			}
			if len(untracked) > 0 {
				return run(append([]string{"clean", "-f", "--"}, untracked...)...)
			}
			return map[string]any{}, nil, true
		}
	case "gitcommit":
		if strings.TrimSpace(req.Message) == "" && !req.Amend {
			return nil, rpc.InvalidParams("commit message is required"), true
		}
		args := []string{"commit"}
		if req.Amend {
			args = append(args, "--amend")
		}
		if strings.TrimSpace(req.Message) == "" {
			args = append(args, "--no-edit")
		} else {
			args = append(args, "-m", req.Message)
		}
		if _, e, _ := run(args...); e != nil {
			return nil, e, true
		}
		head, err := lsReviewGit(ctx, repo, "rev-parse", "HEAD")
		if err != nil {
			return nil, rpc.InternalError(err.Error()), true
		}
		return map[string]any{"commitId": strings.TrimSpace(string(head))}, nil, true
	case "getcommitdetails":
		commit, err := lsReviewCommitID(ctx, repo, req.CommitID)
		if err != nil {
			return nil, rpc.InvalidParams(err.Error()), true
		}
		out, err := lsReviewGit(ctx, repo, lsReviewCommitDiffArgs(ctx, repo, commit, "--name-status")...)
		if err != nil {
			return nil, rpc.InternalError(err.Error()), true
		}
		changes := lsReviewDiffChanges(repo, out)
		parents := []string{}
		if out, err := lsReviewGit(ctx, repo, "show", "-s", "--format=%P", commit); err == nil {
			parents = append(parents, strings.Fields(string(out))...)
		}
		return map[string]any{"changedFiles": changes, "parentCommitIds": parents, "stats": lsReviewStats(ctx, repo, true, changes, commit)}, nil, true
	case "getversioncontrolfilecontent":
		path, err := lsReviewRelative(repo, req.URI)
		if err != nil {
			return nil, rpc.InvalidParams(err.Error()), true
		}
		object := ":" + path
		if !req.Staged {
			commit, err := lsReviewCommitID(ctx, repo, req.CommitID)
			if err != nil {
				return nil, rpc.InvalidParams(err.Error()), true
			}
			object = commit + ":" + path
		}
		if req.Staged {
			// The bundle uses originalUri for both sides of a staged rename.
			// Its old name is absent from the index; resolve the destination.
			if status, err := lsReviewGit(ctx, repo, "status", "--porcelain=v1", "-z", "--find-renames", "--untracked-files=no"); err == nil {
				changes, _ := lsReviewChanges(repo, status)
				for _, change := range changes {
					if original, ok := change["originalUri"].(string); ok && change["operation"] == 4 {
						oldPath, err := lsReviewRelative(repo, original)
						if err != nil || oldPath != path {
							continue
						}
						if renamed, err := lsReviewRelative(repo, change["uri"].(string)); err == nil {
							object = ":" + renamed
						}
					}
				}
			}
		}
		if _, err := lsReviewGit(ctx, repo, "cat-file", "-e", object); err != nil {
			// The bundle treats gRPC NOT_FOUND as an empty diff side for
			// added/deleted files; INTERNAL would make the whole diff fail.
			return nil, &rpc.ErrorBody{Code: -32004, Status: 5, Message: "version control file not found"}, true
		}
		content, err := lsReviewGit(ctx, repo, "show", object)
		if err != nil {
			return nil, rpc.InternalError(err.Error()), true
		}
		// The descriptor declares bytes, not string: proto-JSON is base64.
		return map[string]any{"content": base64.StdEncoding.EncodeToString(content)}, nil, true
	}
	return nil, nil, false
}
