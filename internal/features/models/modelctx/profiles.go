// profiles.go — the reference's own cascade catalogue.
//
// 【一手】 agy embeds a JSON document — model_profiles.json — that carries
// the reference's per-model cascade configuration:
//
//   - model_profiles: one profile per model family, each with a
//     CASCADE_USE_EXPERIMENT_CHECKPOINTER payload;
//   - models: the alias map that folds every model id onto one profile;
//   - base: the global settings, including the "checkpoint-variant" the
//     CLI inherits.
//
// The current baseline is agy 1.5.19's document, committed verbatim at
// testdata/model_profiles_1.5.19.json (98 668 bytes, 13 families, 56
// aliases). profiles_test.go re-derives every number below from it, so a
// table edit that drifts from the binary fails there, and a binary that
// drifts from the document fails the same way. The 1.5.3, 1.5.4, 1.4.8 and
// 1.4.7 documents stay on disk as earlier evidence.
//
// # What 1.5.19 changed
//
// 【一手】 Seven families became thirteen: M124 and M408 retired, and
// M18, M318, M417, M429, M432, M465, M537, M578 and M667 took their
// place. The aliases went from 37 to 56. The SAME_MODEL families raised
// max_output_tokens from 16 384 to 32 768, which moves their hard-limit
// checkpoint 16 384 tokens earlier; the SINGLE_PROMPT families kept
// 16 384 and the gpt-oss profile kept 8 192.
//
// MODEL_PLACEHOLDER_M578 ships **no** checkpointer payload at all — only
// retry_model_capacity_exhausted. 【一手】 the binary carries the message
// that covers exactly that case: "Model %s is falling back to a default
// checkpoint config. This uses the model's defined maxTokens parameter to
// define the MaxTokenLimit." It therefore has no entry in profiles; the
// fallback in ProfileFor is what it gets, which is the reference's own
// behaviour rather than a gap in the table.
//
// MODEL_GOOGLE_GEMINI_2_5_PRO and MODEL_PLACEHOLDER_M124 are no longer
// aliases in 1.5.19, so the catalogue ids that named them
// (gemini-2.5-pro, and the M317/M318/M319/M320/M322 group that folded onto
// M124) resolve through whatever the new map says — M318 for the 3.8 Flash
// family, and nothing at all for gemini-2.5-pro.
//
// # Why this replaces the 1.4.4 server capture
//
// The clone used to read the numbers from a live probe of
// fetchAvailableModels (1.4.4, committed at
// docs/cycles/model-catalogue-argon-gate/fetchAvailableModels_1.4.4.json).
// That capture is a *server* answer; this document is what the binary
// itself ships, and it carries the fields the capture never had: the
// strategy, the three snapshot switches, the session-summary override,
// the retry policy and the variant payloads.
//
// The two agree on every number the clone uses — the 1.4.4 probe already
// carried the same checkpoint payloads for the models it advertised — so
// this cycle changes no window. What it adds is the mechanism the
// capture could not show: the variant (a per-profile payload that raises
// MODEL_PLACEHOLDER_M400's window to 840 000 tokens), the strategy, and
// the fields the validator below reads.
//
// # The window
//
// 【反编译】 cortex/chatconverters.(*TrajectoryChatConverter).TrajectoryToChatMessages
// computes the conversion limit as
//
//	limit = model.input_token_limit
//	if checkpointConfig.enabled && checkpointConfig.max_token_limit != 0:
//	    limit = min(limit, checkpointConfig.max_token_limit)
//
// so the effective window of a model is the smaller of its own input
// limit and the profile's max_token_limit. The reserve the clone holds
// back is the profile's max_output_tokens.
//
// # What is *not* here
//
// The reference's cascade has more than this: the strategy switch
// (SAME_MODEL summarises with the session's model, SINGLE_PROMPT with
// checkpoint_model), the retry policy, the summary cache, the
// `shouldCheckpoint` predicate and the fourth resume section ("#
// Conversation Logs"). The clone's compaction is PiG's, not a cascade, so
// those stay out of scope for now — see
// docs/cycles/cycle-303-cascade-model-profiles/deliverable.md.
package modelctx

import "sort"

