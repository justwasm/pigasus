package wirelog

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// TestTransportPayloadStatsDoNotParseRequestBodies proves counts do not come from body text.
func TestTransportPayloadStatsDoNotParseRequestBodies(t *testing.T) {
	want := PayloadStats{Protocol: "responses", InputItems: 8, Messages: 2, FunctionCalls: 3, FunctionCallOutputs: 3}
	bodies := []string{
		"not JSON",
		`{"input":[{"type":"message"}]}`,
		strings.Repeat("x", MaxBodyBytes*2),
	}
	for _, body := range bodies {
		for _, supplied := range []bool{false, true} {
			store := New(1)
			transport := &Transport{Store: store, Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("ok"))}, nil
			})}
			ctx := context.Background()
			if supplied {
				ctx = WithPayloadStats(ctx, want)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/responses", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := transport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			records := store.Records()
			if len(records) != 1 {
				t.Fatalf("record count = %d, want 1", len(records))
			}
			expected := PayloadStats{}
			if supplied {
				expected = want
			}
			if got := records[0].PayloadStats; got != expected {
				t.Fatalf("supplied=%t, bytes=%d: stats=%+v, want=%+v", supplied, len(body), got, expected)
			}
			if records[0].RequestTruncated != (len(body) > MaxBodyBytes) {
				t.Errorf("bytes=%d: unexpected truncation flag", len(body))
			}
		}
	}
}

// TestTransportPayloadStatsRequireBody checks bodyless requests and GET requests with bodies.
func TestTransportPayloadStatsRequireBody(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		body   io.Reader
	}{
		{"nil body", http.MethodPost, nil},
		{"NoBody", http.MethodPost, http.NoBody},
		{"empty reader", http.MethodPost, strings.NewReader("")},
		{"empty stream", http.MethodPost, io.NopCloser(strings.NewReader(""))},
		{"GET with body", http.MethodGet, strings.NewReader("payload")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := PayloadStats{Protocol: "responses", InputItems: 1, Messages: 1}
			ctx := WithPayloadStats(context.Background(), stats)
			req, err := http.NewRequestWithContext(ctx, tc.method, "https://example.invalid/responses", tc.body)
			if err != nil {
				t.Fatal(err)
			}
			// A discarded body must not make stale replay bytes or lengths authoritative.
			if tc.body == nil || tc.body == http.NoBody {
				req.ContentLength = 7
				req.GetBody = func() (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("payload")), nil
				}
			}
			store := New(1)
			transport := &Transport{Store: store, Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}, nil
			})}
			resp, err := transport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
			records := store.Records()
			if len(records) != 1 {
				t.Fatalf("record count=%d, want 1", len(records))
			}
			want := PayloadStats{}
			if tc.method == http.MethodGet {
				want = stats
			}
			if records[0].PayloadStats != want {
				t.Errorf("stats=%+v, want %+v", records[0].PayloadStats, want)
			}
		})
	}
}

// TestTransportPayloadStatsStayRequestScoped exercises concurrent failure records.
func TestTransportPayloadStatsStayRequestScoped(t *testing.T) {
	store := New(12)
	transport := &Transport{Store: store, Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("synthetic transport failure")
	})}
	var wg sync.WaitGroup
	for n := 1; n <= 12; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stats := PayloadStats{Protocol: "responses", InputItems: n, Messages: n}
			ctx := WithPayloadStats(context.Background(), stats)
			stats.Messages = 99 // The stored context must hold a value snapshot.
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/responses", strings.NewReader("not JSON"))
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = transport.RoundTrip(req)
		}()
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, record := range store.Records() {
		stats := record.PayloadStats
		if stats.InputItems != stats.Messages || stats.Messages < 1 || stats.Messages > 12 || seen[stats.Messages] {
			t.Errorf("request metadata crossed contexts: %+v", stats)
		}
		seen[stats.Messages] = true
		if record.Err != "synthetic transport failure" {
			t.Errorf("transport error = %q", record.Err)
		}
	}
	if len(seen) != 12 {
		t.Errorf("distinct payload snapshots = %d, want 12", len(seen))
	}
}
