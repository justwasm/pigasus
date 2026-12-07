package agyproxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"unicode"

	"github.com/justwasm/pigasus/geminicode"
	"github.com/justwasm/pigasus/internal/features/models"
	"github.com/justwasm/pigasus/internal/features/models/catalog"
)

func ptrBool(b bool) *bool { return &b }

// UndocumentedGoogleModels returns verified hidden upstream Google models
// (such as Gemini 4 Hydrogen Sonar) that are served directly by CloudCode.
func UndocumentedGoogleModels() []models.Model {
	if !catalog.UndocumentedModelsEnabled() {
		return nil
	}
	return []models.Model{
		{
			Name:              "gemini-4-hydrogen-sonar",
			DisplayName:       "Gemini 4 Hydrogen (Sonar)",
			Provider:          "google",
			Type:              "cloudcode",
			ExternalModelName: "gemini-4-hydrogen-sonar",
			ContextWindow:     1048576,
			DefaultMaxTokens:  65536,
			SupportsThinking:  ptrBool(true),
			ReasoningEffort:   "high",
		},
		{
			Name:              "gemini-4-hydrogen-sonar-high",
			DisplayName:       "Gemini 4 Hydrogen (Sonar) (High)",
			Provider:          "google",
			Type:              "cloudcode",
			ExternalModelName: "gemini-4-hydrogen-sonar-high",
			ContextWindow:     1048576,
			DefaultMaxTokens:  65536,
			SupportsThinking:  ptrBool(true),
			ReasoningEffort:   "high",
		},
		{
			Name:              "gemini-4-hydrogen-sonar-medium",
			DisplayName:       "Gemini 4 Hydrogen (Sonar) (Medium)",
			Provider:          "google",
			Type:              "cloudcode",
			ExternalModelName: "gemini-4-hydrogen-sonar-medium",
			ContextWindow:     1048576,
			DefaultMaxTokens:  65536,
			SupportsThinking:  ptrBool(true),
			ReasoningEffort:   "medium",
		},
		{
			Name:              "gemini-4-hydrogen-sonar-low",
			DisplayName:       "Gemini 4 Hydrogen (Sonar) (Low)",
			Provider:          "google",
			Type:              "cloudcode",
			ExternalModelName: "gemini-4-hydrogen-sonar-low",
			ContextWindow:     1048576,
			DefaultMaxTokens:  65536,
			SupportsThinking:  ptrBool(true),
			ReasoningEffort:   "low",
		},
		{
			Name:              "gemini-4-hydrogen-sonar-xhigh",
			DisplayName:       "Gemini 4 Hydrogen (Sonar) (XHigh)",
			Provider:          "google",
			Type:              "cloudcode",
			ExternalModelName: "gemini-4-hydrogen-sonar-xhigh",
			ContextWindow:     1048576,
			DefaultMaxTokens:  65536,
			SupportsThinking:  ptrBool(true),
			ReasoningEffort:   "high",
		},
	}
}

func appendUniqueModel(list []models.Model, m models.Model) []models.Model {
	for _, existing := range list {
		if strings.EqualFold(existing.Name, m.Name) || strings.EqualFold(existing.DisplayName, m.DisplayName) {
			return list
		}
	}
	return append(list, m)
}

// placeholderBase / placeholderSpan mirror the reference implementation
// (kelvinzer0/antigravity-cli `generateModelPlaceholderId`): custom models are
// advertised as MODEL_PLACEHOLDER_M400..M599 so agy's own model table treats
// them as agent slots it knows how to route.
const (
	placeholderBase = 400
	placeholderSpan = 200
)

