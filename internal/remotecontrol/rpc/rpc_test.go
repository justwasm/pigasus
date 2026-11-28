package rpc

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The envelope is the one fact every remote-control domain shares, so these
// tests pin its shape rather than its internals: a dashboard on the other end
// of the wire reads these keys, and a rename here breaks it silently.

func TestResultEnvelope(t *testing.T) {
	got := Result(json.RawMessage(`7`), map[string]any{"ok": true})

	if got["jsonrpc"] != "2.0" {
		t.Errorf("jsonrpc = %v, want 2.0", got["jsonrpc"])
	}
	if string(got["id"].(json.RawMessage)) != "7" {
		t.Errorf("id = %v, want 7", got["id"])
	}
	if _, ok := got["result"]; !ok {
		t.Error("the result member is missing")
	}
	if _, ok := got["error"]; ok {
		t.Error("a success envelope carries an error member")
	}
}

func TestErrorEnvelope(t *testing.T) {
	got := Error(json.RawMessage(`"abc"`), -32602, "Invalid params", "why")

	if got["jsonrpc"] != "2.0" {
		t.Errorf("jsonrpc = %v, want 2.0", got["jsonrpc"])
	}
	if string(got["id"].(json.RawMessage)) != `"abc"` {
		t.Errorf("id = %v, want \"abc\"", got["id"])
	}
	if _, ok := got["result"]; ok {
		t.Error("an error envelope carries a result member")
	}

	body, ok := got["error"].(map[string]any)
	if !ok {
		t.Fatalf("error = %T, want a map", got["error"])
	}
	if body["code"] != -32602 {
		t.Errorf("code = %v, want -32602", body["code"])
	}
	if body["message"] != "Invalid params" {
		t.Errorf("message = %v, want %q", body["message"], "Invalid params")
	}
	if body["data"] != "why" {
		t.Errorf("data = %v, want %q", body["data"], "why")
	}
}

// TestErrorOmitsNilData pins the member's absence: a JSON-RPC client that sees
// "data": null cannot tell it from a detail that happens to be null.
func TestErrorOmitsNilData(t *testing.T) {
	got := Error(json.RawMessage(`1`), -32603, "Internal error", nil)
	body := got["error"].(map[string]any)
	if _, ok := body["data"]; ok {
		t.Errorf("data member present with a nil detail: %v", body)
	}
}

