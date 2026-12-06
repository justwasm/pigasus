package tui

import (
	"encoding/base64"
	"encoding/binary"
	"testing"
)

func termFrame(payload string) []byte {
	out := make([]byte, 5, 5+len(payload))
	binary.BigEndian.PutUint32(out[1:], uint32(len(payload)))
	return append(out, payload...)
}

func termOutput(text string) string {
	return `{"output":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `"}`
}

// TestTerminalFrameDecoderReadsBase64Output pins the wire shape: the payload's
// `output` is base64, so a decoder that passed it through would hand the UI
// encoded text — which is exactly what happened in the first live run of the
// standalone tool.
func TestTerminalFrameDecoderReadsBase64Output(t *testing.T) {
	events := newTerminalFrameDecoder().feed(termFrame(termOutput("MESH_TERMINAL_OK\r\n")))
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if got := string(events[0].Output); got != "MESH_TERMINAL_OK\r\n" {
		t.Fatalf("output = %q", got)
	}
}

// TestTerminalFrameDecoderSurvivesSplitFrames is the case that decides whether
// this works reliably: one Read can return half a frame.
func TestTerminalFrameDecoderSurvivesSplitFrames(t *testing.T) {
	wire := append(termFrame(termOutput("hello")), termFrame(termOutput("world"))...)
	for _, split := range []int{1, 3, 5, 8, 14} {
		if split >= len(wire) {
			continue
		}
		d := newTerminalFrameDecoder()
		var got string
		for _, e := range d.feed(wire[:split]) {
			got += string(e.Output)
		}
		for _, e := range d.feed(wire[split:]) {
			got += string(e.Output)
		}
		if got != "helloworld" {
			t.Fatalf("split at %d: got %q", split, got)
		}
	}
}

// TestTerminalFrameDecoderCarriesCwdAndTitle covers the desktop extras, which
// the UI uses to follow the shell's directory and label the tab.
func TestTerminalFrameDecoderCarriesCwdAndTitle(t *testing.T) {
	events := newTerminalFrameDecoder().feed(
		append(termFrame(`{"title":"bash"}`), termFrame(`{"cwd":"/private/tmp"}`)...))
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	if events[0].Title != "bash" {
		t.Errorf("title = %q", events[0].Title)
	}
	if events[1].Cwd != "/private/tmp" {
		t.Errorf("cwd = %q", events[1].Cwd)
	}
}

// TestTerminalFrameDecoderDropsEmptyFrames keeps the final Connect frame (which
// carries no members) from becoming a zero-length event the UI would render.
func TestTerminalFrameDecoderDropsEmptyFrames(t *testing.T) {
	if events := newTerminalFrameDecoder().feed(termFrame(`{}`)); len(events) != 0 {
		t.Fatalf("events = %d, want 0", len(events))
	}
}

// TestTerminalFrameDecoderReadsExitCode covers a shell exiting: the event has no
// output but does carry the code, and dropping it would leave the panel waiting.
func TestTerminalFrameDecoderReadsExitCode(t *testing.T) {
	events := newTerminalFrameDecoder().feed(termFrame(`{"exitCode":0}`))
	if len(events) != 1 || events[0].ExitCode == nil || *events[0].ExitCode != 0 {
		t.Fatalf("events = %+v", events)
	}
}
