package actor

import (
	"context"
	"testing"
)

// newQueuedHandle builds a handle that the actor will accept for steering
// without running a loop. It carries the channels Close and complete need, so
// the test can register it in the actor's bookkeeping safely.
func newQueuedHandle(act *Actor) *TurnHandle {
	h := &TurnHandle{
		actor:  act,
		raw:    make(chan Event, 1),
		events: make(chan Event, 1),
		done:   make(chan struct{}),
		stopCh: make(chan struct{}),
	}
	act.mu.Lock()
	act.pending[h] = struct{}{}
	act.mu.Unlock()
	return h
}

// TestDrainSteer_ClaimsOnlyItsOwnTurn pins the queue discipline that keeps
// guidance from outliving its turn. A turn claims what it owns plus anything
// submitted while the actor was idle (which has no owner yet); guidance owned
// by another turn stays put.
func TestDrainSteer_ClaimsOnlyItsOwnTurn(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	// Two handles that stand in for turns; they need no loop to be addressed.
	h1 := newQueuedHandle(act)
	h2 := newQueuedHandle(act)

	if err := act.steerFor(nil, "idle guidance"); err != nil {
		t.Fatalf("idle steer: %v", err)
	}
	if err := act.steerFor(h1, "for turn one"); err != nil {
		t.Fatalf("steer h1: %v", err)
	}
	if err := act.steerFor(h2, "for turn two"); err != nil {
		t.Fatalf("steer h2: %v", err)
	}

	got := act.drainSteer(h1)
	want := []string{"idle guidance", "for turn one"}
	if len(got) != len(want) {
		t.Fatalf("drained %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("drained %v, want %v", got, want)
		}
	}

	// h2's guidance must still be queued: it belongs to a turn that has not
	// consumed it yet.
	act.mu.RLock()
	remaining := len(act.pendingSteer)
	act.mu.RUnlock()
	if remaining != 1 {
		t.Fatalf("queue holds %d entries, want 1 (turn two's)", remaining)
	}
}

// TestDiscardSteer_EmptiesTheQueue pins that a turn's leftover guidance is
// actually removed, not merely hidden from PendingSteer. Without this the queue
// would grow for the life of the actor.
func TestDiscardSteer_EmptiesTheQueue(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h := newQueuedHandle(act)

	for _, instr := range []string{"one", "two", "three"} {
		if err := act.steerFor(h, instr); err != nil {
			t.Fatalf("steer %q: %v", instr, err)
		}
	}
	act.mu.RLock()
	before := len(act.pendingSteer)
	act.mu.RUnlock()
	if before != 3 {
		t.Fatalf("queued %d, want 3", before)
	}

	act.discardSteer(h)

	act.mu.RLock()
	after := len(act.pendingSteer)
	act.mu.RUnlock()
	if after != 0 {
		t.Fatalf("queue holds %d after discard, want 0", after)
	}
}

// TestSteerFor_RefusesSealedAndUnknownTurns pins that a caller cannot queue
// guidance for a turn that will never read it.
func TestSteerFor_RefusesSealedAndUnknownTurns(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	// A handle the actor never accepted.
	stranger := &TurnHandle{actor: act}
	if err := act.steerFor(stranger, "x"); err != ErrTurnNotFound {
		t.Errorf("unknown handle: err = %v, want ErrTurnNotFound", err)
	}

	// A handle the actor accepted, then sealed.
	sealed := newQueuedHandle(act)
	sealed.seal()
	if err := act.steerFor(sealed, "x"); err != ErrTurnNotFound {
		t.Errorf("sealed handle: err = %v, want ErrTurnNotFound", err)
	}

	// Nothing was queued by either refusal.
	act.mu.RLock()
	n := len(act.pendingSteer)
	act.mu.RUnlock()
	if n != 0 {
		t.Errorf("refused steers left %d entries queued", n)
	}
}

