package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirelog"
)

// responsesMetricsRoundTripper runs the real recorder without external traffic.
type responsesMetricsRoundTripper func(*http.Request) (*http.Response, error)

// RoundTrip delegates to the in-process synthetic endpoint.
func (f responsesMetricsRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// TestResponsesPayloadStatsMatchConstructedInput checks the serialized partition.
func TestResponsesPayloadStatsMatchConstructedInput(t *testing.T) {
	client := &GatewayClient{cfg: GatewayConfig{Type: GatewayProtocolResponses}}
	messages := []backend.Message{
		{Role: "system", Content: "system"},
		{Role: "user", Content: "question", Images: []backend.ImagePart{{MIMEType: "image/png", Data: []byte("synthetic")}}},
		{Role: "assistant", ToolCalls: []backend.ToolCall{
			{ID: "a", Name: "first", Arguments: json.RawMessage(`{}`)},
			{ID: "b", Name: "second", Arguments: json.RawMessage(`{}`)},
		}},
		{Role: "assistant", Content: "text", ToolCalls: []backend.ToolCall{
			{ID: "c", Name: "third", Arguments: json.RawMessage(`{}`)},
		}},
		{Role: "tool", ToolCallID: "a", Content: "first output"},
		{Role: "tool", ToolCallID: "b", Content: "second output"},
		{Role: "assistant"},
		{Role: "ignored", Content: "not emitted"},
	}
	for _, tc := range []struct {
		name string
		req  backend.StreamRequest
		want wirelog.PayloadStats
	}{
		{"instructions separate", backend.StreamRequest{SystemPrompt: "instructions", Messages: messages}, wirelog.PayloadStats{Protocol: "responses", InputItems: 8, Messages: 3, FunctionCalls: 3, FunctionCallOutputs: 2}},
		{"first system absorbed", backend.StreamRequest{Messages: messages}, wirelog.PayloadStats{Protocol: "responses", InputItems: 7, Messages: 2, FunctionCalls: 3, FunctionCallOutputs: 2}},
		{"empty input", backend.StreamRequest{}, wirelog.PayloadStats{Protocol: "responses"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, got, err := client.buildRequest(tc.req, "synthetic-model")
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("stats = %+v, want %+v", got, tc.want)
			}
			// Independently check the complete builder output in this test; no
			// production metric depends on parsing the recorder's bounded body.
			var body responsesRequestBody
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if got.InputItems != len(body.Input) || got.InputItems != got.Messages+got.FunctionCalls+got.FunctionCallOutputs {
				t.Errorf("stats do not partition the constructed input slice: %+v", got)
			}
		})
	}
}

// TestResponsesPayloadStatsReachRecordedRetriesPastBodyCap checks metadata survives retries and truncation.
func TestResponsesPayloadStatsReachRecordedRetriesPastBodyCap(t *testing.T) {
	store := wirelog.New(4)
	attempts := 0
	transport := &wirelog.Transport{Store: store, Base: responsesMetricsRoundTripper(func(req *http.Request) (*http.Response, error) {
		attempts++
		status, text := http.StatusOK, "data: [DONE]\n\n"
		if attempts == 1 {
			status, text = http.StatusServiceUnavailable, `{"error":{"message":"synthetic unavailable"}}`
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(text))}, nil
	})}
	client := NewGatewayWithConfig(GatewayConfig{
		URL: "https://example.invalid/v1/responses", Type: GatewayProtocolResponses,
		ExternalModel: "synthetic-model", HTTPClient: &http.Client{Transport: transport},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := backend.StreamRequest{Messages: []backend.Message{
		{Role: "user", Content: "question"},
		{Role: "assistant", Content: "two calls", ToolCalls: []backend.ToolCall{
			{ID: "a", Name: "first", Arguments: json.RawMessage(`{}`)},
			{ID: "b", Name: "second", Arguments: json.RawMessage(`{}`)},
		}},
		{Role: "tool", ToolCallID: "a", Content: strings.Repeat("synthetic output ", wirelog.MaxBodyBytes/4)},
		{Role: "tool", ToolCallID: "b", Content: "other output"},
	}}
	consume := func(request backend.StreamRequest) {
		t.Helper()
		chunks, err := client.Stream(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		for chunk := range chunks {
			if chunk.Error != nil {
				t.Fatal(chunk.Error)
			}
		}
	}
	consume(req)
	records := store.Records()
	if len(records) != 2 || attempts != 2 {
		t.Fatalf("recorded attempts=%d, requests=%d, want 2 each", len(records), attempts)
	}
	want := wirelog.PayloadStats{Protocol: "responses", InputItems: 6, Messages: 2, FunctionCalls: 2, FunctionCallOutputs: 2}
	for i, record := range records {
		if record.PayloadStats != want {
			t.Errorf("attempt %d stats=%+v, want %+v", i+1, record.PayloadStats, want)
		}
		if !record.RequestTruncated || record.RequestBytes <= wirelog.MaxBodyBytes {
			t.Errorf("attempt %d must exercise capped recorder body; bytes=%d", i+1, record.RequestBytes)
		}
	}
	if records[0].Status != http.StatusServiceUnavailable || records[1].Status != http.StatusOK {
		t.Errorf("retry statuses=%d/%d, want 503/200", records[0].Status, records[1].Status)
	}
	consume(backend.StreamRequest{Messages: []backend.Message{{Role: "user", Content: "new request"}}})
	records = store.Records()
	if len(records) != 3 {
		t.Fatalf("records after next request=%d, want 3", len(records))
	}
	if got := records[2].PayloadStats; got != (wirelog.PayloadStats{Protocol: "responses", InputItems: 1, Messages: 1}) {
		t.Errorf("next request inherited stale metrics: %+v", got)
	}
}
