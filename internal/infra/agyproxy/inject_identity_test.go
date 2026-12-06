package agyproxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models"
)

// sharedProviderModels reproduces distinct providers serving the same wire id.
func sharedProviderModels() []models.Model {
	return []models.Model{
		{Name: "deepseek-v4.1-flash", DisplayName: "Kakou: DeepSeek V4.1 Flash", ProviderID: "kakou", Provider: "openai", ExternalModelName: "deepseek-v4.1-flash"},
		{Name: "deepseek-v4.1-flash", DisplayName: "DeepSeek V4.1 Flash", ProviderID: "hiyo-free", Provider: "openai", ExternalModelName: "deepseek-v4.1-flash"},
	}
}

// TestProviderModelCatalogueRoundTrip checks visible entries and provider routing.
func TestProviderModelCatalogueRoundTrip(t *testing.T) {
	t.Setenv("OPENAGY_UNDOCUMENTED_MODELS", "off")
	for _, shape := range []string{"map", "array", "empty"} {
		t.Run(shape, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if shape == "array" {
					_, _ = io.WriteString(w, `{"models":[{"name":"models/upstream"}]}`)
					return
				}
				_, _ = io.WriteString(w, `{"models":{"upstream":{"model":"MODEL_PLACEHOLDER_M318"}}}`)
			}))
			defer upstream.Close()
			custom := sharedProviderModels()
			s := newTestServer(t, upstream.URL, custom...)
			var raw []byte
			if shape == "empty" {
				var err error
				raw, err = MergeAvailableModels(nil, custom)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				resp := post(t, s, "/v1internal:fetchAvailableModels", `{}`)
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("catalogue status = %d", resp.StatusCode)
				}
				raw, _ = io.ReadAll(resp.Body)
			}
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			entries := map[string]map[string]any{}
			switch catalog := doc["models"].(type) {
			case map[string]any:
				for key, value := range catalog {
					entries[key] = value.(map[string]any)
				}
			case []any:
				for _, value := range catalog {
					entry := value.(map[string]any)
					entries[entry["name"].(string)] = entry
				}
			default:
				t.Fatalf("unexpected catalogue: %T", catalog)
			}
			for _, m := range custom {
				var entry map[string]any
				for _, candidate := range entries {
					if candidate["displayName"] == m.DisplayName {
						entry = candidate
					}
				}
				if entry == nil {
					t.Fatalf("provider %q missing from catalogue", m.ProviderID)
				}
				placeholder, _ := entry["model"].(string)
				if placeholder == "" {
					placeholder, _ = entry["name"].(string)
				}
				got, ok := s.matchCustom(placeholder)
				if !ok || got.ProviderID != m.ProviderID {
					t.Errorf("route %q = %q, %v; want %q", placeholder, got.ProviderID, ok, m.ProviderID)
				}
				if shape != "array" {
					slug := m.ProviderID + "-" + m.Name
					if entries[slug] == nil {
						t.Errorf("qualified catalogue key %q missing", slug)
					}
					got, ok = s.matchCustom(slug)
					if !ok || got.ProviderID != m.ProviderID {
						t.Errorf("route slug %q = %q, %v", slug, got.ProviderID, ok)
					}
					for _, sort := range doc["agentModelSorts"].([]any) {
						for _, group := range sort.(map[string]any)["groups"].([]any) {
							if !containsString(group.(map[string]any)["modelIds"].([]any), slug) {
								t.Errorf("picker sort omits %q", slug)
							}
						}
					}
				}
			}
			again, err := MergeAvailableModels(raw, custom)
			if err != nil {
				t.Fatal(err)
			}
			var repeated map[string]any
			if err := json.Unmarshal(again, &repeated); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(doc, repeated) {
				t.Error("catalogue merge is not idempotent")
			}
		})
	}
}

