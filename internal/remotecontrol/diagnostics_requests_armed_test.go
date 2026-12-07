package remotecontrol

import (
	"net/http"
	"testing"
)

// TestDiagnosticsRequestsDistinguishesUnarmedFromEmpty pins the honesty rule for
// the Requests view.
//
// The recorder is opt-in, so an empty list has two very different causes: no
// request was made yet, or nothing was ever recorded because the host never
// armed the recorder. Serving an empty list for both would claim "there was no
// traffic" when the truth is "this evidence does not exist here".
func TestDiagnosticsRequestsDistinguishesUnarmedFromEmpty(t *testing.T) {
	prev := RequestsRecorderArmed
	t.Cleanup(func() { RequestsRecorderArmed = prev })

	h := newDiagnosticsTestHandler(t)

	RequestsRecorderArmed = func() bool { return false }
	unarmed, _ := diagnosticsTestGET(t, h, "requests", http.StatusOK)
	availability, ok := unarmed["availability"].(map[string]any)
	if !ok || availability["status"] != "unavailable" {
		t.Fatalf("unarmed recorder did not report unavailability: %v", unarmed["availability"])
	}
	if reason, _ := availability["reason"].(string); reason == "" {
		t.Fatal("unarmed recorder was unavailable without saying why")
	}
	if _, present := unarmed["data"]; present {
		t.Fatal("unarmed recorder served a request list, which reads as \"no requests happened\"")
	}

	RequestsRecorderArmed = func() bool { return true }
	armed, _ := diagnosticsTestGET(t, h, "requests", http.StatusOK)
	if status, _ := armed["availability"].(map[string]any)["status"].(string); status != "available" {
		t.Fatalf("armed recorder reported %q, want available", status)
	}
	data := diagnosticsTestData(t, armed)
	if data["recordingArmed"] != true {
		t.Fatalf("armed recorder did not admit it records: %v", data)
	}
	if data["total"] != float64(0) {
		t.Fatalf("armed recorder with no traffic reported %v items", data["total"])
	}
}
