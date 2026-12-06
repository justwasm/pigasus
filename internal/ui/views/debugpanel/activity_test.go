package debugpanel

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// activityFixture uses unequal windows so one count cannot substitute for another.
func activityFixture() (ContextState, RequestState, WireState) {
	records := []wirelog.Record{
		{Seq: 1, Status: 200},
		{Seq: 2, Status: 400},
		{Seq: 3, Status: 200, Err: "synthetic read failure"},
		{Seq: 4, Status: 200, ResponseBody: `{"error":{"message":"synthetic provider text"}}`},
	}
	ctx := ContextState{
		Model: "synthetic-model", Activity: &ClientActivity{UserInputs: 3, ModelReplies: 7},
		Requests: records, Messages: 12, LastPromptTokens: 100, LastCompletionTokens: 20, WindowTokens: 1000,
	}
	wire := WireState{
		Messages: []WireMessage{{}, {}, {}},
		LatestRequest: &wirelog.Record{
			Seq: 4, RequestTruncated: true, RequestBody: "not JSON and not used for counts",
			PayloadStats: wirelog.PayloadStats{Protocol: "responses", InputItems: 9, Messages: 3, FunctionCalls: 3, FunctionCallOutputs: 3},
		},
	}
	return ctx, RequestState{Records: records}, wire
}

// TestClientActivityFactsExposeIndependentWindows verifies each counting scope.
func TestClientActivityFactsExposeIndependentWindows(t *testing.T) {
	ctx, _, _ := activityFixture()
	want := map[string]string{
		"trajectory-window": "convstore loaded trajectory",
		"http-window":       "wirelog current-process ring",
		"user-inputs":       "3 user input record(s)",
		"model-steps":       "7 stored reply record(s)",
		"http-counts":       "4 request(s) · 2 failed",
	}
	for key, value := range want {
		fact := factFor(t, ctx, key)
		if fact.Value != value || fact.Source != sourceMeasured {
			t.Errorf("%s: value/source=%q/%q, want %q/%q", key, fact.Value, fact.Source, value, sourceMeasured)
		}
		if !strings.Contains(fact.Detail, "Client observed") {
			t.Errorf("%s: missing client provenance", key)
		}
	}
	body := ContextBody("ctx/trajectory-window", ctx)
	var details strings.Builder
	for _, part := range body.Parts {
		details.WriteString(part.Text)
	}
	for _, want := range []string{"not filtered to this conversation", "in-flight", "remaining capacity"} {
		if !strings.Contains(details.String(), want) {
			t.Errorf("count-window reader lost caveat %q", want)
		}
	}
}

// TestDebugMetricsAreVisibleInRenderedFrames checks the actual ANSI-rendered surface.
func TestDebugMetricsAreVisibleInRenderedFrames(t *testing.T) {
	ctx, req, wire := activityFixture()
	cases := []struct {
		view View
		want []string
	}{
		{ViewSummary, []string{
			"3 user input record(s)", "7 stored reply record(s)", "4 request(s) · 2 failed",
			"convstore loaded trajectory", "wirelog current-process ring", "client observed", "provider-reported",
		}},
		{ViewContext, []string{
			"3 user input record(s)", "7 stored reply record(s)", "4 request(s) · 2 failed",
			"convstore loaded trajectory", "wirelog current-process ring", "client observed", "provider-reported",
		}},
		{ViewWire, []string{
			"host/history message count: 3", "Responses input[]: 9 items", "client observed",
			"message=3", "function_call=3", "function_call_output=3", "not conversation-filtered",
		}},
	}
	for _, tc := range cases {
		p := New(Seams{
			Context: func() ContextState { return ctx }, Requests: func() RequestState { return req },
			Wire: func() WireState { return wire }, Width: func() int { return 140 }, Height: func() int { return 60 },
		})
		p.SetView(tc.view)
		frame := ansi.Strip(strings.Join(p.Lines(), "\n"))
		for _, want := range tc.want {
			if !strings.Contains(frame, want) {
				t.Errorf("view=%v: rendered frame missing %q:\n%s", tc.view, want, frame)
			}
		}
		if strings.Contains(frame, "not JSON") {
			t.Errorf("view=%v: metrics leaked request body", tc.view)
		}
	}
}

// TestDebugMetricsFramesRespectBothDimensions checks narrow and short frames.
func TestDebugMetricsFramesRespectBothDimensions(t *testing.T) {
	ctx, req, wire := activityFixture()
	for _, view := range []View{ViewSummary, ViewContext, ViewWire} {
		for _, width := range []int{40, 60, 80, 100, 140} {
			for _, height := range []int{14, 24, 60} {
				p := New(Seams{
					Context: func() ContextState { return ctx }, Requests: func() RequestState { return req },
					Wire: func() WireState { return wire }, Width: func() int { return width }, Height: func() int { return height },
				})
				p.SetView(view)
				frame := p.Lines()
				if len(frame) != height {
					t.Errorf("view=%v %dx%d: height=%d", view, width, height, len(frame))
				}
				for _, line := range frame {
					if got := ansi.StringWidth(line); got > width {
						t.Errorf("view=%v %dx%d: line width=%d", view, width, height, got)
					}
				}
			}
		}
	}
}

