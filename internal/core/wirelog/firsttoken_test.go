package wirelog

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// outputRead supplies one read result and its deterministic arrival time.
type outputRead struct {
	at   time.Duration
	data string
	err  error
}

// outputTimingBody advances a clock as bytes pass through the recording body.
type outputTimingBody struct {
	clock *time.Time
	start time.Time
	reads []outputRead
}

// Read yields scheduled bytes without losing suffixes when the caller reads less.
func (b *outputTimingBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(b.reads) == 0 {
		return 0, io.EOF
	}
	next := &b.reads[0]
	*b.clock = b.start.Add(next.at)
	n := copy(p, next.data)
	next.data = next.data[n:]
	if next.data != "" {
		return n, nil
	}
	err := next.err
	b.reads = b.reads[1:]
	return n, err
}

// Close satisfies io.ReadCloser without changing the test clock.
func (b *outputTimingBody) Close() error { return nil }

// recordOutputReads checks pass-through bytes and records scheduled stream reads.
func recordOutputReads(t *testing.T, contentType string, reads ...outputRead) Record {
	t.Helper()
	start := time.Unix(1, 0)
	clock := start
	body := &outputTimingBody{clock: &clock, start: start, reads: append([]outputRead(nil), reads...)}
	tr := &Transport{
		Store: New(2),
		Now:   func() time.Time { return clock },
		Base: roundTripFunc(func(*http.Request) (*http.Response, error) {
			clock = start.Add(100 * time.Millisecond)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       body,
				Header:     http.Header{"Content-Type": {contentType}},
			}, nil
		}),
	}
	req, err := http.NewRequest(http.MethodPost, "https://example.invalid/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(body.reads) != len(reads) || tr.Store.Len() != 0 {
		t.Fatal("RoundTrip consumed response bytes before the caller read them")
	}
	var want bytes.Buffer
	readSize := 1
	for _, r := range reads {
		want.WriteString(r.data)
		readSize = max(readSize, len(r.data))
	}
	var got bytes.Buffer
	p := make([]byte, readSize)
	for {
		n, err := resp.Body.Read(p)
		got.Write(p[:n])
		if err != nil {
			if err != io.EOF {
				t.Fatal(err)
			}
			break
		}
		if tr.Store.Len() != 0 {
			t.Fatal("record finalized before stream end")
		}
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatal("stream bytes changed during observation")
	}
	records := tr.Store.Records()
	if len(records) != 1 {
		t.Fatalf("recorded %d exchanges, want 1", len(records))
	}
	if records[0].ResponseBytes != int64(want.Len()) {
		t.Fatalf("ResponseBytes = %d, want %d", records[0].ResponseBytes, want.Len())
	}
	if want.Len() <= MaxBodyBytes && records[0].ResponseBody != want.String() {
		t.Fatal("captured response differs from the stream")
	}
	return records[0]
}

