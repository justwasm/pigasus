package remotecontrol

import (
	"net/http"
	"net/url"

	"github.com/justwasm/pigasus/internal/core/wirehistory"
)

// wire answers "what did this conversation send, in order, and what changed?"
//
// It is a conversation-scoped view, unlike Requests: the projection comes from
// the host's own model call, so the call is attributable. Nothing here is
// derived from the raw HTTP ring, which cannot say whose request it was.
func (h *diagnosticsHTTP) wire(id string, q url.Values, out *diagnosticsResponse) int {
	calls, turns, ok := h.dispatcher.diagnosticsWireHistory(id)
	if !ok || len(calls) == 0 {
		out.Availability = diagnosticsUnavailable("No model call has been captured for this conversation yet.")
		return http.StatusOK
	}

	start, end, next, err := diagnosticsPage(q, diagnosticsRevision([]any{"wire", id, len(calls), calls[len(calls)-1].Index}), len(calls))
	if err != nil {
		return diagnosticsPageError(out, err)
	}

	items := make([]map[string]any, 0, end-start)
	for i := start; i < end && i < len(calls); i++ {
		call := calls[i]
		// Compare against the previous retained call: the cache question is
		// about what changed since the last thing we sent.
		var change map[string]any
		if i > 0 {
			change = wireChangeFacts(wirehistory.Compare(calls[i-1], call), call, calls[i-1])
		}
		items = append(items, map[string]any{
			"index":      call.Index,
			"kind":       call.Kind,
			"model":      call.Model,
			"at":         call.At,
			"invocation": len(call.Messages),
			"system":     wireFieldFacts(call.System),
			"tools":      wireFieldFacts(call.Tools),
			"messages":   wireMessageFacts(call.Messages),
			"truncated":  call.Truncated,
			"change":     change,
		})
	}

	out.Revision = diagnosticsRevision([]any{"wire", id, len(calls), calls[len(calls)-1].Index})
	out.NextCursor = next
	out.Data = map[string]any{
		"conversationId": id,
		"turns":          turns,
		"retainedCalls":  len(calls),
		"items":          items,
		"total":          len(calls),
		"scope":          "conversation",
		"measurement": map[string]string{
			"messages": "sent by the host for this model call, after checkpointing",
			"change":   "measured by comparing this call with the previous retained one; a changed prologue or an early changed message is what forces the provider to recompute the prefix",
		},
		"limits": map[string]int{
			"retainedCalls":    wirehistory.DefaultMaxCalls,
			"retainedMessages": wirehistory.DefaultMaxMessages,
			"retainedText":     wirehistory.DefaultMaxText,
		},
	}
	return http.StatusOK
}

// wireFieldFacts describes one fixed part of the request without shipping its
// text twice: the digest identifies it, the size says how big it is.
func wireFieldFacts(m wirehistory.Message) map[string]any {
	return map[string]any{
		"digest": m.Digest, "bytes": m.Bytes, "truncated": m.Truncated,
	}
}

// wireMessageFacts lists message digests without duplicating retained bodies.
func wireMessageFacts(messages []wirehistory.Message) []map[string]any {
	out := make([]map[string]any, 0, len(messages))
	for i, m := range messages {
		out = append(out, map[string]any{
			"index": i, "role": m.Role, "digest": m.Digest,
			"bytes": m.Bytes, "truncated": m.Truncated,
		})
	}
	return out
}

// wireChangeFacts renders one comparison.
func wireChangeFacts(d wirehistory.Divergence, next, prev wirehistory.Call) map[string]any {
	reusable := wirehistory.ReusablePrefix(d)
	facts := map[string]any{
		"systemChanged":          d.SystemChanged,
		"toolsChanged":           d.ToolsChanged,
		"appendOnly":             d.AppendOnly,
		"prefixMessages":         d.PrefixMessages,
		"reusablePrefixMessages": reusable,
		"prevMessages":           len(prev.Messages),
		"nextMessages":           len(next.Messages),
		"addedMessages":          d.AddedMessages,
	}
	if d.FirstDivergentMessage >= 0 {
		facts["firstDivergentMessage"] = d.FirstDivergentMessage
	} else {
		facts["firstDivergentMessage"] = nil
	}
	// The verdict is stated only from the measurement above.
	switch {
	case d.SystemChanged || d.ToolsChanged:
		facts["cachePrefix"] = "broken"
		facts["reason"] = "the fixed prologue (system prompt or tool declarations) changed, so nothing before the change can be reused"
	case !d.AppendOnly:
		facts["cachePrefix"] = "broken"
		facts["reason"] = "an earlier message changed, so the provider must recompute from that point"
	default:
		facts["cachePrefix"] = "reusable"
		facts["reason"] = "earlier messages are unchanged and this call only appended"
	}
	return facts
}

// CaptureWireCall retains one structured host projection for the conversation.
func (d *Dispatcher) CaptureWireCall(id string, model string, system string, tools []string, messages [][2]string) {
	if d == nil {
		return
	}
	d.wireHistory.Record(id, wirehistory.Input{Model: model, System: system, Tools: tools, Messages: messages})
}

func (d *Dispatcher) diagnosticsWireHistory(id string) ([]wirehistory.Call, int, bool) {
	if d == nil {
		return nil, 0, false
	}
	return d.wireHistory.Calls(id)
}

func (d *Dispatcher) diagnosticsWireBody(conversation, id string) (string, bool, bool) {
	if d == nil {
		return "", false, false
	}
	return d.wireHistory.Body(conversation, id)
}
