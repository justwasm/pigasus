package persistentrc

// instance_lock_test.go — the guard against two daemons on one instance id.
//
// The bug the guard prevents is measured, not hypothesised: two daemons on
// one machine share `persistentrc.InstanceID()`, the cloud keeps one tunnel
// session per instance id, and each registration displaces the other's
// session. The pair re-handshake forever (138 sessions in 90 minutes, every
// one of them ~19 s) and the cloud's registry row pins at `status = 2` —
// DISCONNECTED — which makes every dial answer `400 Precondition check
// failed`. See instance_lock.go for the log.

import (
	"os"
	"strings"
	"testing"
)

// withConfigHome points the configuration home at a fresh temporary
// directory for the duration of the test, so the lock file lands there
// rather than in the developer's own `~/.openagy`.
func withConfigHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("OPENAGY_CONFIG_HOME", dir)
}

func TestAcquireInstanceLock_SecondHolderIsRefused(t *testing.T) {
	withConfigHome(t)

	first, err := AcquireInstanceLock()
	if err != nil {
		t.Fatalf("first AcquireInstanceLock: %v", err)
	}
	defer first.Close()

	// The second call is what a sibling daemon does. It must fail: two
	// tunnel sessions on one instance id churn each other and the cloud
	// then reads the instance as DISCONNECTED.
	second, err := AcquireInstanceLock()
	if err == nil {
		second.Close()
		t.Fatal("second AcquireInstanceLock succeeded; a sibling daemon must be refused")
	}
	// The message is the whole value of the guard: the user has to learn
	// which instance and which lock file, or the refusal is just another
	// unexplained "cannot connect".
	for _, want := range []string{"already owns", "instance ", "DISCONNECTED", "Stop the other one first"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not mention %q", err, want)
		}
	}
}

func TestAcquireInstanceLock_ReleasedOnClose(t *testing.T) {
	withConfigHome(t)

	first, err := AcquireInstanceLock()
	if err != nil {
		t.Fatalf("first AcquireInstanceLock: %v", err)
	}
	first.Close()

	// A daemon that exits must not leave the machine unable to start a
	// new one. The lock is per open file description and released by the
	// kernel on close, which this exercises directly.
	second, err := AcquireInstanceLock()
	if err != nil {
		t.Fatalf("AcquireInstanceLock after Close: %v", err)
	}
	second.Close()
}

func TestAcquireInstanceLock_RecordsOwnerPID(t *testing.T) {
	withConfigHome(t)

	lock, err := AcquireInstanceLock()
	if err != nil {
		t.Fatalf("AcquireInstanceLock: %v", err)
	}
	defer lock.Close()

	b, err := os.ReadFile(InstanceLockPath())
	if err != nil {
		t.Fatalf("read lock file: %v", err)
	}
	if got := strings.TrimSpace(string(b)); got == "" {
		t.Fatal("lock file is empty; the owner pid is what a refusal can name")
	}
}

func TestInstanceLockPath_IsUnderConfigHome(t *testing.T) {
	withConfigHome(t)

	path := InstanceLockPath()
	if !strings.HasSuffix(path, "remote-control-instance.lock") {
		t.Errorf("InstanceLockPath = %q, want suffix remote-control-instance.lock", path)
	}
	// It has to sit beside the instance id it guards, or the two can
	// disagree about which machine they describe.
	if got, want := strings.TrimSuffix(path, "/remote-control-instance.lock"),
		strings.TrimSuffix(InstanceIDPath(), "/remote-control-instance-id"); got != want {
		t.Errorf("lock dir %q, want the instance-id dir %q", got, want)
	}
}
