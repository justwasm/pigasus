package debugpanel

import (
	"fmt"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// ClientActivity counts steps in the currently loaded convstore trajectory.
// It is not a count of server turns, HTTP attempts, or remaining capacity.
type ClientActivity struct {
	UserInputs   int
	ModelReplies int
}

// requestFailureCount counts failures in the supplied retained exchange window.
func requestFailureCount(records []wirelog.Record) int {
	failed := 0
	for _, record := range records {
		if record.Err != "" || record.Status >= 400 {
			failed++
		}
	}
	return failed
}

// clientActivityFacts keeps the Summary and Context counting windows identical.
func clientActivityFacts(st ContextState) []contextFact {
	if st.Activity == nil {
		return nil
	}
	return []contextFact{
		{
			Key: "trajectory-window", Label: "step window",
			Value: "convstore loaded trajectory", Source: sourceMeasured,
			Detail: "Client observed, with two independent windows. User inputs and model steps count the current convstore.BuildSteps trajectory (loaded steps plus current in-memory additions). HTTP requests count only completed exchanges retained in the current-process wirelog ring. The ring can be cleared or evict older records and is not filtered to this conversation; in-flight exchanges are not yet retained. These are not provider-reported server-turn counters, a server 100-turn progress bar, or remaining capacity.",
		},
		{
			Key: "http-window", Label: "HTTP window",
			Value: "wirelog current-process ring", Source: sourceMeasured,
			Detail: "Client observed: only completed exchanges retained in the current-process wirelog ring. Older records can be evicted or cleared. These records are not filtered to the loaded conversation and do not include in-flight exchanges.",
		},
		{
			Key: "user-inputs", Label: "user inputs",
			Value: fmt.Sprintf("%d user input record(s)", st.Activity.UserInputs), Source: sourceMeasured,
			Detail: "Client observed: count of StepUserInput entries in the currently loaded convstore trajectory. Resumed and summarized entries count if still loaded. This does not count HTTP attempts or every model generation, and is not a provider-side turn count.",
		},
		{
			Key: "model-steps", Label: "model replies",
			Value: fmt.Sprintf("%d stored reply record(s)", st.Activity.ModelReplies), Source: sourceMeasured,
			Detail: "Client observed: count of StepModelResponse entries in the currently loaded convstore trajectory. A separate displayed thought is not an extra step. Tool calls, tool outputs, checkpoints and errors are excluded. Tool-only generations without a stored model-response step are not included, so this is not a count of all provider generations or HTTP requests.",
		},
		{
			Key: "http-counts", Label: "HTTP requests",
			Value: fmt.Sprintf("%d request(s) · %d failed", len(st.Requests), requestFailureCount(st.Requests)), Source: sourceMeasured,
			Detail: "Client observed: completed exchanges retained in the current-process wirelog ring, including other conversations, subagents and repeated HTTP attempts when recorded. A retained exchange is failed when its transport/read error is nonempty or its HTTP status is at least 400. A provider error delivered inside HTTP 200 is not inferred to be an HTTP failure. The retained window is bounded and resettable, not a conversation-lifetime or provider-side counter.",
		},
	}
}

// responsesInputFacts formats only builder-supplied counts, never body contents.
func responsesInputFacts(stats wirelog.PayloadStats) string {
	return fmt.Sprintf("%d items · message=%d · function_call=%d · function_call_output=%d",
		stats.InputItems, stats.Messages, stats.FunctionCalls, stats.FunctionCallOutputs)
}
