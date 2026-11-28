package subagenttools

import "testing"

// TestChild_NilReceiverIsInert pins the nil-receiver rule on *Child.
//
// Twenty-one of the type's methods already guard; setState did not, and it
// takes c.mu first, so a nil child panicked on the mutex rather than on a
// field. `nilguard inconsistent` reported it as the one deviation from a
// 24-to-1 convention.
func TestChild_NilReceiverIsInert(t *testing.T) {
	var c *Child

	c.setState("running") // must not panic
	if got := c.State(); got != "" {
		t.Errorf("after nil setState: State() = %q, want empty", got)
	}
	if c.Reported() {
		t.Error("nil Reported() = true, want false")
	}
	c.MarkReported() // must not panic
	if c.Reported() {
		t.Error("after nil MarkReported: Reported() = true, want still false")
	}
}
