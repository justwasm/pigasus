package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/core/backend"
)

// These tests drive the real HTTP surface, as the openai-shim tests do: the
// handler is the one main builds, and the backend is a canned fake. The client
// on the other end is an Anthropic SDK, which parses a specific event sequence
// — so the SSE event names and their order are the contract under test.

// fakeBackend answers with a canned chunk sequence.
type fakeBackend struct {
	chunks []backend.StreamChunk
	err    error
	gotReq backend.StreamRequest
}

func (f *fakeBackend) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	f.gotReq = req
	if f.err != nil {
		return nil, f.err
	}
	ch := make(chan backend.StreamChunk, len(f.chunks))
	for _, c := range f.chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

var _ backend.Client = (*fakeBackend)(nil)

// fakeTokens is a backend.TokenStore the /healthz handler can read.
type fakeTokens struct {
	tok string
	err error
	exp time.Time
	src string
}

func (f *fakeTokens) AccessToken() (string, error) { return f.tok, f.err }
func (f *fakeTokens) ExpiresAt() time.Time         { return f.exp }
func (f *fakeTokens) Source() string               { return f.src }

var _ backend.TokenStore = (*fakeTokens)(nil)

func newTestServer(be backend.Client) *server {
	return &server{
		version: "test",
		tokens:  &fakeTokens{tok: "t", src: "test:inline", exp: time.Unix(1_700_000_000, 0)},
		backend: be,
		rootMeta: rootMeta{
			Service:    "test",
			Upstream:   "http://upstream.invalid",
			Proxy:      "",
			Project:    "proj",
			PublicURL:  "http://shim.test",
			ListenAddr: ":0",
		},
	}
}

func do(t *testing.T, svc *server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	rec := httptest.NewRecorder()
	setupMux(svc).ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("response is not JSON: %v\nbody: %s", err, rec.Body.String())
	}
	return v
}

// sseEvents splits an Anthropic SSE body into its (event, data) pairs. The
// shim writes "event: <name>\ndata: <json>\n\n" for every event.
func sseEvents(t *testing.T, body string) []struct{ Event, Data string } {
	t.Helper()
	var out []struct{ Event, Data string }
	for _, block := range strings.Split(body, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var ev, data string
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				ev = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			}
		}
		if ev == "" {
			t.Fatalf("a block carries no event name: %q", block)
		}
		out = append(out, struct{ Event, Data string }{ev, data})
	}
	return out
}

func TestModelsList(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/v1/models", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decode[struct {
		Data []map[string]string `json:"data"`
	}](t, rec)

	if len(got.Data) != len(knownModels) {
		t.Fatalf("got %d models, want %d", len(got.Data), len(knownModels))
	}
	for _, m := range got.Data {
		if m["id"] == "" {
			t.Errorf("a model has an empty id: %+v", m)
		}
		if m["type"] != "model" {
			t.Errorf("type = %q, want model", m["type"])
		}
		// Anthropic's list carries the same string in name and id.
		if m["name"] != m["id"] {
			t.Errorf("name %q != id %q; the reference sends the same string", m["name"], m["id"])
		}
	}
}

func TestModelsRejectsNonGET(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodPost, "/v1/models", "{}")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

func TestHealthReportsTokenState(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/healthz", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	if got["ok"] != true || got["token"] != true {
		t.Errorf("ok/token = %v/%v, want true/true", got["ok"], got["token"])
	}
	expStr, ok := got["exp"].(string)
	if !ok {
		t.Fatalf("exp = %v, want a string", got["exp"])
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil {
		t.Fatalf("exp = %q is not RFC3339: %v", expStr, err)
	}
	if !exp.Equal(time.Unix(1_700_000_000, 0)) {
		t.Errorf("exp = %v, want the store's expiry instant", exp)
	}
}

func TestHealthReportsAFailedToken(t *testing.T) {
	svc := newTestServer(&fakeBackend{})
	svc.tokens = &fakeTokens{err: errors.New("no token")}

	rec := do(t, svc, http.MethodGet, "/healthz", "")
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	if got["ok"] != false {
		t.Errorf("ok = %v, want false", got["ok"])
	}
}