// TestModelBindingsResolvePlaceholderCollisions covers equal labels, shared
// slugs and a display-name hash collision between distinct models.
func TestModelBindingsResolvePlaceholderCollisions(t *testing.T) {
	custom := append(sharedProviderModels(),
		models.Model{Name: "gpt-5.4", DisplayName: "GPT-5.4"},
		models.Model{Name: "gpt-5.6-sol", DisplayName: "GPT-5.6 Sol"})
	custom[1].DisplayName = custom[0].DisplayName
	if Placeholder(custom[2]) != Placeholder(custom[3]) {
		t.Fatal("regression fixture no longer has a distinct-slug hash collision")
	}
	if Slug(custom[2]) == Slug(custom[3]) {
		t.Fatal("regression fixture slugs are not distinct")
	}
	bindings, err := bindModels(custom)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{Models: custom}}
	seen := map[string]bool{}
	bySlug := map[string]string{}
	for _, b := range bindings {
		if seen[b.placeholder] {
			t.Fatalf("duplicate slot %q", b.placeholder)
		}
		seen[b.placeholder] = true
		bySlug[b.slug] = b.placeholder
		got, ok := s.matchCustom(b.placeholder)
		if !ok || got.ProviderID != b.model.ProviderID || got.Name != b.model.Name {
			t.Errorf("slot %q routes to %s/%s, %v", b.placeholder, got.ProviderID, got.Name, ok)
		}
	}
	winner, loser := custom[2], custom[3]
	for i, j := 0, len(custom)-1; i < j; i, j = i+1, j-1 {
		custom[i], custom[j] = custom[j], custom[i]
	}
	reversed, err := bindModels(custom)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range reversed {
		if bySlug[b.slug] != b.placeholder {
			t.Errorf("order changed slot for %q", b.slug)
		}
	}
	if got := bySlug[Slug(winner)]; got != Placeholder(winner) {
		t.Errorf("unshared preferred slot changed to %q", got)
	}
	if got := bySlug[Slug(loser)]; got == Placeholder(loser) {
		t.Error("colliding model kept an occupied preferred slot")
	}
}

// TestModelBindingsFillEverySlot pins that the full 200-slot range is usable.
func TestModelBindingsFillEverySlot(t *testing.T) {
	custom := make([]models.Model, placeholderSpan)
	for i := range custom {
		custom[i] = models.Model{Name: fmt.Sprintf("model-%d", i)}
	}
	bindings, err := bindModels(custom)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool, len(bindings))
	for _, b := range bindings {
		if seen[b.placeholder] {
			t.Fatalf("duplicate slot %q", b.placeholder)
		}
		seen[b.placeholder] = true
	}
	if len(seen) != placeholderSpan {
		t.Fatalf("allocated %d slots, want %d", len(seen), placeholderSpan)
	}
}

// TestMatchCustomAcceptsDecoratedQualifiedIDs keeps variant suffixes bound to
// the advertised slug instead of the shared legacy one.
func TestMatchCustomAcceptsDecoratedQualifiedIDs(t *testing.T) {
	s := &Server{cfg: Config{Models: sharedProviderModels()}}
	for _, tc := range []struct{ requested, provider string }{
		{"custom-kakou-deepseek-v4.1-flash-high", "kakou"},
		{"hiyo-free-deepseek-v4.1-flash-low", "hiyo-free"},
	} {
		got, ok := s.matchCustom(tc.requested)
		if !ok || got.ProviderID != tc.provider {
			t.Errorf("decorated %q routed to %q, %v; want %q", tc.requested, got.ProviderID, ok, tc.provider)
		}
	}
}

// TestModelBindingsPreserveLegacyIDs keeps unambiguous ids and qualified routing.
func TestModelBindingsPreserveLegacyIDs(t *testing.T) {
	custom := sharedProviderModels()
	bindings, err := bindModels(custom[:1])
	if err != nil {
		t.Fatal(err)
	}
	if bindings[0].slug != Slug(custom[0]) || bindings[0].placeholder != Placeholder(custom[0]) {
		t.Fatal("unshared legacy identifiers changed")
	}
	s := &Server{cfg: Config{Models: custom}}
	for _, m := range custom {
		got, ok := s.matchCustom(m.ProviderID + "/" + m.Name)
		if !ok || got.ProviderID != m.ProviderID {
			t.Errorf("qualified reference selects %q, %v; want %q", got.ProviderID, ok, m.ProviderID)
		}
	}
	if _, ok := s.matchCustom(custom[0].Name); ok {
		t.Error("ambiguous bare id silently selected a provider")
	}
}

