package remotecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/justwasm/pigasus/internal/infra/refbackend"
	"github.com/justwasm/pigasus/internal/remotecontrol/rpc"
	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/dynamicpb"
)

// newRemoteAgentDispatcher isolates persistence while exercising real routing.
func newRemoteAgentDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	d, err := NewDispatcher(Config{Session: NewSessionState("test"), StatelessMode: true})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// requireRemoteAgentError checks the actual DispatchDirect error contract.
func requireRemoteAgentError(t *testing.T, err error, code, status int) {
	t.Helper()
	var body *rpc.ErrorBody
	if !errors.As(err, &body) {
		t.Fatalf("expected ErrorBody, got %T %v", err, err)
	}
	if body.Code != code || body.Status != status {
		t.Fatalf("error = %+v, want code=%d status=%d", body, code, status)
	}
}

func TestRemoteAgentMethodSchemaAndSafeDefaults(t *testing.T) {
	codec, err := lsproto.Shared()
	if err != nil {
		t.Fatal(err)
	}
	d := newRemoteAgentDispatcher(t)
	for method, canonical := range remoteAgentMethods {
		t.Run(method, func(t *testing.T) {
			input, ok := codec.InputMessage(canonical)
			if !ok {
				t.Fatalf("missing input %s", canonical)
			}
			output, ok := codec.OutputMessage(canonical)
			if !ok {
				t.Fatalf("missing output %s", canonical)
			}
			t.Logf("%s -> %s", input.FullName(), output.FullName())
			result, err := d.DispatchDirect(context.Background(), method, `{}`)
			if result != "" {
				t.Fatalf("phantom success: %s", result)
			}
			requireRemoteAgentError(t, err, -32603, 12)
		})
	}
	handled, err := d.DispatchStream(context.Background(), "WatchAgentRemoteSession", `{}`, func(json.RawMessage) error { t.Fatal("unexpected frame"); return nil })
	if !handled {
		t.Fatal("watch not handled")
	}
	requireRemoteAgentError(t, err, -32603, 12)
}

func TestRemoteAgentRequestValidation(t *testing.T) {
	d := newRemoteAgentDispatcher(t)
	for _, payload := range []string{`null`, `[]`, `{"unknownField":true}`, `{"backend":{}}`, `{"backend":2,"backend":2}`, `{"backend":`} {
		_, err := d.DispatchDirect(context.Background(), "ListRemoteAgents", payload)
		requireRemoteAgentError(t, err, -32602, 0)
	}
}

func TestRemoteAgentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newRemoteAgentDispatcher(t).DispatchDirect(ctx, "CreateRemoteAgent", `{}`)
	requireRemoteAgentError(t, err, -32603, 1)
}

func TestRemoteAgentConfiguredReferenceForwarding(t *testing.T) {
	request := `{"agentId":"team-1","backend":2}`
	response := `{"etag":"live","config":{"goal":"review"}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Write([]byte("reference index"))
			return
		}
		if r.URL.Path != refbackend.ServicePath+"GetAgentConfig" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if string(raw) != request {
			t.Errorf("changed payload: %s", raw)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(response))
	}))
	defer server.Close()
	backend, err := refbackend.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	result, err := backend.DispatchDirect(context.Background(), "GetAgentConfig", request)
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal([]byte(result), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(response), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("changed response: %s", result)
	}
}

func TestRemoteAgentBinaryRequestFailsExplicitly(t *testing.T) {
	codec, err := lsproto.Shared()
	if err != nil {
		t.Fatal(err)
	}
	method := "GetAgentConfig"
	input, ok := codec.InputMessage(method)
	if !ok {
		t.Fatal("missing input descriptor")
	}
	original := dynamicpb.NewMessage(input)
	if err := protojson.Unmarshal([]byte(`{"agentId":"team-1","backend":2}`), original); err != nil {
		t.Fatal(err)
	}
	binary, err := proto.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := codec.DecodeRequest(method, binary)
	if err != nil {
		t.Fatal(err)
	}
	decoded := dynamicpb.NewMessage(input)
	if err := protojson.Unmarshal(payload, decoded); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(original, decoded) {
		t.Fatal("protobuf/JSON request changed")
	}
	result, err := newRemoteAgentDispatcher(t).DispatchDirect(context.Background(), method, string(payload))
	if result != "" {
		t.Fatalf("phantom binary success: %s", result)
	}
	requireRemoteAgentError(t, err, -32603, 12)
	frame := newRemoteAgentDispatcher(t).Dispatch(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"GetAgentConfig","params":{"agentId":"team-1","backend":2}}`))
	if _, ok := frame["result"]; ok {
		t.Fatalf("phantom JSON success: %#v", frame)
	}
	failure, ok := frame["error"].(map[string]any)
	if !ok || failure["code"] != -32603 {
		t.Fatalf("JSON failure = %#v", frame)
	}
}
