// Package wirecapture records provider-neutral requests at the backend boundary.
package wirecapture

import (
	"context"
	"encoding/json"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirehistory"
)

// BackendRequest adapts an actor projection into the request sent to a backend.
func BackendRequest(req actor.GenerateRequest) backend.StreamRequest {
	out := backend.StreamRequest{
		Model: req.Model, SystemPrompt: req.SystemPrompt, MaxTokens: req.MaxTokens,
		Messages: make([]backend.Message, 0, len(req.Messages)),
		Tools:    make([]backend.ToolDecl, 0, len(req.Tools)),
	}
	if req.Temperature != nil {
		out.Temperature = float64(*req.Temperature)
	}
	for _, msg := range req.Messages {
		m := backend.Message{
			Role: string(msg.Role), Content: msg.Content,
			Name: msg.ToolName, ToolCallID: msg.ToolCallID,
		}
		for _, img := range msg.Images {
			m.Images = append(m.Images, backend.ImagePart{MIMEType: img.MIMEType, Data: append([]byte(nil), img.Data...)})
		}
		for _, call := range msg.ToolCalls {
			m.ToolCalls = append(m.ToolCalls, backend.ToolCall{ID: call.ID, Name: call.Name, Arguments: json.RawMessage(call.Input)})
		}
		out.Messages = append(out.Messages, m)
	}
	for _, tool := range req.Tools {
		var params json.RawMessage
		if tool.Parameters != nil {
			params, _ = json.Marshal(tool.Parameters)
		}
		out.Tools = append(out.Tools, backend.ToolDecl{Name: tool.Name, Description: tool.Description, Parameters: params})
	}
	return out
}

// Input preserves request order and the complete structured message payload.
func Input(req backend.StreamRequest) wirehistory.Input {
	out := wirehistory.Input{RequestType: req.RequestType, Model: req.Model, System: req.SystemPrompt}
	for _, tool := range req.Tools {
		out.Tools = append(out.Tools, tool.Name+"\x00"+tool.Description+"\x00"+encode(tool.Parameters))
	}
	for _, msg := range req.Messages {
		msg.Content = msg.WireText()
		body := struct {
			backend.Message
			Result         map[string]any          `json:"result,omitempty"`
			ThinkingBlocks []backend.ThinkingBlock `json:"thinking_blocks,omitempty"`
			IsError        bool                    `json:"is_error,omitempty"`
		}{msg, msg.Result, msg.ThinkingBlocks, msg.IsError}
		out.Messages = append(out.Messages, [2]string{msg.Role, encode(body)})
	}
	return out
}

// encode retains an explicit diagnostic when a backend accepts an unencodable field.
func encode(value any) string {
	body, err := json.Marshal(value)
	if err != nil {
		return `{"unavailable":"request field could not be encoded"}`
	}
	return string(body)
}

type recordingClient struct {
	backend.Client
	conversationID string
}

// Unwrap exposes the original transport to backend capability checks.
func (c *recordingClient) Unwrap() backend.Client { return c.Client }

// Wrap binds backend requests to an immutable conversation ID before forwarding.
// A missing ID disables recording rather than attributing traffic to another tab.
func Wrap(client backend.Client, conversationID string) backend.Client {
	if client == nil {
		return nil
	}
	if recorded, ok := client.(*recordingClient); ok {
		if recorded.conversationID == conversationID {
			return client
		}
		client = recorded.Client
	}
	if conversationID == "" {
		return client
	}
	return &recordingClient{Client: client, conversationID: conversationID}
}

// WrapFactory binds alternate-model transports to the same conversation.
func WrapFactory(factory func(string) backend.Client, conversationID string) func(string) backend.Client {
	if factory == nil || conversationID == "" {
		return factory
	}
	return func(model string) backend.Client { return Wrap(factory(model), conversationID) }
}

// Stream records the final request, including calls that fail to open a stream.
func (c *recordingClient) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	wirehistory.Shared().Record(c.conversationID, Input(req))
	return c.Client.Stream(ctx, req)
}
