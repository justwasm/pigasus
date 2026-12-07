package cli

import (
	"io"
	"strings"
	"testing"
)

// TestWebLiveFlags pins aliases, defaults, boolean values and desktop independence.
func TestWebLiveFlags(t *testing.T) {
	var captured WebArgs
	RegisterWebHandler(func(_ *JetskiCLI, args WebArgs) error { captured = args; return nil })
	defer RegisterWebHandler(nil)
	j := &JetskiCLI{Name: "pigasus", Out: io.Discard, ErrOut: io.Discard}
	for _, tc := range []struct {
		name          string
		args          []string
		live, desktop bool
	}{
		{name: "default"},
		{name: "live", args: []string{"--live"}, live: true},
		{name: "voice alias", args: []string{"--voice"}, live: true},
		{name: "explicit true", args: []string{"--voice=true"}, live: true},
		{name: "explicit false", args: []string{"--live=false"}},
		{name: "desktop alone", args: []string{"--desktop"}, desktop: true},
		{name: "desktop live", args: []string{"--desktop", "--live"}, live: true, desktop: true},
		{name: "api only", args: []string{"--api-only", "--live"}, live: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := runWeb(j, tc.args); err != nil {
				t.Fatal(err)
			}
			if captured.Live != tc.live || captured.Desktop != tc.desktop {
				t.Fatalf("got %+v, want live=%v desktop=%v", captured, tc.live, tc.desktop)
			}
		})
	}
}

// TestWebLiveInvalidCombinations ensures unsupported local overrides fail explicitly.
func TestWebLiveInvalidCombinations(t *testing.T) {
	j := &JetskiCLI{Name: "pigasus", Out: io.Discard, ErrOut: io.Discard}
	for _, args := range [][]string{
		{"--live", "--ui-only"},
		{"--voice", "--reference-backend", "127.0.0.1:8802"},
		{"--live=invalid"},
	} {
		if _, err := parseWebFlags(j, args, usageWeb(j.Name)); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	for _, flag := range []string{"--live", "--voice"} {
		if !strings.Contains(usageWeb(j.Name), flag) {
			t.Errorf("help missing %s", flag)
		}
	}
}
