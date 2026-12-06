package tui

// mesh_terminal_service.go — the mesh-backed TerminalService.
//
// This is the third implementation of TerminalService, beside Local (pseudo
// terminals in this process) and RemoteAgent (an attached ACP/AHP engine). It
// drives a *remote pigasus/agy host* over an authenticated WebRTC mesh session,
// using the same LanguageServerService terminal RPCs the remote-control page
// uses:
//
//	CreateTerminal        → TerminalInfo
//	ListTerminals         → []TerminalInfo
//	SendTerminalInput     → ack
//	StreamTerminalOutput  → TerminalEvent stream
//	CloseTerminal
//
// The RPCs are ordinary HTTP over the session (rcmeshhttp), so this file is a
// thin adapter: it owns the session's lifetime and the shape conversion, and
// nothing about WebRTC.
//
// # Measured
//
// 【一手】 against agy 1.5.20 and against `pigasus remote-control serve
// --desktop`, 5/5 rounds, three calls each. Notes that cost attempts:
//
//   - CreateTerminal takes workspace_uri, not cwd.
//   - SendTerminalInput's `input` is BYTES in a oneof, so it is base64 on the
//     wire, and input_stream_id is mandatory — without it the host answers
//     "invalid_argument: input_stream_id is required".
//   - StreamTerminalOutput is server-streaming: Connect-framed, and each
//     payload's `output` is base64. A stream stays open, so consumption stops
//     when the caller is done rather than at end-of-body.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/justwasm/pigasus/internal/infra/meshdial"
	"github.com/justwasm/pigasus/internal/infra/remotesession"
	rcmh "github.com/justwasm/pigasus/rcmesh/rcmeshhttp"
)

// MeshTerminalService drives a remote host's terminals over a mesh session.
type MeshTerminalService struct {
	mu        sync.Mutex
	session   *meshdial.Session
	transport *rcmh.Transport
	client    *http.Client
	// target is the host instance being driven, kept for error messages.
	target string
	// borrowed marks a service built over a shared connection: Close stops the
	// local transport but does not close the session its owner still needs.
	borrowed bool
}

var _ TerminalService = (*MeshTerminalService)(nil)

// NewMeshTerminalService connects to target and returns a service over it.
//
// One session is shared by every call: a mesh handshake costs a cloud slot and
// several seconds, and a terminal session outlives any single RPC. Close
// releases it.
func NewMeshTerminalService(ctx context.Context, target string) (*MeshTerminalService, error) {
	session, err := meshdial.Dial(ctx, meshdial.Config{Target: target})
	if err != nil {
		return nil, fmt.Errorf("mesh terminal: %w", err)
	}
	return newMeshTerminalService(session), nil
}

// NewMeshTerminalServiceForName resolves what a user typed — a name, a unique
// name prefix, or an instance id — and connects to it.
//
// This is the constructor the --remote-host path uses, so the resolution lives
// beside the service rather than in the TUI's command handler.
func NewMeshTerminalServiceForName(ctx context.Context, nameOrID string) (*MeshTerminalService, error) {
	id, err := resolveRemoteHost(ctx, nameOrID)
	if err != nil {
		return nil, fmt.Errorf("mesh terminal: %w", err)
	}
	return NewMeshTerminalService(ctx, id)
}

// newMeshTerminalServiceOn builds a terminal service on a connection someone
// else opened.
//
// The host grants one mesh session per (client, target) pair, so a session that
// drives turns *and* terminals shares one handshake. Close here stops the local
// transport but leaves the session alone — its owner closes it.
func newMeshTerminalServiceOn(conn *remotesession.Conn) *MeshTerminalService {
	session, transport := conn.Session()
	return &MeshTerminalService{
		session:   session,
		transport: transport,
		target:    conn.Host(),
		client:    &http.Client{Transport: transport},
		borrowed:  true,
	}
}

func newMeshTerminalService(session *meshdial.Session) *MeshTerminalService {
	transport := rcmh.NewTransport(session, session.ClientID)
	session.SetFrameSink(transport.Deliver)
	return &MeshTerminalService{
		session:   session,
		transport: transport,
		client:    &http.Client{Transport: transport, Timeout: 45 * 60 * 1e9},
		target:    session.TargetID,
	}
}

