// Package modelctx holds the reference's per-model context limit and the
// token reserve it holds back for the next step.
//
// # Where the numbers come from
//
// 【一手】 Two sources, in the order the clone consults them:
//
//  1. The binary's own cascade catalogue — the model_profiles.json agy
//     1.4.7 embeds at file offset 0x9a0f20a. It carries one
//     CASCADE_USE_EXPERIMENT_CHECKPOINTER payload per model family, the
//     alias map that folds the model ids onto those families, and the
//     per-profile variant payloads. See profiles_1.4.7.go; the document
//     itself is committed at testdata/model_profiles_1.4.7.json.
//
//  2. The server's own model catalogue, captured at agy 1.4.4 by a live
//     probe of fetchAvailableModels
//     (docs/cycles/model-catalogue-argon-gate/fetchAvailableModels_1.4.4.json).
//     Every entry carries the model's own maxTokens (its input context
//     limit), its maxOutputTokens, and — for the models that carry one —
//     the checkpoint experiment payload naming max_token_limit and
//     max_output_tokens.
//
// The clone never calls fetchAvailableModels at runtime — `agy models`
// prints a static catalogue — so the capture is a mirror, and the
// catalogue table below is its reduced form.
//
// # The reference's effective limit
//
// 【反编译】 cortex/chatconverters.(*TrajectoryChatConverter).TrajectoryToChatMessages
// computes the conversion limit as
//
//	tokenLimit = model.input_token_limit            (the model's own limit)
//	if checkpointConfig.enabled && checkpointConfig.max_token_limit != 0:
//	    tokenLimit = min(tokenLimit, checkpointConfig.max_token_limit)
//
// and cortex/utils.GetCheckpointConfig clamps the experiment-provided limit to
// at most 256000 (and the output cap to at most 16384). So the effective
// context limit of a model is
//
//	min(model input limit, checkpoint max_token_limit)
//
// which is what ContextWindow below holds.
//
// # The reference's reserve
//
// The same conversion errors out when the base context plus the most recent
// step would exceed the limit. The binary's own error text spells the
// arithmetic out:
//
//	the most recent step (%s) could not fit in the available context limit:
//	  Total attempted tokens: ~%d (exceeding cascade_config.checkpoint_config.max_token_limit (%d))
//	    - Base context: ~%d tokens (instructions: ~%d, tool definitions: ~%d)
//	    - Most recent step: ~%d tokens (text: %d, image: %d)
//
// The reference holds the checkpoint's `max_output_tokens` back so the next
// step has room to answer. That number is 16384 for every model with a
// checkpoint experiment except gpt-oss-120b-medium (8192) — and 16384 is
// PiG's own default reserve, so the clone's rule
//
//	contextTokens > contextWindow - reserveTokens
//
// is the same comparison the reference makes, once the window is the
// reference's effective limit and the reserve is its max_output_tokens.
//
// # The fallback
//
// A model the clone cannot name (an unknown --model, a registry entry the
// server never advertised) has no captured limit. DefaultContextWindow keeps
// the historical 200 K stand-in for that case; the reference's own fallback
// is the model's input limit, which the clone cannot see.
//
// # The configured models
//
// A model the user configured is not in the captured catalogue at all — the
// server never advertised it. Its two numbers come from the user's provider
// configuration instead: context_window is the model's input limit and
// default_max_tokens its output cap, which is the same pair the reference's
// catalogue carries and the same pair its checkpoint experiment reduces to.
package modelctx

import (
	"os"
	"strconv"
	"strings"

	"github.com/justwasm/pigasus/internal/features/models"
	"github.com/justwasm/pigasus/internal/features/models/catalog"
)

const (
	// DefaultContextWindow is the window used for a model the clone has no
	// captured limit for. It is the historical stand-in, not a reference
	// measurement — the reference's fallback is the model's own input limit,
	// which the clone cannot observe because it never calls
	// fetchAvailableModels at runtime.
	DefaultContextWindow = 200_000

	// DefaultReserveTokens is the reserve used for a model with no captured
	// checkpoint output cap. 16384 is the reference's canonical checkpoint
	// max_output_tokens and PiG's own default reserve.
	DefaultReserveTokens = 16_384
)

