// Command meshterm drives a remote terminal through the TUI's own
// TerminalService implementation.
//
// cmd/termcycle proves the wire works; this proves the *service the TUI will
// call* works, which is a different claim — it exercises the adapter's shape
// conversion (TerminalInfo, TerminalEvent), its resize refusal, and its
// lifetime. Running the adapter itself rather than the raw RPCs is what keeps
// "wired" from meaning "looks wired".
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
		fmt.Fprintln(os.Stderr, "usage: meshterm <target-instance-id>")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	svc, err := tui.NewMeshTerminalService(ctx, os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	defer svc.Close()
	fmt.Println("connected")

	info, err := svc.CreateTerminal(ctx, "/tmp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create:", err)
		os.Exit(1)
	}
	fmt.Printf("CreateTerminal: id=%s pid=%d title=%q cwd=%q\n",
		info.TerminalID, info.PID, info.Title, info.Cwd)

	list, err := svc.ListTerminals(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "list:", err)
		os.Exit(1)
	}
	fmt.Printf("ListTerminals: %d terminal(s)\n", len(list))

	// Subscribe before writing so the output cannot land before the reader.
	events, err := svc.StreamTerminal(ctx, info.TerminalID, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "stream:", err)
		os.Exit(1)
	}

	if err := svc.SendTerminalInput(ctx, info.TerminalID, []byte("echo MESH_SERVICE_OK\n")); err != nil {
		fmt.Fprintln(os.Stderr, "input:", err)
		os.Exit(1)
	}
	fmt.Println("SendTerminalInput: acknowledged")

	// Resize must fail loudly rather than pretend.
	if err := svc.Resize(ctx, info.TerminalID, 40, 120); err == nil {
		fmt.Fprintln(os.Stderr, "Resize: expected a refusal, got nil")
		os.Exit(1)
	} else {
		fmt.Printf("Resize: refused as expected (%v)\n", err)
	}

	sawMarker := false
	deadline := time.After(40 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				fmt.Println("stream closed")
				goto done
			}
			if len(ev.Output) > 0 {
				text := string(ev.Output)
				if strings.Contains(text, "MESH_SERVICE_OK") {
					sawMarker = true
				}
				fmt.Printf("  event: %q\n", strings.ReplaceAll(strings.TrimSpace(text), "\r", "\\r"))
			}
			if ev.Cwd != "" {
				fmt.Printf("  cwd: %q\n", ev.Cwd)
			}
			if sawMarker {
				goto done
			}
		case <-deadline:
			fmt.Println("deadline reached")
			goto done
		}
	}
done:
	if !sawMarker {
		fmt.Fprintln(os.Stderr, "FAIL: marker never appeared through the service")
		os.Exit(1)
	}
	if err := svc.CloseTerminal(ctx, info.TerminalID); err != nil {
		fmt.Fprintf(os.Stderr, "close terminal: %v\n", err)
	}
	fmt.Println("RESULT: TerminalService works over the mesh")
}
