package debugpanel

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestTrajectoryFrameKeepsPhysicalRowsBounded includes multiline text in list and reader chrome.
func TestTrajectoryFrameKeepsPhysicalRowsBounded(t *testing.T) {
	for _, width := range []int{40, 100} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			const height = 16
			long := strings.Repeat("part\r\n\t", 40)
			p := New(Seams{
				Trajectory: func() TrajectoryState {
					return TrajectoryState{
						Note: long,
						TurnsList: []TrajTurn{{Index: 1, UserPrompt: long, Steps: []TrajStep{
							{Index: 1, Kind: TrajTool, Summary: long, Detail: []string{long}},
						}}},
					}
				},
				Width: func() int { return width }, Height: func() int { return height },
			})
			p.SetView(ViewTrajectory)
			for _, stage := range []string{"outline", "expanded", "reader"} {
				t.Run(stage, func(t *testing.T) {
					if stage == "expanded" {
						p.HandleKey(tea.Key{Code: 'o', Text: "o"})
					}
					if stage == "reader" {
						p.reader = newReader("traj/1", Body{
							Title: long, Note: long, Parts: []ReaderPart{{Text: long}},
						})
					}
					assertTrajectoryFrameBounds(t, p.Lines(), width, height)
				})
			}
		})
	}
}

// TestTrajectoryWheelTraversesOneLongDetail verifies scrolling survives repeated repaints.
func TestTrajectoryWheelTraversesOneLongDetail(t *testing.T) {
	const width, height = 80, 16
	detail := make([]string, 80)
	for i := range detail {
		detail[i] = fmt.Sprintf("detail-line-%03d", i)
	}
	p := New(Seams{
		Trajectory: func() TrajectoryState {
			return TrajectoryState{Steps: []TrajStep{
				{Index: 1, Kind: TrajTool, Summary: "long result", Detail: detail},
			}}
		},
		Width: func() int { return width }, Height: func() int { return height },
	})
	p.SetView(ViewTrajectory)
	p.Lines()
	p.HandleKey(tea.Key{Code: 'o', Text: "o"})
	initial := strings.Join(plain(p.Lines()), "\n")
	for i := 0; i < 30; i++ {
		p.Scroll(3)
		assertTrajectoryFrameBounds(t, p.Lines(), width, height)
	}
	bottom := strings.Join(plain(p.Lines()), "\n")
	if !strings.Contains(bottom, detail[len(detail)-1]) {
		t.Fatalf("wheel never reached the final detail line:\n%s", bottom)
	}
	for i := 0; i < 30; i++ {
		p.Scroll(-3)
		p.Lines()
	}
	if top := strings.Join(plain(p.Lines()), "\n"); top != initial {
		t.Fatalf("wheel did not return to the initial frame:\n%s", top)
	}
	p.Scroll(12)
	beforeClick := strings.Join(plain(p.Lines()), "\n")
	p.Click(p.bodyStart(p.trajHeadingRows), 8)
	if afterClick := strings.Join(plain(p.Lines()), "\n"); afterClick != beforeClick {
		t.Fatalf("pressing a detail row moved the frame before a drag:\n%s", afterClick)
	}
	p.HandleKey(tea.Key{Code: tea.KeyHome})
	if top := strings.Join(plain(p.Lines()), "\n"); top != initial {
		t.Fatalf("Home did not reveal the first row after scrolling details:\n%s", top)
	}
}

// assertTrajectoryFrameBounds counts terminal rows, not just entries in the frame slice.
func assertTrajectoryFrameBounds(t *testing.T, lines []string, width, height int) {
	t.Helper()
	frame := strings.Join(plain(lines), "\n")
	if rows := strings.Count(frame, "\n") + 1; rows != height {
		t.Fatalf("frame occupies %d physical rows, want %d:\n%s", rows, height, frame)
	}
	// Narrow bars intentionally omit later tabs; the complete width-specific
	// bar must still remain on the first physical row.
	bar, _ := TabBarWidth(ViewTrajectory, width)
	if got, want := ansi.Strip(lines[0]), ansi.Strip(bar); got != want {
		t.Fatalf("top bar = %q, want %q", got, want)
	}
	for i, line := range lines {
		if strings.ContainsAny(line, "\r\n\t") {
			t.Fatalf("frame row %d contains a layout control: %q", i, line)
		}
		if cells := ansi.StringWidth(line); cells > width {
			t.Fatalf("frame row %d occupies %d cells, want at most %d", i, cells, width)
		}
	}
}
