package modelctx

import "testing"

// TestProfilesDeltaFromThe153Document pins what moved between the 1.5.3
// baseline this table used to be pinned to and the 1.5.19 one it is pinned
// to now.
//
// 【一手】 the two documents are both committed verbatim
// (testdata/model_profiles_1.5.3.json and model_profiles_1.5.19.json), and
// the whole of the delta is:
//
//   - seven families became thirteen: M124 and M408 retired; M18, M318,
//     M417, M429, M432, M465, M537 and M667 arrived. M578 arrived too but
//     ships no checkpointer payload, so it has no entry in the table.
//   - the alias map went from 37 entries to 56.
//   - every SAME_MODEL family raised max_output_tokens 16 384 → 32 768.
//     The SINGLE_PROMPT families kept 16 384 and gpt-oss kept 8 192.
//   - the claude-1m_840k variant raised its own output cap to 32 768 as
//     well, keeping the 840 000-token window.
//
// The reserve raise is the load-bearing one: the hard-limit checkpoint is
// `window - reserve`, so 3.8 Flash moves from 239 616 to 223 232 — 16 384
// tokens earlier. A table left at the 1.5.3 numbers would let the context
// grow past the point the reference compacts at.
func TestProfilesDeltaFromThe153Document(t *testing.T) {
	previous := loadDocumentAt(t, "model_profiles_1.5.3.json")
	// A historical record: this test is about the 1.5.3 → 1.5.19 delta, so it
	// reads 1.5.19 explicitly rather than whatever the live baseline is. It
	// used to call loadDocument, and stayed green through 1.5.20 only because
	// those two releases happened to share a catalogue. 1.5.21 renamed the
	// families, and a test of an older delta must not follow.
	current := loadDocumentAt(t, "model_profiles_1.5.19.json")

	// The families that arrived, and the two that retired.
	added := []string{
		"MODEL_PLACEHOLDER_M18", "MODEL_PLACEHOLDER_M26", "MODEL_PLACEHOLDER_M318",
		"MODEL_PLACEHOLDER_M417", "MODEL_PLACEHOLDER_M429", "MODEL_PLACEHOLDER_M432",
		"MODEL_PLACEHOLDER_M465", "MODEL_PLACEHOLDER_M537", "MODEL_PLACEHOLDER_M667",
	}
	// M26 existed at 1.5.3 already; the list above is the set of families
	// whose *payload* the table now carries and did not before. Derive the
	// real answers instead of trusting the list.
	for _, name := range added {
		if _, ok := current.ModelProfiles[name]; !ok {
			t.Errorf("the 1.5.19 document has no family %q", name)
		}
	}
	for _, name := range []string{"MODEL_PLACEHOLDER_M124", "MODEL_PLACEHOLDER_M408"} {
		if _, ok := previous.ModelProfiles[name]; !ok {
			t.Errorf("the 1.5.3 document had no family %q", name)
		}
		if _, ok := current.ModelProfiles[name]; ok {
			t.Errorf("the 1.5.19 document still carries the retired family %q", name)
		}
	}

	// M578 is present as a family but ships no checkpointer payload: the
	// reference falls back to a default config for it.
	m578, ok := current.ModelProfiles["MODEL_PLACEHOLDER_M578"]
	if !ok {
		t.Fatal("the 1.5.19 document has no MODEL_PLACEHOLDER_M578 family")
	}
	if _, ok := m578["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]; ok {
		t.Error("MODEL_PLACEHOLDER_M578 now ships a checkpointer payload; the table needs an entry for it")
	}

	// The alias map grew.
	if got, want := len(current.Models), len(previous.Models); got <= want {
		t.Errorf("the 1.5.19 alias map has %d entries, the 1.5.3 one had %d (want more)", got, want)
	}
	if got, want := len(current.Models), 56; got != want {
		t.Errorf("the 1.5.19 alias map has %d entries, want %d", got, want)
	}

	// The reserve raise, family by family. Read from the DOCUMENTS, not from
	// the live table: this is a claim about 1.5.19, and 1.5.21 retired two of
	// these families outright.
	familyProfile := func(d document, name string) (Profile, bool) {
		raw, ok := d.ModelProfiles[name]["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]
		if !ok {
			return Profile{}, false
		}
		text, ok := payloadString(raw)
		if !ok {
			return Profile{}, false
		}
		return parsePayload(t, text).asProfile(), true
	}
	for _, name := range []string{
		"MODEL_PLACEHOLDER_M318", "MODEL_PLACEHOLDER_M400", "MODEL_PLACEHOLDER_M417",
		"MODEL_PLACEHOLDER_M429", "MODEL_PLACEHOLDER_M432", "MODEL_PLACEHOLDER_M465",
		"MODEL_PLACEHOLDER_M537", "MODEL_PLACEHOLDER_M667",
	} {
		got, ok := familyProfile(current, name)
		if !ok {
			t.Errorf("the 1.5.19 document has no checkpointer payload for %q", name)
			continue
		}
		if got.Strategy != StrategySameModel {
			continue
		}
		if got.MaxOutputTokens != 32_768 {
			t.Errorf("%s: max_output_tokens = %d, want 32768 (every SAME_MODEL family raised it at 1.5.19)",
				name, got.MaxOutputTokens)
		}
	}

	// The SINGLE_PROMPT and UNSPECIFIED families kept their caps.
	for _, name := range []string{"MODEL_GOOGLE_GEMINI_2_5_FLASH", "MODEL_PLACEHOLDER_M18"} {
		got, ok := familyProfile(current, name)
		if !ok {
			t.Errorf("the 1.5.19 document has no checkpointer payload for %q", name)
			continue
		}
		if got.MaxOutputTokens != 16_384 {
			t.Errorf("%s: max_output_tokens = %d, want 16384 (SINGLE_PROMPT families did not move)", name, got.MaxOutputTokens)
		}
	}
	if got, ok := familyProfile(current, "MODEL_OPENAI_GPT_OSS_120B_MEDIUM"); !ok {
		t.Error("the 1.5.19 document has no checkpointer payload for MODEL_OPENAI_GPT_OSS_120B_MEDIUM")
	} else if got.MaxOutputTokens != 8_192 {
		t.Errorf("gpt-oss: max_output_tokens = %d, want 8192", got.MaxOutputTokens)
	}

	// The variant raised its cap too, keeping the window.
	got, ok := profileVariants["MODEL_PLACEHOLDER_M400/"+CheckpointVariant]
	if !ok {
		t.Fatalf("no variant payload for MODEL_PLACEHOLDER_M400/%s", CheckpointVariant)
	}
	if got.MaxTokenLimit != 840_000 {
		t.Errorf("the variant's max_token_limit = %d, want 840000", got.MaxTokenLimit)
	}
	if got.MaxOutputTokens != 32_768 {
		t.Errorf("the variant's max_output_tokens = %d, want 32768", got.MaxOutputTokens)
	}

	// The concrete consequence: 3.8 Flash's hard limit moved 16 384
	// tokens earlier.
	const flash = "gemini-3.8-flash-high"
	limit := For(flash)
	if got, want := limit.ContextWindow-limit.ReserveTokens, 223_232; got != want {
		t.Errorf("%s hard-limit checkpoint at %d, want %d", flash, got, want)
	}
}

// TestThePayloadLessFamilyHasNoProfile pins that the one family the 1.5.19
// document ships without a checkpointer payload stays out of the table.
//
// 【一手】 MODEL_PLACEHOLDER_M578's document entry carries only
// retry_model_capacity_exhausted. Inventing a profile for it would be a
// guess; the reference's answer for a model with no profile is the
// fallback its own log message describes ("Model %s is falling back to a
// default checkpoint config. This uses the model's defined maxTokens
// parameter to define the MaxTokenLimit.").
func TestThePayloadLessFamilyHasNoProfile(t *testing.T) {
	d := loadDocument(t)
	if _, ok := d.ModelProfiles["MODEL_PLACEHOLDER_M578"]["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]; ok {
		t.Skip("MODEL_PLACEHOLDER_M578 now ships a payload; this test is obsolete")
	}
	if _, ok := profiles["MODEL_PLACEHOLDER_M578"]; ok {
		t.Error("the table carries MODEL_PLACEHOLDER_M578, but the document ships no payload for it")
	}
}
