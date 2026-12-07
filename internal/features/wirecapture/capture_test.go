package wirecapture

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirehistory"
)

type testClient struct {
	request backend.StreamRequest
	err     error
}

// Stream retains the forwarded request, including failures before streaming.
func (c *testClient) Stream(_ context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	c.request = req
	return nil, c.err
}

// TestWrapRebindsConversation verifies nested wrappers never duplicate or leak calls.
func TestWrapRebindsConversation(t *testing.T) {
	idA, idB := t.TempDir(), t.TempDir()
	client := &testClient{err: errors.New("stream rejected")}
	recorded := Wrap(client, idA)
	if Wrap(recorded, idA) != recorded {
		t.Fatal("wrapping the same conversation must not duplicate recording")
	}
	req := backend.StreamRequest{Model: "model-b", Messages: []backend.Message{{Role: "user", Content: "other"}}}
	if _, err := Wrap(recorded, idB).Stream(context.Background(), req); !errors.Is(err, client.err) {
		t.Fatalf("backend error changed: %v", err)
	}
	if !reflect.DeepEqual(client.request, req) {
		t.Fatalf("forwarded request changed: %+v", client.request)
	}
	if calls, _, ok := wirehistory.Shared().Calls(idA); ok {
		t.Fatalf("another conversation received %d calls", len(calls))
	}
	calls, _, ok := wirehistory.Shared().Calls(idB)
	if !ok || len(calls) != 1 || calls[0].Model != "model-b" {
		t.Fatalf("rejected provider call not captured: %+v, found=%v", calls, ok)
	}
}

// TestWrapHandlesAbsentCapture verifies nil transports and empty IDs remain disabled.
func TestWrapHandlesAbsentCapture(t *testing.T) {
	client := &testClient{}
	if Wrap(nil, "id") != nil || Wrap(client, "") != client {
		t.Fatal("capture changed a nil transport or an unscoped client")
	}
	if Wrap(Wrap(client, "id"), "") != client {
		t.Fatal("removing a conversation must disable an existing recording wrapper")
	}
	if !backend.IsMock(Wrap(backend.NewMock(), "id")) {
		t.Fatal("recording wrapper hid the backend's mock capability")
	}
	if WrapFactory(nil, "id") != nil {
		t.Fatal("a nil alternate-model factory must remain nil")
	}
}

// TestBackendRequestPreservesProjection verifies the shared actor/backend encoding.
func TestBackendRequestPreservesProjection(t *testing.T) {
	temp := float32(0.25)
	req := actor.GenerateRequest{
		Model: "model-a", SystemPrompt: "system-a", MaxTokens: 123, Temperature: &temp,
		Tools: []actor.ToolDefinition{{Name: "search", Description: "find", Parameters: map[string]any{"type": "object"}}},
		Messages: []actor.ConversationMessage{{
			Role: actor.RoleTool, Content: "actual", ToolName: "run", ToolCallID: "c1",
			Images:    []actor.ImagePart{{MIMEType: "image/png", Data: []byte{1, 2}}},
			ToolCalls: []actor.ToolCall{{ID: "c1", Name: "run", Input: `{"x":1}`}},
		}},
	}
	converted := BackendRequest(req)
	if converted.Model != req.Model || converted.SystemPrompt != req.SystemPrompt || converted.MaxTokens != 123 || converted.Temperature != 0.25 {
		t.Fatalf("request metadata changed: %+v", converted)
	}
	in := Input(converted)
	if len(in.Tools) != 1 || in.Tools[0] != "search\x00find\x00"+`{"type":"object"}` || len(in.Messages) != 1 {
		t.Fatalf("projection lost tool declarations or messages: %+v", in)
	}
	var msg backend.Message
	if err := json.Unmarshal([]byte(in.Messages[0][1]), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Name != "run" || msg.ToolCallID != "c1" || len(msg.ToolCalls) != 1 || string(msg.ToolCalls[0].Arguments) != `{"x":1}` || len(msg.Images) != 1 || !reflect.DeepEqual(msg.Images[0].Data, []byte{1, 2}) {
		t.Fatalf("projection lost structured fields: %+v", msg)
	}
	converted.Messages[0].Images[0].Data[0] = 9
	if req.Messages[0].Images[0].Data[0] != 1 {
		t.Fatal("conversion aliased the actor's image bytes")
	}
}

// TestInputPreservesBackendOnlyFields verifies fields omitted by the backend's JSON tags.
func TestInputPreservesBackendOnlyFields(t *testing.T) {
	req := backend.StreamRequest{Messages: []backend.Message{{
		Role: "tool", Content: "raw", WireContent: "actual", IsError: true,
		Result: map[string]any{"answer": 42},
	}}}
	in := Input(req)
	if len(in.Messages) != 1 {
		t.Fatalf("messages = %+v", in.Messages)
	}
	for _, want := range []string{`"content":"actual"`, `"is_error":true`, `"result":{"answer":42}`} {
		if !strings.Contains(in.Messages[0][1], want) {
			t.Errorf("captured message %q omitted %q", in.Messages[0][1], want)
		}
	}
}

// TestWrapFactoryScopesAlternateTransport attributes checkpoint model requests to the turn.
func TestWrapFactoryScopesAlternateTransport(t *testing.T) {
	id := t.TempDir()
	client := &testClient{}
	factory := WrapFactory(func(model string) backend.Client {
		if model != "summary-model" {
			t.Errorf("factory model = %q", model)
		}
		return client
	}, id)
	if factory == nil {
		t.Fatal("wrapped factory is nil")
	}
	if _, err := factory("summary-model").Stream(context.Background(), backend.StreamRequest{Model: "summary-model", RequestType: "checkpoint"}); err != nil {
		t.Fatal(err)
	}
	calls, _, ok := wirehistory.Shared().Calls(id)
	if !ok || len(calls) != 1 || calls[0].Model != "summary-model" || calls[0].Kind != wirehistory.KindCheckpoint {
		t.Fatalf("alternate model request = %+v, found=%v", calls, ok)
	}
}