// Limit is one model's context budget: the window the context is measured
// against, and the reserve held back for the next step.
type Limit struct {
	// ContextWindow is the effective context limit, in tokens.
	ContextWindow int
	// ReserveTokens is the number of tokens held back for the next step's
	// output.
	ReserveTokens int
}

// catalogue is the 1.4.4 capture, reduced to the fields the clone needs.
//
// The key is the catalogue id the server advertises; the comment gives the
// internal model name — the enum the binary's own alias map folds onto a
// cascade profile.
//
//	inputLimit — the catalogue's maxTokens, the model's own context limit
//	outputCap  — the catalogue's maxOutputTokens
//	ckptLimit  — the checkpoint experiment's max_token_limit (0 = no experiment)
//	ckptOutput — the checkpoint experiment's max_output_tokens
//	reserve    — overrides the derived reserve when it is not zero
type catalogueEntry struct {
	enum       string
	inputLimit int
	outputCap  int
	ckptLimit  int
	ckptOutput int
	reserve    int
}

// limit returns the row's 1.4.4 budget: the window is the smaller of the
// model's own input limit and the checkpoint experiment's limit, and the
// reserve is the checkpoint's output cap — the catalogue's own output cap
// for a model that carries no experiment.
func (e catalogueEntry) limit() Limit {
	window := e.inputLimit
	if e.ckptLimit > 0 && e.ckptLimit < window {
		window = e.ckptLimit
	}
	reserve := e.ckptOutput
	if e.ckptLimit == 0 {
		reserve = e.outputCap
	}
	if e.reserve > 0 {
		reserve = e.reserve
	}
	return Limit{ContextWindow: window, ReserveTokens: reserve}
}