// IsGoogleModel reports whether m belongs to a Google provider (CloudCode, Gemini, Vertex AI).
func IsGoogleModel(m models.Model) bool {
	p := strings.ToLower(strings.TrimSpace(m.Provider))
	t := strings.ToLower(strings.TrimSpace(m.Type))
	pid := strings.ToLower(strings.TrimSpace(m.ProviderID))
	if p == "google" || p == "cloudcode" || t == "google" || t == "cloudcode" {
		return true
	}
	if pid == "google" || pid == "google-antigravity" || pid == "antigravity" || pid == "gemini" || pid == "vertexai" {
		return true
	}
	if strings.Contains(strings.ToLower(m.APIURL), "googleapis.com") {
		return true
	}
	return false
}

// FilterGoogleModels returns only the models that belong to the Google provider.
func FilterGoogleModels(list []models.Model) []models.Model {
	var out []models.Model
	for _, m := range list {
		if IsGoogleModel(m) {
			out = append(out, m)
		}
	}
	return out
}

// Slug returns the legacy catalogue id derived from the upstream model name.
// bindModels qualifies colliding ids with the provider and registry handle.
func Slug(m models.Model) string {
	src := strings.TrimSpace(m.ExternalModelName)
	if src == "" {
		src = m.Name
	}
	src = strings.TrimPrefix(src, "models/")
	var b strings.Builder
	lastDash := false
	for _, r := range src {
		// A dot is kept: the catalogue's own ids carry one
		// ("gemini-3.8-flash-high"), so a custom model whose upstream id
		// is dotted should read the same way. "MiniMax-M3.1-Flash" slugs
		// to "minimax-m3.1-flash", not to a dash-spelled variant.
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' {
			b.WriteRune(unicode.ToLower(r))
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	res := strings.Trim(b.String(), "-.")
	if res == "" {
		return "model"
	}
	return res
}

// Placeholder returns "MODEL_PLACEHOLDER_M<N>" for a model, N in 400..599,
// derived from djb2(lower(display_name || name)).
func Placeholder(m models.Model) string {
	return fmt.Sprintf("MODEL_PLACEHOLDER_M%d", placeholderBase+djb2(displayName(m))%placeholderSpan)
}

// modelBinding keeps catalogue identifiers and request routing on the same allocation.
type modelBinding struct {
	model       models.Model
	slug        string
	placeholder string
}

// bindingKey breaks ties between equal hashes and equal slugs. It never
// depends on catalogue order, so the same configuration always allocates the
// same identifiers, whatever order the registry file lists.
func bindingKey(m models.Model) string {
	qualified := m
	qualified.ExternalModelName = qualified.QualifiedName()
	return strings.Join([]string{
		Slug(qualified), Slug(m), m.ProviderID, m.Name, m.ExternalModelName, m.DisplayName,
	}, "\x00")
}

// bindModels allocates one catalogue id and one placeholder per configured
// model. An id used by exactly one model survives verbatim. The display-name
// hash supplies the preferred slot; only models whose preference collides are
// relocated, and the winner is chosen by bindingKey so that reordering the
// registry cannot move a model to a different slot.
func bindModels(custom []models.Model) ([]modelBinding, error) {
	if len(custom) > placeholderSpan {
		return nil, fmt.Errorf("custom model catalogue has %d models, only %d placeholder slots available", len(custom), placeholderSpan)
	}
	bindings := make([]modelBinding, len(custom))
	for i, m := range custom {
		bindings[i].model = m
	}

	counts := make(map[string]int, len(custom))
	for _, m := range custom {
		counts[Slug(m)]++
	}
	taken := make(map[string]bool, len(custom))
	conflicts := make([]int, 0, len(custom))
	for i, m := range custom {
		if counts[Slug(m)] == 1 {
			bindings[i].slug = Slug(m)
			taken[bindings[i].slug] = true
			continue
		}
		conflicts = append(conflicts, i)
	}
	sort.SliceStable(conflicts, func(i, j int) bool {
		return bindingKey(bindings[conflicts[i]].model) < bindingKey(bindings[conflicts[j]].model)
	})
	for _, i := range conflicts {
		qualified := bindings[i].model
		qualified.ExternalModelName = qualified.QualifiedName()
		base := Slug(qualified)
		slug := base
		for suffix := 2; taken[slug]; suffix++ {
			slug = fmt.Sprintf("%s-%d", base, suffix)
		}
		bindings[i].slug = slug
		taken[slug] = true
	}

	groups := make(map[string][]int, len(custom))
	for i := range bindings {
		preferred := Placeholder(bindings[i].model)
		groups[preferred] = append(groups[preferred], i)
	}
	displaced := make([]int, 0, len(custom))
	for preferred, members := range groups {
		sort.SliceStable(members, func(i, j int) bool {
			return bindingKey(bindings[members[i]].model) < bindingKey(bindings[members[j]].model)
		})
		bindings[members[0]].placeholder = preferred
		displaced = append(displaced, members[1:]...)
	}
	sort.SliceStable(displaced, func(i, j int) bool {
		return bindingKey(bindings[displaced[i]].model) < bindingKey(bindings[displaced[j]].model)
	})
	next := placeholderBase
	for _, i := range displaced {
		assigned := false
		for next < placeholderBase+placeholderSpan {
			candidate := fmt.Sprintf("MODEL_PLACEHOLDER_M%d", next)
			next++
			if groups[candidate] == nil {
				bindings[i].placeholder = candidate
				groups[candidate] = []int{i}
				assigned = true
				break
			}
		}
		if !assigned {
			return nil, fmt.Errorf("custom model %q has no free placeholder slot", bindings[i].model.QualifiedName())
		}
	}

	seenSlots := make(map[string]bool, len(bindings))
	seenSlugs := make(map[string]bool, len(bindings))
	for _, binding := range bindings {
		if binding.slug == "" || binding.placeholder == "" || seenSlots[binding.placeholder] || seenSlugs[binding.slug] {
			return nil, fmt.Errorf("custom model catalogue has duplicate routing identifiers")
		}
		seenSlots[binding.placeholder] = true
		seenSlugs[binding.slug] = true
	}
	return bindings, nil
}

// displayName is what agy shows and what the placeholder hash is built from.
func displayName(m models.Model) string {
	if s := strings.TrimSpace(m.DisplayName); s != "" {
		return s
	}
	if s := strings.TrimSpace(m.Name); s != "" {
		return s
	}
	return "custom-model"
}

// djb2 is the classic Bernstein hash, kept in uint32 so it matches the
// JavaScript reference bit-for-bit.
func djb2(s string) uint32 {
	var h uint32 = 5381
	for _, r := range strings.ToLower(s) {
		h = h*33 + uint32(r)
	}
	return h
}

// modelEntry is the `models[]` element that advertises one custom model in the
// array-shaped variant of fetchAvailableModels (see the contract).
func modelEntry(m models.Model, placeholder string) map[string]any {
	limit := m.ContextWindow
	if limit <= 0 {
		limit = 1048576
	}
	return map[string]any{
		"name":                       "models/" + placeholder,
		"version":                    "1.0",
		"displayName":                displayName(m),
		"description":                modelDescription(m),
		"inputTokenLimit":            limit,
		"outputTokenLimit":           8192,
		"supportedGenerationMethods": []any{"generateContent", "countTokens"},
		"temperature":                0.7,
		"topP":                       0.9,
		"topK":                       40,
	}
}

// capabilityEntry is the `models` map value that advertises one custom model in
// the shape agy 1.4.2 actually receives from `fetchAvailableModels`: a map
// keyed by model id, where each value carries a `model` placeholder plus
// capability flags.
//
// This is load-bearing, not cosmetic. With an array-shaped entry in that map,
// `agy models` lists the custom model but `agy --model <slug>` fails with
// "plan model not specified; you must specify a valid model", because no
// placeholder id was advertised where agy looks for it (measured, cycle 274).
func capabilityEntry(m models.Model) map[string]any {
	return capabilityEntryWithPlaceholder(m, Placeholder(m))
}

// capabilityEntryWithPlaceholder advertises the slot allocated for this catalogue.
func capabilityEntryWithPlaceholder(m models.Model, placeholder string) map[string]any {
	limit := m.ContextWindow
	if limit <= 0 {
		limit = 1048576
	}
	reserve := m.DefaultMaxTokens
	if reserve <= 0 {
		reserve = 8192
	}
	if reserve >= limit {
		reserve = limit / 4
		if reserve == 0 {
			reserve = 1
		}
	}
	apiProvider := "API_PROVIDER_GOOGLE_GEMINI"
	modelProvider := "MODEL_PROVIDER_GOOGLE"
	if !IsGoogleModel(m) && m.Provider != "" {
		apiProvider = m.Provider
		modelProvider = m.Provider
	}
	ckptConfig := map[string]any{
		"strategy":                        "CHECKPOINT_STRATEGY_SAME_MODEL",
		"max_token_limit":                 fmt.Sprintf("%d", limit),
		"token_threshold":                 "50000",
		"max_overhead_ratio":              "0.15",
		"moving_window_size":              "1",
		"enabled":                         true,
		"max_output_tokens":               fmt.Sprintf("%d", reserve),
		"checkpoint_model":                placeholder,
		"use_last_planner_model":          true,
		"is_sync":                         true,
		"max_user_requests":               10,
		"include_last_user_message":       true,
		"include_conversation_log":        false,
		"include_running_task_snapshots":  true,
		"include_subagent_snapshots":      true,
		"include_artifact_snapshots":      true,
		"session_summary_prompt_override": "",
		"use_model_reported_token_count":  true,
	}
	ckptBytes, _ := json.Marshal(ckptConfig)

	supportsImages := IsGoogleModel(m)
	supportsVideo := IsGoogleModel(m)
	supportsThinking := m.SupportsThinking != nil && *m.SupportsThinking
	minThinkingBudget := 0
	if supportsThinking {
		minThinkingBudget = 32
	}

	return map[string]any{
		"displayName":                displayName(m),
		"description":                modelDescription(m),
		"version":                    "1.0",
		"recommended":                true,
		"maxTokens":                  limit,
		"maxOutputTokens":            reserve,
		"inputTokenLimit":            limit,
		"outputTokenLimit":           reserve,
		"model":                      placeholder,
		"apiProvider":                apiProvider,
		"modelProvider":              modelProvider,
		"tokenizerType":              "LLAMA_WITH_SPECIAL",
		"supportsImages":             supportsImages,
		"supportsVideo":              supportsVideo,
		"supportsThinking":           supportsThinking,
		"minThinkingBudget":          minThinkingBudget,
		"supportedGenerationMethods": []any{"generateContent", "countTokens"},
		"temperature":                0.7,
		"topP":                       0.9,
		"topK":                       40,
		"modelExperiments": map[string]any{
			"experiments": map[string]any{
				"CASCADE_USE_EXPERIMENT_CHECKPOINTER": map[string]any{
					"stringValue": string(ckptBytes),
				},
			},
		},
	}
}

func modelDescription(m models.Model) string {
	if s := strings.TrimSpace(m.DisplayName); s != "" {
		return s
	}
	if s := strings.TrimSpace(m.Name); s != "" {
		return s
	}
	return "model"
}

// bindingIDs returns every id that refers to the allocated catalogue identity.
// Only the allocated slug appears here, never a bare legacy slug that another
// provider shares, so a decorated request resolves against the advertised id.
func bindingIDs(binding modelBinding) []string {
	ph := strings.ToLower(binding.placeholder)
	sl := strings.ToLower(binding.slug)
	ids := []string{ph, "models/" + ph, sl, "custom-" + sl}
	for _, extra := range []string{
		binding.model.QualifiedName(),
		binding.model.Name,
		binding.model.ExternalModelName,
		binding.model.DisplayName,
	} {
		if s := strings.ToLower(strings.TrimSpace(extra)); s != "" {
			ids = append(ids, s)
		}
	}
	return ids
}

// matchesBindingID is the strict half of the fuzzy matcher: no substring rule.
func matchesBindingID(requested string, binding modelBinding) bool {
	want := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(requested)), "models/")
	if want == "" {
		return false
	}
	for _, id := range bindingIDs(binding) {
		if want == strings.TrimPrefix(id, "models/") {
			return true
		}
	}
	return false
}

