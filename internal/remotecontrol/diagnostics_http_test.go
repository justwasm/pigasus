package remotecontrol

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

func newDiagnosticsTestHandler(t *testing.T) *diagnosticsHTTP {
	t.Helper()
	d, err := NewDispatcher(Config{Session: NewSessionState("diagnostics-test"), StatelessMode: true})
	if err != nil {
		t.Fatal(err)
	}
	return &diagnosticsHTTP{dispatcher: d, requests: wirelog.New(5), logPath: func() string { return "" }}
}

func diagnosticsTestGET(t *testing.T, h http.Handler, path string, want int) (map[string]any, *httptest.ResponseRecorder) {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, diagnosticsPrefix+path, nil))
	if rr.Code != want {
		t.Fatalf("GET %s: status %d, want %d: %s", path, rr.Code, want, rr.Body.String())
	}
	if !strings.HasPrefix(rr.Header().Get("Content-Type"), "application/json") || rr.Header().Get("Cache-Control") != "no-store" || rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing diagnostics response headers: %v", rr.Header())
	}
	var response map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("invalid response: %v: %s", err, rr.Body.String())
	}
	for _, key := range []string{"schemaVersion", "generatedAt", "revision", "scope", "availability"} {
		if response[key] == nil {
			t.Fatalf("missing %s in %v", key, response)
		}
	}
	return response, rr
}

func diagnosticsTestData(t *testing.T, response map[string]any) map[string]any {
	t.Helper()
	data, ok := response["data"].(map[string]any)
	if !ok {
		t.Fatalf("expected data object: %v", response)
	}
	return data
}

func diagnosticsTestItems(t *testing.T, response map[string]any) []any {
	t.Helper()
	items, ok := diagnosticsTestData(t, response)["items"].([]any)
	if !ok {
		t.Fatalf("expected items array: %v", response)
	}
	return items
}

func TestDiagnosticsHTTPContract(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	caps, _ := diagnosticsTestGET(t, h, "capabilities", http.StatusOK)
	if caps["data"] != nil {
		t.Fatal("capabilities data envelope hides backend and views from the frontend")
	}
	// Every advertised view must be present: six conversation/process views
	// plus the request-history view.
	if caps["schemaVersion"] != "1" || caps["backend"] != "local" || len(caps["views"].(map[string]any)) != 7 {
		t.Fatalf("capabilities: %v", caps)
	}
	if _, ok := caps["views"].(map[string]any)["wire"]; !ok {
		t.Fatalf("capabilities does not advertise the request-history view: %v", caps["views"])
	}
	items, _ := diagnosticsTestGET(t, h, "conversations", http.StatusOK)
	if len(diagnosticsTestItems(t, items)) != 0 {
		t.Fatalf("invented conversations: %v", items)
	}
	for _, path := range []string{"snapshot?conversation=unknown", "prompt?conversation=unknown", "trajectory?conversation=unknown"} {
		diagnosticsTestGET(t, h, path, http.StatusNotFound)
	}
	if h.dispatcher.trajectories.Lookup("unknown") != nil {
		t.Fatal("diagnostics read created a trajectory")
	}
	for _, path := range []string{"unknown", "requests/1-1"} {
		diagnosticsTestGET(t, h, path, http.StatusNotFound)
	}
	for _, path := range []string{
		"snapshot", "prompt?conversation=a&conversation=b", "snapshot?conversation=" + strings.Repeat("a", 257),
		"requests?limit=0", "requests?limit=257", "requests?limit=-1", "requests?limit=abc", "requests?cursor=oops",
		"requests?scope=conversation", "requests?conversation=one", "requests?scope=process&conversation=one", "logs?path=/etc/passwd",
		"body?conversation=one&path=/etc/passwd", "requests/1", "requests/-1-1", "requests/0-1", "requests/1-0",
		"requests?cursor=" + strings.Repeat("a", 257), "requests?conversation=%00", "requests?limit=%zz",
		"capabilities?" + strings.Repeat("a", 2049),
	} {
		diagnosticsTestGET(t, h, path, http.StatusBadRequest)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(method, diagnosticsPrefix+"requests", nil))
		if rr.Code != http.StatusMethodNotAllowed || rr.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s: %d, %v", method, rr.Code, rr.Header())
		}
	}
	for _, path := range []string{"capabilities", "conversations", "requests", "logs", "prompt?conversation=unknown"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodHead, diagnosticsPrefix+path, nil))
		if rr.Body.Len() != 0 {
			t.Fatalf("HEAD %s returned a body", path)
		}
	}
}

