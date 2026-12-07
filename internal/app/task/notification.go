package task

// SetNotifier binds notifications to this runtime, including after detachment.
// A nil callback stops delivery without permitting a process-wide fallback.
func (r *Registry) SetNotifier(notify func(TaskNotification)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.notifierSet = true
	r.notifier = notify
	r.mu.Unlock()
}

// Notify delivers outside the registry lock and reports whether it owns delivery.
func (r *Registry) Notify(n TaskNotification) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	owned, notify := r.notifierSet, r.notifier
	r.mu.Unlock()
	if notify != nil {
		notify(n)
	}
	return owned
}
