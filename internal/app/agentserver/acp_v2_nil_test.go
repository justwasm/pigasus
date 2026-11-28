package agentserver

import "testing"

// TestACPv2Session_NilReceiverIsInert pins the nil-receiver rule on
// *acpV2Session.
//
// Six of the type's methods guard; SessionInfo did not, and it reads s.cwd, so
// a nil session panicked. `nilguard inconsistent` reported it as the single
// deviation from a 6-to-1 convention.
func TestACPv2Session_NilReceiverIsInert(t *testing.T) {
	var s *acpV2Session

	if got := s.SessionInfo(); got.Cwd != "" {
		t.Errorf("nil SessionInfo().Cwd = %q, want empty", got.Cwd)
	}
	// AvailableCommands answers the defaults rather than nil: a nil session
	// still has to advertise a usable command list.
	if got := s.AvailableCommands(); len(got) == 0 {
		t.Error("nil AvailableCommands() = empty, want the default command list")
	}
}
