package remotecontrol

// thinking_flow_test.go — streamed reasoning reaches the trajectory.
//
// The host dropped `EventThought` before this: a remote client never saw the
// thinking row a local one shows. This drives a session that streams thoughts
// and asserts the sink receives each delta and the result carries the whole.

import (
	"context"
	"testing"

	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

type thoughtSession struct{}

func (thoughtSession) Close() error { return nil }

func (thoughtSession) Send(ctx context.Context, prompt string, events chan<- SessionEvent) ([]SessionMessage, error) {
	events <- SessionEvent{Type: SessionEventThought, Delta: "step one. "}
	events <- SessionEvent{Type: SessionEventThought, Delta: "step two."}
	events <- SessionEvent{Type: SessionEventTextDelta, Delta: "answer"}
	events <- SessionEvent{Type: SessionEventDone, StopReason: "end_turn"}
	return []SessionMessage{{Role: "assistant", Content: "answer"}}, nil
}

type thoughtRecorder struct {
	deltas []string
}

func (r *thoughtRecorder) OnState(*cascades.Cascade, cascades.StateFrame)       {}
func (r *thoughtRecorder) OnTextDelta(*cascades.Cascade, string)                {}
func (r *thoughtRecorder) OnToolCallStart(*cascades.Cascade, cascades.ToolCall) {}
func (r *thoughtRecorder) OnToolCall(*cascades.Cascade, cascades.ToolCall)      {}
func (r *thoughtRecorder) OnError(*cascades.Cascade, error)                     {}
func (r *thoughtRecorder) OnUserInteraction(*cascades.Cascade, *cascades.PendingInteraction) {
}
func (r *thoughtRecorder) OnThinkingDelta(_ *cascades.Cascade, delta string) {
	r.deltas = append(r.deltas, delta)
}

func TestThoughtDeltasReachTheSink(t *testing.T) {
	be := &ActorBackend{
		SessionFactory: func(context.Context, cascades.Prompt, cascades.SendOptions) (Session, error) {
			return thoughtSession{}, nil
		},
	}
	sink := &thoughtRecorder{}
	res, err := be.SendStream(context.Background(), cascades.Prompt{Text: "hi"}, sink, cascades.SendOptions{})
	if err != nil {
		t.Fatalf("SendStream: %v", err)
	}
	if len(sink.deltas) != 2 {
		t.Fatalf("sink got %d thought deltas, want 2: %v", len(sink.deltas), sink.deltas)
	}
	if sink.deltas[0] != "step one. " || sink.deltas[1] != "step two." {
		t.Errorf("deltas = %v", sink.deltas)
	}
	// Deltas, not one block: the client accumulates, so a block per delta
	// would duplicate the row.
	if res.Reasoning != "step one. step two." {
		t.Errorf("result reasoning = %q", res.Reasoning)
	}
}
