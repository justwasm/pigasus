package wirelog

import "testing"

// TestGeneratedOutputFrames pins supported text, reasoning and tool-call signals.
func TestGeneratedOutputFrames(t *testing.T) {
	tests := []struct {
		name  string
		frame string
		event string
	}{
		{"chat text", `{"choices":[{"delta":{"content":"hello"}}]}`, ""},
		{"chat whitespace", `{"choices":[{"delta":{"content":" "}}]}`, ""},
		{"chat reasoning content", `{"choices":[{"delta":{"reasoning_content":"thinking"}}]}`, ""},
		{"chat reasoning", `{"choices":[{"delta":{"reasoning":"thinking"}}]}`, ""},
		{"chat tool name", `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"search"}}]}}]}`, ""},
		{"chat tool arguments", `{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{"}}]}}]}`, ""},
		{"chat legacy function", `{"choices":[{"delta":{"function_call":{"arguments":"{}"}}}]}`, ""},
		{"chat later choice", `{"choices":[{"delta":{"role":"assistant"}},{"delta":{"content":"hi"}}]}`, ""},
		{"responses text", `{"type":"response.output_text.delta","delta":"hi"}`, ""},
		{"responses text alias", `{"type":"response.text.delta","delta":"hi"}`, ""},
		{"responses reasoning", `{"type":"response.reasoning_text.delta","delta":"thinking"}`, ""},
		{"responses reasoning summary", `{"type":"response.reasoning_summary_text.delta","delta":"thinking"}`, ""},
		{"responses tool name", `{"type":"response.output_item.added","item":{"type":"function_call","name":"search"}}`, ""},
		{"responses tool arguments", `{"type":"response.function_call_arguments.delta","delta":"{"}`, ""},
		{"responses SSE event type", `{"delta":"hi"}`, "response.output_text.delta"},
		{"anthropic text", `{"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}`, ""},
		{"anthropic thinking", `{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"thinking"}}`, ""},
		{"anthropic arguments", `{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{"}}`, ""},
		{"anthropic tool name", `{"type":"content_block_start","content_block":{"type":"tool_use","name":"search","input":{}}}`, ""},
		{"anthropic initial arguments", `{"type":"content_block_start","content_block":{"type":"tool_use","input":{"query":"hi"}}}`, ""},
		{"anthropic initial text", `{"type":"content_block_start","content_block":{"type":"text","text":"hi"}}`, ""},
		{"anthropic initial thinking", `{"type":"content_block_start","content_block":{"type":"thinking","thinking":"hmm"}}`, ""},
		{"gemini text", `{"candidates":[{"content":{"parts":[{"text":"hi"}]}}]}`, ""},
		{"gemini thought", `{"candidates":[{"content":{"parts":[{"thought":true,"text":"hmm"}]}}]}`, ""},
		{"gemini tool name", `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"search","args":{}}}]}}]}`, ""},
		{"gemini tool args", `{"candidates":[{"content":{"parts":[{"functionCall":{"args":{"query":"hi"}}}]}}]}`, ""},
		{"cloudcode wrapped thought", `{"response":{"candidates":[{"content":{"parts":[{"thought":true,"text":"hmm"}]}}]},"traceId":"t"}`, ""},
		{"cloudcode wrapped tool", `{"response":{"candidates":[{"content":{"parts":[{"functionCall":{"name":"search"}}]}}]}}`, ""},
		{"default message event", `{"choices":[{"delta":{"content":"hi"}}]}`, "message"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !hasGeneratedOutput([]byte(tt.frame), tt.event) {
				t.Fatalf("did not recognize output: %s", tt.frame)
			}
		})
	}
}

// TestNonOutputFramesStayUnknown rejects metadata, malformed and unsupported payloads.
func TestNonOutputFramesStayUnknown(t *testing.T) {
	tests := []struct {
		name  string
		frame string
		event string
	}{
		{"empty", "", ""},
		{"done", "[DONE]", ""},
		{"null", "null", ""},
		{"malformed", `{"choices":[{"delta":{"content":"hi"}}]`, ""},
		{"trailing garbage", `{"choices":[{"delta":{"content":"hi"}}]} garbage`, ""},
		{"wrong content type", `{"choices":[{"delta":{"content":{"text":"hi"}}}]}`, ""},
		{"chat role", `{"choices":[{"delta":{"role":"assistant","content":""}}]}`, ""},
		{"chat tool id", `{"choices":[{"delta":{"tool_calls":[{"id":"call_1","type":"function","function":{}}]}}]}`, ""},
		{"chat finish", `{"choices":[{"delta":{},"finish_reason":"stop"}]}`, ""},
		{"chat usage", `{"choices":[],"usage":{"completion_tokens":10}}`, ""},
		{"chat snapshot", `{"choices":[{"message":{"content":"hello"}}]}`, ""},
		{"unknown event", `{"type":"unsupported","delta":"hi"}`, ""},
		{"unknown SSE event", `{"choices":[{"delta":{"content":"hi"}}]}`, "unsupported"},
		{"empty response delta", `{"type":"response.output_text.delta","delta":""}`, ""},
		{"responses created snapshot", `{"type":"response.created","response":{"output":[{"text":"hello"}]}}`, ""},
		{"responses done snapshot", `{"type":"response.output_item.done","item":{"type":"function_call","name":"search"}}`, ""},
		{"responses tool id", `{"type":"response.output_item.added","item":{"type":"function_call","id":"call_1","name":""}}`, ""},
		{"responses non tool item", `{"type":"response.output_item.added","item":{"type":"message","name":"not_a_tool"}}`, ""},
		{"anthropic ping", `{"type":"ping"}`, ""},
		{"anthropic start", `{"type":"message_start","message":{"role":"assistant","usage":{"output_tokens":1}}}`, ""},
		{"anthropic usage", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":12}}`, ""},
		{"anthropic empty start", `{"type":"content_block_start","content_block":{"type":"text","text":""}}`, ""},
		{"anthropic empty tool", `{"type":"content_block_start","content_block":{"type":"tool_use","id":"call_1","input":{}}}`, ""},
		{"anthropic signature", `{"type":"content_block_delta","delta":{"type":"signature_delta","signature":"sig"}}`, ""},
		{"gemini metadata", `{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"candidatesTokenCount":10}}`, ""},
		{"gemini signature", `{"candidates":[{"content":{"parts":[{"thoughtSignature":"sig"}]}}]}`, ""},
		{"gemini empty args", `{"candidates":[{"content":{"parts":[{"functionCall":{"args":{}}}]}}]}`, ""},
		{"gemini function result", `{"candidates":[{"content":{"parts":[{"functionResponse":{"name":"search","response":{"output":"hi"}}}]}}]}`, ""},
		{"gemini image", `{"candidates":[{"content":{"parts":[{"inlineData":{"data":"image"}}]}}]}`, ""},
		{"cloudcode usage", `{"response":{"usageMetadata":{"candidatesTokenCount":10}},"traceId":"t"}`, ""},
		{"unstructured text", `{"text":"hello","thinking":"hmm","name":"search"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if hasGeneratedOutput([]byte(tt.frame), tt.event) {
				t.Fatalf("invented output: %s", tt.frame)
			}
		})
	}
}
