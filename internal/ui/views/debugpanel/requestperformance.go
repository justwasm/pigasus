package debugpanel

import (
	"fmt"
	"time"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// requestFirstToken returns shared validated output timing.
func requestFirstToken(r wirelog.Record) time.Duration { return wirelog.FirstOutput(r) }

// requestOutputTime returns the shared post-first-output interval.
func requestOutputTime(r wirelog.Record) time.Duration { return wirelog.OutputTime(r) }

// requestTokenRate returns shared provider output throughput.
func requestTokenRate(r wirelog.Record) float64 { return wirelog.TokenRate(r) }

// requestPerformanceLines describes sample counts and the exact retained-history scope.
func requestPerformanceLines(recs []wirelog.Record) []string {
	stats := wirelog.ComputePerformance(recs)
	latency := "TTFT unavailable (0 samples)"
	if n := len(stats.FirstTokens); n > 0 {
		latency = fmt.Sprintf("TTFT avg %s · P50 %s · P95 %s (n=%d)",
			formatDuration(stats.TotalFirst/time.Duration(n)), formatDuration(stats.Percentile(.5)), formatDuration(stats.Percentile(.95)), n)
	}
	rate := "output ~tok/s unavailable (0 samples)"
	if stats.RateSamples > 0 {
		rate = fmt.Sprintf("output ~%.1f tok/s · weighted (n=%d)", float64(stats.OutputTokens)/stats.OutputTime.Seconds(), stats.RateSamples)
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
