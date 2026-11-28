// failover_eligibility_test.go — pins IsFailoverEligible's treatment of the
// transport error shapes a *url.Error introduces.
//
// net/http wraps every RoundTrip failure in *url.Error, and that type satisfies
// net.Error structurally: it has Timeout() and Temporary(), both delegating to
// its cause. A bare errors.As(err, &netErr) therefore answered "eligible" for
// every transport failure — including the ones no other target could serve and
// the ones a retry would only reproduce.
package failover

import (
	"errors"
	"fmt"
	"net/url"
	"testing"

	"golang.org/x/net/http2"
)

// TestIsFailoverEligible_URLErrorIsNotBlanketEligible is the regression: a
// *url.Error around an error with no transient signal must not be eligible
// merely because the wrapper looks like a net.Error.
func TestIsFailoverEligible_URLErrorIsNotBlanketEligible(t *testing.T) {
	const endpoint = "https://example.invalid/v1/chat/completions"

	cases := []struct {
		name  string
		inner error
		want  bool
	}{
		// No transient signal at all: a malformed request, a schema
		// rejection, a decode failure. Another target would say the same.
		{"plain application error", errors.New("invalid request: unknown field"), false},
		{"decode error", errors.New("gateway: sse decode: invalid character"), false},
		{"terminal http2 reset", http2.StreamError{StreamID: 81, Code: http2.ErrCodeProtocol}, false},

		// Real transport failures stay eligible.
		{"retryable http2 reset", http2.StreamError{StreamID: 81, Code: http2.ErrCodeInternal}, true},
		{"connection reset", errors.New("read tcp: connection reset by peer"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := &url.Error{Op: "Post", URL: endpoint, Err: tc.inner}
			if got := IsFailoverEligible(err); got != tc.want {
				t.Errorf("IsFailoverEligible(url.Error{Err: %v}) = %v, want %v", tc.inner, got, tc.want)
			}
		})
	}
}

// TestIsFailoverEligible_WrapperDelegationStillCounts guards the narrowing:
// the delegation *url.Error does for a real timeout is a signal worth acting
// on, so a wrapper whose cause reports a timeout must stay eligible.
func TestIsFailoverEligible_WrapperDelegationStillCounts(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"refused connection", &urlErr{op: "Post", url: "https://example.invalid", err: fmt.Errorf("dial tcp: connect: connection refused")}, true},
		{"timeout", &urlErr{op: "Post", url: "https://example.invalid", err: fmt.Errorf("read tcp: i/o timeout"), timeout: true}, true},
		{"no transient signal", &urlErr{op: "Post", url: "https://example.invalid", err: errors.New("invalid request")}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsFailoverEligible(tc.err); got != tc.want {
				t.Errorf("IsFailoverEligible(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// urlErr mirrors *url.Error's net.Error surface without depending on a live
// transport: it satisfies net.Error structurally, which is exactly the
// property that made the old blanket errors.As answer wrong.
type urlErr struct {
	op, url   string
	err       error
	timeout   bool
	temporary bool
}

func (e *urlErr) Error() string   { return fmt.Sprintf("%s %q: %s", e.op, e.url, e.err) }
func (e *urlErr) Unwrap() error   { return e.err }
func (e *urlErr) Timeout() bool   { return e.timeout }
func (e *urlErr) Temporary() bool { return e.temporary }
