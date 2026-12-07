package core

import (
	"sync"

	pluginwatch "github.com/justwasm/pigasus/internal/features/plugins/watch"
)

// watcherRefs counts the live holders of the process-scoped watcher.
//
// One process can now run several TUI instances at once — the terminal
// workbench hosts one model per tab — and they all read the same package-level
// WatcherPtr. A plain "install on start, nil on exit" pair is wrong then: the
// first tab to close would clear the pointer the other tabs are still using.
// The count makes the teardown "last holder wins" instead.
var watcherRefs struct {
	mu sync.Mutex
	n  int
}

// AttachWatcher makes w the active plugin watcher and returns a release func.
//
// The first attach installs w; later attaches keep it. Releasing decrements the
// count, and only the release that drops it to zero clears WatcherPtr and
// closes w. The returned func is idempotent, so a host may defer it twice
// without unbalancing the count.
func AttachWatcher(w *pluginwatch.Watcher) (release func()) {
	if w == nil {
		return func() {}
	}
	watcherRefs.mu.Lock()
	watcherRefs.n++
	watcherRefs.mu.Unlock()
	WatcherPtr.Store(w)

	var once sync.Once
	return func() {
		once.Do(func() {
			watcherRefs.mu.Lock()
			watcherRefs.n--
			last := watcherRefs.n <= 0
			if last {
				watcherRefs.n = 0
			}
			watcherRefs.mu.Unlock()
			if last {
				WatcherPtr.Store(nil)
				w.Close()
			}
		})
	}
}

// WatcherHolders reports how many holders the process watcher has. It exists
// so a host can assert the count returns to zero and does not leak.
func WatcherHolders() int {
	watcherRefs.mu.Lock()
	defer watcherRefs.mu.Unlock()
	return watcherRefs.n
}
