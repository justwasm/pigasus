// Package agyprompt reproduces the system prompt the Antigravity CLI sends.
//
// The prompt is not a frozen string in the reference. The CLI carries Go
// text/template sources under
// google3/third_party/jetski/prompt/template_provider/templates/ and renders
// the prompt from them at request time. This package does the same: the
// recovered templates are embedded by internal/agytemplates (see
// internal/agytemplates/templates/PROVENANCE.md for the extraction recipe and
// the digests) and rendered through text/template.
//
// The CLI composes twelve XML-tagged sections in a fixed order:
//
//	<identity><terminal_sandbox><artifacts><conversation_transcript>
//	<guidelines><communication_style><slash_commands><messaging><subagents>
//	<user_rules><skills><user_information>
//
// Seven of them come from a recovered template — identity, artifacts,
// conversation_transcript, guidelines, communication_style, slash_commands
// and skills. The rest have no template next to them in the binary and stay
// as they were:
//
//	terminal_sandbox, messaging, subagents — literal prompt text in the
//	  reference binary;
//	user_rules, user_information — assembled from the host, not from a file.
//
// The ground truth is the captured request body:
// testdata/capture_1.5.14.txt.
// Rendering the reference's own templates reproduces it byte for byte —
// see TestBuildMatchesCapture.
//
// 1.5.5 vs 1.4.6: the reference added CAPTCHA / anti-bot challenge guidelines
// and updated prompt experiment switches (generic-system-prompt, generative UI).
//
// agy sends tool declarations separately (twelve of them, as
// functionDeclarations); they are NOT part of this text.
//
// Build is the only entry point. Options carries the dynamic inputs; pass the
// zero value's siblings (DefaultOptions) to get what the reference emits on a
// host with no custom subagents.
package agyprompt

import (
	"embed"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"
)

//go:embed sections/*.txt
var sectionFS embed.FS

// Skill is one entry of the prompt's "Available skills" list.
type Skill struct {
	Name        string
	Path        string // the skill's SKILL.md
	Description string
}

// Subagent is one entry of the prompt's "Available subagents" list.
type Subagent struct {
	Name        string
	Description string
}

