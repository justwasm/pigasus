// http2_stream_retry_test.go — pins the HTTP/2 RST_STREAM handling of the
// transport classifier.
//
// The failure this covers (2026-11-28):
//
//	Post "https://codexfree.xiaotuxp.com/v1/chat/completions": stream error: stream ID 81; INTERNAL_ERROR; received from peer
//	[streampipe] endpoint=… attempt=1/10 abort
//
// The value implements neither net.Error nor a syscall error, and its text
// carried none of the socket phrases, so a single per-stream reset ended the
// turn at the first attempt even though the connection itself was healthy.
package retry_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/http2"

	"github.com/justwasm/pigasus/internal/core/apierror"
	"github.com/justwasm/pigasus/internal/infra/backend/retry"
)

// TestClassifyTransportError_HTTP2StreamReset pins the code matrix: a
// peer-side reset is a connection drop, a protocol-violation reset is not.
func TestClassifyTransportError_HTTP2StreamReset(t *testing.T) {
	const endpoint = "https://codexfree.xiaotuxp.com/v1/chat/completions"
	cases := []struct {
		name string
		code http2.ErrCode
		want bool
	}{
		{"INTERNAL_ERROR", http2.ErrCodeInternal, true},
		{"REFUSED_STREAM", http2.ErrCodeRefusedStream, true},
		{"CANCEL", http2.ErrCodeCancel, true},
		{"STREAM_CLOSED", http2.ErrCodeStreamClosed, true},
		{"ENHANCE_YOUR_CALM", http2.ErrCodeEnhanceYourCalm, true},
		{"PROTOCOL_ERROR", http2.ErrCodeProtocol, false},
		{"FLOW_CONTROL_ERROR", http2.ErrCodeFlowControl, false},
		{"FRAME_SIZE_ERROR", http2.ErrCodeFrameSize, false},
		{"COMPRESSION_ERROR", http2.ErrCodeCompression, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Both shapes: bare (a body read) and *url.Error (RoundTrip).
			bare := http2.StreamError{StreamID: 81, Code: tc.code}
			wrapped := &url.Error{Op: "Post", URL: endpoint, Err: bare}
			for _, err := range []error{bare, wrapped} {
				got := retry.IsConnectionDropped(retry.ClassifyTransportError(err, endpoint))
				if got != tc.want {
					t.Errorf("IsConnectionDropped(ClassifyTransportError(%T)) = %v, want %v",
						err, got, tc.want)
				}
			}
		})
	}
}

// TestClassifyTransportError_HTTP2TextOnly covers the wording, for a peer that
// re-words the frame or a hop that is not Go.
func TestClassifyTransportError_HTTP2TextOnly(t *testing.T) {
	const endpoint = "https://codexfree.xiaotuxp.com/v1/chat/completions"
	cases := []struct {
		name string
		msg  string
		want bool
	}{
		{"stream error with peer cause", "stream error: stream ID 81; INTERNAL_ERROR; received from peer", true},
		{"stream error bare", "stream error: stream ID 81; INTERNAL_ERROR", true},
		{"connection error", "connection error: PROTOCOL_ERROR", true},
		{"server sent GOAWAY", `http2: server sent GOAWAY and closed the connection; LastStreamID=81, ErrCode=NO_ERROR, debug=""`, true},
		{"graceful shutdown GOAWAY", "http2: Transport received Server's graceful shutdown GOAWAY", true},
		{"client conn is closed", "http2: client conn is closed", true},
		{"client conn not usable", "http2: client conn not usable", true},
		{"stream closed", "http2: stream closed", true},
		// Unchanged: a decode failure is this answer's problem, not the
		// transport's.
		{"decode error", "gateway: sse decode: invalid character", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := &url.Error{Op: "Post", URL: endpoint, Err: errors.New(tc.msg)}
			got := retry.IsConnectionDropped(retry.ClassifyTransportError(err, endpoint))
			if got != tc.want {
				t.Errorf("IsConnectionDropped(ClassifyTransportError(%q)) = %v, want %v", tc.msg, got, tc.want)
			}
		})
	}
}

// TestClassifyTransportError_RealHTTP2Transport is the regression that matters
// most: a real HTTP/2 server resets the stream, and the classifier must see the
// reset in the value net/http actually hands back — produced by net/http's
// bundled http2, whose StreamError is a different Go type from the x/net one
// and only converts through its As method.
func TestClassifyTransportError_RealHTTP2Transport(t *testing.T) {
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

	classified := retry.ClassifyTransportError(err, srv.URL)
	if !retry.IsConnectionDropped(classified) {
		t.Errorf("IsConnectionDropped(ClassifyTransportError(%q)) = false, want true", err)
	}
	// The wrapping must keep the original reachable for logs and for the
	// typed checks upstream callers do.
	if !errors.Is(classified, err) {
		var cde *retry.ConnectionDroppedError
		if !errors.As(classified, &cde) || cde.Err == nil {
			t.Errorf("classified error %v does not carry the original", classified)
		}
	}
	if apierror.HTTP2StreamReset(classified) != apierror.StreamResetRetryable {
		t.Errorf("the classified error lost the reset: %v", classified)
	}
}
