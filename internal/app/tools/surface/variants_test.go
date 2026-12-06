package surface

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/app/tools"
)

// Cycle 306 — the binary holds a second variant of four model-facing tool
// descriptions. The fixture (tool_variants_1.4.7.json) is evidence of what the
// 1.4.7/1.4.8 binaries carried, and its addresses were re-derived at 1.4.8.
//
// # The 1.5.23 correction
//
// Until this cycle the tests below asserted that the clone ships the fixture's
// *default* variant. 【一手】 a live 1.5.23 request body on 2026-12-03 shows that
// premise is gone for all four tools:
//
//	run_command       397 B default → now 499 B, which IS the old alternate
//	send_message       89 B default → now  87 B, a THIRD text
//	manage_subagents  261 B default → now 232 B, a THIRD text
//	edit_file         393 B default → now 823 B, a THIRD text (the Edits form)
//
// So the fixture is history, not the wire. These tests now pin the wire against
// the committed 1.5.23 capture — the same bytes the model receives — and record
// which fixture variant each text used to be, so a future reader can see the
// movement rather than a mystery number.

// shippedDescriptions reads the declaration map the model receives.
func shippedDescriptions() map[string]string {
	out := map[string]string{}
	for _, d := range ModelDeclarations() {
		out[d.Name] = d.Description
	}
	return out
}

// TestShippedDeclarationMatchesThe1523Capture is the gate that replaces
// "is it the default variant": the shipped text must be the captured text,
// byte for byte. This is what would have caught the 1.5.14 drift.
func TestShippedDeclarationMatchesThe1523Capture(t *testing.T) {
	var captured []ModelToolDecl
	if err := json.Unmarshal(ModelTools1523JSON(), &captured); err != nil {
		t.Fatalf("parse the 1.5.23 capture: %v", err)
	}
	shipped := shippedDescriptions()
	for _, c := range captured {
		got, ok := shipped[c.Name]
		if !ok {
			t.Errorf("%s is in the capture but is not declared", c.Name)
			continue
		}
		if got != c.Description {
			t.Errorf("%s description differs from the 1.5.23 capture (%d B shipped, %d B captured)",
				c.Name, len(got), len(c.Description))
		}
	}
}

// TestEveryReferenceVariantIsDeclared keeps the fixture useful as history: a
// tool the fixture describes must still be a declared tool, so the provenance
// note cannot rot into a description of something that no longer exists.
func TestEveryReferenceVariantIsDeclared(t *testing.T) {
	shipped := shippedDescriptions()
	for name := range tools.ReferenceVariants() {
		if _, ok := shipped[name]; !ok {
			t.Errorf("%s has a recorded variant but is not a declared tool", name)
		}
	}
}

// TestTheFourVariantToolsMovedAwayFromTheDefault pins the 1.5.23 finding so it
// cannot silently revert: none of the four tools ships the fixture's default
// text any more, and three of them do not ship the alternate either.
func TestTheFourVariantToolsMovedAwayFromTheDefault(t *testing.T) {
	shipped := shippedDescriptions()
	for name, variant := range tools.ReferenceVariants() {
		got, ok := shipped[name]
		if !ok {
			continue
		}
		if len(got) == variant.DefaultLength {
			t.Errorf("%s ships a %d B description, which is the 1.4.7 default length again — re-capture and re-check",
				name, len(got))
		}
	}
	// run_command is the one tool whose new text IS the old alternate; the
	// other three are third texts, which is why this is asserted separately
	// rather than folded into the loop above.
	if v, ok := tools.ReferenceVariants()["run_command"]; ok {
		if shipped["run_command"] != v.AlternateText {
			t.Errorf("run_command no longer ships the alternate text; the 1.5.23 capture says it does")
		}
	}
}

// The catalogue's descriptions come from the descriptions fixture, which now
// carries the default variant. This test makes the two fixtures agree: the
// catalogue must not advertise a text the reference does not send.
func TestCatalogueDescriptionsAreTheDefaultVariant(t *testing.T) {
	reg := Catalog(t.TempDir())
	for name, variant := range tools.ReferenceVariants() {
		tool, ok := reg.Get(name)
		if !ok {
			continue // edit_file is model-facing, not an advertised name
		}
		if got := tools.Describe(tool); got == variant.AlternateText {
			t.Errorf("%s: the catalogue advertises the alternate variant", name)
		}
	}
}

// The descriptions fixture (tool_descriptions_1.4.7.json) is a second, older
// view of the same surface. It no longer agrees with the wire, and this test
// records that rather than demanding agreement: 【一手】 at 1.5.23 three of the
// four tools moved to texts neither old fixture has, so a length equality check
// here would be asserting a fact the reference stopped having.
//
// What still has to hold is that the fixture has not been silently edited to
// match the wire — the two are independent evidence of different releases.
func TestDescriptionsFixtureIsNotEditedToMatchTheWire(t *testing.T) {
	descriptions := tools.ReferenceDescriptions()
	decls := shippedDescriptions()
	var drifted, agree int
	for name := range tools.ReferenceVariants() {
		desc, ok := descriptions[name]
		if !ok {
			continue
		}
		if len(desc.Text) == len(decls[name]) && desc.Text == decls[name] {
			agree++
		} else {
			drifted++
		}
	}
	if agree == 0 && drifted == 0 {
		t.Fatal("no description was compared; the fixtures or the declaration list changed shape")
	}
	// At 1.5.23 all four moved, so agreement would mean something reverted the
	// wire to a 1.4.7 text.
	if agree > 0 {
		t.Errorf("%d description(s) still equal the 1.4.7 fixture; the 1.5.23 wire moved them", agree)
	}
}

// The reference's own fixture carries the variant's provenance; the surface
// reads it through the contract package's door.
func TestVariantsFixtureCarriesItsProvenance(t *testing.T) {
	source, defaultState := tools.ReferenceVariantsDoc()
	if source == "" {
		t.Error("the variants fixture carries no source text")
	}
	if defaultState == "" {
		t.Error("the variants fixture carries no default-state text")
	}
	if !strings.Contains(source, "1.4") {
		t.Errorf("the variants fixture names no reference version: %q", source)
	}
}
