package meshdial

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDecodeMeshSessionReadsProtojsonInt64 pins the trap that made a live dial
// fail with "cannot unmarshal object into Go value of type []jsontext.Value":
// signalingTimeoutMs is an int64, and protojson renders int64 as a *string*, so
// decoding into an int rejects the whole response and pushes it down the
// grpc-web branch.
func TestDecodeMeshSessionReadsProtojsonInt64(t *testing.T) {
	raw := []byte(`{
		"sessionId": "abc",
		"stunServers": ["stun:stun.l.google.com:19302"],
		"turnServers": ["{\"urls\":[\"turn:1.2.3.4:3478\"],\"username\":\"u\",\"credential\":\"c\"}"],
		"signalingTimeoutMs": "15000"
	}`)
	sess, err := decodeMeshSession(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if sess.SessionID != "abc" {
		t.Errorf("session id = %q", sess.SessionID)
	}
	// The cloud window is a floor, not a value: a TURN-relayed path needs
	// longer than 15s, so the dial budget must not shrink to it.
	if sess.SignalingTimeout < 15_000_000_000 {
		t.Errorf("signaling timeout = %v, want at least 15s", sess.SignalingTimeout)
	}
	if len(sess.ICEServers) != 2 {
		t.Fatalf("ice servers = %d, want stun + turn", len(sess.ICEServers))
	}
	var turn bool
	for _, s := range sess.ICEServers {
		if s.Username == "u" && s.Credential == "c" {
			turn = true
		}
	}
	if !turn {
		t.Error("the TURN entry lost its credentials")
	}
}

func TestDecodeMeshSessionRejectsAnUnreadableBody(t *testing.T) {
	if _, err := decodeMeshSession([]byte(`[["not", "a", "session"]]`)); err == nil {
		t.Fatal("expected a rejection")
	}
}

// TestListInstancesDecodesTheGrpcWebArray pins the wire shape: instances arrive
// as [uuid, [name, version], status, [sec, nanos]].
func TestListInstancesDecodesTheGrpcWebArray(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json+protobuf" {
			t.Errorf("content-type = %q", r.Header.Get("Content-Type"))
		}
		if got := r.Header.Get("Authorization"); got == "" {
			t.Error("no bearer token")
		}
		// No API key: it belongs to a different Cloud project than the OAuth
		// client, and sending both answers CONSUMER_INVALID.
		if got := r.Header.Get("X-Goog-Api-Key"); got != "" {
			t.Errorf("unexpected api key %q", got)
		}
		// grpc-web wraps the message in one array: [[instances...], max].
		_, _ = w.Write([]byte(`[[["host-1",["pigasus-host","cli-1.5.19-v2"],1,["1795938583",126446000]],` +
			`["client-1",["desktop","2.34.0-v2"],2,["1795637553",607361000]]],10]`))
	}))
	defer srv.Close()

	oldBase, oldToken := webBase, tokenSource
	webBase = srv.URL + "/"
	tokenSource = func(context.Context) (string, error) { return "tok", nil }
	defer func() { webBase, tokenSource = oldBase, oldToken }()

	insts, err := ListInstances(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(insts) != 2 {
		t.Fatalf("instances = %d, want 2", len(insts))
	}
	if insts[0].ID != "host-1" || insts[0].Status != StatusConnected || insts[0].Name != "pigasus-host" {
		t.Errorf("row 0 = %+v", insts[0])
	}
	if insts[1].Status != StatusDisconnected {
		t.Errorf("row 1 status = %d", insts[1].Status)
	}
}
