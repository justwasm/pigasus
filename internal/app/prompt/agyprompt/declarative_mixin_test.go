package agyprompt

// declarative_mixin_test.go — the <guidelines> override's branches.
//
// 【一手】 agy 1.5.22 — unchanged at 1.5.23 (same 7,228 B template) —
// ships a per-model `<guidelines>` override in
// model_profiles.json (MODEL_PLACEHOLDER_M432, 7,228 B) that branches on the
// declarative-mixin config. The clone renders that template verbatim
// (system_prompts/guidelines_mixin.tmpl); these tests pin each branch so a
// future edit to either the template or the data model fails here.
//
// The four branches, read off the template:
//
//	$decl == nil                        → view_file + code_search (fallback)
//	tools contain read_file             → read_file, <efficient_code_reading> emitted
//	tools contain neither read nor view → <efficient_code_reading> suppressed
//	a section named code_quality        → the built-in <code_quality> suppressed

import (
	"strings"
	"testing"
)

// guidelinesSection returns the <guidelines> block from a built prompt.
func guidelinesSection(t *testing.T, o Options) string {
	t.Helper()
	got := Build(o)
	i := strings.Index(got, "<guidelines>")
	if i < 0 {
		t.Fatal("prompt has no <guidelines> section")
	}
	j := strings.Index(got[i:], "</guidelines>")
	if j < 0 {
		t.Fatal("<guidelines> is not closed")
	}
	return got[i : i+j+len("</guidelines>")]
}

// basePromptOptions is the minimum Options Build needs.
func basePromptOptions() Options {
	return Options{
		OSVersion:      "mac",
		Workspaces:     []string{"/tmp/w"},
		CWD:            "/tmp/w",
		AppDataDir:     "/a",
		ConversationID: "c",
		ArtifactDir:    "/a/brain/c",
	}
}

// TestGuidelines_NilMixinTakesTheFallbackBranch pins the no-config branch:
// the reference then names view_file and treats code_search as available.
func TestGuidelines_NilMixinTakesTheFallbackBranch(t *testing.T) {
	o := basePromptOptions()
	o.DeclarativeMixin = nil
	body := guidelinesSection(t, o)

	if !strings.Contains(body, "Call view_file with StartLine") {
		t.Error("nil mixin should name view_file")
	}
	if strings.Contains(body, "Call read_file with StartLine") {
		t.Error("nil mixin must not name read_file")
	}
	if !strings.Contains(body, "<efficient_code_reading>") {
		t.Error("nil mixin enables code_search, so efficient_code_reading stays")
	}
}

// TestGuidelines_ReadFileMixinNamesReadFile pins the measured 1.5.22 case: a
// tool list with read_file makes the section name read_file.
func TestGuidelines_ReadFileMixinNamesReadFile(t *testing.T) {
	o := basePromptOptions()
	o.DeclarativeMixin = &DeclarativeMixinConfig{Tools: []MixinTool{{Name: "read_file"}}}
	body := guidelinesSection(t, o)

	if !strings.Contains(body, "Call read_file with StartLine") {
		t.Error("read_file mixin should name read_file")
	}
	if strings.Contains(body, "Call view_file with StartLine") {
		t.Error("read_file mixin must not name view_file")
	}
}

// TestGuidelines_NoReadToolSuppressesEfficientCodeReading pins the branch where
// the config declares neither read_file nor view_file: the section disappears.
func TestGuidelines_NoReadToolSuppressesEfficientCodeReading(t *testing.T) {
	o := basePromptOptions()
	o.DeclarativeMixin = &DeclarativeMixinConfig{Tools: []MixinTool{{Name: "run_command"}}}
	body := guidelinesSection(t, o)

	if strings.Contains(body, "<efficient_code_reading>") {
		t.Error("with neither read_file nor view_file, efficient_code_reading must be suppressed")
	}
}

// TestGuidelines_NativeSectionIsNotRepeated pins the suppression rule: a
// config that already declares code_quality does not get the built-in block,
// and the other two sections are unaffected.
func TestGuidelines_NativeSectionIsNotRepeated(t *testing.T) {
	o := basePromptOptions()
	o.DeclarativeMixin = &DeclarativeMixinConfig{
		Tools:          []MixinTool{{Name: "read_file"}},
		PromptSections: []MixinPromptSection{{BuiltinName: "code_quality"}},
	}
	body := guidelinesSection(t, o)

	if strings.Contains(body, "<code_quality>") {
		t.Error("a natively declared code_quality must not be repeated")
	}
	if !strings.Contains(body, "<final_answer_accuracy>") {
		t.Error("final_answer_accuracy was not declared, so it should still be emitted")
	}
	if !strings.Contains(body, "<efficient_code_reading>") {
		t.Error("efficient_code_reading was not declared, so it should still be emitted")
	}
}

// TestGuidelines_CustomTitleAlsoSuppresses pins the second half of the rule:
// the template matches a section's builtin name OR its custom title.
func TestGuidelines_CustomTitleAlsoSuppresses(t *testing.T) {
	o := basePromptOptions()
	o.DeclarativeMixin = &DeclarativeMixinConfig{
		Tools:          []MixinTool{{Name: "read_file"}},
		PromptSections: []MixinPromptSection{{Title: "final_answer_accuracy"}},
	}
	body := guidelinesSection(t, o)

	if strings.Contains(body, "<final_answer_accuracy>") {
		t.Error("a section whose custom title is final_answer_accuracy must suppress the built-in")
	}
}

// TestGuidelines_DefaultMatchesTheMeasuredRequest pins the shipped default:
// DefaultOptions carries the config the live 1.5.22 request had, so the
// section is the measured 4,364 bytes and names read_file.
func TestGuidelines_DefaultMatchesTheMeasuredRequest(t *testing.T) {
	o := DefaultOptions("/tmp/w", "/a", "c")
	body := guidelinesSection(t, o)

	// 4,364 B is the body the live 1.5.22 request carried; the tags add 24.
	if got, want := len(body), 4364+len("<guidelines>")+len("</guidelines>"); got != want {
		t.Errorf("<guidelines> block = %d B, want %d (measured 1.5.22)", got, want)
	}
	if !strings.Contains(body, "Call read_file with StartLine") {
		t.Error("the default must name read_file, as the measured request did")
	}
}
