package validate_test

// rules_fixed_name_test.go — a plugin whose whole content is one rules/AGENTS.md
// is valid, and the summary says so.
//
// The loader treats the two fixed names as "the whole body is the rule, always
// active" — no frontmatter, no trigger (agyprompt.addRuleFile's isUserRuleName
// branch; official-docs/rules.md: "Standalone GEMINI.md / AGENTS.md files do not
// support frontmatter and are always active for their directory scope").
//
// The validator rejected that shape:
//
//	✗ rules/AGENTS.md: no valid trigger in the frontmatter, so the rule never applies
//	skills 0 · agents 0 · rules 0 · ...
//
// Measured 2026-12-02 against oil-oil/agy-fast-io, whose entire content is one
// rules/AGENTS.md. A validator that rejects a plugin the agent loads is worse
// than none: it teaches people to ignore the tool.

import (
	"testing"
	"testing/fstest"
)

const fastIOManifest = `{"name":"fast-io","displayName":"Fast IO","version":"0.2.1"}`

// TestFixedNameRuleWithoutFrontmatterIsValid is the regression.
func TestFixedNameRuleWithoutFrontmatterIsValid(t *testing.T) {
	files := fstest.MapFS{
		"plugin.json":     {Data: []byte(fastIOManifest)},
		"rules/AGENTS.md": {Data: []byte("# fast-io\n\nUse grep first.\n")},
	}
	got := check(t, files, "")

	if errors, _ := got.Report.Counts(); errors != 0 {
		t.Fatalf("a fixed-name rule with no frontmatter was rejected (%d error(s)): %+v",
			errors, got.Report.Findings)
	}
	// The summary is what a user reads to decide whether their plugin does
	// anything. "rules 0" for a plugin whose whole content is one rule is the
	// same lie the error told.
	if n := got.Report.Components.Rules; n != 1 {
		t.Errorf("rules counted = %d, want 1", n)
	}
}

// TestModularRuleStillNeedsATrigger is the other half: the relaxation must not
// let a modular rule through without one.
func TestModularRuleStillNeedsATrigger(t *testing.T) {
	files := fstest.MapFS{
		"plugin.json":    {Data: []byte(fastIOManifest)},
		"rules/OTHER.md": {Data: []byte("# no frontmatter\n")},
	}
	got := check(t, files, "")
	if errors, _ := got.Report.Counts(); errors == 0 {
		t.Fatalf("a modular rule without frontmatter was accepted: %+v", got.Report.Findings)
	}
}

// TestFixedNameRuleIsCountedEvenWithFrontmatter guards the counting path: a
// namespaced AGENTS.md that DOES carry frontmatter is still one rule.
func TestFixedNameRuleIsCountedEvenWithFrontmatter(t *testing.T) {
	files := fstest.MapFS{
		"plugin.json":     {Data: []byte(fastIOManifest)},
		"rules/GEMINI.md": {Data: []byte("---\ntrigger: always_on\n---\n\nbody\n")},
	}
	got := check(t, files, "")
	if n := got.Report.Components.Rules; n != 1 {
		t.Errorf("rules counted = %d, want 1", n)
	}
}
