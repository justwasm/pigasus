package task

import "testing"

// TestRegistryNotificationOwnershipSurvivesDetachment prevents fallback to another host.
func TestRegistryNotificationOwnershipSurvivesDetachment(t *testing.T) {
	var registry *Registry
	if registry.Notify(TaskNotification{Body: "unowned"}) {
		t.Fatal("nil registry claimed notification delivery")
	}
	registry = New()
	if registry.Notify(TaskNotification{Body: "legacy"}) {
		t.Fatal("legacy registry claimed notification delivery")
	}
	var received []TaskNotification
	registry.SetNotifier(func(n TaskNotification) {
		// Notification callbacks may read their registry without deadlocking.
		registry.List()
		received = append(received, n)
	})
	if !registry.Notify(TaskNotification{Body: "owned"}) || len(received) != 1 || received[0].Body != "owned" {
		t.Fatalf("owned notification not delivered: %+v", received)
	}
	registry.SetNotifier(nil)
	if !registry.Notify(TaskNotification{Body: "late"}) || len(received) != 1 {
		t.Fatalf("detached owner lost ownership or delivered late output: %+v", received)
	}
}
