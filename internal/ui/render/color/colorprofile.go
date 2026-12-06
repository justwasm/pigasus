// Package termcolor provides terminal color profile detection with
// AGY-compatible precedence.
//
// Two changelog gaps are honoured here:
//
//   - agy 1.3.5: honour LC_TERMINAL=iTerm2 as a 24-bit hint when COLORTERM is
//     not forwarded over SSH.
//     "Fixed colors being reduced to 256 colors in iTerm2 over SSH, where
//     COLORTERM is not forwarded; the CLI now uses full 24-bit color when
//     LC_TERMINAL=iTerm2 is set, unless COLORTERM or NO_COLOR says otherwise."
//
//   - agy 1.5.25: "Improved SSH terminal capability detection by expanding
//     24-bit truecolor detection (when COLORTERM is unset) to 15 terminals
//     (adding iTerm2, WezTerm, Alacritty, Konsole, foot, Warp, and VTE-based
//     terminals) even with AGY_CLI_GRAPHICS=off or inside shpool and zellij,
//     batching terminal background detection into the single startup round
//     trip, and fixing macOS /dev/tty probe failures and swallowed startup
//     keystrokes."
//
// Upstream github.com/charmbracelet/colorprofile already upgrades from COLORTERM
// and from a handful of TERM names (alacritty, foot, wezterm, contour, ghostty,
// kitty, rio, st, xterm-{ghostty,kitty}) plus Google Cloud Shell. What it does
// not do is use the identity a terminal advertises in TERM_PROGRAM, the
// VTE_VERSION marker, KONSOLE_VERSION, or LC_TERMINAL — the very hints that
// survive SSH when COLORTERM does not. Resolve below is the single place that
// policy lives, layered on top of the upstream decision.
//
// Precedence (top wins):
//  1. NO_COLOR (any truthy value) → ASCII (off). Hard opt-out; never overridden.
//  2. Upstream colorprofile.Env, which honours COLORTERM, TERM names, Cloud
//     Shell and terminfo. If it already says TrueColor, honour that and stop.
//  3. A trusted-terminal identity hint (TERM_PROGRAM / VTE_VERSION /
//     KONSOLE_VERSION / LC_TERMINAL) → TrueColor. This is what recovers 24-bit
//     color over SSH, inside zellij and shpool, and with AGY_CLI_GRAPHICS=off,
//     where colors and graphics are independent decisions.
//  4. Otherwise the upstream decision (ANSI, ANSI256, NoTTY, ASCII, …).
package color

import (
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/colorprofile"
)

// Resolve returns the colour profile the CLI should use for the given
// environment. It is a deterministic wrapper around the upstream
// colorprofile.Env plus the terminal-identity upgrade rules above. env is
// parsed like os.Environ (each entry is "KEY=VALUE"); if it is nil or empty,
// os.Environ() is read.
func Resolve(env []string) colorprofile.Profile {
	if len(env) == 0 {
		env = os.Environ()
	}

	// Rule 1: NO_COLOR is a hard opt-out (https://no-color.org/). It
	// wins over every other rule, including a truecolor identity hint.
	if noColor, _ := strconv.ParseBool(lookupEnv(env, "NO_COLOR")); noColor {
		return colorprofile.ASCII
	}

	// Rule 2: delegate to upstream. If it already says TrueColor —
	// because COLORTERM=truecolor (etc.), TERM=alacritty/kitty/etc.,
	// Cloud Shell, terminfo Tc/RGB, … — honour that and stop.
	base := colorprofile.Env(env)
	if base == colorprofile.TrueColor {
		return colorprofile.TrueColor
	}

	// Rule 3: a trusted terminal identity, used only when the environment
	// did not already settle on TrueColor. This is the SSH / multiplexer
	// recovery path.
	if terminalTrueColorHint(env) {
		return colorprofile.TrueColor
	}

	// Rule 4: fall back to whatever upstream decided (ANSI, ANSI256,
	// NoTTY, ASCII, …).
	return base
}

// terminalTrueColorHint reports whether the environment carries the identity
// of a terminal known to render 24-bit colour, even when COLORTERM is unset.
//
// The families and the markers each one sets:
//
//	iTerm2          TERM_PROGRAM=iTerm.app  or  LC_TERMINAL=iTerm2
//	WezTerm         TERM_PROGRAM=WezTerm    (TERM=wezterm is upstream's job)
//	Warp            TERM_PROGRAM=WarpTerminal
//	VTE-based       VTE_VERSION set (GNOME Terminal, Tilix, XFCE, Terminator…)
//	Konsole         KONSOLE_VERSION set  or  TERM_PROGRAM=Konsole  or  TERM=konsole*
//	foot            TERM=foot*        (also upstream)
//	Alacritty       TERM=alacritty*   (also upstream)
//
// Every marker survives SSH and is forwarded through tmux, zellij and shpool,
// which is exactly why these are consulted and COLORTERM-style signals are not
// enough. Apple_Terminal is deliberately absent: it is 256-colour only.
func terminalTrueColorHint(env []string) bool {
	termProgram := strings.TrimSpace(lookupEnv(env, "TERM_PROGRAM"))
	switch strings.ToLower(termProgram) {
	case "iterm.app", "wezterm", "warpterminal", "konsole", "ptyxis":
		return true
	}

	if strings.EqualFold(strings.TrimSpace(lookupEnv(env, "LC_TERMINAL")), "iTerm2") {
		return true
	}

	// Version markers a terminal sets instead of a name. 【反编译】 the
	// 1.5.25 binary's startup detection carries exactly these keys beside
	// `TERM_PROGRAM`: TERMUX_VERSION, WARP_HONOR_PS1, PTYXIS_VERSION,
	// GUAKE_TAB_UUID, plus the gnome_terminal / apple_terminal /
	// is_cloud_shell flags that classify the terminal from TERM.
	for _, key := range []string{"VTE_VERSION", "KONSOLE_VERSION", "TERMUX_VERSION", "WARP_HONOR_PS1", "PTYXIS_VERSION", "GUAKE_TAB_UUID"} {
		if strings.TrimSpace(lookupEnv(env, key)) != "" {
			return true
		}
	}

	// A TERM that names a truecolor terminal explicitly. The suffix check
	// guards against substring false positives like "konsole-direct".
	termLower := strings.ToLower(strings.TrimSpace(lookupEnv(env, "TERM")))
	for _, prefix := range []string{"alacritty", "foot", "wezterm", "konsole"} {
		if termLower == prefix || strings.HasPrefix(termLower, prefix+"-") {
			return true
		}
	}

	return false
}

// lookupEnv returns the value of the first KEY=entry in env, or "" if the key
// is not set. Matches os.LookupEnv's "value, found" semantics on the value
// side; the caller uses strconv.ParseBool which already treats "" as "unset".
func lookupEnv(env []string, key string) string {
	prefix := key + "="
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			return e[len(prefix):]
		}
	}
	return ""
}
