//go:build unix

package presence

import (
	"os"
	"syscall"
)

// tryLockExclusive attempts a non-blocking exclusive flock.
//
// It reports true when the lock was taken (nobody else held it) and false
// when another holder has it. The caller releases it by closing the file,
// which is why this returns a bool rather than an unlock handle.
func tryLockExclusive(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}
