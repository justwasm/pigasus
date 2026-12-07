package rchost

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/actor"
	"github.com/justwasm/pigasus/internal/app/subagenttools"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

type webChildProvider struct {
	entered  chan struct{}
	canceled chan struct{}
}
type webChildStream struct {
	ctx      context.Context
	sent     bool
	canceled chan struct{}
	once     sync.Once
}

func (p *webChildProvider) Generate(ctx context.Context, req actor.GenerateRequest) (actor.ResponseStream, error) {
	close(p.entered)
	return &webChildStream{ctx: ctx, canceled: p.canceled}, nil
}
func (s *webChildStream) Recv() (actor.StreamChunk, error) {
	if !s.sent {
		s.sent = true
		return actor.StreamChunk{Delta: "real child delta"}, nil
	}
	<-s.ctx.Done()
	s.once.Do(func() { close(s.canceled) })
	return actor.StreamChunk{}, s.ctx.Err()
}
func (s *webChildStream) Close() error { return nil }

func TestWebSubagentBridgeUsesLiveRuntime(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	bridge := newRemoteSubagentBackend(RemoteCascadeOptions{Workspace: t.TempDir(), AgentDir: t.TempDir()})
	registry, tasks := bridge.owner("parent")
	defer registry.Close()
	provider := &webChildProvider{entered: make(chan struct{}), canceled: make(chan struct{})}
	launch, err := subagenttools.Launch(context.Background(), subagenttools.Invocation{Prompt: "Inspect the child", TypeName: "self", Role: "Runtime tester", Worktree: t.TempDir()}, subagenttools.Deps{Provider: provider, Model: "test", ConversationID: "parent", Registry: registry, Tasks: tasks, AgentDir: t.TempDir(), CWD: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-provider.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("child never entered provider")
	}
	d, err := remotecontrol.NewDispatcher(remotecontrol.Config{Session: remotecontrol.NewSessionState("test"), MessageBackend: bridge, StatelessMode: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Observe the actual delta emitted by the child's actor before stopping it.
	_, err = d.DispatchStream(ctx, "StreamAgentStateUpdates", `{"conversationId":"`+launch.Child.ConversationID+`"}`, func(raw json.RawMessage) error {
		if strings.Contains(string(raw), "real child delta") {
			cancel()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.Canceled {
		t.Fatal("child delta never reached web state stream")
	}
	codec, err := lsproto.Shared()
	if err != nil {
		t.Fatal(err)
	}
	sessions := bridge.SubagentSessions()
	if len(sessions) != 1 || sessions[0].ParentID != "parent" {
		t.Fatalf("sessions=%+v", sessions)
	}
	for _, step := range sessions[0].Steps {
		raw, _ := json.Marshal(step)
		descriptor, descriptorErr := codec.Files().FindDescriptorByName("gemini_coder.Step")
		if descriptorErr != nil {
			t.Fatal(descriptorErr)
		}
		if err := protojson.Unmarshal(raw, dynamicpb.NewMessage(descriptor.(protoreflect.MessageDescriptor))); err != nil {
			t.Fatalf("child step cannot encode: %s: %v", raw, err)
		}
	}
	raw, err := d.DispatchDirect(context.Background(), "CancelCascadeInvocation", `{"cascadeId":"`+launch.Child.ConversationID+`","killBackgroundTasks":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(raw) != "{}" {
		t.Fatalf("stop=%s", raw)
	}
	select {
	case <-provider.canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("web Stop never canceled real child provider")
	}
	if launch.Child.State() != subagenttools.StateStopped {
		t.Fatalf("child state=%s", launch.Child.State())
	}
	again, _ := bridge.owner("parent")
	if again != registry {
		t.Fatal("parent's next turn lost child registry")
	}
	if bridge.StopSubagent("unrelated") {
		t.Fatal("stopped an unknown child")
	}
}
