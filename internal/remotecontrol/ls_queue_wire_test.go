package remotecontrol_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/remotetransport"
)

// TestQueueRPCConnectErrors pins failures through the actual HTTP transport.
func TestQueueRPCConnectErrors(t *testing.T) {
	d, err := remotecontrol.NewDispatcher(remotecontrol.Config{Session: remotecontrol.NewSessionState("test"), StatelessMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DispatchDirect(context.Background(), "StartCascade", `{"cascadeId":"wire-queue"}`); err != nil {
		t.Fatal(err)
	}
	srv, err := remotetransport.NewTCPServer(context.Background(), d, remotetransport.TCPConfig{
		Addr:         "127.0.0.1:0",
		WebUIHandler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown(context.Background())
	client := &http.Client{Timeout: 5 * time.Second}
	for _, tc := range []struct{ method, payload, message string }{
		{"SendAllQueuedMessages", `{}`, "deprecated"},
		{"DeleteQueuedUserInputStep", `{"cascadeId":"wire-queue","stepIndex":0}`, "deprecated"},
		{"DeleteAgentMessage", `{"recipient":"wire-queue","messageId":"gone"}`, "failed to delete agent message: message has already been delivered and cannot be deleted"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			url := "http://" + srv.Addr().String() + "/exa.language_server_pb.LanguageServerService/" + tc.method
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(tc.payload))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Connect-Protocol-Version", "1")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var body struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusInternalServerError || body.Code != "unknown" || body.Message != tc.message {
				t.Fatalf("response = HTTP %d %+v, want HTTP 500 unknown/%q", resp.StatusCode, body, tc.message)
			}
		})
	}
}
