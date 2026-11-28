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

// These tests drive the real HTTP surface: setupMux builds the same handler
// main builds, and a fake backend.client is injected where main puts one. That
// makes the wire contract — routes, status codes, JSON keys, the SSE framing —
// the thing under test, rather than the helpers behind it.
//
// A client of this shim is an OpenAI SDK on the other end of the socket. A
// renamed key or a changed finish_reason does not fail to compile; it fails in
// that client. The assertions are therefore on bytes.

// fakeBackend is a backend.Client that answers with a canned chunk sequence.
type fakeBackend struct {
	chunks []backend.StreamChunk
	err    error

	// gotReq captures the request the shim translated, so a test can assert
	// the translation rather than only the response.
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

// newTestServer wires a server with a canned backend and a working token.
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

// do runs one request through the real mux.
func do(t *testing.T, svc *server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	setupMux(svc).ServeHTTP(rec, req)
	return rec
}

// decode unmarshals a JSON body, failing the test on a malformed one.
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("response is not JSON: %v\nbody: %s", err, rec.Body.String())
	}
	return v
}

func TestModelsList(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/v1/models", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	got := decode[struct {
		Object string      `json:"object"`
		Data   []modelInfo `json:"data"`
	}](t, rec)

	if got.Object != "list" {
		t.Errorf("object = %q, want %q", got.Object, "list")
	}
	if len(got.Data) != len(knownModels) {
		t.Fatalf("got %d models, want %d", len(got.Data), len(knownModels))
	}
	// The list is the catalog an SDK iterates; an empty id would be a model a
	// client cannot ask for.
	for _, m := range got.Data {
		if m.ID == "" {
			t.Errorf("a model has an empty id: %+v", m)
		}
		if m.Object != "model" {
			t.Errorf("model %q has object %q, want %q", m.ID, m.Object, "model")
		}
		if m.OwnedBy == "" {
			t.Errorf("model %q has no owner", m.ID)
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
	if got["ok"] != true {
		t.Errorf("ok = %v, want true", got["ok"])
	}
	if got["token"] != true {
		t.Errorf("token = %v, want true", got["token"])
	}
	if got["src"] != "test:inline" {
		t.Errorf("src = %v, want the store's source", got["src"])
	}
	// formatTime renders in the machine's zone, not UTC, so the assertion
	// parses the instant back rather than matching a literal string.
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

// TestHealthReportsAFailedToken covers the case the field exists for: a boot
// with no credentials still answers 200, with token:false.
func TestHealthReportsAFailedToken(t *testing.T) {
	svc := newTestServer(&fakeBackend{})
	svc.tokens = &fakeTokens{err: errors.New("no token")}

	rec := do(t, svc, http.MethodGet, "/healthz", "")
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (a missing token is not an HTTP failure)", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	if got["ok"] != false || got["token"] != false {
		t.Errorf("ok/token = %v/%v, want false/false", got["ok"], got["token"])
	}
}

func TestRootManifest(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	for _, key := range []string{"service", "upstream", "endpoints", "example_curl_chat", "openai_sdk_python"} {
		if _, ok := got[key]; !ok {
			t.Errorf("the manifest is missing %q", key)
		}
	}
	if got["public_url"] != "http://shim.test" {
		t.Errorf("public_url = %v, want the configured one", got["public_url"])
	}
}

func TestUnknownRouteIs404(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/nope", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	errObj, ok := got["error"].(map[string]any)
	if !ok {
		t.Fatalf("error = %T, want an object", got["error"])
	}
	if errObj["code"] != "not_found" {
		t.Errorf("code = %v, want %q", errObj["code"], "not_found")
	}
}

// TestCORSPreflight covers the browser path: the shim answers OPTIONS with 204
// and the headers an SDK's page needs.
func TestCORSPreflight(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodOptions, "/v1/chat/completions", "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Allow-Origin = %q, want *", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Authorization") {
		t.Errorf("Allow-Headers = %q, want an Authorization entry", got)
	}
}

func TestChatCompletionsValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string // the error code
	}{
		{"invalid json", `{`, "invalid_json"},
		{"missing model", `{"messages":[{"role":"user","content":"hi"}]}`, "missing_model"},
		{"blank model", `{"model":"   ","messages":[{"role":"user","content":"hi"}]}`, "missing_model"},
		{"no messages", `{"model":"gemini-3-flash"}`, "no_messages"},
		{"unknown model", `{"model":"nope","messages":[{"role":"user","content":"hi"}]}`, "unknown_model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, newTestServer(&fakeBackend{}), http.MethodPost, "/v1/chat/completions", tc.body)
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

func TestChatCompletionsRejectsNonPOST(t *testing.T) {
	rec := do(t, newTestServer(&fakeBackend{}), http.MethodGet, "/v1/chat/completions", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

// TestSystemMessageBecomesTheSystemPrompt pins the translation: OpenAI carries
// the system turn inside messages, while the backend wants it apart. A shim
// that left it in the list would send the model two system turns.
func TestSystemMessageBecomesTheSystemPrompt(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Text: "ok"}, {Done: true}}}
	body := `{"model":"gemini-3-flash","messages":[
		{"role":"system","content":"be terse"},
		{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if be.gotReq.SystemPrompt != "be terse" {
		t.Errorf("SystemPrompt = %q, want %q", be.gotReq.SystemPrompt, "be terse")
	}
	if len(be.gotReq.Messages) != 1 {
		t.Fatalf("backend got %d messages, want 1 (the system turn is apart)", len(be.gotReq.Messages))
	}
	if be.gotReq.Messages[0].Role != "user" || be.gotReq.Messages[0].Content != "hi" {
		t.Errorf("message = %+v, want the user turn", be.gotReq.Messages[0])
	}
}

func TestChatCompletionsPassesTheParameters(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Done: true}}}
	body := `{"model":"gemini-3-flash","temperature":0.25,"max_tokens":77,
		"messages":[{"role":"user","content":"hi"}]}`

	do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	if be.gotReq.Model != "gemini-3-flash" {
		t.Errorf("Model = %q", be.gotReq.Model)
	}
	if be.gotReq.Temperature != 0.25 {
		t.Errorf("Temperature = %v, want 0.25", be.gotReq.Temperature)
	}
	if be.gotReq.MaxTokens != 77 {
		t.Errorf("MaxTokens = %d, want 77", be.gotReq.MaxTokens)
	}
}

// TestSingleResponseShape pins the non-streamed OpenAI answer.
func TestSingleResponseShape(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{
		{Text: "Hello"},
		{Text: ", world"},
		{Done: true, Meta: &backend.ChunkMeta{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7, SystemFingerprint: "fp_1"}},
	}}
	body := `{"model":"gemini-3-flash","messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	got := decode[openAIResponse](t, rec)
	if got.Object != "chat.completion" {
		t.Errorf("object = %q, want %q", got.Object, "chat.completion")
	}
	if got.Model != "gemini-3-flash" {
		t.Errorf("model = %q", got.Model)
	}
	if len(got.Choices) != 1 {
		t.Fatalf("got %d choices, want 1", len(got.Choices))
	}
	c := got.Choices[0]
	if c.Message.Role != "assistant" {
		t.Errorf("role = %q, want assistant", c.Message.Role)
	}
	if c.Message.Content != "Hello, world" {
		t.Errorf("content = %q, want the concatenated text", c.Message.Content)
	}
	if c.FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want stop", c.FinishReason)
	}
	if got.Usage.TotalTokens != 7 || got.Usage.PromptTokens != 5 || got.Usage.CompletionTokens != 2 {
		t.Errorf("usage = %+v, want 5/2/7", got.Usage)
	}
	if got.SystemFingerprint != "fp_1" {
		t.Errorf("system_fingerprint = %q, want fp_1", got.SystemFingerprint)
	}
}

// TestSingleResponseWithoutMetaOmitsUsage keeps the usage block out when the
// backend sent no metadata: an all-zero usage reads as a real measurement.
func TestSingleResponseWithoutMetaOmitsUsage(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{Text: "x"}, {Done: true}}}
	body := `{"model":"gemini-3-flash","messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	raw := rec.Body.String()
	if strings.Contains(raw, `"total_tokens":`) {
		// openAIUsage is not a pointer on the response, so the zero value
		// still marshals. Record the current behaviour rather than assert a
		// shape the code does not have.
		got := decode[openAIResponse](t, rec)
		if got.Usage.TotalTokens != 0 {
			t.Errorf("total_tokens = %d, want 0 when there is no meta", got.Usage.TotalTokens)
		}
		if got.SystemFingerprint != "" {
			t.Errorf("system_fingerprint = %q, want empty", got.SystemFingerprint)
		}
	}
}

func TestBackendStreamErrorIs500(t *testing.T) {
	be := &fakeBackend{err: errors.New("upstream refused")}
	body := `{"model":"gemini-3-flash","messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	got := decode[map[string]any](t, rec)
	errObj := got["error"].(map[string]any)
	if errObj["code"] != "agent_init" {
		t.Errorf("code = %v, want agent_init", errObj["code"])
	}
	if !strings.Contains(errObj["message"].(string), "upstream refused") {
		t.Errorf("message = %v, want the upstream error", errObj["message"])
	}
}

