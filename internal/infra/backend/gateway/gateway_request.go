// Package backend — gateway_request.go: request construction for the
// gateway transport dialects.
package gateway

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/justwasm/pigasus/geminicode"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// gatewayRequestBody is the OpenAI-compatible shape we POST.
type gatewayRequestBody struct {
	Model           string             `json:"model"`
	Messages        []gatewayMessage   `json:"messages"`
	Stream          bool               `json:"stream,omitempty"`
	MaxTokens       int                `json:"max_tokens,omitempty"`
	Temperature     float64            `json:"temperature,omitempty"`
	ReasoningEffort string             `json:"reasoning_effort,omitempty"`
	StreamOptions   *gatewayStreamOpts `json:"stream_options,omitempty"`
	Tools           []gatewayTool      `json:"tools,omitempty"`
}

type gatewayStreamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type gatewayTool struct {
	Type     string             `json:"type"` // always "function"
	Function gatewayToolFnShape `json:"function"`
}

type gatewayToolFnShape struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type gatewayMessage struct {
	Role string `json:"role"`
	// Content is the message's text — or, for a message that carries an
	// image, the content *array* the OpenAI dialect spells its parts
	// with. The key is the same either way; only the JSON type changes.
	Content    any               `json:"content"`
	ToolCalls  []gatewayToolCall `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
}

// gatewayContentPart is one part of a message's content array.
//
// 【一手】 the shape is the OpenAI Chat Completions one, and it is the
// shape PiG's own OpenAI dialect writes (ai/openai.go): a text part and
// an image part whose url is a `data:` URL carrying the base64 payload.
type gatewayContentPart struct {
	Type     string           `json:"type"`
	Text     string           `json:"text,omitempty"`
	ImageURL *gatewayImageURL `json:"image_url,omitempty"`
}

// gatewayImageURL is the image part's payload.
type gatewayImageURL struct {
	URL string `json:"url"`
}

type gatewayToolCall struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

// buildRequest renders the wire-neutral request with content-free diagnostics.
func (c *GatewayClient) buildRequest(req backend.StreamRequest, externalModel string) ([]byte, wirelog.PayloadStats, error) {
	protocol := c.cfg.protocol()
	if protocol == GatewayProtocolResponses {
		return c.buildResponsesRequestWithStats(req, externalModel)
	}
	var raw []byte
	var err error
	switch protocol {
	case GatewayProtocolAnthropic:
		raw, err = c.buildAnthropicRequest(req, externalModel)
	default:
		raw, err = c.buildOpenAIRequest(req, externalModel)
	}
	return raw, wirelog.PayloadStats{Protocol: protocol}, err
}

// buildOpenAIRequest renders the Chat Completions body.
func (c *GatewayClient) buildOpenAIRequest(req backend.StreamRequest, externalModel string) ([]byte, error) {
	reasoningEffort := strings.TrimSpace(c.cfg.ReasoningEffort)
	if strings.TrimSpace(req.ReasoningEffort) != "" {
		reasoningEffort = strings.TrimSpace(req.ReasoningEffort)
	}
	supportsThinking := c.cfg.SupportsThinking
	if req.SupportsThinking != nil {
		supportsThinking = req.SupportsThinking
	}
	if supportsThinking != nil && !*supportsThinking {
		reasoningEffort = ""
	}
	supportsToolCalls := c.cfg.SupportsToolCalls
	if req.SupportsToolCalls != nil {
		supportsToolCalls = req.SupportsToolCalls
	}
	var tools []gatewayTool
	if supportsToolCalls == nil || *supportsToolCalls {
		tools = formatOpenAITools(req)
	}
	body := gatewayRequestBody{
		Model:       externalModel,
		Messages:    formatOpenAIMessages(req),
		Stream:      true,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		// The reasoning level the model runs at — the tier of a model
		// that declares tiers. It rides the model the client was built
		// for, not the turn: the turn's own level is PiG's business.
		ReasoningEffort: reasoningEffort,
		StreamOptions: &gatewayStreamOpts{
			IncludeUsage: true,
		},
		Tools: tools,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("gateway: marshal: %w", err)
	}
	return raw, nil
}

func formatOpenAIMessages(req backend.StreamRequest) []gatewayMessage {
	msgs := make([]gatewayMessage, 0, len(req.Messages)+1)
	if sp := strings.TrimSpace(req.SystemPrompt); sp != "" {
		msgs = append(msgs, gatewayMessage{Role: "system", Content: sp})
	}
	for _, m := range req.Messages {
		am := gatewayMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID}
		if parts := formatOpenAIContentParts(m); parts != nil {
			am.Content = parts
		}
		for _, tc := range m.ToolCalls {
			am.ToolCalls = append(am.ToolCalls, gatewayToolCallFrom(tc))
		}
		msgs = append(msgs, am)
	}
	return msgs
}

// formatOpenAIContentParts renders the content array of a message that
// carries an image, and nil for every other message.
//
// The text comes first and the image after it; a message with no text
// carries the image alone, which is what PiG's own dialect does (it
// drops an empty text part so an image-only message stays valid).
func formatOpenAIContentParts(m backend.Message) []gatewayContentPart {
	if len(m.Images) == 0 {
		return nil
	}
	parts := make([]gatewayContentPart, 0, len(m.Images)+1)
	if m.Content != "" {
		parts = append(parts, gatewayContentPart{Type: "text", Text: m.Content})
	}
	for _, img := range m.Images {
		if len(img.Data) == 0 {
			continue
		}
		parts = append(parts, gatewayContentPart{
			Type: "image_url",
			ImageURL: &gatewayImageURL{URL: "data:" + img.MIMEType +
				";base64," + base64.StdEncoding.EncodeToString(img.Data)},
		})
	}
	if len(parts) == 0 {
		return nil
	}
	return parts
}

func formatOpenAITools(req backend.StreamRequest) []gatewayTool {
	var tools []gatewayTool
	for _, t := range req.Tools {
		if strings.TrimSpace(t.Name) == "" {
			continue
		}
		params := t.Parameters
		if len(strings.TrimSpace(string(params))) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		} else if norm := geminicode.NormalizeToolSchema(params, true); norm != nil {
			if b, err := json.Marshal(norm); err == nil {
				params = b
			}
		}
		tools = append(tools, gatewayTool{
			Type: "function",
			Function: gatewayToolFnShape{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  params,
			},
		})
	}
	return tools
}

// applyProtocolHeaders sets the credential and version headers the
// configured protocol expects.
func (c *GatewayClient) applyProtocolHeaders(req *http.Request) {
	c.applyProtocolHeadersWithKey(req, c.activeAPIKey())
}

func (c *GatewayClient) activeAPIKey() string {
	if c.keyPool != nil {
		if _, k := c.keyPool.CurrentKey(); k != "" {
			return k
		}
	}
	return c.apiKey
}

func (c *GatewayClient) applyProtocolHeadersWithKey(req *http.Request, key string) {
	if c.cfg.protocol() == GatewayProtocolAnthropic {
		if key != "" {
			req.Header.Set("x-api-key", key)
		}
		req.Header.Set("anthropic-version", "2023-06-01")
		return
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
}

// gatewayToolCallFrom converts a wire-neutral backend.ToolCall into the OpenAI shape.
func gatewayToolCallFrom(tc backend.ToolCall) gatewayToolCall {
	out := gatewayToolCall{ID: tc.ID, Type: "function"}
	out.Function.Name = tc.Name
	// A replayed call whose arguments arrived with a duplicated key (a
	// streamed call can) is answered by the provider with a 400 otherwise;
	// see geminicode.CanonicalArgs.
	out.Function.Arguments = string(geminicode.CanonicalArgs(tc.Arguments))
	return out
}
