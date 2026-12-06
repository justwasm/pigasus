// Command modelprobe checks that a chosen model reaches the host's turn.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/justwasm/pigasus/internal/infra/remotesession"
)

func main() {
	host, model, prompt := os.Args[1], os.Args[2], os.Args[3]
	ctx := context.Background()
	conn, err := remotesession.Connect(ctx, remotesession.Config{Host: host})
	if err != nil {
		fmt.Println("connect:", err)
		return
	}
	defer conn.Close()
	id, err := conn.Start(ctx, "")
	if err != nil {
		fmt.Println("start:", err)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	sent := conn.SendAsyncWithModel(cctx, id, prompt, model)
	events := conn.WatchTurn(cctx, id, sent)
	var reply string
	for ev := range events {
		if ev.Kind == remotesession.TurnEventStep && ev.Step.IsPlannerResponse() {
			reply = ev.Step.Text
		}
		if ev.Kind == remotesession.TurnEventDone {
			if ev.Err != nil {
				fmt.Println("turn error:", ev.Err)
			}
			break
		}
	}
	fmt.Printf("MODEL=%s\nREPLY=%s\n", model, reply)
}
