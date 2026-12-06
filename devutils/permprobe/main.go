// Command permprobe drives a permission prompt end to end against a real host.
//
// Two ways in, because they exercise different halves:
//
//	permprobe rpc <addr> <secret>    the host's own JSON-RPC, over HTTP
//	permprobe mesh <instance-id>     a mesh session (needs a dialable cloud row)
//
// The RPC mode is the one to use for a permission prompt: it reaches the same
// dispatcher and the same actor as the mesh does, without depending on which
// cloud registry row this machine happens to own. It starts a conversation,
// sends a prompt that makes the model call a shell tool, and prints the step the
// host parks on — the trajectory id and step index the answer must name.
//
//	--answer allow|deny answers the first prompt and reports whether the host
//	moved on.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

func main() {
	mode := ""
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	answerFlag := flag.String("answer", "", "answer the first prompt with allow|deny")
	promptFlag := flag.String("prompt", "Run the shell command `echo PERMPROBE_OK` and report its output.", "the prompt")
	flag.CommandLine.Parse(os.Args[2:])
	if flag.NArg() > 0 && (mode == "rpc" && flag.NArg() < 2 || mode == "mesh" && flag.NArg() < 1) {
		usage()
	}
	switch mode {
	case "rpc":
		runRPC(flag.Arg(0), flag.Arg(1), *promptFlag, *answerFlag)
	case "mesh":
		runMesh(flag.Arg(0), *promptFlag, *answerFlag)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: permprobe rpc <addr> <secret> [--answer allow|deny] [--prompt text]")
	fmt.Fprintln(os.Stderr, "       permprobe mesh <instance-id> [--answer allow|deny] [--prompt text]")
	os.Exit(2)
}

// rpcClient talks the host's own LanguageServerService JSON-RPC.
type rpcClient struct {
	addr   string
	secret string
	http   *http.Client
}

func (c *rpcClient) call(ctx context.Context, method string, params any) (string, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	url := c.addr + "/exa.language_server_pb.LanguageServerService/" + method
	if !strings.HasPrefix(url, "http") {
		url = "http://" + url
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.secret)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("%s answered %d: %s", method, resp.StatusCode, trunc(string(body), 300))
	}
	return string(body), nil
}

func runRPC(addr, secret, prompt, answer string) {
	ctx := context.Background()
	c := &rpcClient{addr: addr, secret: secret, http: &http.Client{Timeout: 30 * time.Second}}

	convID := fmt.Sprintf("%d", time.Now().UnixNano())
	startBody := map[string]any{
		"cascadeId":     convID,
		"source":        "CORTEX_TRAJECTORY_SOURCE_CASCADE_CLIENT",
		"workspaceUris": []string{"file:///Users/gear/GitHub/openagy"},
	}
	out, err := c.call(ctx, "StartCascade", startBody)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start:", err)
		os.Exit(1)
	}
	fmt.Println("cascade:", convID, "answer:", trunc(out, 200))

	sendBody := map[string]any{
		"cascadeId": convID,
		"items":     []map[string]any{{"text": prompt}},
	}
	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		out, err := c.call(ctx, "SendUserCascadeMessage", sendBody)
		if err != nil {
			fmt.Println("send error:", err)
			return
		}
		fmt.Println("send answered:", trunc(out, 200))
	}()

	deadline := time.Now().Add(240 * time.Second)
	answered := false
	var lastPrompt string
	for time.Now().Before(deadline) {
		select {
		case <-sendDone:
		case <-time.After(600 * time.Millisecond):
		}
		out, err := c.call(ctx, "GetCascadeTrajectory", map[string]any{"cascadeId": convID})
		if err != nil {
			continue
		}
		key, body := reportTrajectory(out, answer, &answered)
		if key != "" && key != lastPrompt {
			lastPrompt = key
			if body != "" {
				fmt.Println("ANSWER err =", cansw(c, convID, body))
			}
		}
		select {
		case <-sendDone:
			last, _ := c.call(ctx, "GetCascadeTrajectory", map[string]any{"cascadeId": convID})
			fmt.Println("final:", trunc(last, 2000))
			return
		default:
		}
	}
	fmt.Println("timed out")
}

