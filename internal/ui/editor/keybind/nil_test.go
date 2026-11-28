package keybind

import "testing"

// TestKeybindings_NilReceiverIsInert pins the nil-receiver rule on
// *Keybindings.
//
// Nine of the type's methods guard; Path did not, and it reads k.path, so a
// nil bindings value panicked. `nilguard inconsistent` reported it as the one
// deviation from a 9-to-1 convention. The zero value the guard answers is "",
// which is also what an unset path means, so a caller cannot tell the two
// apart — which is the point of a nil-safe accessor.
func TestKeybindings_NilReceiverIsInert(t *testing.T) {
	var k *Keybindings

	if got := k.Path(); got != "" {
		t.Errorf("nil Path() = %q, want empty", got)
	}
	if got := k.ActionKeys(); got != nil {
		t.Errorf("nil ActionKeys() = %v, want nil", got)
	}
	if got := k.KeysForAction("submit"); got != nil {
		t.Errorf("nil KeysForAction() = %v, want nil", got)
	}
	if k.Has('a') {
		t.Error("nil Has() = true, want false")
	}
}
