package color

import (
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func env256() []string {
	return []string{"TERM=xterm-256color"}
}

func TestLC_Terminal_TrueColor(t *testing.T) {
	env := append(env256(), "COLORTERM=truecolor")
	if got := Resolve(env); got != colorprofile.TrueColor {
		t.Errorf("COLORTERM=truecolor: want TrueColor, got %s", got)
	}
}

func TestLC_Terminal_ItTerm2Only(t *testing.T) {
	env := append(env256(), "LC_TERMINAL=iTerm2")
	if got := Resolve(env); got != colorprofile.TrueColor {
		t.Errorf("LC_TERMINAL=iTerm2 only: want TrueColor, got %s", got)
	}
}

func TestLC_Terminal_NeitherSet(t *testing.T) {
	env := env256()
	got := Resolve(env)
	if got == colorprofile.TrueColor {
		t.Errorf("no colorterm/env set: must NOT be TrueColor, got %s", got)
	}
	if got != colorprofile.ANSI256 {
		t.Errorf("no colorterm/env set: want ANSI256 (TERM=xterm-256color base), got %s", got)
	}
}

func TestLC_Terminal_NoColorWins(t *testing.T) {
	for _, noCol := range []string{"1", "true", "True", "TRUE"} {
		t.Run("NO_COLOR="+noCol, func(t *testing.T) {
			env := []string{"TERM=xterm-256color", "LC_TERMINAL=iTerm2", "NO_COLOR=" + noCol}
			got := Resolve(env)
			if got != colorprofile.ASCII {
				t.Errorf("NO_COLOR=%s + LC_TERMINAL=iTerm2: want ASCII (NO_COLOR hard opt-out), got %s", noCol, got)
			}
		})
	}
}

func TestLC_Terminal_ColorTermWins(t *testing.T) {
	for _, colorTerm := range []string{"truecolor", "24bit", "yes", "true"} {
		t.Run("COLORTERM="+colorTerm, func(t *testing.T) {
			env := []string{
				"TERM=xterm-256color",
				"COLORTERM=" + colorTerm,
				"LC_TERMINAL=iTerm2",
			}
			if got := Resolve(env); got != colorprofile.TrueColor {
				t.Errorf("COLORTERM=%s + LC_TERMINAL=iTerm2: want TrueColor, got %s", colorTerm, got)
			}
		})
	}
}

func TestLC_Terminal_LowercaseItTerm2(t *testing.T) {
	for _, val := range []string{"iTerm2", "iterm2", "ITERM2", "ItErM2"} {
		t.Run("LC_TERMINAL="+val, func(t *testing.T) {
			env := append(env256(), "LC_TERMINAL="+val)
			if got := Resolve(env); got != colorprofile.TrueColor {
				t.Errorf("LC_TERMINAL=%s: want TrueColor, got %s", val, got)
			}
		})
	}
}

func TestLC_Terminal_NotItTerm2(t *testing.T) {
	for _, val := range []string{"xterm", "tmux", "screen", "wezterm", ""} {
		t.Run("LC_TERMINAL="+val, func(t *testing.T) {
			env := append(env256(), "LC_TERMINAL="+val)
			got := Resolve(env)
			if got == colorprofile.TrueColor {
				t.Errorf("LC_TERMINAL=%s: must NOT upgrade to TrueColor (only iTerm2 does), got %s", val, got)
			}
		})
	}
}

// TestTerminalIdentityHints pins the 1.5.25 expansion: each family is upgraded
// to TrueColor from the identity it advertises, with COLORTERM unset, which is
// the SSH / multiplexer case.
func TestTerminalIdentityHints(t *testing.T) {
	truecolor := map[string][]string{
		"iTerm2 TERM_PROGRAM":  {"TERM=xterm-256color", "TERM_PROGRAM=iTerm.app"},
		"iTerm2 LC_TERMINAL":   {"TERM=xterm-256color", "LC_TERMINAL=iTerm2"},
		"WezTerm TERM_PROGRAM": {"TERM=xterm-256color", "TERM_PROGRAM=WezTerm"},
		"Warp":                 {"TERM=xterm-256color", "TERM_PROGRAM=WarpTerminal"},
		"VTE":                  {"TERM=xterm-256color", "VTE_VERSION=7402"},
		"Konsole VERSION":      {"TERM=xterm-256color", "KONSOLE_VERSION=230401"},
		"Konsole TERM_PROGRAM": {"TERM=xterm-256color", "TERM_PROGRAM=Konsole"},
		"Konsole TERM":         {"TERM=konsole-256color"},
		"foot TERM":            {"TERM=foot"},
		"foot TERM variant":    {"TERM=foot-extra"},
		"Alacritty TERM":       {"TERM=alacritty"},
		"wezterm TERM":         {"TERM=wezterm"},
		// The SSH + multiplexer cases the changelog calls out.
		"VTE inside tmux":   {"TERM=screen-256color", "TMUX=/tmp/tmux,1,0", "VTE_VERSION=7402"},
		"WezTerm in zellij": {"TERM=xterm-256color", "ZELLIJ=0", "TERM_PROGRAM=WezTerm"},
	}
	for name, env := range truecolor {
		t.Run(name, func(t *testing.T) {
			if got := Resolve(env); got != colorprofile.TrueColor {
				t.Errorf("%s: want TrueColor, got %s", name, got)
			}
		})
	}
}

// TestTerminalIdentityHintsNotUpgraded pins the terminals and shapes that must
// stay at the upstream decision.
func TestTerminalIdentityHintsNotUpgraded(t *testing.T) {
	cases := map[string][]string{
		"Apple Terminal":       {"TERM=xterm-256color", "TERM_PROGRAM=Apple_Terminal"},
		"unknown TERM_PROGRAM": {"TERM=xterm-256color", "TERM_PROGRAM=SomeRandomEmu"},
		"konsole substring":    {"TERM=xkonsole-256color"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			if got := Resolve(env); got == colorprofile.TrueColor {
				t.Errorf("%s: must NOT upgrade to TrueColor, got %s", name, got)
			}
		})
	}
}

