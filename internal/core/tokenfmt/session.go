package tokenfmt

import (
	"sync"

	"github.com/justwasm/pigasus/internal/core/compaction"
)

// The session's reconciler.
//
// TokenReconciler had no caller: it was written, unit-tested, and then never
// wired, so every byte-per-token estimate in the tree stayed pinned at the
// reference's flat divisor of 3 and nobody could tell how far off it was.
//
// It is wired now, and the cache work is what made it correct. The
// reconciler calibrates its divisor from `charCount / reportedInput`, and
// `reportedInput` used to be the provider's *billed* prompt — which, for a
// cache-heavy session, is a fraction of what actually occupied the window.
// Calibrating against it would have taught the estimator to under-report by
// the cache-hit ratio, turning a 3-bytes-per-token guess into a
// 19-bytes-per-token one. Callers pass occupancy (prompt + cache reads), not
// the billed figure; see Observe.
var (
	sessionMu         sync.Mutex
	sessionReconciler = NewTokenReconciler(0)
)

// Observe records one turn's estimate against the provider's report and
// returns the alignment.
//
// charCount is the number of bytes the estimate was computed from (the
// request body, typically). reportedInput must be *occupancy* — the prompt
// plus any cache reads the provider reported — not the billed prompt.
// reportedOutput and reportedCached are recorded for the session totals.
//
// A zero reportedInput is not an observation: a turn that reported no usage
// (a cancelled turn, a transport that does not send usage metadata) says
// nothing about the tokenizer, and folding it in would drag the calibration
// toward whatever divisor the caller happened to use.
func Observe(charCount, reportedInput, reportedOutput, reportedCached int) TokenAlignment {
	if charCount <= 0 || reportedInput <= 0 {
		return TokenAlignment{}
	}
	sessionMu.Lock()
	r := sessionReconciler
	sessionMu.Unlock()

	align := r.Align(r.Estimate(charCount), reportedInput, reportedOutput, reportedCached)
	r.Calibrate(charCount, reportedInput)
	return align
}

// SessionAlignment returns the running totals without recording a sample.
func SessionAlignment() (est, actual, cache, output int, driftRatio float64) {
	sessionMu.Lock()
	r := sessionReconciler
	sessionMu.Unlock()
	return r.CumulativeStats()
}

// SessionDivisor returns the divisor the estimator is currently using:
// the reference's 3, adjusted by what the provider has actually reported.
//
// This is the number a reader needs to judge an estimate. A divisor far from
// 3 means the wire and the provider disagree about how big the prompt is,
// and the estimate row is the only place that shows up.
func SessionDivisor() float64 {
	sessionMu.Lock()
	r := sessionReconciler
	sessionMu.Unlock()
	return r.CurrentDivisor()
}

// Divisor is the divisor every byte-based estimate in the tree should be
// using: the session's calibrated value when there is one, the reference's
// flat figure otherwise.
//
// This is the number that used to be unreachable. The reconciler calibrated
// a divisor from what the provider reported, but the call sites that
// consumed estimates each spelled 3 inline, so nothing could ever observe
// the calibration — the panel and the estimator could not agree even in
// principle. One function owns it now; /debug prints it, and its own
// fallback is this constant rather than a second copy of 3.
func Divisor() float64 {
	if d := SessionDivisor(); d > 0 {
		return d
	}
	// The uncalibrated fallback is the reference's own figure —
	// jetski/tokenizer's EstimateTokenCounter runs at three bytes per
	// token, the arithmetic behind /context. It is read from compaction
	// rather than spelled again so the tree holds one 3, not two.
	return float64(compaction.BytesPerToken)
}

// ResetSessionReconciler starts a new session's calibration from scratch.
//
// A new conversation is a new prompt shape — different rules, different
// skills, a different model — so the previous session's calibration is not
// evidence about this one.
func ResetSessionReconciler() {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	sessionReconciler = NewTokenReconciler(0)
}
