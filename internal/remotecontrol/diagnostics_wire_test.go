package remotecontrol

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/core/wirehistory"
)

// wireTestCall captures one call the way the host does.
func wireTestCall(h *diagnosticsHTTP, id, model, system string, tools []string, messages [][2]string) {
	h.dispatcher.CaptureWireCall(id, model, system, tools, messages)
}

func wireMsg(pairs ...string) [][2]string {
	out := make([][2]string, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, [2]string{pairs[i], pairs[i+1]})
	}
	return out
}

// TestWireReportsTurnCountAndCalls pins the two headline facts: how many calls
// were made and how many of them were conversation turns.
func TestWireReportsTurnCountAndCalls(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	tools := []string{"read_file\x00Read a file\x00{}"}
	wireTestCall(h, "c", "m", "sys", tools, wireMsg("user", "one"))
	wireTestCall(h, "c", "m", "sys", tools, wireMsg("user", "one", "assistant", "two"))
	// A compaction call has no tool declarations.
	wireTestCall(h, "c", "m", "summarise this", nil, wireMsg("user", "compact"))

	response, _ := diagnosticsTestGET(t, h, "wire?conversation=c", http.StatusOK)
	data := diagnosticsTestData(t, response)
	if got := data["turns"]; got != float64(2) {
		t.Fatalf("turns = %v, want 2 conversation calls (the no-tools call is not a turn)", got)
	}
	if got := data["retainedCalls"]; got != float64(3) {
		t.Fatalf("retainedCalls = %v, want 3", got)
	}
	items := data["items"].([]any)
	last := items[len(items)-1].(map[string]any)
	if last["kind"] != "no-tools" {
		t.Fatalf("compaction call kind = %v, want no-tools", last["kind"])
	}
}

// TestWireDetectsAppendOnlyAsReusable pins the good case: a growing message list
// with an unchanged prologue can reuse its prefix.
func TestWireDetectsAppendOnlyAsReusable(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	tools := []string{"read_file\x00Read a file\x00{}"}
	wireTestCall(h, "c", "m", "sys", tools, wireMsg("user", "one"))
	wireTestCall(h, "c", "m", "sys", tools, wireMsg("user", "one", "assistant", "two", "user", "three"))

	response, _ := diagnosticsTestGET(t, h, "wire?conversation=c", http.StatusOK)
	items := diagnosticsTestData(t, response)["items"].([]any)
	change := items[1].(map[string]any)["change"].(map[string]any)
	if change["cachePrefix"] != "reusable" {
		t.Fatalf("cachePrefix = %v, want reusable: %v", change["cachePrefix"], change)
	}
	if change["appendOnly"] != true || change["prefixMessages"] != float64(1) {
		t.Fatalf("append-only facts wrong: %v", change)
	}
	if change["addedMessages"] != float64(2) {
		t.Fatalf("addedMessages = %v, want 2", change["addedMessages"])
	}
}

// TestWireDetectsAChangedSystemPromptAsCacheBreaking pins the failure the view
// exists to expose: a volatile prologue invalidates the whole prefix even though
// every message is unchanged.
func TestWireDetectsAChangedSystemPromptAsCacheBreaking(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	tools := []string{"t\x00d\x00{}"}
	wireTestCall(h, "c", "m", "sys it is 12:00:01", tools, wireMsg("user", "same"))
	wireTestCall(h, "c", "m", "sys it is 12:00:02", tools, wireMsg("user", "same", "assistant", "ok"))

	response, _ := diagnosticsTestGET(t, h, "wire?conversation=c", http.StatusOK)
	change := diagnosticsTestData(t, response)["items"].([]any)[1].(map[string]any)["change"].(map[string]any)
	if change["systemChanged"] != true {
		t.Fatalf("systemChanged = %v, want true", change["systemChanged"])
	}
	if change["cachePrefix"] != "broken" {
		t.Fatalf("cachePrefix = %v, want broken", change["cachePrefix"])
	}
	if change["reusablePrefixMessages"] != float64(0) {
		t.Fatalf("reusablePrefixMessages = %v, want 0 when the prologue moved", change["reusablePrefixMessages"])
	}
}

// TestWireDetectsAChangedToolSetAsCacheBreaking pins the other half of the
// prologue: tool declarations lead the request too.
func TestWireDetectsAChangedToolSetAsCacheBreaking(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	wireTestCall(h, "c", "m", "sys", []string{"a\x00d\x00{}"}, wireMsg("user", "same"))
	wireTestCall(h, "c", "m", "sys", []string{"a\x00d\x00{}", "b\x00d\x00{}"}, wireMsg("user", "same"))

	response, _ := diagnosticsTestGET(t, h, "wire?conversation=c", http.StatusOK)
	change := diagnosticsTestData(t, response)["items"].([]any)[1].(map[string]any)["change"].(map[string]any)
	if change["toolsChanged"] != true || change["cachePrefix"] != "broken" {
		t.Fatalf("tool change not detected: %v", change)
	}
}

