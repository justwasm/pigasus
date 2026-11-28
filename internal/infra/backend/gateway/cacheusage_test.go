package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justwasm/pigasus/internal/core/backend"
)

// The three dialects state "how much of the prompt was cached" three ways,
// and only one of them is nested under prompt_tokens_details. A transport
// that reads just that field reports zero for a DeepSeek-routed session and
// makes the provider's prompt count look like a contradiction with the
// request body's measured size. These tests pin all three shapes.

func TestCachedPromptTokensPrecedence(t *testing.T) {
	cases := []struct {
		name    string
		prompt  int
		details int
		hit     int
		miss    int
		want    int
	}{
		{"nested details block", 27_000, 23_000, 0, 0, 23_000},
		{"deepseek hit counter", 27_000, 0, 23_000, 0, 23_000},
		{"miss counter derives the hit", 27_000, 0, 0, 4_000, 23_000},
		{"nested wins over the deepseek counters", 27_000, 23_000, 1_000, 0, 23_000},
		{"nothing reported", 27_000, 0, 0, 0, 0},
		{"a miss larger than the prompt is not a negative cache", 100, 0, 0, 500, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := cachedPromptTokens(c.prompt, c.details, c.hit, c.miss); got != c.want {
				t.Errorf("cachedPromptTokens(%d, %d, %d, %d) = %d, want %d",
					c.prompt, c.details, c.hit, c.miss, got, c.want)
			}
		})
	}
}

// TestAnthropicOccupancyIncludesCacheReads pins the arithmetic that makes an
// Anthropic-shaped session's occupancy correct.
//
// Anthropic's input_tokens is the *uncached* prompt only. A cache read is
// reported beside it, is not included in it, and still occupies the window.
// Reading input_tokens as the occupancy is what makes a 4.4k report sit
// beside a 27k request body.
func TestAnthropicOccupancyIncludesCacheReads(t *testing.T) {
	occupancy, cached := anthropicOccupancy(4_400, 23_000, 0)
	if occupancy != 27_400 {
		t.Errorf("occupancy = %d, want 27400 (input + cache read)", occupancy)
	}
	if cached != 23_000 {
		t.Errorf("cached = %d, want 23000", cached)
	}

	// A cache write is occupancy too: the tokens were sent and encoded.
	occupancy, cached = anthropicOccupancy(4_400, 0, 5_000)
	if occupancy != 9_400 {
		t.Errorf("occupancy = %d, want 9400 (input + cache write)", occupancy)
	}
	if cached != 0 {
		t.Errorf("cached = %d, want 0 — a write is not a read", cached)
	}
}

// streamOnce drives one SSE body through the real transport and returns the
// terminating chunk's metadata.
//
// It goes through Stream rather than the unexported line handler so the test
// covers the request build, the reader, and the usage mapping together: the
// defect this pins was a field missing from the mapping, and a test that
// called the mapping directly would still pass if the reader stopped calling
// it.
func streamOnce(t *testing.T, body string) *backend.ChunkMeta {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	client := NewGatewayWithConfig(GatewayConfig{
		URL:           srv.URL,
		APIKey:        "test-key",
		ExternalModel: "deepseek-v4.1-flash-1017",
		Type:          GatewayProtocolOpenAI,
	})
	chunks, err := client.Stream(context.Background(), backend.StreamRequest{
		Model:    "deepseek-v4.1-flash-1017",
		Messages: []backend.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	var meta *backend.ChunkMeta
	for chunk := range chunks {
		if chunk.Error != nil {
			t.Fatalf("stream error: %v", chunk.Error)
		}
		if chunk.Meta != nil {
			meta = chunk.Meta
		}
	}
	return meta
}

// TestOIUsageCarriesCachedTokens drives a real SSE frame through the [OI]
// dialect and asserts the cache count reaches the ChunkMeta the rest of the
// tree reads.
func TestOIUsageCarriesCachedTokens(t *testing.T) {
	meta := streamOnce(t, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],"+
		"\"usage\":{\"prompt_tokens\":27400,\"completion_tokens\":29,\"total_tokens\":27429,"+
		"\"prompt_tokens_details\":{\"cached_tokens\":23000}}}\n\ndata: [DONE]\n\n")
	if meta == nil {
		t.Fatal("no ChunkMeta was recorded for a usage frame")
	}
	if meta.PromptTokens != 27_400 {
		t.Errorf("PromptTokens = %d, want 27400", meta.PromptTokens)
	}
	if meta.CachedTokens != 23_000 {
		t.Errorf("CachedTokens = %d, want 23000 — the cache split was dropped", meta.CachedTokens)
	}
}

// TestOIUsageDeepSeekHitCounter is the shape a DeepSeek-routed Hyper session
// actually receives: no nested details block, two top-level counters.
func TestOIUsageDeepSeekHitCounter(t *testing.T) {
	meta := streamOnce(t, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],"+
		"\"usage\":{\"prompt_tokens\":27400,\"completion_tokens\":29,\"total_tokens\":27429,"+
		"\"prompt_cache_hit_tokens\":23000,\"prompt_cache_miss_tokens\":4400}}\n\ndata: [DONE]\n\n")
	if meta == nil {
		t.Fatal("no ChunkMeta was recorded for a usage frame")
	}
	if meta.CachedTokens != 23_000 {
		t.Errorf("CachedTokens = %d, want 23000 from prompt_cache_hit_tokens", meta.CachedTokens)
	}
}

// TestOIUsageWithoutCacheCountersReportsZero pins the honest-zero case: a
// provider that states no cache split must leave the field at zero rather
// than have the transport invent one. The Context view renders that as "the
// provider reported no cache counters", which is a different statement from
// "nothing was cached".
func TestOIUsageWithoutCacheCountersReportsZero(t *testing.T) {
	meta := streamOnce(t, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],"+
		"\"usage\":{\"prompt_tokens\":900,\"completion_tokens\":29,\"total_tokens\":929}}\n\ndata: [DONE]\n\n")
	if meta == nil {
		t.Fatal("no ChunkMeta was recorded for a usage frame")
	}
	if meta.CachedTokens != 0 {
		t.Errorf("CachedTokens = %d, want 0 — no counter was reported", meta.CachedTokens)
	}
}
