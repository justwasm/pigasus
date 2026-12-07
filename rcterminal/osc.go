// osc.go: the OSC sequences a shell reports.
//
// A shell tells its terminal about its title and working directory with OSC
// 0/2 and OSC 7. Agent status is reported with OSC 7501. The scanner extracts
// this metadata from the pty byte stream while the bytes continue to the
// terminal emulator unchanged.
package rcterminal

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"strings"
)

// oscScanner finds the OSC sequences in a pty byte stream. It keeps
// the tail of a chunk that may hold a half-written sequence, so a
// sequence split across two reads is still found.
type oscScanner struct {
	pending []byte
}

// scan reports terminal metadata, OSC 7501 statuses and support query counts.
func (s *oscScanner) scan(chunk []byte) (title, cwd string, statuses []ProgramStatus, queries int) {
	buf := append(s.pending, chunk...)
	s.pending = nil
	for {
		start := bytes.Index(buf, []byte("\x1b]"))
		if start < 0 {
			s.keepTail(buf)
			return title, cwd, statuses, queries
		}
		body, rest, ok := cutOSC(buf[start+2:])
		if !ok {
			// The sequence is not complete yet.
			s.pending = append([]byte(nil), buf[start:]...)
			return title, cwd, statuses, queries
		}
		buf = rest
		switch {
		case strings.HasPrefix(body, "0;"):
			title = body[2:]
		case strings.HasPrefix(body, "2;"):
			title = body[2:]
		case strings.HasPrefix(body, "7;"):
			cwd = pathFromFileURL(body[2:])
		case body == "7501;?":
			queries++
		case strings.HasPrefix(body, "7501;"):
			if status, ok := parseProgramStatus(body[len("7501;"):]); ok {
				statuses = append(statuses, status)
			}
		}
	}
}

// parseProgramStatus decodes the key/value fields in an OSC 7501 report.
func parseProgramStatus(payload string) (ProgramStatus, bool) {
	var status ProgramStatus
	for _, field := range strings.Split(payload, ":") {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			return ProgramStatus{}, false
		}
		switch key {
		case "state":
			status.State = value
		case "kind":
			status.Kind = value
		case "app":
			status.App = value
		case "id":
			status.ID = value
		case "title":
			status.Title = decodeProgramStatusText(value)
		case "msg":
			status.Message = decodeProgramStatusText(value)
		case "progress":
			status.Progress = value
		}
	}
	switch status.State {
	case "idle", "working", "done", "blocked", "error", "clear":
		return status, true
	default:
		return ProgramStatus{}, false
	}
}

// decodeProgramStatusText decodes the base64 text fields used by OSC 7501.
func decodeProgramStatusText(value string) string {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return value
	}
	return string(decoded)
}

// keepTail remembers the bytes that may begin a sequence.
func (s *oscScanner) keepTail(buf []byte) {
	if len(buf) == 0 {
		return
	}
	if buf[len(buf)-1] == 0x1b {
		s.pending = append([]byte(nil), buf[len(buf)-1:]...)
		return
	}
	if len(buf) >= 2 && buf[len(buf)-2] == 0x1b && buf[len(buf)-1] == ']' {
		s.pending = append([]byte(nil), buf[len(buf)-2:]...)
	}
}

// cutOSC cuts the body of an OSC sequence off the front of buf. The
// sequence ends with BEL or with ST (ESC \). ok is false when the
// sequence is not complete.
func cutOSC(buf []byte) (body string, rest []byte, ok bool) {
	bel := bytes.IndexByte(buf, 0x07)
	st := bytes.Index(buf, []byte("\x1b\\"))
	switch {
	case bel >= 0 && (st < 0 || bel < st):
		return string(buf[:bel]), buf[bel+1:], true
	case st >= 0:
		return string(buf[:st]), buf[st+2:], true
	default:
		return "", buf, false
	}
}

// pathFromFileURL turns the OSC 7 payload into a path.
func pathFromFileURL(payload string) string {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "file://") {
		return trimmed
	}
	path := strings.TrimPrefix(trimmed, "file://")
	if idx := strings.IndexByte(path, '/'); idx > 0 {
		// Drop the host part.
		path = path[idx:]
	}
	if decoded, err := url.PathUnescape(path); err == nil {
		path = decoded
	}
	return path
}
