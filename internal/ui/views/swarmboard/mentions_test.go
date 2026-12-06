package swarmboard

import (
	"strings"
	"testing"
)

func roster() map[string]Member {
	return map[string]Member{
		"alpha":  {Name: "alpha", State: "working"},
		"beta":   {Name: "beta", State: "waiting"},
		"gone":   {Name: "gone", State: "killed"},
		"asleep": {Name: "asleep", State: "stopped"},
	}
}

// TestCheckMentionsRejectsPlaceholders pins the rejecting half of the 1.5.25
// bullet: an unquoted placeholder mention must stop the post.
func TestCheckMentionsRejectsPlaceholders(t *testing.T) {
	for _, tok := range []string{"@mention", "@name", "@user", "@member", "@agent", "@worker"} {
		text := "Please pick this up, " + tok + "."
		issues := CheckMentions(text, roster())
		rejected := RejectedMentions(issues)
		if len(rejected) != 1 {
			t.Errorf("%s: want one rejection, got %+v", tok, issues)
			continue
		}
		if !strings.Contains(rejected[0].Reason, "unquoted placeholder") {
			t.Errorf("%s: reason = %q", tok, rejected[0].Reason)
		}
	}
}

// TestCheckMentionsWarnsOnUnknownKilledInactive pins the warning half: a real
// name that reaches no one, a killed member, and a stopped one.
func TestCheckMentionsWarnsOnUnknownKilledInactive(t *testing.T) {
	cases := map[string]string{
		"@ghost":  "no swarm member named",
		"@gone":   "was killed",
		"@asleep": "is inactive (stopped)",
	}
	for tok, want := range cases {
		issues := CheckMentions("Over to you "+tok, roster())
		if len(RejectedMentions(issues)) != 0 {
			t.Errorf("%s: must warn, not reject: %+v", tok, issues)
		}
		if len(issues) != 1 || !strings.Contains(issues[0].Reason, want) {
			t.Errorf("%s: want a warning containing %q, got %+v", tok, want, issues)
		}
	}
}

// TestCheckMentionsAcceptsLiveMembers pins that a live mention produces
// nothing.
func TestCheckMentionsAcceptsLiveMembers(t *testing.T) {
	if issues := CheckMentions("alpha and @beta, take it", roster()); len(issues) != 0 {
		t.Errorf("live members should produce no issue: %+v", issues)
	}
}

// TestCheckMentionsCaseInsensitive pins that a member is matched regardless of
// case.
func TestCheckMentionsCaseInsensitive(t *testing.T) {
	if issues := CheckMentions("over to @ALPHA", roster()); len(issues) != 0 {
		t.Errorf("case-insensitive member should resolve: %+v", issues)
	}
}

// TestCheckMentionsSkipsQuotedExamples pins that an author's own quoted
// placeholder, in backticks or a fence, is documentation, not a target.
func TestCheckMentionsSkipsQuotedExamples(t *testing.T) {
	if issues := CheckMentions("Write `@name` where the worker goes, then @alpha picks it up.", roster()); len(issues) != 0 {
		t.Errorf("quoted placeholder must not be validated: %+v", issues)
	}
	fenced := "Use this brief:\n```\n@mention: do the thing\n```\n@beta, start."
	if issues := CheckMentions(fenced, roster()); len(issues) != 0 {
		t.Errorf("fenced placeholder must not be validated: %+v", issues)
	}
}

// TestCheckMentionsDeduplicates pins that the same name twice is reported once.
func TestCheckMentionsDeduplicates(t *testing.T) {
	issues := CheckMentions("@ghost and again @ghost", roster())
	if len(issues) != 1 {
		t.Errorf("want the repeated unknown mention reported once, got %+v", issues)
	}
}

// TestBoardSurfacesMentionIssues pins that ApplySnapshot computes the mention
// problems from its posts, so a host can show them.
func TestBoardSurfacesMentionIssues(t *testing.T) {
	b := NewBoard(nil)
	b.ApplySnapshot(&SwarmSnapshot{
		Title: "swarm",
		Members: []Member{
			{Name: "alpha", State: "working"},
			{Name: "gone", State: "killed"},
		},
		Posts: []Post{
			{Body: "alpha please run tests"},
			{Body: "@gone can you check @ghost too"},
		},
	})
	issues := b.MentionIssues()
	if len(issues) != 2 {
		t.Fatalf("want 2 mention issues (@gone killed, @ghost unknown), got %+v", issues)
	}
}
