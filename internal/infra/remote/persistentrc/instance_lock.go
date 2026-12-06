package persistentrc

// instance_lock.go — one tunnel session per instance id.
//
// # The bug this prevents
//
// Every daemon on a machine registers the *same* instance id
// (`persistentrc.InstanceID()`, persisted under the configuration home),
// and the cloud's tunnel keeps one session per instance id: the newest
// registration displaces the one before it. Two daemons on one machine
// therefore take turns — each registration closes the other's session, the
// other re-handshakes, and the pair churn the instance forever.
//
// 【一手】 2026-11-30, live, two daemons on one machine (a `remote-control
// run` on port 8877 and a `remote-control serve` on 8787, both instance
// 819bd567-…-v2):
//
//	21:25:49.881  server signaled close; ending the session
//	21:25:52.334  connected session sid=JpkvqLoj…
//	21:25:59.608  server signaled close; ending the session
//	21:26:04.007  connected session sid=kRj4BdBN…
//	21:26:12.369  server signaled close; ending the session
//	…138 sessions in 90 minutes, every one of them ~19 s long
//
// The damage is not only the churn. A session that is closed by the
// displacing registration never gets to report itself healthy, so the
// cloud's instance registry (`ListInstances`) pins the row at
// `status = 2` — DISCONNECTED — with `statusLastUpdatedAt` frozen at the
// moment the first displacement happened. A dial against that row answers
// `initiateMeshSession: 400 Precondition check failed`, which names
// nothing. Killing the second daemon ended the churn on the spot (one
// session, still open 20 minutes later) and the row returned to
// `status = 1` — CONNECTED — with no other change.
//
// # What the guard is
//
// A `flock(LOCK_EX)` on `<config>/remote-control-instance.lock`, held for
// the life of the process that owns the tunnel. A second daemon's
// non-blocking try fails and it refuses to start, naming the holder. The
// lock is per open file description, so it is released by the kernel when
// the process dies — a crashed daemon does not leave the machine unable to
// start a new one.

import (
	"fmt"
	"os"
	"path/filepath"
)

// InstanceLockPath is the file the tunnel owner holds its flock on.
func InstanceLockPath() string {
	dir := configDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "remote-control-instance.lock")
}

// InstanceLock is a held instance flock. Release it by calling Close; the
// kernel releases it anyway when the process exits.
type InstanceLock struct {
	f *os.File
}

// AcquireInstanceLock takes the per-instance flock without blocking.
//
// It returns an error naming the path when another process holds it: the
// caller is a second daemon on the same instance id, and letting it run
// would churn the tunnel session (see the file comment). A missing
// configuration home is not an error — the guard is simply not available,
// which is the pre-existing behaviour on a read-only home.
func AcquireInstanceLock() (*InstanceLock, error) {
	path := InstanceLockPath()
	if path == "" {
		return &InstanceLock{}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return &InstanceLock{}, nil
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		// A read-only configuration home cannot hold a lock; the daemon
		// still works, it just cannot detect a sibling.
		return &InstanceLock{}, nil
	}
	if !tryLockExclusive(f) {
		f.Close()
		return nil, fmt.Errorf("another remote-control daemon already owns this machine's instance "+
			"(instance %s, lock %s): the cloud keeps one tunnel session per instance id, so two "+
			"daemons churn it and the instance reads DISCONNECTED. Stop the other one first",
			InstanceID(), path)
	}
	// Record the owner so the refusal above has something to name.
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return &InstanceLock{f: f}, nil
}

// Close releases the lock.
func (l *InstanceLock) Close() {
	if l == nil || l.f == nil {
		return
	}
	l.f.Close()
	l.f = nil
}
