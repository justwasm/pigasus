package modelctx

import "testing"

// TestProfilesDeltaFromThe1523Document pins what moved between the 1.5.23
// document and the 1.5.24 one the table is pinned to now.
//
// 【一手】 both documents are committed verbatim
// (testdata/model_profiles_1.5.23.json and model_profiles_1.5.24.json). This
// release moved the catalogue in a way no release since 1.5.21 had:
//
//   - MODEL_PLACEHOLDER_M427 arrived as a family of its own, carrying the
//     same 512 000-token SAME_MODEL payload M420 carries. Five aliases now
//     fold onto it: M427 itself, M437, M438, M670 and M736.
//   - MODEL_PLACEHOLDER_M668 arrived with the same payload; M668 and M681
//     moved off M667 onto it.
//   - MODEL_PLACEHOLDER_M736's own family entry is gone — it survives as an
//     alias only, which is why the family count changes by +2 −1 and the
//     alias count does not change at all (50 → 50).
//
// No checkpoint *number* moved, so every window the clone derives is
// unchanged. What moved is which family a handful of ids resolve to, and the
// per-family flags. This test asserts both halves: the re-folds and the
// unchanged numbers.
func TestProfilesDeltaFromThe1523Document(t *testing.T) {
	previous := loadDocumentAt(t, "model_profiles_1.5.23.json")
	current := loadDocumentAt(t, "model_profiles_1.5.24.json")

	// 1.5.24's own delta is a historical record: it is asserted against the
	// two fixtures it describes, not against the live table. 1.5.25 retired
	// the three families this release split off, so the table no longer
	// carries them — TestProfilesDeltaFromThe1524Document pins that move.
	// The alias map kept its size exactly — no id was added or dropped,
	// seven of them just point somewhere else.
	if got, want := len(current.Models), len(previous.Models); got != want {
		t.Errorf("the 1.5.24 alias map has %d entries, the 1.5.23 one had %d (no size change expected)", got, want)
	}
	wantRefolds := map[string]string{
		"MODEL_PLACEHOLDER_M427": "MODEL_PLACEHOLDER_M427",
		"MODEL_PLACEHOLDER_M437": "MODEL_PLACEHOLDER_M427",
		"MODEL_PLACEHOLDER_M438": "MODEL_PLACEHOLDER_M427",
		"MODEL_PLACEHOLDER_M670": "MODEL_PLACEHOLDER_M427",
		"MODEL_PLACEHOLDER_M736": "MODEL_PLACEHOLDER_M427",
		"MODEL_PLACEHOLDER_M668": "MODEL_PLACEHOLDER_M668",
		"MODEL_PLACEHOLDER_M681": "MODEL_PLACEHOLDER_M668",
	}
	for enum, family := range previous.Models {
		want, moves := wantRefolds[enum]
		if !moves {
			want = family
		}
		if got := current.Models[enum]; got != want {
			t.Errorf("alias %q = %q at 1.5.24, want %q (was %q at 1.5.23)", enum, got, want, family)
		}
	}
	for enum := range wantRefolds {
		if _, ok := previous.Models[enum]; !ok {
			t.Errorf("the 1.5.23 fixture does not carry %q — the fixture changed", enum)
		}
	}

	// The family map grew by the two arrivals and lost M736's own entry.
	for _, name := range []string{"MODEL_PLACEHOLDER_M427", "MODEL_PLACEHOLDER_M668"} {
		if _, ok := current.ModelProfiles[name]; !ok {
			t.Errorf("the 1.5.24 document is missing the new family %q", name)
		}
		if _, ok := previous.ModelProfiles[name]; ok {
			t.Errorf("the 1.5.23 fixture already carried %q — the fixture changed", name)
		}
	}
	if _, ok := current.ModelProfiles["MODEL_PLACEHOLDER_M736"]; ok {
		t.Error("the 1.5.24 document still carries a family entry for M736; it is an alias of M427 now")
	}

	// Every alias still resolves to a family that carries a payload — the
	// one property a re-fold can break silently.
	for enum, family := range current.Models {
		if _, ok := current.ModelProfiles[family]; !ok {
			t.Errorf("alias %q folds onto %q, which has no family entry in the 1.5.24 document", enum, family)
		}
	}

	// The clone's table carries one row per family that has a checkpointer
	// payload. M578 is a family in the document with no payload at all
	// (only `retry_model_capacity_exhausted`), which is not a profile and
	// deliberately has no row — at 1.5.23 as at 1.5.24.
	//
	// This half of the test describes the 1.5.24 table as it stood then; at
	// 1.5.25 the three split-off families are retired, so it asserts against
	// the 1.5.24 document and its own alias map rather than the live table.
	payloadFamilies := 0
	for name, entry := range current.ModelProfiles {
		if _, ok := entry["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]; ok {
			payloadFamilies++
			continue
		}
		if _, ok := previous.ModelProfiles[name]; !ok {
			t.Logf("family %q ships no checkpointer payload at 1.5.24", name)
		}
	}
	if got, want := payloadFamilies, 13; got != want {
		t.Errorf("the 1.5.24 document has %d families with a checkpointer payload, want %d", got, want)
	}

	// The two arrivals carry M420's payload exactly — that is what makes
	// the re-fold a no-op for every window the clone already derived. Read
	// it from the 1.5.24 fixture, not the live table: 1.5.25 retired both.
	for _, name := range []string{"MODEL_PLACEHOLDER_M427", "MODEL_PLACEHOLDER_M668"} {
		raw, ok := current.ModelProfiles[name]["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]
		if !ok {
			t.Errorf("the 1.5.24 document has no payload for %q", name)
			continue
		}
		text, ok := payloadString(raw)
		if !ok {
			t.Errorf("family %q has a checkpointer entry that is not a payload string", name)
			continue
		}
		p := parsePayload(t, text).asProfile()
		if p.MaxTokenLimit != 512000 || p.MaxOutputTokens != 32768 {
			t.Errorf("%s window = %d/%d, want 512000/32768 (M420's payload)", name, p.MaxTokenLimit, p.MaxOutputTokens)
		}
	}

	// The concrete consequence for the catalogue the clone already served:
	// the two numbers a silent re-fold would move are unchanged.
	const flash = "gemini-3.8-flash-high"
	limit := For(flash)
	if got, want := limit.ContextWindow-limit.ReserveTokens, 223_232; got != want {
		t.Errorf("%s hard-limit checkpoint at %d, want %d", flash, got, want)
	}
	if got := For("claude-opus-4-6-thinking").ContextWindow; got != 250_000 {
		t.Errorf("claude-opus-4-6-thinking window = %d, want 250000 (M420)", got)
	}
}

// TestProfilesFlagDeltaFromThe1523Document pins the flag-layer movement the
// 1.5.24 document carries, read straight from the raw JSON the catalogue model
// deliberately does not model.
//
// 【一手】 seven base flags arrived for the desktop/Hub CUA surface
// (the four `enable-agy-hub-cua-*` switches plus custom window controls, pane
// selection actions and the sidebar redesign), two
// `freeze-customization-prompt-*` TTLs, and `remote-agents-brand-label`
// ("Cloud"). Nothing was removed and no existing value changed, which is the
// opposite of 1.5.22's and 1.5.23's flag movement and is worth pinning as
// such: a re-copy that dropped one of the CUA switches would otherwise pass
// silently.
func TestProfilesFlagDeltaFromThe1523Document(t *testing.T) {
	prevBase := baseFlags(t, "model_profiles_1.5.23.json")
	curBase := baseFlags(t, "model_profiles_1.5.24.json")

	added := []string{
		"enable-agy-hub-cua-ax-diff",
		"enable-agy-hub-cua-bg-input",
		"enable-agy-hub-cua-bg-passthrough",
		"enable-agy-hub-cua-tray",
		"enable-custom-window-controls",
		"enable-pane-selection-actions",
		"enable-sidebar-redesign",
		"freeze-customization-prompt-idle-ttl-seconds",
		"freeze-customization-prompt-max-age-seconds",
		"remote-agents-brand-label",
	}
	for _, flag := range added {
		if _, ok := prevBase[flag]; ok {
			t.Errorf("the 1.5.23 document already carried %q", flag)
		}
		if _, ok := curBase[flag]; !ok {
			t.Errorf("the 1.5.24 document is missing %q", flag)
		}
	}

	// Nothing was removed and no pre-existing value moved: 1.5.24 is a
	// purely additive flag release.
	if got, want := len(curBase), len(prevBase)+len(added); got != want {
		t.Errorf("the 1.5.24 base block has %d flags, the 1.5.23 one had %d (+%d expected)", got, len(prevBase), len(added))
	}
	for flag, want := range prevBase {
		got, ok := curBase[flag]
		if !ok {
			t.Errorf("the 1.5.24 document dropped the flag %q", flag)
			continue
		}
		if string(got) != string(want) {
			t.Errorf("flag %q changed at 1.5.24: %s → %s", flag, want, got)
		}
	}
}
