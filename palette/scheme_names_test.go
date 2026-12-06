package palette_test

import (
	"reflect"
	"testing"

	"github.com/justwasm/pigasus/palette"
)

func TestSchemeNameList(t *testing.T) {
	want := []string{
		"colorblind-friendly dark",
		"colorblind-friendly light",
		"dark",
		"light",
		"solarized dark",
		"solarized light",
		"terminal",
		"tokyo night",
	}
	got := palette.SchemeNameList()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SchemeNameList() = %q, want %q", got, want)
	}
	got[0] = "caller mutation"
	if next := palette.SchemeNameList(); !reflect.DeepEqual(next, want) {
		t.Fatalf("a returned list mutated future results: %q", next)
	}
}
