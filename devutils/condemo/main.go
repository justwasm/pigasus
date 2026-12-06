// Command condemo measures the wall-clock of a step whose four tool calls each
// sleep 400 ms, through the real actor.
package main

import (
	"context"
	"fmt"
	"io"
	"sync"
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

type sleepTool struct{}

func (*sleepTool) Name() string                        { return "slow" }
func (*sleepTool) Description() string                 { return "sleeps" }
func (*sleepTool) Definition() actor.ToolDefinition    { return actor.ToolDefinition{Name: "slow"} }
func (*sleepTool) RequiresApproval(string) bool        { return false }
func (*sleepTool) Execute(ctx context.Context, _ string) (actor.ToolResult, error) {
	time.Sleep(400 * time.Millisecond)
	return actor.ToolResult{Output: "ok"}, nil
}

func main() {
	calls := make([]actor.ToolCall, 4)
	for i := range calls {
		calls[i] = actor.ToolCall{ID: fmt.Sprintf("c%d", i), Name: "slow", Input: "x"}
	}
	act, err := actor.Spawn(actor.Config{
		Default: actor.TurnConfig{Provider: &provider{calls: calls}, Tools: []actor.Tool{&sleepTool{}}},
	})
	if err != nil {
		panic(err)
	}
	defer act.Close()

	start := time.Now()
	h, err := act.Prompt(context.Background(), "run four")
	if err != nil {
		panic(err)
	}
	for range h.Events() {
	}
	fmt.Printf("4 x 400ms tool calls: %v\n", time.Since(start).Round(10*time.Millisecond))
	fmt.Println("sequential would be >= 1.6s; concurrent should be ~0.4-0.5s")
}
