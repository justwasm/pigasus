package modelctx

import "testing"

// TestProfilesDeltaFromThe1519Document pins what moved between the 1.5.19
// document — the last release whose catalogue the table was pinned to by
// family — and the 1.5.21 one.
//
// 【一手】 both documents are committed verbatim
// (testdata/model_profiles_1.5.19.json and model_profiles_1.5.21.json). The
// whole delta is a *rename plus a re-fold*, and it matters because the
// checkpoint numbers hang off the family name:
//
//   - MODEL_PLACEHOLDER_M318 retired and MODEL_PLACEHOLDER_M322 arrived with
//     its payload. All three 3.8 Flash tiers now fold onto M322, so M319 and
//     M320 lost their aliases too.
//
//   - MODEL_PLACEHOLDER_M417 retired and MODEL_PLACEHOLDER_M420 arrived with
//     its payload (max_token_limit 512 000). M418, M419 and M421 lost their
//     aliases, and M427/M437/M438/M670 re-fold from M417 onto M420.
//
//   - MODEL_PLACEHOLDER_M26 (the 160 000-token Claude family) and
//     MODEL_OPENAI_GPT_OSS_120B_MEDIUM retired outright. The Claude 1M
//     family's 840 000-token variant is now the widest window the document
//     ships.
//
//   - M538 and M539 arrived, folding onto M400.
//
//   - The aliases went 56 → 48 and the families with a checkpointer payload
//     13 → 10.
//
// The consequence a table left at 1.5.19 would get wrong: every Claude id
// resolves through M420 (512 000) or the M400/840k variant now, not through
// M417's old alias set, and the 3.8 Flash reserve is still 32 768 off a
// 256 000 window.
func TestProfilesDeltaFromThe1519Document(t *testing.T) {
	previous := loadDocumentAt(t, "model_profiles_1.5.19.json")
	current := loadDocumentAt(t, "model_profiles_1.5.21.json")

	// The two renames: the retired family is gone, the new one carries a
	// payload and is what the table resolves to.
	for retired, heir := range map[string]string{
		"MODEL_PLACEHOLDER_M318": "MODEL_PLACEHOLDER_M322",
		"MODEL_PLACEHOLDER_M417": "MODEL_PLACEHOLDER_M420",
	} {
		if _, ok := current.ModelProfiles[retired]; ok {
			t.Errorf("the 1.5.21 document still carries the retired family %q", retired)
		}
		entries, ok := current.ModelProfiles[heir]
		if !ok {
			t.Errorf("the 1.5.21 document has no family %q", heir)
			continue
		}
		if _, ok := entries["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]; !ok {
			t.Errorf("%q ships no checkpointer payload at 1.5.21", heir)
		}
	}

	// The outright retirements.
	for _, name := range []string{"MODEL_PLACEHOLDER_M26", "MODEL_OPENAI_GPT_OSS_120B_MEDIUM"} {
		if _, ok := previous.ModelProfiles[name]; !ok {
			t.Errorf("the 1.5.19 document had no family %q", name)
		}
		if _, ok := current.ModelProfiles[name]; ok {
			t.Errorf("the 1.5.21 document still carries the retired family %q", name)
		}
	}

	// The arrivals that fold onto an existing family.
	for enum, family := range map[string]string{
		"MODEL_PLACEHOLDER_M538": "MODEL_PLACEHOLDER_M400",
		"MODEL_PLACEHOLDER_M539": "MODEL_PLACEHOLDER_M400",
	} {
		got, ok := current.Models[enum]
		if !ok {
			t.Errorf("the 1.5.21 alias map has no %q", enum)
			continue
		}
		if got != family {
			t.Errorf("alias for %q = %q, want %q", enum, got, family)
		}
	}

	// The re-folds onto M420.
	for _, enum := range []string{
		"MODEL_PLACEHOLDER_M420", "MODEL_PLACEHOLDER_M427", "MODEL_PLACEHOLDER_M437",
		"MODEL_PLACEHOLDER_M438", "MODEL_PLACEHOLDER_M670",
	} {
		got, ok := current.Models[enum]
		if !ok {
			t.Errorf("the 1.5.21 alias map has no %q", enum)
			continue
		}
		if got != "MODEL_PLACEHOLDER_M420" {
			t.Errorf("alias for %q = %q, want MODEL_PLACEHOLDER_M420", enum, got)
		}
	}

	// The map shrank by the aliases of the two retired families.
	if got, want := len(current.Models), 48; got != want {
		t.Errorf("the 1.5.21 alias map has %d entries, want %d", got, want)
	}
	if got, want := len(previous.Models), 56; got != want {
		t.Errorf("the fixture 1.5.19 alias map has %d entries, want %d — the fixture changed", got, want)
	}
	if got, want := len(current.ModelProfiles), 11; got != want {
		t.Errorf("the 1.5.21 document has %d families, want %d", got, want)
	}

	// The table agrees with the document about the two renamed families.
	for _, name := range []string{"MODEL_PLACEHOLDER_M322", "MODEL_PLACEHOLDER_M420"} {
		raw, ok := current.ModelProfiles[name]["CASCADE_USE_EXPERIMENT_CHECKPOINTER"]
		if !ok {
			continue
		}
		text, ok := payloadString(raw)
		if !ok {
			t.Fatalf("%s: payload is not a string", name)
		}
		want := parsePayload(t, text).asProfile()
		got, ok := profiles[name]
		if !ok {
			t.Errorf("the clone has no profile %q", name)
			continue
		}
		compareProfiles(t, name, want, got)
	}

	// The concrete consequence: the 3.8 Flash hard limit.
	const flash = "gemini-3.8-flash-high"
	limit := For(flash)
	if got, want := limit.ContextWindow-limit.ReserveTokens, 223_232; got != want {
		t.Errorf("%s hard-limit checkpoint at %d, want %d", flash, got, want)
	}
	// And the Claude family's window, which moved off M417/M26.
	if got := For("claude-opus-4-6-thinking").ContextWindow; got != 250_000 {
		t.Errorf("claude-opus-4-6-thinking window = %d, want 250000 (M420)", got)
	}
}
