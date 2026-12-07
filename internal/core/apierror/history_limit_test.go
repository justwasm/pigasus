package apierror

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

// TestHistoryLimitIsTheMeasuredRejection pins the one token that is measured:
// xingchi's Responses endpoint answers 400 `session_turn_limit_exceeded` once
// `input[]` carries 100 assistant messages (99 -> 200, 100 and 101 -> 400).
func TestHistoryLimitIsTheMeasuredRejection(t *testing.T) {
	body := `{"error":{"code":400,"message":"session_turn_limit_exceeded","status":"INVALID_ARGUMENT"}}`
	err := &HTTPError{StatusCode: http.StatusBadRequest, Body: []byte(body)}
	if !err.IsHistoryLimit() {
		t.Fatal("the measured rejection was not recognised")
	}
	if !IsHistoryLimitErr(fmt.Errorf("gateway: %w", err)) {
		t.Fatal("a wrapped rejection was not recognised")
	}
}

// TestHistoryLimitRecognisesContextLengthExceeded pins the second measured
// token: the OpenAI Responses/Completions code for the same condition, seen on
// the same endpoint failing whole web turns (2026-12-06 session log).
func TestHistoryLimitRecognisesContextLengthExceeded(t *testing.T) {
	// The exact envelope the gateway turns into an HTTPError, from the log.
	body := `{"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","param":"input","code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}}`
	err := &HTTPError{StatusCode: http.StatusBadRequest, Body: []byte(body)}
	if !err.IsHistoryLimit() {
		t.Fatal("context_length_exceeded was not recognised")
	}
	if !IsHistoryLimitErr(fmt.Errorf("remotecontrol: turn failed\ngateway: upstream 400: %w", err)) {
		t.Fatal("a wrapped context_length_exceeded was not recognised")
	}
}

// TestHistoryLimitNeedsA4xx pins the status gate: a 5xx that happened to carry
// the token is a transient failure, and compacting on it would replace history
// for nothing.
func TestHistoryLimitNeedsA4xx(t *testing.T) {
	body := `{"error":{"message":"session_turn_limit_exceeded"}}`
	for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		err := &HTTPError{StatusCode: status, Body: []byte(body)}
		if err.IsHistoryLimit() {
			t.Errorf("status %d was treated as a history rejection", status)
		}
	}
}

// TestHistoryLimitLeavesOtherRejectionsAlone pins the narrowness: a generic
// 400, and a 400 that mentions history but not this token, are not it.
func TestHistoryLimitLeavesOtherRejectionsAlone(t *testing.T) {
	for _, body := range []string{
		`{"error":{"code":400,"message":"invalid_request"}}`,
		`{"error":{"code":400,"message":"too many messages"}}`,
		``,
	} {
		err := &HTTPError{StatusCode: http.StatusBadRequest, Body: []byte(body)}
		if err.IsHistoryLimit() {
			t.Errorf("body %q was treated as a history rejection", body)
		}
	}
	if IsHistoryLimitErr(nil) {
		t.Error("nil was treated as a history rejection")
	}
	if IsHistoryLimitErr(errors.New("session_turn_limit_exceeded")) {
		t.Error("a bare error string was treated as an API error")
	}
}

// TestHistoryLimitReadsTheMessageFieldToo pins the second haystack: a body
// shape the JSON rules cannot parse still carries the token in Message().
func TestHistoryLimitReadsTheMessageFieldToo(t *testing.T) {
	err := &HTTPError{StatusCode: http.StatusBadRequest, Body: []byte("session_turn_limit_exceeded\n")}
	if !err.IsHistoryLimit() {
		t.Fatal("a non-JSON body carrying the token was not recognised")
	}
}
