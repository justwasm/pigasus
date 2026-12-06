package main

// headercapture_test.go — dump the reference's header set for every CloudCode
// RPC it calls, so the shared header builder can be pinned to real values
// rather than to one RPC that happens to be convenient.
//
// Run with -v to see the table:
//
//	go test ./devutils/wirealign/ -run TestCaptureReferenceHeaderSet -v
//
// Skipped without a reference binary.

import (
	"context"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestCaptureReferenceHeaderSet records and prints the header set each RPC
// carries, and fails if two RPCs disagree: the reference uses one header set
// for all of them, and a clone that specialises per RPC is drifting.
func TestCaptureReferenceHeaderSet(t *testing.T) {
	bin := referenceForUA(t)

	ps, err := NewProxyServer("127.0.0.1:0", "", "")
	if err != nil {
		t.Fatalf("start wirealign mock: %v", err)
	}
	ps.Start()
	defer func() { _ = ps.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", "say OK", "--dangerously-skip-permissions")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "CLOUD_CODE_URL="+ps.URL())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Logf("reference exited non-zero (%v): %.300s", err, out)
	}

	ps.mu.Lock()
	byRPC := map[string]map[string]bool{}
	for _, e := range ps.exchanges {
		if e.ClientKey != "agy" {
			continue
		}
		rpc := e.Path[strings.LastIndex(e.Path, ":")+1:]
		if rpc == "" || strings.HasPrefix(rpc, "/") {
			rpc = e.Path
		}
		if byRPC[rpc] == nil {
			byRPC[rpc] = map[string]bool{}
		}
		for k, v := range e.Headers {
			// Only the *name* set matters here; values other than
			// Authorization/User-Agent are request-specific.
			byRPC[rpc][k+"="+valueClass(k, v)] = true
		}
	}
	ps.mu.Unlock()

	if len(byRPC) == 0 {
		t.Skip("the reference sent no request to the mock")
	}

	rpcs := make([]string, 0, len(byRPC))
	for rpc := range byRPC {
		rpcs = append(rpcs, rpc)
	}
	sort.Strings(rpcs)

	var shape string
	for _, rpc := range rpcs {
		set := make([]string, 0, len(byRPC[rpc]))
		for k := range byRPC[rpc] {
			set = append(set, k)
		}
		sort.Strings(set)
		t.Logf("%-26s %v", rpc, set)
		joined := strings.Join(set, "|")
		if shape == "" {
			shape = joined
		} else if joined != shape {
			t.Errorf("RPC %s carries a different header set:\n  first: %s\n  this:  %s", rpc, shape, joined)
		}
	}
	t.Logf("one header set across %d RPCs: %s", len(rpcs), shape)
}

// valueClass folds a header value to the part that is stable across requests,
// so a per-request token or length does not look like a difference.
func valueClass(name, value string) string {
	switch strings.ToLower(name) {
	case "authorization":
		return "<token>"
	case "content-length":
		return "<len>"
	case "accept-encoding", "user-agent", "content-type":
		return value
	}
	return "<value>"
}
