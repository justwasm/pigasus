package subagenttools

import "testing"

// TestFlashModelAliasesUseHydrogen ensures aliases do not dispatch retired built-ins.
func TestFlashModelAliasesUseHydrogen(t *testing.T) {
	for _, alias := range []string{"flash", "flash_lite"} {
		if got := invModel(Invocation{Model: alias}, Deps{}); got != "gemini-4-hydrogen-high" {
			t.Errorf("invModel(%q) = %q, want gemini-4-hydrogen-high", alias, got)
		}
	}
	if got := invModel(Invocation{Model: "inherit"}, Deps{Model: "configured-model"}); got != "configured-model" {
		t.Errorf("inherited configured model = %q, want configured-model", got)
	}
}
