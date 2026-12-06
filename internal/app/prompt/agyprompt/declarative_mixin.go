package agyprompt

// declarative_mixin.go — the reference's declarative-mixin config, as far as
// the <guidelines> override template reads it.
//
// 【一手】 agy 1.5.22 embeds a per-model `<guidelines>` override in
// model_profiles.json: `model_profiles.MODEL_PLACEHOLDER_M432
// .template__system_prompts__guidelines` (7,228 B). It is a full replacement
// for guidelines.tmpl — same three bullets, then up to three extra sections —
// and it branches on `.CascadeConfig.GetPlannerConfig.GetDeclarativeMixinConfig`:
//
//   - a prompt section the config declares natively is NOT repeated: a config
//     listing "code_quality" suppresses the built-in <code_quality> block, and
//     likewise for final_answer_accuracy and efficient_code_reading;
//   - <efficient_code_reading> is emitted only when the config's tool list has
//     read_file or view_file, and it names read_file when that is present,
//     else view_file;
//   - with no declarative config at all, the reference takes its fallback
//     branch: view_file, and code_search available.
//
// The template is embedded verbatim as
// system_prompts/guidelines_mixin.tmpl (see PROVENANCE.md), and this file
// supplies the data it reads. Rendering the real template rather than
// re-implementing its conditionals is deliberate: the branches are the
// reference's, and a hand-written copy would drift on the next revision.

// DeclarativeMixinConfig is the declarative-mixin configuration the reference
// receives from its server and hands to the prompt templates.
//
// Only the fields the <guidelines> override reads are modelled.
type DeclarativeMixinConfig struct {
	// PromptSections are the sections the model was configured with. A
	// BuiltinName that matches one of the built-in sections suppresses that
	// section (the reference does not repeat a section the config already
	// declares), and a Custom Title can do the same.
	PromptSections []MixinPromptSection
	// Tools are the tool names the model was configured with, e.g.
	// "read_file". The <guidelines> override uses them to decide whether
	// <efficient_code_reading> is emitted at all and which tool it names.
	Tools []MixinTool
}

// MixinPromptSection is one declarative prompt section.
type MixinPromptSection struct {
	BuiltinName string
	Title       string
}

// MixinTool is one declarative tool.
type MixinTool struct {
	Name string
}

// GetPromptSections backs the template's `$decl.GetPromptSections`.
func (c DeclarativeMixinConfig) GetPromptSections() []MixinPromptSection { return c.PromptSections }

// GetTools backs the template's `$decl.GetTools`.
func (c DeclarativeMixinConfig) GetTools() []MixinTool { return c.Tools }

// GetBuiltinName backs `$s.GetBuiltinName` in the template range.
func (s MixinPromptSection) GetBuiltinName() string { return s.BuiltinName }

// GetCustom backs `$s.GetCustom`, which the template then reads `.GetTitle`
// from. A section with no title answers with an empty one.
func (s MixinPromptSection) GetCustom() MixinCustom { return MixinCustom{Title: s.Title} }

// MixinCustom backs `$s.GetCustom().GetTitle()`.
type MixinCustom struct {
	Title string
}

// GetTitle backs `$custom.GetTitle`.
func (c MixinCustom) GetTitle() string { return c.Title }

// GetName backs `$t.GetName` in the template's tool range.
func (t MixinTool) GetName() string { return t.Name }

// DefaultDeclarativeMixin is the config the measured request carried at 1.5.22,
// re-checked at 1.5.23: MODEL_PLACEHOLDER_M432 still ships the same 7,228-byte
// template, so the config stands unchanged.
//
// The request emitted <efficient_code_reading> naming `read_file` and emitted
// <code_quality> and <final_answer_accuracy>, so:
//
//   - no section named code_quality / final_answer_accuracy (they were not
//     suppressed), and
//   - the tool list had read_file but not view_file (that is what makes
//     $readTool "read_file").
//
// A nil DeclarativeMixin is a different state and reproduces the reference's
// no-config fallback (view_file, code_search). DefaultOptions fills this in so
// the shipped prompt is the measured one.
func DefaultDeclarativeMixin() *DeclarativeMixinConfig {
	return &DeclarativeMixinConfig{
		Tools: []MixinTool{{Name: "read_file"}},
	}
}
