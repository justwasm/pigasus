package remotecontrol

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"weak"
)

// diagnosticsTrajectory never creates or rehydrates a conversation on a read.
// Historical conversations without a retained runtime projection are unavailable.
func (d *Dispatcher) diagnosticsTrajectory(id string) (lsSnapshot, bool) {
	if d == nil || d.trajectories == nil {
		return lsSnapshot{}, false
	}
	if trajectory := d.trajectories.Lookup(id); trajectory != nil {
		return trajectory.Snapshot(), true
	}
	return lsSnapshot{}, false
}

func diagnosticsTrajectoryRevision(s lsSnapshot) string {
	return diagnosticsRevision([]any{s.ConversationID, s.TrajectoryID, s.InitStateID, s.Version, s.UpdatedAt, s.Running, len(s.Steps)})
}

func (h *diagnosticsHTTP) conversations(q url.Values, out *diagnosticsResponse) int {
	itemsByID := make(map[string]map[string]any)
	// Only take lightweight metadata under execution locks; do not clone every
	// trajectory's step slice merely to populate a conversation selector.
	store := h.dispatcher.trajectories
	if store != nil {
		store.mu.Lock()
		trajectories := make([]*lsTrajectory, 0, len(store.trajs))
		for _, t := range store.trajs {
			trajectories = append(trajectories, t)
		}
		store.mu.Unlock()
		for _, t := range trajectories {
			if t == nil {
				continue
			}
			t.mu.Lock()
			id := t.conversationID
			if len(id) <= 256 {
				itemsByID[id] = map[string]any{"id": id, "title": diagnosticsText(id, 256), "trajectoryId": diagnosticsText(t.trajectoryID, 256), "running": t.running, "updatedAt": t.updatedAt, "version": t.version, "steps": len(t.steps)}
			}
			t.mu.Unlock()
		}
	}
	diagnosticsCaptures.RLock()
	for key, capture := range diagnosticsCaptures.values {
		if key.dispatcher != weak.Make(h.dispatcher) {
			continue
		}
		item := itemsByID[key.conversation]
		if item == nil {
			item = map[string]any{"id": key.conversation, "title": key.conversation}
			itemsByID[key.conversation] = item
		}
		item["model"], item["capturedAt"], item["promptRevision"] = capture.model, capture.capturedAt, capture.revision
	}
	diagnosticsCaptures.RUnlock()
	ids := make([]string, 0, len(itemsByID))
	for id := range itemsByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	items := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		items = append(items, itemsByID[id])
	}
	out.Revision = diagnosticsRevision([]any{"conversations", items})
	start, end, next, err := diagnosticsPage(q, out.Revision, len(items))
	if err != nil {
		return diagnosticsPageError(out, err)
	}
	out.NextCursor = next
	out.Data = map[string]any{"items": items[start:end], "total": len(items)}
	return http.StatusOK
}

