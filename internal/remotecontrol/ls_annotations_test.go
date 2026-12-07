package remotecontrol

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/lsproto"
)

// annotationCall exercises the actual dispatcher and response codec.
func annotationCall(t *testing.T, d *Dispatcher, method, params string) json.RawMessage {
	t.Helper()
	answer, rpcErr := d.routeMethod(context.Background(), method, json.RawMessage(params))
	if rpcErr != nil {
		t.Fatalf("%s: %+v", method, rpcErr)
	}
	raw, err := marshalAnswer(method, answer)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// assertArchived inspects summary wire data rather than dispatcher state.
func assertArchived(t *testing.T, raw json.RawMessage, field, id string, archived bool) {
	t.Helper()
	var frame map[string]json.RawMessage
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatal(err)
	}
	var summaries map[string]struct {
		Annotations struct {
			Archived *bool `json:"archived"`
		} `json:"annotations"`
	}
	if err := json.Unmarshal(frame[field], &summaries); err != nil {
		t.Fatal(err)
	}
	summary, ok := summaries[id]
	if !ok || summary.Annotations.Archived == nil || *summary.Annotations.Archived != archived {
		t.Fatalf("%s lost archived=%v for %s: %s", field, archived, id, raw)
	}
}

// TestLSArchivePersistsAcrossRefreshAndRestart reproduces the sidebar's optimistic update expiry.
func TestLSArchivePersistsAcrossRefreshAndRestart(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	const id = "7f0fb595-5a67-4c30-b299-656572a7539f"
	if err := convstore.SaveConversation(id, t.TempDir(), []convstore.Step{{Type: convstore.StepUserInput, Text: "archive me", Status: 3}}); err != nil {
		t.Fatal(err)
	}
	d, err := NewDispatcher(Config{Session: NewSessionState("test")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	frames := make(chan json.RawMessage, 8)
	done := make(chan error, 1)
	go func() {
		_, err := d.DispatchStream(ctx, "JetboxSubscribeToSummaries", "{}", func(raw json.RawMessage) error {
			frames <- raw
			return nil
		})
		done <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("summary stream did not stop")
		}
	})
	nextFrame := func() json.RawMessage {
		t.Helper()
		select {
		case raw := <-frames:
			return raw
		case <-time.After(5 * time.Second):
			t.Fatal("summary stream did not publish annotation change")
			return nil
		}
	}
	nextFrame()
	codec, err := lsproto.Shared()
	if err != nil {
		t.Fatal(err)
	}
	for _, archived := range []bool{true, false, true} {
		params, err := json.Marshal(map[string]any{"cascadeIds": []string{id}, "annotations": map[string]bool{"archived": archived}, "mergeAnnotations": true})
		if err != nil {
			t.Fatal(err)
		}
		annotationCall(t, d, "UpdateConversationAnnotations", string(params))
		assertArchived(t, nextFrame(), "updates", id, archived)
		// Both a fresh subscription and the alternate list endpoint must agree.
		assertArchived(t, annotationCall(t, d, "JetboxSubscribeToSummaries", "{}"), "updates", id, archived)
		assertArchived(t, annotationCall(t, d, "GetAllCascadeTrajectories", "{}"), "trajectorySummaries", id, archived)
		// Check the binary protobuf response the real browser consumes too.
		raw := annotationCall(t, d, "JetboxSubscribeToSummaries", "{}")
		wire, err := codec.EncodeResponse("JetboxSubscribeToSummaries", raw)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := codec.DecodeNamed("exa.language_server_pb.JetboxSubscribeToSummariesResponse", wire)
		if err != nil {
			t.Fatal(err)
		}
		assertArchived(t, decoded, "updates", id, archived)
	}
	fresh, err := NewDispatcher(Config{Session: NewSessionState("restarted")})
	if err != nil {
		t.Fatal(err)
	}
	assertArchived(t, annotationCall(t, fresh, "JetboxSubscribeToSummaries", "{}"), "updates", id, true)
	if !convstore.HasConversation(id) {
		t.Fatal("archive deleted conversation history")
	}
	for _, tc := range []struct{ method, params string }{
		{"ForceStopCascadeTree", `{"conversationId":"` + id + `"}`},
		{"CancelCascadeInvocation", `{"cascadeId":"` + id + `","killBackgroundTasks":true}`},
	} {
		annotationCall(t, fresh, tc.method, tc.params)
	}
}

// TestLSAnnotationsFailures covers bad ids, malformed requests and failed persistence.
func TestLSAnnotationsFailures(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	d, err := NewDispatcher(Config{Session: NewSessionState("test")})
	if err != nil {
		t.Fatal(err)
	}
	for _, params := range []string{`{`, `{}`, `{"cascadeIds":["../escape"]}`, `{"cascadeIds":[""]}`} {
		_, rpcErr := d.routeMethod(context.Background(), "UpdateConversationAnnotations", json.RawMessage(params))
		if rpcErr == nil || rpcErr.Code != -32602 {
			t.Fatalf("params %s: %+v", params, rpcErr)
		}
	}
	if err := os.WriteFile(filepath.Join(convstore.StoreDir(), "annotations"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, rpcErr := d.routeMethod(context.Background(), "UpdateConversationAnnotations", json.RawMessage(`{"cascadeId":"blocked","annotations":{"archived":true},"mergeAnnotations":true}`))
	if rpcErr == nil || rpcErr.Code != -32603 {
		t.Fatalf("write failure reported success: %+v", rpcErr)
	}
}
