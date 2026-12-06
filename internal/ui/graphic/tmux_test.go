package graphic

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// mustPNG encodes a small opaque PNG for the render tests.
func mustPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// TestWrapTmuxPassthrough pins the envelope tmux 3.3+ needs: ESC Ptmux; then
// the inner sequence with every ESC doubled, then ESC backslash.
func TestWrapTmuxPassthrough(t *testing.T) {
	inner := "\x1b_Ga=T,f=100;AAAA\x1b\\"
	got := WrapTmuxPassthrough(inner)
	want := "\x1bPtmux;\x1b\x1b_Ga=T,f=100;AAAA\x1b\x1b\\\x1b\\"
	if got != want {
		t.Fatalf("WrapTmuxPassthrough:\n got %q\nwant %q", got, want)
	}
}

func TestWrapTmuxPassthroughEmpty(t *testing.T) {
	if got := WrapTmuxPassthrough(""); got != "" {
		t.Fatalf("empty sequence wrapped to %q, want empty", got)
	}
}

// TestNeedsTmuxPassthrough pins the trigger: only forced Kitty mode inside a
// multiplexer wraps. Unforced detection inside tmux still falls back.
func TestNeedsTmuxPassthrough(t *testing.T) {
	cases := []struct {
		name string
		caps Capabilities
		want bool
	}{
		{"forced kitty in tmux", Capabilities{Protocol: ProtocolKitty, Forced: true, InMultiplexer: true}, true},
		{"forced kitty outside tmux", Capabilities{Protocol: ProtocolKitty, Forced: true, InMultiplexer: false}, false},
		{"unforced kitty in tmux", Capabilities{Protocol: ProtocolKitty, Forced: false, InMultiplexer: true}, false},
		{"forced off in tmux", Capabilities{Protocol: ProtocolNone, Forced: true, InMultiplexer: true}, false},
		{"iterm2 in tmux", Capabilities{Protocol: ProtocolITerm2, Forced: true, InMultiplexer: true}, false},
	}
	for _, tc := range cases {
		if got := tc.caps.NeedsTmuxPassthrough(); got != tc.want {
			t.Errorf("%s: NeedsTmuxPassthrough = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestRenderPNGWrapsInsideTmux pins that RenderPNG wraps the Kitty sequence for
// tmux when AGY_CLI_GRAPHICS=kitty is forced, and leaves it bare outside a
// multiplexer.
func TestRenderPNGWrapsInsideTmux(t *testing.T) {
	png := mustPNG(t)

	tmuxEnv := func(k string) string {
		switch k {
		case "TMUX":
			return "/tmp/tmux-501/default,1234,0"
		case "AGY_CLI_GRAPHICS":
			return "kitty"
		}
		return ""
	}
	inTmux := Detect(tmuxEnv)
	out, err := RenderPNG(png, ImageOptions{Cols: 4}, inTmux)
	if err != nil {
		t.Fatalf("RenderPNG in tmux: %v", err)
	}
	if !strings.HasPrefix(out, "\x1bPtmux;") {
		t.Errorf("Kitty sequence inside forced tmux is not wrapped: %q", out[:min(len(out), 24)])
	}
	if !strings.Contains(out, "\x1b\x1b_G") {
		t.Errorf("inner ESC not doubled for tmux: %q", out)
	}

	// Forced Kitty outside a multiplexer stays bare.
	bare := Detect(func(k string) string {
		if k == "AGY_CLI_GRAPHICS" {
			return "kitty"
		}
		return ""
	})
	out, err = RenderPNG(png, ImageOptions{Cols: 4}, bare)
	if err != nil {
		t.Fatalf("RenderPNG bare: %v", err)
	}
	if strings.HasPrefix(out, "\x1bPtmux;") {
		t.Errorf("bare Kitty sequence should not be wrapped: %q", out[:min(len(out), 24)])
	}
	if !strings.HasPrefix(out, "\x1b_G") {
		t.Errorf("bare Kitty sequence should start with its own APC: %q", out[:min(len(out), 16)])
	}
}

// TestKittyProbeWrapsInsideTmux pins that the probe sequence is wrapped too,
// so it reaches the outer terminal through tmux.
func TestKittyProbeWrapsInsideTmux(t *testing.T) {
	tmuxEnv := func(k string) string {
		switch k {
		case "TMUX":
			return "1"
		case "AGY_CLI_GRAPHICS":
			return "kitty"
		}
		return ""
	}
	got := KittyProbeSequenceWithEnv(7, tmuxEnv)
	if !strings.HasPrefix(got, "\x1bPtmux;") {
		t.Fatalf("probe inside forced tmux is not wrapped: %q", got)
	}
	if !strings.Contains(got, "\x1b\x1b_Ga=q,i=7,") {
		t.Errorf("probe inner sequence not doubled: %q", got)
	}
}