// Options is the dynamic input of the prompt. The zero value is not valid:
// use DefaultOptions and override what differs.
type Options struct {
	// OSVersion is what agy prints in "The USER's OS version is %s." — it uses
	// short names ("mac", "linux"), not uname strings.
	OSVersion string
	// Workspaces are the absolute workspace roots. agy prints each as a
	// bullet; the capture shows exactly one.
	Workspaces []string
	// CWD is the command working directory.
	CWD string
	// AppDataDir is the agy config home (~/.gemini/antigravity-cli).
	AppDataDir string
	// ConversationID identifies the conversation that owns ArtifactDir.
	ConversationID string
	// ArtifactDir defaults to AppDataDir/brain/ConversationID when empty.
	ArtifactDir string
	// Skills populate the "Available skills" list, in agy's order.
	Skills []Skill
	// Subagents populate the "Available subagents" list. The reference always
	// lists at least self, research and image-generator.
	Subagents []Subagent
	// UserRules populate the <user_rules> section: AGENTS.md / GEMINI.md
	// files discovered from the workspace and the global config home.
	UserRules []UserRule
	// SlashCommands populate the "Available slash commands you can recommend
	// to the user" list. DefaultOptions fills in the reference's nine.
	SlashCommands []SlashCommand

	// The flags below are the branches the recovered templates take. The
	// reference reads them from its cascade configuration (fetched from the
	// server) and its experiment list; the clone has no server, so they are
	// inputs. Every default reproduces the captured 1.5.5 request.

	// Autonomous renders the prompt for an agent that cannot ask the user
	// anything. The reference's own value is false for the CLI.
	Autonomous bool
	// SupportsLatex adds the LaTeX paragraphs to <communication_style> and
	// <artifacts>. The captured request does not have them.
	SupportsLatex bool
	// PlanModel selects the "CRITICAL INSTRUCTION 1/2" block in
	// <communication_style>. The reference adds it for a handful of
	// MODEL_PLACEHOLDER_* plan models; the captured request has none.
	PlanModel string
	// PlanningMode enables /plan mode prompt artifacts (task.md,
	// implementation_plan.md, walkthrough.md) appended to <artifacts>.
	PlanningMode bool
	// Persona configures the active persona profile ("engineering", "knowledge-work", "data", "science", "design").
	Persona string
	// ProductSkin configures the product skin:
	// 1: PRODUCT_SKIN_DEVELOPER (Software Engineering)
	// 2: PRODUCT_SKIN_NON_TECHNICAL (Knowledge Work)
	ProductSkin int
	// Experiments maps an experiment name to its enabled state. The only one
	// the recovered templates ask about is "enable-url-artifacts".
	Experiments map[string]bool
	// ArtifactDirectoryPath is the path the <artifacts> section names. The
	// reference puts a literal "<appDataDir>/brain/<conversation-id>" there
	// — the same literal is in the binary next to the templates — so the
	// default is that placeholder and not the real directory.
	ArtifactDirectoryPath string
	// TranscriptLogsPath is the path the <conversation_transcript> section
	// names; the reference's literal is
	// "<appDataDir>/brain/<conversation-id>/.system_generated/logs".
	TranscriptLogsPath string
	// Sandboxed controls whether <terminal_sandbox> is rendered. Since AGY
	// 1.5.9, terminal sandbox instructions are only included when running in
	// sandboxed mode.
	//
	// The section's text is NOT byte-identical to 1.5.18: that release deleted
	// the "Bypass Sandbox Mode" bullet, because the reference ships no bypass —
	// a command its sandbox blocks simply cannot be run, so the bullet described
	// a capability the binary does not have. pigasus keeps the bypass (the
	// reference's own 1.4.6-1.5.17 `BypassSandbox` parameter, honoured per call
	// by sandbox.CheckCommandWithBypass), so the section must keep saying what
	// it does: a model told only about the standard mode would report a block
	// as final instead of asking for the one call that needs to leave.
	Sandboxed bool
	// WorkEfficiently controls whether <work_efficiently> is rendered (AGY 1.5.13+ / 1.5.14).
	WorkEfficiently bool
	// DeclarativeMixin is the reference's declarative-mixin config: the prompt
	// sections and tools the model was configured with. The 1.5.22
	// <guidelines> override template (system_prompts/guidelines_mixin.tmpl)
	// branches on it — a section the config already declares natively is not
	// repeated, and the tool list decides whether <efficient_code_reading> is
	// emitted and whether it says read_file or view_file.
	//
	// Nil is a real state, not "unset": the reference then takes its
	// no-declarative-config branch (view_file, code_search available).
	// DefaultOptions fills the measured 1.5.22 config (read_file, no native
	// sections), so the shipped prompt is the observed one.
	DeclarativeMixin *DeclarativeMixinConfig
	// SectionOrder overrides the tag emission order. When empty, sectionOrder is used.
	SectionOrder []string
	// KnowledgeDirectoryPath and MetadataFileName feed the reference's
	// test_funcmap.tmpl, a self-check template that is not part of the
	// shipped prompt.
	KnowledgeDirectoryPath string
	MetadataFileName       string
}

// WorkEfficientlyText is the exact text of <work_efficiently> introduced in AGY 1.5.13
// and present in 1.5.14 (cortex/core/prehooks/work_efficiently_reminder_hook.go).
const WorkEfficientlyText = "Every turn re-sends the whole conversation, so batch: in each turn, issue in parallel every independent search, read and edit or write you need next. Run all independent search operations at once; read all needed files (data, documents, references, source) in the same turn; read whole files within the max limit of your tool to read files, otherwise substantial ranges per read, plus the top of the file (for headers) if you may edit it; create or edit all files in one turn. In the shell, chain dependent steps with `&&` and independent checks with `;` so execution, validation, and status or diff checks happen in a single command across all affected targets; when a command fails, fix all reported errors before re-running. Never one call per turn; never repeat a search or re-read content you already know that hasn't changed. Working efficiently never means skipping checks to save turns; don't re-run passing tests or diffs without new edits."

// sectionOrder is the order agy emits its tags in.
var sectionOrder = []string{
	"identity",
	"terminal_sandbox",
	"artifacts",
	"conversation_transcript",
	"guidelines",
	"work_efficiently",
	"communication_style",
	"slash_commands",
	"messaging",
	"subagents",
	"skills",
	"user_rules",
	"cli_overrides",
	"user_information",
}

// Build renders the full prompt. Sections are joined with a single newline and
// the result has no trailing newline, matching the captured request byte for
// byte (see TestBuildMatchesCapture).
func Build(o Options) string {
	sections := Sections(o)
	var b strings.Builder
	for i, s := range sections {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(s.Text)
	}
	return b.String()
}