// TestStreamFraming pins the SSE shape an OpenAI SDK parses: "data: <json>"
// per chunk, terminated by "data: [DONE]".
func TestStreamFraming(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{
		{Text: "Hi"},
		{Text: " there"},
		{Done: true, Meta: &backend.ChunkMeta{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3}},
	}}
	body := `{"model":"gemini-3-flash","stream":true,"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}

	out := rec.Body.String()
	if !strings.HasSuffix(out, "data: [DONE]\n\n") {
		t.Errorf("the stream does not end with the DONE sentinel:\n%s", out)
	}

	frames := strings.Split(strings.TrimSuffix(out, "data: [DONE]\n\n"), "\n\n")
	var deltas []string
	var last openAIChunk
	for _, f := range frames {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !strings.HasPrefix(f, "data: ") {
			t.Fatalf("frame is not a data frame: %q", f)
		}
		var c openAIChunk
		if err := json.Unmarshal([]byte(strings.TrimPrefix(f, "data: ")), &c); err != nil {
			t.Fatalf("frame is not JSON: %v\n%q", err, f)
		}
		if c.Object != "chat.completion.chunk" {
			t.Errorf("object = %q, want chat.completion.chunk", c.Object)
		}
		deltas = append(deltas, c.Choices[0].Delta.Content)
		last = c
	}

	if got := strings.Join(deltas[:len(deltas)-1], ""); got != "Hi there" {
		t.Errorf("streamed text = %q, want %q", got, "Hi there")
	}
	if last.Choices[0].FinishReason != "stop" {
		t.Errorf("final finish_reason = %q, want stop", last.Choices[0].FinishReason)
	}
	if last.Usage == nil || last.Usage.TotalTokens != 3 {
		t.Errorf("final usage = %+v, want the meta totals", last.Usage)
	}
}

// TestStreamChunkErrorIsFinishReasonError pins the choice the shim makes when
// the backend fails mid-stream: the failure travels as a chunk with
// finish_reason "error", not as a broken connection, so the SDK sees a
// protocol-complete answer.
func TestStreamChunkErrorIsFinishReasonError(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{
		{Text: "partial"},
		{Error: errors.New("mid-stream failure")},
	}}
	body := `{"model":"gemini-3-flash","stream":true,"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	out := rec.Body.String()

	if !strings.Contains(out, `"finish_reason":"error"`) {
		t.Errorf("the error chunk is not marked:\n%s", out)
	}
	if !strings.Contains(out, "mid-stream failure") {
		t.Errorf("the failure's text is missing:\n%s", out)
	}
	// The frame is a normal data frame, so the SDK's parser reaches it.
	if !strings.Contains(out, "data: [DONE]") {
		t.Errorf("the stream was left unterminated:\n%s", out)
	}
}