func (h *diagnosticsHTTP) conversation(path, id string, q url.Values, out *diagnosticsResponse) int {
	capture, captured := h.dispatcher.diagnosticsPrompt(id)
	trajectory, hasTrajectory := h.dispatcher.diagnosticsTrajectory(id)
	execution, hasExecution := h.dispatcher.diagnosticsExecution(id)
	if !captured && !hasTrajectory && !hasExecution {
		out.Availability = diagnosticsUnavailable("No retained execution evidence exists for this conversation; it may be unknown, historical, or evicted.")
		out.Error = "conversation evidence not found"
		return http.StatusNotFound
	}
	switch path {
	case "prompt":
		if !captured {
			out.Availability = diagnosticsUnavailable("The host did not capture a prompt projection for this conversation, or the projection was evicted.")
			return http.StatusOK
		}
		out.Revision = capture.revision
		out.Data = map[string]any{"projection": "most recent captured host projection; not necessarily the final HTTP request", "capturedAt": capture.capturedAt, "model": capture.model, "sections": capture.sections, "tools": capture.tools, "history": capture.history, "truncated": capture.truncated}
	case "trajectory":
		if !hasTrajectory {
			out.Availability = diagnosticsUnavailable("No runtime trajectory is retained for this conversation.")
			return http.StatusOK
		}
		out.Revision = diagnosticsTrajectoryRevision(trajectory)
		start, end, next, err := diagnosticsPage(q, out.Revision, len(trajectory.Steps))
		if err != nil {
			return diagnosticsPageError(out, err)
		}
		items := make([]map[string]any, 0, end-start)
		for index := start; index < end; index++ {
			step := trajectory.Steps[index]
			items = append(items, map[string]any{"id": index, "index": index, "type": diagnosticsScalar(step["type"]), "status": diagnosticsScalar(step["status"]), "bodyId": fmt.Sprintf("t-%s-%d", out.Revision, index)})
		}
		out.NextCursor = next
		out.Data = map[string]any{"items": items, "trajectoryId": diagnosticsText(trajectory.TrajectoryID, 256), "total": len(trajectory.Steps), "running": trajectory.Running}
	case "snapshot":
		missing := func(reason string) map[string]any {
			return map[string]any{"value": nil, "availability": diagnosticsUnavailable(reason)}
		}
		summary := map[string]any{"conversationId": id, "model": nil, "running": nil, "trajectoryId": nil, "turn": missing("No execution turn accounting has been captured."), "lastError": missing("No conversation-scoped last-error snapshot has been captured."), "requestHealth": missing("Requests are process scoped; conversation attribution is unavailable.")}
		context := map[string]any{"activeTokens": nil, "contextWindow": nil, "occupancy": nil, "providerUsage": missing("No conversation-attributed provider usage has been captured."), "cumulativeUsage": missing("No conversation-attributed cumulative usage has been captured."), "compactionEvents": missing("No context compaction accounting has been captured.")}
		if hasExecution {
			summary["turn"] = diagnosticsTurnFacts(execution)
			summary["lastError"] = diagnosticsLastErrorFacts(execution)
			context["providerUsage"] = diagnosticsProviderUsageFacts(execution)
			context["cumulativeUsage"] = diagnosticsCumulativeUsageFacts(execution)
			context["compactionEvents"] = diagnosticsCompactionFacts(execution)
		}
		if captured {
			summary["model"], summary["capturedAt"] = capture.model, capture.capturedAt
			summary["prompt"] = map[string]any{"sections": len(capture.sections), "tools": len(capture.tools), "history": len(capture.history), "revision": capture.revision, "truncated": capture.truncated}
			context["capturedAt"] = capture.capturedAt
			if capture.activeTokens != nil {
				context["activeTokens"] = map[string]any{"value": *capture.activeTokens, "kind": "estimated", "source": "captured host projection"}
			}
			if capture.contextWindow != nil {
				context["contextWindow"] = map[string]any{"value": *capture.contextWindow, "kind": "configured", "source": "effective host checkpoint policy budget; may include catalog or fallback defaults"}
			}
			if capture.activeTokens != nil && capture.contextWindow != nil {
				context["occupancy"] = map[string]any{"value": float64(*capture.activeTokens) / float64(*capture.contextWindow), "kind": "derived", "unit": "ratio"}
			}
		}
		if context["activeTokens"] == nil {
			context["activeTokens"] = missing("Active context token accounting was not captured; process wire usage is not conversation occupancy.")
		}
		if context["contextWindow"] == nil {
			context["contextWindow"] = missing("The conversation's configured context window was not captured.")
		}
		if hasTrajectory {
			summary["running"], summary["trajectoryId"], summary["steps"], summary["updatedAt"] = trajectory.Running, diagnosticsText(trajectory.TrajectoryID, 256), len(trajectory.Steps), trajectory.UpdatedAt
			summary["pendingMessages"] = len(trajectory.Pending)
			summary["backgroundTasks"] = len(trajectory.BackgroundTasks)
		}
		out.Data = map[string]any{"summary": summary, "context": context}
		// Background task counts can change independently of trajectory steps.
		// Revision the entire lightweight result, not only the trajectory version.
		out.Revision = diagnosticsRevision(out.Data)
	}
	return http.StatusOK
}

func diagnosticsScalar(value any) any {
	switch v := value.(type) {
	case string:
		return diagnosticsText(v, 256)
	case int, int32, int64, float64, bool, json.Number:
		return v
	default:
		return nil
	}
}

