package rcaudio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justwasm/pigasus/internal/infra/backend/cloudcode"
)

// TestNewCloudCodeTranscriberModel preserves explicit overrides of the current default.
func TestNewCloudCodeTranscriberModel(t *testing.T) {
	for _, tc := range []struct{ name, env, want string }{
		{"default", "", "gemini-4-hydrogen-high"},
		{"blank", " \t", "gemini-4-hydrogen-high"},
		{"override", " custom-audio-model ", "custom-audio-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvTranscriptionModel, tc.env)
			if got := NewCloudCodeTranscriber().Model; got != tc.want {
				t.Fatalf("model = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCloudCodeTranscriberWireModel checks the actual request for zero-value and explicit models.
func TestCloudCodeTranscriberWireModel(t *testing.T) {
	for _, tc := range []struct{ name, model, want string }{
		{"default", "", "gemini-4-hydrogen-high"},
		{"override", "custom-audio-model", "custom-audio-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			models := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Model string `json:"model"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				models <- body.Model
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"test words\"}]},\"finishReason\":\"STOP\"}]}}\n\n")
			}))
			defer server.Close()
			transcriber := &CloudCodeTranscriber{Model: tc.model, Client: cloudcode.NewCloudCodeWithConfig(cloudcode.CloudCodeConfig{
				Endpoint: server.URL, AccessToken: "test-token", HTTPClient: server.Client(),
			})}
			text, err := transcriber.Transcribe(context.Background(), []byte{0, 0}, "")
			if err != nil || text != "test words" {
				t.Fatalf("Transcribe = (%q, %v)", text, err)
			}
			if got := <-models; got != tc.want {
				t.Fatalf("wire model = %q, want %q", got, tc.want)
			}
		})
	}
}
