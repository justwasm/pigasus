package debugpanel_test

// batch_badge_test.go — the tool row must SAY that its calls overlapped.
//
// The trajectory view listed N tool steps whether they ran together or one
// after another; the step list is the same shape either way. The badge is the
// one thing that distinguishes them, so it gets a rendering test rather than
// being trusted to a field.

import (
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/internal/ui/views/debugpanel"
)

// TestToolRowShowsItsBatch renders one tool row from a batch of three and one
// that ran alone, and checks the difference reaches the text.
func TestToolRowShowsItsBatch(t *testing.T) {
	start := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)

	batched := debugpanel.TrajStep{
		Index: 4, Kind: debugpanel.TrajTool, Summary: "read_file a.go",
		BatchIndex: 1, BatchSize: 3,
		StartedAt: start, FinishedAt: start.Add(250 * time.Millisecond),
	}
	alone := debugpanel.TrajStep{
		Index: 5, Kind: debugpanel.TrajTool, Summary: "run_command ls",
		BatchIndex: 0, BatchSize: 1,
		StartedAt: start, FinishedAt: start.Add(90 * time.Millisecond),
	}

	rows := debugpanel.TrajectoryRows(debugpanel.TrajectoryState{
		Steps: []debugpanel.TrajStep{batched, alone},
		Width: 120,
	})
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}

	if !strings.Contains(rows[0].Text, "2/3") {
		t.Errorf("the batched row does not say it was 2 of 3: %q", rows[0].Text)
	}
	if strings.Contains(rows[1].Text, "/") {
		t.Errorf("the lone row carries a batch badge: %q", rows[1].Text)
	}
	// Both took a measurable time; both should say so.
	if !strings.Contains(rows[0].Text, "took") {
		t.Errorf("the batched row does not report its duration: %q", rows[0].Text)
	}
	if !strings.Contains(rows[1].Text, "took") {
		t.Errorf("the lone row does not report its duration: %q", rows[1].Text)
	}
}

// TestToolRowWithoutTimingIsQuiet — a step read back from a store the clone did
// not write has zero timestamps, and the row must not invent a duration.
func TestToolRowWithoutTimingIsQuiet(t *testing.T) {
	rows := debugpanel.TrajectoryRows(debugpanel.TrajectoryState{
		Steps: []debugpanel.TrajStep{{
			Index: 1, Kind: debugpanel.TrajTool, Summary: "read_file a.go",
			// no timestamps, no batch: what a foreign row looks like
		}},
		Width: 120,
	})
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	if strings.Contains(rows[0].Text, "took") {
		t.Errorf("a step with no bracket reported a duration: %q", rows[0].Text)
	}
	if strings.Contains(rows[0].Text, "∥") {
		t.Errorf("a step with no batch reported one: %q", rows[0].Text)
	}
}
