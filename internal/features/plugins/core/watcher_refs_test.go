package core_test

import (
	"testing"

	plugincore "github.com/justwasm/pigasus/internal/features/plugins/core"
	pluginwatch "github.com/justwasm/pigasus/internal/features/plugins/watch"
)

// TestWatcherAttachIsRefcounted pins the property several TUI instances in one
// process depend on: closing one must not clear the watcher the others still
// use.
//
// Before this, each model did "install on start, WatcherPtr.Store(nil) on
// exit", so the first model to close left every other model reading a nil
// watcher — a plugin change in ~/.gemini then went unnoticed until a restart.
func TestWatcherAttachIsRefcounted(t *testing.T) {
	first := &pluginwatch.Watcher{}
	second := &pluginwatch.Watcher{}

	releaseFirst := plugincore.AttachWatcher(first)
	if plugincore.WatcherHolders() != 1 {
		t.Fatalf("holders after first attach = %d, want 1", plugincore.WatcherHolders())
	}
	releaseSecond := plugincore.AttachWatcher(second)
	if plugincore.WatcherHolders() != 2 {
		t.Fatalf("holders after second attach = %d, want 2", plugincore.WatcherHolders())
	}

	// The first tab closes: the watcher must stay installed for the second.
	releaseFirst()
	if plugincore.WatcherHolders() != 1 {
		t.Fatalf("holders after first release = %d, want 1", plugincore.WatcherHolders())
	}
	if plugincore.WatcherPtr.Load() == nil {
		t.Fatal("closing one holder cleared the watcher other holders still use")
	}

	// Release is idempotent: a deferred release that runs twice must not
	// unbalance the count or clear a live watcher.
	releaseFirst()
	if plugincore.WatcherHolders() != 1 {
		t.Fatalf("double release changed the count to %d, want 1", plugincore.WatcherHolders())
	}

	// The last holder closes: now it is cleared.
	releaseSecond()
	if plugincore.WatcherHolders() != 0 {
		t.Fatalf("holders after last release = %d, want 0", plugincore.WatcherHolders())
	}
	if plugincore.WatcherPtr.Load() != nil {
		t.Fatal("the last release left a stale watcher installed")
	}
}

// TestAttachingNilWatcherIsInert pins that a host without a watcher (print
// mode, a failed watch setup) gets a no-op release instead of a count leak.
func TestAttachingNilWatcherIsInert(t *testing.T) {
	release := plugincore.AttachWatcher(nil)
	if plugincore.WatcherHolders() != 0 {
		t.Fatalf("a nil attach incremented the holder count to %d", plugincore.WatcherHolders())
	}
	release()
	if plugincore.WatcherHolders() != 0 {
		t.Fatalf("a nil release changed the count to %d", plugincore.WatcherHolders())
	}
}