// TestWireDetectsAnEditedEarlierMessage pins the third way a prefix breaks: the
// list did not merely grow, an earlier message was replaced.
func TestWireDetectsAnEditedEarlierMessage(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	tools := []string{"t\x00d\x00{}"}
	wireTestCall(h, "c", "m", "sys", tools, wireMsg("user", "one", "assistant", "two"))
	wireTestCall(h, "c", "m", "sys", tools, wireMsg("user", "one", "assistant", "TWO"))

	response, _ := diagnosticsTestGET(t, h, "wire?conversation=c", http.StatusOK)
	change := diagnosticsTestData(t, response)["items"].([]any)[1].(map[string]any)["change"].(map[string]any)
	if change["appendOnly"] != false || change["cachePrefix"] != "broken" {
		t.Fatalf("edited message not detected: %v", change)
	}
	if change["firstDivergentMessage"] != float64(1) {
		t.Fatalf("firstDivergentMessage = %v, want 1", change["firstDivergentMessage"])
	}
	if change["reusablePrefixMessages"] != float64(1) {
		t.Fatalf("reusablePrefixMessages = %v, want 1 (the first message is still shared)", change["reusablePrefixMessages"])
	}
}

// TestWireIsBoundedAndReportsEviction pins the memory bound: the oldest calls
// age out and the reported count says so.
func TestWireIsBoundedAndReportsEviction(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	tools := []string{"t\x00d\x00{}"}
	for i := 0; i < wirehistory.DefaultMaxCalls+5; i++ {
		wireTestCall(h, "c", "m", "sys", tools, wireMsg("user", fmt.Sprint("m", i)))
	}
	response, _ := diagnosticsTestGET(t, h, "wire?conversation=c", http.StatusOK)
	data := diagnosticsTestData(t, response)
	if got := data["retainedCalls"]; got != float64(wirehistory.DefaultMaxCalls) {
		t.Fatalf("retainedCalls = %v, want the bound %d", got, wirehistory.DefaultMaxCalls)
	}
	items := data["items"].([]any)
	first := items[0].(map[string]any)
	if first["index"] != float64(5) {
		t.Fatalf("oldest retained index = %v, want 5 (five evicted)", first["index"])
	}
}

// TestWireUnknownConversationIsUnavailable pins honesty: no calls means the view
// says nobody captured any, not that zero calls happened.
func TestWireUnknownConversationIsUnavailable(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	response, _ := diagnosticsTestGET(t, h, "wire?conversation=nobody", http.StatusOK)
	availability := response["availability"].(map[string]any)
	if availability["status"] != "unavailable" {
		t.Fatalf("availability = %v, want unavailable", availability)
	}
}

// TestWireRequiresConversationScope pins the routing guard.
func TestWireRequiresConversationScope(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	diagnosticsTestGET(t, h, "wire", http.StatusBadRequest)
	diagnosticsTestGET(t, h, "wire?conversation=c&scope=process", http.StatusBadRequest)
}

// TestWireRetainsMessageTextWithoutShippingIt pins the payload shape: digests
// travel in the list, and the text is reachable only through the body endpoint.
func TestWireRetainsMessageTextWithoutShippingIt(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	wireTestCall(h, "c", "m", "sys", []string{"t\x00d\x00{}"}, wireMsg("user", strings.Repeat("long ", 100)))
	response, _ := diagnosticsTestGET(t, h, "wire?conversation=c", http.StatusOK)
	body := fmt.Sprint(response)
	if strings.Contains(body, strings.Repeat("long ", 100)) {
		t.Fatal("the message text was shipped in the list instead of its digest")
	}
	msg := diagnosticsTestData(t, response)["items"].([]any)[0].(map[string]any)["messages"].([]any)[0].(map[string]any)
	if msg["digest"] == "" || msg["bytes"] != float64(500) {
		t.Fatalf("message facts = %v", msg)
	}
}

// TestWireBodyServesRetainedText pins that the digests in the list are
// resolvable: the reader can fetch one prologue or one message by ID.
func TestWireBodyServesRetainedText(t *testing.T) {
	h := newDiagnosticsTestHandler(t)
	wireTestCall(h, "c", "m", "system prompt text", []string{"t\x00d\x00{}"}, wireMsg("user", "the message body"))

	call := "w-0-0"
	response, _ := diagnosticsTestGET(t, h, "body?conversation=c&id="+call, http.StatusOK)
	body := diagnosticsTestData(t, response)
	if body["text"] != "the message body" {
		t.Fatalf("message body = %v, want the retained text", body["text"])
	}

	sys, _ := diagnosticsTestGET(t, h, "body?conversation=c&id=w-0-sys", http.StatusOK)
	if got := diagnosticsTestData(t, sys)["text"]; got != "system prompt text" {
		t.Fatalf("system text = %v", got)
	}

	tools, _ := diagnosticsTestGET(t, h, "body?conversation=c&id=w-0-tools", http.StatusOK)
	if got, _ := diagnosticsTestData(t, tools)["text"].(string); !strings.Contains(got, "t\x00d") {
		t.Fatalf("tools text = %q", got)
	}

	diagnosticsTestGET(t, h, "body?conversation=c&id=w-9-0", http.StatusNotFound)
	diagnosticsTestGET(t, h, "body?conversation=c&id=w-0-7", http.StatusNotFound)
}
