package debugpanel

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// performanceFixture contains unequal sample durations plus missing and failed measurements.
func performanceFixture() []wirelog.Record {
	return []wirelog.Record{
		{Seq: 1, Status: 200, Method: "POST", Path: "/model", Duration: 3 * time.Second, FirstToken: time.Second, TTFB: 10 * time.Millisecond, CompletionTokens: 100},
		{Seq: 2, Status: 200, Method: "POST", Path: "/model", Duration: 10 * time.Second, FirstToken: 2 * time.Second, CompletionTokens: 200},
		{Seq: 3, Status: 200, Duration: 5 * time.Second, TTFB: time.Millisecond, CompletionTokens: 9999},
		{Seq: 4, Status: 503, Duration: 7 * time.Second, FirstToken: 6 * time.Second, CompletionTokens: 9999},
		{Seq: 5, Status: 200, Err: "stream interrupted", Duration: 7 * time.Second, FirstToken: 6 * time.Second, CompletionTokens: 9999},
		{Seq: 6, Status: 200, Duration: time.Second, FirstToken: 2 * time.Second, CompletionTokens: 9999},
	}
}

// TestRequestPerformanceUsesObservedOutput checks weighted rates and independent valid sample counts.
func TestRequestPerformanceUsesObservedOutput(t *testing.T) {
	recs := performanceFixture()
	stats := wirelog.ComputePerformance(recs)
	if len(stats.FirstTokens) != 2 || stats.RateSamples != 2 || stats.OutputTokens != 300 || stats.OutputTime != 10*time.Second {
		t.Fatalf("unexpected samples: %+v", stats)
	}
	if got := requestTokenRate(recs[0]); got != 50 {
		t.Fatalf("output rate = %v, want 50", got)
	}
	header := ansi.Strip(strings.Join(RequestHeaderLines(RequestState{Records: recs}), "\n"))
	for _, want := range []string{"TTFT avg 1.50 s", "P50 1.00 s", "P95 2.00 s", "~30.0 tok/s", "weighted (n=2)", "retained process ring", "not conversation-filtered", "not headers"} {
		if !strings.Contains(header, want) {
			t.Errorf("header missing %q:\n%s", want, header)
		}
	}
	facts := requestFacts(recs[0])
	for _, want := range []string{"TTFT", "1.00 s", "~50.0", "provider completion tokens / (took - TTFT)", "first byte", "10 ms"} {
		if !strings.Contains(facts, want) {
			t.Errorf("request facts missing %q:\n%s", want, facts)
		}
	}
}

// TestRequestPerformanceMissingValuesNeverBecomeZero keeps headers, errors and zero intervals out of rates.
func TestRequestPerformanceMissingValuesNeverBecomeZero(t *testing.T) {
	cases := append(performanceFixture()[2:],
		wirelog.Record{Status: 200, Duration: time.Second, FirstToken: time.Second, CompletionTokens: 10},
		wirelog.Record{Status: 200, Duration: 2 * time.Second, FirstToken: time.Second},
	)
	for _, rec := range cases {
		if got := requestTokenRate(rec); got != 0 {
			t.Errorf("unavailable rate = %v for %+v", got, rec)
		}
	}
	stats := wirelog.ComputePerformance(cases)
	if len(stats.FirstTokens) != 2 || stats.RateSamples != 0 {
		t.Fatalf("latency samples incorrectly depend on usage: %+v", stats)
	}
	header := strings.Join(requestPerformanceLines(nil), "\n")
	for _, want := range []string{"TTFT unavailable (0 samples)", "output ~tok/s unavailable (0 samples)"} {
		if !strings.Contains(header, want) {
			t.Errorf("empty performance missing %q: %s", want, header)
		}
	}
	latency, rate := requestPerformanceCells(performanceFixture()[2])
	if latency != "—" || rate != "—" {
		t.Fatalf("header-only record invented measurements: %q, %q", latency, rate)
	}
}

// TestRequestPerformanceFrameAndReader checks actual rows, bounded frames and the narrow-terminal fallback.
func TestRequestPerformanceFrameAndReader(t *testing.T) {
	for _, width := range []int{40, 60, 79, 80, 99, 100, 110, 140, 160} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			rec := performanceFixture()[0]
			rec.Seq = 123456
			p := New(Seams{
				Width: func() int { return width }, Height: func() int { return 24 },
				Requests: func() RequestState { return RequestState{Records: []wirelog.Record{rec}} },
			})
			p.SetView(ViewRequests)
			lines := p.Lines()
			if len(lines) > 24 {
				t.Fatalf("frame overflowed: %d rows", len(lines))
			}
			for _, line := range lines {
				if strings.ContainsAny(ansi.Strip(line), "\r\n\t") || ansi.StringWidth(line) > width {
					t.Fatalf("frame row overflow at width %d: %q", width, line)
				}
			}
			row := ansi.Strip(p.requests.flattened()[0].Text)
			if ansi.StringWidth(row)+reqRowPrefix > width {
				t.Fatalf("request row overflows width %d: %s", width, row)
			}
			if width >= 80 && (!strings.Contains(row, "1.00 s") || !strings.Contains(row, "~50.0")) {
				t.Fatalf("request row hides performance: %s", row)
			}
			if width >= 80 {
				// The rendered frame, not the raw row, is what the reader sees:
				// the fold list's four-cell prefix is part of the width budget.
				frame := ansi.Strip(strings.Join(lines, "\n"))
				if !strings.Contains(frame, "~50.0") || strings.Contains(frame, "~5…") {
					t.Fatalf("rendered frame clipped the rate at width %d:\n%s", width, frame)
				}
			}
			if width == 140 {
				p.HandleKey(tea.Key{Code: tea.KeyEnter})
				frame := ansi.Strip(strings.Join(p.Lines(), "\n"))
				for _, want := range []string{"TTFT", "~50.0", "first model output", "approximate"} {
					if !strings.Contains(frame, want) {
						t.Errorf("reader missing %q:\n%s", want, frame)
					}
				}
			}
		})
	}
}

