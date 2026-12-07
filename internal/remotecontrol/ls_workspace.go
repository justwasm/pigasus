package remotecontrol

import (
	"encoding/json"

	"github.com/justwasm/pigasus/internal/remotecontrol/files"
)

// lsWorkspaceSnapshot supplies the workspace required by the reference Review subscriber.
func (d *Dispatcher) lsWorkspaceSnapshot(snap lsSnapshot) lsSnapshot {
	metadata := snap.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	if workspace := d.effectiveWorkspace(); workspace != "" {
		if _, exists := metadata["workspaceUris"]; !exists {
			metadata["workspaceUris"] = []string{files.NormalizedURI(workspace)}
		}
	}
	if !snap.CreatedAt.IsZero() {
		if _, exists := metadata["createdAt"]; !exists {
			metadata["createdAt"] = lsTimestampJSON(snap.CreatedAt)
		}
	}
	snap.Metadata = metadata
	return snap
}

// lsSummaryWorkspace adds missing workspace metadata to a loaded conversation's summary.
func (d *Dispatcher) lsSummaryWorkspace(raw json.RawMessage) json.RawMessage {
	var summary map[string]any
	if json.Unmarshal(raw, &summary) != nil || summary == nil {
		return raw
	}
	metadata, _ := summary["trajectoryMetadata"].(map[string]any)
	if _, exists := metadata["workspaceUris"]; exists || summary["workspaces"] != nil {
		return raw
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	for key, value := range d.lsWorkspaceSnapshot(lsSnapshot{}).Metadata {
		metadata[key] = value
	}
	summary["trajectoryMetadata"] = metadata
	enriched, err := json.Marshal(summary)
	if err != nil {
		return raw
	}
	return enriched
}
