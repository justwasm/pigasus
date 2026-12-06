package models

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/core/wirelog"
)

type responsesStatsRoundTripper func(*http.Request) (*http.Response, error)

// RoundTrip sends a request to the in-memory Responses stub.
func (f responsesStatsRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// responsesStatsCase describes the final input and metadata expected from a native request.
type responsesStatsCase struct {
	name         string
	request      ChatRequest
	instructions string
	types        []string
	stats        wirelog.PayloadStats
	userContent  string
}

// TestResponsesPayloadStatsMatchFinalInput covers both native provider entry points and capped records.
func TestResponsesPayloadStatsMatchFinalInput(t *testing.T) {
	for _, entry := range []string{"Chat", "Stream"} {
		t.Run(entry, func(t *testing.T) {
			store := wirelog.New(3)
			var sent []responsesRequestBody
			var sizes []int
			provider := &responsesProvider{
				model: Model{APIURL: "https://example.invalid/responses", Name: "native"},
				httpClient: &http.Client{Transport: &wirelog.Transport{Store: store, Base: responsesStatsRoundTripper(func(req *http.Request) (*http.Response, error) {
					raw, err := io.ReadAll(req.Body)
					_ = req.Body.Close()
					if err != nil {
						return nil, err
					}
					var body responsesRequestBody
					if err := json.Unmarshal(raw, &body); err != nil {
						return nil, err
					}
					sent = append(sent, body)
					sizes = append(sizes, len(raw))
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"text/event-stream"}},
						Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")),
					}, nil
				})}},
			}
			for i, tc := range responsesStatsCases() {
				t.Run(tc.name, func(t *testing.T) {
					ctx := wirelog.WithPayloadStats(context.Background(), wirelog.PayloadStats{Protocol: "stale", InputItems: 99, Messages: 99})
					runResponsesStatsRequest(t, provider, ctx, tc.request, entry)
					records := store.Records()
					if len(records) != i+1 || len(sent) != i+1 {
						t.Fatalf("records=%d, requests=%d, want %d each", len(records), len(sent), i+1)
					}
					assertResponsesStats(t, sent[i], records[i], sizes[i], tc)
				})
			}
		})
	}
}

// responsesStatsCases exercises hoisted instructions, split tool items, and an empty follow-up.
func responsesStatsCases() []responsesStatsCase {
	large := strings.Repeat("x", wirelog.MaxBodyBytes*2)
	messages := []ChatMessage{
		{Role: "system", Content: "first system"},
		{Role: "system", Content: "second system"},
		{Role: "user", Content: large},
		{Role: "assistant", Content: "thinking", ToolCalls: []ToolCall{
			{ID: "call_1", Name: "first", Arguments: `{}`},
			{ID: "call_2", Name: "second", Arguments: `{}`},
		}},
		{Role: "tool", ToolCallID: "call_1", Content: "first result"},
		{Role: "tool", ToolCallID: "call_2", Content: "second result"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "call_3", Name: "third", Arguments: `{}`}}},
		{Role: "assistant"},
		{Role: "developer", Content: "developer note"},
	}
	return []responsesStatsCase{
		{
			name:         "separate instructions",
			request:      ChatRequest{SystemPrompt: "instructions", Messages: messages},
			instructions: "instructions",
			types:        []string{"message", "message", "message", "message", "function_call", "function_call", "function_call_output", "function_call_output", "function_call", "message"},
			stats:        wirelog.PayloadStats{Protocol: "responses", InputItems: 10, Messages: 5, FunctionCalls: 3, FunctionCallOutputs: 2},
			userContent:  large,
		},
		{
			name:         "first system absorbed",
			request:      ChatRequest{Messages: messages},
			instructions: "first system",
			types:        []string{"message", "message", "message", "function_call", "function_call", "function_call_output", "function_call_output", "function_call", "message"},
			stats:        wirelog.PayloadStats{Protocol: "responses", InputItems: 9, Messages: 4, FunctionCalls: 3, FunctionCallOutputs: 2},
			userContent:  large,
		},
		{
			name:  "empty input resets context stats",
			stats: wirelog.PayloadStats{Protocol: "responses"},
		},
	}
}

// assertResponsesStats checks serialized input, byte totals, and builder metadata independently of the cap.
func assertResponsesStats(t *testing.T, body responsesRequestBody, record wirelog.Record, size int, want responsesStatsCase) {
	t.Helper()
	if body.Instructions != want.instructions {
		t.Errorf("instructions=%q, want %q", body.Instructions, want.instructions)
	}
	var types []string
	var userContent string
	for _, item := range body.Input {
		types = append(types, item.Type)
		if item.Type == "message" && item.Role == "user" {
			userContent = item.Content.(string)
		}
	}
	if !reflect.DeepEqual(types, want.types) {
		t.Errorf("input types=%v, want %v", types, want.types)
	}
	if userContent != want.userContent {
		t.Error("transport did not send the complete user message")
	}
	if record.PayloadStats != want.stats {
		t.Errorf("stats=%+v, want %+v", record.PayloadStats, want.stats)
	}
	if record.PayloadStats.InputItems != len(body.Input) {
		t.Errorf("input count=%d, serialized items=%d", record.PayloadStats.InputItems, len(body.Input))
	}
	if record.RequestBytes != int64(size) {
		t.Errorf("recorded bytes=%d, sent bytes=%d", record.RequestBytes, size)
	}
	wantTruncated := len(want.userContent) > wirelog.MaxBodyBytes
	if record.RequestTruncated != wantTruncated {
		t.Errorf("truncated=%t, want %t", record.RequestTruncated, wantTruncated)
	}
	if wantTruncated && (size <= wirelog.MaxBodyBytes || len(record.RequestBody) >= size) {
		t.Errorf("body cap not exercised: sent=%d, recorded=%d", size, len(record.RequestBody))
	}
}

// runResponsesStatsRequest fully consumes either provider entry point so its record is finalized.
func runResponsesStatsRequest(t *testing.T, provider *responsesProvider, ctx context.Context, req ChatRequest, entry string) {
	t.Helper()
	if entry == "Chat" {
		if _, err := provider.Chat(ctx, req); err != nil {
			t.Fatal(err)
		}
		return
	}
	events, err := provider.Stream(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	for event := range events {
		if event.Error != nil {
			t.Error(event.Error)
		}
	}
}
