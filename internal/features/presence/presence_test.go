//go:build unix

package presence

// presence_test.go — the guard that stops `conversations clean` from deleting
// a conversation that is in use.
//
// # Why this exists
//
// The upstream behaviour was measured, not guessed. On 1.5.19, holding
// `flock(LOCK_EX)` on `presence/<id>.lock` from another process makes
// `agy conversations clean --dry-run` drop exactly that conversation from its
// plan: present in the control run, absent while the lock is held. The clone
// before this package listed it in both runs.
//
// So the tests below hold a real flock rather than stubbing one: the whole
// point is that the answer depends on the operating system's lock table, and
// a stub would pass while the real check was broken.

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

// holdLock takes an exclusive flock on path for the duration of the test and
// returns a release function.
func holdLock(t *testing.T, path string) func() {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		t.Fatalf("flock %s: %v", path, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}
}

// TestHeldAtPath pins the two answers a try-lock can give.
func TestHeldAtPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conv.lock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Nobody holds it: the probe takes the lock and reports not-held.
	if HeldAtPath(path) {
		t.Error("an unheld lock file must report not held")
	}
	// The probe must release what it took, or the next call would see it.
	if HeldAtPath(path) {
		t.Error("the probe leaked its own lock: the second probe saw it held")
	}

	release := holdLock(t, path)
	if !HeldAtPath(path) {
		t.Error("a held lock must report held")
	}
	release()
	if HeldAtPath(path) {
		t.Error("a released lock must report not held again")
	}
}

// TestHeldAtPathMissingFile pins that a conversation with no lock file is not
// held — the common case on a store that predates the presence directory.
func TestHeldAtPathMissingFile(t *testing.T) {
	if HeldAtPath(filepath.Join(t.TempDir(), "absent.lock")) {
		t.Error("a missing lock file must report not held")
	}
}

// TestHeldSet pins the per-row filtering `clean` uses.
func TestHeldSet(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"a", "b", "c"} {
		if err := os.WriteFile(LockPathInDir(dir, id), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	release := holdLock(t, LockPathInDir(dir, "b"))
	defer release()

	// Route through the dir-taking helpers so the test exercises the same
	// path construction `clean` uses.
	got := map[string]bool{
		"a": HeldInDir(dir, "a"),
		"b": HeldInDir(dir, "b"),
		"c": HeldInDir(dir, "c"),
	}
	if got["a"] || got["c"] {
		t.Errorf("unheld ids reported held: %v", got)
	}
	if !got["b"] {
		t.Errorf("held id reported free: %v", got)
	}
}

// TestAnyHeld pins the aggregate form the reference's `anyLockHeld` provides.
func TestAnyHeld(t *testing.T) {
	// AnyHeld takes a STORE ROOT and appends `presence/` itself, so the
	// fixture must live one level down from the root it passes.
	root := t.TempDir()
	dir := DirPath(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LockPathInDir(dir, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if AnyHeld(root, []string{"x"}) {
		t.Error("AnyHeld over an unheld id must be false")
	}

	release := holdLock(t, LockPathInDir(dir, "x"))
	defer release()
	if !HeldInDir(dir, "x") {
		t.Error("held lock must be visible to the dir-scoped probe")
	}
	if !AnyHeld(root, []string{"x"}) {
		t.Error("AnyHeld must see a held lock")
	}
	if got := HeldSet(root, []string{"x", "y"}); !got["x"] || got["y"] {
		t.Errorf("HeldSet = %v, want only x held", got)
	}
}

// TestProbeIsConcurrencySafe runs many probes in parallel over one lock file.
//
// The probe takes and releases a lock on every call, so a bug in the release
// shows up here as a spurious "held" rather than as a test-order accident.
func TestProbeIsConcurrencySafe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "racy.lock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var wrong int
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if HeldAtPath(path) {
				mu.Lock()
				wrong++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wrong > 0 {
		t.Errorf("%d of 50 parallel probes reported an unheld lock as held", wrong)
	}
}