// TestRequestPerformanceQuantilesUseNearestRank pins tail latency without changing source order.
func TestRequestPerformanceQuantilesUseNearestRank(t *testing.T) {
	var recs []wirelog.Record
	for i := 20; i > 0; i-- {
		recs = append(recs, wirelog.Record{Status: 200, FirstToken: time.Duration(i) * time.Millisecond, Duration: time.Second})
	}
	stats := wirelog.ComputePerformance(recs)
	if stats.Percentile(.5) != 10*time.Millisecond || stats.Percentile(.95) != 19*time.Millisecond {
		t.Fatalf("wrong nearest-rank quantiles: P50=%v P95=%v", stats.Percentile(.5), stats.Percentile(.95))
	}
	if recs[0].FirstToken != 20*time.Millisecond {
		t.Fatal("statistics reordered source history")
	}
}

// TestRequestPerformanceColumnsAlign keeps metrics under their heading despite endpoint lengths.
func TestRequestPerformanceColumnsAlign(t *testing.T) {
	st := RequestState{Width: 100, Records: performanceFixture()[:2]}
	st.Records[0].Path = "/a"
	st.Records[1].Path = "/a/longer/model/endpoint"
	rows := RequestRows(st)
	head := RequestHeaderLines(st)
	columns := ansi.Strip(head[len(head)-1])
	for _, row := range rows {
		plain := "    " + ansi.Strip(row.Text)
		start := strings.Index(columns, "~tok/s") + len("~tok/s") - reqRateWidth
		if got := strings.TrimSpace(plain[start : start+reqRateWidth]); got != "~50.0" && got != "~25.0" {
			t.Fatalf("rate is not in its heading's column: %q\n%q", columns, plain)
		}
	}
	fast := wirelog.Record{Status: 200, FirstToken: time.Second, Duration: time.Second + time.Nanosecond, CompletionTokens: 1_000_000}
	_, rate := requestPerformanceCells(fast)
	if len(rate) > reqRateWidth {
		t.Fatalf("high rate overflowed its fixed-width cell: %q", rate)
	}
}

// frameCells cuts a display-cell range out of an already unstyled line.
func frameCells(line string, start, width int) string {
	before := ansi.Truncate(line, start, "")
	return strings.TrimPrefix(ansi.Truncate(line, start+width, ""), before)
}

// TestRequestPerformanceFrameAlignmentWithMissingValues renders the real
// frame: a missing measurement is one cell but three bytes, and padding by
// byte length shifted every later cell left on such a row.
func TestRequestPerformanceFrameAlignmentWithMissingValues(t *testing.T) {
	recs := []wirelog.Record{
		{Seq: 1, Method: "POST", Path: "/model", Status: 200, Duration: 3 * time.Second,
			FirstToken: time.Second, PromptTokens: 1234, CompletionTokens: 100},
		{Seq: 2, Method: "POST", Path: "/model", Status: 200, Duration: 4 * time.Second,
			CompletionTokens: 100},
	}
	p := New(Seams{
		Width: func() int { return 100 }, Height: func() int { return 24 },
		Requests: func() RequestState { return RequestState{Records: recs} },
	})
	p.SetView(ViewRequests)
	logs := p.Lines()
	plain := make([]string, len(logs))
	for i, line := range logs {
		plain[i] = ansi.Strip(line)
	}
	var columns, first, second string
	for _, line := range plain {
		switch {
		case strings.Contains(line, "~tok/s"):
			columns = line
		case strings.Contains(line, "#1"):
			first = line
		case strings.Contains(line, "#2"):
			second = line
		}
	}
	if columns == "" || first == "" || second == "" {
		t.Fatalf("frame missing table rows:\n%s", strings.Join(plain, "\n"))
	}
	rateAt := ansi.StringWidth(columns[:strings.Index(columns, "~tok/s")])
	inAt := ansi.StringWidth(columns[:strings.Index(columns, "in tok")])
	for _, tc := range []struct {
		row         string
		rate, input string
	}{
		{first, "~50.0", "1.2 K"},
		{second, "—", "—"},
	} {
		if got := strings.TrimSpace(frameCells(tc.row, rateAt, reqRateWidth)); got != tc.rate {
			t.Errorf("rate cell = %q, want %q in %q", got, tc.rate, tc.row)
		}
		if got := strings.TrimSpace(frameCells(tc.row, inAt, reqTokenWidth)); got != tc.input {
			t.Errorf("input cell = %q, want %q in %q", got, tc.input, tc.row)
		}
	}
}

