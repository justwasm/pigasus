// Command rcdial drives a remote pigasus/agy host end to end over the WebRTC
// mesh, then issues one LanguageServerService RPC through it.
//
// It exists to prove two things with real calls rather than reasoning:
//
//	meshdial.Dial   one call from "a host instance id" to an authenticated
//	                session: discovery, slot selection, session mint, ICE,
//	                channel-bound P-256 auth, and slot release on close
//	rcmeshhttp      ordinary HTTP over that session, so a caller writes
//	                client.Post(base+ServicePath+method) and never sees the
//	                ConnectInstanceRequestV2 envelope
//
// Credentials come from the CLI's own store — the same OAuth token the host's
// tunnel presents — so nothing has to be pasted in.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/infra/meshdial"
	"github.com/justwasm/pigasus/internal/infra/remotesession"
	rcmeshhttp "github.com/justwasm/pigasus/rcmesh/rcmeshhttp"
)

func main() {
	var (
		target = flag.String("target", "", "target instance id (default: first CONNECTED)")
		client = flag.String("client", "", "client instance id (default: first DISCONNECTED)")
		rpc    = flag.String("rpc", rcmeshhttp.ServicePath+"GetStatus", "RPC to call over the channel")
		body   = flag.String("body", "{}", "request body")
		wait   = flag.Duration("timeout", 120*time.Second, "overall ceiling")
		debug  = flag.Bool("debug", false, "print one line per handshake step")
		list   = flag.Bool("list", false, "list this account's instances and exit")
		say    = flag.String("say", "", "run one conversation turn with this prompt instead of one RPC (StartCascade → Send → Reply)")
		work   = flag.String("workspace", "", "workspace for -say (default: the host's cwd)")
		model  = flag.String("model", "", "model for -say (default: the host's own default, which may not resolve)")
	)
	flag.Parse()

	// -list exists because "no CONNECTED instance to drive" is the failure this
	// tool hits most often, and it says nothing about why: the target may have
	// gone offline, or every instance may be DISCONNECTED because a host is not
	// running. Listing first turns that into an observation instead of a guess.
	// It needs only the OAuth token, no session and no cloud slot.
	if *list {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		instances, err := meshdial.ListInstances(ctx)
		if err != nil {
			fail(err)
		}
		if len(instances) == 0 {
			fmt.Println("no instances")
			return
		}
		for _, inst := range instances {
			fmt.Printf("%-8s %-40s %-28s %s\n", meshdial.StatusName(inst.Status), inst.ID, inst.Name, inst.Version)
		}
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), *wait)
	defer cancel()

	var logf func(string, ...any)
	if *debug {
		logf = func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "  "+format+"\n", args...)
		}
	}

	start := time.Now()

	// -say exercises the path `/remote-control connect` uses in the TUI: the
	// same remotesession.Connect (and therefore the same meshdial.Dial and the
	// same rcmesh session), then StartCascade → Send → Reply. One RPC proves
	// the channel; only a turn proves the conversation half, and the two fail
	// for different reasons.
	if *say != "" {
		conn, err := remotesession.Connect(ctx, remotesession.Config{
			Host:    firstNonEmpty(*target, *client),
			Timeout: *wait,
			Logf:    logf,
		})
		if err != nil {
			fail(err)
		}
		defer conn.Close()
		fmt.Printf("AUTHENTICATED in %s\n", time.Since(start).Truncate(time.Millisecond))

		cascadeID, err := conn.Start(ctx, *work)
		if err != nil {
			fail(fmt.Errorf("StartCascade: %w", err))
		}
		fmt.Printf("CASCADE %s\n", cascadeID)

		if err := conn.SendWithModel(ctx, cascadeID, *say, *model); err != nil {
			fail(fmt.Errorf("Send: %w", err))
		}
		reply, err := conn.Reply(ctx, cascadeID)
		if err != nil {
			fail(fmt.Errorf("Reply: %w", err))
		}
		fmt.Printf("TURN COMPLETE in %s\n", time.Since(start).Truncate(time.Millisecond))
		fmt.Printf("REPLY %q\n", reply)
		return
	}

	session, err := meshdial.Dial(ctx, meshdial.Config{
		Target: *target,
		Client: *client,
		Logf:   logf,
	})
	if err != nil {
		fail(err)
	}
	defer session.Close()
	fmt.Printf("AUTHENTICATED in %s (client %s)\n",
		time.Since(start).Truncate(time.Millisecond), session.ClientID)

	// The session is authenticated; everything below is ordinary HTTP. The
	// frame plumbing lives in rcmeshhttp, so this code is identical to what it
	// would be against a local language server.
	transport := rcmeshhttp.NewTransport(session, session.ClientID)
	session.SetFrameSink(transport.Deliver)
	httpClient := &http.Client{Transport: transport, Timeout: 45 * time.Second}

	path := *rpc
	if !strings.HasPrefix(path, rcmeshhttp.ServicePath) {
		path = rcmeshhttp.ServicePath + strings.TrimPrefix(path, "/")
	}
	resp, err := httpClient.Post("http://host"+path, "application/json", strings.NewReader(*body))
	if err != nil {
		fail(fmt.Errorf("rpc %s: %w", path, err))
	}
	defer resp.Body.Close()

	// Read incrementally rather than to EOF: a server-streaming call stays open,
	// so io.ReadAll would block until the caller's deadline even though frames
	// are arriving. Each line printed is one frame's worth of body.
	fmt.Printf("REPLY %d\n", resp.StatusCode)
	buf := make([]byte, 4096)
	total := 0
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			total += n
			fmt.Printf("  chunk %d bytes: %s\n", n, truncate(string(buf[:n]), 400))
		}
		if readErr != nil {
			if readErr == io.EOF {
				fmt.Printf("stream ended after %d bytes, %d frame(s)\n", total, transport.Frames())
				return
			}
			fmt.Printf("stream stopped after %d bytes, %d frame(s): %v\n", total, transport.Frames(), readErr)
			return
		}
	}
}

// firstNonEmpty returns the first non-empty string, so -say can take either
// -target or -client without forcing the caller to remember which.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "rcdial: %v\n", err)
	os.Exit(1)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