// TestRecoveryQueueIsSeparateFromSteer pins that the actor's own recovery
// instruction never lands in the user-guidance queue.
func TestRecoveryQueueIsSeparateFromSteer(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	act.injectRecovery()

	act.mu.RLock()
	steerLen := len(act.pendingSteer)
	recoveryLen := len(act.pendingRecovery)
	act.mu.RUnlock()

	if steerLen != 0 {
		t.Errorf("recovery landed in the steer queue: %d entries", steerLen)
	}
	if recoveryLen != 1 {
		t.Errorf("recovery queue holds %d, want 1", recoveryLen)
	}

	got := act.drainRecovery()
	if len(got) != 1 || got[0] != StreamInterruptedMessage {
		t.Errorf("drained recovery = %v", got)
	}
	if remaining := act.drainRecovery(); len(remaining) != 0 {
		t.Errorf("second drain returned %v, want nothing", remaining)
	}
}

// TestSteerFor_IdleGuidanceIsAdoptedByTheNextTurn pins that guidance submitted
// while the actor is idle still works, as it did before turn identity existed.
func TestSteerFor_IdleGuidanceIsAdoptedByTheNextTurn(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	if err := act.Steer("typed before the turn started"); err != nil {
		t.Fatalf("idle steer: %v", err)
	}

	h := newQueuedHandle(act)
	got := act.drainSteer(h)
	if len(got) != 1 || got[0] != "typed before the turn started" {
		t.Fatalf("next turn drained %v, want the idle guidance", got)
	}
}

// TestFinishTurn_DropsGuidanceOwnedByTheEndingTurn pins that a turn's leftover
// guidance is removed when it ends. Ownership alone stops it reaching the next
// turn's prompt, but only the drain stops the queue growing for the life of the
// actor.
func TestFinishTurn_DropsGuidanceOwnedByTheEndingTurn(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h := newQueuedHandle(act)
	if err := act.steerFor(h, "arrived too late to be used"); err != nil {
		t.Fatalf("steer: %v", err)
	}

	// finishTurn is what every turn exit path runs.
	act.finishTurn(h, nil)

	act.mu.RLock()
	remaining := len(act.pendingSteer)
	_, stillPending := act.pending[h]
	act.mu.RUnlock()

	if remaining != 0 {
		t.Errorf("turn's leftover guidance survived its end: %d entries", remaining)
	}
	if stillPending {
		t.Error("finished turn is still in the actor's pending set")
	}
}

// TestFinishTurn_LeavesOtherTurnsGuidanceAlone pins that one turn's exit does
// not disturb a queued turn's guidance.
func TestFinishTurn_LeavesOtherTurnsGuidanceAlone(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	ending := newQueuedHandle(act)
	queued := newQueuedHandle(act)

	if err := act.steerFor(ending, "belongs to the ending turn"); err != nil {
		t.Fatalf("steer ending: %v", err)
	}
	if err := act.steerFor(queued, "belongs to the queued turn"); err != nil {
		t.Fatalf("steer queued: %v", err)
	}

	act.finishTurn(ending, nil)

	got := act.drainSteer(queued)
	if len(got) != 1 || got[0] != "belongs to the queued turn" {
		t.Fatalf("queued turn drained %v, want only its own guidance", got)
	}
}

// TestDrainSteer_ConcurrentSubscribeAndDrain exercises the queue under
// concurrent producers and a single consumer, to keep the slice-reuse in
// drainSteer honest under -race.
func TestDrainSteer_ConcurrentSubscribeAndDrain(t *testing.T) {
	act, err := Spawn(Config{Default: TurnConfig{Provider: NewMockProvider()}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer act.Close()

	h := newQueuedHandle(act)

	const producers, each = 8, 50
	done := make(chan struct{})
	for i := 0; i < producers; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < each; j++ {
				_ = act.steerFor(h, "g")
			}
		}()
	}

	total := 0
	for i := 0; i < producers; i++ {
		<-done
	}
	total = len(act.drainSteer(h))
	if total != producers*each {
		t.Fatalf("drained %d, want %d", total, producers*each)
	}
}

var _ = context.Background