// TestFirstTokenIsOutputNotHeadersOrHeartbeats separates all three timings.
func TestFirstTokenIsOutputNotHeadersOrHeartbeats(t *testing.T) {
	rec := recordOutputReads(t, "text/event-stream; charset=utf-8",
		outputRead{at: 250 * time.Millisecond, data: ": heartbeat\r\n\r\n"},
		outputRead{at: 500 * time.Millisecond, data: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\r\n\r\n"},
		outputRead{at: time.Second, data: "data: {\"usage\":{\"output_tokens\":1}}\r\n\r\n"},
		outputRead{at: 1250 * time.Millisecond, data: "data: malformed\r\n\r\n"},
		outputRead{at: 1500 * time.Millisecond, data: "event: response.output_text.delta\r\ndata: {\"delta\":\r\n"},
		outputRead{at: 1750 * time.Millisecond, data: "data: \"first\"}\r\n\r"},
		outputRead{at: 2 * time.Second, data: "\n"},
		outputRead{at: 3 * time.Second, data: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"later\"}\n\n"},
		outputRead{at: 4 * time.Second, err: io.EOF},
	)
	if rec.TTFB != 100*time.Millisecond || rec.FirstToken != 2*time.Second || rec.Duration != 4*time.Second {
		t.Fatalf("TTFB=%v FirstToken=%v Duration=%v, want 100ms, 2s, 4s", rec.TTFB, rec.FirstToken, rec.Duration)
	}
}

// TestFirstTokenProviderStreams checks timing for each supported provider family.
func TestFirstTokenProviderStreams(t *testing.T) {
	frames := []struct {
		name string
		data string
	}{
		{"chat reasoning", `{"choices":[{"delta":{"reasoning_content":"thinking"}}]}`},
		{"responses tool name", `{"type":"response.output_item.added","item":{"type":"function_call","name":"search"}}`},
		{"anthropic tool arguments", `{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{"}}`},
		{"gemini thought", `{"candidates":[{"content":{"parts":[{"thought":true,"text":"thinking"}]}}]}`},
		{"cloudcode tool", `{"response":{"candidates":[{"content":{"parts":[{"functionCall":{"name":"search"}}]}}]}}`},
	}
	for _, contentType := range []string{"text/event-stream", "application/x-ndjson", "application/ndjson"} {
		for _, frame := range frames {
			t.Run(contentType+"/"+frame.name, func(t *testing.T) {
				payload := frame.data + "\n"
				if contentType == "text/event-stream" {
					payload = "data: " + frame.data + "\n\n"
				}
				rec := recordOutputReads(t, contentType,
					outputRead{at: time.Second, data: payload, err: io.EOF},
				)
				if rec.FirstToken != time.Second || rec.Duration != time.Second {
					t.Fatalf("FirstToken=%v Duration=%v, want 1s for both", rec.FirstToken, rec.Duration)
				}
			})
		}
	}
}

// TestFirstTokenNDJSONFinalLineUsesByteArrival excludes a delayed EOF-only Read.
func TestFirstTokenNDJSONFinalLineUsesByteArrival(t *testing.T) {
	rec := recordOutputReads(t, "application/jsonl",
		outputRead{at: 500 * time.Millisecond, data: "{\"usage\":{\"output_tokens\":10}}\r\n"},
		outputRead{at: time.Second, data: `{"choices":[{"delta":{"content":"fir`},
		outputRead{at: 2 * time.Second, data: `st"}}]}`},
		outputRead{at: 4 * time.Second, err: io.EOF},
	)
	if rec.FirstToken != 2*time.Second || rec.Duration != 4*time.Second {
		t.Fatalf("FirstToken=%v Duration=%v, want 2s, 4s", rec.FirstToken, rec.Duration)
	}
}

// TestFirstTokenUnknownNeverUsesHeaderOrEndTiming avoids inventing missing TTFT.
func TestFirstTokenUnknownNeverUsesHeaderOrEndTiming(t *testing.T) {
	const output = `{"choices":[{"delta":{"content":"hello"}}]}`
	tests := []struct {
		name        string
		contentType string
		body        string
	}{
		{"missing type", "", "data: " + output + "\n\n"},
		{"nonstream JSON", "application/json", output},
		{"plain text", "text/plain", "data: " + output + "\n\n"},
		{"invalid content type", "text/event-stream; =broken", "data: " + output + "\n\n"},
		{"heartbeat", "text/event-stream", ": heartbeat\n\nevent: ping\ndata: {\"type\":\"ping\"}\n\n"},
		{"unsupported", "application/x-ndjson", "{\"text\":\"hello\"}\n"},
		{"malformed", "text/event-stream", "data: {\"choices\":[\n\n"},
		{"truncated SSE", "text/event-stream", "data: " + output + "\n"},
		{"metadata", "text/event-stream", "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: {\"usage\":{\"completion_tokens\":10}}\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := recordOutputReads(t, tt.contentType,
				outputRead{at: time.Second, data: tt.body},
				outputRead{at: 2 * time.Second, err: io.EOF},
			)
			if rec.FirstToken != 0 || rec.TTFB != 100*time.Millisecond || rec.Duration != 2*time.Second {
				t.Fatalf("FirstToken=%v TTFB=%v Duration=%v, want unknown, 100ms, 2s", rec.FirstToken, rec.TTFB, rec.Duration)
			}
		})
	}
}

