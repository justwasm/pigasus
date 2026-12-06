package palette

// StatusModeColor is the colour the status row's mode prefix is painted
// with, or "" when the mode carries no prefix at all.
//
// The stored-empty mode draws nothing: it is the absence of a saved choice
// rather than a word the user cycled to, so there is nothing to draw.
//
// The three real modes all draw, each in one of the scheme's slots:
//
//	auto          the warning foreground  (#CB4B16 solarized light, #F9AB00 dark)
//	plan          the accent              (#268BD2 solarized light, #8AB4F8 dark)
//	accept-edits  the agent foreground    (#859900 solarized light, #81C995 dark)
//
// 【一手】 auto's amber is the warning slot, not a hard-coded brand colour.
// Two truecolour captures of the reference's status row under two schemes
// agree on the slot and differ on the value: cycle-283 records
// "\x1b[38;2;203;75;22mauto\x1b[38;2;101;123;131m · MiniMax M3" under solarized
// light (#CB4B16), and the 1.5.12 measurement behind 8926c16e records #F9AB00,
// the value the dark scheme gives that same slot. A literal cannot produce
// both, which is why the value is a slot.
//
// 【一手】 The reference does not set bold on the word. Both captures close it
// with a colour-only escape and then draw the separator and the model in the
// dim foreground, so a bold open would have run on into both.
//
// auto draws at all for a reason the reference does not need: agy 1.5.18 was
// measured drawing no prefix for it, and a shift+tab stop that renders
// identically to a dropped row leaves the user unable to tell which mode they
// landed on. That is a deliberate divergence, and the word takes the warning
// slot rather than the dim foreground so the prefix reads as a mode instead of
// blending into the separator behind it.
func StatusModeColor(mode string) string {
	switch mode {
	case "auto":
		return WarningOpen
	case "plan":
		return BlueOpen
	case "accept-edits":
		return AgentFgOpen
	}
	return ""
}

// StatusModePrefix reports whether the mode is drawn on the status row at
// all, and its text with the separator when it is.
//
// Every real mode draws "<mode> · "; only the stored-empty value draws
// nothing. See StatusModeColor for why auto is included.
func StatusModePrefix(mode string) string {
	if StatusModeColor(mode) == "" {
		return ""
	}
	return mode + " · "
}

// StatusModeClose ends the mode word and returns the row to its baseline — the
// dim foreground with no intensity — or "" when the mode draws nothing.
//
// No mode currently opens an intensity, so today this is a colour restore. The
// intensity reset (SGR 22 clears both bold and faint) is kept ahead of it
// because the row must not depend on that staying true: a mode that later adds
// bold would otherwise leave it set on the separator and on the model, and the
// bug would show as the model changing weight with the mode rather than as a
// missing close. TestStatusModeCloseRestoresTheBaseline is what turns that from
// a comment into an enforced rule — it applies open + close across every scheme
// and fails if any attribute the open set survives.
//
// It deliberately does not emit a full reset (SGR 0): a reset would also clear
// a background the caller had set around the row, and the row is a view — it
// may only undo what it did.
func StatusModeClose(mode string) string {
	if StatusModeColor(mode) == "" {
		return ""
	}
	return "\x1b[22m" + DimGrayOpen
}