// TestWireMetricsNeverReparseBodyOrUseOlderResponsesCounts rejects invented counts.
func TestWireMetricsNeverReparseBodyOrUseOlderResponsesCounts(t *testing.T) {
	for _, latest := range []*wirelog.Record{
		nil,
		{Seq: 9, RequestBody: `{"input":[{"type":"message"}]}`},
		{Seq: 10, PayloadStats: wirelog.PayloadStats{Protocol: "openai"}},
	} {
		head := ansi.Strip(strings.Join(WireHeaderLines(WireState{LatestRequest: latest}), "\n"))
		if strings.Contains(head, "message=") || strings.Contains(head, "input[]: 1") {
			t.Errorf("invented Responses counts without builder metadata: %s", head)
		}
	}
	facts := requestFacts(wirelog.Record{
		PayloadStats: wirelog.PayloadStats{Protocol: "responses", InputItems: 5, Messages: 1, FunctionCalls: 2, FunctionCallOutputs: 2},
		PromptTokens: 100,
	})
	for _, want := range []string{"input[]", "5 items", "function_call=2", "function_call_output=2", "client observed", "provider-reported"} {
		if !strings.Contains(facts, want) {
			t.Errorf("request facts missing %q", want)
		}
	}
}

// TestSummaryEmptyRingIsNotHealthy avoids claiming health from absent records.
func TestSummaryEmptyRingIsNotHealthy(t *testing.T) {
	head := ansi.Strip(strings.Join(SummaryHeaderLines(ContextState{}, RequestState{}), "\n"))
	if strings.Contains(head, "Health: OK") || !strings.Contains(head, "no retained exchanges") {
		t.Errorf("empty process ring claims health: %q", head)
	}
}

// TestContextMetricsRefreshWhenOldCacheInputsStayEqual checks the visible
// values, not just the newly supplied state, across retained-ring eviction.
func TestContextMetricsRefreshWhenOldCacheInputsStayEqual(t *testing.T) {
	ctx, _, _ := activityFixture()
	p := New(Seams{
		Context: func() ContextState { return ctx }, Width: func() int { return 140 }, Height: func() int { return 60 },
	})
	p.SetView(ViewContext)
	before := ansi.Strip(strings.Join(p.Lines(), "\n"))
	if !strings.Contains(before, "7 stored reply record(s)") || !strings.Contains(before, "4 request(s) · 2 failed") {
		t.Fatalf("initial counts missing:\n%s", before)
	}
	ctx.Activity = &ClientActivity{UserInputs: 4, ModelReplies: 8}
	ctx.Requests = []wirelog.Record{{Seq: 5, Status: 200}, {Seq: 6, Status: 200}, {Seq: 7, Status: 200}, {Seq: 8, Status: 200}}
	ctx.LastCachedTokens = 50
	after := ansi.Strip(strings.Join(p.Lines(), "\n"))
	for _, want := range []string{"4 user input record(s)", "8 stored reply record(s)", "4 request(s) · 0 failed"} {
		if !strings.Contains(after, want) {
			t.Errorf("refreshed context missing %q:\n%s", want, after)
		}
	}
	if strings.Contains(after, "7 stored reply record(s)") || strings.Contains(after, "4 request(s) · 2 failed") {
		t.Errorf("context retained stale counters:\n%s", after)
	}
}

// TestProviderErrorReportDoesNotReplaceBuilderCounts keeps quoted upstream
// diagnostics separate from the local serializer's independent measurement.
func TestProviderErrorReportDoesNotReplaceBuilderCounts(t *testing.T) {
	for _, status := range []int{200, 400} {
		r := wirelog.Record{
			Status: status, PayloadStats: wirelog.PayloadStats{Protocol: "responses", InputItems: 7, Messages: 7},
			ResponseBody: `{"error":{"message":"This conversation has reached 100 model turns; reported input items: 12"}}`,
		}
		body := RequestsBody(r)
		var all strings.Builder
		for _, part := range body.Parts {
			all.WriteString(part.Label + "\n" + part.Text + "\n")
		}
		for _, want := range []string{"7 items", "client observed", "response body · provider-reported", "reported input items: 12"} {
			if !strings.Contains(all.String(), want) {
				t.Errorf("status=%d: reader lost %q:\n%s", status, want, all.String())
			}
		}
		if r.PayloadStats.InputItems != 7 {
			t.Fatal("provider report changed the measured item count")
		}
	}
}