// uniqueBinding reports the sole binding a predicate accepts. The count is
// returned so an ambiguous reference can be refused instead of routed to
// whichever provider happened to be listed first.
func uniqueBinding(bindings []modelBinding, match func(modelBinding) bool) (models.Model, int) {
	var selected models.Model
	count := 0
	for _, binding := range bindings {
		if match(binding) {
			selected = binding.model
			count++
		}
	}
	return selected, count
}

// matchCustom returns the configured model that a request refers to.
//
// The catalogue ids are checked exactly, in order: allocated placeholder,
// canonical slug, provider-qualified name, then the legacy `custom-` alias.
// Fuzzy matching comes last and only when exactly one model accepts the
// request. Two MiniMax models share a prefix — the slug of one contains the
// slug of the other ("custom-minimax-m3" is a substring of
// "custom-minimax-m3.1-flash") — so the exact passes must run first, or the
// shorter model would swallow the longer one's requests.
func (s *Server) matchCustom(requested string) (models.Model, bool) {
	mods := s.models()
	bindings, err := bindModels(mods)
	if err != nil {
		s.logf("custom model catalogue: %v", err)
		return models.Model{}, false
	}
	want := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(requested)), "models/")
	for _, binding := range bindings {
		qualified := strings.ToLower(binding.model.QualifiedName())
		if want == strings.ToLower(binding.placeholder) || want == binding.slug || want == qualified {
			return binding.model, true
		}
	}
	for _, binding := range bindings {
		if want == "custom-"+binding.slug {
			return binding.model, true
		}
	}
	if selected, count := uniqueBinding(bindings, func(b modelBinding) bool {
		return matchesBindingID(want, b)
	}); count > 0 {
		return selected, count == 1
	}
	if selected, count := uniqueBinding(bindings, func(b modelBinding) bool {
		return len(b.slug) >= 4 && strings.Contains(want, b.slug)
	}); count > 0 {
		return selected, count == 1
	}
	return models.Model{}, false
}

