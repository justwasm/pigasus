//go:build windows

package persistentrc

import "os"

// tryLockExclusive reports whether the file could be locked exclusively.
//
// Windows has no flock, and the reference's own presence package is
// unix-only for the same reason. Reporting "taken" keeps the daemon
// working there — it simply cannot see a sibling daemon, which is the
// behaviour before this guard rather than a wrong answer.
func tryLockExclusive(f *os.File) bool { return true }
