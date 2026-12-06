package debugpanel

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestWireMessageOrder exercises the rendered default, both sort keys and refreshes.
func TestWireMessageOrder(t *testing.T) {
	for _, tc := range []struct {
		name      string
		keys      []string
		roundTrip bool
		append    bool
		order     []int
	}{
		{name: "default request order", order: []int{1, 2, 3, 4}},
		{name: "size order with stable ties", keys: []string{"s"}, order: []int{3, 2, 4, 1}},
		{name: "restore request order", keys: []string{"s", "S"}, order: []int{1, 2, 3, 4}},
		{name: "view round trip", roundTrip: true, order: []int{1, 2, 3, 4}},
		{name: "new message after refresh", append: true, order: []int{1, 2, 3, 4, 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			messages := []WireMessage{
				{Index: 1, Role: "user", Kind: "envelope", Bytes: 40},
				{Index: 2, Role: "model", Kind: "tool_call", Bytes: 120},
				{Index: 3, Role: "tool", Kind: "response", Bytes: 4000},
				{Index: 4, Role: "model", Kind: "reply", Bytes: 120},
			}
			p := New(Seams{
				Wire:   func() WireState { return WireState{Messages: messages} },
				Width:  func() int { return 100 },
				Height: func() int { return 40 },
			})
			p.SetView(ViewWire)
			p.Lines()
			for _, key := range tc.keys {
				handled, _ := p.HandleKey(tea.Key{Code: rune(key[0]), Text: key})
				if !handled {
					t.Fatalf("sort key %q was not handled", key)
				}
				p.Lines()
			}
			if tc.roundTrip {
				p.SetView(ViewTrajectory)
				p.Lines()
				p.SetView(ViewWire)
			}
			if tc.append {
				messages = append(messages, WireMessage{Index: 5, Role: "user", Bytes: 8000})
				p.Invalidate()
			}
			assertWireMessageOrder(t, p, tc.order...)
			for i, msg := range messages {
				if msg.Index != i+1 {
					t.Fatalf("sorting mutated source message %d: index = %d", i, msg.Index)
				}
			}
		})
	}
}

// assertWireMessageOrder checks the visible frame rather than the panel's sort flag.
func assertWireMessageOrder(t *testing.T, p *Panel, order ...int) {
	t.Helper()
	frame := strings.Join(plain(p.Lines()), "\n")
	previous := -1
	for _, index := range order {
		label := fmt.Sprintf("#%-3d ", index)
		position := strings.Index(frame, label)
		if position < 0 {
			t.Fatalf("message #%d is missing from the frame:\n%s", index, frame)
		}
		if position <= previous {
			t.Fatalf("messages are not in order %v:\n%s", order, frame)
		}
		previous = position
	}
}