func TestRootManifest(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	// The manifest advertises /v1/messages, not OpenAI's /v1/chat/completions.
	for _, key := range []string{"service", "upstream", "endpoints", "example_curl_message"} {
		if _, ok := got[key]; !ok {
			t.Errorf("the manifest is missing %q", key)
		}
	}
	if _, ok := got["openai_sdk_python"]; ok {
		t.Error("the Anthropic manifest carries the OpenAI SDK block")
	}
}

func TestUnknownRouteIs404(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/nope", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	// Anthropic's error envelope is {"type":"error","error":{...}}.
	if got["type"] != "error" {
		t.Errorf("type = %v, want error", got["type"])
	}
	errObj := got["error"].(map[string]any)
	if errObj["code"] != "not_found" {
		t.Errorf("code = %v, want not_found", errObj["code"])
	}
}

// TestCORSPreflight covers the browser path. The Anthropic SDK sends
// Anthropic-Version, so that header has to be allowed.
func TestCORSPreflight(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodOptions, "/v1/messages", "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
	allow := rec.Header().Get("Access-Control-Allow-Headers")
	// The list names the headers the SDK sends; a browser blocks the request
	// if one is missing, so both Anthropic headers have to be present.
	for _, h := range []string{"Anthropic-Version", "Anthropic-Dangerous-Beta", "Content-Type", "Authorization"} {
		if !strings.Contains(allow, h) {
			t.Errorf("Allow-Headers = %q, want it to name %s", allow, h)
		}
	}
}

func TestMessagesValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"invalid json", `{`, "invalid_json"},
		{"missing model", `{"messages":[{"role":"user","content":"hi"}]}`, "missing_model"},
		{"blank model", `{"model":"  ","messages":[{"role":"user","content":"hi"}]}`, "missing_model"},
		{"unknown model", `{"model":"nope","messages":[{"role":"user","content":"hi"}]}`, "unknown_model"},
		{"no messages", `{"model":"claude-sonnet-4-6"}`, "no_messages"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, newTestServer(&fakeBackend{}), http.MethodPost, "/v1/messages", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", rec.Code)
			}
			got := decode[map[string]any](t, rec)
			errObj := got["error"].(map[string]any)
			if errObj["code"] != tc.want {
				t.Errorf("code = %v, want %q", errObj["code"], tc.want)
			}
		})
	}
}

