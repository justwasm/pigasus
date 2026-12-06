package graphic

import (
	"fmt"
	"strings"
)

// Kitty graphics passthrough inside tmux.
//
// 【一手】 agy 1.5.25 changelog: "Added opt-in Kitty graphics protocol
// passthrough inside `tmux` (3.3+ with `set -g allow-passthrough on`) when
// `AGY_CLI_GRAPHICS=kitty` is set, enabling inline artifact images, diagrams,
// math, and `/swarm board` images locally and over SSH."
//
// tmux does not forward a child program's APC/DCS sequences to the outer
// terminal by default; with `allow-passthrough on` (tmux 3.3+) it forwards a
// sequence that is wrapped in its own DCS passthrough envelope:
//
//	ESC Ptmux; <inner sequence, every ESC doubled> ESC \
//
// So the Kitty Graphics sequence `ESC _ G … ESC \` becomes
//
//	ESC Ptmux; ESC ESC _ G … ESC ESC \ ESC \
//
// The clone carries the `Ptmux;` marker (measured: the 1.5.25 binary's strings
// contain `\x1bPtmux;`) and cannot test for `allow-passthrough` itself — tmux
// ignores unknown sequences when it is off, so wrapping unconditionally while
// multiplexed is the same behaviour the reference documents.

// WrapTmuxPassthrough wraps a terminal escape sequence so tmux's DCS
// passthrough forwards it to the outer terminal. Every ESC byte inside seq is
// doubled, which is what tmux requires for the enclosed sequence, and the
// whole is enclosed in `ESC Ptmux; … ESC \`.
//
// An empty seq is returned unchanged.
func WrapTmuxPassthrough(seq string) string {
	if seq == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(seq)*2 + 8)
	b.WriteString("\x1bPtmux;")
	b.WriteString(strings.ReplaceAll(seq, "\x1b", "\x1b\x1b"))
	b.WriteString("\x1b\\")
	return b.String()
}

// NeedsTmuxPassthrough reports whether sequences emitted under these
// capabilities must be wrapped for tmux. It is true only for forced Kitty mode
// inside a multiplexer: the reference makes passthrough opt-in through
// AGY_CLI_GRAPHICS=kitty, so an unforced detection inside tmux still falls back
// to half-blocks.
func (c Capabilities) NeedsTmuxPassthrough() bool {
	return c.InMultiplexer && c.Forced && c.Protocol == ProtocolKitty
}

// wrapKittyForTerminal applies the tmux envelope to a Kitty sequence when the
// detected capabilities call for it.
func wrapKittyForTerminal(seq string, caps Capabilities) string {
	if caps.NeedsTmuxPassthrough() {
		return WrapTmuxPassthrough(seq)
	}
	return seq
}

// fmtKittyProbe mirrors the query sequence built by KittyProbeSequenceWithEnv;
// it is factored out so the passthrough wrapper can be tested without a probe.
func fmtKittyProbe(id uint32) string {
	return fmt.Sprintf("\x1b_Ga=q,i=%d,s=1,v=1,f=32,t=d;AAAA\x1b\\", id)
}
