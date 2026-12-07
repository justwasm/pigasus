package remotecontrol

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/internal/remotecontrol/rpc"
)

// handleLSUpdateConversationAnnotations persists the sidebar's archive and restore operations.
func (d *Dispatcher) handleLSUpdateConversationAnnotations(params json.RawMessage) (any, *rpc.ErrorBody, bool) {
	var req struct {
		CascadeID        string          `json:"cascadeId"`
		CascadeIDs       []string        `json:"cascadeIds"`
		Annotations      json.RawMessage `json:"annotations"`
		MergeAnnotations bool            `json:"mergeAnnotations"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpc.ErrorBody{Code: -32602, Message: "Invalid params", Data: err.Error()}, true
	}
	ids := req.CascadeIDs
	if id := strings.TrimSpace(req.CascadeID); id != "" {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, &rpc.ErrorBody{Code: -32602, Message: "Invalid params", Data: "cascadeId or cascadeIds is required"}, true
	}
	seen := map[string]bool{}
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\\`) {
			return nil, &rpc.ErrorBody{Code: -32602, Message: "Invalid params", Data: "invalid cascade id"}, true
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if err := convstore.UpdateConversationAnnotations(unique, req.Annotations, req.MergeAnnotations); err != nil {
		return nil, &rpc.ErrorBody{Code: -32603, Message: "Failed to update conversation annotations", Data: err.Error()}, true
	}
	return map[string]any{}, nil, true
}

// lsSummaryWithAnnotations overlays the durable annotations on every summary source.
func lsSummaryWithAnnotations(id string, raw json.RawMessage) json.RawMessage {
	annotations, err := convstore.ReadConversationAnnotations(id)
	if err != nil {
		log.Printf("remotecontrol: read annotations %s: %v", id, err)
		return raw
	}
	if len(annotations) == 0 {
		return raw
	}
	var summary map[string]json.RawMessage
	if err := json.Unmarshal(raw, &summary); err != nil || summary == nil {
		return raw
	}
	summary["annotations"] = annotations
	out, err := json.Marshal(summary)
	if err != nil {
		return raw
	}
	return out
}