// CheckpointVariant is the reference's base checkpoint variant — the
// "checkpoint-variant" setting of the embedded document's base block.
//
// 【反编译】 config.selectCheckpointExperimentKey builds the lookup key
// "<experiment>/<variant>" from the variant name and the experiment key,
// so the variant is a *per-profile* payload: the reference asks the
// profile for "<experiment>/claude-1m_840k" and falls back to the plain
// payload when the profile has none. One profile ships one —
// MODEL_PLACEHOLDER_M400, whose variant payload raises the window to
// 840 000 tokens and turns on use_model_reported_token_count.
//
// The IDE and SDK sub-clients set "checkpoint-variant": null, so the CLI
// inherits the base block's value.
const CheckpointVariant = "claude-1m_840k"

// The checkpoint strategies, as the payloads spell them.
//
// 【一手】 exa.cortex_pb.CheckpointStrategy = UNSPECIFIED 0,
// SAME_MODEL 1, SINGLE_PROMPT 2.
const (
	StrategyUnspecified  = "CHECKPOINT_STRATEGY_UNSPECIFIED"
	StrategySameModel    = "CHECKPOINT_STRATEGY_SAME_MODEL"
	StrategySinglePrompt = "CHECKPOINT_STRATEGY_SINGLE_PROMPT"
)

// Profile is one cascade profile: the CASCADE_USE_EXPERIMENT_CHECKPOINTER
// payload the reference ships for a model family.
//
// The field names are the payload's own keys.
type Profile struct {
	// Strategy is the checkpoint strategy: SAME_MODEL summarises with the
	// session's model, SINGLE_PROMPT with CheckpointModel.
	Strategy string
	// MaxTokenLimit is the checkpoint's own context limit. The effective
	// window is the smaller of this and the model's input limit.
	MaxTokenLimit int
	// MaxOutputTokens is the output cap the checkpoint holds back.
	MaxOutputTokens int
	// TokenThreshold is the checkpoint's own threshold.
	TokenThreshold int
	// MovingWindowSize is how many recent steps stay outside the summary.
	MovingWindowSize int
	// MaxOverheadRatio is the overhead budget the validator checks.
	MaxOverheadRatio float64
	// Enabled is the checkpoint switch.
	Enabled bool
	// CheckpointModel is the model the SINGLE_PROMPT strategy summarises
	// with.
	CheckpointModel string
	// UseLastPlannerModel summarises with the planner's model.
	UseLastPlannerModel bool
	// IsSync makes the checkpoint synchronous.
	IsSync bool
	// MaxUserRequests caps how many user requests the summary carries.
	MaxUserRequests int
	// IncludeLastUserMessage keeps the last user message in the summary.
	IncludeLastUserMessage bool
	// IncludeConversationLog adds the "# Conversation Logs" section to
	// the resume block.
	IncludeConversationLog bool
	// IncludeRunningTaskSnaps, IncludeSubagentSnapshots and
	// IncludeArtifactSnapshots add the corresponding snapshot sections.
	IncludeRunningTaskSnaps  bool
	IncludeSubagentSnapshots bool
	IncludeArtifactSnapshots bool
	// RetryMaxRetries is the checkpoint's own retry policy.
	RetryMaxRetries int
	// RetryInitialSleepMS is the first backoff delay.
	RetryInitialSleepMS int
	// RetryMultiplier multiplies the delay after each failure.
	RetryMultiplier float64
	// RetryIncludeErrorFeedback appends the previous failure to the retry.
	RetryIncludeErrorFeedback bool
	// UseModelReportedTokenCount makes the checkpoint trust the model's
	// reported token count instead of estimating it.
	UseModelReportedTokenCount bool
	// SessionSummaryPrompt records whether the profile replaces the
	// built-in session-summary instruction. The text itself is the
	// compaction instruction, not a cascade knob, so it lives in
	// internal/compaction — at 1.4.7 the two profiles that set it carry
	// the same bytes as the built-in default.
	SessionSummaryPrompt bool
}

