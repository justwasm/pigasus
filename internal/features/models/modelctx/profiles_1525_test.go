package modelctx

import "testing"

// profiles_1525_test.go — what moved between the 1.5.24 catalogue and the
// 1.5.25 one the table is pinned to now.
//
// 【一手】 both documents are committed alongside
// (testdata/model_profiles_1.5.24.json and model_profiles_1.5.25.json).
// 1.5.25 is the first release since 1.5.21 that *retires* families rather
// than adding them: the three 1.5.24 split off — MODEL_PLACEHOLDER_M427,
// M668 and M737 — are gone, and every alias that pointed at them folds
// back onto the family that carried the same payload all along.
func TestProfilesDeltaFromThe1524Document(t *testing.T) {
	previous := loadDocumentAt(t, "model_profiles_1.5.24.json")
	current := loadDocumentAt(t, "model_profiles_1.5.25.json")

	// The alias map kept its size exactly — no id was added or dropped,
	// eight of them just point somewhere else.
	if got, want := len(current.Models), len(previous.Models); got != want {
		t.Errorf("the 1.5.25 alias map has %d entries, the 1.5.24 one had %d (no size change expected)", got, want)
	}
	wantRefolds := map[string]string{
		"MODEL_PLACEHOLDER_M427": "MODEL_PLACEHOLDER_M420",
		"MODEL_PLACEHOLDER_M437": "MODEL_PLACEHOLDER_M420",
		"MODEL_PLACEHOLDER_M438": "MODEL_PLACEHOLDER_M420",
		"MODEL_PLACEHOLDER_M670": "MODEL_PLACEHOLDER_M420",
		"MODEL_PLACEHOLDER_M736": "MODEL_PLACEHOLDER_M420",
		"MODEL_PLACEHOLDER_M668": "MODEL_PLACEHOLDER_M667",
		"MODEL_PLACEHOLDER_M681": "MODEL_PLACEHOLDER_M667",
		"MODEL_PLACEHOLDER_M737": "MODEL_PLACEHOLDER_M465",
	}
	for enum, family := range previous.Models {
		want, moves := wantRefolds[enum]
		if !moves {
			want = family
		}
		if got := current.Models[enum]; got != want {
			t.Errorf("alias %q = %q at 1.5.25, want %q (was %q at 1.5.24)", enum, got, want, family)
		}
	}
	for enum := range wantRefolds {
		if _, ok := previous.Models[enum]; !ok {
			t.Errorf("the 1.5.24 fixture does not carry %q — the fixture changed", enum)
		}
	}

	// The three families 1.5.24 split off are gone from the family map.
	for _, name := range []string{"MODEL_PLACEHOLDER_M427", "MODEL_PLACEHOLDER_M668", "MODEL_PLACEHOLDER_M737"} {
		if _, ok := current.ModelProfiles[name]; ok {
			t.Errorf("the 1.5.25 document still carries the family %q", name)
		}
		if _, ok := previous.ModelProfiles[name]; !ok {
			t.Errorf("the 1.5.24 fixture does not carry %q — the fixture changed", name)
		}
	}

	// No id lost its profile: every alias still resolves to a family that
	// carries a checkpointer payload.
	for enum, family := range current.Models {
		if _, ok := current.ModelProfiles[family]; !ok {
			t.Errorf("alias %q folds onto %q, which has no family entry in the 1.5.25 document", enum, family)
		}
	}

	// The clone's table carries one row per family that has a checkpointer
	// payload, and the alias map agrees with the document.
	payloadFamilies := 0
	for name, entry := range current.ModelProfiles {
		raw, ok := entry["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]
		if !ok {
			continue
		}
		payloadFamilies++
		p, ok := profiles[name]
		if !ok {
			t.Errorf("the clone has no profile for the 1.5.25 family %q", name)
			continue
		}
		text, ok := payloadString(raw)
		if !ok {
			t.Errorf("family %q has a checkpointer entry that is not a payload string", name)
			continue
		}
		compareProfiles(t, name, parsePayload(t, text).asProfile(), p)
	}
	if got, want := len(profiles), payloadFamilies; got != want {
		t.Errorf("the clone's profile table has %d families, the 1.5.25 document has %d with a checkpointer payload", got, want)
	}
	for enum, family := range current.Models {
		if got, want := profileAliases[enum], current.Models[family]; got != want {
			t.Errorf("the clone's alias %q = %q, the document says %q", enum, got, want)
		}
	}

	// The re-fold is a no-op for every window the clone already derived:
	// the three retired families carried M420's payload exactly.
	for _, name := range []string{"MODEL_PLACEHOLDER_M420", "MODEL_PLACEHOLDER_M667", "MODEL_PLACEHOLDER_M465"} {
		p, ok := profiles[name]
		if !ok {
			t.Errorf("the clone has no profile for %q", name)
			continue
		}
		if p.MaxTokenLimit != 512000 || p.MaxOutputTokens != 32768 || p.TokenThreshold != 50000 {
			t.Errorf("%s window = %d/%d/%d, want 512000/32768/50000", name, p.MaxTokenLimit, p.MaxOutputTokens, p.TokenThreshold)
		}
	}
}

// TestProfilesFlagDeltaFromThe1524Document pins the flag-layer movement the
// 1.5.25 document carries, read straight from the raw JSON the catalogue model
// deliberately does not model.
//
// 【一手】 eleven base flags arrived — five conversation-forking switches, four
// remote-conversation switches (live browser, sidecars, terminal, skill
// upload) and enable-send-message-top-level-wake — and exactly one existing
// value moved: remote-agents-brand-label "Cloud" → "Remote". Nothing was
// removed, which is worth pinning: a re-copy that dropped one of the forking
// switches would otherwise pass silently.
func TestProfilesFlagDeltaFromThe1524Document(t *testing.T) {
	prevBase := baseFlags(t, "model_profiles_1.5.24.json")
	curBase := baseFlags(t, "model_profiles_1.5.25.json")

	added := []string{
		"enable-conversation-forking",
		"enable-fork-at-historical-step",
		"enable-fork-in-new-worktree",
		"enable-fork-provenance",
		"enable-fork-with-subagents",
		"enable-remote-conversation-live-browser",
		"enable-remote-conversation-sidecars",
		"enable-remote-conversation-terminal",
		"enable-remote-skill-upload",
		"enable-send-message-top-level-wake",
	}
	for _, flag := range added {
		if _, ok := prevBase[flag]; ok {
			t.Errorf("the 1.5.24 document already carried %q", flag)
		}
		if _, ok := curBase[flag]; !ok {
			t.Errorf("the 1.5.25 document is missing %q", flag)
		}
	}

	// The brand label is the one value that moved.
	const brand = "remote-agents-brand-label"
	if got, want := string(curBase[brand]), `"Remote"`; got != want {
		t.Errorf("%s = %s at 1.5.25, want %s", brand, got, want)
	}
	if got, want := string(prevBase[brand]), `"Cloud"`; got != want {
		t.Errorf("%s = %s at 1.5.24, want %s", brand, got, want)
	}

	if got, want := len(curBase), len(prevBase)+len(added); got != want {
		t.Errorf("the 1.5.25 base block has %d flags, the 1.5.24 one had %d (+%d expected)", got, len(prevBase), len(added))
	}
	for flag, want := range prevBase {
		got, ok := curBase[flag]
		if !ok {
			t.Errorf("the 1.5.25 document dropped the flag %q", flag)
			continue
		}
		if flag == brand {
			continue
		}
		if string(got) != string(want) {
			t.Errorf("flag %q changed at 1.5.25: %s → %s", flag, want, got)
		}
	}
}
