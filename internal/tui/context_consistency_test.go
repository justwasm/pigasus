package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/app/prompt/agyprompt"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/ui/views/contextpanel"
)

// TestSkillFooterMatchesTheSkillsRow pins the /context panel's
// self-consistency.
//
// The footer's "Skill files" section used to be built by walking the skill
// directories and measuring each SKILL.md file's *size*, while the "Skills"
// row above it measured the <skills> section the prompt actually renders —
// one list line per skill. The two described different things, so the panel
// could report 2.8k in the row and 10.9k in the footer for the same skills.
//
// They now share agyprompt's own arithmetic: the footer measures each skill's
// list entry, and the row measures the section that contains those entries.
func TestSkillFooterMatchesTheSkillsRow(t *testing.T) {
	root := t.TempDir()
	// AgySkillPaths reads <workspace>/.agents/skills, so the fixtures go
	// where the prompt would find them.
	skillsRoot := filepath.Join(root, ".agents", "skills")
	for _, name := range []string{"alpha", "beta", "gamma"} {
		dir := filepath.Join(skillsRoot, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: a skill called " + name + "\n---\n" +
			strings.Repeat("instructions that are not in the prompt\n", 200)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m := &RootModel{session: sessionState{model: "Gemini 3.8 Flash (High)", cwd: root}}
	m.viewport.width = 120
	m.setSessionMessages([]backend.Message{{Role: "user", Content: "hello"}})

	// The skills the *prompt* carries are the ones the footer must
	// describe. The host populates promptOptions from several roots, so
	// the test asks it rather than assuming.
	skills := m.promptOptions().Skills
	var mine []agyprompt.Skill
	for _, s := range skills {
		if strings.HasPrefix(s.Path, skillsRoot+string(filepath.Separator)) {
			mine = append(mine, s)
		}
	}
	if len(mine) != 3 {
		t.Fatalf("the prompt carries %d of the three installed skills (%d total)", len(mine), len(skills))
	}

	st := m.contextState()
	footer := 0
	var footerPaths []string
	for _, sec := range st.FileSections {
		if sec.Title != "Skill files" {
			continue
		}
		for _, f := range sec.Files {
			footer += f.Tokens
			footerPaths = append(footerPaths, f.Path)
		}
	}
	if footer == 0 {
		t.Fatal("the footer lists no skills")
	}

	// Each of the three skills this test installed must appear, and its
	// entry must cost exactly what the prompt charges for it — the list
	// line, not the file. This is the assertion the old implementation
	// failed: it reported the SKILL.md size.
	byPath := map[string]int{}
	for _, sec := range st.FileSections {
		if sec.Title != "Skill files" {
			continue
		}
		for _, f := range sec.Files {
			byPath[f.Path] = f.Tokens
		}
	}
	for _, s := range skills {
		wantTokens := agyprompt.SkillListEntryTokens(s)
		gotTokens, ok := byPath[tildeHome(s.Path)]
		if !ok {
			t.Errorf("skill %q is not in the footer (it lists %v)", s.Name, footerPaths)
			continue
		}
		if gotTokens != wantTokens {
			t.Errorf("skill %q costs %d in the footer, want %d — the prompt's own list entry",
				s.Name, gotTokens, wantTokens)
		}
		// And that entry is far smaller than the file it points at: this is
		// the whole reason the old measurement was wrong.
		fi, err := os.Stat(s.Path)
		if err != nil {
			t.Fatal(err)
		}
		if int64(gotTokens)*3 >= fi.Size() {
			t.Errorf("skill %q costs %d tokens against a %d-byte file: the footer is measuring the body, not the list entry",
				s.Name, gotTokens, fi.Size())
		}
	}

	// And the footer is the same order as the prompt's own "Skills" row,
	// which counts the section those entries live in.
	if st.Skills <= 0 {
		t.Fatalf("the Skills row reports %d tokens", st.Skills)
	}
	if footer > st.Skills {
		t.Errorf("the footer (%d) exceeds the row that contains it (%d)", footer, st.Skills)
	}
}

// TestContextTotalIsTheSumOfItsRows — the headline number must equal the
// rows beneath it, or the panel is describing two different sessions.
//
// This is the assertion that would have caught the 13500 constant: the
// headline read 40.7k while the transcript held 475 tokens, because a
// fabricated System-messages row was folded into the total.
func TestContextTotalIsTheSumOfItsRows(t *testing.T) {
	m := &RootModel{session: sessionState{model: "Gemini 3.8 Flash (High)", cwd: t.TempDir()}}
	m.viewport.width = 120
	m.setSessionMessages([]backend.Message{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "Hello! What can I help you with today?"},
	})

	st := m.contextState()
	sum := st.User + st.Agent + st.Tool +
		st.SystemPrompt + st.SystemTools + st.SystemOverhead +
		st.Rules + st.Skills + st.Subagents + st.Workflows + st.Plugins +
		st.MCPTools + st.SystemMessages
	if st.TotalUsed() != sum {
		t.Errorf("TotalUsed() = %d but the rows sum to %d", st.TotalUsed(), sum)
	}

	// The conversation is two short messages: a few dozen tokens, not tens
	// of thousands. If a constant crept back in, this is where it shows.
	if st.TotalUsed() > 40_000 {
		t.Errorf("TotalUsed() = %d for a two-message session; a built-in figure is back in the total", st.TotalUsed())
	}

	// And every counted category is a row the panel actually draws. The
	// row labels are what a reader matches against the total, so a count
	// with no label is a number nobody can account for.
	lines := strings.Join(contextpanel.Lines(st), "\n")
	for _, c := range st.VisibleCategories() {
		if !strings.Contains(lines, c.Label) {
			t.Errorf("category %q is counted in the total but has no row", c.Label)
		}
	}
}