// TestIdentityHintRespectsNoColor pins that NO_COLOR still wins over the new
// identity hints.
func TestIdentityHintRespectsNoColor(t *testing.T) {
	env := []string{"TERM=xterm-256color", "VTE_VERSION=7402", "NO_COLOR=1"}
	if got := Resolve(env); got != colorprofile.ASCII {
		t.Errorf("NO_COLOR + VTE: want ASCII, got %s", got)
	}
}

// TestTerminalVersionMarkers pins the markers the 1.5.25 binary's own startup
// detection reads: TERMUX_VERSION, WARP_HONOR_PS1, PTYXIS_VERSION and
// GUAKE_TAB_UUID, beside VTE_VERSION and KONSOLE_VERSION.
func TestTerminalVersionMarkers(t *testing.T) {
	for _, key := range []string{"VTE_VERSION", "KONSOLE_VERSION", "TERMUX_VERSION", "WARP_HONOR_PS1", "PTYXIS_VERSION", "GUAKE_TAB_UUID"} {
		t.Run(key, func(t *testing.T) {
			env := []string{"TERM=xterm-256color", key + "=1"}
			if got := Resolve(env); got != colorprofile.TrueColor {
				t.Errorf("%s: want TrueColor, got %s", key, got)
			}
		})
	}
	t.Run("Termux inside tmux", func(t *testing.T) {
		env := []string{"TERM=screen-256color", "TMUX=/tmp/tmux,1,0", "TERMUX_VERSION=0.118"}
		if got := Resolve(env); got != colorprofile.TrueColor {
			t.Errorf("want TrueColor, got %s", got)
		}
	})
}
