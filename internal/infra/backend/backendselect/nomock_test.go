package backendselect

// nomock_test.go — a model that cannot be served is an error, not the mock.
//
// The mock answers "mock reply from model=…" and reads exactly like a real
// answer. Measured: a remote-control session answered that way for a whole
// round, and the turn looked like it had run on the remote host.

import (
	"strings"
	"testing"
)

func TestPickOrErr_UnconfiguredModelIsAnError(t *testing.T) {
	// A name that is neither a catalogue model nor a configured one. The
	// catalogue id resolver returns "" for it, so resolveConfigured cannot
	// find it.
	client, err := PickOrErr(nil, "definitely-not-a-configured-model-xyz", nil, 0, func(string) string { return "" })
	if err == nil {
		t.Fatalf("PickOrErr returned a client (%T), want an error: an unconfigured model must not be served by the mock", client)
	}
	if !strings.Contains(err.Error(), "is not configured") {
		t.Errorf("error %q does not say the model is not configured", err)
	}
	if !strings.Contains(err.Error(), "definitely-not-a-configured-model-xyz") {
		t.Errorf("error %q does not name the model", err)
	}
	// The fix has to be in the message: the user cannot act on "not configured"
	// alone.
	if !strings.Contains(err.Error(), "providers.json") {
		t.Errorf("error %q does not name the file to fix", err)
	}
}

func TestPickWithLog_StillReturnsAClientForTheMenus(t *testing.T) {
	// The signature has no error arm, and callers that merely list models must
	// keep working: they get the mock, as before.
	client := Pick(nil, "definitely-not-a-configured-model-xyz", func(string) string { return "" })
	if client == nil {
		t.Fatal("Pick returned nil; a menu that lists models still needs a client")
	}
}