// TestFirstTokenObservesBeyondCaptureHead does not parse the capped body snapshot.
func TestFirstTokenObservesBeyondCaptureHead(t *testing.T) {
	metadata := "data: {\"usage\":{\"completion_tokens\":0}}\n\n"
	prefix := strings.Repeat(metadata, MaxBodyBytes/len(metadata)+1)
	rec := recordOutputReads(t, "text/event-stream",
		outputRead{at: time.Second, data: prefix},
		outputRead{at: 2 * time.Second, data: "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"},
		outputRead{at: 3 * time.Second, err: io.EOF},
	)
	if rec.FirstToken != 2*time.Second || !rec.ResponseTruncated {
		t.Fatalf("FirstToken=%v ResponseTruncated=%v, want 2s, true", rec.FirstToken, rec.ResponseTruncated)
	}
}

// TestFirstTokenOversizedFrameRemainsUnknown preserves pass-through and body caps.
func TestFirstTokenOversizedFrameRemainsUnknown(t *testing.T) {
	oversized := `{"choices":[{"delta":{"content":"` + strings.Repeat("x", 2*MaxBodyBytes) + `"}}]}`
	rec := recordOutputReads(t, "text/event-stream",
		outputRead{at: time.Second, data: "data: " + oversized + "\n\n"},
		outputRead{at: 2 * time.Second, data: "data: {\"choices\":[{\"delta\":{\"content\":\"later\"}}]}\n\n"},
		outputRead{at: 3 * time.Second, err: io.EOF},
	)
	if rec.FirstToken != 0 || !rec.ResponseTruncated || len(rec.ResponseBody) > MaxBodyBytes+256 {
		t.Fatalf("FirstToken=%v ResponseTruncated=%v captured=%d, want unknown with capped body", rec.FirstToken, rec.ResponseTruncated, len(rec.ResponseBody))
	}
}

// TestFirstTokenEarlyCloseAndReadError preserves observations and failure metadata.
func TestFirstTokenEarlyCloseAndReadError(t *testing.T) {
	const output = "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	for _, complete := range []bool{false, true} {
		for _, readErr := range []error{nil, io.ErrUnexpectedEOF} {
			name := "partial/close"
			if complete {
				name = "complete/close"
			}
			if readErr != nil {
				name += "/read-error"
			}
			t.Run(name, func(t *testing.T) {
				start := time.Unix(1, 0)
				clock := start
				payload := output
				if !complete {
					payload = strings.TrimSuffix(output, "\n")
				}
				source := &outputTimingBody{clock: &clock, start: start, reads: []outputRead{{at: time.Second, data: payload, err: readErr}}}
				store := New(2)
				body := newRecordingBody(source, store, Record{
					Status:          http.StatusOK,
					TTFB:            100 * time.Millisecond,
					ResponseHeaders: http.Header{"Content-Type": {"text/event-stream"}},
				}, Captured{}, start, func() time.Time { return clock })
				p := make([]byte, len(payload))
				if n, err := body.Read(p); n != len(payload) || err != readErr || string(p) != payload {
					t.Fatalf("Read() = %d, %v, %q; want unchanged payload and %v", n, err, p, readErr)
				}
				clock = start.Add(3 * time.Second)
				if err := body.Close(); err != nil {
					t.Fatal(err)
				}
				if err := body.Close(); err != nil {
					t.Fatal(err)
				}
				records := store.Records()
				if len(records) != 1 {
					t.Fatalf("recorded %d exchanges, want 1", len(records))
				}
				rec := records[0]
				wantFirst := time.Duration(0)
				if complete {
					wantFirst = time.Second
				}
				wantDuration := 3 * time.Second
				if readErr != nil {
					wantDuration = time.Second
					if rec.Err != readErr.Error() {
						t.Fatalf("Err = %q, want %q", rec.Err, readErr)
					}
				} else if rec.Err != "" {
					t.Fatalf("Err = %q after a successful Read and Close", rec.Err)
				}
				if rec.FirstToken != wantFirst || rec.Duration != wantDuration || rec.ResponseBody != payload {
					t.Fatalf("FirstToken=%v Duration=%v ResponseBody=%q, want %v, %v and unchanged payload", rec.FirstToken, rec.Duration, rec.ResponseBody, wantFirst, wantDuration)
				}
			})
		}
	}
}

// TestFirstTokenNonpositiveClockStaysUnknown never substitutes a later delta.
func TestFirstTokenNonpositiveClockStaysUnknown(t *testing.T) {
	const output = "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	for _, arrival := range []time.Duration{0, -time.Second} {
		t.Run(arrival.String(), func(t *testing.T) {
			rec := recordOutputReads(t, "text/event-stream",
				outputRead{at: arrival, data: output},
				outputRead{at: time.Second, data: output},
				outputRead{at: 2 * time.Second, err: io.EOF},
			)
			if rec.FirstToken != 0 {
				t.Fatalf("FirstToken=%v with first output at %v, want unknown", rec.FirstToken, arrival)
			}
		})
	}
}

