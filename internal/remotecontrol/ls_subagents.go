package remotecontrol

import (
	"context"
	"encoding/json"
	"time"
)

// SubagentSession is a snapshot of a real child session owned by the runtime.
// Steps use the same gemini_coder.Step JSON contract as the parent transcript.
type SubagentSession struct {
	ConversationID string
	ParentID       string
	RootID         string
	TypeName       string
	Role           string
	Model          string
	WorkspaceURI   string
	State          string
	StartedAt      time.Time
	UpdatedAt      time.Time
	Steps          []map[string]any
	StepCount      int
}

// SubagentRuntime connects the reference web view to the native child registry.
// List includes retained idle/stopped children; Stop preserves their transcripts.
type SubagentRuntime interface {
	SubagentSessions() []SubagentSession
	StopSubagent(conversationID string) bool
}

// SubagentSummaryRuntime lists child metadata without loading full transcripts.
// Hosts may implement it to keep sidebar subscriptions independent of history size.
type SubagentSummaryRuntime interface {
	SubagentSummaries() []SubagentSession
}

// subagentSummaries uses metadata-only enumeration when the host supports it.
func (d *Dispatcher) subagentSummaries() []SubagentSession {
	if d == nil || d.cfg.Subagents == nil {
		return nil
	}
	if runtime, ok := d.cfg.Subagents.(SubagentSummaryRuntime); ok {
		return runtime.SubagentSummaries()
	}
	return d.subagentSessions()
}

func (d *Dispatcher) subagentSessions() []SubagentSession {
	if d == nil || d.cfg.Subagents == nil {
		return nil
	}
	return d.cfg.Subagents.SubagentSessions()
}

func (d *Dispatcher) subagentSnapshot(id string) (lsSnapshot, bool) {
	for _, child := range d.subagentSessions() {
		if child.ConversationID != id {
			continue
		}
		snap := subagentSessionSnapshot(child)
		return snap, true
	}
	return lsSnapshot{}, false
}

func subagentSessionSnapshot(child SubagentSession) lsSnapshot {
	id := child.ConversationID
	metadata := map[string]any{"parentConversationId": child.ParentID, "rootConversationId": child.RootID, "subagentSpec": map[string]any{"typeName": child.TypeName, "role": child.Role}}
	if child.WorkspaceURI != "" {
		metadata["workspaceUris"] = []string{child.WorkspaceURI}
	}
	snap := lsSnapshot{ConversationID: id, TrajectoryID: lsTrajectoryID(id), Running: child.State == "running", CreatedAt: child.StartedAt, UpdatedAt: child.UpdatedAt, Metadata: metadata}
	for i, step := range child.Steps {
		copy := lsCopyStep(step)
		// Stamp a fresh info map: the runtime may share a snapshot between
		// simultaneous readers, and renderer indices belong to this projection.
		meta, _ := copy["metadata"].(map[string]any)
		if meta != nil {
			delete(meta, "sourceTrajectoryStepInfo")
		}
		lsStampStepInfo(copy, id, snap.TrajectoryID, i)
		snap.Steps = append(snap.Steps, copy)
	}
	if len(snap.Steps) > 0 {
		snap.LastStepType, _ = snap.Steps[len(snap.Steps)-1]["type"].(int)
	}
	return snap
}

func (d *Dispatcher) subagentSummaryUpdates() map[string]json.RawMessage {
	updates := lsSummaryUpdates()
	if updates == nil {
		updates = map[string]json.RawMessage{}
	}
	children := d.subagentSummaries()
	parentBusy := make(map[string]bool, len(children))

	for id, raw := range updates {
		if d.trajectories.Lookup(id) != nil {
			updates[id] = d.lsSummaryWorkspace(raw)
		}
	}
	for _, child := range children {
		parentBusy[child.ParentID] = parentBusy[child.ParentID] || child.State == "running"
		snap := subagentSessionSnapshot(child)
		summary := lsCascadeSummary(snap)
		if child.StepCount > 0 {
			summary["stepCount"] = child.StepCount
		}
		if child.Role != "" {
			summary["summary"] = child.Role
		}
		if child.WorkspaceURI != "" {
			summary["workspaces"] = []any{map[string]any{"workspaceFolderAbsoluteUri": child.WorkspaceURI}}
		}
		summary["notFullyIdle"] = snap.Running
		summary["trajectoryMetadata"] = snap.Metadata
		raw, err := json.Marshal(summary)
		if err == nil {
			updates[child.ConversationID] = raw
		}
	}
	for parentID, busy := range parentBusy {
		var parent map[string]any
		_ = json.Unmarshal(updates[parentID], &parent)
		if parent == nil {
			// A sidebar listing must not reenter child discovery or hydrate a
			// missing parent's full transcript for every retained child.
			if trajectory := d.trajectories.Lookup(parentID); trajectory != nil {
				parent = lsCascadeSummary(d.lsWorkspaceSnapshot(trajectory.Snapshot()))
			}
		}
		if parent != nil {
			parent["hasRunningSubagents"] = busy
			raw, err := json.Marshal(parent)
			if err == nil {
				updates[parentID] = raw
			}
		}
	}
	return updates
}

func (d *Dispatcher) streamSubagentState(ctx context.Context, id string, emit func(json.RawMessage) error) (bool, error) {
	snap, ok := d.subagentSnapshot(id)
	if !ok {
		return false, nil
	}
	var prev string
	for {
		raw, err := marshalLSMessage("exa.jetski_cortex_pb.StreamAgentStateUpdatesResponse", lsAgentStateFrame(snap))
		if err != nil {
			return true, err
		}
		if string(raw) != prev {
			if err := emit(raw); err != nil {
				return true, err
			}
			prev = string(raw)
		}
		if !lsSleep(ctx, 200*time.Millisecond) {
			return true, nil
		}
		next, exists := d.subagentSnapshot(id)
		if !exists {
			return true, nil
		}
		snap = next
	}
}

// stopSubagentTree walks real parent links, stopping descendants before parents.
func (d *Dispatcher) stopSubagentTree(id string, includeSelf bool) []string {
	children := d.subagentSessions()
	seen := map[string]bool{}
	stopped := []string{}
	var visit func(string, bool)
	visit = func(parent string, stop bool) {
		if seen[parent] {
			return
		}
		seen[parent] = true
		for _, child := range children {
			if child.ParentID == parent {
				visit(child.ConversationID, true)
			}
		}
		if stop && d.cfg.Subagents != nil && d.cfg.Subagents.StopSubagent(parent) {
			stopped = append(stopped, parent)
		}
	}
	visit(id, includeSelf)
	return stopped
}

func lsSnapshotMetadata(snap lsSnapshot) map[string]any {
	if snap.Metadata != nil {
		return snap.Metadata
	}
	return map[string]any{}
}
