package remotecontrol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/core/clilog"
	"github.com/justwasm/pigasus/internal/core/wirelog"
)

const diagnosticsPrefix = "/__agy/api/diagnostics/v1/"

// RequestsRecorderArmed reports whether this process armed its HTTP request
// recorder (backendselect.EnableRecording).
//
// The recorder is opt-in because it holds request and response bodies, so a
// host can legitimately run without it. The Requests view has to tell those
// two states apart: "no requests yet" and "nothing was recorded" are
// different facts, and only the second one means the evidence is missing.
//
// The host injects the real predicate next to the other backend wiring
// (internal/clirunner). The default keeps an un-injected dispatcher, and the
// tests that drive it directly, behaving as they did before: a caller that
// wrote records expects to read them back.
var RequestsRecorderArmed = func() bool { return true }

// diagnosticsHTTP only reads the execution dispatcher's retained facts. The
// transport owns authentication and origin checks before invoking this handler.
// Keep the recorder pointer stable for the handler's lifetime, including tests
// which replace the process recorder before constructing their handler.
type diagnosticsHTTP struct {
	dispatcher *Dispatcher
	requests   *wirelog.Store
	logPath    func() string
}

type diagnosticsAvailability struct {
	Available bool   `json:"available"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
}

type diagnosticsResponse struct {
	SchemaVersion string                  `json:"schemaVersion"`
	GeneratedAt   time.Time               `json:"generatedAt"`
	Revision      string                  `json:"revision"`
	Scope         string                  `json:"scope"`
	Conversation  string                  `json:"conversationId,omitempty"`
	Availability  diagnosticsAvailability `json:"availability"`
	Data          any                     `json:"data,omitempty"`
	NextCursor    string                  `json:"nextCursor,omitempty"`
	Backend       string                  `json:"backend,omitempty"`
	Views         map[string]any          `json:"views,omitempty"`
	Error         string                  `json:"error,omitempty"`
	ReadOnly      bool                    `json:"readOnly,omitempty"`
	Limits        map[string]int          `json:"limits,omitempty"`
	Warning       string                  `json:"warning,omitempty"`
}

// DiagnosticsHandler exposes bounded, read-only evidence from this dispatcher.
// It must be mounted behind the transport's sensitive diagnostics auth gate.
func (d *Dispatcher) DiagnosticsHandler() http.Handler {
	return &diagnosticsHTTP{dispatcher: d, requests: wirelog.Shared(), logPath: clilog.Path}
}

func diagnosticsAvailable() diagnosticsAvailability {
	return diagnosticsAvailability{Available: true, Status: "available"}
}

func diagnosticsUnavailable(reason string) diagnosticsAvailability {
	return diagnosticsAvailability{Status: "unavailable", Reason: reason}
}

// diagnosticsRevision hashes only stable evidence, never the response time.
func diagnosticsRevision(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func (h *diagnosticsHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	response := diagnosticsResponse{SchemaVersion: "1", GeneratedAt: time.Now().UTC(), Revision: "unavailable", Scope: "process", Availability: diagnosticsAvailable()}
	status := http.StatusOK
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		status, response.Error = http.StatusMethodNotAllowed, "diagnostics only supports GET and HEAD"
	} else if !strings.HasPrefix(r.URL.Path, diagnosticsPrefix) {
		status, response.Error = http.StatusNotFound, "unknown diagnostics endpoint"
	} else {
		path := strings.TrimPrefix(r.URL.Path, diagnosticsPrefix)
		query, err := diagnosticsQuery(r.URL.RawQuery)
		if err != nil {
			status, response.Error = http.StatusBadRequest, err.Error()
		} else if h.dispatcher == nil {
			status, response.Availability = http.StatusServiceUnavailable, diagnosticsUnavailable("The local execution dispatcher is unavailable.")
		} else {
			status = h.serve(path, query, &response)
		}
	}
	if response.Error != "" && response.Availability.Status == "available" {
		response.Availability = diagnosticsAvailability{Status: "error", Reason: response.Error}
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(response)
	}
}

func diagnosticsQuery(raw string) (url.Values, error) {
	if len(raw) > 2048 {
		return nil, fmt.Errorf("diagnostics query exceeds 2048 bytes")
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid diagnostics query encoding")
	}
	for key, values := range q {
		if len(values) != 1 {
			return nil, fmt.Errorf("duplicate diagnostics query parameter")
		}
		maxLength := 256
		switch key {
		case "conversation", "id", "cursor":
		case "scope":
			maxLength = 16
		case "limit":
			maxLength = 3
		default:
			return nil, fmt.Errorf("unsupported diagnostics query parameter")
		}
		if len(values[0]) > maxLength || strings.IndexFunc(values[0], func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
			return nil, fmt.Errorf("invalid or oversized diagnostics query value")
		}
	}
	return q, nil
}

func (h *diagnosticsHTTP) serve(path string, q url.Values, out *diagnosticsResponse) int {
	switch path {
	case "capabilities":
		h.capabilities(out)
		return http.StatusOK
	case "conversations":
		return h.conversations(q, out)
	case "wire", "snapshot", "prompt", "trajectory":
		id := q.Get("conversation")
		if id == "" || q.Get("scope") != "" && q.Get("scope") != "conversation" {
			out.Error = "a conversation ID and conversation scope are required"
			return http.StatusBadRequest
		}
		out.Scope, out.Conversation = "conversation", id
		if path == "wire" {
			return h.wire(id, q, out)
		}
		return h.conversation(path, id, q, out)
	case "requests", "logs":
		if q.Get("conversation") != "" || q.Get("scope") != "" && q.Get("scope") != "process" {
			out.Error = "this evidence is process scoped; conversation attribution is unavailable"
			return http.StatusBadRequest
		}
		if path == "requests" {
			return h.requestList(q, out)
		}
		return h.logs(q, out)
	case "body":
		return h.body(q, out)
	default:
		if strings.HasPrefix(path, "requests/") {
			if q.Get("conversation") != "" || q.Get("scope") != "" && q.Get("scope") != "process" {
				out.Error = "request evidence is process scoped"
				return http.StatusBadRequest
			}
			return h.requestDetail(strings.TrimPrefix(path, "requests/"), out)
		}
		out.Error = "unknown diagnostics endpoint"
		return http.StatusNotFound
	}
}

func (h *diagnosticsHTTP) capabilities(out *diagnosticsResponse) {
	out.Backend = "local"
	out.Views = make(map[string]any)
	for _, view := range []string{"summary", "prompt", "trajectory", "context", "wire"} {
		out.Views[view] = map[string]any{"available": true, "status": "available", "scope": "conversation", "reason": "Only retained execution evidence is available; uncaptured facts are explicitly unavailable."}
	}
	requests := diagnosticsAvailable()
	if h.requests == nil {
		requests = diagnosticsUnavailable("No process request recorder is installed.")
	}
	out.Views["requests"] = map[string]any{"available": requests.Available, "scope": "process", "status": requests.Status, "reason": "Retained process requests include other conversations, retries and subagents; attribution is unknown. " + requests.Reason}
	logs := diagnosticsUnavailable("No current process log has been configured.")
	if h.logPath != nil && h.logPath() != "" {
		logs = diagnosticsAvailable()
	}
	out.Views["logs"] = map[string]any{"available": logs.Available, "status": logs.Status, "scope": "process", "reason": logs.Reason}
	// Capabilities stay at the envelope root, as expected by both host clients
	// and the frontend's payload() fallback. A data object would hide views.
	out.ReadOnly = true
	out.Limits = map[string]int{"maxPageItems": diagnosticsMaxItems, "maxBodyBytes": diagnosticsMaxText, "maxCaptures": diagnosticsMaxCaptures}
	out.Warning = "Bodies may contain credentials, prompts, or private file content."
	out.Revision = diagnosticsRevision([]any{out.Backend, out.Views, out.Limits})
}

// diagnosticsPage binds an offset to the evidence revision. A stale cursor is
// rejected instead of silently skipping or duplicating rows after eviction.
func diagnosticsPage(q url.Values, revision string, total int) (start, end int, next string, err error) {
	limit := 100
	if value, ok := q["limit"]; ok {
		limit, err = strconv.Atoi(value[0])
		if err != nil || limit < 1 || limit > diagnosticsMaxItems {
			return 0, 0, "", fmt.Errorf("limit must be between 1 and %d", diagnosticsMaxItems)
		}
	}
	if cursor := q.Get("cursor"); cursor != "" {
		parts := strings.Split(cursor, ":")
		if len(parts) != 2 {
			return 0, 0, "", fmt.Errorf("invalid cursor")
		}
		start, err = strconv.Atoi(parts[1])
		if err != nil || start < 0 {
			return 0, 0, "", fmt.Errorf("invalid cursor offset")
		}
		if parts[0] != revision {
			return 0, 0, "", fmt.Errorf("cursor expired; restart from the first retained page")
		}
		if start > total {
			return 0, 0, "", fmt.Errorf("invalid cursor offset")
		}
	}
	end = min(total, start+limit)
	if end < total {
		next = fmt.Sprintf("%s:%d", revision, end)
	}
	return start, end, next, nil
}

func diagnosticsPageError(out *diagnosticsResponse, err error) int {
	out.Error = err.Error()
	if strings.HasPrefix(err.Error(), "cursor expired") {
		return http.StatusConflict
	}
	return http.StatusBadRequest
}