// TestNilIDSurvivesForParseErrors covers the parse-error case: the id is not
// known yet, and the envelope answers with a null id rather than omitting the
// member. JSON-RPC 2.0 requires the member, so the assertion is on the
// marshalled bytes, not on the map's Go value.
func TestNilIDSurvivesForParseErrors(t *testing.T) {
	got := Error(nil, -32700, "Parse error", nil)
	if _, ok := got["id"]; !ok {
		t.Fatal("the id member is missing; a parse error still answers with one")
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"id":null`) {
		t.Errorf("marshalled = %s, want an \"id\":null member", raw)
	}
}

// TestEnvelopesMarshalToTheWireShape is the assertion that matters: the
// envelope must survive json.Marshal with the same keys, because that is what
// the transport writes.
func TestEnvelopesMarshalToTheWireShape(t *testing.T) {
	raw, err := json.Marshal(Result(json.RawMessage(`3`), "ok"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":3,"jsonrpc":"2.0","result":"ok"}`
	if string(raw) != want {
		t.Errorf("marshalled = %s, want %s", raw, want)
	}
}

func TestErrorBodyFormat(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  *ErrorBody
		want string
	}{
		{"no data", &ErrorBody{Code: -32004, Message: "not found"}, "rpc error -32004: not found"},
		{"with data", &ErrorBody{Code: -32004, Message: "not found", Data: "id 7"}, "rpc error -32004: not found (id 7)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestErrorBodyCarriesBothCodes(t *testing.T) {
	e := &ErrorBody{Code: -32005, Message: "closed", Status: 404}
	if got := e.JSONRPCCode(); got != -32005 {
		t.Errorf("JSONRPCCode() = %d, want -32005", got)
	}
	if got := e.GRPCStatus(); got != 404 {
		t.Errorf("GRPCStatus() = %d, want 404", got)
	}
}

// TestErrorBodySatisfiesError pins the interface the dispatcher relies on to
// return a failure through a plain error slot: DispatchDirect answers with it,
// and the transport picks the code off it by duck-typed interface.
func TestErrorBodySatisfiesError(t *testing.T) {
	var _ error = &ErrorBody{}
}

// TestErrorBodyReachesTheTransportByInterface is the test the merge exists to
// keep green. remotetransport reads a failure through three duck-typed
// interfaces, and it does so through errors.As on the error slot — so the
// methods have to survive the trip as an error, not only as a concrete
// *ErrorBody. Collapsing CodedError into ErrorBody is only safe while this
// holds; if it ever stops holding, every non-200 Connect answer degrades to
// the catch-all.
func TestErrorBodyReachesTheTransportByInterface(t *testing.T) {
	var err error = &ErrorBody{Code: -32004, Message: "not found", Data: "id 7", Status: 5}

	var gsc interface{ GRPCStatus() int }
	if !errors.As(err, &gsc) {
		t.Fatal("GRPCStatus is unreachable through errors.As")
	}
	if gsc.GRPCStatus() != 5 {
		t.Errorf("GRPCStatus() = %d, want 5", gsc.GRPCStatus())
	}

	// This is remotetransport's connectErrorCoder, declared there and never
	// imported here, so the test restates it: the shapes must match.
	var coder interface {
		JSONRPCCode() int
		ConnectMessage() string
	}
	if !errors.As(err, &coder) {
		t.Fatal("JSONRPCCode/ConnectMessage are unreachable through errors.As")
	}
	if coder.JSONRPCCode() != -32004 {
		t.Errorf("JSONRPCCode() = %d, want -32004", coder.JSONRPCCode())
	}
	if coder.ConnectMessage() != "id 7" {
		t.Errorf("ConnectMessage() = %q, want the string detail", coder.ConnectMessage())
	}
}

func TestConnectMessagePrefersStringData(t *testing.T) {
	// The clone's envelope puts the detail in "data"; the reference's Connect
	// answer puts it in "message". A string detail is the message.
	e := &ErrorBody{Code: -32004, Message: "cascade not found", Data: "id 7 does not exist"}
	if got := e.ConnectMessage(); got != "id 7 does not exist" {
		t.Errorf("ConnectMessage() = %q, want the string detail", got)
	}
}

func TestConnectMessageFallsBackToTheMessage(t *testing.T) {
	for _, tc := range []struct {
		name string
		data any
	}{
		{"nil data", nil},
		{"non-string data", 42},
		{"empty string data", ""},
		{"struct data", struct{ X int }{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &ErrorBody{Code: -32603, Message: "Internal error", Data: tc.data}
			if got := e.ConnectMessage(); got != "Internal error" {
				t.Errorf("ConnectMessage() = %q, want %q", got, "Internal error")
			}
		})
	}
}

func TestInvalidParams(t *testing.T) {
	b := InvalidParams("model must be a string")
	if b.Code != -32602 {
		t.Errorf("Code = %d, want -32602", b.Code)
	}
	if b.Message != "Invalid params" {
		t.Errorf("Message = %q, want %q", b.Message, "Invalid params")
	}
	if b.Data != "model must be a string" {
		t.Errorf("Data = %v, want the reason", b.Data)
	}
}

func TestInternalError(t *testing.T) {
	b := InternalError("boom")
	if b.Code != -32603 {
		t.Errorf("Code = %d, want -32603", b.Code)
	}
	if b.Message != "Internal error" {
		t.Errorf("Message = %q, want %q", b.Message, "Internal error")
	}
	if b.Data != "boom" {
		t.Errorf("Data = %v, want %q", b.Data, "boom")
	}
}

// TestReservedCodes pins the numbers themselves. A dashboard filters on these
// values, so a renumbering is a wire break even though nothing fails to
// compile.
func TestReservedCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  int
		want int
	}{
		{"cascade not found", ErrCodeCascadeNotFound, -32004},
		{"cascade closed", ErrCodeCascadeClosed, -32005},
		{"interaction not found", ErrCodeInteractionNotFound, -32006},
		{"turn timeout", ErrCodeTurnTimeout, -32010},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
			}
			// The brief reserves the -32000..-32099 custom space; a code
			// outside it collides with the standard table.
			if tc.got < -32099 || tc.got > -32000 {
				t.Errorf("%s = %d is outside the custom error range", tc.name, tc.got)
			}
		})
	}
}

