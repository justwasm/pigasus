// nil_test.go — the nil-receiver rule for every type in this package.
//
// The package's other tests always hold a live value, so a deleted nil guard
// leaves them all green: `nilguard mutate ./internal/remotecontrol/cascades`
// reported 16 survivors before this file existed. Each test below drives the
// documented answer on a nil receiver, and names the method so a new one
// without a guard fails as a panic rather than joining the silent gap.
package cascades

import (
	"context"
	"testing"
	"time"
)

// TestCascade_NilReceiverIsInert covers every (*Cascade) method that carries a
// nil guard. A nil *Cascade is the "cascade was dropped" value the dispatcher
// and the sinks can still hold after a teardown.
func TestCascade_NilReceiverIsInert(t *testing.T) {
	var c *Cascade

	// Read-only accessors answer their zero value.
	if got := c.ConvID(); got != "" {
		t.Errorf("nil ConvID() = %q, want empty", got)
	}
	if got := c.LastReplySnapshot(); got != "" {
		t.Errorf("nil LastReplySnapshot() = %q, want empty", got)
	}
	if got := c.ErrorsSnapshot(); got != nil {
		t.Errorf("nil ErrorsSnapshot() = %v, want nil", got)
	}
	if got := c.TerminalOutput(); got != nil {
		t.Errorf("nil TerminalOutput() = %v, want nil", got)
	}

	// The atomic flags answer false, and their setters are no-ops.
	if c.IsFocused() {
		t.Error("nil IsFocused() = true, want false")
	}
	c.Focus() // must not panic
	if c.IsFocused() {
		t.Error("after nil Focus(): IsFocused() = true, want still false")
	}
	if c.IsFastpushEnabled() {
		t.Error("nil IsFastpushEnabled() = true, want false")
	}
	c.SetFastpush(true) // must not panic
	if c.IsFastpushEnabled() {
		t.Error("after nil SetFastpush(true): IsFastpushEnabled() = true, want still false")
	}

	// The writers are no-ops.
	c.RecordCancel("reason", time.Now()) // must not panic
	c.RecordReply("conv", time.Now())    // must not panic
	c.AppendTerminalOutput([]byte("x"))  // must not panic
	c.setReply("reply")                  // must not panic

	// And nothing above changed a zero value's answer.
	if got := c.ConvID(); got != "" {
		t.Errorf("after nil writers: ConvID() = %q, want still empty", got)
	}
	if got := c.LastReplySnapshot(); got != "" {
		t.Errorf("after nil writers: LastReplySnapshot() = %q, want still empty", got)
	}
}

// TestPendingInteractions_StepAndIDLookupsOnNil covers the two lookups the
// earlier nil test in pending_test.go did not reach.
func TestPendingInteractions_StepAndIDLookupsOnNil(t *testing.T) {
	var p *PendingInteractions

	if got, ok := p.GetByStep("traj", 7); got != nil || ok {
		t.Errorf("nil GetByStep = (%v, %v), want (nil, false)", got, ok)
	}
	if got := p.IDs(); got != nil {
		t.Errorf("nil IDs() = %v, want nil", got)
	}
}

// TestRegistry_ActiveOnNil covers the count accessor: a nil registry holds no
// cascades, so the answer is 0 rather than a panic.
func TestRegistry_ActiveOnNil(t *testing.T) {
	var r *Registry
	if got := r.Active(); got != 0 {
		t.Errorf("nil Active() = %d, want 0", got)
	}
}

// TestStubBackend_NilReceiverEmitsTheEmptyTurn pins that the nil guard here is
// not a plain no-op: a nil stub still announces a starting/done pair so a
// caller that lost its backend sees a well-formed empty turn instead of
// silence.
func TestStubBackend_NilReceiverEmitsTheEmptyTurn(t *testing.T) {
	var s *StubBackend
	sink := &captureSink{}

	res, err := s.SendStream(context.Background(), Prompt{}, sink, SendOptions{})
	if err != nil {
		t.Fatalf("nil SendStream returned %v, want nil", err)
	}
	if res.StopReason != StopReasonEndTurn {
		t.Errorf("StopReason = %q, want %q", res.StopReason, StopReasonEndTurn)
	}

	// The sink must have seen the starting/done pair, in that order.
	sink.mu.Lock()
	frames := append([]StateFrame(nil), sink.states...)
	sink.mu.Unlock()
	var phases []string
	for _, f := range frames {
		phases = append(phases, f.Phase)
	}
	want := []string{StatePhaseStarting, StatePhaseDone}
	if len(phases) != len(want) {
		t.Fatalf("sink saw %v, want %v", phases, want)
	}
	for i := range want {
		if phases[i] != want[i] {
			t.Errorf("phase[%d] = %q, want %q (full: %v)", i, phases[i], want[i], phases)
		}
	}
	if frames[1].StopReason != StopReasonEndTurn {
		t.Errorf("done frame's StopReason = %q, want %q", frames[1].StopReason, StopReasonEndTurn)
	}
}
