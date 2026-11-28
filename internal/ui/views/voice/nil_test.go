package voice

import "testing"

// TestSurface_NilReceiverIsInert pins the nil-receiver rule on *Surface.
//
// Seventeen of the type's methods guard; Stop did not, and it forwarded to
// cancelSession, which reads s.seams — so a nil surface panicked where Discard,
// its immediate sibling, returned cleanly. `nilguard inconsistent` reported the
// asymmetry.
func TestSurface_NilReceiverIsInert(t *testing.T) {
	var s *Surface

	if cmd := s.Stop(); cmd != nil {
		t.Errorf("nil Stop() = %v, want nil", cmd)
	}
	s.Discard() // must not panic
	if cmd := s.connectCmd(); cmd != nil {
		// connectCmd builds a closure, so it is expected to answer a command;
		// the assertion here is only that building it did not dereference s
		// before the closure runs.
		_ = cmd
	}
}
