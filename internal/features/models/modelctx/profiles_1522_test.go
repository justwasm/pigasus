package modelctx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// baseFlags reads the raw `base` object of one committed document, keyed by
// flag name. The `document` type models only the fields the catalogue needs,
// so the flag layer has to be read raw.
func baseFlags(t *testing.T, name string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var doc struct {
		Base map[string]json.RawMessage `json:"base"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return doc.Base
}

// TestProfilesDeltaFromThe1521Document pins what moved between the 1.5.21
// document and the 1.5.22 one the table is pinned to now.
//
// 【一手】 both documents are committed verbatim
// (testdata/model_profiles_1.5.21.json and model_profiles_1.5.22.json). The
// catalogue itself did NOT move: `model_profiles`, `models`, `os` and
// `enterprise` are byte-identical to 1.5.21's. Three things changed in the
// FLAG layer, and all three are why this test exists rather than a silent
// re-copy:
//
//   - base.enable-command-assessor was removed;
//   - base.enable-file-viewer-keyboard-navigation arrived;
//   - base.enable-remote-agent-model-fallback arrived;
//   - subclients.CLI.cli-seasonal-theme-periods rolled from the halloween
//     window to the winter one (winter=2026-12-05..2027-01-01).
//
// So every checkpoint number the clone derives is unchanged from 1.5.21;
// only the flag layer moved, exactly as it did between 1.5.19 and 1.5.20.
func TestProfilesDeltaFromThe1521Document(t *testing.T) {
	previous := loadDocumentAt(t, "model_profiles_1.5.21.json")
	// Pinned to the 1.5.22 document rather than loadDocument(t), which
	// follows the current baseline; a later bump must not silently turn
	// this delta test into a comparison against itself.
	current := loadDocumentAt(t, "model_profiles_1.5.22.json")

	// The catalogue is what the clone hangs its numbers off, and it is
	// unchanged — pinned here so a later re-copy that silently moved a
	// checkpoint number fails.
	if len(current.Models) != len(previous.Models) {
		t.Errorf("the 1.5.22 alias map has %d entries, the 1.5.21 one had %d",
			len(current.Models), len(previous.Models))
	}
	for enum, family := range previous.Models {
		if current.Models[enum] != family {
			t.Errorf("alias %q = %q at 1.5.22, was %q at 1.5.21", enum, current.Models[enum], family)
		}
	}
	if len(current.ModelProfiles) != len(previous.ModelProfiles) {
		t.Errorf("the 1.5.22 document has %d families, the 1.5.21 one had %d",
			len(current.ModelProfiles), len(previous.ModelProfiles))
	}
	for name, entry := range previous.ModelProfiles {
		got, ok := current.ModelProfiles[name]
		if !ok {
			t.Errorf("the 1.5.22 document dropped the family %q", name)
			continue
		}
		if len(got) != len(entry) {
			t.Errorf("the family %q changed between 1.5.21 and 1.5.22", name)
		}
	}

	// The concrete consequence: the 3.8 Flash hard limit and the Claude
	// window are the same numbers the 1.5.21 table derived.
	const flash = "gemini-3.8-flash-high"
	limit := For(flash)
	if got, want := limit.ContextWindow-limit.ReserveTokens, 223_232; got != want {
		t.Errorf("%s hard-limit checkpoint at %d, want %d", flash, got, want)
	}
	if got := For("claude-opus-4-6-thinking").ContextWindow; got != 250_000 {
		t.Errorf("claude-opus-4-6-thinking window = %d, want 250000 (M420)", got)
	}
}

// TestProfilesFlagDeltaFromThe1521Document pins the flag-layer movement the
// 1.5.22 document carries, read straight from the raw JSON the delta test
// above deliberately does not model. It is the "did the flag layer move the
// way the release notes say" half.
func TestProfilesFlagDeltaFromThe1521Document(t *testing.T) {
	prevBase := baseFlags(t, "model_profiles_1.5.21.json")
	curBase := baseFlags(t, "model_profiles_1.5.22.json")

	for _, flag := range []string{"enable-file-viewer-keyboard-navigation", "enable-remote-agent-model-fallback"} {
		if _, ok := prevBase[flag]; ok {
			t.Errorf("the 1.5.21 document already carried %q", flag)
		}
		if _, ok := curBase[flag]; !ok {
			t.Errorf("the 1.5.22 document is missing %q", flag)
		}
	}
	if _, ok := curBase["enable-command-assessor"]; ok {
		t.Error("the 1.5.22 document still carries enable-command-assessor")
	}
	if _, ok := prevBase["enable-command-assessor"]; !ok {
		t.Error("the 1.5.21 fixture does not carry enable-command-assessor — the fixture changed")
	}
}
