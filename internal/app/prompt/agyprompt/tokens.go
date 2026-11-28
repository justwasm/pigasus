// tokens.go — the prompt's own token arithmetic.
//
// The /context panel reports the reference prompt's three categories
// separately, so one section has to be measured on its own.
package agyprompt

// SectionTokenCount measures one complete XML section.
//
// The section is its body plus the opening and the closing tag, and
// the reference counts three bytes per token.
func SectionTokenCount(name, body string) int {
	if body == "" {
		return 0
	}
	return (len(body) + 2*len(name) + 2 + 1) / 3
}

// SkillListEntry is the one line a skill contributes to the prompt's
// "Available skills" list.
//
// It is the template's own format string — `- {name} ({path}): {description}`
// — and it is exported so the /context panel's "Skill files" footer and the
// prompt's own measurement cannot describe different things. Before it
// existed the footer measured the whole SKILL.md file while the prompt
// inlined only this line, so a 12 KB skill appeared as 3.0k in one place and
// a few dozen tokens in the other.
func SkillListEntry(s Skill) string {
	return "- " + s.Name + " (" + s.Path + "): " + s.Description + "\n"
}

// SkillListEntryTokens is what one skill costs the prompt: its list entry,
// measured the way the rest of this file measures prose — three bytes per
// token, the same divisor SectionTokenCount uses.
//
// It deliberately does not include the SKILL.md body. The prompt tells the
// model to read that file when the task matches; the bytes are not in the
// request until it does, and a panel that counted them would over-report the
// prompt by the size of every installed skill.
func SkillListEntryTokens(s Skill) int {
	return (len(SkillListEntry(s)) + 3) / 3
}

// RuleFileTokens is what one rule file costs the <user_rules> section.
//
// A rule's cost is its body plus the `<RULE[label]>` wrapper the section
// emits around it — the same bytes renderUserRules writes. A rule that was
// demoted to a path-only pointer costs only its pointer line, which is why
// this takes the rendered cost rather than the file's size.
func RuleFileTokens(r UserRule) int {
	if r.Trigger == RuleTriggerModelDecision {
		// A model_decision rule contributes one pointer line, not its body.
		return (len(r.Path) + len(r.Description) + 4 + 3) / 3
	}
	label := r.Label
	if label == "" {
		label = r.Path
	}
	framed := len(r.Content) + 2*len(label) + len("<RULE[]>")*2 + 4
	return (framed + 3) / 3
}