// profiles is the document's model_profiles map.
var profiles = map[string]Profile{
	"MODEL_GOOGLE_GEMINI_2_5_FLASH": {
		Strategy:                   StrategySinglePrompt,
		MaxTokenLimit:              128000,
		MaxOutputTokens:            16384,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        false,
		IsSync:                     false,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     false,
		IncludeConversationLog:     true,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            0,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       false,
	},
	"MODEL_OPENAI_GPT_OSS_120B_MEDIUM": {
		Strategy:                   StrategyUnspecified,
		MaxTokenLimit:              80000,
		MaxOutputTokens:            8192,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        false,
		IsSync:                     false,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     false,
		IncludeConversationLog:     true,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            0,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       false,
	},
	"MODEL_PLACEHOLDER_M18": {
		Strategy:                   StrategySinglePrompt,
		MaxTokenLimit:              128000,
		MaxOutputTokens:            16384,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        false,
		IsSync:                     false,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     false,
		IncludeConversationLog:     true,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            0,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       false,
	},
	"MODEL_PLACEHOLDER_M26": {
		Strategy:                   StrategyUnspecified,
		MaxTokenLimit:              160000,
		MaxOutputTokens:            16384,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        false,
		IsSync:                     false,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     false,
		IncludeConversationLog:     true,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            0,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       false,
	},
	"MODEL_PLACEHOLDER_M318": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              256000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       true,
	},
	"MODEL_PLACEHOLDER_M400": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              256000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       false,
	},
	"MODEL_PLACEHOLDER_M417": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              512000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       true,
	},
	"MODEL_PLACEHOLDER_M429": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              256000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       true,
	},
	"MODEL_PLACEHOLDER_M432": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              512000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       true,
	},
	"MODEL_PLACEHOLDER_M465": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              512000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       true,
	},
	"MODEL_PLACEHOLDER_M537": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              512000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       true,
	},
	"MODEL_PLACEHOLDER_M667": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              512000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       true,
	},
}

// profileVariants is the document's per-profile variant payloads.
var profileVariants = map[string]Profile{
	"MODEL_PLACEHOLDER_M400/claude-1m_840k": {
		Strategy:                   StrategySameModel,
		MaxTokenLimit:              840000,
		MaxOutputTokens:            32768,
		TokenThreshold:             50000,
		MovingWindowSize:           1,
		MaxOverheadRatio:           0.15,
		Enabled:                    true,
		CheckpointModel:            "MODEL_PLACEHOLDER_M50",
		UseLastPlannerModel:        true,
		IsSync:                     true,
		MaxUserRequests:            10,
		IncludeLastUserMessage:     true,
		IncludeConversationLog:     false,
		IncludeRunningTaskSnaps:    true,
		IncludeSubagentSnapshots:   true,
		IncludeArtifactSnapshots:   true,
		RetryMaxRetries:            4,
		RetryInitialSleepMS:        1000,
		RetryMultiplier:            2,
		UseModelReportedTokenCount: true,
		SessionSummaryPrompt:       false,
	},
}