func cansw(c *rpcClient, convID, body string) string {
	out, err := c.call(context.Background(), "HandleCascadeUserInteraction", map[string]any{
		"cascadeId":   convID,
		"interaction": json.RawMessage(body),
	})
	return fmt.Sprintf("%v %s", err, trunc(out, 200))
}

// reportTrajectory prints what changed and returns the answer body when a
// prompt is waiting.
func reportTrajectory(raw, answer string, answeredFlag *bool) (string, string) {
	var body struct {
		Trajectory struct {
			TrajectoryID string                       `json:"trajectoryId"`
			Steps        []map[string]json.RawMessage `json:"steps"`
		} `json:"trajectory"`
		Status string `json:"status"`
	}
	if json.Unmarshal([]byte(raw), &body) != nil {
		return "", ""
	}
	if len(body.Trajectory.Steps) == 0 {
		return "", ""
	}
	i := len(body.Trajectory.Steps) - 1
	step := body.Trajectory.Steps[i]
	var req map[string]json.RawMessage
	if rawReq, ok := step["requestedInteraction"]; ok {
		_ = json.Unmarshal(rawReq, &req)
	}
	if len(req) == 0 {
		var st map[string]json.RawMessage
		_ = json.Unmarshal(mustJSON(step), &st)
		fmt.Printf("step %d type=%s status=%s\n", i, string(st["type"]), string(st["status"]))
		return "", ""
	}
	fmt.Printf("PROMPT at step %d traj=%s keys=%v\n", i, body.Trajectory.TrajectoryID, keysOf(req))
	key := body.Trajectory.TrajectoryID + ":" + fmt.Sprint(i)
	if answer == "" || *answeredFlag {
		return key, ""
	}
	var perm struct {
		Resource struct {
			Action string `json:"action"`
			Target string `json:"target"`
		} `json:"resource"`
	}
	if rawPerm, ok := req["permission"]; ok {
		_ = json.Unmarshal(rawPerm, &perm)
		fmt.Printf("  permission action=%q target=%q\n", perm.Resource.Action, perm.Resource.Target)
	}
	allow := answer == "allow"
	bodyJSON := fmt.Sprintf(`{"trajectoryId":%q,"stepIndex":%d,"permission":{"allow":%t}}`,
		body.Trajectory.TrajectoryID, i, allow)
	*answeredFlag = true
	return key, bodyJSON
}

func mustJSON(m map[string]json.RawMessage) []byte {
	raw, _ := json.Marshal(m)
	return raw
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func runMesh(host, prompt, answer string) {
	ctx := context.Background()
	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: host})
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	defer conn.Close()
	fmt.Println("connected:", conn.Host())
	id, err := conn.Start(ctx, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "start:", err)
		os.Exit(1)
	}
	fmt.Println("cascade:", id)
	sent := conn.SendAsync(ctx, id, prompt)
	answered := false
	for ev := range conn.WatchTurn(ctx, id, sent) {
		switch ev.Kind {
		case remotesession.TurnEventStep:
			st := ev.Step
			if intr := st.Interaction; intr != nil {
				fmt.Printf("PROMPT kind=%s traj=%q stepIndex=%d action=%q target=%q prompt=%q\n",
					intr.Kind, intr.TrajectoryID, intr.StepIndex, intr.Action, intr.Target, intr.Prompt)
				if answer != "" && !answered {
					answered = true
					body := fmt.Sprintf(`{"permission":{"allow":%t}}`, answer == "allow")
					actx, done := context.WithTimeout(ctx, 20*time.Second)
					err := conn.AnswerInteractionAt(actx, id, intr.TrajectoryID, intr.StepIndex, intr.ID, body)
					done()
					fmt.Println("ANSWER err =", err)
				}
				continue
			}
			fmt.Printf("step %d type=%d/%s status=%d tool=%q text=%q out=%q\n",
				st.Index, st.Type, st.TypeName, st.Status, st.ToolName, trunc(st.Text, 80), trunc(st.Output, 80))
		case remotesession.TurnEventDone:
			if ev.Err != nil {
				fmt.Println("turn failed:", ev.Err)
			} else {
				fmt.Println("turn done")
			}
		}
	}
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