// TestRequestHeaderFitsShortTerminal keeps the frame inside the terminal:
// a six-row header used to clip the view bar at heights that fitted before.
func TestRequestHeaderFitsShortTerminal(t *testing.T) {
	rec := performanceFixture()[0]
	for _, height := range []int{8, 9, 10, 11, 12, 24} {
		t.Run(strconv.Itoa(height), func(t *testing.T) {
			p := New(Seams{
				Width: func() int { return 100 }, Height: func() int { return height },
				Requests: func() RequestState { return RequestState{Records: []wirelog.Record{rec}} },
			})
			p.SetView(ViewRequests)
			lines := p.Lines()
			if len(lines) > height {
				t.Fatalf("frame is %d rows for height %d", len(lines), height)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > 100 {
					t.Fatalf("row overflows width: %q", line)
				}
			}
			plain := ansi.Strip(strings.Join(lines, "\n"))
			if !strings.Contains(strings.Split(plain, "\n")[0], "Requests") {
				t.Fatalf("view bar was clipped at height %d:\n%s", height, plain)
			}
			if got, want := strings.Contains(plain, "~tok/s"), height >= 9; got != want {
				t.Errorf("at height %d column heading present = %v, want %v", height, got, want)
			}
			if got, want := strings.Contains(plain, "TTFT avg"), height >= 12; got != want {
				t.Errorf("at height %d performance summary present = %v, want %v", height, got, want)
			}
		})
	}
}

// TestRequestPerformanceRefreshesOnCompletedExchange prevents stale header and row metrics.
func TestRequestPerformanceRefreshesOnCompletedExchange(t *testing.T) {
	recs := performanceFixture()[:1]
	p := New(Seams{
		Width: func() int { return 140 }, Height: func() int { return 24 },
		Requests: func() RequestState { return RequestState{Records: recs} },
	})
	p.SetView(ViewRequests)
	first := ansi.Strip(strings.Join(p.Lines(), "\n"))
	if !strings.Contains(first, "weighted (n=1)") || !strings.Contains(first, "~50.0 tok/s") {
		t.Fatalf("initial performance missing:\n%s", first)
	}
	recs = performanceFixture()[:2]
	second := ansi.Strip(strings.Join(p.Lines(), "\n"))
	for _, want := range []string{"weighted (n=2)", "~30.0 tok/s", "#2", "~25.0"} {
		if !strings.Contains(second, want) {
			t.Errorf("new completed exchange did not refresh %q:\n%s", want, second)
		}
	}
}

// TestRequestUsageColumnsUseProviderCounts keeps billed usage distinct from prompt estimates.
func TestRequestUsageColumnsUseProviderCounts(t *testing.T) {
	st := RequestState{Width: 140, Records: []wirelog.Record{{
		Seq: 1, Method: "POST", Status: 200, Path: "/responses",
		PromptTokens: 12345, CompletionTokens: 678, TotalTokens: 13023,
	}}}
	row := ansi.Strip(RequestRows(st)[0].Text)
	for _, want := range []string{"12.3 K", "678"} {
		if !strings.Contains(row, want) {
			t.Errorf("request row missing usage %q: %s", want, row)
		}
	}
	head := ansi.Strip(strings.Join(RequestHeaderLines(st), "\n"))
	for _, want := range []string{"in tok", "out tok"} {
		if !strings.Contains(head, want) {
			t.Errorf("usage heading missing %q:\n%s", want, head)
		}
	}
	facts := requestFacts(st.Records[0])
	for _, want := range []string{"12345 prompt", "678 completion", "13023 total", "provider-reported"} {
		if !strings.Contains(facts, want) {
			t.Errorf("exact usage missing %q:\n%s", want, facts)
		}
	}
	for _, count := range []int{0, -1} {
		if got := requestTokenCount(count); got != "—" {
			t.Errorf("unavailable usage formatted as %q", got)
		}
	}
	if got := requestTokenCount(int(^uint(0) >> 1)); len(got) > reqTokenWidth {
		t.Fatalf("large token count overflowed its column: %q", got)
	}
	missing := requestFacts(wirelog.Record{RequestBytes: 99999})
	if !strings.Contains(missing, "provider usage unavailable") || strings.Contains(missing, "0 prompt") {
		t.Fatalf("missing usage was estimated or shown as zero:\n%s", missing)
	}
	onlyTotal := requestFacts(wirelog.Record{TotalTokens: 456})
	if !strings.Contains(onlyTotal, "— prompt · — completion · 456 total") {
		t.Fatalf("total-only report was lost or invented splits:\n%s", onlyTotal)
	}
}
