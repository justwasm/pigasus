package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
)

// outputDecoder turns the StreamTerminalOutput byte stream into readable text.
//
// Two layers, and both matter:
//
//	Connect envelope   [flag:1][length:4 big-endian][json payload]
//	payload            {"output":"<base64>"} or {"cwd":"…"} or {"title":"…"}
//
// Frames are *not* aligned to reads: a single Read can return half a frame, or
// several frames plus a partial one. The decoder therefore buffers, which is
// the difference between "decodes correctly" and "works only when the network
// happens to chunk on frame boundaries".
type outputDecoder struct {
	buf bytes.Buffer
}

func newOutputDecoder() *outputDecoder { return &outputDecoder{} }

// feed appends raw bytes and returns every complete frame's decoded text.
func (d *outputDecoder) feed(p []byte) []string {
	d.buf.Write(p)
	var out []string
	for {
		raw := d.buf.Bytes()
		if len(raw) < 5 {
			return out
		}
		n := int(binary.BigEndian.Uint32(raw[1:5]))
		if n < 0 || n > 8<<20 {
			// Not a frame boundary we understand; drop everything rather than
			// spin. The caller still sees the byte count.
			d.buf.Reset()
			return out
		}
		if len(raw) < 5+n {
			return out
		}
		payload := append([]byte(nil), raw[5:5+n]...)
		d.buf.Next(5 + n)
		if text := decodePayload(payload); text != "" {
			out = append(out, text)
		}
	}
}

// decodePayload reads one Connect JSON payload. `output` is base64 in this
// service, so it is decoded; other members are reported as their own text.
func decodePayload(payload []byte) string {
	var msg struct {
		Output   string `json:"output"`
		Cwd      string `json:"cwd"`
		Title    string `json:"title"`
		IsScroll bool   `json:"isScrollback"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		return string(payload)
	}
	if msg.Output != "" {
		if decoded, err := base64.StdEncoding.DecodeString(msg.Output); err == nil {
			return string(decoded)
		}
		return msg.Output
	}
	if msg.Cwd != "" {
		return "cwd: " + msg.Cwd
	}
	if msg.Title != "" {
		return "title: " + msg.Title
	}
	return ""
}
