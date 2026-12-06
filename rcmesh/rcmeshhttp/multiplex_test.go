package rcmeshhttp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// deadSession is a session whose transport has gone away, which is what a host
// restart looks like from the client side.
type deadSession struct {
	fakeSession
	dead chan struct{}
	once sync.Once
}

func (s *deadSession) Done() <-chan struct{} { return s.dead }
func (s *deadSession) Send([]byte) error     { return nil } // never answered
func (s *deadSession) kill()                 { s.once.Do(func() { close(s.dead) }) }

// TestTransportMultiplexesConcurrentCalls holds the doc comment to its claim:
// request ids keep concurrent calls apart on the session's single DataChannel.
// Without per-call ids the answers would interleave into the wrong callers.
func TestTransportMultiplexesConcurrentCalls(t *testing.T) {
	// Echo the caller's marker back, with a per-path delay so the calls finish
	// out of order — which is the case a single shared buffer would corrupt.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		marker := string(body)
		switch {
		case strings.HasSuffix(r.URL.Path, "Slow"):
			time.Sleep(60 * time.Millisecond)
		case strings.HasSuffix(r.URL.Path, "Medium"):
			time.Sleep(30 * time.Millisecond)
		}
		fmt.Fprintf(w, `{"echo":%q}`, marker)
	})
	client := newClient(t, handler)

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	bodies := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			method := []string{"Fast", "Medium", "Slow"}[i%3]
			marker := fmt.Sprintf("call-%d", i)
			resp, err := client.Post("http://host"+ServicePath+method, "application/json", strings.NewReader(marker))
			if err != nil {
				errs[i] = err
				return
			}
			defer resp.Body.Close()
			buf := make([]byte, 256)
			n, _ := resp.Body.Read(buf)
			bodies[i] = string(buf[:n])
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("call %d: %v", i, errs[i])
		}
		want := fmt.Sprintf(`{"echo":"call-%d"}`, i)
		if bodies[i] != want {
			t.Errorf("call %d got %s, want %s", i, bodies[i], want)
		}
	}
}

// TestTransportFailsFastWhenTheSessionDies pins the behaviour a host restart
// needs: a pending call must return an error promptly rather than sit out its
// whole timeout, because "authenticated and then silent" is indistinguishable
// from a slow host and hides the real failure.
func TestTransportFailsFastWhenTheSessionDies(t *testing.T) {
	transport := NewTransport(nil, "c")
	transport.Timeout = 10 * time.Second // far longer than this test may take
	session := &deadSession{dead: make(chan struct{})}
	session.handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	session.ready = make(chan struct{})
	transport.session = session
	session.peer = transport

	done := make(chan error, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, "http://host"+ServicePath+"GetStatus", strings.NewReader(`{}`))
		_, err := transport.RoundTrip(req)
		done <- err
	}()

	time.Sleep(50 * time.Millisecond) // let the call register
	session.kill()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected an error when the session died")
		}
		if !strings.Contains(err.Error(), "session") && !strings.Contains(err.Error(), "closed") {
			t.Fatalf("err = %v, want a session/closed error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("call did not fail fast: it waited out the 10s timeout")
	}
}

var _ = httptest.NewRequest
