// Command meshanswer answers a parked permission card over a real mesh
// session — the one hop the JSON-RPC probes never covered.
//
//	meshanswer <instance-id> <cascade-id> <trajectory-id> <step-index> allow|deny
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

func main() {
	if len(os.Args) < 6 {
		fmt.Fprintln(os.Stderr, "usage: meshanswer <host> <cascade> <trajectory> <stepIndex> allow|deny")
		os.Exit(2)
	}
	host, cascade, traj := os.Args[1], os.Args[2], os.Args[3]
	idx, err := strconv.Atoi(os.Args[4])
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad step index:", os.Args[4])
		os.Exit(2)
	}
	verdict := os.Args[5]

	ctx := context.Background()
	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: host})
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	defer conn.Close()
	fmt.Println("connected:", conn.Host())

	body := fmt.Sprintf(`{"permission":{"allow":%t}}`, verdict == "allow")
	actx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	if err := conn.AnswerInteractionAt(actx, cascade, traj, idx, "", body); err != nil {
		fmt.Fprintln(os.Stderr, "answer:", err)
		os.Exit(1)
	}
	fmt.Printf("ANSWERED %s at %s:%d\n", verdict, traj, idx)

	// Watch the outcome land.
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)
		tr, err := conn.ReadTrajectory(ctx, cascade)
		if err != nil {
			continue
		}
		var running bool
		for _, s := range tr.Steps {
			if s.Status == 9 || s.Status == 2 {
				running = true
			}
			if s.Output != "" {
				raw, _ := json.Marshal(s.Output)
				fmt.Printf("  step %d tool=%s output=%s\n", s.Index, s.ToolName, string(raw))
			}
			if s.Text != "" && s.IsPlannerResponse() {
				fmt.Printf("  step %d reply=%.160q\n", s.Index, s.Text)
			}
		}
		if !running && !tr.Running {
			fmt.Println("turn settled")
			return
		}
	}
	fmt.Println("timed out waiting for the turn")
}