// catalogue is the captured catalogue, one row per model the reference
// advertises.
//
//	window = min(inputLimit, ckptLimit)
//	reserve = ckptOutput, else outputCap
var catalogue = map[string]catalogueEntry{
	// --- the models the reference lets the CLI select ---

	// The captured Hydrogen family is MODEL_PLACEHOLDER_M529, with input
	// 1048576 / output 262144 (devutils/tuialign/fixtures/models.json).
	// Its M432 alias in model_profiles_1.5.25.json supplies the current
	// 512000 / 32768 checkpoint budget; all reasoning tiers share it.
	"gemini-4-hydrogen":        {enum: "MODEL_PLACEHOLDER_M529", inputLimit: 1_048_576, outputCap: 262_144},
	"gemini-4-hydrogen-low":    {enum: "MODEL_PLACEHOLDER_M529", inputLimit: 1_048_576, outputCap: 262_144},
	"gemini-4-hydrogen-medium": {enum: "MODEL_PLACEHOLDER_M529", inputLimit: 1_048_576, outputCap: 262_144},
	"gemini-4-hydrogen-high":   {enum: "MODEL_PLACEHOLDER_M529", inputLimit: 1_048_576, outputCap: 262_144},
	"gemini-4-hydrogen-xhigh":  {enum: "MODEL_PLACEHOLDER_M529", inputLimit: 1_048_576, outputCap: 262_144},

	// MODEL_PLACEHOLDER_M322 — maxTokens 1048576, max_output 65536,
	// checkpoint limit 256000 / output 32768. All three 3.8 Flash tiers fold
	// onto it in the 1.5.21 document; M318/M319/M320 are gone.
	"gemini-3.8-flash-high":   {enum: "MODEL_PLACEHOLDER_M322", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 32_768},
	"gemini-3.8-flash-medium": {enum: "MODEL_PLACEHOLDER_M322", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 32_768},
	"gemini-3.8-flash-low":    {enum: "MODEL_PLACEHOLDER_M322", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 32_768},
	// MODEL_PLACEHOLDER_M400 — the family M35's ids fold onto now: checkpoint
	// limit 256000 / output 32768. (The 840 000-token claude-1m_840k variant
	// is a separate payload the document carries; it is not what these ids
	// resolve to.) M35 and M26 retired at 1.5.21.
	"claude-sonnet-4-6": {enum: "MODEL_PLACEHOLDER_M400", inputLimit: 250_000, outputCap: 64_000, ckptLimit: 256_000, ckptOutput: 32_768},
	// MODEL_PLACEHOLDER_M420 — the family M417's aliases moved onto:
	// checkpoint limit 512000 / output 32768.
	"claude-opus-4-6-thinking": {enum: "MODEL_PLACEHOLDER_M420", inputLimit: 250_000, outputCap: 64_000, ckptLimit: 512_000, ckptOutput: 32_768},
	// The GPT-OSS 120B medium alias is gone from 1.5.21's alias map.
	"gpt-oss-120b":        {enum: "MODEL_OPENAI_GPT_OSS_120B_MEDIUM", inputLimit: 131_072, outputCap: 32_768, ckptLimit: 80_000, ckptOutput: 8_192},
	"gpt-oss-120b-medium": {enum: "MODEL_OPENAI_GPT_OSS_120B_MEDIUM", inputLimit: 131_072, outputCap: 32_768, ckptLimit: 80_000, ckptOutput: 8_192},

	// --- advertised but not selectable (the reference's own validator
	// refuses them; kept so the table stays the captured catalogue) ---

	// MODEL_GOOGLE_GEMINI_2_5_FLASH — checkpoint limit 128000.
	"gemini-2.5-flash": {enum: "MODEL_GOOGLE_GEMINI_2_5_FLASH", inputLimit: 1_048_576, outputCap: 65_535, ckptLimit: 128_000, ckptOutput: 16_384},
	// MODEL_GOOGLE_GEMINI_2_5_FLASH_LITE — checkpoint limit 128000.
	"gemini-2.5-flash-lite": {enum: "MODEL_GOOGLE_GEMINI_2_5_FLASH_LITE", inputLimit: 1_048_576, outputCap: 65_535, ckptLimit: 128_000, ckptOutput: 16_384},
	// MODEL_GOOGLE_GEMINI_2_5_FLASH_THINKING — checkpoint limit 128000.
	"gemini-2.5-flash-thinking": {enum: "MODEL_GOOGLE_GEMINI_2_5_FLASH_THINKING", inputLimit: 1_048_576, outputCap: 65_535, ckptLimit: 128_000, ckptOutput: 16_384},
	// MODEL_GOOGLE_GEMINI_2_5_PRO — checkpoint limit 128000.
	"gemini-2.5-pro": {enum: "MODEL_GOOGLE_GEMINI_2_5_PRO", inputLimit: 1_048_576, outputCap: 65_535, ckptLimit: 128_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M18 — checkpoint limit 128000.
	"gemini-3-flash": {enum: "MODEL_PLACEHOLDER_M18", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 128_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M84 — checkpoint limit 256000.
	"gemini-3-flash-agent": {enum: "MODEL_PLACEHOLDER_M84", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M50 — checkpoint limit 128000.
	"gemini-3.1-flash-lite": {enum: "MODEL_PLACEHOLDER_M50", inputLimit: 1_048_576, outputCap: 65_535, ckptLimit: 128_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M187 — checkpoint limit 256000.
	"gemini-3.5-flash-extra-low": {enum: "MODEL_PLACEHOLDER_M187", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M198 — checkpoint limit 128000.
	"gemini-3.5-flash-lite": {enum: "MODEL_PLACEHOLDER_M198", inputLimit: 1_048_576, outputCap: 65_535, ckptLimit: 128_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M20 — checkpoint limit 256000.
	"gemini-3.5-flash-low": {enum: "MODEL_PLACEHOLDER_M20", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M322 — checkpoint limit 256000.
	"gemini-3.8-flash-tiered": {enum: "MODEL_PLACEHOLDER_M322", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	// MODEL_PLACEHOLDER_M420 — M421 lost its alias in 1.5.21 and its
	// siblings fold onto M420 now: checkpoint limit 512000 / output 32768.
	"gemini-4-argon-disabled": {enum: "MODEL_PLACEHOLDER_M420", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 512_000, ckptOutput: 32_768},
	// MODEL_PLACEHOLDER_M4_HYDROGEN_SONAR — inputLimit 1048576, outputCap 65536.
	"gemini-4-hydrogen-sonar":        {enum: "MODEL_PLACEHOLDER_M4_HYDROGEN_SONAR", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	"gemini-4-hydrogen-sonar-low":    {enum: "MODEL_PLACEHOLDER_M4_HYDROGEN_SONAR", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	"gemini-4-hydrogen-sonar-medium": {enum: "MODEL_PLACEHOLDER_M4_HYDROGEN_SONAR", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	"gemini-4-hydrogen-sonar-high":   {enum: "MODEL_PLACEHOLDER_M4_HYDROGEN_SONAR", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},
	"gemini-4-hydrogen-sonar-xhigh":  {enum: "MODEL_PLACEHOLDER_M4_HYDROGEN_SONAR", inputLimit: 1_048_576, outputCap: 65_536, ckptLimit: 256_000, ckptOutput: 16_384},

	// --- models with no checkpoint experiment: the window is the model's
	// own input limit and the reserve its own output cap ---

	// MODEL_PLACEHOLDER_M21 — maxTokens 65536, max_output 65536. The
	// catalogue's own output cap would leave no room in a 65536-token
	// window, so the clone holds back half of it. 【推测】 The reference
	// has no checkpoint experiment for this model and therefore holds
	// nothing back; the clone needs a reserve for its own trigger.
	"gemini-3.1-flash-image": {enum: "MODEL_PLACEHOLDER_M21", inputLimit: 65_536, outputCap: 65_536, reserve: 32_768},
	// MODEL_PLACEHOLDER_M19 — maxTokens 16384, max_output 4096.
	"tab_flash_lite_preview": {enum: "MODEL_PLACEHOLDER_M19", inputLimit: 16_384, outputCap: 4_096},
	// MODEL_PLACEHOLDER_M28 — maxTokens 16384, max_output 4096.
	"tab_jump_flash_lite_preview": {enum: "MODEL_PLACEHOLDER_M28", inputLimit: 16_384, outputCap: 4_096},
	// MODEL_CHAT_20706 — maxTokens 16384, no output cap.
	"chat_20706": {enum: "MODEL_CHAT_20706", inputLimit: 16_384},
	// MODEL_CHAT_23310 — maxTokens 32768, no output cap.
	"chat_23310": {enum: "MODEL_CHAT_23310", inputLimit: 32_768},
}

// For returns the context budget for a catalogue model id. An unknown id
// gets the fallback window and the canonical reserve.
//
// The lookup is case-insensitive and tolerates the surrounding whitespace a
// user may have typed, but it does not try to be clever about aliases: the
// ids are the ones the server advertises.
//
// One alias it does accept is the display label ("Gemini 3.8 Flash (High)"),
// because the label is what the TUI shows and therefore what PiG records as
// the model id. A lookup that only knew the slug would miss and silently
// fall back to the 200 K window — a fifth of the real budget, and a
// compaction that fires five times too early.
//
// A configured model is looked up by the same two names — its catalogue id
// and its display label — because the TUI records the label as the model
// id. Its numbers come from the configuration, not from the table above.
//
// The reference's own catalogue comes first: a model the binary's 1.4.7
// profile map carries is budgeted from that profile, and the 1.4.4
// capture is the fallback for the models the profile map does not know.
func For(modelID string) Limit {
	if l, ok := configuredBudgetOverride(modelID); ok {
		return l
	}
	id := normalize(modelID)
	for _, cand := range candidates(modelID, id) {
		if l, ok := lookup(cand); ok {
			return l
		}
	}
	if l, ok := configuredLimit(modelID); ok {
		return l
	}
	return Limit{ContextWindow: DefaultContextWindow, ReserveTokens: DefaultReserveTokens}
}

// candidates returns the names a model id may be filed under: the id
// itself, its slug form, and the catalogue id of its display label.
func candidates(modelID, id string) []string {
	out := []string{id}
	if slug := slugify(id); slug != id {
		out = append(out, slug)
	}
	if canon, ok := catalogueID(modelID); ok && canon != id {
		out = append(out, canon)
	}
	return out
}

// lookup returns the budget of one catalogue id: the reference's own 1.4.7
// profile when it carries one, the 1.4.4 capture otherwise.
func lookup(id string) (Limit, bool) {
	if p, ok := ProfileFor(id); ok {
		window := p.MaxTokenLimit
		if m, ok := catalogue[id]; ok && m.inputLimit > 0 && m.inputLimit < window {
			window = m.inputLimit
		}
		return Limit{ContextWindow: window, ReserveTokens: p.MaxOutputTokens}, true
	}
	if m, ok := catalogue[id]; ok {
		return m.limit(), true
	}
	return Limit{}, false
}

// catalogueID maps a display label to its catalogue id.
func catalogueID(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	for _, m := range catalog.ModelCatalogue() {
		if m.Label == name || m.ID == name {
			return m.ID, true
		}
	}
	return "", false
}

// configuredLimit returns the context budget of a model the user configured.
//
// The window is the configured context_window and the reserve the configured
// default_max_tokens — the model's own output cap, which is the number the
// reference holds back so the next step has room to answer. A model that
// does not state them falls back to the package defaults.
func configuredLimit(modelID string) (Limit, bool) {
	if m, ok := configuredModel(modelID); ok {
		return limitFromModel(m), true
	}
	return Limit{}, false
}

// configuredBudgetOverride keeps historical metadata from overriding a custom model.
// Current builtins retain their profiles, including configured threshold overrides.
func configuredBudgetOverride(modelID string) (Limit, bool) {
	m, ok := configuredModel(modelID)
	if !ok {
		return Limit{}, false
	}
	name := normalize(modelID)
	for _, row := range catalog.ReferenceServedModels() {
		if name == normalize(row.ID) || name == normalize(row.Label) || name == models.BaseModelID(row.ID) {
			return Limit{}, false
		}
	}
	return limitFromModel(m), true
}

// ConfiguredCompactThreshold returns the model's soft auto-compaction trigger in tokens,
// if configured in providers.json.
func ConfiguredCompactThreshold(modelID string) (int, bool) {
	if m, ok := configuredModel(modelID); ok && m.CompactThreshold > 0 {
		return m.CompactThreshold, true
	}
	return 0, false
}

// ConfiguredCompactAssistantMessageThreshold returns an opt-in active-history limit.
// It is a local message-count trigger, not a provider-side request allowance.
//
// Two sources, in this order:
//
//  1. OPENAGY_COMPACT_ASSISTANT_MESSAGE_THRESHOLD, which is the only way to
//     enable it for a catalogue model: providers.json only holds models the
//     user configured, and a session on a catalogue model has no entry there.
//     The token trigger has the same escape hatch
//     (OPENAGY_COMPACT_TOKEN_THRESHOLD, read by the checkpoint policy).
//  2. the model's own `compact_assistant_message_threshold`.
//
// Zero or an unparsable value means off.
func ConfiguredCompactAssistantMessageThreshold(modelID string) (int, bool) {
	if raw := strings.TrimSpace(os.Getenv("OPENAGY_COMPACT_ASSISTANT_MESSAGE_THRESHOLD")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n, true
		}
	}
	if m, ok := configuredModel(modelID); ok && m.CompactAssistantMessageThreshold > 0 {
		return m.CompactAssistantMessageThreshold, true
	}
	return 0, false
}

func configuredModel(modelID string) (*models.Model, bool) {
	name := strings.TrimSpace(modelID)
	if name == "" {
		return nil, false
	}
	reg := models.CachedRegistry()
	if reg == nil {
		return nil, false
	}

	// 1. Direct registry lookup
	if m, ok := reg.GetByName(name); ok && m != nil {
		return m, true
	}

	// Build candidate variants
	cands := []string{
		name,
		strings.ToLower(name),
		slugify(strings.ToLower(name)),
	}

	// If name has provider prefix(es), add stripped suffixes
	if idx := strings.Index(name, "/"); idx != -1 {
		withoutPrefix := strings.TrimSpace(name[idx+1:])
		if withoutPrefix != "" {
			cands = append(cands, withoutPrefix, strings.ToLower(withoutPrefix), slugify(strings.ToLower(withoutPrefix)))
		}
	}
	if lastIdx := strings.LastIndex(name, "/"); lastIdx != -1 && lastIdx != strings.Index(name, "/") {
		lastPart := strings.TrimSpace(name[lastIdx+1:])
		if lastPart != "" {
			cands = append(cands, lastPart, strings.ToLower(lastPart), slugify(strings.ToLower(lastPart)))
		}
	}

	// Also check base model ID for reasoning tier suffixes (e.g. -high, -low)
	for _, c := range append([]string(nil), cands...) {
		base := models.BaseModelID(c)
		if base != c && base != "" {
			cands = append(cands, base, strings.ToLower(base))
		}
	}

	// 2. Try GetByName with candidate forms
	for _, c := range cands {
		if m, ok := reg.GetByName(c); ok && m != nil {
			return m, true
		}
	}

	// 3. Match against entries in reg.List()
	entries := reg.List()
	entries = append(entries, models.TierRows(entries)...)
	for _, c := range cands {
		for _, entry := range entries {
			if strings.EqualFold(entry.Name, c) ||
				strings.EqualFold(entry.DisplayName, c) ||
				strings.EqualFold(entry.ExternalModelName, c) ||
				strings.EqualFold(entry.QualifiedName(), c) {
				return &entry, true
			}
		}
	}

	return nil, false
}

func limitFromModel(m *models.Model) Limit {
	window := m.ContextWindow
	if window <= 0 {
		window = DefaultContextWindow
	}
	reserve := m.DefaultMaxTokens
	if reserve <= 0 {
		reserve = DefaultReserveTokens
	}
	if reserve >= window {
		reserve = window / 4
		if reserve == 0 {
			reserve = 1
		}
	}
	return Limit{ContextWindow: window, ReserveTokens: reserve}
}

// PublishedContextWindow returns the model's published input token limit
// (e.g. 131072 for gpt-oss-120b, 1048576 for gemini-2.5-pro) without the
// internal checkpointer experiment clamp. This is what the reference's
// status line reports in context_window.context_window_size.
func PublishedContextWindow(modelID string) int {
	if l, ok := configuredBudgetOverride(modelID); ok {
		return l.ContextWindow
	}
	ids := candidates(modelID, normalize(modelID))
	for _, cand := range ids {
		if m, ok := catalogue[cand]; ok && m.inputLimit > 0 {
			return m.inputLimit
		}
	}
	for _, cand := range ids {
		if p, ok := ProfileFor(cand); ok && p.MaxTokenLimit > 0 {
			return p.MaxTokenLimit
		}
	}
	if l, ok := configuredLimit(modelID); ok && l.ContextWindow > 0 {
		return l.ContextWindow
	}
	return DefaultContextWindow
}

// ContextWindowFor returns the effective context limit for a catalogue model
// id, or DefaultContextWindow for an id the clone has no captured limit for.
func ContextWindowFor(modelID string) int {
	return For(modelID).ContextWindow
}

// normalize lowercases and trims a model id.
func normalize(modelID string) string {
	return strings.ToLower(strings.TrimSpace(modelID))
}

// slugify turns a display label into the slug form the table is keyed by:
// "MiniMax M3.1 Flash" -> "minimax-m3.1-flash".
func slugify(id string) string {
	s := strings.ReplaceAll(id, " ", "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return s
}
