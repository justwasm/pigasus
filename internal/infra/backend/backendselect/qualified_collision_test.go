package backendselect

import (
	"context"
	"flag"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/features/models/catalog"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
)

// TestQualifiedHydrogenCollisionReachesConfiguredEndpoint checks selection through the request wire.
func TestQualifiedHydrogenCollisionReachesConfiguredEndpoint(t *testing.T) {
	configtest.Isolate(t)
	t.Setenv("OPENAGY_BACKEND", "")
	t.Setenv("OPENAGY_FALLBACK_CHAIN", "")
	var captured map[string]any
	srv := httptest.NewServer(tierEchoHandler(t, &captured))
	defer srv.Close()
	configtest.WriteProviders(t, `{"providers":{"fixture":{"type":"openai","api_url":"`+srv.URL+`/v1/chat/completions","api_key":"-","models":[{"id":"gemini-4-hydrogen","name":"Gemini 4 Hydrogen","model":"configured-hydrogen-upstream","reasoning_efforts":["low","high"],"reasoning_effort":"low"}]},"plain":{"type":"openai","api_url":"`+srv.URL+`/v1/chat/completions","api_key":"-","models":[{"id":"gemini-4-hydrogen-high","name":"Gemini 4 Hydrogen (High)","model":"configured-hydrogen-upstream"}]}}}`)
	for _, tc := range []struct {
		name, want string
		effort     any
	}{
		{"fixture/gemini-4-hydrogen-high", "fixture/gemini-4-hydrogen-high", "high"},
		{"fixture/gemini-4-hydrogen", "fixture/gemini-4-hydrogen-low", "low"},
		{"plain/gemini-4-hydrogen-high", "plain/gemini-4-hydrogen-high", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			effective, from := catalog.ResolveEffectiveModel(tc.name)
			if effective != tc.want || from != "" {
				t.Fatalf("effective = %q, %q; want %q", effective, from, tc.want)
			}
			if IsReferenceModel(effective, catalog.ModelSlug) {
				t.Fatal("qualified custom destination classified as CloudCode")
			}
			if !IsReferenceModel(catalog.DefaultModelID, catalog.ModelSlug) {
				t.Fatal("unqualified builtin no longer selects CloudCode")
			}
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			fs.String("backend", "", "")
			client, err := PickOrErr(fs, effective, io.Discard, 0, catalog.ModelSlug)
			if err != nil {
				t.Fatal(err)
			}
			stream, err := client.Stream(context.Background(), backend.StreamRequest{
				Model:    effective,
				Messages: []backend.Message{{Role: "user", Content: "hi"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var text string
			for chunk := range stream {
				if chunk.Error != nil {
					t.Fatal(chunk.Error)
				}
				text += chunk.Text
			}
			if text != "ok" || captured["model"] != "configured-hydrogen-upstream" || captured["reasoning_effort"] != tc.effort {
				t.Errorf("configured reply = %q, request = %+v", text, captured)
			}
		})
	}
}