// Section is one XML section of the rendered prompt, as Build emits it.
//
// Text is the complete section — the opening tag, the body, the closing
// tag — so its length is exactly the bytes the request carries for this
// section. The sections' lengths do not quite sum to len(Build(o)): Build
// joins them with a newline, so the total is the sum plus one byte per
// boundary. That is the one byte of the rendered prompt no section owns,
// and a reader who compares the two numbers should expect it rather than
// read it as a measurement error.
type Section struct {
	// Name is the tag's name, without the angle brackets.
	Name string
	// Body is the section's content between the tags.
	Body string
	// Text is the whole section, tags included.
	Text string
}

// Sections returns the sections Build emits, in the order it emits them.
//
// The inclusion rules live in Build alone: a section is here exactly when
// Build would write it, which is what makes this safe to measure against
// a real request. Callers that want a breakdown of the prompt's bytes —
// /context's Wire view — read this rather than re-deriving which
// sections are present, because a second copy of the rules silently
// drifts ("sandboxed", "work_efficiently", "user_rules" each have a
// condition of their own).
func Sections(o Options) []Section {
	bodies := sectionBodies(o)

	order := sectionOrder
	if len(o.SectionOrder) > 0 {
		order = o.SectionOrder
	}

	out := make([]Section, 0, len(order))
	for _, name := range order {
		if name == "terminal_sandbox" && !o.Sandboxed {
			continue
		}
		if name == "work_efficiently" && !o.WorkEfficiently {
			continue
		}
		if name == "user_rules" && len(o.UserRules) == 0 {
			continue
		}
		text := "<" + name + ">" + bodies[name] + "</" + name + ">"
		out = append(out, Section{Name: name, Body: bodies[name], Text: text})
	}
	return out
}

// KnowledgeWorkArtifactsText is the guidance appended to <artifacts> when Knowledge Work mode is active.
const KnowledgeWorkArtifactsText = `# Knowledge Work Deliverables & Workflow

When operating in Knowledge Work mode, prioritize high-value research, structured analysis, and publication-ready written deliverables:
- **Comprehensive Reports**: Format research findings, project proposals, and meeting takeaways as polished Markdown documents with clear executive summaries, key findings, and actionable recommendations.
- **Visual Artifacts**: Use mermaid diagrams (flowcharts, sequence diagrams, timelines) and carousels to present workflows, process progressions, and visual comparisons.
- **Actionable Bookmarks**: Create .url.json artifacts for any shared documents (Google Docs, Sheets, Slides, Drive folders), external research sources, dashboards, or web applications referenced or modified during the task.
- **Data Synthesis**: For quantitative data or table analysis, write focused Python or analysis scripts in scratch files to compute exact metrics rather than estimating.`

// isKnowledgeWork reports whether the prompt options request Knowledge Work mode.
func (o Options) isKnowledgeWork() bool {
	return o.ProductSkin == 2 || o.Persona == "knowledge-work" || o.Persona == "kw" || o.Persona == "non-technical"
}

// sectionBodies renders every section body once. Build and SectionBody share
// it so the /context token breakdown measures exactly the bytes Build emits.
//
// Seven sections come from the reference's own templates (see template.go);
// the rest have no recovered template and keep their frozen bodies:
//
//	terminal_sandbox, messaging, subagents — literal prompt text in the
//	  reference binary, with no template next to it;
//	user_rules, user_information — assembled from the host, not from a file.
func sectionBodies(o Options) map[string]string {
	if o.isKnowledgeWork() {
		if o.Experiments == nil {
			o.Experiments = make(map[string]bool)
		}
		o.Experiments["generic-system-prompt"] = true
		o.Experiments["enable-url-artifacts"] = true
	}

	data := o.templateOptions()
	set := newTemplateSet(data)

	slash := data
	slash.Data = o.SlashCommands
	if o.SlashCommands == nil {
		slash.Data = DefaultSlashCommands()
	}

	skills := data
	skills.Data = buildSkillsData(o.Skills)

	return map[string]string{
		"identity":                framed(renderTemplate(set, "system_prompts/identity.tmpl", data)),
		"terminal_sandbox":        mustSection("terminal_sandbox.txt"),
		"artifacts":               framed(renderArtifacts(set, data, o.PlanningMode, o.isKnowledgeWork())),
		"conversation_transcript": framed(renderTemplate(set, "system_prompts/conversation_transcript.tmpl", data)),
		"guidelines":              framed(renderTemplate(set, "system_prompts/guidelines_mixin.tmpl", data)),
		"work_efficiently":        framed(WorkEfficientlyText),
		"communication_style":     framed(renderTemplate(set, "system_prompts/communication_style.tmpl", data)),
		"slash_commands":          framed(renderTemplate(set, "system_prompts/slash_commands.tmpl", slash)),
		"messaging":               mustSection("messaging.txt"),
		"subagents":               renderSubagents(o.Subagents),
		"user_rules":              renderUserRules(o.UserRules),
		"cli_overrides":           framed(cliOverridesText),
		"skills":                  framed(renderTemplate(set, "system_prompts/skills.tmpl", skills)),
		"user_information":        renderUserInformation(o),
	}
}

