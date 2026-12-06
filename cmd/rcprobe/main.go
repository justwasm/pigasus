// Command rcprobe answers one question with a measurement: can a mesh session
// drive a *conversation* on a remote host, not just a terminal?
//
// The answer decides what "remote-control connect" can be. If StartCascade /
// SendUserCascadeMessage work over the mesh, a TUI can host the whole session
// remotely and render it locally — which is what the web dashboard does. If
// they do not, the session has to run here and only peripherals go remote.
//
// Every call goes through the same TerminalService plumbing the TUI uses
// (meshdial + rcmeshhttp), so a pass is about the remote path, not about a
// bespoke harness.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/justwasm/pigasus/internal/infra/meshdial"
	rcmh "github.com/justwasm/pigasus/rcmesh/rcmeshhttp"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: rcprobe <name-or-id> [prompt]")
		os.Exit(2)
	}
	// os.Args[2], when present, is an explicit client instance id: a
	// (client, target) pair that just minted a session answers
	// FAILED_PRECONDITION until that session ends.
	clientOverride := ""
	prompt := "say OK and nothing else"
	if len(os.Args) > 2 {
		clientOverride = os.Args[2]
	}
	if len(os.Args) > 3 {
		prompt = strings.Join(os.Args[3:], " ")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	session, err := meshdial.Dial(ctx, meshdial.Config{
		Target: os.Args[1],
		Client: clientOverride,
		Logf:   func(f string, a ...any) { fmt.Fprintf(os.Stderr, "  "+f+"\n", a...) },
	})
	if err != nil {
		fail("dial", err)
	}
	defer session.Close()
	fmt.Printf("connected to %s as client %s\n", session.TargetID, session.ClientID)

	tr := rcmh.NewTransport(session, session.ClientID)
	tr.Timeout = 165 * time.Second
	session.SetFrameSink(tr.Deliver)
	hc := &http.Client{Transport: tr, Timeout: 165 * time.Second}

	call := func(method, body string) (string, int) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"http://host"+rcmh.ServicePath+method, bytes.NewReader([]byte(body)))
		if err != nil {
			fail("request", err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			fail(method, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return string(raw), resp.StatusCode
	}

	// 1. Start a cascade — a conversation, on the remote host.
	// cascadeId is the client's own identifier for the conversation: the host
	// answers "invalid_argument: cascadeId is required" without it, measured.
	cascadeID := uuid.NewString()
	startBody, _ := json.Marshal(map[string]any{
		"cascadeId": cascadeID,
		// The enum is CortexTrajectorySource/Type, NOT "CASCADE_TYPE_…".
		// Measured: an unrecognized enum name is dropped silently by protojson,
		// so a bad value looks like a successful call that never runs a turn.
		"source":         "CORTEX_TRAJECTORY_SOURCE_CLI",
		"trajectoryType": "CORTEX_TRAJECTORY_TYPE_CASCADE",
		"workspaceUris":  []string{"file:///tmp"},
	})
	out, code := call("StartCascade", string(startBody))
	fmt.Printf("StartCascade %d: %s\n", code, truncate(out, 400))
	var started struct {
		CascadeID string `json:"cascadeId"`
	}
	_ = json.Unmarshal([]byte(out), &started)
	if started.CascadeID == "" {
		started.CascadeID = cascadeID
	}
	fmt.Println("cascade:", started.CascadeID)

	// 2. Send a user message into it.
	msgBody, _ := json.Marshal(map[string]any{
		"cascadeId": started.CascadeID,
		"items": []map[string]any{
			{"text": prompt},
		},
		"clientType": "CLIENT_TYPE_CLI",
		// blocking=false returns as soon as the host accepts the message, so
		// the turn runs remotely while this client polls the trajectory. The
		// default (true) blocks until the turn finishes — measured: the call
		// arrived at the host and never answered within the probe's window.
		// Non-blocking: the host admits the message and runs the turn in the
		// background, so this call returns at once. Blocking (the default)
		// keeps the request open for the whole turn, which outlives any
		// sensible RPC deadline — measured: 165s was not enough.
		"blocking": false,
	})
	out, code = call("SendUserCascadeMessage", string(msgBody))
	fmt.Printf("SendUserCascadeMessage %d: %s\n", code, truncate(out, 400))

	// 3. Read the trajectory back: if a turn ran remotely, its steps are here.
	var lastLen int
	for i := 0; i < 30; i++ {
		time.Sleep(6 * time.Second)
		out, code = call("GetCascadeTrajectory",
			fmt.Sprintf(`{"cascadeId":%q}`, started.CascadeID))
		if code != 200 {
			fmt.Printf("GetCascadeTrajectory %d: %s\n", code, truncate(out, 200))
			continue
		}
		if len(out) != lastLen {
			fmt.Printf("trajectory %d bytes:\n%s\n", len(out), truncate(out, 900))
			lastLen = len(out)
		}
		// CORTEX_STEP_TYPE_PLANNER_RESPONSE is 15 and CORTEX_STEP_TYPE_FINISH is
		// 2: either means the model produced output. Matching on the prompt's
		// own text would pass on the userInput step and prove nothing.
		if strings.Contains(out, `"type":15`) || strings.Contains(out, `"type":2`) {
			fmt.Println("RESULT: the remote host produced a turn over the mesh")
			return
		}
	}
	fmt.Println("RESULT: cascade started but no turn content observed")
	fmt.Println("  (StartCascade and SendUserCascadeMessage answered above; the")
	fmt.Println("   trajectory is the evidence of whether a turn actually ran)")
}

func fail(what string, err error) {
	fmt.Fprintf(os.Stderr, "%s: %v\n", what, err)
	os.Exit(1)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