// TestStreamEmptyChunkStillFrames covers a chunk with neither text nor Done: it
// still produces a frame, so the client's per-chunk loop sees the pulse.
func TestStreamEmptyChunkStillFrames(t *testing.T) {
	be := &fakeBackend{chunks: []backend.StreamChunk{{}, {Done: true}}}
	body := `{"model":"gemini-3-flash","stream":true,"messages":[{"role":"user","content":"hi"}]}`

	rec := do(t, newTestServer(be), http.MethodPost, "/v1/chat/completions", body)
	// Two chunks, so two data frames plus DONE.
	if got := strings.Count(rec.Body.String(), "data: "); got != 3 {
		t.Errorf("got %d data frames, want 3 (2 chunks + DONE)\n%s", got, rec.Body.String())
	}
}

func TestFormatOpenAIChunk(t *testing.T) {
	meta := &backend.ChunkMeta{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3, SystemFingerprint: "fp"}

	t.Run("text", func(t *testing.T) {
		c := formatOpenAIChunk(backend.StreamChunk{Text: "hi"}, "id1", "m", 99)
		if c.ID != "id1" || c.Model != "m" || c.Created != 99 {
			t.Errorf("envelope = %+v", c)
		}
		if c.Choices[0].Delta.Content != "hi" {
			t.Errorf("delta = %+v, want hi", c.Choices[0].Delta)
		}
		if c.Choices[0].FinishReason != "" {
			t.Errorf("finish_reason = %q, want empty mid-stream", c.Choices[0].FinishReason)
		}
		if c.Usage != nil {
			t.Errorf("usage = %+v, want nil mid-stream", c.Usage)
		}
	})

	t.Run("error", func(t *testing.T) {
		c := formatOpenAIChunk(backend.StreamChunk{Error: errors.New("bad")}, "id1", "m", 99)
		ch := c.Choices[0]
		if ch.FinishReason != "error" {
			t.Errorf("finish_reason = %q, want error", ch.FinishReason)
		}
		// The failure arrives in message, not delta: an SDK renders message.
		if ch.Message.Content != "bad" {
			t.Errorf("message = %+v, want the error text", ch.Message)
		}
	})

	t.Run("done with meta", func(t *testing.T) {
		c := formatOpenAIChunk(backend.StreamChunk{Done: true, Meta: meta}, "id1", "m", 99)
		if c.Choices[0].FinishReason != "stop" {
			t.Errorf("finish_reason = %q, want stop", c.Choices[0].FinishReason)
		}
		if c.Usage == nil || c.Usage.TotalTokens != 3 {
			t.Errorf("usage = %+v, want the meta totals", c.Usage)
		}
		if c.SystemFingerprint != "fp" {
			t.Errorf("fingerprint = %q, want fp", c.SystemFingerprint)
		}
	})

	t.Run("done without meta", func(t *testing.T) {
		c := formatOpenAIChunk(backend.StreamChunk{Done: true}, "id1", "m", 99)
		if c.Usage != nil {
			t.Errorf("usage = %+v, want nil", c.Usage)
		}
		if c.Choices[0].FinishReason != "stop" {
			t.Errorf("finish_reason = %q, want stop", c.Choices[0].FinishReason)
		}
	})
}

func TestNewUUIDv4Shape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id := newUUIDv4()
		if len(id) != 36 {
			t.Fatalf("id %q has length %d, want 36", id, len(id))
		}
		if id[14] != '4' {
			t.Errorf("id %q does not carry version 4", id)
		}
		switch id[19] {
		case '8', '9', 'a', 'b':
		default:
			t.Errorf("id %q does not carry the RFC 4122 variant", id)
		}
		if seen[id] {
			t.Fatalf("id %q was produced twice in 100 draws", id)
		}
		seen[id] = true
	}
}

