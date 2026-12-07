package remotecontrol

import (
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"weak"
)

const (
	diagnosticsMaxCaptures     = 32
	diagnosticsMaxText         = 128 << 10
	diagnosticsMaxCaptureBytes = 1 << 20
	diagnosticsMaxItems        = 256
)

// DiagnosticsPromptSection is a section from the actual host prompt projection.
type DiagnosticsPromptSection struct {
	Name string
	Text string
}

// DiagnosticsPromptTool is a tool declaration from the actual host projection.
type DiagnosticsPromptTool struct {
	Name        string
	Description string
	Schema      string
}

// DiagnosticsPromptMessage is an injected history message.
type DiagnosticsPromptMessage struct {
	Role string
	Text string
}

// DiagnosticsPromptCapture records host facts; nil accounting is unavailable.
type DiagnosticsPromptCapture struct {
	ConversationID string
	Model          string
	CapturedAt     time.Time
	Sections       []DiagnosticsPromptSection
	Tools          []DiagnosticsPromptTool
	History        []DiagnosticsPromptMessage
	ActiveTokens   *int64
	ContextWindow  *int64
}

type diagnosticsBody struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"`
}
type diagnosticsCapture struct {
	revision      string
	capturedAt    time.Time
	model         string
	sections      []map[string]any
	tools         []map[string]any
	history       []map[string]any
	activeTokens  *int64
	contextWindow *int64
	bodies        map[string]diagnosticsBody
	truncated     bool
}
type diagnosticsCaptureKey struct {
	dispatcher   weak.Pointer[Dispatcher]
	conversation string
}

var diagnosticsCaptures = struct {
	sync.RWMutex
	sequence uint64
	values   map[diagnosticsCaptureKey]diagnosticsCapture
	order    []diagnosticsCaptureKey
}{values: make(map[diagnosticsCaptureKey]diagnosticsCapture)}

// diagnosticsText retains an owned, bounded UTF-8 string. Cloning is essential:
// retaining a short slice must not pin a multi-megabyte tool result in memory.
func diagnosticsText(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(s) > limit {
		s = s[:limit]
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	return strings.Clone(s)
}

// CaptureDiagnosticsPrompt retains a bounded immutable copy of an execution projection.
func (d *Dispatcher) CaptureDiagnosticsPrompt(c DiagnosticsPromptCapture) {
	if d == nil || c.ConversationID == "" || len(c.ConversationID) > 256 {
		return
	}
	if c.CapturedAt.IsZero() {
		c.CapturedAt = time.Now().UTC()
	}
	diagnosticsCaptures.Lock()
	diagnosticsCaptures.sequence++
	revision := fmt.Sprint(diagnosticsCaptures.sequence)
	diagnosticsCaptures.Unlock()
	snap := diagnosticsCapture{revision: revision, capturedAt: c.CapturedAt, model: diagnosticsText(c.Model, 256), bodies: make(map[string]diagnosticsBody), sections: []map[string]any{}, tools: []map[string]any{}, history: []map[string]any{}}
	if c.ActiveTokens != nil && *c.ActiveTokens >= 0 {
		v := *c.ActiveTokens
		snap.activeTokens = &v
	}
	if c.ContextWindow != nil && *c.ContextWindow > 0 {
		v := *c.ContextWindow
		snap.contextWindow = &v
	}
	budget := diagnosticsMaxCaptureBytes
	add := func(text string) map[string]any {
		kept := diagnosticsText(text, min(diagnosticsMaxText, budget))
		budget -= len(kept)
		id := fmt.Sprintf("p-%s-%d", snap.revision, len(snap.bodies))
		truncated := len(kept) < len(text)
		snap.bodies[id] = diagnosticsBody{ID: id, Text: kept, Bytes: len(text), Truncated: truncated}
		snap.truncated = snap.truncated || truncated
		return map[string]any{"bodyId": id, "bytes": len(text), "truncated": truncated}
	}
	for i, s := range c.Sections {
		if i >= diagnosticsMaxItems {
			snap.truncated = true
			break
		}
		ref := add(s.Text)
		ref["name"] = diagnosticsText(s.Name, 256)
		snap.sections = append(snap.sections, ref)
	}
	for i, t := range c.Tools {
		if i >= diagnosticsMaxItems {
			snap.truncated = true
			break
		}
		ref := add(t.Schema)
		ref["name"] = diagnosticsText(t.Name, 256)
		ref["description"] = diagnosticsText(t.Description, 512)
		snap.tools = append(snap.tools, ref)
	}
	for i, m := range c.History {
		if i >= diagnosticsMaxItems {
			snap.truncated = true
			break
		}
		ref := add(m.Text)
		ref["role"] = diagnosticsText(m.Role, 64)
		snap.history = append(snap.history, ref)
	}
	key := diagnosticsCaptureKey{weak.Make(d), strings.Clone(c.ConversationID)}
	diagnosticsCaptures.Lock()
	defer diagnosticsCaptures.Unlock()
	diagnosticsStore(diagnosticsCaptures.values, &diagnosticsCaptures.order, key, diagnosticsMaxCaptures, snap)
}

// diagnosticsPrompt returns the immutable retained projection for this dispatcher.
func (d *Dispatcher) diagnosticsPrompt(id string) (diagnosticsCapture, bool) {
	diagnosticsCaptures.RLock()
	defer diagnosticsCaptures.RUnlock()
	v, ok := diagnosticsCaptures.values[diagnosticsCaptureKey{weak.Make(d), id}]
	return v, ok
}
