// http2_stream.go — the typed form of an HTTP/2 RST_STREAM failure.
//
// A gateway or CloudCode stream that dies on a per-stream reset surfaces as
//
//	Post "https://host/v1/chat/completions": stream error: stream ID 81; INTERNAL_ERROR; received from peer
//
// which is an *url.Error wrapping Go's net/http/internal/http2.StreamError.
// That value implements neither net.Error nor any syscall error, and its text
// carries none of the socket phrases the classifiers used to look for, so a
// single reset ended the turn at attempt 1/10 — no transport retry, no
// auto-continue, no failover.
//
// The reset is a *stream*-level failure: RFC 7540 §5.4.2 says the connection
// survives, only the one stream is gone. Re-issuing the request is exactly the
// right response, which is what makes this worth its own predicate instead of
// another entry in a phrase list.
//
// The code decides, not the wording. INTERNAL_ERROR is a peer-side fault we
// cannot influence; REFUSED_STREAM is the spec's own "not processed, retry me";
// CANCEL/STREAM_CLOSED are the peer abandoning a stream; ENHANCE_YOUR_CALM is
// rate limiting. The protocol-violation family (PROTOCOL_ERROR, FLOW_CONTROL,
// FRAME_SIZE, COMPRESSION) describes a request we built wrong or a peer we
// cannot talk to — retrying it would spend the budget reproducing the same
// failure.
package apierror

import (
	"errors"

	"golang.org/x/net/http2"
)

// StreamResetKind is what an HTTP/2 RST_STREAM means for the caller.
type StreamResetKind int

const (
	// StreamResetNone means err is not an HTTP/2 stream reset.
	StreamResetNone StreamResetKind = iota
	// StreamResetRetryable means the stream died in a way a fresh request
	// can plausibly survive.
	StreamResetRetryable
	// StreamResetTerminal means the reset describes a request-shaped
	// failure that a retry would only reproduce.
	StreamResetTerminal
)

// HTTP2StreamReset classifies err as an HTTP/2 stream reset.
//
// Both error families are covered by the type assertion: the stdlib's
// net/http/internal/http2.StreamError carries an As method that converts it
// into the golang.org/x/net/http2.StreamError this function asks for, so a
// value produced by net/http's bundled transport converts on the way out.
//
// Connection-level failures (http2.ConnectionError) do not convert — the
// stdlib type is a plain ErrCode with no As method — and are matched by phrase
// in the callers' string tables instead.
func HTTP2StreamReset(err error) StreamResetKind {
	if err == nil {
		return StreamResetNone
	}
	var se http2.StreamError
	if !errors.As(err, &se) {
		return StreamResetNone
	}
	if streamResetRetryable(se.Code) {
		return StreamResetRetryable
	}
	return StreamResetTerminal
}

// streamResetRetryable reports whether a reset code is one a retry can
// plausibly survive. See the file comment for why each family sits where it
// does.
func streamResetRetryable(code http2.ErrCode) bool {
	switch code {
	case http2.ErrCodeInternal, // peer-side fault we cannot influence
		http2.ErrCodeRefusedStream,   // the spec's "not processed, try again"
		http2.ErrCodeCancel,          // the peer abandoned the stream
		http2.ErrCodeStreamClosed,    // the peer closed it before the body ended
		http2.ErrCodeEnhanceYourCalm: // rate limiting
		return true
	}
	return false
}
