package modelctx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestProfilesDeltaFromThe1522Document pins what moved between the 1.5.22
// document and the 1.5.23 one the table is pinned to now.
//
// 【一手】 both documents are committed verbatim
// (testdata/model_profiles_1.5.22.json and model_profiles_1.5.23.json). Unlike
// 1.5.22 — where the catalogue did not move at all — this release moved it:
//
//   - two families arrived, MODEL_PLACEHOLDER_M736 and MODEL_PLACEHOLDER_M737,
//     each with its own 512 000-token SAME_MODEL checkpointer payload;
//   - both are identity aliases (M736 → M736, M737 → M737), so no existing
//     alias re-folded onto them;
//   - nothing was retired, and no other family's payload changed.
//
// So the numbers the clone derives for the catalogue it already resolved are
// unchanged; only M736/M737 are new. This test exists so a later re-copy that
// silently moves a checkpoint number — or drops one of the new families —
// fails here rather than in production.
func TestProfilesDeltaFromThe1522Document(t *testing.T) {
	previous := loadDocumentAt(t, "model_profiles_1.5.22.json")
	// Pinned to the 1.5.23 document rather than loadDocument(t), which
	// follows the live baseline: a test called "delta from 1.5.22" that
	// reads the newest document silently becomes a second copy of the
	// newest delta test and stops testing 1.5.23 at all. This is the same
	// mistake profiles_1519_test.go was fixed for.
	current := loadDocumentAt(t, "model_profiles_1.5.23.json")

	// The alias map grew by exactly the two new identities, and every
	// pre-existing alias still points where it did.
	if got, want := len(current.Models), len(previous.Models)+2; got != want {
		t.Errorf("the 1.5.23 alias map has %d entries, the 1.5.22 one had %d (+2 expected)", got, len(previous.Models))
	}
	for enum, family := range previous.Models {
		if current.Models[enum] != family {
			t.Errorf("alias %q = %q at 1.5.23, was %q at 1.5.22", enum, current.Models[enum], family)
		}
	}
	for _, name := range []string{"MODEL_PLACEHOLDER_M736", "MODEL_PLACEHOLDER_M737"} {
		if got, ok := current.Models[name]; !ok {
			t.Errorf("the 1.5.23 alias map is missing the new identity alias %q", name)
		} else if got != name {
			t.Errorf("alias %q folds onto %q at 1.5.23; it is an identity alias", name, got)
		}
		if _, ok := previous.Models[name]; ok {
			t.Errorf("the 1.5.22 fixture already carried %q — the fixture changed", name)
		}
	}

	// Same shape for the family map: two new entries carrying a payload,
	// and no pre-existing entry changed size or vanished.
	if got, want := len(current.ModelProfiles), len(previous.ModelProfiles)+2; got != want {
		t.Errorf("the 1.5.23 document has %d families, the 1.5.22 one had %d (+2 expected)", got, len(previous.ModelProfiles))
	}
	for name, entry := range previous.ModelProfiles {
		got, ok := current.ModelProfiles[name]
		if !ok {
			t.Errorf("the 1.5.23 document dropped the family %q", name)
			continue
		}
		if len(got) != len(entry) {
			t.Errorf("the family %q changed between 1.5.22 and 1.5.23", name)
		}
	}

	// And the alias chain the clone ships resolves both to a profile with
	// the payload's own numbers rather than a copied guess. Resolved through
	// the alias map, not the family table: M736 is a *family* at 1.5.23 and
	// an alias of M427 at 1.5.24, so a family-table lookup would assert
	// something 1.5.24 retired. What must not move is the payload.
	for _, name := range []string{"MODEL_PLACEHOLDER_M736", "MODEL_PLACEHOLDER_M737"} {
		family, ok := profileAliases[name]
		if !ok {
			t.Errorf("the clone has no alias for %q", name)
			continue
		}
		p, ok := profiles[family]
		if !ok {
			t.Errorf("the clone has no profile for %q (alias target %q)", name, family)
			continue
		}
		if p.MaxTokenLimit != 512000 || p.MaxOutputTokens != 32768 {
			t.Errorf("%s window = %d/%d, want 512000/32768", name, p.MaxTokenLimit, p.MaxOutputTokens)
		}
		if p.Strategy != StrategySameModel || !p.IsSync || !p.UseLastPlannerModel {
			t.Errorf("%s payload is not the SAME_MODEL synchronous one: %+v", name, p)
		}
	}

	// The concrete consequence for a catalogue the clone already served:
	// unchanged. A regression that re-folds an existing alias onto M736 or
	// M737 would move these numbers, so they are asserted here too.
	const flash = "gemini-3.8-flash-high"
	limit := For(flash)
	if got, want := limit.ContextWindow-limit.ReserveTokens, 223_232; got != want {
		t.Errorf("%s hard-limit checkpoint at %d, want %d", flash, got, want)
	}
	if got := For("claude-opus-4-6-thinking").ContextWindow; got != 250_000 {
		t.Errorf("claude-opus-4-6-thinking window = %d, want 250000 (M420)", got)
	}
}

