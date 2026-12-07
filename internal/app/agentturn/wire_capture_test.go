package agentturn

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirehistory"
	"github.com/justwasm/pigasus/internal/features/wirecapture"
)

// TestLocalWireCaptureResetsOnConversationChange rejects retained context from another tab.
func TestLocalWireCaptureResetsOnConversationChange(t *testing.T) {
	idA, idB := t.TempDir(), t.TempDir()
	id := idA
	engine := NewLocal(func(context.Context, string) (Env, func()) {
		return Env{ConversationID: id, Model: "test-model", Backend: backend.NewMock()}, nil
	})
	defer engine.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	turns := []struct {
		conversationID string
		history        []agentlink.Message
	}{
		{idA, []agentlink.Message{{Role: "user", Content: "tab-a"}}},
		// An increasing message count and unchanged epoch would otherwise
		// preserve the actor, despite the conversation having changed.
		{idB, []agentlink.Message{
			{Role: "user", Content: "tab-b-original"},
			{Role: "assistant", Content: "tab-b-answer"},
			{Role: "user", Content: "tab-b-latest"},
		}},
	}
	for _, turn := range turns {
		id = turn.conversationID
		frames, err := engine.Turn(ctx, Turn{History: turn.history})
		if err != nil {
			t.Fatal(err)
		}
		for _, frame := range collect(t, frames) {
			if frame.Error != "" {
				t.Fatalf("turn failed: %s", frame.Error)
			}
		}
		calls, _, ok := wirehistory.Shared().Calls(id)
		if !ok || len(calls) != 1 || len(calls[0].Messages) != len(turn.history) {
			t.Fatalf("conversation %q capture = %+v, found=%v", id, calls, ok)
		}
	}
	calls, _, _ := wirehistory.Shared().Calls(idB)
	if calls[0].Messages[0].Text != `{"role":"user","content":"tab-b-original"}` {
		t.Fatalf("new tab inherited a different conversation's context: %+v", calls[0].Messages)
	}
}

// TestBackendWireCaptureUsesResolvedModel records the adapter's final failover model.
func TestBackendWireCaptureUsesResolvedModel(t *testing.T) {
	id := t.TempDir()
	var sent backend.StreamRequest
	client := &stubBackendClient{fn: func(_ context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
		sent = req
		ch := make(chan backend.StreamChunk, 1)
		ch <- backend.StreamChunk{Done: true}
		close(ch)
		return ch, nil
	}}
	provider := newBackendProviderAdapter(wirecapture.Wrap(client, id), "original")
	provider.SetActiveModel("backup")
	stream, err := provider.Generate(context.Background(), actor.GenerateRequest{
		Model: "original", SystemPrompt: "actual system", Messages: []actor.ConversationMessage{{Role: actor.RoleUser, Content: "actual message"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	for {
		_, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	calls, _, ok := wirehistory.Shared().Calls(id)
	if !ok || len(calls) != 1 || calls[0].Model != sent.Model || calls[0].Model != "backup" {
		t.Fatalf("capture used a stale model: sent=%q captured=%+v", sent.Model, calls)
	}
	if calls[0].Kind != wirehistory.KindNoTools {
		t.Fatalf("ordinary tool-free call kind = %q, want no-tools rather than checkpoint", calls[0].Kind)
	}
}
