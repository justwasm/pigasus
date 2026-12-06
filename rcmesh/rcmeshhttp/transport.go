// Package rcmeshhttp carries ordinary HTTP requests over an authenticated
// rcmesh session.
//
// The turn engine already speaks HTTP to a language server:
//
//	POST /exa.language_server_pb.LanguageServerService/<Method>
//
// locally against the clone's own dispatcher, or over a socket against the
// reference. Driving a *remote* host needs no new protocol — the mesh session
// terminates at the host's own http.Handler, and rcmesh.HTTPBridge turns each
// inbound frame back into an HTTP request there. So the whole client side is a
// RoundTripper: marshal the request into the frame the bridge expects, write
// it, and rebuild an http.Response from the frames that come back.
//
//	transport := rcmeshhttp.NewTransport(session)
//	client := &http.Client{Transport: transport}
//	// client.Post(base+ServicePath+"GetStatus", ...) now runs on the host
//
// # Frame contract
//
// The bridge reads ConnectInstanceRequestV2.proxy_request and writes
// ConnectInstanceResponseV2.proxy_response. Both are protojson, and both have
// a `payload`/`payloadText` oneof: text when the body is valid UTF-8, bytes
// otherwise. A response is one or more frames followed by a final frame; a
// server-streaming call is just several non-final frames.
//
// # Evidence
//
// 【一手】 measured against a live host: the reply to GetStatus arrives as a
// 242-byte data frame and then a 189-byte final frame with `isFinal: true` and
// an empty payloadText. Treating the first frame as the whole answer works for
// unary calls and silently truncates streams, so the reader waits for isFinal.
package rcmeshhttp

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/justwasm/pigasus/lsproto"
	"github.com/justwasm/pigasus/rcmesh"
)

// ServicePath is the prefix every language-server RPC carries. The bridge
// rejects anything else, so a transport that does not check it would surface
// the host's refusal as a confusing 500 instead of a local error.
const ServicePath = "/exa.language_server_pb.LanguageServerService/"

// frame is the subset of ConnectInstanceResponseV2 this transport reads.
type frame struct {
	ProxyResponse *struct {
		RequestID   string            `json:"requestId"`
		StatusCode  int               `json:"statusCode"`
		Headers     map[string]string `json:"headers"`
		IsFinal     bool              `json:"isFinal"`
		Payload     []byte            `json:"payload"`
		PayloadText string            `json:"payloadText"`
	} `json:"proxyResponse"`
}

// Transport is an http.RoundTripper backed by one mesh session.
//
// It multiplexes by request id: each RoundTrip reserves an id, and the single
// reader goroutine dispatches frames to the matching call. A mesh session has
// one DataChannel, so a second concurrent reader would steal frames from the
// first — hence the shared read loop rather than a per-call one.
type Transport struct {
	session rcmesh.OfferSession
	// InstanceID identifies this client in the envelope's instanceUuid.
	InstanceID string
	// Timeout bounds one call when the request context carries no deadline.
	Timeout time.Duration

	// frames counts inbound frames, which is how a caller tells a unary
	// answer (data + final) from a stream (many data frames + final).
	frames  int64
	mu      sync.Mutex
	nextID  int64
	pending map[string]*call
	readErr error
	once    sync.Once
	done    chan struct{}
}

// call is one in-flight RoundTrip.
//
// A call has two lifetimes, and they are why streaming works at all:
//
//   - the *header* lifetime ends when the first frame carrying a status
//     arrives, which is enough to return an http.Response;
//   - the *body* lifetime ends at the final frame.
//
// A unary call collapses both. A server-stream returns the response as soon as
// the header is known and keeps appending to the body, which is what makes a
// long-lived subscription readable instead of a timeout.
type call struct {
	status int
	header http.Header
	body   bytes.Buffer
	// readyed closes when the status and headers are known.
	readyed chan struct{}
	// wake carries one signal per append, for a parked streaming reader.
	wake chan struct{}
	// final closes at the final frame.
	final  chan struct{}
	mu     sync.Mutex
	closed bool
	// streaming requests the two-phase lifetime above.
	streaming bool
}

// NewTransport returns a transport over an authenticated session.
//
// The caller must route the session's inbound frames to Deliver — typically by
// installing Deliver as the frame sink — before the first RoundTrip, or every
// call will time out. The session must already be authenticated: before that,
// the channel carries only handshake frames.
func NewTransport(session rcmesh.OfferSession, instanceID string) *Transport {
	t := &Transport{
		session:    session,
		InstanceID: instanceID,
		Timeout:    60 * time.Second,
		pending:    make(map[string]*call),
		done:       make(chan struct{}),
	}
	return t
}

