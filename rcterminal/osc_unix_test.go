//go:build !windows

package rcterminal

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// TestOSC7501PTYChild models a client that reports status only after detection.
func TestOSC7501PTYChild(t *testing.T) {
	terminator := os.Getenv("RCTERMINAL_OSC7501_CHILD")
	if terminator == "" {
		return
	}
	if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	query := "\x1b]7501;?" + terminator
	if _, err := io.WriteString(os.Stdout, query); err != nil {
		os.Exit(2)
	}
	reply := make([]byte, len("\x1b]7501;?\x1b\\"))
	if _, err := io.ReadFull(os.Stdin, reply); err != nil || string(reply) != "\x1b]7501;?\x1b\\" {
		fmt.Fprintf(os.Stderr, "unexpected support reply %q: %v", reply, err)
		os.Exit(3)
	}
	fmt.Fprint(os.Stdout, "\x1b]7501;state=done:app=handshake-test\x07HANDSHAKE_OK")
	os.Exit(0)
}

// TestRealPTYOSC7501Handshake checks exact reply bytes and a subsequent status frame.
func TestRealPTYOSC7501Handshake(t *testing.T) {
	for name, terminator := range map[string]string{"BEL": "\x07", "ST": "\x1b\\"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOSC7501PTYChild$")
			cmd.Env = append(os.Environ(), "RCTERMINAL_OSC7501_CHILD="+terminator)
			device, err := pty.Start(cmd)
			if err != nil {
				t.Fatal(err)
			}
			s := newSession("osc7501-test", cmd.Process.Pid, "helper")
			s.ptmx = &unixPTY{file: device}
			s.cmd = cmd.Process
			s.waitExit = func() int {
				if err := cmd.Wait(); err != nil {
					return 1
				}
				return 0
			}
			defer s.close(true)
			frames := make(chan Frame, subscriberQueue)
			streamDone := make(chan error, 1)
			go func() {
				streamDone <- s.streamContext(ctx, func(f Frame) error {
					frames <- f
					return nil
				})
			}()
			select {
			case <-frames: // Subscribe before the child output is read.
			case <-ctx.Done():
				t.Fatal("stream did not subscribe")
			}
			s.start()
			var output strings.Builder
			sawStatus := false
			for {
				select {
				case f := <-frames:
					switch f.Kind {
					case FrameOutput:
						output.Write(f.Output)
					case FrameProgramStatus:
						sawStatus = f.ProgramStatus != nil && f.ProgramStatus.State == "done" && f.ProgramStatus.App == "handshake-test"
					case FrameExitCode:
						if f.ExitCode != 0 || !sawStatus || !strings.Contains(output.String(), "HANDSHAKE_OK") {
							t.Fatalf("exit=%d status=%v output=%q", f.ExitCode, sawStatus, output.String())
						}
						if err := <-streamDone; err != nil {
							t.Fatal(err)
						}
						return
					}
				case <-ctx.Done():
					t.Fatalf("handshake timed out: status=%v output=%q", sawStatus, output.String())
				}
			}
		})
	}
}