// TestModelBindingsPreserveReservedSlugs covers generated/legacy and normalization collisions.
func TestModelBindingsPreserveReservedSlugs(t *testing.T) {
	custom := []models.Model{
		{ProviderID: "a", Name: "x", ExternalModelName: "same"},
		{ProviderID: "b", Name: "x", ExternalModelName: "same"},
		{Name: "third", ExternalModelName: "a-x"},
		{ProviderID: "a-b", Name: "c", ExternalModelName: "other"},
		{ProviderID: "a", Name: "b-c", ExternalModelName: "another"},
	}
	bindings, err := bindModels(custom)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, binding := range bindings {
		if seen[binding.slug] {
			t.Errorf("duplicate slug %q", binding.slug)
		}
		seen[binding.slug] = true
		if binding.model.Name == "third" && binding.slug != "a-x" {
			t.Errorf("unique legacy slug changed to %q", binding.slug)
		}
	}
}

// TestMatchCustomPrefersCanonicalIDs keeps aliases from stealing canonical ids.
func TestMatchCustomPrefersCanonicalIDs(t *testing.T) {
	custom := []models.Model{
		{Name: "a", ProviderID: "first", Provider: "openai", ExternalModelName: "a"},
		{Name: "custom-a", ProviderID: "second", Provider: "openai", ExternalModelName: "custom-a"},
	}
	for _, models := range [][]models.Model{custom, {custom[1], custom[0]}} {
		s := &Server{cfg: Config{Models: models}}
		got, ok := s.matchCustom("custom-a")
		if !ok || got.ProviderID != "second" {
			t.Errorf("canonical id routed to %q, %v; want second", got.ProviderID, ok)
		}
	}
}

// TestModelBindingsRejectOverflow prevents silently reusing occupied slots.
func TestModelBindingsRejectOverflow(t *testing.T) {
	custom := make([]models.Model, placeholderSpan+1)
	for i := range custom {
		custom[i] = models.Model{Name: fmt.Sprintf("model-%d", i)}
	}
	if _, err := MergeAvailableModels(nil, custom); err == nil {
		t.Error("expected placeholder exhaustion error")
	}
}

// TestProviderModelRequestsReachSelectedEndpoint verifies the HTTP dispatch, not just lookup.
func TestProviderModelRequestsReachSelectedEndpoint(t *testing.T) {
	t.Setenv("OPENAGY_UNDOCUMENTED_MODELS", "off")
	custom := sharedProviderModels()
	calls := make(chan string, len(custom))
	for i := range custom {
		provider := custom[i].ProviderID
		endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			if request.Model != "deepseek-v4.1-flash" {
				t.Errorf("wire model = %q", request.Model)
			}
			calls <- provider
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}]}`)
		}))
		t.Cleanup(endpoint.Close)
		custom[i].APIURL = endpoint.URL
		custom[i].APIKey = "synthetic-test-key"
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("custom request incorrectly forwarded to upstream")
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer upstream.Close()
	s := newTestServer(t, upstream.URL, custom...)
	bindings, err := bindModels(custom)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bindings {
		resp := post(t, s, "/v1internal:generateContent", fmt.Sprintf(`{"model":%q,"request":{"contents":[{"role":"user","parts":[{"text":"ping"}]}]}}`, b.placeholder))
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("provider %q response = %d, %s, %v", b.model.ProviderID, resp.StatusCode, raw, err)
		}
		select {
		case got := <-calls:
			if got != b.model.ProviderID {
				t.Errorf("request reached %q, want %q", got, b.model.ProviderID)
			}
		default:
			t.Errorf("provider %q received no request", b.model.ProviderID)
		}
	}
}