func TestDiagnosticsPromptIsolationAndBodies(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	active, window := int64(25), int64(100)
	capture := DiagnosticsPromptCapture{ConversationID: "one", Model: "model-one", ActiveTokens: &active, ContextWindow: &window,
		Sections: []DiagnosticsPromptSection{{Name: "system", Text: "private-system-one"}},
		Tools:    []DiagnosticsPromptTool{{Name: "read", Description: "reads a file", Schema: "private-schema-one"}},
		History:  []DiagnosticsPromptMessage{{Role: "user", Text: "private-history-one"}}}
	h.dispatcher.CaptureDiagnosticsPrompt(capture)
	h.dispatcher.CaptureDiagnosticsPrompt(DiagnosticsPromptCapture{ConversationID: "two", Model: "model-two", Sections: []DiagnosticsPromptSection{{Name: "system", Text: "private-system-two"}}})
	active = 99
	capture.Sections[0].Text = "mutated"
	projection, rr := diagnosticsTestGET(t, h, "prompt?conversation=one", http.StatusOK)
	for _, text := range []string{"private-system-one", "private-schema-one", "private-history-one", "private-system-two", "mutated"} {
		if strings.Contains(rr.Body.String(), text) {
			t.Fatalf("prompt list leaked body %q", text)
		}
	}
	data := diagnosticsTestData(t, projection)
	bodyID := data["sections"].([]any)[0].(map[string]any)["bodyId"].(string)
	body, _ := diagnosticsTestGET(t, h, "body?conversation=one&id="+url.QueryEscape(bodyID), http.StatusOK)
	if diagnosticsTestData(t, body)["text"] != "private-system-one" {
		t.Fatalf("body was mutated: %v", body)
	}
	diagnosticsTestGET(t, h, "body?conversation=two&id="+bodyID, http.StatusNotFound)
	other := newDiagnosticsTestHandler(t)
	diagnosticsTestGET(t, other, "body?conversation=one&id="+bodyID, http.StatusNotFound)
	snapshot, _ := diagnosticsTestGET(t, h, "snapshot?conversation=one", http.StatusOK)
	context := diagnosticsTestData(t, snapshot)["context"].(map[string]any)
	if context["activeTokens"].(map[string]any)["value"] != float64(25) || context["occupancy"].(map[string]any)["value"] != 0.25 {
		t.Fatalf("captured accounting changed: %v", context)
	}
	if context["providerUsage"].(map[string]any)["value"] != nil {
		t.Fatalf("fabricated provider usage: %v", context)
	}
	again, _ := diagnosticsTestGET(t, h, "snapshot?conversation=one", http.StatusOK)
	if snapshot["revision"] != again["revision"] {
		t.Fatal("revision changes without evidence mutation")
	}
	h.dispatcher.CaptureDiagnosticsPrompt(capture)
	changed, _ := diagnosticsTestGET(t, h, "snapshot?conversation=one", http.StatusOK)
	if changed["revision"] == snapshot["revision"] {
		t.Fatal("capture did not change snapshot revision")
	}
	diagnosticsTestGET(t, h, "body?conversation=one&id="+bodyID, http.StatusNotFound)
}

