package slashpicker

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/justwasm/pigasus/palette"
)

// TestPickerUpdate_ThemeModeUsesSortedSchemes checks the live palette list and rendered highlight.
func TestPickerUpdate_ThemeModeUsesSortedSchemes(t *testing.T) {
	withScheme(t)
	p := New(Seams{})
	p.Update([]rune("/theme "))
	if !p.themeMode || !p.Visible() {
		t.Fatal("/theme with an argument separator should open theme completion")
	}
	want := palette.SchemeNameList()
	if p.Len() != len(want) {
		t.Fatalf("scheme rows = %d, want %d", p.Len(), len(want))
	}
	for i, name := range want {
		row := p.SelectedAt(i)
		if row == nil || row.Name != name {
			t.Fatalf("scheme row %d = %v, want %q", i, row, name)
		}
		p.SetIdx(i)
		if got := p.Rows(); !strings.Contains(got, goldenBlue+"> "+name) {
			t.Errorf("rendered picker does not highlight scheme %q: %q", name, got)
		}
	}
}

// TestPickerUpdate_ThemeModeFiltersSchemeNames covers case-insensitive and multiword queries.
func TestPickerUpdate_ThemeModeFiltersSchemeNames(t *testing.T) {
	cases := []struct {
		query string
		want  []string
	}{
		{query: "TOKYO", want: []string{"tokyo night"}},
		{query: "colorblind-friendly", want: []string{"colorblind-friendly dark", "colorblind-friendly light"}},
		{query: "tokyo night", want: []string{"tokyo night"}},
		{query: "  solarized light  ", want: []string{"solarized light"}},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			p := New(Seams{})
			p.Update([]rune("/theme " + tc.query))
			if !p.themeMode {
				t.Fatal("argument should use theme completion mode")
			}
			if p.Len() != len(tc.want) {
				t.Fatalf("matches = %d, want %d", p.Len(), len(tc.want))
			}
			for i, want := range tc.want {
				row := p.SelectedAt(i)
				if row == nil || row.Name != want {
					t.Errorf("match %d = %v, want %q", i, row, want)
				}
			}
			if got := ansi.Strip(p.Rows()); !strings.Contains(got, "> "+tc.want[0]) {
				t.Errorf("rendered picker = %q, want first matching scheme %q", got, tc.want[0])
			}
		})
	}
}

// TestPickerUpdate_BareThemeStaysCommandMode preserves the bare command's picker entry.
func TestPickerUpdate_BareThemeStaysCommandMode(t *testing.T) {
	p := New(Seams{})
	p.Update([]rune("/theme"))
	if p.themeMode {
		t.Fatal("bare /theme should remain a command, not an argument")
	}
	if row := p.Selected(); row == nil || row.Name != "/theme" {
		t.Fatalf("selected row = %v, want /theme", row)
	}
	if got := ansi.Strip(p.Rows()); !strings.Contains(got, "> /theme") {
		t.Errorf("rendered command rows = %q, want /theme", got)
	}
}

// TestThemeModeTabCompletesScheme commits an entire scheme rather than a shared prefix.
func TestThemeModeTabCompletesScheme(t *testing.T) {
	cases := []struct {
		input string
		index int
		want  string
	}{
		{input: "/theme to", want: "/theme tokyo night"},
		{input: "/theme solarized", want: "/theme solarized dark"},
		{input: "/theme colorblind-friendly", index: 1, want: "/theme colorblind-friendly light"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			p, buf := newTabPanel(t, tc.input)
			p.SetIdx(tc.index)
			handled, cmd := p.UpdateKey(tea.Key{Code: tea.KeyTab})
			if !handled || cmd == nil {
				t.Fatal("Tab should complete the highlighted scheme")
			}
			if *buf != tc.want {
				t.Fatalf("composer = %q, want %q", *buf, tc.want)
			}
			msg := cmd()
			completed, ok := msg.(CompletedMsg)
			if !ok || completed.Text != tc.want {
				t.Fatalf("completion message = %#v, want text %q", msg, tc.want)
			}
			if p.themeMode || p.Visible() || p.Rows() != "" {
				t.Fatal("theme completion should reset and hide the popup")
			}
		})
	}
}

// TestThemeModeNoMatches leaves invalid arguments editable without completing a command.
func TestThemeModeNoMatches(t *testing.T) {
	p, buf := newTabPanel(t, "/theme not a scheme")
	if !p.Empty() || !strings.Contains(ansi.Strip(p.Rows()), "No matches") {
		t.Fatalf("invalid scheme should render No matches: %q", p.Rows())
	}
	if handled, _ := p.UpdateKey(tea.Key{Code: tea.KeyTab}); handled {
		t.Fatal("Tab must not consume an unmatched argument")
	}
	if *buf != "/theme not a scheme" {
		t.Fatalf("unmatched argument changed to %q", *buf)
	}
}

// TestThemeModeTransitions prevents a prior argument mode from affecting later completions.
func TestThemeModeTransitions(t *testing.T) {
	p, buf := newTabPanel(t, "/theme dark")
	*buf = "/model al"
	p.SetModelCatalogueSource(func() []ModelRow {
		return []ModelRow{{Label: "Alpha Model", ID: "alpha"}}
	})
	p.Update([]rune(*buf))
	if p.themeMode || !p.IsModelMode() {
		t.Fatal("model completion should replace theme mode")
	}
	if got := ansi.Strip(p.Rows()); !strings.Contains(got, "> Alpha Model") {
		t.Fatalf("model rows = %q", got)
	}
	p.Update([]rune("/theme dark"))
	if p.IsModelMode() || !p.themeMode {
		t.Fatal("theme completion should replace model mode")
	}
	if got := ansi.Strip(p.Rows()); !strings.Contains(got, "> colorblind-friendly dark") {
		t.Fatalf("theme rows = %q", got)
	}
	p.Update(nil)
	if p.themeMode || p.Visible() || p.Rows() != "" {
		t.Fatal("clearing the input should hide and reset theme completion")
	}
}
