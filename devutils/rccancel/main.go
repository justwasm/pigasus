// Command rccancel starts a long turn on a host, cancels it, and reports what
// the host did — the end-to-end check that Esc stops the work rather than only
// the UI.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: rccancel <host>")
		os.Exit(2)
	}
	host := os.Args[1]
	ctx := context.Background()
	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: host})
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	defer conn.Close()

	id, err := conn.Start(ctx, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "start:", err)
		os.Exit(1)
	}
	fmt.Println("cascade:", id)

	// A turn that takes long enough to cancel: the model has to reach the
	// point of describing a long job.
	sent := conn.SendAsync(ctx, id, "run this shell command and report its output: sleep 60; echo DONE_SLEEPING")
	events := conn.WatchTurn(ctx, id, sent)

	deadline := time.After(40 * time.Second)
	started := false
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				fmt.Println("events closed (turn ended on its own)")
				return
			}
			if ev.Kind == remotesession.TurnEventStep {
				fmt.Printf("step %d type=%d/%q tool=%t text=%q\n", ev.Step.Index, ev.Step.Type, ev.Step.TypeName, ev.Step.IsTool(), truncate(ev.Step.Text, 60))
				started = true
			}
			if ev.Kind == remotesession.TurnEventDone {
				fmt.Println("turn done on its own")
				return
			}
		case <-time.After(3 * time.Second):
			if started {
				fmt.Println("cancelling...")
				cctx, done := context.WithTimeout(ctx, 15*time.Second)
				err := conn.Cancel(cctx, id)
				done()
				fmt.Println("cancel error:", err)
				// Watch a moment longer to see whether the host stops.
				for i := 0; i < 10; i++ {
					select {
					case ev, ok := <-events:
						if !ok {
							fmt.Println("events closed after cancel")
							return
						}
						if ev.Kind == remotesession.TurnEventDone {
							fmt.Println("turn done after cancel, err =", ev.Err)
							return
						}
					case <-time.After(2 * time.Second):
					}
				}
				fmt.Println("=== not stopped after 20s ===")
				return
			}
		case <-deadline:
			fmt.Println("no step within 40s")
			return
		}
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
