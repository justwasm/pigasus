package wirelog

import (
	"strings"
	"testing"
)

// TestOutputObserverEveryChunkSplit handles split field names, JSON and CRLF.
func TestOutputObserverEveryChunkSplit(t *testing.T) {
	const frame = "id: 1\r\nretry: 100\r\n: heartbeat\r\nevent: response.output_text.delta\r\ndata: {\"delta\":\r\ndata: \"hello\"}\r\n\r\n"
	for split := 0; split < len(frame); split++ {
		o := newOutputObserver("text/event-stream")
		if o.observe([]byte(frame[:split]), false) {
			t.Fatalf("split %d recognized output before event dispatch", split)
		}
		if !o.observe([]byte(frame[split:]), false) {
			t.Fatalf("split %d lost the output frame", split)
		}
		if o.observe([]byte(frame), true) {
			t.Fatalf("split %d reported a second first token", split)
		}
	}
}

// TestOutputObserverBytewiseNDJSON scans complete lines rather than every Read.
func TestOutputObserverBytewiseNDJSON(t *testing.T) {
	const frame = "{\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\r\n"
	o := newOutputObserver("application/x-ndjson; charset=utf-8")
	for i := range len(frame) {
		found := o.observe([]byte(frame[i:i+1]), false)
		if want := i == len(frame)-1; found != want {
			t.Fatalf("byte %d: output=%v, want %v", i, found, want)
		}
	}
}

// TestOutputObserverResetsEventType avoids leaking a previous SSE event name.
func TestOutputObserverResetsEventType(t *testing.T) {
	o := newOutputObserver("text/event-stream")
	prefix := "event: response.output_text.delta\ndata: {\"delta\":\"\"}\n\n" +
		"data: {\"delta\":\"not a supported frame\"}\n\n" +
		"data: malformed\n\ndata: [DONE]\n\n"
	if o.observe([]byte(prefix), false) {
		t.Fatal("an empty, malformed or unsupported event established output")
	}
	if !o.observe([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"), false) {
		t.Fatal("supported output after ignored events was lost")
	}
}

// TestOutputObserverExactLineLimit accepts the cap but not a partial larger frame.
func TestOutputObserverExactLineLimit(t *testing.T) {
	const prefix = `{"choices":[{"delta":{"content":"`
	const suffix = `"}}]}`
	for _, sse := range []bool{false, true} {
		for _, extra := range []int{0, 1} {
			contentType, field, end := "application/x-ndjson", "", "\n"
			if sse {
				contentType, field, end = "text/event-stream", "data: ", "\n\n"
			}
			payload := field + prefix + strings.Repeat("x", maxOutputFrameBytes-len(field)-len(prefix)-len(suffix)+extra) + suffix + end
			o := newOutputObserver(contentType)
			if got, want := o.observe([]byte(payload), false), extra == 0; got != want {
				t.Fatalf("SSE=%v extra=%d: output=%v, want %v", sse, extra, got, want)
			}
			if !o.stopped || o.line != nil || o.data != nil || o.event != "" {
				t.Fatal("completed observer retained buffers")
			}
		}
	}
}

// TestOutputObserverStripsLeadingBOM accepts the optional BOM the SSE
// grammar allows, including when it is split between reads.
func TestOutputObserverStripsLeadingBOM(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, tc := range []struct {
		name        string
		contentType string
		frame       string
	}{
		{"SSE", "text/event-stream", bom + "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"},
		{"NDJSON", "application/x-ndjson", bom + "{\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n"},
	} {
		for split := 0; split <= len(bom); split++ {
			o := newOutputObserver(tc.contentType)
			if o.observe([]byte(tc.frame[:split]), false) {
				t.Fatalf("%s split %d: output before the frame completed", tc.name, split)
			}
			if !o.observe([]byte(tc.frame[split:]), false) {
				t.Fatalf("%s split %d: BOM hid the first output frame", tc.name, split)
			}
		}
	}
}

// TestOutputObserverEmptyDataFieldsCountTowardCap keeps the assembled-payload
// bound even when the fields themselves are empty.
func TestOutputObserverEmptyDataFieldsCountTowardCap(t *testing.T) {
	frame := strings.Repeat("data:\n", maxOutputFrameBytes+1) +
		"data: {\"choices\":[{\"delta\":{\"content\":\"later\"}}]}\n\n"
	o := newOutputObserver("text/event-stream")
	if o.observe([]byte(frame), false) {
		t.Fatal("empty data fields let an oversized payload through")
	}
	if !o.stopped {
		t.Fatal("empty data fields bypassed the assembled-payload cap")
	}
}

// TestOutputObserverScratchIsBounded disables timing if a frame exceeds the cap.
func TestOutputObserverScratchIsBounded(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		chunk       string
	}{
		{"SSE line", "text/event-stream", strings.Repeat("x", 1000)},
		{"SSE multiline", "text/event-stream", "data: " + strings.Repeat(" ", 1000) + "\n"},
		{"NDJSON line", "application/x-ndjson", strings.Repeat("x", 1000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := newOutputObserver(tt.contentType)
			for i := 0; i < 2*maxOutputFrameBytes/1000; i++ {
				if o.observe([]byte(tt.chunk), false) {
					t.Fatal("oversized metadata invented output")
				}
				if cap(o.line) > maxOutputFrameBytes || cap(o.data) > maxOutputFrameBytes || len(o.event) > maxOutputFrameBytes {
					t.Fatal("observer scratch exceeded its fixed bounds")
				}
			}
			if !o.stopped || o.line != nil || o.data != nil || o.event != "" {
				t.Fatal("oversized frame did not stop and release scratch storage")
			}
			later := `{"choices":[{"delta":{"content":"later"}}]}` + "\n"
			if tt.contentType == "text/event-stream" {
				later = "\n\ndata: " + later + "\n"
			}
			if o.observe([]byte(later), true) {
				t.Fatal("later output cannot establish first-token time after an uninspected frame")
			}
		})
	}
}

// FuzzOutputObserverBounds checks arbitrary framing without relaxing scratch caps.
func FuzzOutputObserverBounds(f *testing.F) {
	f.Add([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\r\n\r\n"), true, uint8(1))
	f.Add([]byte("{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"hmm\"}}\n"), false, uint8(7))
	f.Add([]byte("data: malformed\n\n: heartbeat\n\n"), true, uint8(17))
	f.Fuzz(func(t *testing.T, data []byte, sse bool, chunk uint8) {
		contentType := "application/x-ndjson"
		if sse {
			contentType = "text/event-stream"
		}
		o := newOutputObserver(contentType)
		for len(data) > 0 {
			n := min(len(data), int(chunk)+1)
			o.observe(data[:n], false)
			data = data[n:]
			if cap(o.line) > maxOutputFrameBytes || cap(o.data) > maxOutputFrameBytes || len(o.event) > maxOutputFrameBytes {
				t.Fatal("observer exceeded bounded scratch storage")
			}
		}
		o.observe(nil, true)
	})
}
