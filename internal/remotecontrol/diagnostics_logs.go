package remotecontrol

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/justwasm/pigasus/internal/core/clilog"
)

const diagnosticsLogTailBytes = 256 << 10

type diagnosticsLogSnapshot struct {
	revision  string
	items     []map[string]any
	bodies    map[string]diagnosticsBody
	truncated bool
}

// readLogs opens only the current process's configured log. The API never
// accepts paths and never falls back to another process's latest log. ReadAt
// bounds disk I/O even for multi-gigabyte logs or a single enormous log line.
func (h *diagnosticsHTTP) readLogs() (diagnosticsLogSnapshot, error) {
	var snapshot diagnosticsLogSnapshot
	if h.logPath == nil {
		return snapshot, os.ErrNotExist
	}
	path := h.logPath()
	if path == "" {
		return snapshot, os.ErrNotExist
	}
	f, err := os.Open(path)
	if err != nil {
		return snapshot, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return snapshot, err
	}
	if !info.Mode().IsRegular() {
		return snapshot, fmt.Errorf("process log is not a regular file")
	}
	start := max(int64(0), info.Size()-diagnosticsLogTailBytes)
	data := make([]byte, int(info.Size()-start))
	n, err := f.ReadAt(data, start)
	if err != nil && err != io.EOF {
		return snapshot, err
	}
	data = data[:n]
	snapshot.truncated = start != 0
	if start != 0 {
		if newline := bytes.IndexByte(data, '\n'); newline >= 0 {
			start += int64(newline + 1)
			data = data[newline+1:]
		}
	}
	// Include file metadata and bytes, so rewrite, truncation and same-length
	// updates invalidate old resources. Do not hash access time: reads must
	// not change the evidence revision.
	snapshot.revision = diagnosticsRevision([]any{info.Name(), info.Size(), info.ModTime(), string(data)})
	snapshot.items = []map[string]any{}
	snapshot.bodies = make(map[string]diagnosticsBody)
	lines := bytes.SplitAfter(data, []byte{'\n'})
	first := max(0, len(lines)-diagnosticsMaxItems)
	for i, line := range lines {
		if i < first {
			start += int64(len(line))
			snapshot.truncated = true
			continue
		}
		if len(line) == 0 {
			continue
		}
		id := fmt.Sprintf("l-%s-%d", snapshot.revision, start)
		text := clilog.Sanitize(strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r"))
		kept := diagnosticsText(text, diagnosticsMaxText)
		body := diagnosticsBody{ID: id, Text: kept, Bytes: len(text), Truncated: len(kept) < len(text)}
		snapshot.bodies[id] = body
		item := map[string]any{"id": id, "bodyId": id, "offset": start, "summary": "Captured process log line", "bytes": body.Bytes, "truncated": body.Truncated}
		// clilog emits [timestamp] [component] message. Only the fixed
		// metadata prefix belongs in a list; the message is a lazy body.
		if strings.HasPrefix(text, "[") {
			if end := strings.Index(text, "] ["); end > 0 && end <= 64 {
				item["timestamp"] = text[1:end]
				component := text[end+3:]
				if close := strings.IndexByte(component, ']'); close >= 0 && close <= 64 {
					item["component"] = component[:close]
				}
			}
		}
		snapshot.items = append(snapshot.items, item)
		start += int64(len(line))
	}
	return snapshot, nil
}

func (h *diagnosticsHTTP) logs(q url.Values, out *diagnosticsResponse) int {
	snapshot, err := h.readLogs()
	if err != nil {
		if os.IsNotExist(err) {
			out.Availability = diagnosticsUnavailable("No current process log is available.")
			out.Data = map[string]any{"items": []any{}}
			return http.StatusOK
		}
		out.Error = "the configured process log could not be read"
		return http.StatusInternalServerError
	}
	out.Revision = snapshot.revision
	start, end, next, err := diagnosticsPage(q, out.Revision, len(snapshot.items))
	if err != nil {
		return diagnosticsPageError(out, err)
	}
	out.NextCursor = next
	out.Data = map[string]any{"items": snapshot.items[start:end], "total": len(snapshot.items), "truncated": snapshot.truncated, "source": "current process log", "tailBytes": diagnosticsLogTailBytes}
	return http.StatusOK
}

func (h *diagnosticsHTTP) logBody(id string, out *diagnosticsResponse) int {
	parts := strings.Split(id, "-")
	if len(parts) != 3 {
		out.Error = "invalid log resource ID"
		return http.StatusBadRequest
	}
	if _, err := strconv.ParseInt(parts[2], 10, 64); err != nil {
		out.Error = "invalid log resource offset"
		return http.StatusBadRequest
	}
	snapshot, err := h.readLogs()
	if err != nil {
		out.Error = "log resource is no longer available"
		return http.StatusNotFound
	}
	body, found := snapshot.bodies[id]
	if !found {
		out.Error = "log resource changed or was evicted; refresh the process log list"
		return http.StatusNotFound
	}
	out.Scope, out.Conversation = "process", ""
	out.Revision, out.Data = snapshot.revision, body
	return http.StatusOK
}
