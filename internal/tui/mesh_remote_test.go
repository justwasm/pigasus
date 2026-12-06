package tui

import (
	"errors"
	"strings"
	"testing"
)

// TestMeshFallbackReasonTranslatesPrecondition pins the message a user actually
// reads when the host refuses a session.
//
// The raw error is a protobuf dump. Measured against a real host, the whole
// thing was shown under "⚠ Agent Not Found", which told the user their agent
// name was wrong when the connection was the problem.
func TestMeshFallbackReasonTranslatesPrecondition(t *testing.T) {
	err := errors.New(`initiateMeshSession: HTTP 400: {
  "error": {
    "code": 400,
    "message": "Precondition check failed.",
    "status": "FAILED_PRECONDITION"
  }
}`)

	got := meshFallbackReason("pigasus-desktop", err)

	if !strings.Contains(got, "pigasus-desktop") {
		t.Errorf("message must name the host: %q", got)
	}
	if !strings.Contains(got, "not accepting a session") {
		t.Errorf("message must explain the refusal: %q", got)
	}
	// The protobuf body has no place in a one-line banner.
	for _, noise := range []string{"FAILED_PRECONDITION", `"error"`, "HTTP 400"} {
		if strings.Contains(got, noise) {
			t.Errorf("message leaks the raw body (%q): %q", noise, got)
		}
	}
	if !strings.Contains(got, "using this machine") {
		t.Errorf("message must say where the session went: %q", got)
	}
}

func TestMeshFallbackReasonNamesAMissingHost(t *testing.T) {
	got := meshFallbackReason("typo-host", errors.New(`no instance named "typo-host"`))
	if !strings.Contains(got, "no such host") {
		t.Errorf("got %q", got)
	}
}

func TestMeshFallbackReasonHandlesTheHandshakeTimeout(t *testing.T) {
	got := meshFallbackReason("h", errors.New("rcmesh: no answer: context deadline exceeded"))
	if !strings.Contains(got, "did not answer") {
		t.Errorf("got %q", got)
	}
}

// TestMeshFallbackReasonKeepsAnUnknownError keeps a failure we have no wording
// for visible rather than replacing it with a guess.
func TestMeshFallbackReasonKeepsAnUnknownError(t *testing.T) {
	got := meshFallbackReason("h", errors.New("something unexpected"))
	if !strings.Contains(got, "something unexpected") {
		t.Errorf("got %q", got)
	}
}