// cliOverridesText is `<cli_overrides>` (【一手】 agy 1.5.22, unchanged at
// 1.5.23): the terminal
// product's overrides, which the reference emits between `<user_rules>` and
// `<user_information>`.
const cliOverridesText = `The user reads your replies in a terminal or an editor, not in the desktop app. Where the rules below conflict with other system instructions, the rules below win:
- Never write ` + "`sidecar://`" + ` links: nothing there opens them.
- Never point the user at the desktop app's UI, such as a Proceed button or a side panel: none of it exists there.`

// renderArtifacts renders the <artifacts> section, appending planning mode
// artifacts (task.md, implementation_plan.md, walkthrough.md) when planningMode is true,
// and knowledge work deliverables guidance when isKnowledgeWork is true.
func renderArtifacts(set *template.Template, data templateData, planningMode bool, isKnowledgeWork bool) string {
	base := renderTemplate(set, "system_prompts/artifacts.tmpl", data)
	if planningMode {
		planning := renderTemplate(set, "system_prompts/planning_mode_artifacts.tmpl", data)
		if strings.HasSuffix(base, "\n") {
			base = base + "\n" + planning
		} else {
			base = base + "\n\n" + planning
		}
	}
	if isKnowledgeWork {
		if strings.HasSuffix(base, "\n") {
			base = base + "\n" + KnowledgeWorkArtifactsText
		} else {
			base = base + "\n\n" + KnowledgeWorkArtifactsText
		}
	}
	return base
}

// framed is how the reference assembles a section: the opening tag, a
// newline, the rendered body, a newline, the closing tag. The frozen bodies
// in sections/ carry the same two newlines, which is why they start with one.
func framed(rendered string) string {
	return "\n" + rendered + "\n"
}

// SectionBody returns the body of one XML section exactly as Build renders it.
// The body excludes the opening and closing tags. Callers that need the full
// section size should add len("<name>")+len("</name>").
func SectionBody(o Options, name string) string {
	return sectionBodies(o)[name]
}

// agentSectionOrder is the order the reference emits the sections of a custom
// markdown agent's prompt (captured from a 1.4.3 `--agent foo -p` request,
// re-checked against a 1.4.5 live request).
// It is a different prompt, not the default prompt with the identity replaced:
// agent/artifacts/transcript/slash_commands/subagents are gone, and the
// remaining sections are reordered.
//
// <user_rules> sits between <user_information> and <skills>, exactly as in
// the default prompt, and is omitted when the user has no rule files
// (【一手】 agy 1.4.5, live `--agent` request body).
var agentSectionOrder = []string{
	"user_information",
	"user_rules",
	"skills",
	"messaging",
	"artifacts",
	"guidelines",
	"communication_style",
}

// BuildAgent renders the system prompt for a markdown custom agent. The body
// is the agent file's Markdown body; the reference splits it at level-1
// Markdown headings and wraps each part in a tag named after the heading —
// the part before the first heading keeps the literal `<System Prompt>` tag
// (with a space) — then sends seven sections in agentSectionOrder.
//
// Four differences from Build beyond the section set, all captured:
//   - `<messaging>` omits the subagent/peer-agent clauses, because a custom
//     agent cannot receive those messages.
//   - `<skills>` omits the CLI's built-in skills (everything under
//     <AppDataDir>/builtin/skills); plugin and user skills stay.
//   - `<user_rules>` is dropped when Options.UserRules is empty, like Build.
//   - the body is split at `# ` headings (see agentBlocks). Level-2 and
//     level-3 headings do not split: they stay inside the enclosing block.
func BuildAgent(body string, o Options) string {
	skills := filterBuiltinSkills(o.Skills, o.AppDataDir)
	set := newTemplateSet(o.templateOptions())
	data := o.templateOptions()
	bodies := map[string]string{
		"user_information":    renderUserInformation(o),
		"user_rules":          renderUserRules(o.UserRules),
		"skills":              renderSkills(set, o, skills),
		"messaging":           mustSection("agent_messaging.txt"),
		"artifacts":           framed(renderArtifacts(set, data, o.PlanningMode, o.isKnowledgeWork())),
		"guidelines":          framed(renderTemplate(set, "system_prompts/guidelines.tmpl", data)),
		"communication_style": framed(renderTemplate(set, "system_prompts/communication_style.tmpl", data)),
	}

	var b strings.Builder
	writeAgentBlocks(&b, body)
	writeAgentSections(&b, bodies, len(o.UserRules))
	return b.String()
}