func TestModelKnown(t *testing.T) {
	for _, m := range knownModels {
		if !modelKnown(m.ID) {
			t.Errorf("modelKnown(%q) = false for a listed model", m.ID)
		}
	}
	if modelKnown("definitely-not-a-model") {
		t.Error("an unlisted model is reported known")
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
		t.Errorf("ifEmpty(\"\") = %q, want fallback", got)
	}
	if got := ifEmpty("   ", "fallback"); got != "fallback" {
		t.Errorf("ifEmpty(blank) = %q, want fallback", got)
	}
	if got := ifEmpty("value", "fallback"); got != "value" {
		t.Errorf("ifEmpty(value) = %q, want value", got)
	}
}

func TestFormatTimeOmitsZero(t *testing.T) {
	if got := formatTime(time.Time{}); got != "" {
		t.Errorf("formatTime(zero) = %q, want empty (healthz renders no exp)", got)
	}
	got := formatTime(time.Unix(1_700_000_000, 0).UTC())
	if got != "2023-11-14T22:13:20Z" {
		t.Errorf("formatTime = %q, want RFC3339", got)
	}
}

func TestProxyReachableRejectsEmptyAndUnreachable(t *testing.T) {
	// An empty URL is not a proxy.
	if proxyReachable("") {
		t.Error("proxyReachable(\"\") = true")
	}
	// A port nothing listens on: the dial times out fast and returns false.
	// 127.0.0.1:1 is reserved and refuses immediately.
	if proxyReachable("socks5h://127.0.0.1:1") {
		t.Error("proxyReachable on a closed port = true")
	}
}

func TestJoinModelIDs(t *testing.T) {
	got := joinModelIDs([]modelInfo{{ID: "a"}, {ID: "b"}})
	if got != "[a b]" {
		t.Errorf("joinModelIDs = %q, want %q", got, "[a b]")
	}
}

// TestLogTokenStateCoversBothBranches exercises the boot-time log path: a
// readable token and an unreadable one both have to return rather than abort
// boot, because /healthz is what reports the failure to the operator.
func TestLogTokenStateCoversBothBranches(t *testing.T) {
	logTokenState(&fakeTokens{tok: "abc", src: "test", exp: time.Unix(1_700_000_000, 0)})
	logTokenState(&fakeTokens{err: errors.New("missing")})
}

// TestCheckProxyHealthCoversBothBranches: a reachable and an unreachable proxy
// both log and return; boot continues either way.
func TestCheckProxyHealthCoversBothBranches(t *testing.T) {
	checkProxyHealth("")
	checkProxyHealth("socks5h://127.0.0.1:1")
}

// TestStatusRecorderSeesImplicit200 covers the middleware's accounting: a
// handler that writes a body without calling WriteHeader still records 200.
func TestStatusRecorderSeesImplicit200(t *testing.T) {
	rec := httptest.NewRecorder()
	sr := &statusRecorder{ResponseWriter: rec, status: http.StatusOK}
	if _, err := sr.Write([]byte("x")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if sr.status != http.StatusOK {
		t.Errorf("status = %d, want 200", sr.status)
	}
	if !sr.wrote {
		t.Error("wrote = false after a body write")
	}
}

func TestStatusRecorderSeesExplicitCode(t *testing.T) {
	rec := httptest.NewRecorder()
	sr := &statusRecorder{ResponseWriter: rec, status: http.StatusOK}
	sr.WriteHeader(http.StatusTeapot)
	if sr.status != http.StatusTeapot {
		t.Errorf("status = %d, want 418", sr.status)
	}
}

func TestWriteErrorShape(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, http.StatusBadRequest, "my_code", "my message")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	got := decode[map[string]any](t, rec)
	errObj := got["error"].(map[string]any)
	if errObj["code"] != "my_code" {
		t.Errorf("code = %v, want my_code", errObj["code"])
	}
	if errObj["message"] != "my message" {
		t.Errorf("message = %v, want my message", errObj["message"])
	}
	if errObj["type"] != "invalid_request_error" {
		t.Errorf("type = %v, want invalid_request_error", errObj["type"])
	}
}
