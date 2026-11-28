package contextpanel

import (
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/core/compaction"
	"github.com/justwasm/pigasus/internal/core/tokenfmt"
)

// TestRowsAndNoteShareOneDivisor pins the end-to-end wiring: the number the
// note prints is the number the rows divided by.
//
// The /context panel used to have three answers to one question. The rows
// divided by an inline 3, the note (once it existed) would have printed the
// reference constant, and tokenfmt.TokenReconciler calibrated a fourth from
// what the provider reported — a figure no renderer could read. A note that
// says "3 bytes/token" above numbers computed with 2.0 is the same defect
// the note exists to prevent, one level up.
func TestRowsAndNoteShareOneDivisor(t *testing.T) {
	tokenfmt.ResetSessionReconciler()

	if got := divisorLabel(tokenfmt.Divisor()); got != "3" {
		t.Errorf("uncalibrated label = %q, want \"3\"", got)
	}

	// Calibrate the session to ~2.95 bytes/token.
	for i := 0; i < 20; i++ {
		tokenfmt.Observe(80_800, 27_400, 29, 23_000)
	}
	d := tokenfmt.Divisor()
	if d == float64(compaction.BytesPerToken) {
		t.Skip("calibration did not move; the assertion below would be vacuous")
	}

	label := divisorLabel(d)
	if !strings.Contains(estimateNoteRow().Text, label) {
		t.Errorf("note = %q, want it to print the calibrated divisor %q",
			stripSGR(estimateNoteRow().Text), label)
	}
	if strings.Contains(label, "3") && label == "3" {
		t.Errorf("label = %q, want the calibrated figure, not the flat reference 3", label)
	}

	// The estimate the rows would compute must follow the same divisor.
	const rawJSON = 300_000
	got := ToolTokenEstimateFromBytes(make([]byte, rawJSON))
	want := int(float64(rawJSON) / d)
	if got != want {
		t.Errorf("ToolTokenEstimateFromBytes(%d) = %d, want %d (divisor %.2f)", rawJSON, got, want, d)
	}

	tokenfmt.ResetSessionReconciler()
}

// TestDivisorLabel pins the note's number format: whole divisors read as an
// integer, calibrated ones to one decimal.
func TestDivisorLabel(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{3, "3"},
		{2.9512, "3.0"},
		{2.0, "2"},
		{2.4, "2.4"},
	}
	for _, c := range cases {
		if got := divisorLabel(c.in); got != c.want {
			t.Errorf("divisorLabel(%.4f) = %q, want %q", c.in, got, c.want)
		}
	}
}
