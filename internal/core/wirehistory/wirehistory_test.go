package wirehistory

import "testing"

func TestStoreRecordsTurnsAndComparesPrefix(t *testing.T) {
	s := New()
	s.Record("c", Input{Model: "m", System: "stable", Tools: []string{"tool"}, Messages: [][2]string{{"user", "one"}}})
	s.Record("c", Input{Model: "m", System: "stable", Tools: []string{"tool"}, Messages: [][2]string{{"user", "one"}, {"assistant", "two"}}})
	calls, turns, ok := s.Calls("c")
	if !ok || len(calls) != 2 || turns != 2 {
		t.Fatalf("calls=%d turns=%d ok=%v", len(calls), turns, ok)
	}
	d := Compare(calls[0], calls[1])
	if !d.AppendOnly || d.PrefixMessages != 1 || d.AddedMessages != 1 || ReusablePrefix(d) != 1 {
		t.Fatalf("divergence=%+v", d)
	}
}

func TestStoreDistinguishesNoToolsAndResolvesBodies(t *testing.T) {
	s := New()
	s.Record("c", Input{Model: "m", System: "sys", Messages: [][2]string{{"user", "hello"}}})
	calls, turns, _ := s.Calls("c")
	if calls[0].Kind != KindNoTools || turns != 0 {
		t.Fatalf("kind=%q turns=%d", calls[0].Kind, turns)
	}
	body, truncated, ok := s.Body("c", "w-0-0")
	if !ok || truncated || body != "hello" {
		t.Fatalf("body=%q truncated=%v ok=%v", body, truncated, ok)
	}
	body, _, ok = s.Body("c", "w-0-sys")
	if !ok || body != "sys" {
		t.Fatalf("system body=%q ok=%v", body, ok)
	}
}

func TestStoreBoundsAndPreservesUTF8(t *testing.T) {
	s := New()
	for i := 0; i < DefaultMaxCalls+3; i++ {
		s.Record("c", Input{Messages: [][2]string{{"user", "界"}}})
	}
	calls, _, _ := s.Calls("c")
	if len(calls) != DefaultMaxCalls || calls[0].Index != 3 {
		t.Fatalf("len=%d first=%d", len(calls), calls[0].Index)
	}
	body, _, ok := s.Body("c", "w-3-0")
	if !ok || body != "界" {
		t.Fatalf("body=%q ok=%v", body, ok)
	}
}

// TestCheckpointClassificationUsesExplicitRequestType covers summaries that carry tools.
func TestCheckpointClassificationUsesExplicitRequestType(t *testing.T) {
	s := New()
	s.Record("c", Input{RequestType: "checkpoint", Tools: []string{"tool"}})
	s.Record("c", Input{})
	calls, toolCalls, _ := s.Calls("c")
	if calls[0].Kind != KindCheckpoint || calls[1].Kind != KindNoTools || toolCalls != 0 {
		t.Fatalf("calls=%+v toolCalls=%d", calls, toolCalls)
	}
}

// TestHistoryOwnsSnapshotsAndIncludesRoles prevents mutation and false prefix matches.
func TestHistoryOwnsSnapshotsAndIncludesRoles(t *testing.T) {
	s := New()
	s.Record("c", Input{Messages: [][2]string{{"user", "same text"}}})
	first, _, _ := s.Calls("c")
	first[0].Messages[0].Text = "mutated snapshot"
	first[0].Messages[0].Digest = "mutated digest"
	s.Record("c", Input{Messages: [][2]string{{"assistant", "same text"}}})
	calls, _, _ := s.Calls("c")
	if calls[0].Messages[0].Text != "same text" {
		t.Fatal("snapshot mutation changed the retained body")
	}
	if d := Compare(calls[0], calls[1]); d.FirstDivergentMessage != 0 || d.AppendOnly {
		t.Fatalf("role change was invisible: %+v", d)
	}
	if _, _, ok := s.Body("c", "anything-0-0"); ok {
		t.Fatal("body accepted an ID outside the wire namespace")
	}
}

// TestHistoryBoundsConversationsAndDigestsFullBodies exercises eviction and capped tails.
func TestHistoryBoundsConversationsAndDigestsFullBodies(t *testing.T) {
	s := New()
	s.maxText, s.maxMessages, s.maxConversations = 3, 1, 1
	s.Record("old", Input{})
	s.Record("c", Input{System: "界a", Messages: [][2]string{{"user", "abc-one"}, {"user", "omitted"}}})
	s.Record("c", Input{System: "界b", Messages: [][2]string{{"user", "abc-two"}, {"user", "omitted"}}})
	if _, _, ok := s.Calls("old"); ok {
		t.Fatal("old conversation survived the bound")
	}
	calls, _, _ := s.Calls("c")
	if len(calls[0].Messages) != 1 || !calls[0].Truncated || !calls[0].System.Truncated || calls[0].System.Text != "界" {
		t.Fatalf("limits not disclosed: %+v", calls[0])
	}
	if d := Compare(calls[0], calls[1]); !d.SystemChanged || d.FirstDivergentMessage != 0 {
		t.Fatalf("different capped tails were treated as equal: %+v", d)
	}
}
