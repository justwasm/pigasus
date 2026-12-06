package agentturn

import (
	"testing"

	"github.com/justwasm/pigasus/agentlink"
)

// TestMeshEngineEmitsTheErrorActionably pins the one piece of judgement in the
// mesh engine's frame emission: "Precondition check failed" is what the cloud
// says when the host is already serving a session, and the raw text tells a user
// nothing they can act on.
func TestMeshEngineEmitsTheErrorActionably(t *testing.T) {
	out := make(chan agentlink.Frame, 1)
	emitMeshError(out, errString("initiateMeshSession: HTTP 400: Precondition check failed."))

	frame := <-out
	if frame.Kind != agentlink.KindResult {
		t.Fatalf("kind = %v, want Result", frame.Kind)
	}
	if frame.Error == "" {
		t.Fatal("no error text")
	}
	if !contains(frame.Error, "busy with another session") {
		t.Errorf("error is not actionable: %q", frame.Error)
	}
}

// TestMeshEnginePassesOtherErrorsThrough keeps the wrapper from swallowing a
// failure it does not understand.
func TestMeshEnginePassesOtherErrorsThrough(t *testing.T) {
	out := make(chan agentlink.Frame, 1)
	emitMeshError(out, errString("dial: no route to host"))

	frame := <-out
	if frame.Error != "dial: no route to host" {
		t.Fatalf("error = %q", frame.Error)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
