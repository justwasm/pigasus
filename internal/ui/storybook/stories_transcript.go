package storybook

// stories_transcript.go — the 1.5.19 transcript mode's bar.
//
// The exhibit is the mode's one row, in each of its four states, because that
// row *is* the surface: the reference leaves the conversation untouched and
// announces the mode with a single line between the composer's bottom rule and
// the status row. The row strings and their colours are the reference's own,
// captured live with tuialign against agy 1.5.19 (see the transcriptpanel
// package comment), so the exhibit cannot drift from the thing it shows.

import (
	tea "charm.land/bubbletea/v2"

	"github.com/justwasm/pigasus/internal/ui/views/transcriptpanel"
)

// RegisterTranscriptStories registers the transcript-mode exhibit.
func RegisterTranscriptStories(c *Catalog) {
	c.Register(Story{
		ID:       "status-transcript-mode",
		Name:     "TranscriptMode (Esc Esc Browser Bar)",
		Level:    LevelMolecule,
		Category: CategoryStatus,
		Description: "The one row agy 1.5.19 adds under the composer when you press Esc twice: " +
			"browse the conversation, jump between prompts with [ and ], search with /, rewind with r.",
		UpstreamSym: "jetski/cli/model.(*ConversationModel).renderTranscriptBar",
		States: []State{
			{ID: "pending", Name: "Pending (one Esc)", Description: "press esc again to browse or rewind"},
			{ID: "browse", Name: "Browse", Description: "↑/↓ scroll · [ ] prev/next prompt · r rewind · / search · g/G top/bottom · esc close"},
			{ID: "search-empty", Name: "Search Box (empty)", Description: "Search: with enter confirm · esc cancel"},
			{ID: "search-query", Name: "Search Box (query)", Description: "Search: alpha, hint right-aligned"},
			{ID: "search-committed", Name: "Search Committed", Description: "[ ] prompts · n/N matches · esc clear search"},
		},
		Factory: func() StoryInstance {
			inst := &transcriptBarStory{width: 100}
			inst.SetState(0)
			return inst
		},
	})
}

// transcriptBarStory renders one state of the mode's bar.
type transcriptBarStory struct {
	state  int
	width  int
	height int
}

func (s *transcriptBarStory) SetState(idx int) { s.state = idx }

func (s *transcriptBarStory) SetSize(w, h int) { s.width, s.height = w, h }

func (s *transcriptBarStory) View() string {
	w := s.width
	if w <= 0 {
		w = 100
	}
	p := transcriptpanel.New(transcriptpanel.Seams{
		Lines: func() []string {
			return []string{
				"────────────────────────────────────────────────────",
				"> first question about alpha",
				"  an answer that mentions alpha too",
				"────────────────────────────────────────────────────",
				"> second question about caching",
				"  a second answer",
			}
		},
	})
	switch s.state {
	case 0: // one Esc
		p.Arm()
	case 1: // browse
		p.Open(sampleTranscriptAnchors())
	case 2: // search box, empty
		p.Open(sampleTranscriptAnchors())
		p.HandleKey(tea.Key{Code: '/', Text: "/"}, 20)
	case 3: // search box, typed
		p.Open(sampleTranscriptAnchors())
		p.HandleKey(tea.Key{Code: '/', Text: "/"}, 20)
		for _, r := range "alpha" {
			p.HandleKey(tea.Key{Code: r, Text: string(r)}, 20)
		}
	case 4: // committed search
		p.Open(sampleTranscriptAnchors())
		p.HandleKey(tea.Key{Code: '/', Text: "/"}, 20)
		for _, r := range "alpha" {
			p.HandleKey(tea.Key{Code: r, Text: string(r)}, 20)
		}
		p.HandleKey(tea.Key{Code: tea.KeyEnter}, 20)
	}
	return p.Bar(w)
}

func (s *transcriptBarStory) HandleKey(key tea.KeyMsg) (tea.Cmd, bool) { return nil, false }

// sampleTranscriptAnchors is a small prompt list, so the search states have
// something to match.
func sampleTranscriptAnchors() []transcriptpanel.Anchor {
	return []transcriptpanel.Anchor{
		{Line: 3, Preview: "first question about alpha", StepIndex: 1},
		{Line: 9, Preview: "second question about caching", StepIndex: 5},
		{Line: 15, Preview: "third question about alpha again", StepIndex: 9},
	}
}