// profileAliases is the document's models map.
var profileAliases = map[string]string{
	"MODEL_GOOGLE_GEMINI_2_5_FLASH":          "MODEL_GOOGLE_GEMINI_2_5_FLASH",
	"MODEL_GOOGLE_GEMINI_2_5_FLASH_LITE":     "MODEL_GOOGLE_GEMINI_2_5_FLASH",
	"MODEL_GOOGLE_GEMINI_2_5_FLASH_THINKING": "MODEL_GOOGLE_GEMINI_2_5_FLASH",
	"MODEL_OPENAI_GPT_OSS_120B_MEDIUM":       "MODEL_OPENAI_GPT_OSS_120B_MEDIUM",
	"MODEL_PLACEHOLDER_M18":                  "MODEL_PLACEHOLDER_M18",
	"MODEL_PLACEHOLDER_M198":                 "MODEL_GOOGLE_GEMINI_2_5_FLASH",
	"MODEL_PLACEHOLDER_M26":                  "MODEL_PLACEHOLDER_M26",
	"MODEL_PLACEHOLDER_M318":                 "MODEL_PLACEHOLDER_M318",
	"MODEL_PLACEHOLDER_M319":                 "MODEL_PLACEHOLDER_M318",
	"MODEL_PLACEHOLDER_M320":                 "MODEL_PLACEHOLDER_M318",
	"MODEL_PLACEHOLDER_M322":                 "MODEL_PLACEHOLDER_M318",
	"MODEL_PLACEHOLDER_M35":                  "MODEL_PLACEHOLDER_M26",
	"MODEL_PLACEHOLDER_M400":                 "MODEL_PLACEHOLDER_M400",
	"MODEL_PLACEHOLDER_M401":                 "MODEL_PLACEHOLDER_M400",
	"MODEL_PLACEHOLDER_M402":                 "MODEL_PLACEHOLDER_M400",
	"MODEL_PLACEHOLDER_M403":                 "MODEL_PLACEHOLDER_M400",
	"MODEL_PLACEHOLDER_M404":                 "MODEL_PLACEHOLDER_M400",
	"MODEL_PLACEHOLDER_M405":                 "MODEL_PLACEHOLDER_M400",
	"MODEL_PLACEHOLDER_M417":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M418":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M419":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M420":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M421":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M427":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M429":                 "MODEL_PLACEHOLDER_M429",
	"MODEL_PLACEHOLDER_M430":                 "MODEL_PLACEHOLDER_M429",
	"MODEL_PLACEHOLDER_M431":                 "MODEL_PLACEHOLDER_M429",
	"MODEL_PLACEHOLDER_M432":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M433":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M434":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M437":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M438":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M465":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M466":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M467":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M468":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M50":                  "MODEL_GOOGLE_GEMINI_2_5_FLASH",
	"MODEL_PLACEHOLDER_M525":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M526":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M527":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M528":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M529":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M530":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M531":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M532":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M533":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M534":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M535":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M536":                 "MODEL_PLACEHOLDER_M465",
	"MODEL_PLACEHOLDER_M537":                 "MODEL_PLACEHOLDER_M537",
	"MODEL_PLACEHOLDER_M578":                 "MODEL_PLACEHOLDER_M578",
	"MODEL_PLACEHOLDER_M667":                 "MODEL_PLACEHOLDER_M667",
	"MODEL_PLACEHOLDER_M668":                 "MODEL_PLACEHOLDER_M667",
	"MODEL_PLACEHOLDER_M669":                 "MODEL_PLACEHOLDER_M432",
	"MODEL_PLACEHOLDER_M670":                 "MODEL_PLACEHOLDER_M417",
	"MODEL_PLACEHOLDER_M681":                 "MODEL_PLACEHOLDER_M667",
}

// ProfileFor returns the cascade profile of a catalogue model id.
//
// The lookup follows the reference's own chain: the model id names a
// model enum, the enum folds onto a profile through the document's alias
// map, and the profile's variant payload (when it has one) replaces the
// plain payload.
//
// It reports false for a model the catalogue does not carry, or whose enum
// has no alias in the document — the caller falls back to a derived config.
func ProfileFor(modelID string) (Profile, bool) {
	id := normalize(modelID)
	for _, cand := range candidates(modelID, id) {
		if p, ok := profileForID(cand); ok {
			// The table already carries the document's
			// use_model_reported_token_count (true on every
			// shipped 1.5.19 payload), so nothing is overlaid here.
			if cp, ok := ConfiguredCompactThreshold(modelID); ok && cp > 0 {
				p.TokenThreshold = cp
			}
			return p, true
		}
	}
	return Profile{}, false
}

func profileForID(id string) (Profile, bool) {
	m, ok := catalogue[id]
	if !ok {
		return Profile{}, false
	}
	name, ok := profileAliases[m.enum]
	if !ok {
		return Profile{}, false
	}
	p, ok := profiles[name]
	if !ok {
		return Profile{}, false
	}
	if v, ok := profileVariants[name+"/"+CheckpointVariant]; ok {
		p = v
	}
	return p, true
}

// ModelForEnum returns the public model id for an internal model enum.
//
// The checkpoint payload names its summariser by enum (MODEL_PLACEHOLDER_M50);
// the backend needs the public id. The catalogue is the reverse map, and a
// sorted walk keeps the answer deterministic when an enum has aliases.
func ModelForEnum(enum string) (string, bool) {
	ids := make([]string, 0, len(catalogue))
	for id := range catalogue {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if catalogue[id].enum == enum {
			return id, true
		}
	}
	return "", false
}
