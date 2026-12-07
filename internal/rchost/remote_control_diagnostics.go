package rchost

import (
	"context"
	"encoding/json"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/features/checkpoint"
	"github.com/justwasm/pigasus/internal/features/wirecapture"
	"github.com/justwasm/pigasus/internal/remotecontrol"
)

// observingProvider observes the actual post-compaction provider projection.
// It delegates unchanged requests and does not turn a diagnostic failure into a turn failure.
type observingProvider struct {
	actor.Provider
	conversationID string
	contextWindow  func() int
	observe        func(string, actor.GenerateRequest, int)
}

// Generate captures immediately before forwarding the request to its provider.
func (p *observingProvider) Generate(ctx context.Context, req actor.GenerateRequest) (actor.ResponseStream, error) {
	func() {
		defer func() { _ = recover() }()
		window := 0
		if p.contextWindow != nil {
			window = p.contextWindow()
		}
		p.observe(p.conversationID, req, window)
	}()
	return p.Provider.Generate(ctx, req)
}

// promptDiagnosticsCapture preserves structured messages without dropping tool calls or images.
func promptDiagnosticsCapture(id string, req actor.GenerateRequest, contextWindow int) remotecontrol.DiagnosticsPromptCapture {
	c := remotecontrol.DiagnosticsPromptCapture{ConversationID: id, Model: req.Model, CapturedAt: time.Now().UTC(), Sections: []remotecontrol.DiagnosticsPromptSection{{Name: "System prompt", Text: req.SystemPrompt}}}
	if contextWindow > 0 {
		v := int64(contextWindow)
		c.ContextWindow = &v
	}
	if tokens, complete := checkpoint.EstimateProjectionTokens(req); complete {
		v := int64(tokens)
		c.ActiveTokens = &v
	}
	for _, tool := range req.Tools {
		schema, err := json.Marshal(tool.Parameters)
		if err != nil {
			schema = []byte(`{"unavailable":"tool schema could not be encoded"}`)
		}
		c.Tools = append(c.Tools, remotecontrol.DiagnosticsPromptTool{Name: tool.Name, Description: tool.Description, Schema: string(schema)})
	}
	for _, msg := range req.Messages {
		body, err := json.Marshal(msg)
		if err != nil {
			continue
		}
		c.History = append(c.History, remotecontrol.DiagnosticsPromptMessage{Role: string(msg.Role), Text: string(body)})
	}
	return c
}

// promptDiagnosticsWire uses the same structured encoding as TUI captures.
// It remains a host projection, not a provider-specific HTTP envelope.
func promptDiagnosticsWire(_ string, req actor.GenerateRequest) (model string, system string, tools []string, messages [][2]string) {
	in := wirecapture.Input(wirecapture.BackendRequest(req))
	return in.Model, in.System, in.Tools, in.Messages
}
