package apierror

import (
	"errors"
	"net/http"
	"testing"
)

// TestFiveHourLimitIsAQuotaNotATransientFailure is the CLI half of the
// 1.5.25 fix: the rolling 5-hour limit must stop the turn instead of being
// retried, and it must reach the user with the reference's sentence.
func TestFiveHourLimitIsAQuotaNotATransientFailure(t *testing.T) {
	body := `{"error":{"code":429,"message":"You have reached your 5-hour usage limit. Please try again later.","status":"RESOURCE_EXHAUSTED"}}`
	err := &HTTPError{StatusCode: http.StatusTooManyRequests, Body: []byte(body)}

	if !err.IsQuotaReached() {
		t.Fatal("the 5-hour limit was not classified as a quota")
	}
	if got := FiveHourLimitMessageErr(err); got != FiveHourLimitMessage {
		t.Fatalf("FiveHourLimitMessageErr() = %q, want %q", got, FiveHourLimitMessage)
	}
}

// TestFiveHourLimitMatchesTheSpacedSpelling pins the second spelling the
// upstream message uses.
func TestFiveHourLimitMatchesTheSpacedSpelling(t *testing.T) {
	err := &HTTPError{StatusCode: http.StatusForbidden, Body: []byte(`{"error":{"message":"Your 5 hour usage limit has been reached."}}`)}
	if got := FiveHourLimitMessageErr(err); got != FiveHourLimitMessage {
		t.Fatalf("FiveHourLimitMessageErr() = %q, want %q", got, FiveHourLimitMessage)
	}
}

// TestFiveHourLimitNeedsTheSpecificWording pins that the branch does not
// swallow every quota failure: a weekly quota keeps its own message.
func TestFiveHourLimitNeedsTheSpecificWording(t *testing.T) {
	err := &HTTPError{StatusCode: http.StatusTooManyRequests, Body: []byte(`{"error":{"message":"You have reached your weekly quota.","status":"RESOURCE_EXHAUSTED"}}`)}
	if got := FiveHourLimitMessageErr(err); got != "" {
		t.Fatalf("a weekly quota was reported as the 5-hour limit: %q", got)
	}
}

// TestFiveHourLimitUnwrapsTheTransport pins the errors.As walk: the turn
// loop wraps the provider error several times.
func TestFiveHourLimitUnwrapsTheTransport(t *testing.T) {
	inner := &HTTPError{StatusCode: http.StatusTooManyRequests, Body: []byte(`{"error":{"message":"5-hour usage limit reached"}}`)}
	err := errors.Join(errors.New("agent: open stream"), inner)
	if got := FiveHourLimitMessageErr(err); got != FiveHourLimitMessage {
		t.Fatalf("FiveHourLimitMessageErr(wrapped) = %q", got)
	}
}
