package wirelog

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestTransportPayloadStatsFollowRedirectBodies checks metadata against each exchange's actual body.
func TestTransportPayloadStatsFollowRedirectBodies(t *testing.T) {
	for _, status := range []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			const payload = `{"input":[{"type":"message","content":"hello"}]}`
			stats := PayloadStats{Protocol: "responses", InputItems: 1, Messages: 1}
			store := New(2)
			var methods, bodies []string
			client := &http.Client{Transport: &Transport{Store: store, Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				var body []byte
				if req.Body != nil {
					var err error
					body, err = io.ReadAll(req.Body)
					_ = req.Body.Close()
					if err != nil {
						return nil, err
					}
				}
				methods = append(methods, req.Method)
				bodies = append(bodies, string(body))
				resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}
				if req.URL.Path == "/responses" {
					resp.StatusCode = status
					resp.Header.Set("Location", "/redirected")
				} else if req.URL.Path != "/redirected" {
					t.Fatalf("unexpected request path %q", req.URL.Path)
				}
				return resp, nil
			})}}
			ctx := WithPayloadStats(context.Background(), stats)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/responses", strings.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.Copy(io.Discard, resp.Body); err != nil {
				t.Fatal(err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
			records := store.Records()
			if len(records) != 2 || len(methods) != 2 {
				t.Fatalf("records=%d, exchanges=%d, want 2 each", len(records), len(methods))
			}
			redirectMethod, redirectBody, redirectStats := http.MethodGet, "", (PayloadStats{})
			if status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect {
				redirectMethod, redirectBody, redirectStats = http.MethodPost, payload, stats
			}
			for i, want := range []struct {
				method string
				body   string
				status int
				stats  PayloadStats
			}{
				{http.MethodPost, payload, status, stats},
				{redirectMethod, redirectBody, http.StatusOK, redirectStats},
			} {
				if methods[i] != want.method || bodies[i] != want.body {
					t.Errorf("exchange %d sent method=%s body=%q, want method=%s body=%q", i, methods[i], bodies[i], want.method, want.body)
				}
				record := records[i]
				if record.Method != want.method || record.Status != want.status {
					t.Errorf("record %d method=%s status=%d, want method=%s status=%d", i, record.Method, record.Status, want.method, want.status)
				}
				if record.RequestBytes != int64(len(want.body)) || record.RequestBody != want.body {
					t.Errorf("record %d body=%q bytes=%d, want body=%q bytes=%d", i, record.RequestBody, record.RequestBytes, want.body, len(want.body))
				}
				if record.PayloadStats != want.stats {
					t.Errorf("record %d stats=%+v, want %+v", i, record.PayloadStats, want.stats)
				}
			}
		})
	}
}
