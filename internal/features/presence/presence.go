// Package presence is the reference's per-conversation lock file, which is
// what stops `agy conversations clean` from deleting a conversation another
// process is currently using.
//
// # What it is
//
// The reference keeps one empty `<id>.lock` file per conversation under
// `<config>/presence/`, and takes an exclusive `flock` on it for as long as a
// session is driving that conversation. `conversations clean` then asks, per
// candidate, "is anybody holding this lock?" and skips the ones that are.
//
// 【一手】 Measured on 1.5.19, 2026-11-28, against a copy of a real store:
//
//   - `~/.gemini/antigravity-cli/presence/` holds 2,194 `<uuid>.lock` files,
//     one per conversation, all zero bytes.
//   - Holding `flock(LOCK_EX)` on one of them from another process makes
//     `agy conversations clean --dry-run --older-than 1s` drop exactly that
//     conversation from the plan: the row is present in the control run and
//     absent while the lock is held. The clone, which had no such check,
//     listed it in both runs and would have deleted a conversation in use.
//
// The decompiled guard is `conversations.anyLockHeld`, which loops over the
// candidate ids calling `presence.LockPathInDir` and then
// `presence.HeldAtPath`; the `presence` package carries `LockPath`,
// `DirPath`, `HeldAtPath`, `HeldElsewhere`, `tryLockExclusive` and
// `unlockFile` beside it.
//
// # Why the lock and not just the file's existence
//
// The file outlives the session that created it — a real store has 2,194 of
// them for 1,122 conversations, i.e. the file existing means nothing. Only a
// *held* flock means somebody is using it, so the check has to be a
// non-blocking try-lock, and the answer is "busy" only when the try fails.
package presence

import (
	"os"
	"path/filepath"
	"sync"
)

// probeMu serialises the probes inside this process.
//
// `flock` is per open file description, so two probes on the SAME path in the
// same process can each take the lock: the first holds it, the second's
// non-blocking try fails, and the second reports "held" although nobody
// outside this process holds anything. Measured: without this mutex, 7 of 50
// parallel probes over one unheld lock file reported it held.
//
// A cross-process holder is unaffected — it holds a different open file
// description, which is exactly what this is meant to detect.
var probeMu sync.Mutex

// DirName is the directory under the config home that holds the lock files.
const DirName = "presence"

// DirPath is the presence directory under a store root.
//
// The root is the caller's: this package sits in the features tier and may not
// reach the app tier's convstore, so it takes the config home rather than
// asking for it. `conversations.DefaultStore().Root()` is the root a caller
// in the app tier passes.
func DirPath(root string) string { return DirPathIn(root) }

// DirPathIn is the presence directory under a given store root.
func DirPathIn(root string) string { return filepath.Join(root, DirName) }

// LockPath is the lock file for one conversation under a store root.
func LockPath(root, id string) string { return LockPathInDir(DirPath(root), id) }

// LockPathInDir is the lock file for one conversation in a given presence
// directory.
func LockPathInDir(dir, id string) string { return filepath.Join(dir, id+".lock") }

// HeldAtPath reports whether some process currently holds the lock at path.
//
// A missing file is not held. The test is a non-blocking exclusive try: if it
// succeeds nobody else held the lock, so the answer is false and the lock is
// released immediately — the probe must not leave the conversation locked for
// the next reader.
func HeldAtPath(path string) bool {
	probeMu.Lock()
	defer probeMu.Unlock()

	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		// A read-only file (or a missing one) cannot be probed; fall back to
		// a read-only open so an existing lock file still reports correctly.
		f, err = os.OpenFile(path, os.O_RDONLY, 0o600)
		if err != nil {
			return false
		}
	}
	defer f.Close()
	return !tryLockExclusive(f)
}

// Held reports whether the conversation's lock is held under a store root.
func Held(root, id string) bool { return HeldAtPath(LockPath(root, id)) }

// HeldInDir reports whether the conversation's lock is held in a given
// presence directory.
func HeldInDir(dir, id string) bool { return HeldAtPath(LockPathInDir(dir, id)) }

// AnyHeld reports whether any of the ids has a held lock under a store root.
//
// This is the shape the reference's `anyLockHeld` uses, and it is what
// `clean` calls before printing a plan.
func AnyHeld(root string, ids []string) bool {
	for _, id := range ids {
		if Held(root, id) {
			return true
		}
	}
	return false
}

// HeldSet returns the subset of ids whose lock is currently held.
//
// `clean` needs the set rather than a yes/no: a plan that dropped one row
// because it is in use still prints the rest, so the caller filters per row.
func HeldSet(root string, ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if Held(root, id) {
			out[id] = true
		}
	}
	return out
}
