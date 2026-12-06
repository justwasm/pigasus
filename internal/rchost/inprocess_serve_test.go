package rchost

import (
	"context"
	"testing"
	"time"

	"github.com/justwasm/pigasus/agentlink"
)

func TestStartInProcessServe(t *testing.T) {
	// The in-process server takes the machine's instance lock, so the
	// test needs its own configuration home: without one it would race a
	// real `remote-control serve` on the developer's machine and be
	// refused (correctly).
	t.Setenv("OPENAGY_CONFIG_HOME", t.TempDir())

	engine := &mockEngine{
		frames: []agentlink.Frame{
			{Kind: agentlink.KindText, Text: "in-process ok"},
		},
	}
	backend := NewEngineCascadeBackend(engine, "mock-agent")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	disp, stop, err := StartInProcessServe(ctx, backend, false, nil)
	if err != nil {
		t.Fatalf("StartInProcessServe failed: %v", err)
	}
	defer stop()

	if disp == nil {
		t.Fatal("expected non-nil dispatcher")
	}
}