func TestDiagnosticsPromptBoundsAndEviction(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	large := strings.Repeat("界", diagnosticsMaxText)
	capture := DiagnosticsPromptCapture{ConversationID: "bounded"}
	for range diagnosticsMaxItems + 1 {
		capture.Sections = append(capture.Sections, DiagnosticsPromptSection{Name: "section", Text: large})
	}
	h.dispatcher.CaptureDiagnosticsPrompt(capture)
	stored, ok := h.dispatcher.diagnosticsPrompt("bounded")
	if !ok || !stored.truncated || len(stored.sections) != diagnosticsMaxItems {
		t.Fatalf("capture is not bounded: %v %d", ok, len(stored.sections))
	}
	retained := 0
	ids := map[string]bool{}
	for _, item := range stored.sections {
		id := item["bodyId"].(string)
		if ids[id] {
			t.Fatal("capture resource IDs alias distinct original body metadata")
		}
		ids[id] = true
		body := stored.bodies[id]
		retained += len(body.Text)
		if len(body.Text) > diagnosticsMaxText || !utf8.ValidString(body.Text) || !body.Truncated || body.Bytes != len(large) {
			t.Fatalf("invalid bounded body: %d %d", len(body.Text), body.Bytes)
		}
	}
	if retained > diagnosticsMaxCaptureBytes {
		t.Fatalf("capture retained %d bytes", retained)
	}
	for i := range diagnosticsMaxCaptures {
		h.dispatcher.CaptureDiagnosticsPrompt(DiagnosticsPromptCapture{ConversationID: fmt.Sprint("eviction-", i)})
	}
	if _, ok := h.dispatcher.diagnosticsPrompt("bounded"); ok {
		t.Fatal("old capture was not evicted")
	}
	if got := diagnosticsText("a\xff界", 5); !utf8.ValidString(got) || len(got) > 5 {
		t.Fatalf("invalid bounded UTF8: %q", got)
	}
}

func TestDiagnosticsTrajectoryPaginationAndRevisions(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	trajectory := h.dispatcher.trajectories.Get("one")
	trajectory.Append(lsUserInputStep("private-user-input"))
	trajectory.Append(lsPlannerResponseStep("private-assistant-response", "", 0))
	first, rr := diagnosticsTestGET(t, h, "trajectory?conversation=one&limit=1", http.StatusOK)
	if strings.Contains(rr.Body.String(), "private-") || len(diagnosticsTestItems(t, first)) != 1 {
		t.Fatal("trajectory list leaked body or did not paginate")
	}
	id := diagnosticsTestItems(t, first)[0].(map[string]any)["bodyId"].(string)
	body, _ := diagnosticsTestGET(t, h, "body?conversation=one&id="+id, http.StatusOK)
	if !strings.Contains(diagnosticsTestData(t, body)["text"].(string), "private-user-input") {
		t.Fatal("trajectory body missing retained step")
	}
	next := first["nextCursor"].(string)
	second, _ := diagnosticsTestGET(t, h, "trajectory?conversation=one&limit=1&cursor="+url.QueryEscape(next), http.StatusOK)
	if diagnosticsTestItems(t, second)[0].(map[string]any)["index"] != float64(1) {
		t.Fatal("wrong second trajectory page")
	}
	h.dispatcher.trajectories.Get("two").Append(lsUserInputStep("two"))
	diagnosticsTestGET(t, h, "trajectory?conversation=two&limit=1&cursor="+url.QueryEscape(next), http.StatusConflict)
	trajectory.Update(0, lsUserInputStep("changed"))
	diagnosticsTestGET(t, h, "trajectory?conversation=one&limit=1&cursor="+url.QueryEscape(next), http.StatusConflict)
	diagnosticsTestGET(t, h, "body?conversation=one&id="+id, http.StatusNotFound)
	before, _ := diagnosticsTestGET(t, h, "snapshot?conversation=one", http.StatusOK)
	trajectory.Restart("fresh-trajectory")
	after, _ := diagnosticsTestGET(t, h, "snapshot?conversation=one", http.StatusOK)
	if before["revision"] == after["revision"] {
		t.Fatal("trajectory restart did not invalidate snapshot")
	}
	text, truncated, err := diagnosticsStepText(map[string]any{"output": strings.Repeat("<>&", diagnosticsMaxText)})
	if err != nil || !truncated || len(text) > diagnosticsMaxText {
		t.Fatalf("step body not bounded: %d, %v, %v", len(text), truncated, err)
	}
}

