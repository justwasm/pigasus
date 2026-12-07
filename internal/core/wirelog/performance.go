package wirelog

import (
	"math"
	"sort"
	"time"
)

// Performance contains valid timing samples from a retained process ring.
type Performance struct {
	FirstTokens  []time.Duration
	TotalFirst   time.Duration
	OutputTokens int64
	OutputTime   time.Duration
	RateSamples  int
}

// FirstOutput validates a successful exchange's observed first model output.
func FirstOutput(r Record) time.Duration {
	if !r.OK() || r.Err != "" || r.FirstToken <= 0 || r.Duration < r.FirstToken {
		return 0
	}
	return r.FirstToken
}

// OutputTime returns the observed interval after first model output.
func OutputTime(r Record) time.Duration {
	if FirstOutput(r) == 0 {
		return 0
	}
	return r.Duration - r.FirstToken
}

// TokenRate estimates reported completion tokens per post-first-output second.
func TokenRate(r Record) float64 {
	elapsed := OutputTime(r)
	if elapsed <= 0 || r.CompletionTokens <= 0 {
		return 0
	}
	return float64(r.CompletionTokens) / elapsed.Seconds()
}

// ComputePerformance excludes failed exchanges and unavailable measurements.
func ComputePerformance(recs []Record) Performance {
	var s Performance
	for _, r := range recs {
		first := FirstOutput(r)
		if first == 0 {
			continue
		}
		s.FirstTokens = append(s.FirstTokens, first)
		s.TotalFirst += first
		if TokenRate(r) > 0 {
			s.OutputTokens += int64(r.CompletionTokens)
			s.OutputTime += OutputTime(r)
			s.RateSamples++
		}
	}
	sort.Slice(s.FirstTokens, func(i, j int) bool { return s.FirstTokens[i] < s.FirstTokens[j] })
	return s
}

// Percentile uses nearest rank; unavailable samples return zero.
func (s Performance) Percentile(p float64) time.Duration {
	if len(s.FirstTokens) == 0 || p <= 0 || p > 1 || math.IsNaN(p) {
		return 0
	}
	return s.FirstTokens[int(math.Ceil(p*float64(len(s.FirstTokens))))-1]
}
