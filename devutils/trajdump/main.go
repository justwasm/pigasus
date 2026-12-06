// Command trajdump prints a host's raw GetCascadeTrajectory body.
//
// It is the diagnostic for "a step did not appear": the difference between the
// host not publishing a step and this side misreading one is only visible in
// the bytes.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: trajdump <host> <prompt>")
		os.Exit(2)
	}
	host, prompt := os.Args[1], os.Args[2]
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
	sent := conn.SendAsync(ctx, id, prompt)
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-sent:
		case <-time.After(2 * time.Second):
		}
		raw, err := conn.RawTrajectory(ctx, id)
		if err != nil {
			fmt.Fprintln(os.Stderr, "trajectory:", err)
			continue
		}
		fmt.Println(raw)
		select {
		case <-sent:
			return
		case <-time.After(5 * time.Second):
		}
	}
}