// MergeAvailableModels injects every custom model into an upstream
// fetchAvailableModels body and appends their slugs to every
// agentModelSorts[].groups[].modelIds. It is idempotent: running it on its own
// output changes nothing. Upstream models are never dropped.
func MergeAvailableModels(upstream []byte, custom []models.Model) ([]byte, error) {
	doc := map[string]any{}
	if len(upstream) > 0 {
		if err := json.Unmarshal(upstream, &doc); err != nil {
			return nil, fmt.Errorf("parse upstream models: %w", err)
		}
	}
	if err := MergeAvailableModelsDoc(doc, custom); err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

// MergeAvailableModelsDoc is the in-place form. It accepts both shapes agy has
// seen from Google: `models` as an array of {name: "models/…"} objects, and
// `models` as a map keyed by slug.
func MergeAvailableModelsDoc(doc map[string]any, custom []models.Model) error {
	if doc == nil {
		return nil
	}
	bindings, err := bindModels(custom)
	if err != nil {
		return err
	}
	slugs := make([]string, 0, len(bindings))
	entries := make([]any, 0, len(bindings))
	caps := make([]any, 0, len(bindings))
	for _, binding := range bindings {
		slugs = append(slugs, binding.slug)
		entries = append(entries, modelEntry(binding.model, binding.placeholder))
		caps = append(caps, capabilityEntryWithPlaceholder(binding.model, binding.placeholder))
	}

	mergeModelsField(doc, slugs, entries, caps, len(bindings))
	if len(slugs) > 0 {
		mergeAgentModelSorts(doc, slugs)
	}
	return nil
}

func mergeModelsField(doc map[string]any, slugs []string, entries, caps []any, customLen int) {
	switch existing := doc["models"].(type) {
	case []any:
		seen := map[string]bool{}
		for _, e := range existing {
			if obj, ok := e.(map[string]any); ok {
				if name, ok := obj["name"].(string); ok {
					seen[strings.ToLower(name)] = true
				}
			}
		}
		for _, e := range entries {
			name := strings.ToLower(e.(map[string]any)["name"].(string))
			if seen[name] {
				continue
			}
			seen[name] = true
			existing = append([]any{e}, existing...)
		}
		doc["models"] = existing
	case map[string]any:
		for i := 0; i < customLen; i++ {
			slug := slugs[i]
			if _, ok := existing[slug]; !ok {
				existing[slug] = caps[i]
			}
		}
		doc["models"] = existing
	default:
		bySlug := make(map[string]any, customLen)
		for i := 0; i < customLen; i++ {
			bySlug[slugs[i]] = caps[i]
		}
		doc["models"] = bySlug
	}
}

func mergeAgentModelSorts(doc map[string]any, slugs []string) {
	sorts, ok := doc["agentModelSorts"].([]any)
	if !ok || len(sorts) == 0 {
		doc["agentModelSorts"] = []any{map[string]any{
			"groups": []any{map[string]any{"modelIds": toAnySlice(slugs)}},
		}}
		return
	}
	for _, s := range sorts {
		sort, ok := s.(map[string]any)
		if !ok {
			continue
		}
		groups, ok := sort["groups"].([]any)
		if !ok {
			continue
		}
		for _, g := range groups {
			group, ok := g.(map[string]any)
			if !ok {
				continue
			}
			ids, _ := group["modelIds"].([]any)
			for _, slug := range slugs {
				if !containsString(ids, slug) {
					ids = append(ids, slug)
				}
			}
			group["modelIds"] = ids
		}
	}
}

func toAnySlice(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

func containsString(hay []any, needle string) bool {
	for _, v := range hay {
		if s, ok := v.(string); ok && strings.EqualFold(s, needle) {
			return true
		}
	}
	return false
}

// ---- handlers ----------------------------------------------------------

// hasUpstreamCatalog reports whether raw is a model catalogue the vendor
// binary can use. `{}`, an empty models map, a bare error object and a
// truncated body all fail: merging custom models into one of those would
// produce a 200 that drops every upstream model id, and agy then answers
// "unknown model key MODEL_PLACEHOLDER_M318: model not found" on the next
// turn.
func hasUpstreamCatalog(raw []byte) bool {
	if len(bytes.TrimSpace(raw)) == 0 {
		return false
	}
	doc := map[string]any{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false
	}
	switch models := doc["models"].(type) {
	case []any:
		return len(models) > 0
	case map[string]any:
		return len(models) > 0
	}
	return false
}

// rememberUpstreamModels keeps a successful catalogue for the life of the
// proxy process. The body is copied: the caller's read buffer is not
// retained.
func (s *Server) rememberUpstreamModels(raw []byte) {
	if s == nil {
		return
	}
	s.modelsMu.Lock()
	s.cachedModels = append([]byte(nil), raw...)
	s.modelsMu.Unlock()
}

// lastGoodUpstreamModels returns the remembered catalogue, if any.
func (s *Server) lastGoodUpstreamModels() []byte {
	if s == nil {
		return nil
	}
	s.modelsMu.RLock()
	defer s.modelsMu.RUnlock()
	return append([]byte(nil), s.cachedModels...)
}

// handleFetchAvailableModels forwards the RPC, then merges the custom models
// into the reply.
//
// A failed refresh must never answer with a catalogue that carries only the
// custom models: the vendor binary treats the reply as its model table, so
// every upstream id it does not see disappears, and the next turn fails with
// "unknown model key MODEL_PLACEHOLDER_M318: model not found" until a later
// refresh succeeds. When upstream is unreachable, truncated, non-2xx or
// empty, the last good catalogue is served instead; only a proxy that has
// never seen a success falls back to custom models alone. The upstream status
// is echoed in a response header so `pigasus proxy doctor` and the capture
// files can show what happened.
func (s *Server) handleFetchAvailableModels(w http.ResponseWriter, r *http.Request, body []byte) {
	mods := s.models()
	if len(mods) == 0 {
		s.passthrough(w, r, body)
		return
	}
	raw, status, cause := s.fetchUpstreamCatalogue(r, body)
	if cause == nil {
		if merged, mergeErr := MergeAvailableModels(raw, mods); mergeErr == nil {
			s.rememberUpstreamModels(raw)
			writeMergedResponse(w, merged, fmt.Sprintf("%d", status))
			return
		} else {
			cause = mergeErr
		}
	}
	if cached := s.lastGoodUpstreamModels(); len(cached) > 0 {
		if merged, mergeErr := MergeAvailableModels(cached, mods); mergeErr == nil {
			s.logf("fetchAvailableModels: serving last good catalogue (%v)", cause)
			writeMergedResponse(w, merged, "cached")
			return
		}
	}
	s.writeMergedModels(w, nil, mods, cause)
}

// fetchUpstreamCatalogue performs the upstream call and returns its body only
// when it is a usable catalogue. An empty body, a truncated read and a JSON
// error object all report a cause instead.
func (s *Server) fetchUpstreamCatalogue(r *http.Request, body []byte) ([]byte, int, error) {
	req, err := s.upstreamRequest(r, body)
	if err != nil {
		return nil, 0, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("upstream request: %w", err)
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if readErr != nil {
		return nil, resp.StatusCode, fmt.Errorf("read upstream: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("upstream HTTP %d", resp.StatusCode)
	}
	if !hasUpstreamCatalog(raw) {
		return nil, resp.StatusCode, errors.New("upstream body carries no model catalogue")
	}
	return raw, resp.StatusCode, nil
}

// writeMergedResponse answers a fetchAvailableModels with a catalogue and the
// header that records where it came from ("200", "cached" or "error").
func writeMergedResponse(w http.ResponseWriter, merged []byte, upstreamStatus string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Openagy-Upstream-Status", upstreamStatus)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(merged)
}

func (s *Server) writeMergedModels(w http.ResponseWriter, upstream []byte, mods []models.Model, cause error) {
	merged, err := MergeAvailableModels(upstream, mods)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream models unavailable: "+err.Error())
		return
	}
	writeMergedResponse(w, merged, "error")
	if cause != nil {
		s.logf("fetchAvailableModels: serving custom models only (%v)", cause)
	}
}

// handleCountTokens answers locally for custom models. agy calls it before a
// turn; forwarding a placeholder model to Google would 404 and abort the turn
// before our translator ever runs. The estimate is ~4 chars/token, which is
// only used for display and window checks.
func (s *Server) handleCountTokens(w http.ResponseWriter, inner *geminicode.GenerateContentRequest) {
	chars := len(inner.SystemText())
	for _, c := range inner.Contents {
		for _, p := range c.Parts {
			chars += len(p.Text)
			if p.FunctionCall != nil {
				if b, err := json.Marshal(p.FunctionCall.Args); err == nil {
					chars += len(b)
				}
			}
			if p.FunctionResponse != nil {
				if b, err := json.Marshal(p.FunctionResponse.Response); err == nil {
					chars += len(b)
				}
			}
		}
	}
	tokens := chars / 4
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"totalTokens": tokens})
}
