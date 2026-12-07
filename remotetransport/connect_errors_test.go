package remotetransport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
)

// TestCanonicalConnectErrorsKeepTheirStatus covers every upstream error code.
func TestCanonicalConnectErrorsKeepTheirStatus(t *testing.T) {
	statuses := []int{499, 500, 400, 504, 404, 409, 403, 429, 400, 409, 400, 501, 500, 503, 500, 401}
	for i, status := range statuses {
		code := connect.Code(i + 1)
		t.Run(code.String(), func(t *testing.T) {
			err := fmt.Errorf("forwarded: %w", connect.NewError(code, errors.New("agent unavailable")))
			got, ok := connectErrorFor(err)
			if !ok || got.grpc != int(code) || got.status != status || got.name != code.String() {
				t.Fatalf("mapped error = %+v, %v; want %s, HTTP %d", got, ok, code, status)
			}
			var body map[string]string
			if err := json.Unmarshal(connectErrorBody(got, err), &body); err != nil {
				t.Fatal(err)
			}
			if body["message"] != "agent unavailable" || body["code"] != code.String() {
				t.Fatalf("error body = %#v", body)
			}
		})
	}
	for _, code := range []connect.Code{0, 17} {
		if _, ok := canonicalConnectError(code); ok {
			t.Fatalf("invalid error code %d was accepted", code)
		}
	}
	if _, ok := connectErrorFor(errors.New("untyped failure")); ok {
		t.Fatal("untyped errors must keep the existing compatibility fallback")
	}
}

// TestRemoteAgentTypedErrorsReachTheWire prevents authorization errors becoming success.
func TestRemoteAgentTypedErrorsReachTheWire(t *testing.T) {
	for _, tc := range []struct {
		code   connect.Code
		status int
	}{
		{connect.CodePermissionDenied, http.StatusForbidden},
		{connect.CodeUnauthenticated, http.StatusUnauthorized},
		{connect.CodeUnimplemented, http.StatusNotImplemented},
		{connect.CodeNotFound, http.StatusNotFound},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			srv, dispatcher, cleanup := newTestTCPServer(t)
			defer cleanup()
			dispatcher.onDispatchDirect = func(context.Context, string, string) (string, error) {
				return "", connect.NewError(tc.code, errors.New("remote agent access refused"))
			}
			path := "/exa.language_server_pb.LanguageServerService/CreateRemoteAgent"
			for _, contentType := range []string{"application/json", contentTypeGRPCWebJSON} {
				t.Run(contentType, func(t *testing.T) {
					payload := []byte(`{"backend":2}`)
					if contentType == contentTypeGRPCWebJSON {
						payload = grpcWebEnvelope(payload)
					}
					resp := postRPC(t, srv, path, contentType, payload)
					defer resp.Body.Close()
					body := readAll(t, resp)
					if contentType == contentTypeGRPCWebJSON {
						if resp.StatusCode != http.StatusOK || resp.Header.Get("Grpc-Status") != strconv.Itoa(int(tc.code)) {
							t.Fatalf("gRPC-Web status = %d, %q", resp.StatusCode, resp.Header.Get("Grpc-Status"))
						}
						if len(body) != 0 || !strings.Contains(resp.Header.Get("Grpc-Message"), "remote agent access refused") {
							t.Fatalf("gRPC-Web body = %q, message = %q", body, resp.Header.Get("Grpc-Message"))
						}
						return
					}
					if resp.StatusCode != tc.status {
						t.Fatalf("HTTP status = %d, want %d; body %s", resp.StatusCode, tc.status, body)
					}
					var failure map[string]string
					if err := json.Unmarshal(body, &failure); err != nil {
						t.Fatal(err)
					}
					if failure["code"] != tc.code.String() || failure["message"] != "remote agent access refused" {
						t.Fatalf("wire error = %#v", failure)
					}
				})
			}
		})
	}
}
