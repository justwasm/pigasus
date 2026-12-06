package rcmeshhttp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/rcmesh"
)

// fakeSession is the transport's view of a mesh session. Send plays the host:
// it decodes the frame the way rcmesh.HTTPBridge does, runs the handler, and
// feeds the proxy_response frames back to the transport.
//
// The final frame is emitted here unconditionally, which is what
// rcmesh.serveProxy does in a defer — a fake that omitted it would let a
// RoundTrip that never waits for isFinal pass, and that is precisely the bug
// this package has to avoid.
type fakeSession struct {
	peer    *Transport
	handler http.Handler
	ready   chan struct{}
	sink    func([]byte)
}

func (s *fakeSession) OfferSDP() string                          { return "" }
func (s *fakeSession) SetAnswer(string) error                    { return nil }
func (s *fakeSession) AddICECandidate(rcmesh.ICECandidate) error { return nil }
func (s *fakeSession) Ready() <-chan struct{}                    { return s.ready }
func (s *fakeSession) Authenticated() bool                       { return true }
func (s *fakeSession) Done() <-chan struct{}                     { return make(chan struct{}) }
func (s *fakeSession) Err() error                                { return nil }
func (s *fakeSession) Close() error                              { return nil }
func (s *fakeSession) SetFrameSink(sink func([]byte))            { s.sink = sink }

func (s *fakeSession) Send(frame []byte) error {
	req, err := rcmesh.DecodeProxyFrame(frame)
	if err != nil {
		return err
	}
	body := req.Payload
	if len(body) == 0 {
		body = []byte(req.PayloadText)
	}
	r := httptest.NewRequest(http.MethodPost, req.RPCPath, strings.NewReader(string(body)))
	for k, v := range req.Headers {
		r.Header.Set(k, v)
	}
	w := &capture{id: req.RequestID, peer: s.peer, header: make(http.Header)}
	s.handler.ServeHTTP(w, r)
	w.emit(nil, true) // the bridge's deferred final frame
	return nil
}

// capture turns a handler's writes into proxy_response frames.
type capture struct {
	id     string
	peer   *Transport
	header http.Header
	status int
	mu     sync.Mutex
}

func (c *capture) Header() http.Header { return c.header }

func (c *capture) WriteHeader(status int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status == 0 {
		c.status = status
	}
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status == 0 {
		c.status = http.StatusOK
	}
	c.emit(p, false)
	return len(p), nil
}

// Flush makes capture an http.Flusher, which is what a streaming handler
// asserts for. The bridge's own writer has one for the same reason.
func (c *capture) Flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status == 0 {
		c.status = http.StatusOK
	}
	c.emit(nil, false)
}

func (c *capture) emit(p []byte, final bool) {
	headers := map[string]string{}
	for k, v := range c.header {
		headers[k] = strings.Join(v, ",")
	}
	resp := map[string]any{
		"requestId":  c.id,
		"statusCode": c.status,
		"headers":    headers,
		"isFinal":    final,
	}
	if len(p) > 0 {
		resp["payloadText"] = string(p)
	}
	frame, _ := json.Marshal(map[string]any{"proxyResponse": resp})
	c.peer.Deliver(frame)
}

func newClient(t *testing.T, handler http.Handler) *http.Client {
	t.Helper()
	transport := NewTransport(nil, "client-instance")
	transport.Timeout = 5 * time.Second
	session := &fakeSession{handler: handler, ready: make(chan struct{})}
	transport.session = session
	session.peer = transport
	return &http.Client{Transport: transport}
}

func TestTransportRoundTripsAUnaryCall(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ServicePath+"GetStatus" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content-type = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{}` {
			t.Errorf("body = %q", body)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":{"level":"STATUS_LEVEL_INFO","message":"ready"}}`)
	})
	client := newClient(t, handler)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"http://host"+ServicePath+"GetStatus", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"message":"ready"`) {
		t.Fatalf("body = %s", body)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("response content-type = %q", got)
	}
}

// TestTransportStreamsEveryFrame guards the isFinal rule: a call that treated
// the first frame as the whole answer would return only the first chunk.
func TestTransportStreamsEveryFrame(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 1; i <= 3; i++ {
			fmt.Fprintf(w, "chunk%d", i)
			w.(http.Flusher).Flush()
		}
	})
	client := newClient(t, handler)

	resp, err := client.Post("http://host"+ServicePath+"StreamCascadeReactiveUpdates", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "chunk1chunk2chunk3" {
		t.Fatalf("body = %q, want all three chunks", body)
	}
}

func TestTransportRejectsPathsOutsideTheService(t *testing.T) {
	transport := NewTransport(&fakeSession{ready: make(chan struct{})}, "c")
	req, _ := http.NewRequest(http.MethodPost, "http://host/healthz", nil)
	if _, err := transport.RoundTrip(req); err == nil {
		t.Fatal("expected a path rejection")
	}
}

// TestTransportTimesOut keeps a wedged host from hanging the caller forever.
func TestTransportTimesOut(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(2 * time.Second) // never answers within the transport's budget
	})
	transport := NewTransport(nil, "c")
	transport.Timeout = 200 * time.Millisecond
	session := &fakeSession{handler: handler, ready: make(chan struct{})}
	transport.session = session
	session.peer = transport

	req, _ := http.NewRequest(http.MethodPost, "http://host"+ServicePath+"GetStatus", strings.NewReader(`{}`))
	if _, err := transport.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want a timeout", err)
	}
}
