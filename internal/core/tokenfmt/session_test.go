package tokenfmt

import (
	"math"
	"testing"
)

// TestObserveCalibratesAgainstOccupancy pins the bug this wiring exists to
// avoid.
//
// The reconciler calibrates its divisor from charCount/reportedInput. If the
// caller passes the provider's *billed* prompt for a cache-heavy session, the
// divisor is dragged toward 19 bytes per token and every later estimate is
// wrong by the cache-hit ratio. Passed occupancy, the same session calibrates
// back toward 3.
func TestObserveCalibratesAgainstOccupancy(t *testing.T) {
	ResetSessionReconciler()

	// A real shape: 80.8 KB of request body, 27.4k tokens occupying the
	// window, 23k of which came from cache.
	const (
		bytes     = 80_800
		occupancy = 27_400
		cached    = 23_000
	)
	for i := 0; i < 20; i++ {
		Observe(bytes, occupancy, 29, cached)
	}

	divisor := SessionDivisor()
	if math.Abs(divisor-2.95) > 0.2 {
		t.Errorf("divisor after 20 occupancy samples = %.2f, want ~2.95 (80000/27400)", divisor)
	}

	// The billed figure would have produced a divisor near 18.4. Pin that
	// the estimator is nowhere near it: this is the failure the cache
	// work removed.
	if divisor > 6 {
		t.Errorf("divisor = %.2f, want a text-like value; the estimator was calibrated against the billed prompt, not occupancy", divisor)
	}
}

// TestObserveIgnoresUnreportedTurns — a turn that reported no usage says
// nothing about the tokenizer, and folding it in would drag the calibration
// toward whatever divisor the caller used.
func TestObserveIgnoresUnreportedTurns(t *testing.T) {
	ResetSessionReconciler()
	Observe(80_800, 27_400, 29, 23_000)
	before := SessionDivisor()

	align := Observe(80_800, 0, 0, 0)
	if align.EstimatedTokens != 0 {
		t.Errorf("an unreported turn produced an alignment: %+v", align)
	}
	if after := SessionDivisor(); after != before {
		t.Errorf("divisor moved from %.3f to %.3f on an unreported turn", before, after)
	}
}

// TestSessionAlignmentAccumulates — the running totals are what a session
// summary reads.
func TestSessionAlignmentAccumulates(t *testing.T) {
	ResetSessionReconciler()
	Observe(80_800, 27_400, 29, 23_000)
	Observe(80_800, 27_400, 31, 23_000)

	_, actual, cache, output, _ := SessionAlignment()
	if actual != 54_800 {
		t.Errorf("actual = %d, want 54800", actual)
	}
	if cache != 46_000 {
		t.Errorf("cache = %d, want 46000", cache)
	}
	if output != 60 {
		t.Errorf("output = %d, want 60", output)
	}
}

// TestResetSessionReconcilerStartsClean — a new conversation is a new prompt
// shape, so the old calibration is not evidence about it.
func TestResetSessionReconcilerStartsClean(t *testing.T) {
	ResetSessionReconciler()
	Observe(80_800, 27_400, 29, 23_000)
	if SessionDivisor() == 3.0 {
		t.Skip("calibration did not move; the reset assertion below would be vacuous")
	}
	ResetSessionReconciler()
	if d := SessionDivisor(); d != 3.0 {
		t.Errorf("divisor after reset = %.3f, want the base 3.0", d)
	}
}
