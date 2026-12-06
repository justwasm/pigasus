//go:build unix

package persistentrc

import (
	"os"
	"syscall"
)

// tryLockExclusive attempts a non-blocking exclusive flock, reporting
// whether it was taken. See instance_lock.go for why the daemon needs one.
func tryLockExclusive(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}