func (h *diagnosticsHTTP) body(q url.Values, out *diagnosticsResponse) int {
	conversation, id := q.Get("conversation"), q.Get("id")
	if strings.HasPrefix(id, "l-") {
		if q.Get("scope") != "" && q.Get("scope") != "process" {
			out.Error = "log evidence is process scoped"
			return http.StatusBadRequest
		}
		return h.logBody(id, out)
	}
	if conversation == "" || id == "" || q.Get("scope") != "" && q.Get("scope") != "conversation" {
		out.Error = "a conversation ID and resource ID are required"
		return http.StatusBadRequest
	}
	out.Scope, out.Conversation = "conversation", conversation
	if capture, ok := h.dispatcher.diagnosticsPrompt(conversation); ok {
		if body, ok := capture.bodies[id]; ok {
			out.Revision, out.Data = capture.revision, body
			return http.StatusOK
		}
	}
	// Request-history bodies: the call list ships digests only, so the text is
	// fetched here on demand. IDs are w-<call>-<part>.
	if strings.HasPrefix(id, "w-") {
		if text, truncated, ok := h.dispatcher.diagnosticsWireBody(conversation, id); ok {
			out.Revision = diagnosticsText(id, 64)
			out.Data = map[string]any{"id": id, "text": text, "retainedBytes": len(text), "truncated": truncated, "contentType": "text/plain"}
			return http.StatusOK
		}
	}
	if strings.HasPrefix(id, "t-") {
		parts := strings.Split(id, "-")
		if len(parts) == 3 {
			index, err := strconv.Atoi(parts[2])
			if trajectory, ok := h.dispatcher.diagnosticsTrajectory(conversation); err == nil && ok && index >= 0 && index < len(trajectory.Steps) && parts[1] == diagnosticsTrajectoryRevision(trajectory) {
				text, truncated, err := diagnosticsStepText(trajectory.Steps[index])
				if err != nil {
					out.Error = "retained trajectory step cannot be encoded"
					return http.StatusInternalServerError
				}
				out.Revision = parts[1]
				out.Data = map[string]any{"id": id, "text": text, "retainedBytes": len(text), "truncated": truncated, "contentType": "application/json"}
				return http.StatusOK
			}
		}
	}
	out.Error = "resource not found; it may have changed or been evicted; refresh its evidence list"
	return http.StatusNotFound
}

// diagnosticsStepText projects arbitrarily large string leaves before JSON
// encoding. The original step is immutable; no execution-owned maps are edited.
// Node and byte budgets keep a single requested step bounded even when a tool
// result or user file is much larger than the diagnostics body limit.
func diagnosticsStepText(step map[string]any) (string, bool, error) {
	budget, nodes := diagnosticsMaxText/8, 1024
	truncated := false
	var project func(any, int) any
	project = func(value any, depth int) any {
		if nodes <= 0 || budget <= 0 || depth > 16 {
			truncated = true
			return nil
		}
		nodes--
		switch value := value.(type) {
		case string:
			kept := diagnosticsText(value, budget)
			budget -= len(kept)
			truncated = truncated || len(kept) < len(value)
			return kept
		case map[string]any:
			result := make(map[string]any)
			// Sort bounded keys for reproducible truncation. Execution steps use
			// a fixed, small set of proto keys, but reject pathological maps too.
			if len(value) > diagnosticsMaxItems {
				truncated = true
				return "[object exceeds diagnostics key limit]"
			}
			keys := make([]string, 0, len(value))
			for key := range value {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if nodes <= 0 || budget <= 0 {
					truncated = true
					break
				}
				name := diagnosticsText(key, min(budget, 256))
				budget -= len(name)
				truncated = truncated || name != key
				result[name] = project(value[key], depth+1)
			}
			return result
		case []any:
			result := make([]any, 0, min(len(value), diagnosticsMaxItems))
			for i, item := range value {
				if i >= diagnosticsMaxItems || nodes <= 0 || budget <= 0 {
					truncated = true
					break
				}
				result = append(result, project(item, depth+1))
			}
			return result
		case nil, bool, int, int32, int64, uint, uint32, uint64, float32, float64, json.Number:
			return value
		default:
			truncated = true
			return "[unsupported retained value]"
		}
	}
	b, err := json.Marshal(project(step, 0))
	text := diagnosticsText(string(b), diagnosticsMaxText)
	return text, truncated || len(text) < len(b), err
}
