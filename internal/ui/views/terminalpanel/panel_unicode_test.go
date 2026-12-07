package terminalpanel

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// treeOutput is the shape that was reported broken in a hosted shell tab: two
// levels of box-drawing prefixes plus a deeper branch. Every rune is width 1,
// so any loss is a cell/byte boundary bug, not a wide-character one.
var treeOutput = strings.Join([]string{
	"│   │   │   │   ├── dependency-examples.json",
	"│   │   │   │   ├── FINDINGS.md",
	"│   │   │   │   ├── focused-dependencies.tsv",
	"│   │   │   │   ├── ghidra-decompile.log",
	"│   │   │   │   ├── algol_nu.xml",
	"│   │   │   │   │   ├── algol.xml",
	"│   │   │   │   │   ├── arduino.xml",
	"│   │   │   │   │   └── ashen.xml",
}, "\r\n")

// TestHostChromePreservesBoxDrawingAcrossChunks pins that box-drawing text
// survives rendering, including when it arrives split at arbitrary byte
// boundaries — which is how a PTY delivers a large `tree` listing.
func TestHostChromePreservesBoxDrawingAcrossChunks(t *testing.T) {
	p := New(24, 100, Seams{
		Standalone: true,
		HostChrome: true,
		Width:      func() int { return 100 },
		Height:     func() int { return 24 },
	})

	// Split the payload on a 3-byte boundary inside a box-drawing rune so a
	// byte-wise decoder would corrupt one character.
	data := []byte(treeOutput)
	for i := 0; i < len(data); i += 7 {
		end := min(i+7, len(data))
		p.WriteOutput(data[i:end])
	}

	rendered := p.Render()
	lines := strings.Split(rendered, "\n")
	if len(lines) != 24 {
		t.Fatalf("rendered %d lines, want 24", len(lines))
	}
	plain := ansi.Strip(rendered)
	for _, want := range []string{
		"├── dependency-examples.json",
		"├── FINDINGS.md",
		"├── focused-dependencies.tsv",
		"├── ghidra-decompile.log",
		"├── algol_nu.xml",
		"├── algol.xml",
		"├── arduino.xml",
		"└── ashen.xml",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("box-drawing text lost after chunked delivery; missing %q in:\n%s", want, plain)
		}
	}
	// The exact reported symptom: a truncated prefix that left a stray letter.
	if strings.Contains(plain, "│ C algol") {
		t.Fatalf("prefix was corrupted as reported:\n%s", plain)
	}
}

// TestHostChromeKeepsLineWidthOnWideLines pins that a line at or over the
// viewport width is cut on a rune boundary and not padded to a different width.
func TestHostChromeKeepsLineWidthOnWideLines(t *testing.T) {
	p := New(10, 20, Seams{
		Standalone: true,
		HostChrome: true,
		Width:      func() int { return 20 },
		Height:     func() int { return 10 },
	})
	p.WriteOutput([]byte("│   │   │   │   ├── very-long-file-name.xml\r\n"))

	for _, line := range strings.Split(p.Render(), "\n") {
		if w := ansi.StringWidth(line); w != 20 {
			t.Fatalf("line width = %d, want 20: %q", w, ansi.Strip(line))
		}
		if strings.ContainsRune(line, '\uFFFD') {
			t.Fatalf("truncation split a rune: %q", line)
		}
	}
}
