package modelpicker

import (
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/catalog"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
	"github.com/justwasm/pigasus/palette"
)

// TestHydrogenAndSonarRenderDistinctSelectableRows verifies the normal no-env picker surface.
func TestHydrogenAndSonarRenderDistinctSelectableRows(t *testing.T) {
	isolateCatalogue(t)
	t.Setenv("OPENAGY_UNDOCUMENTED_MODELS", "")
	t.Setenv("GEMINI_API_KEY", "")
	p := New(Seams{CurrentModelLabel: func() string { return catalog.DefaultModel }})
	lines := p.Lines()
	counts := map[string]int{"Gemini 4 Hydrogen": 0, catalog.SonarModelLabel: 0}
	for _, line := range lines {
		plain := strings.TrimSpace(stripSGR(line))
		plain = strings.TrimSpace(strings.TrimPrefix(plain, ">"))
		label := strings.TrimSpace(strings.Split(plain, "(current)")[0])
		if _, ok := counts[label]; !ok {
			continue
		}
		counts[label]++
		if strings.Contains(line, palette.DimGrayOpen) {
			t.Errorf("selectable model row rendered dim: %q", line)
		}
	}
	for label, count := range counts {
		if count != 1 {
			t.Errorf("%q rendered %d times, want exactly once; lines:\n%s", label, count, strings.Join(lines, "\n"))
		}
	}
	for _, row := range p.Rows() {
		if row.Slug == "gemini-3.8-flash" {
			t.Fatal("retired Gemini 3.8 builtin row is selectable")
		}
		if row.Slug != "gemini-4-hydrogen" && row.Slug != catalog.SonarModelID {
			continue
		}
		if row.Dim || len(row.Tiers) != 4 || row.CatalogueID(2) != row.Slug+"-high" {
			t.Errorf("unexpected selectable four-tier row: %+v", row)
		}
	}
}

// TestConfiguredRetiredNameRemainsSelectable protects an operator-owned model from builtin retirement.
func TestConfiguredRetiredNameRemainsSelectable(t *testing.T) {
	configtest.WriteProviders(t, `{"providers":{"custom":{"type":"openai","base_url":"https://models.example/v1","models":[{"id":"gemini-3.8-flash-high","name":"Custom Gemini 3.8","model":"operator-model"}]}}}`)
	p := New(Seams{CurrentModelLabel: func() string { return "Custom Gemini 3.8" }})
	var row *Row
	for _, candidate := range p.Rows() {
		if candidate.Slug == "gemini-3.8-flash-high" {
			candidate := candidate
			row = &candidate
		}
	}
	if row == nil || row.Dim {
		t.Fatalf("configured retired-name model missing or disabled: %+v", row)
	}
	rendered := stripSGR(strings.Join(p.Lines(), "\n"))
	if !strings.Contains(rendered, "Custom Gemini 3.8") || !strings.Contains(rendered, "(current)") {
		t.Fatalf("configured model missing from rendered picker:\n%s", rendered)
	}
}
