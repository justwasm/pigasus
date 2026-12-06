package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/core/apierror"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/compaction"
)

// TestGatewayResponses_HistoryCountMatrix measures the real serializer, not a
// provider's undocumented turn counter. No request leaves this process.
func TestGatewayResponses_HistoryCountMatrix(t *testing.T) {
	cases := []struct {
		name                         string
		replies, toolsPerReply       int
		singleUser, text             bool
		wantMessages, wantInput      int
		wantUsers, wantAssistantText int
		wantCalls                    int
	}{
		{"chat_99", 99, 0, false, true, 199, 199, 100, 99, 0},
		{"chat_100", 100, 0, false, true, 201, 201, 101, 100, 0},
		{"chat_101", 101, 0, false, true, 203, 203, 102, 101, 0},
		{"one_user_100_tool_steps", 100, 1, true, false, 201, 201, 1, 0, 100},
		{"one_user_100_parallel_tool_steps", 100, 3, true, false, 401, 601, 1, 0, 300},
		{"one_user_100_text_and_tool_steps", 100, 3, true, true, 401, 701, 1, 100, 300},
		{"one_user_one_parallel_batch", 1, 99, true, false, 101, 199, 1, 0, 99},
	}
	client := &GatewayClient{cfg: GatewayConfig{Type: GatewayProtocolResponses}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			messages := syntheticResponsesHistory(tc.replies, tc.toolsPerReply, tc.singleUser, tc.text)
			raw, err := client.buildResponsesRequest(backend.StreamRequest{
				SystemPrompt: "Synthetic payload-count experiment.",
				Messages:     messages,
			}, "synthetic-model")
			if err != nil {
				t.Fatal(err)
			}
			var body responsesRequestBody
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			for _, item := range body.Input {
				key := item.Type
				if item.Type == "message" {
					key += "/" + item.Role
				}
				counts[key]++
			}
			wantCounts := map[string]int{"message/user": tc.wantUsers}
			if tc.wantAssistantText > 0 {
				wantCounts["message/assistant"] = tc.wantAssistantText
			}
			if tc.wantCalls > 0 {
				wantCounts["function_call"] = tc.wantCalls
				wantCounts["function_call_output"] = tc.wantCalls
			}
			if len(messages) != tc.wantMessages || len(body.Input) != tc.wantInput || !reflect.DeepEqual(counts, wantCounts) {
				t.Fatalf("messages=%d input=%d counts=%v; want messages=%d input=%d counts=%v",
					len(messages), len(body.Input), counts, tc.wantMessages, tc.wantInput, wantCounts)
			}
			t.Logf("OFFLINE replies=%d host_messages=%d input_items=%d user=%d assistant_text=%d function_calls=%d tool_outputs=%d bytes=%d",
				tc.replies, len(messages), len(body.Input), counts["message/user"], counts["message/assistant"], counts["function_call"], counts["function_call_output"], len(raw))
		})
	}
}

// TestGatewayResponses_ReplayedTurnLimitAlsoRejectsSameHistorySummary replays
// the observed error message in a synthetic JSON envelope. It proves failure
// propagation and context preservation, not the provider's rejection algorithm.
func TestGatewayResponses_ReplayedTurnLimitAlsoRejectsSameHistorySummary(t *testing.T) {
	const message = "This conversation has reached 100 model turns. Run /compact to continue with a summarized context, or /new to start a new session."
	errorBody, err := json.Marshal(map[string]any{"error": map[string]string{"message": message}})
	if err != nil {
		t.Fatal(err)
	}
	client := NewGatewayWithConfig(GatewayConfig{
		URL:           "https://example.invalid/v1/responses",
		Type:          GatewayProtocolResponses,
		ExternalModel: "synthetic-model",
	}).(*GatewayClient)
	var requests []responsesRequestBody
	client.httpDo = func(req *http.Request) (*http.Response, error) {
		var body responsesRequestBody
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		requests = append(requests, body)
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(string(errorBody))),
		}, nil
	}
	messages := syntheticResponsesHistory(100, 0, false, true)
	before, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	_, normalErr := client.Stream(context.Background(), backend.StreamRequest{Messages: messages})
	assertReplayedTurnLimit(t, normalErr, message)
	if len(requests) != 1 {
		t.Fatalf("normal request attempts=%d, want 1", len(requests))
	}
	_, summaryErr := compaction.ComputeSummary(context.Background(), client, "synthetic-model", "Synthetic summary test.", messages)
	assertReplayedTurnLimit(t, summaryErr, message)
	if len(requests) != 2 {
		t.Fatalf("total attempts=%d, want one normal call and one summary call", len(requests))
	}
	if len(requests[0].Input) != 201 || len(requests[1].Input) != 202 {
		t.Fatalf("normal input=%d summary input=%d, want 201 and 202", len(requests[0].Input), len(requests[1].Input))
	}
	if !reflect.DeepEqual(requests[0].Input, requests[1].Input[:len(requests[0].Input)]) {
		t.Fatal("summary request did not preserve the full ordinary history")
	}
	instruction := requests[1].Input[len(requests[1].Input)-1]
	if instruction.Type != "message" || instruction.Role != "user" || instruction.Content != compaction.SummarizePrompt+compaction.OnDemandCompactionSuffix {
		t.Fatal("summary request did not append the on-demand compaction instruction")
	}
	for i, request := range requests {
		assistantText := 0
		for _, item := range request.Input {
			if item.Type == "message" && item.Role == "assistant" {
				assistantText++
			}
		}
		if assistantText != 100 {
			t.Fatalf("request %d carries %d assistant messages, want 100", i, assistantText)
		}
	}
	after, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("failed summary changed the source history")
	}
	t.Log("OFFLINE replay: normal=400/201 input items; summary=400/202 input items; both retain 100 assistant messages; one attempt each; source history unchanged")
}

// syntheticResponsesHistory builds complete synthetic tool batches without
// reading user configuration, conversation text, or credentials.
func syntheticResponsesHistory(replies, toolsPerReply int, singleUser, text bool) []backend.Message {
	messages := []backend.Message{{Role: "user", Content: "Synthetic task."}}
	for i := 0; i < replies; i++ {
		assistant := backend.Message{Role: "assistant"}
		if text {
			assistant.Content = "Synthetic reply."
		}
		for j := 0; j < toolsPerReply; j++ {
			assistant.ToolCalls = append(assistant.ToolCalls, backend.ToolCall{
				ID: fmt.Sprintf("call_%d_%d", i, j), Name: "synthetic_tool", Arguments: json.RawMessage(`{"value":1}`),
			})
		}
		messages = append(messages, assistant)
		for _, call := range assistant.ToolCalls {
			messages = append(messages, backend.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: "Synthetic result."})
		}
		if !singleUser {
			messages = append(messages, backend.Message{Role: "user", Content: "Synthetic follow-up."})
		}
	}
	return messages
}

// assertReplayedTurnLimit checks the typed HTTP status and the original message.
func assertReplayedTurnLimit(t *testing.T, err error, message string) {
	t.Helper()
	var httpErr *apierror.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest || !strings.Contains(string(httpErr.Body), message) {
		t.Fatalf("error=%v, want HTTP 400 preserving the replayed provider message", err)
	}
}