// Close ends the session, which releases the host's cloud slot.
func (s *MeshTerminalService) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.borrowed {
		// The session belongs to the connection owner; closing it here would
		// break the turn engine sharing the same handshake.
		return nil
	}
	if s.transport != nil {
		_ = s.transport.Close()
	}
	if s.session != nil {
		return s.session.Close()
	}
	return nil
}

// postCtx is post with a context, because a terminal call can be cancelled by
// the UI.
func (s *MeshTerminalService) postCtx(ctx context.Context, method, body string) (string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://host"+rcmh.ServicePath+method, bytes.NewReader([]byte(body)))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", resp.StatusCode, err
	}
	if resp.StatusCode != http.StatusOK {
		return string(raw), resp.StatusCode,
			fmt.Errorf("mesh terminal: %s answered %d: %s", method, resp.StatusCode, truncateForError(string(raw)))
	}
	return string(raw), resp.StatusCode, nil
}

// CreateTerminal opens a terminal on the remote host.
func (s *MeshTerminalService) CreateTerminal(ctx context.Context, cwd string) (TerminalInfo, error) {
	body := `{}`
	if cwd != "" {
		// The field is workspace_uri and wants a URI: the host round-trips a
		// bare path as file:///private/tmp, so it is built here rather than
		// left to the server's guessing.
		if !strings.Contains(cwd, "://") {
			cwd = "file://" + cwd
		}
		encoded, err := json.Marshal(map[string]string{"workspaceUri": cwd})
		if err != nil {
			return TerminalInfo{}, err
		}
		body = string(encoded)
	}
	raw, _, err := s.postCtx(ctx, "CreateTerminal", body)
	if err != nil {
		return TerminalInfo{}, err
	}
	var out struct {
		Terminal struct {
			TerminalID  string `json:"terminalId"`
			PID         int    `json:"pid"`
			Title       string `json:"title"`
			WorkspaceID string `json:"workspaceUri"`
		} `json:"terminal"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return TerminalInfo{}, fmt.Errorf("mesh terminal: create: %w", err)
	}
	return TerminalInfo{
		TerminalID: out.Terminal.TerminalID,
		Title:      out.Terminal.Title,
		Cwd:        out.Terminal.WorkspaceID,
		PID:        out.Terminal.PID,
	}, nil
}

// ListTerminals returns the host's terminals.
func (s *MeshTerminalService) ListTerminals(ctx context.Context) ([]TerminalInfo, error) {
	raw, _, err := s.postCtx(ctx, "ListTerminals", `{}`)
	if err != nil {
		return nil, err
	}
	var out struct {
		Terminals []struct {
			TerminalID  string `json:"terminalId"`
			PID         int    `json:"pid"`
			Title       string `json:"title"`
			WorkspaceID string `json:"workspaceUri"`
		} `json:"terminals"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("mesh terminal: list: %w", err)
	}
	list := make([]TerminalInfo, 0, len(out.Terminals))
	for _, t := range out.Terminals {
		list = append(list, TerminalInfo{TerminalID: t.TerminalID, Title: t.Title, Cwd: t.WorkspaceID, PID: t.PID})
	}
	return list, nil
}

// SendTerminalInput writes bytes to a remote terminal.
//
// input_stream_id and input_offset are part of the wire contract, not optional
// extras: the host acknowledges with the offset it has accepted, which is how a
// caller detects a short write. One id per terminal is enough because this
// service sends sequentially.
func (s *MeshTerminalService) SendTerminalInput(ctx context.Context, id string, data []byte) error {
	body, err := json.Marshal(map[string]any{
		"terminalId":    id,
		"input":         base64.StdEncoding.EncodeToString(data),
		"inputStreamId": id + "-in",
		"inputOffset":   "0",
	})
	if err != nil {
		return err
	}
	raw, _, err := s.postCtx(ctx, "SendTerminalInput", string(body))
	if err != nil {
		return err
	}
	var ack struct {
		AckedOffset string `json:"ackedOffset"`
	}
	if json.Unmarshal([]byte(raw), &ack) == nil && ack.AckedOffset != "" {
		var acked int
		if _, scanErr := fmt.Sscanf(ack.AckedOffset, "%d", &acked); scanErr == nil && acked < len(data) {
			return fmt.Errorf("mesh terminal: short write: host accepted %d of %d bytes", acked, len(data))
		}
	}
	return nil
}