// Frames reports how many inbound frames the transport has routed, including
// the final empty one. It exists so a caller can tell a unary answer from a
// stream without decoding the frames itself.
func (t *Transport) Frames() int64 { return atomic.LoadInt64(&t.frames) }

// Close releases every pending call and refuses new ones. The session itself
// is the caller's to close.
func (t *Transport) Close() error {
	t.once.Do(func() {
		close(t.done)
		t.fail(errors.New("rcmeshhttp: transport closed"))
	})
	return nil
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil {
		return nil, errors.New("rcmeshhttp: request has no URL")
	}
	if !strings.HasPrefix(req.URL.Path, ServicePath) {
		return nil, fmt.Errorf("rcmeshhttp: %q is outside LanguageServerService", req.URL.Path)
	}
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}
	requestHeaders := headerMap(req.Header)
	// A server-streaming call has to be marked as one. The reference's handler
	// accepts either the Connect streaming content type or this flag; a plain
	// application/json request for a streaming method answers 415 Unsupported
	// Media Type, measured against agy 1.5.20. The flag is the one that does not
	// change the body encoding, so a caller keeps posting plain JSON.
	if isServerStreaming(req.URL.Path) {
		if requestHeaders == nil {
			requestHeaders = map[string]string{}
		}
		requestHeaders["x-is-streaming"] = "true"
	}

	id := strconv.FormatInt(atomic.AddInt64(&t.nextID, 1), 10)
	streaming := isServerStreaming(req.URL.Path)
	c := &call{
		header:    make(http.Header),
		readyed:   make(chan struct{}),
		wake:      make(chan struct{}, 1),
		final:     make(chan struct{}),
		streaming: streaming,
	}
	// A streaming request carries a Connect envelope, not plain JSON: a
	// five-byte header (flags, then a big-endian length) and the message. The
	// reference rejects a plain application/json body for a streaming method
	// with 415, measured against agy 1.5.20, and the content type has to say
	// so as well.
	payloadText := string(body)
	if streaming {
		envelope := make([]byte, 5, 5+len(body))
		binary.BigEndian.PutUint32(envelope[1:], uint32(len(body)))
		payloadText = string(append(envelope, body...))
		if requestHeaders == nil {
			requestHeaders = map[string]string{}
		}
		requestHeaders["Content-Type"] = "application/connect+json"
		requestHeaders["x-is-streaming"] = "true"
	}

	t.mu.Lock()
	if t.readErr != nil {
		t.mu.Unlock()
		return nil, t.readErr
	}
	t.pending[id] = c
	t.mu.Unlock()
	defer func() {
		// A streaming call keeps its entry until the body is drained, so the
		// cleanup is owned by the response body instead.
		if streaming {
			return
		}
		t.mu.Lock()
		delete(t.pending, id)
		t.mu.Unlock()
	}()

	envelope, err := json.Marshal(map[string]any{
		"instanceUuid": t.InstanceID,
		"proxyRequest": map[string]any{
			"requestId":   id,
			"rpcPath":     req.URL.Path,
			"headers":     requestHeaders,
			"payloadText": payloadText,
			"isFinal":     true,
		},
	})
	if err != nil {
		return nil, err
	}
	// The send must not block the timeout: a host that has stopped reading
	// makes Send block on flow control, and a caller that waited for Send
	// before arming its timer would hang past its own deadline. Frames are
	// written asynchronously; the timer below is what bounds the call.
	go func() {
		if err := t.session.Send(envelope); err != nil {
			t.mu.Lock()
			if t.readErr == nil {
				t.readErr = fmt.Errorf("rcmeshhttp: send: %w", err)
			}
			t.mu.Unlock()
		}
	}()

	timeout := t.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	// A stream returns as soon as its headers are known; a unary call waits for
	// the final frame because its whole answer is in it.
	waitFor := c.final
	if streaming {
		waitFor = c.readyed
	}
	select {
	case <-waitFor:
	case <-timer.C:
		return nil, fmt.Errorf("rcmeshhttp: %s timed out after %s", req.URL.Path, timeout)
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-t.done:
		return nil, errors.New("rcmeshhttp: transport closed")
	case <-t.sessionGone():
		// A host restart closes the session. Without this the caller sits out
		// its whole timeout, which reads as "slow host" and hides the real
		// failure — the same shape as the "authenticated and then deaf" bug.
		return nil, fmt.Errorf("rcmeshhttp: session closed during %s", req.URL.Path)
	}

	c.mu.Lock()
	status := c.status
	headers := c.header.Clone()
	c.mu.Unlock()
	if status == 0 {
		status = http.StatusOK
	}
	resp := &http.Response{
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		StatusCode: status,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     headers,
		Request:    req,
	}
	if streaming {
		resp.Body = &streamBody{call: c, transport: t, id: id}
		resp.ContentLength = -1
		return resp, nil
	}
	c.mu.Lock()
	payload := append([]byte(nil), c.body.Bytes()...)
	c.mu.Unlock()
	resp.Body = io.NopCloser(bytes.NewReader(payload))
	resp.ContentLength = int64(len(payload))
	return resp, nil
}