func TestDiagnosticsRequestsProcessScopeAndPerformance(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	r := h.requests.Add(wirelog.Record{Method: "POST", URL: "https://user:password@provider.test/request?access_token=private-access-token", Status: 200, Duration: 3 * time.Second, FirstToken: time.Second, CompletionTokens: 10,
		RequestHeaders: http.Header{"Authorization": {"Bearer private-auth"}, "X-Codeium-Csrf-Token": {"private-csrf"}},
		RequestBody:    "private-request-body", ResponseBody: "private-response-body", RequestTruncated: true})
	h.requests.Add(wirelog.Record{Status: 200, Duration: 7 * time.Second, FirstToken: 2 * time.Second, CompletionTokens: 100})
	h.requests.Add(wirelog.Record{Status: 500, Duration: 5 * time.Second, FirstToken: time.Second, CompletionTokens: 999})
	first, rr := diagnosticsTestGET(t, h, "requests?scope=process&limit=1", http.StatusOK)
	for _, secret := range []string{"private-request-body", "private-response-body", "private-auth", "private-csrf", "private-access-token", "password"} {
		if strings.Contains(rr.Body.String(), secret) {
			t.Fatalf("request metadata leaked %q", secret)
		}
	}
	data := diagnosticsTestData(t, first)
	stats := data["statistics"].(map[string]any)
	if stats["ttftSamples"] != float64(2) || stats["meanTTFTMs"] != 1500.0 || stats["p50TTFTMs"] != 1000.0 || stats["p95TTFTMs"] != 2000.0 || stats["weightedCompletionTokensPerSecond"] != float64(110)/7 {
		t.Fatalf("performance differs from shared calculation: %v", stats)
	}
	item := diagnosticsTestItems(t, first)[0].(map[string]any)
	if item["conversationId"] != nil || first["scope"] != "process" {
		t.Fatal("invented request attribution")
	}
	id := item["id"].(string)
	detail, rr := diagnosticsTestGET(t, h, "requests/"+id, http.StatusOK)
	for _, secret := range []string{"private-auth", "private-csrf", "private-access-token", "password"} {
		if strings.Contains(rr.Body.String(), secret) {
			t.Fatalf("request detail leaked credential %q", secret)
		}
	}
	if diagnosticsTestData(t, detail)["requestBody"].(map[string]any)["text"] != "private-request-body" || diagnosticsTestData(t, detail)["requestBody"].(map[string]any)["truncated"] != true {
		t.Fatal("request detail lost saved body metadata")
	}
	if r.RequestHeaders.Get("Authorization") != "Bearer private-auth" {
		t.Fatal("diagnostics mutated recorder headers")
	}
	errorText := diagnosticsRequestError(`Post "https://user:password@provider.test/request?access_token=private-access-token": timeout`)
	if strings.Contains(errorText, "password") || strings.Contains(errorText, "private-access-token") || !strings.Contains(errorText, "timeout") {
		t.Fatalf("transport error lost meaning or leaked URL credentials: %s", errorText)
	}
	cursor := first["nextCursor"].(string)
	diagnosticsTestGET(t, h, "requests?limit=1&cursor="+url.QueryEscape(cursor), http.StatusOK)
	h.requests.Reset()
	fresh := h.requests.Add(wirelog.Record{Method: "POST", Status: 200})
	if fresh.Generation == r.Generation {
		t.Fatal("recorder reset did not advance generation")
	}
	diagnosticsTestGET(t, h, "requests/"+id, http.StatusNotFound)
	diagnosticsTestGET(t, h, "requests?cursor="+url.QueryEscape(cursor), http.StatusConflict)
	for range 6 {
		h.requests.Add(wirelog.Record{Status: 200})
	}
	diagnosticsTestGET(t, h, "requests/"+diagnosticsRequestID(fresh), http.StatusNotFound)
	unknown := diagnosticsRequestMetadata(wirelog.Record{})
	for _, field := range []string{"ttftMs", "ttfbMs", "durationMs", "promptTokens", "completionTokensPerSecond", "status"} {
		if unknown[field] != nil {
			t.Fatalf("missing measurement %s became zero", field)
		}
	}
}

