package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/justwasm/pigasus/internal/ui/tuilib"
)

// TestTwoRootModelsCoexistInOneProcess pins the property hosting one TUI per
// terminal tab depends on: two RootModels can be constructed and driven in a
// single process without disturbing each other.
//
// It is deliberately end-to-end — real construction, real Update, real View —
// rather than an assertion about a field, because the risk being tested is
// exactly that a package-level singleton makes the second instance rewrite the
// first one's state.
func TestTwoRootModelsCoexistInOneProcess(t *testing.T) {
	first := newRootModel(nil, "", "", "", "/tmp/ws-alpha", true)
	second := newRootModel(nil, "", "", "", "/tmp/ws-beta", true)

	first.viewport.width, first.viewport.height = 100, 30
	second.viewport.width, second.viewport.height = 84, 24

	// Each instance keeps its own geometry.
	if first.viewport.width != 100 || first.viewport.height != 30 {
		t.Fatalf("first geometry = %dx%d", first.viewport.width, first.viewport.height)
	}
	if second.viewport.width != 84 || second.viewport.height != 24 {
		t.Fatalf("second geometry = %dx%d", second.viewport.width, second.viewport.height)
	}

	// Driving one must not resize or re-render the other.
	first.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	first.View()
	if second.viewport.width != 84 || second.viewport.height != 24 {
		t.Fatalf("resizing the first model changed the second: %dx%d", second.viewport.width, second.viewport.height)
	}
	second.View()

	// Both render independently and non-empty.
	firstFrame := first.View()
	secondFrame := second.View()
	if firstFrame.Content == "" || secondFrame.Content == "" {
		t.Fatal("a hosted model rendered an empty frame")
	}
	if firstFrame.Content == secondFrame.Content {
		t.Fatal("two models with different geometry rendered identical frames")
	}

	// The workspace root is process scoped, so the most recently constructed
	// model owns it. That is acceptable only because every tab in one
	// workbench shares a workspace; pin it so the assumption is visible if it
	// ever stops holding.
	if got := tuilib.WorkspaceRoot(); got != "/tmp/ws-beta" {
		t.Fatalf("workspace root = %q, want the last constructed model's workspace", got)
	}
}