func filterBuiltinSkills(skills []Skill, appDataDir string) []Skill {
	if appDataDir == "" {
		return skills
	}
	builtin := filepath.Join(appDataDir, "builtin", "skills")
	filtered := make([]Skill, 0, len(skills))
	for _, s := range skills {
		if strings.HasPrefix(filepath.Clean(s.Path), builtin+string(filepath.Separator)) {
			continue
		}
		filtered = append(filtered, s)
	}
	return filtered
}

func writeAgentBlocks(b *strings.Builder, body string) {
	for _, blk := range agentBlocks(body) {
		b.WriteString("<")
		b.WriteString(blk.tag)
		b.WriteString(">\n")
		b.WriteString(blk.text)
		b.WriteString("\n</")
		b.WriteString(blk.tag)
		b.WriteString(">\n")
	}
}

func writeAgentSections(b *strings.Builder, bodies map[string]string, userRulesCount int) {
	wrote := 0
	for _, name := range agentSectionOrder {
		if name == "user_rules" && userRulesCount == 0 {
			continue
		}
		if wrote > 0 {
			b.WriteString("\n")
		}
		wrote++
		b.WriteString("<")
		b.WriteString(name)
		b.WriteString(">")
		b.WriteString(bodies[name])
		b.WriteString("</")
		b.WriteString(name)
		b.WriteString(">")
	}
}

// agentBlock is one wrapped part of a custom agent's Markdown body.
type agentBlock struct {
	tag  string
	text string
}

// agentBlocks splits a custom agent's Markdown body at level-1 headings.
//
// 【一手】 agy 1.4.6, four live `--agent` request bodies
// (docs/cycles/reference-drift-146/):
//
//	"# Title\n\nText"          -> <Title>\nText\n</Title>
//	"Text only"                -> <System Prompt>\nText\n</System Prompt>
//	"Intro\n\n# Later\n\nText"  -> <System Prompt>\nIntro\n</System Prompt>
//	                              <Later>\nText\n</Later>
//	"# One\n\n## Two\n\nText"  -> <One>\n## Two\n\nText\n</One>
//
// The part before the first heading keeps the literal "System Prompt" tag; a
// body that starts with a heading has no preamble block at all. Each block's
// text is trimmed at both ends, blank lines inside a block are kept, and a
// level-2 or level-3 heading does not split — it stays inside the enclosing
// block. A block with no text at all is 【推测】: rendered empty.
func agentBlocks(body string) []agentBlock {
	var blocks []agentBlock
	tag := "System Prompt"
	var buf []string
	flush := func() {
		text := strings.TrimSpace(strings.Join(buf, "\n"))
		buf = nil
		if tag == "System Prompt" && text == "" {
			return
		}
		blocks = append(blocks, agentBlock{tag: tag, text: text})
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			flush()
			tag = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			continue
		}
		buf = append(buf, line)
	}
	flush()
	if len(blocks) == 0 {
		// An empty body still renders one (empty) System Prompt block.
		blocks = append(blocks, agentBlock{tag: "System Prompt", text: strings.TrimSpace(body)})
	}
	return blocks
}

// renderSubagents mirrors agy's list rendering: a fixed head, one "- name:
// description" line per subagent, then the fixed tail.
func renderSubagents(subagents []Subagent) string {
	head := mustSection("subagents_head.txt")
	tail := mustSection("subagents_tail.txt")
	lines := make([]string, 0, len(subagents))
	for _, s := range subagents {
		lines = append(lines, "- "+s.Name+": "+s.Description)
	}
	return head + strings.Join(lines, "\n") + tail
}