func TestDiagnosticsLogsBoundedFixedSource(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	missing, _ := diagnosticsTestGET(t, h, "logs", http.StatusOK)
	if missing["availability"].(map[string]any)["status"] != "unavailable" {
		t.Fatal("missing process log presented as an empty available log")
	}
	path := filepath.Join(t.TempDir(), "process.log")
	if err := os.WriteFile(path, []byte("[2026-12-06 15:00:00.000] [diagnostics] private-log-one\nprivate-log-two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h.logPath = func() string { return path }
	list, rr := diagnosticsTestGET(t, h, "logs?scope=process&limit=1", http.StatusOK)
	if strings.Contains(rr.Body.String(), "private-log") || strings.Contains(rr.Body.String(), path) {
		t.Fatal("log list leaked body or filesystem path")
	}
	id := diagnosticsTestItems(t, list)[0].(map[string]any)["bodyId"].(string)
	body, _ := diagnosticsTestGET(t, h, "body?conversation=&id="+id, http.StatusOK)
	metadata := diagnosticsTestItems(t, list)[0].(map[string]any)
	if metadata["component"] != "diagnostics" || metadata["timestamp"] != "2026-12-06 15:00:00.000" {
		t.Fatalf("fixed log metadata missing: %v", metadata)
	}
	if body["scope"] != "process" || !strings.Contains(diagnosticsTestData(t, body)["text"].(string), "private-log-one") {
		t.Fatalf("wrong process log body: %v", body)
	}
	again, _ := diagnosticsTestGET(t, h, "logs?limit=1", http.StatusOK)
	if again["revision"] != list["revision"] {
		t.Fatal("read-only log fetch changed revision")
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", diagnosticsLogTailBytes*2)), 0600); err != nil {
		t.Fatal(err)
	}
	bounded, _ := diagnosticsTestGET(t, h, "logs", http.StatusOK)
	if diagnosticsTestData(t, bounded)["truncated"] != true {
		t.Fatal("oversized process log did not report truncation")
	}
	diagnosticsTestGET(t, h, "body?id="+id, http.StatusNotFound)
	diagnosticsTestGET(t, h, "logs?limit=1&cursor="+url.QueryEscape(list["nextCursor"].(string)), http.StatusConflict)
	diagnosticsTestGET(t, h, "logs?file="+url.QueryEscape(path), http.StatusBadRequest)
	diagnosticsTestGET(t, h, "body?id="+url.QueryEscape(path), http.StatusBadRequest)
}

func TestDiagnosticsConcurrentCaptureAndSnapshot(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	h.dispatcher.CaptureDiagnosticsPrompt(DiagnosticsPromptCapture{ConversationID: "live"})
	trajectory := h.dispatcher.trajectories.Get("live")
	trajectory.Append(lsUserInputStep("initial"))
	var writers sync.WaitGroup
	writers.Add(1)
	go func() {
		defer writers.Done()
		for i := range 100 {
			h.dispatcher.CaptureDiagnosticsPrompt(DiagnosticsPromptCapture{ConversationID: "live", Sections: []DiagnosticsPromptSection{{Name: "system", Text: fmt.Sprint(i)}}})
			trajectory.Update(0, lsUserInputStep(fmt.Sprint(i)))
			h.requests.Add(wirelog.Record{Status: 200})
		}
	}()
	for range 100 {
		for _, path := range []string{"conversations", "snapshot?conversation=live", "prompt?conversation=live", "trajectory?conversation=live", "requests"} {
			diagnosticsTestGET(t, h, path, http.StatusOK)
		}
	}
	writers.Wait()
}

func TestDiagnosticsLiveHTTP(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	h.dispatcher.CaptureDiagnosticsPrompt(DiagnosticsPromptCapture{ConversationID: "http-conversation", Model: "captured-model"})
	server := httptest.NewServer(h)
	defer server.Close()
	response, err := server.Client().Get(server.URL + diagnosticsPrefix + "snapshot?conversation=http-conversation")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || !strings.Contains(string(body), "captured-model") {
		t.Fatalf("live HTTP diagnostics: %d %v %s", response.StatusCode, err, body)
	}
}
