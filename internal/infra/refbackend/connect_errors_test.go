package refbackend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/justwasm/pigasus/remotetransport"
)

// TestWatchAgentRemoteSessionForwarding pins the request and response bytes.
func TestWatchAgentRemoteSessionForwarding(t *testing.T) {
	const request = `{"sessionId":"pixelbot-session","metadata":{"client":"PixelBot"}}`
	want := []string{`{"sessionId":"pixelbot-session","state":"connected"}`, `{"state":"closed"}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != ServicePath+"WatchAgentRemoteSession" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		for key, value := range map[string]string{"Content-Type": "application/connect+json", "Accept": "application/connect+json", "Connect-Protocol-Version": "1", csrfHeader: "test-token"} {
			if got := r.Header.Get(key); got != value {
				t.Errorf("%s = %q, want %q", key, got, value)
			}
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, connectEnvelope([]byte(request))) {
			t.Errorf("request body = %q, %v", body, err)
		}
		w.Header().Set("Content-Type", "application/connect+json")
		for _, frame := range want {
			_, _ = w.Write(connectEnvelope([]byte(frame)))
		}
		_, _ = w.Write(remotetransport.ConnectEnvelope(remotetransport.ConnectFlagEndStream, []byte(`{"metadata":{}}`)))
	}))
	defer srv.Close()
	disp := newErrorTestDispatcher(t, srv.URL)
	var got []string
	handled, err := disp.DispatchStream(context.Background(), "WatchAgentRemoteSession", request, func(raw json.RawMessage) error {
		got = append(got, string(raw))
		return nil
	})
	if !handled || err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("stream = %v, %v, %v; want %v", handled, err, got, want)
	}
}

// TestForwardConnectErrors ensures structured codes outrank method-missing text.
func TestForwardConnectErrors(t *testing.T) {
	for _, code := range []connect.Code{connect.CodePermissionDenied, connect.CodeUnimplemented, connect.CodeCanceled, connect.CodeNotFound} {
		for _, streaming := range []bool{false, true} {
			name := code.String() + "/unary"
			if streaming {
				name = code.String() + "/stream"
			}
			t.Run(name, func(t *testing.T) {
				const message = "session not found; guarded backend failure"
				wire, err := json.Marshal(map[string]string{"code": code.String(), "message": message})
				if err != nil {
					t.Fatal(err)
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if streaming {
						w.Header().Set("Content-Type", "application/connect+json")
						_, _ = w.Write(connectEnvelope([]byte(`{"state":"pending"}`)))
						_, _ = w.Write(remotetransport.ConnectEnvelope(remotetransport.ConnectFlagEndStream, append(append([]byte(`{"error":`), wire...), '}')))
					} else {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusForbidden)
						_, _ = w.Write(wire)
					}
				}))
				defer srv.Close()
				disp := newErrorTestDispatcher(t, srv.URL)
				if streaming {
					count := 0
					handled, streamErr := disp.DispatchStream(context.Background(), "WatchAgentRemoteSession", "{}", func(json.RawMessage) error { count++; return nil })
					if !handled || count != 1 {
						t.Fatalf("handled=%v, frames=%d", handled, count)
					}
					err = streamErr
				} else {
					_, err = disp.DispatchDirect(context.Background(), "GetUserStatus", "{}")
				}
				assertConnectError(t, err, code, message)
			})
		}
	}
}

// TestDispatchStreamHTTPError covers errors sent before streaming begins.
func TestDispatchStreamHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"code":"permission_denied","message":"session not found"}`)
	}))
	defer srv.Close()
	disp := newErrorTestDispatcher(t, srv.URL)
	handled, err := disp.DispatchStream(context.Background(), "WatchAgentRemoteSession", "{}", func(json.RawMessage) error {
		t.Error("unexpected frame")
		return nil
	})
	if !handled {
		t.Fatal("stream not handled")
	}
	assertConnectError(t, err, connect.CodePermissionDenied, "session not found")
}

// TestPumpEnvelopesFailures keeps incomplete frames and terminal errors visible.
func TestPumpEnvelopesFailures(t *testing.T) {
	for name, data := range map[string][]byte{
		"header":  {0, 0},
		"message": {0, 0, 0, 0, 3, '{'},
	} {
		t.Run(name, func(t *testing.T) {
			err := pumpEnvelopes(bytes.NewReader(data), func(json.RawMessage) error { t.Error("unexpected frame"); return nil })
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("error = %v, want unexpected EOF", err)
			}
		})
	}
	for _, terminal := range []string{`{`, `{"error":{}}`} {
		err := pumpEnvelopes(bytes.NewReader(remotetransport.ConnectEnvelope(remotetransport.ConnectFlagEndStream, []byte(terminal))), nil)
		if err == nil {
			t.Fatalf("terminal %q was accepted", terminal)
		}
	}
	sentinel := errors.New("consumer stopped")
	if err := pumpEnvelopes(bytes.NewReader(connectEnvelope([]byte(`{}`))), func(json.RawMessage) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("emit error = %v", err)
	}
}

// TestWatchAgentRemoteSessionCancellation checks cancellation during a live read.
func TestWatchAgentRemoteSessionCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/connect+json")
		_, _ = w.Write(connectEnvelope([]byte(`{"state":"connected"}`)))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	disp := newErrorTestDispatcher(t, srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	count := 0
	handled, err := disp.DispatchStream(ctx, "WatchAgentRemoteSession", "{}", func(json.RawMessage) error {
		count++
		cancel()
		return nil
	})
	if !handled || count != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("stream = %v, frames=%d, error=%v", handled, count, err)
	}
}

// newErrorTestDispatcher uses an already-known test token, without discovery traffic.
func newErrorTestDispatcher(t *testing.T, base string) *Dispatcher {
	t.Helper()
	disp, err := New(base)
	if err != nil {
		t.Fatal(err)
	}
	disp.token = "test-token"
	return disp
}

// assertConnectError checks both the typed code and the original upstream message.
func assertConnectError(t *testing.T, err error, code connect.Code, message string) {
	t.Helper()
	var typed *connect.Error
	if !errors.As(err, &typed) {
		t.Fatalf("error = %v (%T), want *connect.Error", err, err)
	}
	if typed.Code() != code || typed.Message() != message {
		t.Fatalf("error = %s %q, want %s %q", typed.Code(), typed.Message(), code, message)
	}
}
