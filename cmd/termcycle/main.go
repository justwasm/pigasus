// Command termcycle drives one remote terminal through a single mesh session:
// create it, write a command, and stream the output back.
//
// It exists to answer one question with a measurement rather than an argument:
// does the remote terminal work over the mesh, not merely "is CreateTerminal
// reachable". All three calls share one session, because each new session costs
// a cloud slot and a fresh handshake.
//
// Verified against both host kinds:
//
//	agy 1.5.20 (cli)   CreateTerminal, SendTerminalInput, StreamTerminalOutput
//	pigasus --desktop  same three, plus conversationId/projectId on the
//	                   terminal and OSC-7 cwd escapes in the stream, which the
//	                   desktop UI needs and the cli host does not send.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/infra/meshdial"
	rcmh "github.com/justwasm/pigasus/rcmesh/rcmeshhttp"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: termcycle <target> <client>")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	session, err := meshdial.Dial(ctx, meshdial.Config{
		Target: os.Args[1],
		Client: os.Args[2],
		Logf:   func(f string, a ...any) { fmt.Fprintf(os.Stderr, "  "+f+"\n", a...) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "dial:", err)
		os.Exit(1)
	}
	defer session.Close()
	fmt.Println("authenticated as", session.ClientID)

	transport := rcmh.NewTransport(session, session.ClientID)
	session.SetFrameSink(transport.Deliver)
	client := &http.Client{Transport: transport, Timeout: 45 * time.Second}

	post := func(method, body string) (string, int) {
		resp, err := client.Post("http://host"+rcmh.ServicePath+method, "application/json", strings.NewReader(body))
		if err != nil {
			return err.Error(), -1
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return string(raw), resp.StatusCode
	}

	// 1. Create.
	out, code := post("CreateTerminal", `{"workspaceUri":"file:///tmp"}`)
	fmt.Printf("CreateTerminal %d: %s\n", code, truncate(out, 300))
	m := regexp.MustCompile(`"terminalId":"([^"]+)"`).FindStringSubmatch(out)
	if m == nil {
		fmt.Fprintln(os.Stderr, "no terminal id; stopping")
		os.Exit(1)
	}
	id := m[1]

	// 2. Write. `input` is bytes in the oneof, and the reference demands an
	// input stream id — measured: without it the call answers
	// "invalid_argument: input_stream_id is required".
	command := "echo MESH_TERMINAL_OK\n"
	write, err := json.Marshal(map[string]any{
		"terminalId":    id,
		"input":         base64.StdEncoding.EncodeToString([]byte(command)),
		"inputStreamId": id + "-in",
		"inputOffset":   "0",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	out, code = post("SendTerminalInput", string(write))
	fmt.Printf("SendTerminalInput %d: %s\n", code, truncate(out, 300))

	// 3. Read. This is a server stream: it stays open, so the read loop prints
	// chunks as they land and stops at the caller's deadline.
	resp, err := client.Post("http://host"+rcmh.ServicePath+"StreamTerminalOutput", "application/json",
		strings.NewReader(fmt.Sprintf(`{"terminalId":%q}`, id)))
	if err != nil {
		fmt.Fprintln(os.Stderr, "stream:", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	fmt.Printf("StreamTerminalOutput %d\n", resp.StatusCode)

	buf := make([]byte, 4096)
	total := 0
	sawMarker := false
	// The stream is Connect-framed and its payloads are base64, so the marker
	// never appears as plain text on the wire. Decoding each chunk is the only
	// honest way to answer "did the command's output arrive" — searching the
	// raw bytes reported marker=false on a stream that contained it.
	decoder := newOutputDecoder()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			total += n
			for _, text := range decoder.feed(buf[:n]) {
				if strings.Contains(text, "MESH_TERMINAL_OK") {
					sawMarker = true
				}
				fmt.Printf("  text: %q\n", truncate(text, 200))
			}
			// Stop as soon as the answer is seen. A terminal stream stays open
			// by design, so waiting for EOF would mean sitting out the deadline
			// after the thing being tested had already happened — which is why
			// the first version never printed a verdict.
			if sawMarker {
				fmt.Printf("RESULT: saw the marker after %d bytes, %d frame(s)\n", total, transport.Frames())
				return
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				fmt.Printf("  stream stopped after %d bytes: %v\n", total, rerr)
			}
			break
		}
	}
	fmt.Printf("RESULT: marker NOT seen, %d bytes, %d frame(s)\n", total, transport.Frames())
	os.Exit(1)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
