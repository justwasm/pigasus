package terminalpanel

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestInterruptedWriteDoesNotPoisonTheNextOutput pins the reported corruption:
// an output stream cut in the middle of a multi-byte character — what an
// interrupted foreground process leaves behind when Ctrl+C lands mid-write —
// must not eat characters from the next thing the shell prints.
//
// The UTF-8 decoder is stateful across writes, which is required for chunks that
// legitimately split a rune. The bug is the other case: bytes that will never
// arrive. The stale "expecting a continuation byte" state then consumes the
// start of the following output.
func TestInterruptedWriteDoesNotPoisonTheNextOutput(t *testing.T) {
	p := New(12, 60, Seams{
		Standalone: true,
		HostChrome: true,
		Width:      func() int { return 60 },
		Height:     func() int { return 12 },
	})

	// "├" is E2 94 9C. Deliver only the first two bytes: the third never comes,
	// because the process was interrupted there.
	p.WriteOutput([]byte("│   │   \xE2\x94"))
	// The shell then prints its prompt line.
	p.WriteOutput([]byte("wbs $ echo ok\r\n"))

	plain := ansi.Strip(p.Render())
	if !strings.Contains(plain, "echo ok") {
		t.Fatalf("the interrupted rune ate the following output:\n%s", plain)
	}
	if strings.ContainsRune(plain, '\uFFFD') {
		t.Fatalf("a replacement character leaked into the frame:\n%s", plain)
	}
}

// TestChunkedRuneStillJoins pins the case the buffering must keep working: a
// rune split across two writes that do arrive in order renders as one character.
func TestChunkedRuneStillJoins(t *testing.T) {
	p := New(6, 40, Seams{
		Standalone: true,
		HostChrome: true,
		Width:      func() int { return 40 },
		Height:     func() int { return 6 },
	})
	// "├" split 1 + 2 bytes.
	p.WriteOutput([]byte("\xE2"))
	p.WriteOutput([]byte("\x94\x9C"))
	p.WriteOutput([]byte(" joined\r\n"))

	plain := ansi.Strip(p.Render())
	if !strings.Contains(plain, "├ joined") {
		t.Fatalf("a legitimately split rune did not reassemble:\n%q", plain)
	}
	if strings.ContainsRune(plain, '\uFFFD') {
		t.Fatalf("replacement character for a split rune:\n%q", plain)
	}
}
