// Package remotesession drives a *conversation* on a remote pigasus/agy host
// over an authenticated WebRTC mesh session.
//
// This is the client half of what the web dashboard does: the conversation runs
// on the remote machine, and this side starts it, sends into it, and reads the
// trajectory back. Nothing about the turn runs locally — that is the point.
//
//	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: "my-host"})
//	defer conn.Close()
//	cascadeID, err := conn.Start(ctx, "/path/to/workspace")
//	err = conn.Send(ctx, cascadeID, "hello")
//	reply, err := conn.Reply(ctx, cascadeID)   // the assistant's text
//
// # Evidence
//
// 【一手】 measured over the mesh against a live host:
//
//	StartCascade          [cascadeId, source, trajectoryType, workspaceUris]
//	  → cascadeId, conversationId, model
//	SendUserCascadeMessage{cascadeId, items:[{text}], clientType}
//	  → {} and the turn runs on the host (blocking until it finishes)
//	GetCascadeTrajectory  {cascadeId}
//	  → trajectory.steps[]; the answer is the step whose type is
//	    CORTEX_STEP_TYPE_PLANNER_RESPONSE (15), in plannerResponse.response
//
// Three details cost real time to find, so they are recorded here:
//
//   - cascadeId must be sent by the *client*; the host answers
//     "invalid_argument: cascadeId is required" without it.
//   - The enum values are CortexTrajectorySource/Type, spelled
//     CORTEX_TRAJECTORY_*; a name the enum does not carry is dropped silently
//     by protojson, so a wrong value looks like a successful call.
//   - SendUserCascadeMessage blocks for the whole turn. A real model turn
//     outlives any sensible per-RPC deadline, so callers must treat it as a
//     long call rather than a quick ack.
package remotesession

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/justwasm/pigasus/internal/infra/meshdial"
	rcmh "github.com/justwasm/pigasus/rcmesh/rcmeshhttp"
)

// Step types from CortexStepType that a caller cares about.
// The step types this package reads live in trajectory.go, together with the
// rest of the trajectory parser: one place decides how a step is spelled.

// Config is what Connect needs.
type Config struct {
	// Host is an instance name, name prefix, or id — what
	// `remote-control list` prints.
	Host string
	// Client is this process's instance id. Empty picks one.
	Client string
	// Timeout bounds the handshake only. The session outlives it: it is closed
	// by Close, which is also what releases the host's cloud slot.
	Timeout time.Duration
	// Logf, when set, receives one line per step.
	Logf func(format string, args ...any)
}

// Conn is a conversation channel to one remote host.
type Conn struct {
	session   *meshdial.Session
	transport *rcmh.Transport
	client    *http.Client
	host      string
	// pollInterval is how often WatchTurn re-reads the trajectory. Zero means
	// DefaultPollInterval; a test sets it low.
	pollInterval time.Duration
	// pollLogf receives the watcher's diagnostics. Nil discards them.
	pollLogf func(format string, args ...any)
}

// Connect resolves the host and authenticates a mesh session.
func Connect(ctx context.Context, cfg Config) (*Conn, error) {
	// The handshake is bounded by meshdial.Config.Timeout, not by a context of our
	// own, and this context is passed through untouched.
	//
	// A timeout context here is the wrong tool: rcmesh.Dial derives the peer's
	// lifetime from the context it is given, so anything that cancels that context
	// when Connect returns kills the channel it just built. Measured twice — with
	// defer-cancel, and again with context.WithoutCancel, which drops the deadline
	// but still cancels on return: StartCascade reached the host, the host answered
	// within the same millisecond, and the reply never arrived on the client.
	//
	// meshdial already bounds the handshake internally (its default is 90s, chosen
	// because the cloud's own 15s is too short for a TURN-relayed path), so no
	// deadline is needed here at all.
	session, err := meshdial.Dial(ctx, meshdial.Config{
		Target:  cfg.Host,
		Client:  cfg.Client,
		Timeout: cfg.Timeout,
		Logf:    cfg.Logf,
	})
	if err != nil {
		return nil, err
	}
	transport := rcmh.NewTransport(session, session.ClientID)
	session.SetFrameSink(transport.Deliver)
	// StartCascade is slow on a real host — it builds the conversation, loads
	// skills and resolves the model — and routinely exceeds the transport's
	// 60s default. Measured: the host answered StartCascade while the client
	// had already given up, which reads as a dropped reply. The transport's
	// timeout here is a ceiling on a single frame wait, not on the turn, so it
	// is set high and the caller's context remains the real bound.
	transport.Timeout = 10 * time.Minute
	conn := &Conn{
		session:   session,
		transport: transport,
		client:    &http.Client{Transport: transport},
		host:      session.TargetID,
	}
	// The watcher's diagnostics ride the caller's own logger when it gave one.
	// "The tool row never appeared" has two very different causes — the host
	// published no such step, or this side failed to map it — and without a
	// line per step they are indistinguishable.
	if cfg.Logf != nil {
		conn.pollLogf = cfg.Logf
	}
	return conn, nil
}

