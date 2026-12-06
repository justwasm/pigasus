// Command partool measures the parallel executor against the sequential one on
// the SAME synthetic batch, so the only variable is the executor.
//
// The earlier attempt compared two live model runs. That cannot work: the model
// chose 19 tool calls in one run and 27 in another, so the executor's effect
// was buried under the model's own variance. This harness removes the model
// from the equation.
//
//	partool -n 8 -sleep 300ms
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/justwasm/pigasus/actor"
)

type stream struct {
	chunks []actor.StreamChunk
	i      int
}

func (s *stream) Recv() (actor.StreamChunk, error) {
	if s.i >= len(s.chunks) {
		return actor.StreamChunk{}, io.EOF
	}
	c := s.chunks[s.i]
	s.i++
	return c, nil
}
func (s *stream) Close() error { return nil }

type provider struct {
	mu    sync.Mutex
	turn  int
	calls []actor.ToolCall
}

func (p *provider) Generate(ctx context.Context, _ actor.GenerateRequest) (actor.ResponseStream, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.turn++
	if p.turn == 1 {
		return &stream{chunks: []actor.StreamChunk{{ToolCalls: p.calls}}}, nil
	}
	return &stream{chunks: []actor.StreamChunk{{Delta: "done", FinishReason: "stop"}}}, nil
}

// fileTool simulates a file read: it sleeps for the configured cost.
type fileTool struct {
	cost        time.Duration
	overlapHits atomic.Int32
}

func (*fileTool) Name() string                     { return "read_file" }
func (*fileTool) Description() string              { return "reads a file" }
func (*fileTool) Definition() actor.ToolDefinition { return actor.ToolDefinition{Name: "read_file"} }
func (*fileTool) RequiresApproval(string) bool     { return false }
func (f *fileTool) Execute(ctx context.Context, input string) (actor.ToolResult, error) {
	select {
	case <-time.After(f.cost):
	case <-ctx.Done():
		return actor.ToolResult{Error: "cancelled"}, nil
	}
	return actor.ToolResult{Output: input}, nil
}

func main() {
	n := flag.Int("n", 8, "tool calls in the step")
	cost := flag.Duration("sleep", 300*time.Millisecond, "cost per tool call")
	flag.Parse()

	// Re-launch ourselves serial when asked, so both arms use the same binary.
	if os.Getenv("PART_DONE") == "" {
		for _, mode := range []string{"parallel", "serial"} {
			cmd := exec.Command(os.Args[0], os.Args[1:]...)
			env := append(os.Environ(), "PART_ONE="+mode, "PART_DONE=1")
			if mode == "serial" {
				env = append(env, "OPENAGY_SERIAL_TOOLS=1")
			} else {
				env = append(env, "OPENAGY_SERIAL_TOOLS=")
			}
			cmd.Env = env
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
		return
	}

	mode := os.Getenv("PART_ONE")

	calls := make([]actor.ToolCall, *n)
	for i := range calls {
		calls[i] = actor.ToolCall{ID: fmt.Sprintf("c%d", i), Name: "read_file", Input: "f"}
	}
	tool := &fileTool{cost: *cost}
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: &provider{calls: calls}, Tools: []actor.Tool{tool}},
	})
	if err != nil {
		panic(err)
	}
	defer act.Close()

	start := time.Now()
	h, err := act.Prompt(context.Background(), "read them")
	if err != nil {
		panic(err)
	}
	for range h.Events() {
	}
	elapsed := time.Since(start)

	fmt.Printf("%-8s n=%d cost=%v -> %v  (serial would be >= %v)\n",
		mode, *n, *cost, elapsed.Round(time.Millisecond), time.Duration(*n)*(*cost))
}
