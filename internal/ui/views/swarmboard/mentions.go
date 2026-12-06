package swarmboard

import (
	"fmt"
	"regexp"
	"strings"
)

// Mention validation for swarm posts and briefs.
//
// 【一手】 agy 1.5.25 changelog: "Improved /swarm coordination reliability by
// rejecting unquoted placeholder mentions (such as `@mention` or `@name`) and
// warning on unknown, killed, or inactive member `@mentions` in swarm posts and
// briefs instead of silently stalling."
//
// A mention is how a post reaches a member: the board routes a post to the
// members its text names with `@`. A post to a member that does not exist — or
// that is killed, stopped, or still being written with a literal placeholder
// like `@name` — otherwise sits on the board unread, and the swarm stalls
// silently. The clone's swarm runtime is not built (only the declaration and
// the board exist), so this file is where the rule lives for the board to apply
// once posts flow through it; the routing decision itself is not implemented.
//
// Two classes, exactly as the changelog splits them:
//
//	reject  an unquoted placeholder (`@mention`, `@name`)
//	warn    a real-looking `@name` naming no member, a killed member, or an
//	        inactive (stopped) one

// unquotedPlaceholders are the literal words a brief's author writes while
// sketching the text, and must never be sent as a real mention.
var unquotedPlaceholders = map[string]bool{
	"mention": true,
	"name":    true,
	"user":    true,
	"member":  true,
	"agent":   true,
	"worker":  true,
}

// mentionPattern matches an `@name` mention. A name is letters, digits, `-`,
// `_` and `.`, so it does not swallow the punctuation beside it.
var mentionPattern = regexp.MustCompile(`@([A-Za-z0-9][A-Za-z0-9_.-]*)`)

// MentionIssue is one problem found in a post or brief's mentions.
type MentionIssue struct {
	// Mention is the token as written, without the `@`.
	Mention string
	// Reject is true for an unquoted placeholder (the post must not be sent);
	// false for a warning about a real name.
	Reject bool
	// Reason is the sentence to show the author.
	Reason string
}

// CheckMentions inspects the `@mentions` in text against the roster and
// returns the issues the reference reports. A quoted placeholder such as
// "`@name`" (inside backticks) is documentation, not a mention, and is skipped.
//
// members is the roster keyed by name, case-insensitive; killed and inactive
// are the subsets that a mention must warn about rather than reject.
func CheckMentions(text string, members map[string]Member) []MentionIssue {
	if text == "" {
		return nil
	}
	stripped := stripCodeSpans(text)
	seen := map[string]bool{}
	var issues []MentionIssue
	for _, m := range mentionPattern.FindAllStringSubmatch(stripped, -1) {
		name := strings.TrimRight(m[1], ".-_")
		if seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		if unquotedPlaceholders[strings.ToLower(name)] {
			issues = append(issues, MentionIssue{
				Mention: name,
				Reject:  true,
				Reason:  fmt.Sprintf("unquoted placeholder mention @%s: replace it with a real member name", name),
			})
			continue
		}
		member, ok := lookupMember(members, name)
		if !ok {
			issues = append(issues, MentionIssue{
				Mention: name,
				Reject:  false,
				Reason:  fmt.Sprintf("no swarm member named @%s; the mention reaches no one", name),
			})
			continue
		}
		switch strings.ToLower(member.State) {
		case "killed":
			issues = append(issues, MentionIssue{
				Mention: name,
				Reject:  false,
				Reason:  fmt.Sprintf("@%s was killed; a mention cannot revive it", name),
			})
		case "stopped":
			issues = append(issues, MentionIssue{
				Mention: name,
				Reject:  false,
				Reason:  fmt.Sprintf("@%s is inactive (stopped); a mention revives it on its next post", name),
			})
		}
	}
	return issues
}

// RejectedMentions returns the rejecting issues of a check, the ones that must
// stop a post from being sent.
func RejectedMentions(issues []MentionIssue) []MentionIssue {
	var out []MentionIssue
	for _, i := range issues {
		if i.Reject {
			out = append(out, i)
		}
	}
	return out
}

// stripCodeSpans removes `inline` and ``` fenced``` code from text so that a
// mention written as an example, not a target, is not validated. It is
// deliberately simple: the point is that the author's own quoted `@name` does
// not read as a live mention.
func stripCodeSpans(text string) string {
	text = stripFenced(text)
	return stripInline(text)
}

func stripFenced(text string) string {
	for {
		start := strings.Index(text, "```")
		if start < 0 {
			return text
		}
		rest := text[start+3:]
		end := strings.Index(rest, "```")
		if end < 0 {
			return text[:start]
		}
		text = text[:start] + rest[end+3:]
	}
}

func stripInline(text string) string {
	for {
		start := strings.Index(text, "`")
		if start < 0 {
			return text
		}
		rest := text[start+1:]
		end := strings.Index(rest, "`")
		if end < 0 {
			return text[:start]
		}
		text = text[:start] + rest[end+1:]
	}
}

func lookupMember(members map[string]Member, name string) (Member, bool) {
	if m, ok := members[name]; ok {
		return m, true
	}
	for k, m := range members {
		if strings.EqualFold(k, name) {
			return m, true
		}
	}
	return Member{}, false
}
