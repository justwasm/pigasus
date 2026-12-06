package slashcommands

import "testing"

// TestThemeCommand pins the host-owned 1.5.24 command's advertised routing.
func TestThemeCommand(t *testing.T) {
	row, ok := Find("/theme")
	if !ok {
		t.Fatal("/theme is absent from the catalog")
	}
	if row.Name != "/theme" || !row.Dispatched || row.Scope != ScopeHost {
		t.Fatalf("/theme row = %+v, want a dispatched host command", row)
	}
	if row.Description != "Open the color scheme picker or switch schemes" {
		t.Errorf("/theme description = %q", row.Description)
	}
	if canonical, ok := Canonical("theme"); !ok || canonical != "theme" {
		t.Errorf("Canonical(theme) = (%q, %v)", canonical, ok)
	}
	if !Known("/theme") {
		t.Error("the composer must recognize /theme as a command token")
	}
	for _, engine := range []string{"pigasus", "codex", "acp"} {
		rows := FilterScoped("/theme", ScopeContext{EngineName: engine})
		if len(rows) != 1 || rows[0].Name != "/theme" {
			t.Errorf("/theme rows for %s = %+v, want the host command", engine, rows)
		}
	}
}
