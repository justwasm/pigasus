//go:build windows

package presence

import "os"

// tryLockExclusive reports whether the file could be locked exclusively.
//
// Windows has no flock; the reference's own presence package is unix-only for
// the same reason. Reporting "not held" keeps `clean` working there — it
// simply cannot see another process's session, which is the pre-1.5.19
// behaviour rather than a wrong answer.
func tryLockExclusive(f *os.File) bool { return true }
