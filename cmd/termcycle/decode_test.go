package main

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
)

// frame builds one Connect envelope around a JSON payload.
func frame(payload string) []byte {
	out := make([]byte, 5, 5+len(payload))
	binary.BigEndian.PutUint32(out[1:], uint32(len(payload)))
	return append(out, payload...)
}

func outputPayload(text string) string {
	return `{"output":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `"}`
}

func TestDecoderDecodesBase64Output(t *testing.T) {
	d := newOutputDecoder()
	got := d.feed(frame(outputPayload("MESH_TERMINAL_OK\r\n")))
	if len(got) != 1 || got[0] != "MESH_TERMINAL_OK\r\n" {
		t.Fatalf("got %q", got)
	}
}

// TestDecoderSurvivesSplitFrames is the case that matters: a Read can return
// half a frame. A decoder that assumed alignment would silently drop output,
// which is exactly how the marker went undetected in the first live run.
func TestDecoderSurvivesSplitFrames(t *testing.T) {
	wire := append(frame(outputPayload("hello")), frame(outputPayload("world"))...)
	for _, split := range []int{1, 2, 4, 6, 10} {
		if split >= len(wire) {
			continue
		}
		d := newOutputDecoder()
		var got []string
		got = append(got, d.feed(wire[:split])...)
		got = append(got, d.feed(wire[split:])...)
		if len(got) != 2 || got[0] != "hello" || got[1] != "world" {
			t.Fatalf("split at %d: got %q", split, got)
		}
	}
}

// TestDecoderReportsCwdAndTitle covers the desktop-mode extras, which are not
// base64 output and would be dropped by an output-only decoder.
func TestDecoderReportsCwdAndTitle(t *testing.T) {
	d := newOutputDecoder()
	got := d.feed(append(frame(`{"title":"bash"}`), frame(`{"cwd":"/private/tmp"}`)...))
	if len(got) != 2 {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(got[0], "bash") || !strings.Contains(got[1], "/private/tmp") {
		t.Fatalf("got %q", got)
	}
}

// TestDecoderHandlesMultipleFramesInOneRead is the mirror case: one Read can
// carry several frames, which the first live run did.
func TestDecoderHandlesMultipleFramesInOneRead(t *testing.T) {
	var wire []byte
	for _, s := range []string{"a", "b", "c"} {
		wire = append(wire, frame(outputPayload(s))...)
	}
	got := newOutputDecoder().feed(wire)
	if len(got) != 3 || got[0] != "a" || got[2] != "c" {
		t.Fatalf("got %q", got)
	}
}
