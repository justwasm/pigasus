package cli

// changelog_upstream_test.go — the feed against the publisher's own Markdown.
//
// The embedded feed is the reference's rendering of
// google-antigravity/antigravity-cli/CHANGELOG.md, and the two are related by a
// mechanical transform rather than by taste:
//
//	## X.Y.Z        ->  X.Y.Z:
//	- bullet        ->  · bullet
//	blank after a header  ->  dropped (the binary prints none)
//	an INDENTED heading   ->  dropped entirely
//
// The last rule exists because the publisher's file has exactly one indented
// heading (` ## 1.1.4`, one leading space). Markdown renders that as an
// indented heading, and the reference's renderer therefore does not treat it as
// a section: its bullets fold into the 1.1.5: block. That is why the feed has
// 106 sections while upstream has 106 plain headings plus one indented one.
//
// This test applies the transform to the committed upstream 1.5.23 and 1.5.24 sections and
// checks the parts of the contract that do not need the network. The full-feed
// byte comparison needs a fresh fetch and is recorded in
// docs/guide/reference-drift.md instead.

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// upstreamSection returns the body of `## <version>` from
// testdata/changelog_upstream_<version>.md.
func upstreamSection(t *testing.T, version string) string {
	t.Helper()
	path := changelogReferencePath(t)
	if path == "" {
		t.Skip("testdata not reachable from this cwd")
	}
	dir := strings.TrimSuffix(path, "changelog_reference.txt")
	raw, err := os.ReadFile(dir + "changelog_upstream_" + version + ".md")
	if err != nil {
		t.Fatalf("read upstream %s: %v", version, err)
	}
	text := string(raw)
	if !strings.HasPrefix(text, "## "+version+"\n") {
		head := text
		if len(head) > 40 {
			head = head[:40]
		}
		t.Fatalf("upstream fixture does not start with its own header: %q", head)
	}
	return text
}

// versionHeader matches a feed section header (`1.5.23:` alone on its line).
var versionHeader = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+:$`)

// feedSection returns the body of the `<version>:` block in the embedded feed.
//
// Split by walking lines rather than with a regexp: Go's regexp package has no
// lookahead, and "up to the next version header" is exactly one.
func feedSection(t *testing.T, feed, version string) (string, bool) {
	t.Helper()
	lines := strings.Split(feed, "\n")
	start := -1
	for i, line := range lines {
		if line == version+":" {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return "", false
	}
	end := len(lines)
	for i := start; i < len(lines); i++ {
		if versionHeader.MatchString(lines[i]) {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n"), true
}

// TestChangelogFeed_CarriesEveryUpstream1523Bullet is the content half: the
// publisher's 27 bullets must all reach the feed, in the publisher's order.
//
// Byte equality would be a stronger gate but needs the live file; this is the
// half that runs offline, and it is the half that would have caught a bullet
// silently dropped by the renderer.
func TestChangelogFeed_CarriesEveryUpstream1523Bullet(t *testing.T) {
	section := upstreamSection(t, "1.5.23")
	var upstream []string
	for _, line := range strings.Split(section, "\n") {
		if text, ok := strings.CutPrefix(line, "- "); ok {
			upstream = append(upstream, text)
		}
	}
	if len(upstream) == 0 {
		t.Fatal("the upstream 1.5.23 section carries no bullets")
	}

	body, ok := feedSection(t, referenceChangelog, "1.5.23")
	if !ok {
		t.Fatal("the feed has no 1.5.23: block")
	}
	var fed []string
	for _, line := range strings.Split(body, "\n") {
		if text, ok := strings.CutPrefix(line, "· "); ok {
			fed = append(fed, text)
		}
	}

	if len(fed) != len(upstream) {
		t.Fatalf("the feed carries %d bullets for 1.5.23, upstream has %d", len(fed), len(upstream))
	}
	for i := range upstream {
		if fed[i] != upstream[i] {
			t.Errorf("bullet %d differs:\n  upstream: %.160q\n  feed:     %.160q", i, upstream[i], fed[i])
		}
	}
}

// TestChangelogFeed_MatchesTheMechanicalTransform pins the transform itself on
// each section both sides commit: the publisher's Markdown, rendered the way
// the reference renders it, must equal the feed's block.
//
// It is byte-level for this section, so a change to any of the four rules in
// the file header fails here rather than being discovered by a reader.
func TestChangelogFeed_MatchesTheMechanicalTransform(t *testing.T) {
	for _, version := range []string{"1.5.24", "1.5.25"} {
		t.Run(version, func(t *testing.T) {
			section := upstreamSection(t, version)
			lines := strings.Split(section, "\n")
			out := []string{version + ":"}
			bullets := 0
			for _, line := range lines[1:] {
				if strings.TrimSpace(line) == "" {
					continue
				}
				if text, ok := strings.CutPrefix(line, "- "); ok {
					out = append(out, "· "+text)
					bullets++
					continue
				}
				out = append(out, line)
			}
			if version == "1.5.25" && bullets != 31 {
				t.Fatalf("upstream 1.5.25 has %d bullets, want 31", bullets)
			}
			body, ok := feedSection(t, referenceChangelog, version)
			if !ok {
				t.Fatalf("the feed has no %s: block", version)
			}
			rendered := strings.Join(out, "\n")
			fed := version + ":\n" + strings.TrimRight(body, "\n")
			if rendered != fed {
				t.Errorf("rendered upstream section differs from feed:\n--- rendered ---\n%.400s\n--- feed ---\n%.400s", rendered, fed)
			}
		})
	}
}

// TestChangelogFeed_HasNoIndentedSectionHeader pins the 1.1.4 oddity: the
// publisher's file has one indented heading and the feed must not carry it as a
// section, because its bullets belong to the block above.
//
// Without this, a later "tidy up the transform" change that trimmed whitespace
// would invent an extra section and split 1.1.5's bullets across two blocks.
func TestChangelogFeed_HasNoIndentedSectionHeader(t *testing.T) {
	if strings.Contains(referenceChangelog, "\n1.1.4:\n") {
		t.Error("the feed carries a 1.1.4: section; upstream's 1.1.4 heading is indented and the reference folds its bullets into 1.1.5")
	}
	// Its lead bullet must still be there, inside 1.1.5.
	body, ok := feedSection(t, referenceChangelog, "1.1.5")
	if !ok {
		t.Fatal("the feed has no 1.1.5: block")
	}
	const lead = "Added support for stacking multiple leading slash commands"
	if !strings.Contains(body, lead) {
		t.Errorf("1.1.5's block does not carry the folded 1.1.4 bullet %q", lead)
	}
}
