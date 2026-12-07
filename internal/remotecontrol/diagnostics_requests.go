package remotecontrol

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

func diagnosticsRequestID(r wirelog.Record) string {
	return fmt.Sprintf("%d-%d", r.Generation, r.Seq)
}

func diagnosticsMilliseconds(d time.Duration) any {
	if d <= 0 {
		return nil
	}
	return float64(d) / float64(time.Millisecond)
}

func diagnosticsPositiveInt(n int) any {
	if n <= 0 {
		return nil
	}
	return n
}

func diagnosticsRequestMetadata(r wirelog.Record) map[string]any {
	return map[string]any{
		"id": diagnosticsRequestID(r), "generation": r.Generation, "sequence": r.Seq,
		"scope": "process", "conversationId": nil, "attribution": "unknown",
		"startedAt": r.Started, "method": diagnosticsText(r.Method, 32),
		"url":    diagnosticsText(wirelog.RedactURL(r.URL), 2048),
		"status": diagnosticsPositiveInt(r.Status), "transportError": r.Err != "",
		"durationMs":                diagnosticsMilliseconds(r.Duration),
		"ttfbMs":                    diagnosticsMilliseconds(r.TTFB),
		"ttftMs":                    diagnosticsMilliseconds(wirelog.FirstOutput(r)),
		"outputTimeMs":              diagnosticsMilliseconds(wirelog.OutputTime(r)),
		"completionTokensPerSecond": diagnosticsRate(r),
		"requestBytes":              r.RequestBytes, "responseBytes": r.ResponseBytes,
		"requestTruncated": r.RequestTruncated, "responseTruncated": r.ResponseTruncated,
		"promptTokens":     diagnosticsPositiveInt(r.PromptTokens),
		"completionTokens": diagnosticsPositiveInt(r.CompletionTokens),
		"totalTokens":      diagnosticsPositiveInt(r.TotalTokens),
		"measurementKinds": map[string]string{"timings": "measured", "usage": "reported", "completionTokensPerSecond": "derived"},
	}
}

func diagnosticsRate(r wirelog.Record) any {
	if rate := wirelog.TokenRate(r); rate > 0 {
		return rate
	}
	return nil
}

func diagnosticsRequestStatistics(records []wirelog.Record) map[string]any {
	performance := wirelog.ComputePerformance(records)
	var mean, weighted any
	if len(performance.FirstTokens) > 0 {
		mean = float64(performance.TotalFirst) / float64(time.Millisecond) / float64(len(performance.FirstTokens))
	}
	if performance.RateSamples > 0 && performance.OutputTime > 0 {
		weighted = float64(performance.OutputTokens) / performance.OutputTime.Seconds()
	}
	failed := 0
	for _, r := range records {
		if !r.OK() || r.Err != "" {
			failed++
		}
	}
	return map[string]any{
		"scope": "retained process ring", "kind": "derived", "retainedRequests": len(records), "failedRequests": failed,
		"ttftSamples": len(performance.FirstTokens), "meanTTFTMs": mean,
		"p50TTFTMs":   diagnosticsMilliseconds(performance.Percentile(0.5)),
		"p95TTFTMs":   diagnosticsMilliseconds(performance.Percentile(0.95)),
		"rateSamples": performance.RateSamples, "weightedCompletionTokensPerSecond": weighted,
	}
}

func (h *diagnosticsHTTP) requestList(q url.Values, out *diagnosticsResponse) int {
	if h.requests == nil {
		out.Availability = diagnosticsUnavailable("No process request recorder is installed.")
		return http.StatusOK
	}
	if !RequestsRecorderArmed() {
		// An empty list would read as "no requests happened", which is a
		// different fact from "nothing was recorded". The recorder is opt-in
		// (backendselect.EnableRecording), so hosts that never arm it must say
		// so instead of serving a list that can only ever be empty.
		out.Availability = diagnosticsUnavailable("This process never armed the request recorder, so no request was recorded. `pigasus web` and `pigasus serve` arm it; a host that builds its own dispatcher must call backendselect.EnableRecording first.")
		return http.StatusOK
	}
	records := h.requests.Records()
	items := make([]map[string]any, 0, len(records))
	for _, r := range records {
		items = append(items, diagnosticsRequestMetadata(r))
	}
	out.Revision = diagnosticsRevision([]any{"requests", items})
	start, end, next, err := diagnosticsPage(q, out.Revision, len(items))
	if err != nil {
		return diagnosticsPageError(out, err)
	}
	out.NextCursor = next
	out.Data = map[string]any{"items": items[start:end], "total": len(items), "statistics": diagnosticsRequestStatistics(records), "recordingArmed": true}
	return http.StatusOK
}

