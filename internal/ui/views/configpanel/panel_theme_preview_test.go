package configpanel

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// themeRecorder collects the schemes the panel asked the host to paint.
type themeRecorder struct {
	applied []string
}

func (r *themeRecorder) seam(scheme string) tea.Cmd {
	r.applied = append(r.applied, scheme)
	return nil
}

func (r *themeRecorder) last() string {
	if len(r.applied) == 0 {
		return ""
	}
	return r.applied[len(r.applied)-1]
}

// TestColorSchemeSubmenuPreviewsWhileWalking pins that moving inside the
// Color Scheme options repaints the interface: the preview is not confined
// to the card, it is the whole CLI.
func TestColorSchemeSubmenuPreviewsWhileWalking(t *testing.T) {
	testHome(t, map[string]any{"colorScheme": "dark"})
	rec := &themeRecorder{}
	p := New(Seams{ApplyTheme: rec.seam})

	p.OpenColorScheme()
	if len(rec.applied) != 0 {
		t.Fatalf("opening the picker already repainted: %v", rec.applied)
	}

	if _, _ = p.HandleKey(tea.Key{Code: tea.KeyDown}); rec.last() != "solarized dark" {
		t.Fatalf("down did not preview the next scheme: %v", rec.applied)
	}
	if _, _ = p.HandleKey(tea.Key{Code: tea.KeyDown}); rec.last() != "colorblind-friendly dark" {
		t.Fatalf("second down did not preview the next scheme: %v", rec.applied)
	}
	if _, _ = p.HandleKey(tea.Key{Code: tea.KeyUp}); rec.last() != "solarized dark" {
		t.Fatalf("up did not preview the previous scheme: %v", rec.applied)
	}
}

// TestColorSchemeSubmenuEscRestoresTheEntryScheme pins that a preview is
// not a choice: Esc leaves the user with the scheme they had before the
// picker opened, and nothing was written.
func TestColorSchemeSubmenuEscRestoresTheEntryScheme(t *testing.T) {
	dir := testHome(t, map[string]any{"colorScheme": "dark"})
	rec := &themeRecorder{}
	p := New(Seams{ApplyTheme: rec.seam})

	p.OpenColorScheme()
	p.HandleKey(tea.Key{Code: tea.KeyDown})
	p.HandleKey(tea.Key{Code: tea.KeyDown})
	if rec.last() != "colorblind-friendly dark" {
		t.Fatalf("preview did not move: %v", rec.applied)
	}

	if _, _ = p.HandleKey(tea.Key{Code: tea.KeyEsc}); rec.last() != "dark" {
		t.Fatalf("Esc did not restore the entry scheme: %v", rec.applied)
	}
	if p.SubmenuOpen() {
		t.Fatal("Esc left the submenu open")
	}
	if got := valueAt(t, readSettings(t, dir), "colorScheme"); got != "dark" {
		t.Fatalf("preview wrote settings.json: colorScheme = %q", got)
	}
}

// TestColorSchemeSubmenuEnterKeepsTheChosenScheme pins that the committed
// option is the hovered one and that the restore does not undo it.
func TestColorSchemeSubmenuEnterKeepsTheChosenScheme(t *testing.T) {
	dir := testHome(t, map[string]any{"colorScheme": "dark"})
	rec := &themeRecorder{}
	p := New(Seams{ApplyTheme: rec.seam})

	p.OpenColorScheme()
	p.HandleKey(tea.Key{Code: tea.KeyDown})
	if _, _ = p.HandleKey(tea.Key{Code: tea.KeyEnter}); rec.last() != "solarized dark" {
		t.Fatalf("Enter previewed something else: %v", rec.applied)
	}
	if got := valueAt(t, readSettings(t, dir), "colorScheme"); got != "solarized dark" {
		t.Fatalf("Enter did not persist the hovered scheme: colorScheme = %q", got)
	}
}

// TestOtherSubmenusDoNotRepaint pins that the preview is the Color Scheme
// row's alone: walking another row's options must not touch the palette.
func TestOtherSubmenusDoNotRepaint(t *testing.T) {
	testHome(t, map[string]any{"verbosity": "medium"})
	rec := &themeRecorder{}
	p := New(Seams{ApplyTheme: rec.seam})

	p.SetCursor(rowIndex(t, p, "Verbosity"))
	p.HandleKey(tea.Key{Code: tea.KeyEnter})
	p.HandleKey(tea.Key{Code: tea.KeyDown})
	p.HandleKey(tea.Key{Code: tea.KeyEsc})

	if len(rec.applied) != 0 {
		t.Fatalf("a non-theme submenu repainted the interface: %v", rec.applied)
	}
}
