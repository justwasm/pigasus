package wirelog

import (
	"context"
	"testing"
)

// TestPayloadStatsAddResponsesInput checks wire-type partitions without guessing unknown items.
func TestPayloadStatsAddResponsesInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		types []string
		want  PayloadStats
	}{
		{"empty", nil, PayloadStats{Protocol: "responses"}},
		{"messages", []string{"message", "message"}, PayloadStats{Protocol: "responses", InputItems: 2, Messages: 2}},
		{"function calls", []string{"function_call", "function_call"}, PayloadStats{Protocol: "responses", InputItems: 2, FunctionCalls: 2}},
		{"function outputs", []string{"function_call_output", "function_call_output"}, PayloadStats{Protocol: "responses", InputItems: 2, FunctionCallOutputs: 2}},
		{"mixed and unknown", []string{"message", "function_call", "function_call_output", "reasoning", ""}, PayloadStats{Protocol: "responses", InputItems: 5, Messages: 1, FunctionCalls: 1, FunctionCallOutputs: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := PayloadStats{Protocol: "responses"}
			for _, itemType := range tc.types {
				stats.AddResponsesInput(itemType)
			}
			if stats != tc.want {
				t.Fatalf("stats=%+v, want %+v", stats, tc.want)
			}
		})
	}
}

// TestPayloadStatsTravelOnRequestContext distinguishes absent metadata from a snapshot.
func TestPayloadStatsTravelOnRequestContext(t *testing.T) {
	want := PayloadStats{
		Protocol:            "responses",
		InputItems:          7,
		Messages:            3,
		FunctionCalls:       2,
		FunctionCallOutputs: 2,
	}
	ctx := WithPayloadStats(context.Background(), want)
	if got := payloadStatsFromContext(ctx); got != want {
		t.Fatalf("payload stats = %+v, want %+v", got, want)
	}
	if got := payloadStatsFromContext(context.Background()); got != (PayloadStats{}) {
		t.Fatalf("missing stats = %+v, want zero value", got)
	}
}