func (h *diagnosticsHTTP) requestDetail(id string, out *diagnosticsResponse) int {
	if len(id) > 64 {
		out.Error = "invalid request ID"
		return http.StatusBadRequest
	}
	parts := strings.Split(id, "-")
	if len(parts) != 2 {
		out.Error = "request ID must include recorder generation and sequence"
		return http.StatusBadRequest
	}
	generation, err := strconv.ParseUint(parts[0], 10, 64)
	sequence, seqErr := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || seqErr != nil || generation == 0 || sequence <= 0 || fmt.Sprintf("%d-%d", generation, sequence) != id {
		out.Error = "invalid request ID"
		return http.StatusBadRequest
	}
	record, found := h.requests.Get(sequence)
	if !found || record.Generation != generation {
		out.Error = "request not found; the recorder may have reset or evicted this exchange"
		return http.StatusNotFound
	}
	data := diagnosticsRequestMetadata(record)
	// The recorder redacts headers on capture. Apply the same credential rules
	// again for stores populated directly by embedders, without mutating them.
	data["requestHeaders"] = diagnosticsHeaders(record.RequestHeaders)
	data["responseHeaders"] = diagnosticsHeaders(record.ResponseHeaders)
	if record.Err != "" {
		data["error"] = diagnosticsRequestError(record.Err)
	}
	data["requestBody"] = diagnosticsWireBody(record.RequestBody, record.RequestBytes, record.RequestTruncated)
	data["responseBody"] = diagnosticsWireBody(record.ResponseBody, record.ResponseBytes, record.ResponseTruncated)
	data["warning"] = "Saved bodies may contain secrets or private file content. Headers and URLs are redacted; bodies are not."
	out.Revision = diagnosticsRevision(data)
	out.Data = data
	return http.StatusOK
}

// Transport errors can embed a full URL (url.Error). Redact URL credentials as
// well as shared log patterns; the saved raw bodies remain explicitly sensitive.
func diagnosticsRequestError(message string) string {
	message = diagnosticsText(message, 4096)
	for _, word := range strings.Fields(message) {
		index := strings.Index(word, "http")
		if index < 0 {
			continue
		}
		raw := strings.TrimRight(word[index:], "\"'():,;")
		if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
			message = strings.ReplaceAll(message, raw, wirelog.RedactURL(raw))
		}
	}
	return diagnosticsText(wirelog.Redact(message), 4096)
}

func diagnosticsHeaders(headers http.Header) http.Header {
	result := make(http.Header)
	count := 0
	for key, values := range headers {
		if count >= diagnosticsMaxItems {
			break
		}
		count++
		normalized := strings.ToLower(key)
		secret := normalized == "authorization" || normalized == "proxy-authorization" || normalized == "cookie" || normalized == "set-cookie" || normalized == "x-api-key" || normalized == "api-key" || normalized == "x-goog-api-key" || strings.Contains(normalized, "csrf") || strings.Contains(normalized, "token")
		if secret {
			result[diagnosticsText(key, 256)] = []string{"<redacted>"}
			continue
		}
		for i, value := range values {
			if i >= 8 {
				break
			}
			result[diagnosticsText(key, 256)] = append(result[diagnosticsText(key, 256)], diagnosticsText(wirelog.Redact(value), 1024))
		}
	}
	return result
}

func diagnosticsWireBody(text string, size int64, truncated bool) map[string]any {
	// Preserve wirelog's head/tail truncation note (slightly larger than its
	// byte budget), while also bounding records supplied directly by tests.
	kept := diagnosticsText(text, wirelog.MaxBodyBytes+1024)
	return map[string]any{"text": kept, "bytes": size, "retainedBytes": len(kept), "truncated": truncated || len(kept) < len(text)}
}