func TestNonStringFieldInJSON(t *testing.T) {
	for _, tc := range []struct {
		name    string
		raw     string
		field   string
		coerced string
		want    bool
	}{
		{"empty params", "", "model", "", false},
		{"field absent", `{"other":1}`, "model", "", false},
		{"field is a string", `{"model":"opus"}`, "model", "opus", false},
		{"field is an empty string", `{"model":""}`, "model", "", false},
		{"field is a number", `{"model":42}`, "model", "", true},
		{"field is a bool", `{"model":true}`, "model", "", true},
		{"field is an object", `{"model":{"a":1}}`, "model", "", true},
		{"field is an array", `{"model":[1]}`, "model", "", true},
		{"field is null, nothing coerced", `{"model":null}`, "model", "", false},
		{"field is null but a value was coerced", `{"model":null}`, "model", "opus", true},
		{"params is not an object", `[1,2]`, "model", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := NonStringFieldInJSON(json.RawMessage(tc.raw), tc.field, tc.coerced)
			if got != tc.want {
				t.Errorf("NonStringFieldInJSON(%s, %q, %q) = %v, want %v",
					tc.raw, tc.field, tc.coerced, got, tc.want)
			}
		})
	}
}

func TestNonNullObjectInJSON(t *testing.T) {
	for _, tc := range []struct {
		name  string
		raw   string
		field string
		want  bool
	}{
		{"empty params", "", "config", false},
		{"field absent", `{"conversation_id":"x"}`, "config", false},
		{"field is null", `{"config":null}`, "config", false},
		{"field is an object", `{"config":{"a":1}}`, "config", true},
		{"field is an empty object", `{"config":{}}`, "config", true},
		{"field is a string", `{"config":"x"}`, "config", false},
		{"field is a number", `{"config":5}`, "config", false},
		{"field is an array", `{"config":[]}`, "config", false},
		{"field is a bool", `{"config":false}`, "config", false},
		{"params is not an object", `"x"`, "config", false},
		// A field whose value is not readable as JSON at all: the
		// outer object still parses, so the value arrives as bytes the
		// probe cannot unmarshal into an object.
		{"field is malformed", `{"config":}`, "config", false},
		{"field is a bare word", `{"config":notjson}`, "config", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := NonNullObjectInJSON(json.RawMessage(tc.raw), tc.field)
			if got != tc.want {
				t.Errorf("NonNullObjectInJSON(%s, %q) = %v, want %v", tc.raw, tc.field, got, tc.want)
			}
		})
	}
}

// TestErrorBodyRoundTripsThroughTheEnvelope covers the path a handler takes:
// it returns an *ErrorBody, and the dispatcher wraps its fields into the
// envelope.
func TestErrorBodyRoundTripsThroughTheEnvelope(t *testing.T) {
	b := InvalidParams("model must be a string")
	env := Error(json.RawMessage(`9`), b.Code, b.Message, b.Data)

	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"error":{"code":-32602,"data":"model must be a string","message":"Invalid params"},"id":9,"jsonrpc":"2.0"}`
	if string(raw) != want {
		t.Errorf("marshalled = %s\nwant       %s", raw, want)
	}
	if !strings.Contains(string(raw), `"jsonrpc":"2.0"`) {
		t.Errorf("the envelope lost its version: %s", raw)
	}
}
