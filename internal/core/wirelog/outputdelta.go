package wirelog

import "encoding/json"

// outputFrame contains only fields that can establish generated stream output.
type outputFrame struct {
	Type         string          `json:"type"`
	Delta        json.RawMessage `json:"delta"`
	Item         outputBlock     `json:"item"`
	ContentBlock outputBlock     `json:"content_block"`
	Choices      []struct {
		Delta chatOutputDelta `json:"delta"`
	} `json:"choices"`
	Candidates []outputCandidate `json:"candidates"`
	Response   struct {
		Candidates []outputCandidate `json:"candidates"`
	} `json:"response"`
}

// chatOutputDelta excludes role, identifiers, finish reasons and usage metadata.
type chatOutputDelta struct {
	Content          string         `json:"content"`
	Reasoning        string         `json:"reasoning"`
	ReasoningContent string         `json:"reasoning_content"`
	FunctionCall     outputFunction `json:"function_call"`
	ToolCalls        []struct {
		Function outputFunction `json:"function"`
	} `json:"tool_calls"`
}

// outputFunction describes the generated name or arguments of a tool call.
type outputFunction struct {
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Args      json.RawMessage `json:"args"`
}

// outputCandidate is the generated-content subset of Gemini and CloudCode.
type outputCandidate struct {
	Content struct {
		Parts []struct {
			Text         string         `json:"text"`
			FunctionCall outputFunction `json:"functionCall"`
		} `json:"parts"`
	} `json:"content"`
}

// outputBlock holds initial content blocks in Anthropic and Responses events.
type outputBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Input     json.RawMessage `json:"input"`
}

// hasGeneratedOutput decodes one complete frame, never a partial or retained body.
func hasGeneratedOutput(data []byte, event string) bool {
	var frame outputFrame
	if json.Unmarshal(data, &frame) != nil {
		return false
	}
	if frame.Type == "" && event != "message" {
		frame.Type = event
	}
	if frame.Type != "" {
		return frame.hasEventOutput()
	}
	for _, choice := range frame.Choices {
		if choice.Delta.hasOutput() {
			return true
		}
	}
	return candidatesHaveOutput(frame.Candidates) || candidatesHaveOutput(frame.Response.Candidates)
}

// hasOutput recognizes Chat text, reasoning and function-call deltas.
func (d chatOutputDelta) hasOutput() bool {
	if d.Content != "" || d.Reasoning != "" || d.ReasoningContent != "" || d.FunctionCall.hasOutput() {
		return true
	}
	for _, call := range d.ToolCalls {
		if call.Function.hasOutput() {
			return true
		}
	}
	return false
}

// hasOutput ignores empty argument placeholders but accepts generated call names.
func (f outputFunction) hasOutput() bool {
	return f.Name != "" || f.Arguments != "" || hasObjectFields(f.Args)
}

// hasObjectFields distinguishes actual structured arguments from null or {}.
func hasObjectFields(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	return len(raw) > 0 && json.Unmarshal(raw, &fields) == nil && len(fields) > 0
}

// candidatesHaveOutput includes thought text but not signatures or function results.
func candidatesHaveOutput(candidates []outputCandidate) bool {
	for _, candidate := range candidates {
		for _, part := range candidate.Content.Parts {
			if part.Text != "" || part.FunctionCall.hasOutput() {
				return true
			}
		}
	}
	return false
}

// hasEventOutput recognizes only explicit output events, not completion snapshots.
func (f outputFrame) hasEventOutput() bool {
	switch f.Type {
	case "response.output_text.delta", "response.text.delta",
		"response.reasoning_text.delta", "response.reasoning_summary_text.delta",
		"response.function_call_arguments.delta":
		var delta string
		return json.Unmarshal(f.Delta, &delta) == nil && delta != ""
	case "response.output_item.added":
		return f.Item.Type == "function_call" && (f.Item.Name != "" || f.Item.Arguments != "")
	case "content_block_start":
		return f.ContentBlock.hasOutput()
	case "content_block_delta":
		return hasAnthropicDelta(f.Delta)
	default:
		return false
	}
}

// hasOutput checks generated Anthropic block content, ignoring empty starts.
func (b outputBlock) hasOutput() bool {
	switch b.Type {
	case "text":
		return b.Text != ""
	case "thinking":
		return b.Thinking != ""
	case "tool_use":
		return b.Name != "" || hasObjectFields(b.Input)
	default:
		return false
	}
}

// hasAnthropicDelta ignores signature-only and unknown block deltas.
func hasAnthropicDelta(raw json.RawMessage) bool {
	var delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
	}
	if json.Unmarshal(raw, &delta) != nil {
		return false
	}
	switch delta.Type {
	case "text_delta":
		return delta.Text != ""
	case "thinking_delta":
		return delta.Thinking != ""
	case "input_json_delta":
		return delta.PartialJSON != ""
	default:
		return false
	}
}
