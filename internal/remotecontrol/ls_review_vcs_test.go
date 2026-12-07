package remotecontrol

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/dynamicpb"
)

// reviewFixture creates a real isolated repository and dispatcher.
func reviewFixture(t *testing.T) (*Dispatcher, string) {
	t.Helper()
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reviewGit(t, repo, "init", "-q")
	reviewGit(t, repo, "config", "user.name", "Review Test")
	reviewGit(t, repo, "config", "user.email", "review@example.invalid")
	s := NewSessionState("test")
	s.Workspace = repo
	d, err := NewDispatcher(Config{Session: s, StatelessMode: true})
	if err != nil {
		t.Fatal(err)
	}
	return d, repo
}

// reviewGit runs only against a test repository and fails with its diagnostics.
func reviewGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// reviewWrite installs one test file without touching the developer workspace.
func reviewWrite(t *testing.T, repo, name, content string) string {
	t.Helper()
	path := filepath.Join(repo, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return lsReviewURI(path)
}

// reviewCall exercises dispatcher routing and strict protobuf response encoding.
func reviewCall(t *testing.T, d *Dispatcher, method string, req map[string]any) map[string]any {
	t.Helper()
	params, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := d.DispatchDirect(context.Background(), method, string(params))
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	codec, err := lsproto.Shared()
	if err != nil {
		t.Fatal(err)
	}
	md, ok := codec.OutputMessage(method)
	if !ok {
		t.Fatalf("missing schema: %s", method)
	}
	if err := protojson.Unmarshal([]byte(raw), dynamicpb.NewMessage(md)); err != nil {
		t.Fatalf("%s wire: %v: %s", method, err, raw)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// reviewContent decodes the bytes field used by the real diff viewer.
func reviewContent(t *testing.T, d *Dispatcher, uri, commit string, staged bool) string {
	t.Helper()
	ans := reviewCall(t, d, "GetVersionControlFileContent", map[string]any{"uri": uri, "commitId": commit, "staged": staged})
	encoded, _ := ans["content"].(string)
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLSReviewGitLifecycleAndWire(t *testing.T) {
	d, repo := reviewFixture(t)
	uri := reviewWrite(t, repo, "hello.txt", "first\n")
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	staged := state["stagedChanges"].([]map[string]any)
	if len(staged) != 1 || staged[0]["contentHash"] == "" {
		t.Fatalf("staged state: %v", staged)
	}
	firstHash := staged[0]["contentHash"]
	if got := reviewContent(t, d, uri, "", true); got != "first\n" {
		t.Fatal(got)
	}
	commit := reviewCall(t, d, "GitCommit", map[string]any{"message": "initial"})["commitId"].(string)
	if got := reviewContent(t, d, uri, commit, false); got != "first\n" {
		t.Fatal(got)
	}
	reviewWrite(t, repo, "hello.txt", "second\n")
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	state = d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	if state["stagedChanges"].([]map[string]any)[0]["contentHash"] == firstHash {
		t.Fatal("diff cache key did not change")
	}
	reviewCall(t, d, "GitUnstage", map[string]any{"uris": []string{uri}})
	if reviewGit(t, repo, "diff", "--cached") != "" {
		t.Fatal("unstage did not clear index diff")
	}
	reviewCall(t, d, "GitDiscard", map[string]any{"uris": []string{uri}, "unstagedOnly": true})
	if data, _ := os.ReadFile(filepath.Join(repo, "hello.txt")); string(data) != "first\n" {
		t.Fatalf("discard: %q", data)
	}
	details := reviewCall(t, d, "GetCommitDetails", map[string]any{"commitId": commit})
	if len(details["changedFiles"].([]any)) != 1 {
		t.Fatalf("details=%v", details)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := d.DispatchStream(ctx, "WatchVersionControlState", "{}", func(raw json.RawMessage) error {
		codec, _ := lsproto.Shared()
		md, _ := codec.OutputMessage("WatchVersionControlState")
		if err := protojson.Unmarshal(raw, dynamicpb.NewMessage(md)); err != nil {
			t.Errorf("state schema: %v", err)
		}
		cancel()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLSReviewAddedDeletedRenamedDiffs(t *testing.T) {
	d, repo := reviewFixture(t)
	uri := reviewWrite(t, repo, "old name.txt", "one\ntwo\n")
	reviewGit(t, repo, "add", ".")
	reviewGit(t, repo, "commit", "-qm", "base")
	commit := reviewGit(t, repo, "rev-parse", "HEAD")
	reviewGit(t, repo, "mv", "old name.txt", "new name.txt")
	if got := reviewContent(t, d, uri, "", true); got != "one\ntwo\n" {
		t.Fatal(got)
	}
	state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	stats := state["stagedStats"].(map[string]any)
	if stats["additions"] != 0 || stats["deletions"] != 0 {
		t.Fatalf("rename counted as rewrite: %v", stats)
	}
	newURI := lsReviewURI(filepath.Join(repo, "new name.txt"))
	params, _ := json.Marshal(map[string]any{"uri": newURI, "commitId": commit})
	_, rpcErr, _ := d.handleLSReviewVCS("GetVersionControlFileContent", params)
	if rpcErr == nil || rpcErr.Status != 5 {
		t.Fatalf("missing diff side must be NOT_FOUND: %v", rpcErr)
	}
	reviewGit(t, repo, "commit", "-qm", "rename")
	details := reviewCall(t, d, "GetCommitDetails", map[string]any{"commitId": "HEAD"})
	file := details["changedFiles"].([]any)[0].(map[string]any)
	if file["originalUri"] != uri {
		t.Fatalf("rename details: %v", file)
	}
	reviewGit(t, repo, "rm", "new name.txt")
	params, _ = json.Marshal(map[string]any{"uri": newURI, "staged": true})
	_, rpcErr, _ = d.handleLSReviewVCS("GetVersionControlFileContent", params)
	if rpcErr == nil || rpcErr.Status != 5 {
		t.Fatalf("deleted index side: %v", rpcErr)
	}
	reviewCall(t, d, "GitDiscard", map[string]any{"uris": []string{newURI}})
	if _, err := os.Stat(filepath.Join(repo, "new name.txt")); err != nil {
		t.Fatalf("staged deletion was not restored: %v", err)
	}
}

func TestLSReviewUnbornLiteralNamesAndDiscard(t *testing.T) {
	d, repo := reviewFixture(t)
	uri := reviewWrite(t, repo, ":(glob)*.txt", "one\ntwo")
	other := reviewWrite(t, repo, "keep.txt", "keep\n")
	state := d.lsReviewVCSState(context.Background(), "")["state"].(map[string]any)
	if state["workingDirectoryStats"].(map[string]any)["additions"] != 3 {
		t.Fatalf("new file stats: %v", state)
	}
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	if out := reviewGit(t, repo, "diff", "--cached", "--name-only"); out != ":(glob)*.txt" {
		t.Fatalf("pathspec expanded: %s", out)
	}
	reviewCall(t, d, "GitUnstage", map[string]any{"uris": []string{uri}})
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	reviewCall(t, d, "GitDiscard", map[string]any{"uris": []string{uri}})
	if _, err := os.Stat(filepath.Join(repo, ":(glob)*.txt")); !os.IsNotExist(err) {
		t.Fatalf("staged addition remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "keep.txt")); err != nil {
		t.Fatal("discard removed unrelated file")
	}
	reviewCall(t, d, "DiscardFileChanges", map[string]any{"uris": []string{other}})
	if reviewGit(t, repo, "status", "--porcelain") != "" {
		t.Fatal("discard left changes")
	}
}

func TestLSReviewRejectsScopeEscapes(t *testing.T) {
	d, repo := reviewFixture(t)
	outside := t.TempDir()
	reviewWrite(t, outside, "outside.txt", "untouched")
	if err := os.Symlink(outside, filepath.Join(repo, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, uri := range []string{lsReviewURI(filepath.Join(outside, "outside.txt")), lsReviewURI(filepath.Join(repo, "escape", "outside.txt")), lsReviewURI(filepath.Join(repo, ".git", "config")), lsReviewURI(repo)} {
		params, _ := json.Marshal(map[string]any{"uris": []string{uri}})
		if _, err, _ := d.handleLSReviewVCS("GitStage", params); err == nil {
			t.Errorf("accepted unsafe path %s", uri)
		}
	}
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	d.cfg.Session.Workspace = sub
	if _, err := d.lsReviewRepo(context.Background(), ""); err == nil {
		t.Fatal("expanded subdirectory scope to parent repository")
	}
}

func TestLSReviewStreamRefreshesAndDeduplicates(t *testing.T) {
	d, repo := reviewFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := make(chan json.RawMessage, 8)
	done := make(chan error, 1)
	go func() {
		_, err := d.DispatchStream(ctx, "WatchVersionControlState", "{}", func(raw json.RawMessage) error { frames <- raw; return nil })
		done <- err
	}()
	select {
	case <-frames:
	case <-time.After(3 * time.Second):
		t.Fatal("no initial state")
	}
	select {
	case <-frames:
		t.Fatal("unchanged state emitted again")
	case <-time.After(2 * lsStreamPoll):
	}
	reviewWrite(t, repo, "new.txt", "new\n")
	select {
	case raw := <-frames:
		if !strings.Contains(string(raw), "new.txt") {
			t.Fatalf("stale state: %s", raw)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no change notification")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watch did not cancel")
	}
}

func TestLSReviewUnmergedStatusPairs(t *testing.T) {
	for _, pair := range []string{"DD", "AU", "UD", "UA", "DU", "AA", "UU"} {
		t.Run(pair, func(t *testing.T) {
			staged, working := lsReviewChanges(t.TempDir(), []byte(pair+" conflict.txt\x00"))
			if len(staged) != 0 || len(working) != 1 {
				t.Fatalf("conflict must appear only in working changes: staged=%v working=%v", staged, working)
			}
			want := 2
			if pair == "DD" {
				want = 3
			}
			if working[0]["operation"] != want {
				t.Fatalf("operation=%v want=%d", working[0], want)
			}
		})
	}
}

func TestLSReviewUnstageEditedAdditionWithoutHEAD(t *testing.T) {
	d, repo := reviewFixture(t)
	uri := reviewWrite(t, repo, "new.txt", "staged\n")
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	reviewWrite(t, repo, "new.txt", "further work\n")
	reviewCall(t, d, "GitUnstage", map[string]any{"uris": []string{uri}})
	if got := reviewGit(t, repo, "ls-files"); got != "" {
		t.Fatalf("addition remains indexed: %s", got)
	}
	if data, err := os.ReadFile(filepath.Join(repo, "new.txt")); err != nil || string(data) != "further work\n" {
		t.Fatalf("unstage changed worktree: %q %v", data, err)
	}
}

func TestLSReviewRejectsDeletedDirectorySelection(t *testing.T) {
	for _, staged := range []bool{false, true} {
		t.Run(strconv.FormatBool(staged), func(t *testing.T) {
			d, repo := reviewFixture(t)
			reviewWrite(t, repo, "dir/a.txt", "a\n")
			reviewWrite(t, repo, "dir/b.txt", "b\n")
			reviewGit(t, repo, "add", ".")
			reviewGit(t, repo, "commit", "-qm", "base")
			if err := os.RemoveAll(filepath.Join(repo, "dir")); err != nil {
				t.Fatal(err)
			}
			if staged {
				reviewGit(t, repo, "add", "-A")
			}
			before := reviewGit(t, repo, "status", "--porcelain")
			for _, method := range []string{"GitStage", "GitUnstage", "GitDiscard"} {
				reviewError(t, d, method, map[string]any{"uris": []string{lsReviewURI(filepath.Join(repo, "dir"))}})
				if after := reviewGit(t, repo, "status", "--porcelain"); after != before {
					t.Fatalf("%s changed files through a directory path: %q -> %q", method, before, after)
				}
			}
		})
	}
}

func TestLSReviewCommitUsesIndexAndAmendPreservesMessage(t *testing.T) {
	d, repo := reviewFixture(t)
	uri := reviewWrite(t, repo, "tracked.txt", "first\n")
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	reviewCall(t, d, "GitCommit", map[string]any{"message": "subject\n\nbody"})
	reviewWrite(t, repo, "tracked.txt", "staged\n")
	reviewCall(t, d, "GitStage", map[string]any{"uris": []string{uri}})
	reviewWrite(t, repo, "tracked.txt", "unstaged\n")
	other := reviewWrite(t, repo, "untracked.txt", "leave alone\n")
	reviewCall(t, d, "GitCommit", map[string]any{"amend": true})
	if got := reviewGit(t, repo, "log", "-1", "--format=%B"); got != "subject\n\nbody" {
		t.Fatalf("amend replaced message: %q", got)
	}
	if got := reviewGit(t, repo, "show", "HEAD:tracked.txt"); got != "staged" {
		t.Fatalf("commit included worktree edits: %q", got)
	}
	if got := reviewGit(t, repo, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("amend created a new descendant: %s", got)
	}
	if got := reviewContent(t, d, uri, "HEAD", false); got != "staged\n" {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(filepath.Join(repo, "tracked.txt")); err != nil || string(data) != "unstaged\n" {
		t.Fatalf("commit changed worktree: %q %v", data, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, "untracked.txt"))
	if err != nil || string(data) != "leave alone\n" {
		t.Fatalf("untracked file %s changed: %q %v", other, data, err)
	}
	reviewError(t, d, "GitCommit", map[string]any{})
}