// StreamTerminal opens the output stream for a terminal.
//
// The returned channel closes when the stream ends or ctx is cancelled. Events
// are dispatched as frames arrive, so a caller sees output as it happens —
// which is the whole point of a terminal.
func (s *MeshTerminalService) StreamTerminal(ctx context.Context, id string, offset int64) (<-chan TerminalEvent, error) {
	body := fmt.Sprintf(`{"terminalId":%q}`, id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://host"+rcmh.ServicePath+"StreamTerminalOutput", bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("mesh terminal: stream answered %d: %s", resp.StatusCode, truncateForError(string(raw)))
	}

	out := make(chan TerminalEvent, 64)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		decoder := newTerminalFrameDecoder()
		buf := make([]byte, 8192)
		for {
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				for _, event := range decoder.feed(buf[:n]) {
					select {
					case out <- event:
					case <-ctx.Done():
						return
					}
				}
			}
			if readErr != nil {
				if readErr != io.EOF && ctx.Err() == nil {
					select {
					case out <- TerminalEvent{Output: []byte(fmt.Sprintf("\r\n[mesh stream: %v]\r\n", readErr))}:
					default:
					}
				}
				return
			}
		}
	}()
	return out, nil
}

// CloseTerminal ends a remote terminal.
func (s *MeshTerminalService) CloseTerminal(ctx context.Context, id string) error {
	body, err := json.Marshal(map[string]string{"terminalId": id})
	if err != nil {
		return err
	}
	_, _, err = s.postCtx(ctx, "CloseTerminal", string(body))
	return err
}

// Resize reports that the reference exposes no terminal resize RPC.
//
// Measured: the LanguageServerService descriptor closure has 370 methods and
// none is a resize (ResizeTerminal/KillTerminal are absent). SendTerminalInput
// carries a `resize` oneof member instead, so a caller that needs resizing has
// to send it there; returning a clear error here beats a silent no-op that
// makes the UI believe it resized.
func (s *MeshTerminalService) Resize(ctx context.Context, id string, rows, cols int) error {
	return errors.New("mesh terminal: the host exposes no resize RPC; resize is a oneof member of SendTerminalInput")
}

// terminalFrameDecoder turns StreamTerminalOutput bytes into TerminalEvents.
//
// Two layers: a Connect envelope (flag byte, big-endian length, JSON payload)
// and a payload whose `output` is base64. Frames are buffered because a Read can
// return half a frame or several at once.
type terminalFrameDecoder struct {
	buf bytes.Buffer
}

func newTerminalFrameDecoder() *terminalFrameDecoder { return &terminalFrameDecoder{} }

func (d *terminalFrameDecoder) feed(p []byte) []TerminalEvent {
	d.buf.Write(p)
	var events []TerminalEvent
	for {
		raw := d.buf.Bytes()
		if len(raw) < 5 {
			return events
		}
		n := int(binary.BigEndian.Uint32(raw[1:5]))
		if n < 0 || n > 8<<20 {
			d.buf.Reset() // not a frame boundary we understand
			return events
		}
		if len(raw) < 5+n {
			return events
		}
		payload := append([]byte(nil), raw[5:5+n]...)
		d.buf.Next(5 + n)
		if e, ok := terminalEventFromPayload(payload); ok {
			events = append(events, e)
		}
	}
}

func terminalEventFromPayload(payload []byte) (TerminalEvent, bool) {
	var msg struct {
		Output   string `json:"output"`
		Cwd      string `json:"cwd"`
		Title    string `json:"title"`
		ExitCode *int32 `json:"exitCode"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		return TerminalEvent{}, false
	}
	event := TerminalEvent{Title: msg.Title, Cwd: msg.Cwd, ExitCode: msg.ExitCode}
	if msg.Output != "" {
		if decoded, err := base64.StdEncoding.DecodeString(msg.Output); err == nil {
			event.Output = decoded
		} else {
			event.Output = []byte(msg.Output)
		}
	}
	if len(event.Output) == 0 && event.Title == "" && event.Cwd == "" && event.ExitCode == nil {
		return TerminalEvent{}, false
	}
	return event, true
}

func truncateForError(s string) string {
	const limit = 200
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}