// Host reports the instance id being driven.
func (c *Conn) Host() string { return c.host }

// Session exposes the underlying mesh session so another feature can share this
// connection instead of dialing its own.
//
// This matters because the cloud grants one mesh session per (client, target)
// pair: a second dial to the same host while this one is open answers
// "Precondition check failed". A session that drives turns *and* terminals has
// to share the handshake, so the accessor exists rather than each feature
// holding its own.
func (c *Conn) Session() (*meshdial.Session, *rcmh.Transport) {
	return c.session, c.transport
}

// Close releases the session, which frees the host's cloud slot.
func (c *Conn) Close() error {
	if c.transport != nil {
		_ = c.transport.Close()
	}
	if c.session != nil {
		return c.session.Close()
	}
	return nil
}

// Start opens a conversation on the remote host and returns its cascade id.
//
// workspace is a directory URI or path; empty means the host's own workspace.
func (c *Conn) Start(ctx context.Context, workspace string) (string, error) {
	// The client mints the id: the host answers "cascadeId is required"
	// otherwise.
	cascadeID := uuid.NewString()
	body := map[string]any{
		"cascadeId": cascadeID,
		// CORTEX_TRAJECTORY_SOURCE_CLI / CORTEX_TRAJECTORY_TYPE_CASCADE. The
		// enum names are CORTEX_TRAJECTORY_*, not CASCADE_TYPE_*; a name the
		// enum does not carry is dropped silently by protojson.
		"source":         "CORTEX_TRAJECTORY_SOURCE_CLI",
		"trajectoryType": "CORTEX_TRAJECTORY_TYPE_CASCADE",
	}
	if workspace != "" {
		uri := workspace
		if !strings.Contains(uri, "://") {
			uri = "file://" + uri
		}
		body["workspaceUris"] = []string{uri}
	}
	raw, err := c.post(ctx, "StartCascade", body)
	if err != nil {
		return "", err
	}
	var out struct {
		CascadeID      string `json:"cascadeId"`
		ConversationID string `json:"conversationId"`
		Model          string `json:"model"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return "", fmt.Errorf("remotesession: start: %w", err)
	}
	if out.CascadeID == "" {
		out.CascadeID = cascadeID
	}
	return out.CascadeID, nil
}

// Send puts one user message into the conversation and waits for the turn.
//
// It blocks until the remote turn finishes: the host's handler runs the turn
// synchronously. Bound it with ctx, not with a short HTTP timeout.
func (c *Conn) Send(ctx context.Context, cascadeID, text string) error {
	return c.SendWithModel(ctx, cascadeID, text, "")
}

// SendWithModel puts one message into the conversation on a chosen model.
//
// The model rides `cascadeConfig.plannerConfig.modelName`, which the host reads
// on every message (not only the first): that is what makes `/model` mean
// something on a running conversation rather than silently doing nothing.
func (c *Conn) SendWithModel(ctx context.Context, cascadeID, text, model string) error {
	return c.SendTurn(ctx, SendTurnRequest{CascadeID: cascadeID, Text: text, Model: model})
}

// SendTurnRequest is one message plus the context the client wants the host to
// have.
type SendTurnRequest struct {
	CascadeID string
	Text      string
	Model     string
	// History is the conversation as this client knows it, oldest first. The
	// host has its own copy in the conversation store, but that copy is only
	// as good as the store's reach: a conversation started elsewhere, or one
	// whose file the host cannot see, would otherwise run without its earlier
	// turns. The client's copy wins when it is sent.
	History []HistoryTurn
}

// HistoryTurn is one earlier message, in the terms the host's prompt builder
// reads.
type HistoryTurn struct {
	Role string
	Text string
}

// SendTurn sends one message with the conversation context the client holds.
func (c *Conn) SendTurn(ctx context.Context, req SendTurnRequest) error {
	body := map[string]any{
		"cascadeId":  req.CascadeID,
		"items":      []map[string]any{{"text": req.Text}},
		"clientType": "CLIENT_TYPE_CLI",
	}
	cfg := map[string]any{}
	if m := strings.TrimSpace(req.Model); m != "" {
		cfg["plannerConfig"] = map[string]any{"modelName": m}
	}
	if len(req.History) > 0 {
		// The host's own field for the replayed conversation. Naming it here
		// rather than letting the host re-derive it is what makes a remote
		// turn see the same context a local one would.
		turns := make([]map[string]any, 0, len(req.History))
		for _, h := range req.History {
			turns = append(turns, map[string]any{"role": h.Role, "text": h.Text})
		}
		cfg["historyTurns"] = turns
	}
	if len(cfg) > 0 {
		body["cascadeConfig"] = cfg
	}
	_, err := c.post(ctx, "SendUserCascadeMessage", body)
	return err
}

// SendAsync puts one user message into the conversation without waiting for the
// turn, and returns a channel that receives the send's own result.
//
// The host's handler runs the turn synchronously, so a caller that wants to
// watch the turn has to watch it from another goroutine: this is that
// goroutine. The channel is buffered and receives exactly one value, so a
// caller that stops caring does not leak it.
//
// The send's context is the caller's. Cancelling it aborts the request, which
// is *not* the same as cancelling the remote turn — see Conn.Cancel.
func (c *Conn) SendAsync(ctx context.Context, cascadeID, text string) <-chan error {
	return c.SendAsyncWithModel(ctx, cascadeID, text, "")
}

// SendAsyncWithModel is SendWithModel without waiting for the turn.
func (c *Conn) SendAsyncWithModel(ctx context.Context, cascadeID, text, model string) <-chan error {
	return c.SendAsyncWithHistory(ctx, SendTurnRequest{CascadeID: cascadeID, Text: text, Model: model})
}

// SendAsyncWithHistory is SendTurn without waiting for the turn.
func (c *Conn) SendAsyncWithHistory(ctx context.Context, req SendTurnRequest) <-chan error {
	done := make(chan error, 1)
	go func() {
		done <- c.SendTurn(ctx, req)
	}()
	return done
}

// Cancel asks the host to stop the conversation's running turn.
//
// The mesh transport has no server-streaming cancel, so the request is the
// ordinary unary CancelCascade the host dispatches. A host that does not
// implement it answers an error, and the caller keeps whatever it had: the
// local turn is already stopped either way, and reporting "the host refused"
// is more useful than pretending the remote turn stopped.
func (c *Conn) Cancel(ctx context.Context, cascadeID string) error {
	_, err := c.post(ctx, "CancelCascade", map[string]any{"cascadeId": cascadeID})
	return err
}

// Reply reads the conversation's trajectory and returns the assistant's text.
//
// The answer is the planner-response step; a turn that produced only tool calls
// returns "". Both are normal.
func (c *Conn) Reply(ctx context.Context, cascadeID string) (string, error) {
	raw, err := c.post(ctx, "GetCascadeTrajectory", map[string]any{"cascadeId": cascadeID})
	if err != nil {
		return "", err
	}
	return ParseReply([]byte(raw))
}

// ParseReply extracts the assistant text from a GetCascadeTrajectory response.
//
// It is exported so a caller holding a raw response — a cached one, a test
// fixture — can reuse the same rule.
func ParseReply(raw []byte) (string, error) {
	// `type` is an enum, and protojson renders an enum as its *name*
	// ("CORTEX_STEP_TYPE_PLANNER_RESPONSE"), not its number. Decoding into an
	// int therefore fails on a real host — measured against antigravity-desktop:
	// "cannot unmarshal string into Go struct field .trajectory.steps.0.type of
	// type int". Both spellings are accepted here because the mesh bridge and a
	// direct gRPC call disagree on which they send.
	var out struct {
		Trajectory struct {
			Steps []struct {
				Type            json.RawMessage `json:"type"`
				PlannerResponse *struct {
					Response string `json:"response"`
				} `json:"plannerResponse"`
			} `json:"steps"`
		} `json:"trajectory"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("remotesession: trajectory: %w (body %s)", err, truncate(string(raw), 300))
	}
	// The last planner response wins: a turn can be several steps, and a
	// follow-up message appends more.
	var reply string
	for _, step := range out.Trajectory.Steps {
		if isPlannerResponseStep(step.Type) && step.PlannerResponse != nil {
			if text := strings.TrimSpace(step.PlannerResponse.Response); text != "" {
				reply = text
			}
		}
	}
	if reply == "" && len(out.Trajectory.Steps) > 0 {
		// A trajectory we cannot read the answer out of is a bug in this parser,
		// not an empty turn. Carrying the body makes the next report actionable
		// instead of "no text".
		return "", fmt.Errorf("remotesession: no planner response in %d step(s) (body %s)",
			len(out.Trajectory.Steps), truncate(string(raw), 600))
	}
	return reply, nil
}

// isPlannerResponseStep reads a step type in either encoding.
//
// protojson writes an enum as its name; the mesh bridge forwards whatever the
// host produced, so both a name and a number reach this parser.
func isPlannerResponseStep(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return name == "CORTEX_STEP_TYPE_PLANNER_RESPONSE"
	}
	var number int
	if json.Unmarshal(raw, &number) == nil {
		return number == stepTypePlannerResponse
	}
	return false
}

// post sends one LanguageServerService call over the session.
func (c *Conn) post(ctx context.Context, method string, body any) (string, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://host"+rcmh.ServicePath+method, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("remotesession: %s answered %d: %s", method, resp.StatusCode, truncate(string(raw), 200))
	}
	return string(raw), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// RawTrajectory returns the host's GetCascadeTrajectory body verbatim.
//
// It exists for diagnostics: when a step this package expects does not appear,
// the only way to tell "the host did not publish it" from "this side misread
// it" is to look at what the host actually sent.
func (c *Conn) RawTrajectory(ctx context.Context, cascadeID string) (string, error) {
	return c.post(ctx, "GetCascadeTrajectory", map[string]any{"cascadeId": cascadeID})
}
