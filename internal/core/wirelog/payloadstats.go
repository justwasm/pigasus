package wirelog

import "context"

// PayloadStats contains content-free counts supplied by a request builder.
// The recorder never infers these from its bounded copy of the request body.
type PayloadStats struct {
	Protocol            string
	InputItems          int
	Messages            int
	FunctionCalls       int
	FunctionCallOutputs int
}

// AddResponsesInput counts one final Responses input item by its wire type.
func (s *PayloadStats) AddResponsesInput(itemType string) {
	s.InputItems++
	switch itemType {
	case "message":
		s.Messages++
	case "function_call":
		s.FunctionCalls++
	case "function_call_output":
		s.FunctionCallOutputs++
	}
}

type payloadStatsKey struct{}

// WithPayloadStats attaches a value snapshot to this request's context so retries
// keep their own metrics without sharing mutable state between model requests.
func WithPayloadStats(ctx context.Context, stats PayloadStats) context.Context {
	return context.WithValue(ctx, payloadStatsKey{}, stats)
}

// payloadStatsFromContext returns builder-supplied counts, or an empty snapshot.
func payloadStatsFromContext(ctx context.Context) PayloadStats {
	stats, _ := ctx.Value(payloadStatsKey{}).(PayloadStats)
	return stats
}