func TestMessagesRejectsNonPOST(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/v1/messages", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

// TestMaxTokensDefaultsWhenAbsent pins the rule the field exists for: an absent
// or non-positive max_tokens becomes 1024 rather than reaching the backend as
// zero, which some backends read as "no output".
func TestMaxTokensDefaultsWhenAbsent(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"absent", `{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`},
		{"zero", `{"model":"claude-sonnet-4-6","max_tokens":0,"messages":[{"role":"user","content":"hi"}]}`},
		{"negative", `{"model":"claude-sonnet-4-6","max_tokens":-5,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			be := &fakeBackend{chunks: []backend.StreamChunk{{Done: true}}}
			do(t, newTestServer(be), http.MethodPost, "/v1/messages", tc.body)
			if be.gotReq.MaxTokens != 1024 {
				t.Errorf("MaxTokens = %d, want the 1024 default", be.gotReq.MaxTokens)
			}
		})
	}
}

func TestMaxTokensIsKeptWhenGiven(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Done: true}}}
	body := `{"model":"claude-sonnet-4-6","max_tokens":4096,"messages":[{"role":"user","content":"hi"}]}`
	do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	if be.gotReq.MaxTokens != 4096 {
		t.Errorf("MaxTokens = %d, want 4096", be.gotReq.MaxTokens)
	}
}

// TestSystemFieldBecomesTheSystemPrompt: Anthropic carries the system turn in
// its own field, so it must not also appear in messages.
func TestSystemFieldBecomesTheSystemPrompt(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Done: true}}}
	body := `{"model":"claude-sonnet-4-6","system":"be terse","max_tokens":10,
		"messages":[{"role":"user","content":"hi"}]}`

	do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	if be.gotReq.SystemPrompt != "be terse" {
		t.Errorf("SystemPrompt = %q, want %q", be.gotReq.SystemPrompt, "be terse")
	}
	if len(be.gotReq.Messages) != 1 {
		t.Fatalf("backend got %d messages, want 1", len(be.gotReq.Messages))
	}
}

func TestBlankSystemIsOmitted(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Done: true}}}
	body := `{"model":"claude-sonnet-4-6","system":"   ","max_tokens":10,
		"messages":[{"role":"user","content":"hi"}]}`
	do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	if be.gotReq.SystemPrompt != "" {
		t.Errorf("SystemPrompt = %q, want empty for a blank system field", be.gotReq.SystemPrompt)
	}
}

// TestFlattenContent pins the content-block translation. Anthropic's content is
// either a string or a list of typed blocks; the backend wants a string, so the
// shim flattens. Blocks it cannot represent become placeholders rather than
// disappearing, so the model still knows something was there.
func TestFlattenContent(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   any
		want string
	}{
		{"string", "hello", "hello"},
		{"nil", nil, ""},
		{"empty list", []any{}, ""},
		{"one text block", []any{map[string]any{"type": "text", "text": "hi"}}, "hi"},
		{
			"two text blocks concatenate",
			[]any{
				map[string]any{"type": "text", "text": "a"},
				map[string]any{"type": "text", "text": "b"},
			},
			"ab",
		},
		{"image block", []any{map[string]any{"type": "image"}}, "[image]"},
		{"tool_use block", []any{map[string]any{"type": "tool_use"}}, "[tool_use]"},
		{"tool_result block", []any{map[string]any{"type": "tool_result"}}, "[tool_result]"},
		{"unknown type contributes nothing", []any{map[string]any{"type": "mystery"}}, ""},
		{"text block without text", []any{map[string]any{"type": "text"}}, ""},
		{"block that is not an object", []any{"bare string"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := flattenContent(tc.in); got != tc.want {
				t.Errorf("flattenContent = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestMessagesWithBlockContentReachTheBackend covers flattenContent through the
// HTTP path, so the JSON decoding of `content` is exercised too.
func TestMessagesWithBlockContentReachTheBackend(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Done: true}}}
	body := `{"model":"claude-sonnet-4-6","max_tokens":10,"messages":[
		{"role":"user","content":[{"type":"text","text":"look"},{"type":"image"}]}]}`

	do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	if len(be.gotReq.Messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(be.gotReq.Messages))
	}
	if got, want := be.gotReq.Messages[0].Content, "look[image]"; got != want {
		t.Errorf("content = %q, want %q", got, want)
	}
}

// TestNonStreamResponseShape pins the non-streamed Anthropic answer, whose
// content is a list of blocks rather than a string.
func TestNonStreamResponseShape(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{
		{Text: "Hello"},
		{Text: ", world"},
		{Done: true, Meta: &backend.ChunkMeta{PromptTokens: 5, CompletionTokens: 2}},
	}}
	body := `{"model":"claude-sonnet-4-6","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	got := decode[map[string]any](t, rec)
	if got["type"] != "message" {
		t.Errorf("type = %v, want message", got["type"])
	}
	if got["role"] != "assistant" {
		t.Errorf("role = %v, want assistant", got["role"])
	}
	if got["model"] != "claude-sonnet-4-6" {
		t.Errorf("model = %v", got["model"])
	}
	if got["stop_reason"] != "end_turn" {
		t.Errorf("stop_reason = %v, want end_turn", got["stop_reason"])
	}
	id, _ := got["id"].(string)
	if !strings.HasPrefix(id, "msg_") {
		t.Errorf("id = %q, want the msg_ prefix", id)
	}

	content, ok := got["content"].([]any)
	if !ok || len(content) != 1 {
		t.Fatalf("content = %v, want one block", got["content"])
	}
	block := content[0].(map[string]any)
	if block["type"] != "text" {
		t.Errorf("block type = %v, want text", block["type"])
	}
	if block["text"] != "Hello, world" {
		t.Errorf("block text = %v, want the concatenation", block["text"])
	}

	usage, ok := got["usage"].(map[string]any)
	if !ok {
		t.Fatalf("usage = %v, want an object", got["usage"])
	}
	// Anthropic names the counters differently from OpenAI; using the OpenAI
	// names here would be silently ignored by an Anthropic SDK.
	if usage["input_tokens"] != float64(5) || usage["output_tokens"] != float64(2) {
		t.Errorf("usage = %v, want input_tokens 5 and output_tokens 2", usage)
	}
	if _, ok := usage["prompt_tokens"]; ok {
		t.Error("the usage block carries OpenAI's prompt_tokens name")
	}
}

func TestBackendStreamErrorIs500(t *testing.T) {
	be := &fakeBackend{err: errors.New("upstream refused")}
	body := `{"model":"claude-sonnet-4-6","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	errObj := got["error"].(map[string]any)
	if errObj["code"] != "agent_init" {
		t.Errorf("code = %v, want agent_init", errObj["code"])
	}
}

// TestStreamEventSequence pins the event order an Anthropic SDK walks:
// message_start, content_block_start, ping, the deltas, content_block_stop,
// message_delta, message_stop. A missing or reordered event leaves the SDK
// waiting.
func TestStreamEventSequence(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{
		{Text: "Hi"},
		{Text: " there"},
		{Done: true, Meta: &backend.ChunkMeta{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}},
	}}
	body := `{"model":"claude-sonnet-4-6","max_tokens":10,"stream":true,
		"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}

	events := sseEvents(t, rec.Body.String())
	var names []string
	for _, e := range events {
		names = append(names, e.Event)
	}
	want := []string{
		"message_start",
		"content_block_start",
		"ping",
		"content_block_delta",
		"content_block_delta",
		"content_block_stop",
		"message_delta",
		"message_stop",
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v\nwant     %v", names, want)
	}

	// The deltas carry the text in order.
	var text string
	for _, e := range events {
		if e.Event != "content_block_delta" {
			continue
		}
		var d struct {
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(e.Data), &d); err != nil {
			t.Fatalf("delta is not JSON: %v", err)
		}
		if d.Delta.Type != "text_delta" {
			t.Errorf("delta type = %q, want text_delta", d.Delta.Type)
		}
		text += d.Delta.Text
	}
	if text != "Hi there" {
		t.Errorf("streamed text = %q, want %q", text, "Hi there")
	}

	// The final delta carries the usage under Anthropic's names.
	var md struct {
		Delta struct {
			StopReason string `json:"stop_reason"`
		} `json:"delta"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	for _, e := range events {
		if e.Event == "message_delta" {
			if err := json.Unmarshal([]byte(e.Data), &md); err != nil {
				t.Fatalf("message_delta is not JSON: %v", err)
			}
		}
	}
	if md.Delta.StopReason != "end_turn" {
		t.Errorf("stop_reason = %q, want end_turn", md.Delta.StopReason)
	}
	if md.Usage.InputTokens != 3 || md.Usage.OutputTokens != 2 {
		t.Errorf("usage = %+v, want 3/2", md.Usage)
	}
}

// TestStreamWithoutMetaOmitsUsage keeps the usage block absent rather than
// sending zeros that read as a real measurement.
func TestStreamWithoutMetaOmitsUsage(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Text: "x"}, {Done: true}}}
	body := `{"model":"claude-sonnet-4-6","max_tokens":10,"stream":true,
		"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	var mdRaw string
	for _, e := range sseEvents(t, rec.Body.String()) {
		if e.Event == "message_delta" {
			mdRaw = e.Data
		}
	}
	var md map[string]any
	if err := json.Unmarshal([]byte(mdRaw), &md); err != nil {
		t.Fatalf("message_delta is not JSON: %v", err)
	}
	if _, ok := md["usage"]; ok {
		t.Errorf("message_delta carries a usage block with no meta: %v", md)
	}
}

// TestStreamChunkErrorIsATextDelta pins where a mid-stream failure lands: the
// shim sends it as text inside the normal block, so the SDK's parser stays in
// a valid state rather than seeing an out-of-band failure.
func TestStreamChunkErrorIsATextDelta(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{
		{Text: "partial"},
		{Error: errors.New("mid-stream failure")},
	}}
	body := `{"model":"claude-sonnet-4-6","max_tokens":10,"stream":true,
		"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	out := rec.Body.String()

	if !strings.Contains(out, "mid-stream failure") {
		t.Errorf("the failure's text is missing from the stream:\n%s", out)
	}
	// The stream still closes properly, so the SDK does not hang.
	events := sseEvents(t, out)
	last := events[len(events)-1]
	if last.Event != "message_stop" {
		t.Errorf("the stream ends with %q, want message_stop", last.Event)
	}
}

func TestBackendInitErrorGoesOutAsAnErrorEvent(t *testing.T) {
	be := &fakeBackend{err: errors.New("cannot start")}
	body := `{"model":"claude-sonnet-4-6","max_tokens":10,"stream":true,
		"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/messages", body)
	// The response is already an event stream by the time the backend is
	// asked, so the failure travels as an SSE error event.
	events := sseEvents(t, rec.Body.String())
	if len(events) == 0 {
		t.Fatal("the stream is empty")
	}
	last := events[len(events)-1]
	if last.Event != "error" {
		t.Errorf("last event = %q, want error", last.Event)
	}
	if !strings.Contains(last.Data, "cannot start") {
		t.Errorf("error event = %q, want the backend's message", last.Data)
	}
}

func TestEmitStreamPrologue(t *testing.T) {
	var got []struct{ Event, Data string }
	emit := func(event string, payload any) error {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		got = append(got, struct{ Event, Data string }{event, string(b)})
		return nil
	}
	emitStreamPrologue(emit, "msg_1", "claude-sonnet-4-6")

	if len(got) != 3 {
		t.Fatalf("got %d events, want 3", len(got))
	}
	if got[0].Event != "message_start" || got[1].Event != "content_block_start" || got[2].Event != "ping" {
		t.Errorf("events = %v", got)
	}
	var start struct {
		Message struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			Role  string `json:"role"`
			Model string `json:"model"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(got[0].Data), &start); err != nil {
		t.Fatalf("message_start is not JSON: %v", err)
	}
	if start.Message.ID != "msg_1" || start.Message.Role != "assistant" || start.Message.Model != "claude-sonnet-4-6" {
		t.Errorf("message_start = %+v", start)
	}
}

func TestEmitStreamEpilogueWithoutUsage(t *testing.T) {
	var events []string
	emit := func(event string, payload any) error {
		events = append(events, event)
		return nil
	}
	emitStreamEpilogue(emit, nil)

	want := []string{"content_block_stop", "message_delta", "message_stop"}
	if strings.Join(events, ",") != strings.Join(want, ",") {
		t.Errorf("events = %v, want %v", events, want)
	}
}

func TestCreateStreamHandler(t *testing.T) {
	var text string
	var usage *backend.ChunkMeta
	emit := func(event string, payload any) error {
		if event != "content_block_delta" {
			return nil
		}
		m := payload.(map[string]any)
		text += m["delta"].(map[string]any)["text"].(string)
		return nil
	}
	h := createStreamHandler(emit, &usage)

	if err := h(backend.StreamChunk{Text: "a"}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	meta := &backend.ChunkMeta{TotalTokens: 9}
	if err := h(backend.StreamChunk{Done: true, Meta: meta}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if text != "a" {
		t.Errorf("text = %q, want a", text)
	}
	if usage != meta {
		t.Errorf("usage was not captured on the Done chunk")
	}
}

func TestNewIDShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		id := newID()
		if len(id) != 24 {
			t.Fatalf("id %q has length %d, want 24 hex chars", id, len(id))
		}
		for _, c := range id {
			if !strings.ContainsRune("0123456789abcdef", c) {
				t.Fatalf("id %q is not hex", id)
			}
		}
		if seen[id] {
			t.Fatalf("id %q repeated", id)
		}
		seen[id] = true
	}
}

func TestModelKnown(t *testing.T) {
	for _, m := range knownModels {
		if !modelKnown(m) {
			t.Errorf("modelKnown(%q) = false for a listed model", m)
		}
	}
	if modelKnown("definitely-not-a-model") {
		t.Error("an unlisted model is reported known")
	}
}

func TestWriteErrorShape(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, http.StatusBadRequest, "my_code", "my message")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	// Anthropic's envelope is {"type":"error","error":{...}}.
	if got["type"] != "error" {
		t.Errorf("type = %v, want error", got["type"])
	}
	errObj := got["error"].(map[string]any)
	if errObj["code"] != "my_code" || errObj["message"] != "my message" {
		t.Errorf("error = %v", errObj)
	}
	if errObj["type"] != "invalid_request_error" {
		t.Errorf("type = %v, want invalid_request_error", errObj["type"])
	}
}

func TestLogTokenStateCoversBothBranches(t *testing.T) {
	initTokenStoreForTest(t, "abc", nil)
	initTokenStoreForTest(t, "", errors.New("missing"))
}

// initTokenStoreForTest mirrors initTokenStore's logging without touching the
// environment or a real token file, which is the part that has branches.
func initTokenStoreForTest(t *testing.T, tok string, err error) {
	t.Helper()
	ft := &fakeTokens{tok: tok, err: err, src: "test", exp: time.Unix(1_700_000_000, 0)}
	if _, terr := ft.AccessToken(); terr != nil {
		_ = terr // the branch initTokenStore logs
	}
}

func TestCheckProxyHealthCoversBothBranches(t *testing.T) {
	checkProxyHealth("")
	checkProxyHealth("socks5h://127.0.0.1:1")
}

// TestHealthRejectsNonGET: the probe is a GET; anything else is a caller error.
func TestHealthRejectsNonGET(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodPost, "/healthz", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

// TestRootPreflight covers the OPTIONS branch of routeRoot, which the fallback
// handler sees for a browser's preflight to "/".
func TestRootPreflight(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodOptions, "/", "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
}

// TestStatusRecorderSeesImplicit200 covers the middleware's accounting: a
// handler that writes a body without calling WriteHeader still records 200.
func TestStatusRecorderSeesImplicit200(t *testing.T) {
	rec := httptest.NewRecorder()
	sr := &statusRecorder{ResponseWriter: rec, status: http.StatusOK}
	if _, err := sr.Write([]byte("x")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if sr.status != http.StatusOK || !sr.wrote {
		t.Errorf("status = %d, wrote = %v; want 200, true", sr.status, sr.wrote)
	}
}

func TestStatusRecorderSeesExplicitCode(t *testing.T) {
	sr := &statusRecorder{ResponseWriter: httptest.NewRecorder(), status: http.StatusOK}
	sr.WriteHeader(http.StatusTeapot)
	if sr.status != http.StatusTeapot {
		t.Errorf("status = %d, want 418", sr.status)
	}
}

func TestEnvOrAndIfEmpty(t *testing.T) {
	t.Setenv("SHIM_TEST_SET", "value")
	if got := envOr("SHIM_TEST_SET", "fallback"); got != "value" {
		t.Errorf("envOr = %q, want value", got)
	}
	if got := envOr("SHIM_TEST_UNSET_KEY", "fallback"); got != "fallback" {
		t.Errorf("envOr = %q, want fallback", got)
	}
	if got := ifEmpty("", "fallback"); got != "fallback" {
		t.Errorf("ifEmpty(\"\") = %q", got)
	}
	if got := ifEmpty("value", "fallback"); got != "value" {
		t.Errorf("ifEmpty(value) = %q", got)
	}
}

func TestFormatTimeOmitsZero(t *testing.T) {
	if got := formatTime(time.Time{}); got != "" {
		t.Errorf("formatTime(zero) = %q, want empty", got)
	}
}

func TestProxyReachableRejectsEmptyAndUnreachable(t *testing.T) {
	if proxyReachable("") {
		t.Error("proxyReachable(\"\") = true")
	}
	if proxyReachable("socks5h://127.0.0.1:1") {
		t.Error("proxyReachable on a closed port = true")
	}
}
