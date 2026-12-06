// Command rchostcheck proves the --remote-host path end to end.
//
// It runs the same two steps the TUI runs when a user types /terminal in a
// --remote-host session: resolve the name the user typed (via the same
// resolveRemoteHost), then drive a terminal through the same TerminalService
// the TUI calls. If this passes, "pigasus --remote-host <name> then /terminal"
// works; if it does not, no amount of unit tests would have caught it.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/tui"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: rchostcheck <name-or-id>")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	// Step 1: what the TUI does with the flag value.
	host := os.Args[1]
	svc, err := tui.NewMeshTerminalServiceForName(ctx, host)
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	defer svc.Close()
	fmt.Printf("resolved %q and connected\n", host)

	// Step 2: the terminal the user asked for.
	info, err := svc.CreateTerminal(ctx, "/tmp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create:", err)
		os.Exit(1)
	}
	fmt.Printf("terminal on the remote host: id=%s pid=%d\n", info.TerminalID, info.PID)

	events, err := svc.StreamTerminal(ctx, info.TerminalID, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "stream:", err)
		os.Exit(1)
	}
	if err := svc.SendTerminalInput(ctx, info.TerminalID, []byte("echo REMOTE_HOST_OK\n")); err != nil {
		fmt.Fprintln(os.Stderr, "input:", err)
		os.Exit(1)
	}

	deadline := time.After(40 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				fmt.Fprintln(os.Stderr, "stream closed before the marker")
				os.Exit(1)
			}
			if strings.Contains(string(ev.Output), "REMOTE_HOST_OK") {
				fmt.Println("RESULT: --remote-host resolves and /terminal runs remotely")
				_ = svc.CloseTerminal(ctx, info.TerminalID)
				return
			}
		case <-deadline:
			fmt.Fprintln(os.Stderr, "timed out waiting for the marker")
			os.Exit(1)
		}
	}
}