// streamBody is a response body that reads frames as they arrive.
//
// Read blocks until the next frame appends bytes or the stream ends, which is
// what a subscription needs: the caller reads a chunk per event instead of
// waiting for a final frame that a subscription never sends.
type streamBody struct {
	call      *call
	transport *Transport
	id        string
	once      sync.Once
}

func (b *streamBody) Read(p []byte) (int, error) {
	for {
		b.call.mu.Lock()
		if b.call.body.Len() > 0 {
			n, _ := b.call.body.Read(p)
			b.call.mu.Unlock()
			return n, nil
		}
		ended := b.call.closed
		b.call.mu.Unlock()
		if ended {
			return 0, io.EOF
		}
		select {
		case <-b.call.wake:
		case <-b.call.final:
		case <-b.transport.done:
			return 0, errors.New("rcmeshhttp: transport closed")
		case <-b.transport.sessionGone():
			return 0, errors.New("rcmeshhttp: session closed during the stream")
		}
	}
}

// Close releases the call's bookkeeping. The host keeps sending until it sees
// a cancel, which the caller can trigger with x-cancel-request; this only stops
// local delivery.
func (b *streamBody) Close() error {
	b.once.Do(func() {
		b.transport.mu.Lock()
		delete(b.transport.pending, b.id)
		b.transport.mu.Unlock()
	})
	return nil
}

// Deliver routes one inbound frame. It is safe to call from the session's
// frame sink; unknown request ids are ignored, because a session may carry
// frames for a call that already timed out.
func (t *Transport) Deliver(data []byte) {
	var f frame
	if err := json.Unmarshal(data, &f); err != nil || f.ProxyResponse == nil {
		return
	}
	r := f.ProxyResponse
	atomic.AddInt64(&t.frames, 1)
	t.mu.Lock()
	c := t.pending[r.RequestID]
	t.mu.Unlock()
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if c.status == 0 && r.StatusCode != 0 {
		c.status = r.StatusCode
	}
	for key, value := range r.Headers {
		c.header.Set(key, value)
	}
	switch {
	case len(r.Payload) > 0:
		c.body.Write(r.Payload)
	case r.PayloadText != "":
		c.body.WriteString(r.PayloadText)
	}
	if r.IsFinal {
		c.closed = true
		close(c.final)
	}
	// A streaming reader parked in Read has to learn about every append, not
	// just the final frame; a unary caller only needs the final one.
	if c.streaming {
		select {
		case c.wake <- struct{}{}:
		default:
		}
		select {
		case <-c.readyed:
		default:
			close(c.readyed)
		}
	}
}

// readyed closes once, signalling that the status and headers are known.
func (c *call) signalReady() {
	select {
	case <-c.readyed:
	default:
		close(c.readyed)
	}
}

// sessionGone reports the session's shutdown channel, or nil when the
// transport has no session yet (which makes the select arm inert).
func (t *Transport) sessionGone() <-chan struct{} {
	if t.session == nil {
		return nil
	}
	return t.session.Done()
}

// fail records a terminal error and releases every pending call.
func (t *Transport) fail(err error) {
	t.mu.Lock()
	if t.readErr == nil {
		t.readErr = err
	}
	pending := t.pending
	t.pending = make(map[string]*call)
	t.mu.Unlock()
	for _, c := range pending {
		c.mu.Lock()
		if !c.closed {
			c.closed = true
			close(c.final)
		}
		c.mu.Unlock()
	}
}

// isServerStreaming reports whether the method is server-streaming.
//
// The transport cannot ask the dispatcher, so it uses the descriptor closure
// the frontend already embeds (lsproto). A method the closure does not know is
// treated as unary: guessing "streaming" would change the request shape for
// every unrecognized method, and an unmarked stream fails loudly with 415
// rather than silently.
func isServerStreaming(path string) bool {
	method := strings.TrimPrefix(path, ServicePath)
	codec, err := lsproto.Shared()
	if err != nil {
		return false
	}
	return codec.IsServerStreaming(method)
}

func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}
	defer req.Body.Close()
	return io.ReadAll(io.LimitReader(req.Body, int64(rcmesh.MaxFrameBytes)))
}

func headerMap(header http.Header) map[string]string {
	if len(header) == 0 {
		return nil
	}
	out := make(map[string]string, len(header))
	for key, values := range header {
		out[key] = strings.Join(values, ",")
	}
	return out
}
