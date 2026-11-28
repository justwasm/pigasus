// http2_stream_test.go — pins the typed RST_STREAM classification.
//
// The production failure this covers (2026-11-28):
//
//	Post "https://codexfree.xiaotuxp.com/v1/chat/completions": stream error: stream ID 81; INTERNAL_ERROR; received from peer
//
// ended the turn at attempt 1/10 with no transport retry, no auto-continue and
// no failover, because that value implements neither net.Error nor any syscall
// error and its text carried none of the socket phrases the classifiers
// looked for.
package apierror

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/http2"
)

func TestHTTP2StreamReset_CodeMatrix(t *testing.T) {
	cases := []struct {
		name string
		code http2.ErrCode
		want StreamResetKind
	}{
		// Retryable: the peer's problem, not the request's.
		{"INTERNAL_ERROR", http2.ErrCodeInternal, StreamResetRetryable},
		{"REFUSED_STREAM", http2.ErrCodeRefusedStream, StreamResetRetryable},
		{"CANCEL", http2.ErrCodeCancel, StreamResetRetryable},
		{"STREAM_CLOSED", http2.ErrCodeStreamClosed, StreamResetRetryable},
		{"ENHANCE_YOUR_CALM", http2.ErrCodeEnhanceYourCalm, StreamResetRetryable},

		// Terminal: the request is wrong or the peer cannot talk to us.
		// Retrying reproduces the failure.
		{"PROTOCOL_ERROR", http2.ErrCodeProtocol, StreamResetTerminal},
		{"FLOW_CONTROL_ERROR", http2.ErrCodeFlowControl, StreamResetTerminal},
		{"FRAME_SIZE_ERROR", http2.ErrCodeFrameSize, StreamResetTerminal},
		{"COMPRESSION_ERROR", http2.ErrCodeCompression, StreamResetTerminal},
		{"HTTP_1_1_REQUIRED", http2.ErrCodeHTTP11Required, StreamResetTerminal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := http2.StreamError{StreamID: 81, Code: tc.code}
			if got := HTTP2StreamReset(err); got != tc.want {
				t.Errorf("HTTP2StreamReset(%v) = %v, want %v", tc.code, got, tc.want)
			}
		})
	}
}

func TestHTTP2StreamReset_NotAStreamReset(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"nil", nil},
		{"plain error", errors.New("stream error: stream ID 81; INTERNAL_ERROR")},
		{"url.Error without a StreamError", &url.Error{Op: "Post", URL: "https://example.com", Err: errors.New("boom")}},
		{"connection error", http2.ConnectionError(http2.ErrCodeProtocol)},
		{"context canceled", errors.New("context canceled")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTTP2StreamReset(tc.err); got != StreamResetNone {
				t.Errorf("HTTP2StreamReset(%v) = %v, want StreamResetNone", tc.err, got)
			}
		})
	}
}

func TestHTTP2StreamReset_ThroughURLError(t *testing.T) {
	// The shape the session log shows: RoundTrip wraps the stream error in
	// *url.Error. errors.As must still find the reset underneath.
	err := &url.Error{
		Op:  "Post",
		URL: "https://codexfree.xiaotuxp.com/v1/chat/completions",
		Err: http2.StreamError{StreamID: 81, Code: http2.ErrCodeInternal},
	}
	if got := HTTP2StreamReset(err); got != StreamResetRetryable {
		t.Errorf("HTTP2StreamReset(wrapped) = %v, want StreamResetRetryable", got)
	}
}

// TestHTTP2StreamReset_RealTransport is the regression that matters: it makes
// a real net/http HTTP/2 server abort mid-stream and checks that the value the
// client actually receives — produced by net/http's *bundled* http2, whose
// StreamError is a different Go type — converts through its As method into the
// x/net type this package asks for.
//
// http.ErrAbortHandler is the standard way to reset a stream without a stack
// trace on stderr; it produces exactly the production shape.
func TestHTTP2StreamReset_RealTransport(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic(http.ErrAbortHandler)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", strings.NewReader(`{"stream":true}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err == nil {
		buf := make([]byte, 4096)
		for {
			if _, rerr := resp.Body.Read(buf); rerr != nil {
				err = rerr
				break
			}
		}
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("the server aborted the stream but the client reported no error")
	}
	if !strings.Contains(err.Error(), "stream error: stream ID") {
		t.Fatalf("unexpected error shape: %v", err)
	}
	if got := HTTP2StreamReset(err); got != StreamResetRetryable {
		t.Errorf("HTTP2StreamReset(real transport error %q) = %v, want StreamResetRetryable", err, got)
	}
}

func TestIsConnectionDroppedErr_HTTP2(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"typed INTERNAL_ERROR", http2.StreamError{StreamID: 81, Code: http2.ErrCodeInternal}, true},
		{"typed PROTOCOL_ERROR", http2.StreamError{StreamID: 81, Code: http2.ErrCodeProtocol}, false},
		{"text-only stream error", errors.New("stream error: stream ID 81; INTERNAL_ERROR; received from peer"), true},
		{"connection-level GOAWAY", errors.New("http2: server sent GOAWAY and closed the connection; LastStreamID=81, ErrCode=NO_ERROR, debug=\"\""), true},
		{"client conn closed", errors.New("http2: client conn is closed"), true},
		{"client conn not usable", errors.New("http2: client conn not usable"), true},
		{"graceful shutdown GOAWAY", errors.New("http2: Transport received Server's graceful shutdown GOAWAY"), true},
		{"stream closed", errors.New("http2: stream closed"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsConnectionDroppedErr(tc.err); got != tc.want {
				t.Errorf("IsConnectionDroppedErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