// TestProfilesFlagDeltaFromThe1522Document pins the flag-layer movement the
// 1.5.23 document carries, read straight from the raw JSON the catalogue
// model deliberately does not model.
//
// 【一手】 three `hats-survey-*` settings arrived, `agy-plugin-shelves`
// re-published its shelf catalogue, and subclients.CLI gained
// `enable-remote-conversation-terminal`. Pieces of that movement are pinned
// because a silent re-copy is exactly how a flag layer drifts unnoticed.
func TestProfilesFlagDeltaFromThe1522Document(t *testing.T) {
	prevBase := baseFlags(t, "model_profiles_1.5.22.json")
	curBase := baseFlags(t, "model_profiles_1.5.23.json")

	for _, flag := range []string{
		"hats-survey-cooldown-days",
		"hats-survey-min-delay-minutes",
		"hats-survey-sample-percent",
	} {
		if _, ok := prevBase[flag]; ok {
			t.Errorf("the 1.5.22 document already carried %q", flag)
		}
		if _, ok := curBase[flag]; !ok {
			t.Errorf("the 1.5.23 document is missing %q", flag)
		}
	}

	// The shelves catalogue is the one flag whose VALUE moved; a size
	// check is enough to catch a copy that re-used the old payload.
	prevShelves, ok := prevBase["agy-plugin-shelves"]
	if !ok {
		t.Fatal("the 1.5.22 fixture does not carry agy-plugin-shelves — the fixture changed")
	}
	curShelves, ok := curBase["agy-plugin-shelves"]
	if !ok {
		t.Fatal("the 1.5.23 document is missing agy-plugin-shelves")
	}
	if len(curShelves) <= len(prevShelves) {
		t.Errorf("agy-plugin-shelves did not grow: %d bytes at 1.5.23, %d at 1.5.22", len(curShelves), len(prevShelves))
	}
}

// subclientFlags reads one subclient's raw object out of a committed
// document, keyed by flag name.
func subclientFlags(t *testing.T, name, subclient string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var doc struct {
		Subclients map[string]map[string]json.RawMessage `json:"subclients"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	got, ok := doc.Subclients[subclient]
	if !ok {
		t.Fatalf("%s carries no subclient %q", name, subclient)
	}
	return got
}

// TestSubclientFlagDeltaFromThe1522Document pins the one CLI-subclient flag
// 1.5.23 added. It is a separate test because the `base` block above and this
// block are different objects with the same kind of content.
func TestSubclientFlagDeltaFromThe1522Document(t *testing.T) {
	prev := subclientFlags(t, "model_profiles_1.5.22.json", "CLI")
	cur := subclientFlags(t, "model_profiles_1.5.23.json", "CLI")

	const flag = "enable-remote-conversation-terminal"
	if _, ok := prev[flag]; ok {
		t.Errorf("the 1.5.22 CLI subclient already carried %q", flag)
	}
	if _, ok := cur[flag]; !ok {
		t.Errorf("the 1.5.23 CLI subclient is missing %q", flag)
	}
	if len(cur) != len(prev)+1 {
		t.Errorf("the 1.5.23 CLI subclient has %d flags, the 1.5.22 one had %d (+1 expected)", len(cur), len(prev))
	}
}