// renderSkills renders the <skills> section from the reference's
// system_prompts/skills.tmpl: a fixed preamble, the list of skills, and the
// optional preloaded-skill blocks. A description may itself contain
// newlines; the template prints it verbatim and so do we.
func renderSkills(set *template.Template, o Options, skills []Skill) string {
	data := o.templateOptions()
	data.Data = buildSkillsData(skills)
	return framed(renderTemplate(set, "system_prompts/skills.tmpl", data))
}

// renderUserInformation is the one section agy builds entirely from the host.
func renderUserInformation(o Options) string {
	artifactDir := o.ArtifactDir
	if artifactDir == "" && o.AppDataDir != "" {
		artifactDir = filepath.Join(o.AppDataDir, "brain", o.ConversationID)
	}

	var b strings.Builder
	b.WriteString("\nThe USER's OS version is ")
	b.WriteString(o.OSVersion)
	b.WriteString(".\nActive Workspaces:\n")
	for _, w := range o.Workspaces {
		b.WriteString("- ")
		b.WriteString(w)
		b.WriteString("\n")
	}
	b.WriteString("Command Working Directory: ")
	b.WriteString(o.CWD)
	if o.Experiments != nil && o.Experiments["generic-system-prompt"] {
		b.WriteString("\nFiles relating to the user's requests should be written in the locations listed above. Avoid writing project files to tmp, in the .gemini dir, or directly to the Desktop and similar folders unless explicitly asked.\nApp Data Directory: ")
	} else {
		b.WriteString("\nCode relating to the user's requests should be written in the locations listed above. Avoid writing project code files to tmp, in the .gemini dir, or directly to the Desktop and similar folders unless explicitly asked.\nApp Data Directory: ")
	}
	b.WriteString(o.AppDataDir)
	b.WriteString("\nConversation ID: ")
	b.WriteString(o.ConversationID)
	b.WriteString("\nArtifact Directory Path: ")
	b.WriteString(artifactDir)
	b.WriteString("\n")
	return b.String()
}

func mustSection(name string) string {
	b, err := sectionFS.ReadFile("sections/" + name)
	if err != nil {
		panic(fmt.Sprintf("agyprompt: embedded section %s: %v", name, err))
	}
	return string(b)
}

// OSName maps runtime.GOOS to the short name agy prints. agy prints "mac" for
// Darwin; the captured macOS request is the only one verified.
func OSName() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	case "windows":
		return "windows"
	default:
		return runtime.GOOS
	}
}

// BuiltinSubagents returns the three subagents the reference always advertises.
// The descriptions are verbatim from the 1.4.2 capture.
func BuiltinSubagents() []Subagent {
	return []Subagent{
		{
			Name: "self",
			Description: "Subagent that inherits the parent agent's full configuration including tools, system prompt, and model. " +
				"Use this when you need to run a task in a separate conversation context but with the same capabilities as the current agent.",
		},
		{
			Name: "research",
			Description: "Research subagent with read-only tools for exploring the codebase, searching the web, and reading files. " +
				"Delegate to this agent when you need to run a task in a separate conversation context, " +
				"when a research task requires many search and file-reading steps that would clutter your context, or when you need a broad survey of the codebase or documentation. " +
				"Prefer doing research yourself for quick, targeted lookups. " +
				"This agent runs in a read-only sandbox with no network access.",
		},
		{
			Name:        "image-generator",
			Description: "Generates or edits images from a brief and replies with the saved file paths.",
		},
	}
}

// DefaultOptions is what the reference emits for a fresh single-workspace
// conversation: the builtin subagents, the nine slash commands it recommends,
// no custom skills, and the host facts.
func DefaultOptions(cwd, appDataDir, conversationID string) Options {
	return Options{
		OSVersion:      OSName(),
		Workspaces:     []string{cwd},
		CWD:            cwd,
		AppDataDir:     appDataDir,
		ConversationID: conversationID,
		Subagents:      BuiltinSubagents(),
		SlashCommands:  DefaultSlashCommands(),
		// The measured 1.5.22 request carried a declarative-mixin config
		// (read_file, no native sections), which is what makes the prompt
		// name read_file in <efficient_code_reading>.
		DeclarativeMixin: DefaultDeclarativeMixin(),
		Experiments: map[string]bool{
			"generic-system-prompt": true,
		},
		// The reference names the artifact and transcript directories with
		// placeholders, not with the real paths — the real paths are in
		// <user_information>. Both literals are in the reference binary.
		ArtifactDirectoryPath: "<appDataDir>/brain/<conversation-id>",
		TranscriptLogsPath:    "<appDataDir>/brain/<conversation-id>/.system_generated/logs",
	}
}
