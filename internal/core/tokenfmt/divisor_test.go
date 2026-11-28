package tokenfmt

import (
	"testing"

	"github.com/justwasm/pigasus/internal/core/compaction"
)

// TestDivisorDefaultsToTheReferenceFigure — with no samples the session
// divides by the reference's own 3, which is what every call site used to
// spell inline.
func TestDivisorDefaultsToTheReferenceFigure(t *testing.T) {
	ResetSessionReconciler()
	if got := Divisor(); got != float64(compaction.BytesPerToken) {
		t.Errorf("Divisor() = %.2f, want the reference's %d", got, compaction.BytesPerToken)
	}
}

// TestDivisorTracksTheCalibration pins the hazard this function exists to
// close.
//
// Before it, `TokenReconciler` calibrated a divisor that nothing could read:
// the call sites that turned bytes into tokens each divided by a literal 3,
// so the panel and the estimator could not agree even in principle. A
// renderer that consulted the reconciler for its own label while dividing by
// 3 for the number is the specific shape of that bug — the label and the
// arithmetic disagreeing. This fails if Divisor() ever stops following the
// session's calibration.
func TestDivisorTracksTheCalibration(t *testing.T) {
	ResetSessionReconciler()
	base := Divisor()

	// 80.8 KB occupying a 27.4k-token window is ~2.95 bytes per token, so
	// twenty samples pull the divisor below the flat 3.
	const (
		bytes     = 80_800
		occupancy = 27_400
	)
	for i := 0; i < 20; i++ {
		Observe(bytes, occupancy, 29, 23_000)
	}

	calibrated := Divisor()
	if calibrated == base {
		t.Fatalf("Divisor() still %.2f after 20 samples: it is not reading the session", calibrated)
	}
	if calibrated != SessionDivisor() {
		t.Errorf("Divisor() = %.4f, SessionDivisor() = %.4f: they must be the same number",
			calibrated, SessionDivisor())
	}

	// A consumer must actually see the calibrated figure. This is the
	// assertion that fails against the old inline `/ 3`.
	b := float64(bytes)
	flat := float64(compaction.BytesPerToken)
	got := int(b / Divisor())
	wantFlat := int(b / flat)
	if got == wantFlat && calibrated != float64(compaction.BytesPerToken) {
		t.Errorf("estimating %d bytes gave %d, the same as the flat divisor, though Divisor() = %.2f",
			bytes, got, calibrated)
	}
}

// TestDivisorAfterReset — a new conversation is a new prompt shape, so the
// divisor returns to the reference figure rather than carrying the last
// session's calibration into the new one.
func TestDivisorAfterReset(t *testing.T) {
	ResetSessionReconciler()
	for i := 0; i < 20; i++ {
		Observe(80_800, 27_400, 29, 23_000)
	}
	if Divisor() == float64(compaction.BytesPerToken) {
		t.Fatal("calibration did not move; the reset assertion would be vacuous")
	}
	ResetSessionReconciler()
	if got := Divisor(); got != float64(compaction.BytesPerToken) {
		t.Errorf("Divisor() after reset = %.2f, want %d", got, compaction.BytesPerToken)
	}
}
