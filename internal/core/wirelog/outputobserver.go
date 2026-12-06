package wirelog

import (
	"bytes"
	"mime"
	"strings"
)

// maxOutputFrameBytes bounds both a stream line and the assembled SSE payload.
const maxOutputFrameBytes = 64 << 10

// outputObserver recognizes generated output without retaining the response body.
// An oversized frame disables observation: a later frame cannot establish when
// output first began if an earlier frame could not be inspected.
type outputObserver struct {
	sse     bool
	stopped bool
	line    []byte
	data    []byte
	event   string
	// hasData distinguishes "no data field yet" from an empty one: each
	// field contributes a separator even when its value is empty, so the
	// assembled payload must still count those bytes against the cap.
	hasData bool
	// firstLine strips the one leading UTF-8 BOM the SSE grammar allows.
	firstLine bool
}

// newOutputObserver observes only explicitly streamed response formats.
func newOutputObserver(contentType string) *outputObserver {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil
	}
	switch strings.ToLower(mediaType) {
	case "text/event-stream":
		return &outputObserver{sse: true}
	case "application/x-ndjson", "application/ndjson", "application/jsonl":
		return &outputObserver{}
	default:
		return nil
	}
}

// observe processes each completed line once and stops at the first output.
func (o *outputObserver) observe(p []byte, eof bool) bool {
	if o == nil || o.stopped {
		return false
	}
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part = p[:i]
		}
		if !o.appendBounded(&o.line, part) {
			return false
		}
		if i < 0 {
			break
		}
		if o.endLine() {
			o.stop()
			return true
		}
		if o.stopped {
			return false
		}
		p = p[i+1:]
	}
	// NDJSON permits a final record without a newline. SSE requires an empty
	// dispatch line; a truncated SSE event must not invent a first token.
	if eof && !o.sse && len(o.line) > 0 && o.endLine() {
		o.stop()
		return true
	}
	return false
}

// endLine decodes NDJSON records or assembles SSE data fields for dispatch.
func (o *outputObserver) endLine() bool {
	line := bytes.TrimSuffix(o.line, []byte{'\r'})
	if !o.firstLine {
		// WHATWG SSE strips one leading BOM; NDJSON gets the same courtesy
		// because a BOM before the first record is not part of its JSON.
		o.firstLine = true
		line = bytes.TrimPrefix(line, []byte{'\xef', '\xbb', '\xbf'})
	}
	defer func() { o.line = o.line[:0] }()
	if !o.sse {
		return hasGeneratedOutput(line, "")
	}
	if len(line) == 0 {
		found := hasGeneratedOutput(o.data, o.event)
		o.data = o.data[:0]
		o.event = ""
		o.hasData = false
		return found
	}
	field, value, _ := bytes.Cut(line, []byte{':'})
	value = bytes.TrimPrefix(value, []byte{' '})
	switch string(field) {
	case "event":
		o.event = string(value)
	case "data":
		if o.hasData && !o.appendBounded(&o.data, []byte{'\n'}) {
			return false
		}
		o.hasData = true
		o.appendBounded(&o.data, value)
	}
	return false
}

// appendBounded grows scratch storage without letting its capacity exceed the cap.
func (o *outputObserver) appendBounded(dst *[]byte, p []byte) bool {
	needed := len(*dst) + len(p)
	if needed > maxOutputFrameBytes {
		o.stop()
		return false
	}
	if needed > cap(*dst) {
		size := max(needed, min(maxOutputFrameBytes, max(256, 2*cap(*dst))))
		grown := make([]byte, len(*dst), size)
		copy(grown, *dst)
		*dst = grown
	}
	*dst = append(*dst, p...)
	return true
}

// stop releases scratch storage once no more frames need inspection.
func (o *outputObserver) stop() {
	o.stopped = true
	o.line = nil
	o.data = nil
	o.event = ""
	o.hasData = false
}
