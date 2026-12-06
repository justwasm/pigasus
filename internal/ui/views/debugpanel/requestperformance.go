package debugpanel

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// requestPerformance contains only successful exchanges with observed output timing.
type requestPerformance struct {
	firstTokens  []time.Duration
	totalFirst   time.Duration
	outputTokens int64
	outputTime   time.Duration
	rateSamples  int
}

// requestFirstToken validates a successful exchange's observed first-output time.
func requestFirstToken(r wirelog.Record) time.Duration {
	if !r.OK() || r.Err != "" || r.FirstToken <= 0 || r.Duration < r.FirstToken {
		return 0
	}
	return r.FirstToken
}

// requestOutputTime returns the observed post-first-output interval, not header latency.
func requestOutputTime(r wirelog.Record) time.Duration {
	if requestFirstToken(r) == 0 {
		return 0
	}
	return r.Duration - r.FirstToken
}

// requestTokenRate estimates provider-reported output tokens per post-first-output second.
func requestTokenRate(r wirelog.Record) float64 {
	elapsed := requestOutputTime(r)
	if elapsed <= 0 || r.CompletionTokens <= 0 {
		return 0
	}
	return float64(r.CompletionTokens) / elapsed.Seconds()
}

// collectRequestPerformance excludes missing timings and failed exchanges independently of usage.
func collectRequestPerformance(recs []wirelog.Record) requestPerformance {
	var stats requestPerformance
	for _, r := range recs {
		first := requestFirstToken(r)
		if first == 0 {
			continue
		}
		stats.firstTokens = append(stats.firstTokens, first)
		stats.totalFirst += first
		if requestTokenRate(r) > 0 {
			stats.outputTokens += int64(r.CompletionTokens)
			stats.outputTime += requestOutputTime(r)
			stats.rateSamples++
		}
	}
	sort.Slice(stats.firstTokens, func(i, j int) bool { return stats.firstTokens[i] < stats.firstTokens[j] })
	return stats
}

// percentile uses nearest rank so a small sample's slowest request remains visible at P95.
func (s requestPerformance) percentile(p float64) time.Duration {
	if len(s.firstTokens) == 0 {
		return 0
	}
	return s.firstTokens[int(math.Ceil(p*float64(len(s.firstTokens))))-1]
}

// requestPerformanceLines describes sample counts and the exact retained-history scope.
func requestPerformanceLines(recs []wirelog.Record) []string {
	stats := collectRequestPerformance(recs)
	latency := "TTFT unavailable (0 samples)"
	if n := len(stats.firstTokens); n > 0 {
		latency = fmt.Sprintf("TTFT avg %s · P50 %s · P95 %s (n=%d)",
			formatDuration(stats.totalFirst/time.Duration(n)), formatDuration(stats.percentile(.5)), formatDuration(stats.percentile(.95)), n)
	}
	rate := "output ~tok/s unavailable (0 samples)"
	if stats.rateSamples > 0 {
		rate = fmt.Sprintf("output ~%.1f tok/s · weighted (n=%d)", float64(stats.outputTokens)/stats.outputTime.Seconds(), stats.rateSamples)
	}
	return []string{
		latency,
		rate,
		"retained process ring · not conversation-filtered; TTFT = first model output (not headers)",
	}
}

// requestPerformanceCells renders unavailable measurements explicitly instead of as zero.
func requestPerformanceCells(r wirelog.Record) (string, string) {
	latency, rate := "—", "—"
	if first := requestFirstToken(r); first > 0 {
		latency = formatDuration(first)
	}
	if value := requestTokenRate(r); value > 0 {
		rate = fmt.Sprintf("~%.1f", value)
		if len(rate) > reqRateWidth {
			rate = fmt.Sprintf("~%.2g", value)
		}
	}
	return latency, rate
}
