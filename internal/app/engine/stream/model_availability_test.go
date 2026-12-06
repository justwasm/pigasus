package stream_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/app/engine/stream"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
	"github.com/justwasm/pigasus/internal/modular"
)

// TestStreamRejectsRetiredBuiltinModels prevents retired selections from silently reaching the shim.
func TestStreamRejectsRetiredBuiltinModels(t *testing.T) {
	configtest.WriteProviders(t, "{}")
	for _, model := range []string{
		"gemini-3.8-flash", "gemini-3.8-flash-high", "gemini-3.8-flash-medium", "gemini-3.8-flash-low",
		"Gemini 3.8 Flash (High)", "Gemini 3.8 Flash (Medium)", "Gemini 3.8 Flash (Low)",
	} {
		t.Run(model, func(t *testing.T) {
			res, err := stream.NewEngine().Send(context.Background(), modular.TurnInput{
				Model: model, Prompt: "hello", Out: io.Discard, ErrOut: io.Discard,
				Backend: backend.NewFailing(io.EOF),
			})
			if res != nil || err == nil || !strings.Contains(err.Error(), "not recognized") {
				t.Fatalf("Send = (%+v, %v), want selection refusal before backend", res, err)
			}
		})
	}
}

// TestStreamAllowsConfiguredRetiredSpelling preserves models explicitly added by the user.
func TestStreamAllowsConfiguredRetiredSpelling(t *testing.T) {
	configtest.WriteProviders(t, `{"providers":{"custom":{"type":"openai","base_url":"http://unused.invalid","models":[{"id":"gemini-3.8-flash-high","model":"custom-model"}]}}}`)
	res, err := stream.NewEngine().Send(context.Background(), modular.TurnInput{
		Model: "gemini-3.8-flash-high", Prompt: "hello", SystemPrompt: "test", Out: io.Discard, ErrOut: io.Discard,
		Backend: backend.NewMock(),
	})
	if err != nil || res == nil || res.Model != "gemini-3.8-flash-high" {
		t.Fatalf("configured selection = (%+v, %v)", res, err)
	}
}
