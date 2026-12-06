package livechat

import (
	"encoding/json"
	"testing"
)

// TestCloudCodeChatDefaultUsesHydrogen checks the generated wire body without sending a request.
func TestCloudCodeChatDefaultUsesHydrogen(t *testing.T) {
	for _, model := range []string{"", "  "} {
		body, err := buildCloudCodeChatBody(&ChatRequest{Prompt: "hello"}, model)
		if err != nil {
			t.Fatal(err)
		}
		var request struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "gemini-4-hydrogen-high" {
			t.Errorf("empty model request = %q, want gemini-4-hydrogen-high", request.Model)
		}
	}
	for _, model := range []string{"custom-model", "gemini-4-hydrogen-sonar-high"} {
		if got := normalizeCloudCodeModel(model); got != model {
			t.Errorf("explicit model %q normalized to %q", model, got)
		}
	}
}
