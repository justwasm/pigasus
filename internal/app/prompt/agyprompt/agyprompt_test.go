package agyprompt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The capture is a real AGY 1.5.14 request body recorded from live proxy
// interception. Reproducing it byte for byte is the whole point of this
// package: every static section, the list rendering, and the user_information
// layout are pinned by the reference rather than by our reading of it.
//
// The 1.5.14 fixture carries a <user_rules> section so the options carry the
// rules too. That is what pins the rule rendering (labels, verbatim bodies,
// the token truncation) against the reference.
//
// NOTE: the template bundle is now the 1.5.22 one (see
// testdata/../templates/PROVENANCE.md and prompt_1522_test.go), so this
// 1.5.14 capture no longer matches byte for byte: 1.5.22 moved several
// sections. The fixture is kept, and this test still runs, against a
// REGENERATED 1.5.22 capture in testdata/capture_1.5.22.txt — the 1.5.14 pair
// stays for the history.
func TestBuildMatchesCapture(t *testing.T) {
	raw, err := os.ReadFile("testdata/capture_1.5.22.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		OSVersion      string     `json:"os_version"`
		Workspaces     []string   `json:"workspaces"`
		CWD            string     `json:"cwd"`
		AppDataDir     string     `json:"app_data_dir"`
		ConversationID string     `json:"conversation_id"`
		ArtifactDir    string     `json:"artifact_dir"`
		Subagents      []Subagent `json:"subagents"`
		Skills         []Skill    `json:"skills"`
		UserRules      []UserRule `json:"user_rules"`
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/capture_1.5.22.txt")
	if err != nil {
		t.Fatal(err)
	}

	got := Build(Options{
		OSVersion:      fx.OSVersion,
		Workspaces:     fx.Workspaces,
		CWD:            fx.CWD,
		AppDataDir:     fx.AppDataDir,
		ConversationID: fx.ConversationID,
		ArtifactDir:    fx.ArtifactDir,
		Subagents:      fx.Subagents,
		Skills:         fx.Skills,
		UserRules:      fx.UserRules,
		// The 1.5.22 request carried a declarative-mixin config; without it
		// the <guidelines> override takes its no-config fallback branch and
		// names view_file instead of read_file.
		DeclarativeMixin: DefaultDeclarativeMixin(),
		Experiments: map[string]bool{
			"generic-system-prompt": true,
		},
	})
	if got != string(want) {
		// Report the first divergence rather than dumping 34 KB.
		i := 0
		for i < len(got) && i < len(want) && got[i] == want[i] {
			i++
		}
		lo := max(0, i-80)
		t.Fatalf("prompt differs at byte %d (got %d bytes, want %d)\ngot:  %q\nwant: %q",
			i, len(got), len(want), got[lo:min(len(got), i+80)], string(want)[lo:min(len(want), i+80)])
	}
}

func TestSectionOrderAndFraming(t *testing.T) {
	got := Build(DefaultOptions("/tmp/ws", "/tmp/agent", "00000000-0000-0000-0000-000000000000"))
	re := regexp.MustCompile(`^<([a-z_]+)>`)
	var names []string
	for _, line := range strings.Split(got, "\n") {
		if m := re.FindStringSubmatch(line); m != nil {
			names = append(names, m[1])
		}
	}
	// 1.5.22 nests three mixin sections inside <guidelines> (they start on
	// their own line) and emits <cli_overrides> after <user_rules>.
	want := []string{"identity", "artifacts", "conversation_transcript", "guidelines",
		"efficient_code_reading", "code_quality", "final_answer_accuracy",
		"communication_style", "slash_commands", "messaging", "subagents", "skills",
		"cli_overrides", "user_information"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("sections = %v, want %v", names, want)
	}
	if strings.HasSuffix(got, "\n") {
		t.Fatal("prompt ends with a newline; the capture does not")
	}

	// Verify sandboxed mode emits terminal_sandbox between identity and artifacts.
	sandboxedOpts := DefaultOptions("/tmp/ws", "/tmp/agent", "00000000-0000-0000-0000-000000000000")
	sandboxedOpts.Sandboxed = true
	gotSandboxed := Build(sandboxedOpts)
	var sandboxedNames []string
	for _, line := range strings.Split(gotSandboxed, "\n") {
		if m := re.FindStringSubmatch(line); m != nil {
			sandboxedNames = append(sandboxedNames, m[1])
		}
	}
	wantSandboxed := []string{"identity", "terminal_sandbox", "artifacts", "conversation_transcript", "guidelines",
		"efficient_code_reading", "code_quality", "final_answer_accuracy",
		"communication_style", "slash_commands", "messaging", "subagents", "skills",
		"cli_overrides", "user_information"}
	if strings.Join(sandboxedNames, ",") != strings.Join(wantSandboxed, ",") {
		t.Fatalf("sandboxed sections = %v, want %v", sandboxedNames, wantSandboxed)
	}

	// Verify AGY 1.5.14 work_efficiently section between guidelines and communication_style
	weOpts := DefaultOptions("/tmp/ws", "/tmp/agent", "00000000-0000-0000-0000-000000000000")
	weOpts.WorkEfficiently = true
	gotWE := Build(weOpts)
	var weNames []string
	for _, line := range strings.Split(gotWE, "\n") {
		if m := re.FindStringSubmatch(line); m != nil {
			weNames = append(weNames, m[1])
		}
	}
	wantWE := []string{"identity", "artifacts", "conversation_transcript", "guidelines",
		"efficient_code_reading", "code_quality", "final_answer_accuracy", "work_efficiently",
		"communication_style", "slash_commands", "messaging", "subagents", "skills",
		"cli_overrides", "user_information"}
	if strings.Join(weNames, ",") != strings.Join(wantWE, ",") {
		t.Fatalf("work_efficiently sections = %v, want %v", weNames, wantWE)
	}
	if !strings.Contains(gotWE, WorkEfficientlyText) {
		t.Fatal("prompt does not contain WorkEfficientlyText")
	}
}

func TestBuiltinSubagentsMatchCapture(t *testing.T) {
	got := renderSubagents(BuiltinSubagents())
	// The research subagent text includes a read-only sandbox restriction.
	if !strings.Contains(got, "This agent runs in a read-only sandbox with no network access.") {
		t.Fatalf("research subagent does not mention sandbox restriction:\n%s", got)
	}
	if !strings.Contains(got, "image-generator: Generates or edits images from a brief and replies with the saved file paths.") {
		t.Fatalf("image-generator subagent missing:\n%s", got)
	}
	if !strings.Contains(got, "- self: Subagent that inherits the parent agent's full configuration") {
		t.Fatalf("self subagent missing:\n%s", got)
	}
}

func TestArtifactDirDefaultsUnderAppData(t *testing.T) {
	got := Build(Options{
		OSVersion:      "mac",
		Workspaces:     []string{"/w"},
		CWD:            "/w",
		AppDataDir:     "/home/u/.gemini/antigravity-cli",
		ConversationID: "abc",
	})
	want := "Artifact Directory Path: /home/u/.gemini/antigravity-cli/brain/abc\n"
	if !strings.Contains(got, want) {
		t.Fatalf("prompt does not contain %q", want)
	}
}

func TestDiscoverSkills(t *testing.T) {
	root := t.TempDir()
	write := func(dir, body string) {
		p := filepath.Join(root, dir)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("alpha", "---\nname: alpha\ndescription: Plain one-liner.\n---\nbody\n")
	write("beta", "---\nname: beta\ndescription: >-\n  Folded across\n  two lines.\n---\nbody\n")
	write("gamma", "---\nname: gamma\ndescription: |\n  Kept on\n  two lines.\n---\nbody\n")
	write("delta", "---\nname: delta\ndescription: \"Quoted: value\"\n---\nbody\n")
	write("epsilon", "no frontmatter here\n")
	write("zeta", "---\ndescription: No name key.\n---\nbody\n")
	write("swarm", "---\nname: swarm\ndescription: Swarm skill\ndisable-model-invocation: true\n---\nbody\n")

	got := DiscoverSkills([]string{root})
	byName := map[string]Skill{}
	for _, s := range got {
		byName[s.Name] = s
	}
	if _, ok := byName["swarm"]; ok {
		t.Fatal("a skill with disable-model-invocation was unexpectedly listed")
	}
	if _, ok := byName["epsilon"]; ok {
		t.Fatal("a SKILL.md without frontmatter was listed")
	}
	if byName["alpha"].Description != "Plain one-liner." {
		t.Fatalf("alpha description = %q", byName["alpha"].Description)
	}
	if byName["beta"].Description != "Folded across two lines." {
		t.Fatalf("beta description = %q", byName["beta"].Description)
	}
	if byName["gamma"].Description != "Kept on\ntwo lines." {
		t.Fatalf("gamma description = %q", byName["gamma"].Description)
	}
	if byName["delta"].Description != "Quoted: value" {
		t.Fatalf("delta description = %q", byName["delta"].Description)
	}
	if z, ok := byName["zeta"]; !ok || z.Name != "zeta" {
		t.Fatalf("a nameless frontmatter should fall back to the directory name, got %+v", z)
	}
	if byName["alpha"].Path != filepath.Join(root, "alpha", "SKILL.md") {
		t.Fatalf("alpha path = %q", byName["alpha"].Path)
	}
}

func TestAgySkillPathsIncludesGlobalAgentsWithGeminiPrecedence(t *testing.T) {
	userHome := t.TempDir()
	agentHome := filepath.Join(userHome, ".gemini", "antigravity-cli")
	geminiSkills := filepath.Join(userHome, ".gemini", "skills")
	agentsSkills := filepath.Join(userHome, ".agents", "skills")
	for _, d := range []string{
		filepath.Join(geminiSkills, "collide"),
		filepath.Join(agentsSkills, "collide"),
		filepath.Join(agentsSkills, "agents-only"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(geminiSkills, "collide", "SKILL.md"), []byte("---\nname: collide\ndescription: gemini wins\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentsSkills, "collide", "SKILL.md"), []byte("---\nname: collide\ndescription: agents loses\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentsSkills, "agents-only", "SKILL.md"), []byte("---\nname: agents-only\ndescription: from agents\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := AgySkillPaths(agentHome, "")
	got := DiscoverSkills(paths)
	byName := map[string]Skill{}
	for _, s := range got {
		if _, dup := byName[s.Name]; dup {
			t.Fatalf("duplicate skill %q in DiscoverSkills", s.Name)
		}
		byName[s.Name] = s
	}
	if byName["collide"].Description != "gemini wins" {
		t.Fatalf("collide = %+v, want gemini wins", byName["collide"])
	}
	if byName["agents-only"].Description != "from agents" {
		t.Fatalf("agents-only = %+v, want from agents", byName["agents-only"])
	}
}

// sectionBody returns the body between <name> and </name>, including the
// leading newline, exactly as Build renders it.
func sectionBody(prompt, name string) string {
	open := "<" + name + ">"
	close := "</" + name + ">"
	i := strings.Index(prompt, open)
	if i < 0 {
		return ""
	}
	rest := prompt[i+len(open):]
	j := strings.Index(rest, close)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func TestKnowledgeWorkMode_PromptRendering(t *testing.T) {
	opts := DefaultOptions(t.TempDir(), t.TempDir(), "kw-conv-1")
	opts.Persona = "knowledge-work"
	opts.ProductSkin = 2

	prompt := Build(opts)

	if !strings.Contains(prompt, "Knowledge Work Deliverables & Workflow") {
		t.Error("prompt should contain Knowledge Work Deliverables & Workflow section")
	}
	if !strings.Contains(prompt, "Bookmarking URLs with URL Artifacts") {
		t.Error("prompt should contain URL Artifacts instructions")
	}
	if !strings.Contains(prompt, "You are Antigravity, a powerful agentic AI assistant designed by the Google Deepmind team.") {
		t.Error("prompt should contain generic system prompt identity")
	}
	// Software Engineering specific lines should be omitted in generic system prompt
	if strings.Contains(prompt, "pair programming with") {
		t.Error("prompt should not contain pair programming in Knowledge Work mode")
	}
	if strings.Contains(prompt, "Code changes formatted as diffs") {
		t.Error("prompt should not contain Code changes formatted as diffs in Knowledge Work mode")
	}
}
