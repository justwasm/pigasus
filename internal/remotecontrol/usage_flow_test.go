package remotecontrol

// usage_flow_test.go — a backend that reports usage reaches the trajectory.
//
// The host used to drop the numbers: the sink had no usage arm and the
// trajectory had no field for them, so a client that shows cost saw nothing
// even when the provider reported every token. This drives a fake session that
// emits a usage event and asserts it lands where the client reads it.

import (
	"context"
	"testing"

	"github.com/justwasm/pigasus/internal/remotecontrol/cascades"
)

// usageSession is a Session whose one turn reports token usage.
type usageSession struct{}

func (usageSession) Close() error { return nil }

func (usageSession) Send(ctx context.Context, prompt string, events chan<- SessionEvent) ([]SessionMessage, error) {
	events <- SessionEvent{Type: SessionEventTextDelta, Delta: "hello"}
	events <- SessionEvent{Type: SessionEventUsage, Usage: &SessionUsage{
		PromptTokens:     11,
		CompletionTokens: 7,
		TotalTokens:      18,
		ReasoningTokens:  3,
		CachedTokens:     5,
	}}
	events <- SessionEvent{Type: SessionEventDone, StopReason: "end_turn"}
	return []SessionMessage{{Role: "assistant", Content: "hello"}}, nil
}

// usageRecorder is a sink that keeps the usage event it was given.
type usageRecorder struct {
	captured *cascades.Usage
}

func (r *usageRecorder) OnState(*cascades.Cascade, cascades.StateFrame)                    {}
func (r *usageRecorder) OnTextDelta(*cascades.Cascade, string)                             {}
func (r *usageRecorder) OnToolCallStart(*cascades.Cascade, cascades.ToolCall)              {}
func (r *usageRecorder) OnToolCall(*cascades.Cascade, cascades.ToolCall)                   {}
func (r *usageRecorder) OnError(*cascades.Cascade, error)                                  {}
func (r *usageRecorder) OnUserInteraction(*cascades.Cascade, *cascades.PendingInteraction) {}
func (r *usageRecorder) OnUsage(u *cascades.Usage)                                         { r.captured = u }

func TestUsageEventReachesTheSink(t *testing.T) {
	be := &ActorBackend{
		SessionFactory: func(context.Context, cascades.Prompt, cascades.SendOptions) (Session, error) {
			return usageSession{}, nil
		},
	}
	sink := &usageRecorder{}
	res, err := be.SendStream(context.Background(), cascades.Prompt{Text: "hi"}, sink, cascades.SendOptions{})
	if err != nil {
		t.Fatalf("SendStream: %v", err)
	}
	if sink.captured == nil {
		t.Fatal("sink got no usage; the host would show no cost")
	}
	if sink.captured.PromptTokens != 11 || sink.captured.CompletionTokens != 7 || sink.captured.TotalTokens != 18 {
		t.Errorf("sink usage = %+v", sink.captured)
	}
	if sink.captured.ReasoningTokens != 3 || sink.captured.CachedTokens != 5 {
		t.Errorf("sink usage lost reasoning/cached: %+v", sink.captured)
	}
	// The result carries it too: that is what a stored turn keeps.
	if res.Usage == nil || res.Usage.TotalTokens != 18 {
		t.Errorf("result usage = %+v", res.Usage)
	}
}