// TestFirstTokenClockPanicDoesNotInterruptRead keeps observer failures diagnostic.
func TestFirstTokenClockPanicDoesNotInterruptRead(t *testing.T) {
	const output = "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	start := time.Unix(1, 0)
	calls := 0
	store := New(1)
	body := newRecordingBody(io.NopCloser(strings.NewReader(output)), store, Record{
		Status:          http.StatusOK,
		ResponseHeaders: http.Header{"Content-Type": {"text/event-stream"}},
	}, Captured{}, start, func() time.Time {
		calls++
		if calls == 1 {
			panic("clock failed during output observation")
		}
		return start.Add(time.Second)
	})
	got, err := io.ReadAll(body)
	if err != nil || string(got) != output {
		t.Fatalf("ReadAll = %q, %v, want unchanged stream", got, err)
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	records := store.Records()
	if len(records) != 1 || records[0].FirstToken != 0 || records[0].ResponseBody != output {
		t.Fatalf("unexpected recorded exchange after observer clock panic: %+v", records)
	}
}

// TestFirstTokenGeminiThinkingKeepsCandidateCounts pins the throughput caveat.
func TestFirstTokenGeminiThinkingKeepsCandidateCounts(t *testing.T) {
	rec := recordOutputReads(t, "text/event-stream",
		outputRead{at: time.Second, data: "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"thought\":true,\"text\":\"thinking\"}]}}]}}\n\n"},
		outputRead{at: 2 * time.Second, data: "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"answer\"}]}}]}}\n\n"},
		outputRead{at: 3 * time.Second, data: "data: {\"response\":{\"usageMetadata\":{\"promptTokenCount\":200,\"candidatesTokenCount\":50,\"thoughtsTokenCount\":30,\"totalTokenCount\":280}}}\n\n"},
		outputRead{at: 4 * time.Second, err: io.EOF},
	)
	if rec.FirstToken != time.Second {
		t.Fatalf("FirstToken=%v, want first thinking output at 1s", rec.FirstToken)
	}
	if rec.PromptTokens != 200 || rec.CompletionTokens != 50 || rec.TotalTokens != 280 {
		t.Fatalf("usage=(%d, %d, %d), want (200, 50, 280) without adding thoughts to completion", rec.PromptTokens, rec.CompletionTokens, rec.TotalTokens)
	}
}

// TestTransportRecordsFirstOutputAndFinalUsage supplies real parsed UI inputs.
func TestTransportRecordsFirstOutputAndFinalUsage(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		output      string
		usage       string
		wantFirst   time.Duration
		wantTotal   int
	}{
		{
			name: "chat SSE", contentType: "text/event-stream", wantFirst: 2 * time.Second, wantTotal: 140,
			output: `{"choices":[{"delta":{"content":"hello"}}]}`,
			usage:  `{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":40,"total_tokens":140}}`,
		},
		{
			name: "responses SSE", contentType: "text/event-stream", wantFirst: 2 * time.Second, wantTotal: 140,
			output: `{"type":"response.output_text.delta","delta":"hello"}`,
			usage:  `{"type":"response.completed","response":{"usage":{"input_tokens":100,"output_tokens":40,"total_tokens":140}}}`,
		},
		{
			name: "anthropic SSE", contentType: "text/event-stream", wantFirst: 2 * time.Second, wantTotal: 140,
			output: `{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"thinking"}}`,
			usage:  `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":100,"output_tokens":40}}`,
		},
		{
			name: "cloudcode SSE", contentType: "text/event-stream", wantFirst: 2 * time.Second, wantTotal: 170,
			output: `{"response":{"candidates":[{"content":{"parts":[{"functionCall":{"name":"search"}}]}}]}}`,
			usage:  `{"response":{"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":40,"thoughtsTokenCount":30,"totalTokenCount":170}}}`,
		},
		{
			name: "chat NDJSON", contentType: "application/x-ndjson", wantFirst: 2 * time.Second, wantTotal: 140,
			output: `{"choices":[{"delta":{"content":"hello"}}]}`,
			usage:  `{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":40,"total_tokens":140}}`,
		},
		{
			name: "nonstream JSON stays unknown", contentType: "application/json", wantTotal: 140,
			usage: `{"choices":[{"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":100,"completion_tokens":40,"total_tokens":140}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reads []outputRead
			if tt.output != "" {
				reads = append(reads,
					outputRead{at: 500 * time.Millisecond, data: `{"usage":{"output_tokens":1}}`},
					outputRead{at: 2 * time.Second, data: tt.output},
				)
			}
			reads = append(reads, outputRead{at: 4 * time.Second, data: tt.usage})
			for i := range reads {
				switch tt.contentType {
				case "text/event-stream":
					reads[i].data = "data: " + reads[i].data + "\n\n"
				case "application/x-ndjson":
					reads[i].data += "\n"
				}
			}
			reads = append(reads, outputRead{at: 5 * time.Second, err: io.EOF})
			rec := recordOutputReads(t, tt.contentType, reads...)
			if !rec.OK() || rec.Err != "" {
				t.Fatalf("record is not eligible for success metrics: status=%d err=%q", rec.Status, rec.Err)
			}
			if rec.FirstToken != tt.wantFirst || rec.TTFB != 100*time.Millisecond || rec.Duration != 5*time.Second {
				t.Fatalf("FirstToken=%v TTFB=%v Duration=%v, want %v, 100ms, 5s", rec.FirstToken, rec.TTFB, rec.Duration, tt.wantFirst)
			}
			if rec.PromptTokens != 100 || rec.CompletionTokens != 40 || rec.TotalTokens != tt.wantTotal {
				t.Fatalf("parsed final usage=(%d, %d, %d), want (100, 40, %d)", rec.PromptTokens, rec.CompletionTokens, rec.TotalTokens, tt.wantTotal)
			}
		})
	}
}

// TestFirstTokenMIMECaseInsensitive combines MIME casing with split CRLF framing.
func TestFirstTokenMIMECaseInsensitive(t *testing.T) {
	tests := []struct {
		contentType string
		sse         bool
	}{
		{"Text/Event-Stream", true},
		{"TEXT/EVENT-STREAM; CHARSET=UTF-8", true},
		{"Application/X-Ndjson", false},
		{"APPLICATION/X-NDJSON; Charset=UTF-8", false},
		{"Application/Ndjson; charset=utf-8", false},
		{"APPLICATION/JSONL", false},
	}
	for _, tt := range tests {
		t.Run(tt.contentType, func(t *testing.T) {
			frame := `{"choices":[{"delta":{"content":"hello"}}]}`
			if tt.sse {
				frame = "data: " + frame + "\r\n"
			}
			rec := recordOutputReads(t, tt.contentType,
				outputRead{at: time.Second, data: frame + "\r"},
				outputRead{at: 2 * time.Second, data: "\n"},
				outputRead{at: 3 * time.Second, err: io.EOF},
			)
			if rec.FirstToken != 2*time.Second || rec.TTFB != 100*time.Millisecond || rec.Duration != 3*time.Second {
				t.Fatalf("FirstToken=%v TTFB=%v Duration=%v, want 2s, 100ms, 3s", rec.FirstToken, rec.TTFB, rec.Duration)
			}
		})
	}
}

// TestFirstTokenSkipsInvalidOutputLikeFrames requires a complete supported event.
func TestFirstTokenSkipsInvalidOutputLikeFrames(t *testing.T) {
	rec := recordOutputReads(t, "text/event-stream",
		outputRead{at: 250 * time.Millisecond, data: "data: {\"choices\":[{\"delta\":{\"content\":\"invalid\"}}]} garbage\n\n"},
		outputRead{at: 500 * time.Millisecond, data: "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"\n\n"},
		outputRead{at: time.Second, data: "event: unsupported\ndata: {\"delta\":\"unknown output\"}\n\n"},
		outputRead{at: 1500 * time.Millisecond, data: "data: {\"choices\":[{\"delta\":{\"content\":\"supported\"}}]}\n"},
		outputRead{at: 2 * time.Second, data: "\n"},
		outputRead{at: 3 * time.Second, err: io.EOF},
	)
	if rec.FirstToken != 2*time.Second {
		t.Fatalf("FirstToken=%v, want first complete recognized event at 2s", rec.FirstToken)
	}
}
