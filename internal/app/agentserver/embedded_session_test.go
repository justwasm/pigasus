package agentserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/app/agentturn"
	"github.com/justwasm/pigasus/internal/app/subagenttools"
	"github.com/justwasm/pigasus/internal/app/task"
	"github.com/justwasm/pigasus/internal/app/toolrunner"
	"github.com/justwasm/pigasus/internal/app/tools/shell"
	terminaltool "github.com/justwasm/pigasus/internal/app/tools/terminal"
	"github.com/justwasm/pigasus/internal/app/tools/web"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/interaction"
	"github.com/justwasm/pigasus/internal/core/settings"
	"github.com/justwasm/pigasus/internal/infra/terminalmgr"
)

func isolateEmbeddedSession(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENAGY_CONFIG_HOME", filepath.Join(home, ".openagy"))
	t.Setenv("OPENAGY_CONFIG", filepath.Join(home, ".openagy", "config.json"))
	t.Setenv("OPENAGY_ACCOUNTS_CONFIG", filepath.Join(home, ".openagy", "accounts.json"))
	t.Setenv("OPENAGY_PROVIDERS_CONFIG", filepath.Join(home, ".openagy", "providers.json"))
	t.Setenv("OPENAGY_DATA_DIR", filepath.Join(home, ".gemini", "antigravity-cli"))
	t.Setenv("GEMINI_CONFIG_HOME", filepath.Join(home, ".gemini", "config"))
	if runtime.GOOS != "windows" {
		t.Setenv("SHELL", "/bin/sh")
	}
	t.Setenv("ZDOTDIR", t.TempDir())
	t.Setenv("ENV", "")
	t.Setenv("BASH_ENV", "")
	t.Setenv("PIGASUS_TERMINAL_SOCKET", "")
	t.Setenv("OPENAGY_DISABLE_SANDBOX", "")
	t.Setenv("OPENAGY_PERMISSION_POLICY", "strict")
	if err := settings.SetBool("enableTerminalSandbox", true); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedSessionsIndependentNativeEngines(t *testing.T) {
	isolateEmbeddedSession(t)
	var sessions []*Session
	var engines []agentturn.Engine
	for _, model := range []string{"native-one", "native-two"} {
		sess, err := NewEmbeddedSession(Config{
			// Embedded construction must not interpret listener configuration.
			Addr:      "invalid listener address",
			Workspace: t.TempDir(), Model: model, Effort: "high",
			PermissionMode: "plan",
			BackendFor:     func(string) backend.Client { return backend.NewMock() },
		})
		if err != nil {
			t.Fatalf("NewEmbeddedSession: %v", err)
		}
		t.Cleanup(sess.Close)
		engine := sess.NewEngine()
		t.Cleanup(func() { _ = engine.Close() })
		sessions = append(sessions, sess)
		engines = append(engines, engine)
	}
	a, b := sessions[0], sessions[1]
	if a.ConversationID == "" || a.ConversationID == b.ConversationID {
		t.Fatal("embedded sessions share a conversation ID")
	}
	if a.Catalog == b.Catalog || a.Runner == b.Runner || a.SubagentDefs == b.SubagentDefs || a.SubagentRegistry == b.SubagentRegistry || a.TaskInbox == b.TaskInbox || engines[0] == engines[1] {
		t.Fatal("embedded sessions share session-owned runtime state")
	}
	a.SubagentDefs.Put("local-only", subagenttools.Invocation{})
	if _, ok := b.SubagentDefs.Get("local-only"); ok {
		t.Fatal("subagent definition leaked to the other session")
	}
	for _, sess := range sessions {
		if !strings.Contains(sess.Prompt, sess.Workspace) || !strings.Contains(sess.Prompt, sess.ConversationID) || !strings.Contains(sess.Prompt, "builtin-skills") {
			t.Fatal("embedded session did not use the full shared prompt")
		}
		pr := sess.Runner.(*toolrunner.PermissionRunner)
		if pr.Policy.SkipPermissions || !pr.Sandbox.Enabled || pr.Sandbox.Cwd != sess.Workspace || !strings.Contains(pr.Sandbox.ScratchDir, sess.ConversationID) {
			t.Fatalf("session policy/sandbox was not preserved: %+v", pr)
		}
		env, cleanup := sess.env(context.Background(), "")
		if env.SystemPrompt != sess.Prompt || env.ToolRunner != sess.Runner || env.Effort != "high" || len(env.ExtraTools) == 0 || len(env.Tools) == 0 {
			t.Fatal("session environment omitted shared runtime configuration")
		}
		cleanup()
		tool, ok := sess.Catalog.Get("terminal")
		if !ok {
			t.Fatal("embedded session has no terminal tool")
		}
		if _, ok := tool.(*terminaltool.Tool); !ok {
			t.Fatalf("terminal tool = %T", tool)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for i, engine := range engines {
		prompt := []string{"only-first", "only-second"}[i]
		frames, err := engine.Turn(ctx, agentturn.Turn{History: []agentlink.Message{{Role: "user", Content: prompt}}})
		if err != nil {
			t.Fatalf("Turn: %v", err)
		}
		results := 0
		for frame := range frames {
			if frame.Kind == agentlink.KindResult {
				results++
				if frame.Error != "" || frame.Result == nil || !strings.Contains(frame.Result.Reply, prompt) || !strings.Contains(frame.Result.Reply, sessions[i].Model) {
					t.Fatalf("unexpected native result: %+v", frame)
				}
			}
		}
		if results != 1 {
			t.Fatalf("result frames = %d, want 1", results)
		}
	}

	// Create a real local PTY and prove Session.Close releases its manager.
	terminal, _ := a.Catalog.Get("terminal")
	manager := terminal.(*terminaltool.Tool).Manager
	waitMs := 1
	if _, err := manager.New(ctx, terminalmgr.NewOptions{Name: "native-cleanup", WaitMs: &waitMs}); err != nil {
		t.Fatalf("create native terminal: %v", err)
	}
	if len(manager.List()) != 1 {
		t.Fatal("native terminal was not created")
	}
	otherTerminal, _ := b.Catalog.Get("terminal")
	if len(otherTerminal.(*terminaltool.Tool).Manager.List()) != 0 {
		t.Fatal("terminal state leaked to other session")
	}

	// Closing one session unregisters its notifier and leaves the other live.
	a.Close()
	if len(manager.List()) != 0 {
		t.Fatal("closed session retained terminal resources")
	}
	shell.NotifyTask(shell.TaskNotification{TaskID: a.ConversationID + "/closed", Body: "closed"})
	shell.NotifyTask(shell.TaskNotification{TaskID: b.ConversationID + "/live", Body: "live"})
	if a.TaskInbox.Len() != 0 || b.TaskInbox.Len() != 1 {
		t.Fatalf("notification cleanup/isolation: first=%d second=%d", a.TaskInbox.Len(), b.TaskInbox.Len())
	}
	if a.SubagentRegistry.NotifyParent("child", "closed") {
		t.Fatal("closed session accepted a subagent notification")
	}
	if err := engines[0].Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := engines[0].Turn(ctx, agentturn.Turn{}); err == nil {
		t.Fatal("closed engine accepted a turn")
	}
}

type embeddedPermissionHost struct {
	answer   interaction.Answer
	err      error
	requests []interaction.Request
}

func (h *embeddedPermissionHost) Ask(_ context.Context, req interaction.Request) (interaction.Answer, error) {
	h.requests = append(h.requests, req)
	return h.answer, h.err
}

func TestEmbeddedSessionPermissionHost(t *testing.T) {
	isolateEmbeddedSession(t)
	for _, tc := range []struct {
		name      string
		host      *embeddedPermissionHost
		wantWrite bool
		wantAsk   bool
	}{
		{name: "absent"},
		{name: "approved", host: &embeddedPermissionHost{answer: interaction.Answer{Allowed: true}}, wantWrite: true, wantAsk: true},
		{name: "denied", host: &embeddedPermissionHost{}, wantAsk: true},
		{name: "dismissed", host: &embeddedPermissionHost{answer: interaction.Answer{Allowed: true, Cancelled: true}}, wantAsk: true},
		{name: "error", host: &embeddedPermissionHost{answer: interaction.Answer{Allowed: true}, err: errors.New("host unavailable")}, wantAsk: true},
		{name: "explicit-deny", host: &embeddedPermissionHost{answer: interaction.Answer{Allowed: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "explicit-deny" {
				if err := settings.SetField("permissions.deny", []string{"write_file(*)"}); err != nil {
					t.Fatal(err)
				}
			}
			sess, err := NewEmbeddedSession(Config{Workspace: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(sess.Close)
			ctx := context.Background()
			if tc.host != nil {
				ctx = interaction.WithHost(ctx, tc.host)
			}
			path := filepath.Join(sess.Workspace, "approval.txt")
			args, err := json.Marshal(map[string]string{"path": path, "content": "approved"})
			if err != nil {
				t.Fatal(err)
			}
			out, err := sess.Runner.Run(ctx, backend.ToolCall{Name: "write_file", Arguments: args})
			if err != nil {
				t.Fatalf("Runner.Run: %v", err)
			}
			data, readErr := os.ReadFile(path)
			if tc.wantWrite {
				if readErr != nil || string(data) != "approved" {
					t.Fatalf("approved write failed: data=%q err=%v output=%s", data, readErr, out)
				}
			} else if !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("unapproved tool wrote a file: %v", readErr)
			}
			if tc.host != nil {
				wantRequests := 0
				if tc.wantAsk {
					wantRequests = 1
				}
				if len(tc.host.requests) != wantRequests {
					t.Fatalf("permission requests = %d, want %d", len(tc.host.requests), wantRequests)
				}
				if tc.wantAsk {
					req := tc.host.requests[0]
					if req.Kind != interaction.KindPermission || req.ToolName != "write_file" || req.Action != "write_file" || req.Target != path || req.ArgsJSON != string(args) {
						t.Fatalf("permission request lost tool details: %+v", req)
					}
				}
			}
		})
	}
}

// embeddedToolBackend asks for one real registry tool before handing the
// response back to the offline shim.
type embeddedToolBackend struct {
	call   backend.ToolCall
	called bool
}

func (b *embeddedToolBackend) Stream(ctx context.Context, req backend.StreamRequest) (<-chan backend.StreamChunk, error) {
	if b.called {
		return backend.NewMock().Stream(ctx, req)
	}
	b.called = true
	ch := make(chan backend.StreamChunk, 1)
	ch <- backend.StreamChunk{ToolCalls: []backend.ToolCall{b.call}, Done: true}
	close(ch)
	return ch, nil
}

func TestEmbeddedEngineCarriesPermissionHost(t *testing.T) {
	isolateEmbeddedSession(t)
	ws := t.TempDir()
	path := filepath.Join(ws, "from-engine.txt")
	args, err := json.Marshal(map[string]string{"path": path, "content": "engine approval"})
	if err != nil {
		t.Fatal(err)
	}
	be := &embeddedToolBackend{call: backend.ToolCall{ID: "native-write", Name: "write_file", Arguments: args}}
	sess, err := NewEmbeddedSession(Config{
		Workspace: ws, Model: "native-tool-model",
		BackendFor: func(string) backend.Client { return be },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	engine := sess.NewEngine()
	defer engine.Close()
	host := &embeddedPermissionHost{answer: interaction.Answer{Allowed: true}}
	ctx, cancel := context.WithTimeout(interaction.WithHost(context.Background(), host), 15*time.Second)
	defer cancel()
	frames, err := engine.Turn(ctx, agentturn.Turn{History: []agentlink.Message{{Role: "user", Content: "write a file"}}})
	if err != nil {
		t.Fatal(err)
	}
	results := 0
	for frame := range frames {
		if frame.Kind == agentlink.KindResult {
			results++
			if frame.Error != "" {
				t.Fatalf("turn failed: %s", frame.Error)
			}
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "engine approval" || len(host.requests) != 1 || results != 1 {
		t.Fatalf("engine did not approve and execute registry tool: data=%q err=%v requests=%d results=%d", data, err, len(host.requests), results)
	}
}

func TestEmbeddedFactoryKeepsMCPPoolAcrossTabs(t *testing.T) {
	isolateEmbeddedSession(t)
	previous := web.DefaultMCPProvider()
	defer web.SetMCPProvider(previous)
	factory := NewEmbeddedSessionFactory(Config{Workspace: t.TempDir()})
	first, err := factory()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	pool := web.DefaultMCPProvider()
	second, err := factory()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if pool == nil || web.DefaultMCPProvider() != pool {
		t.Fatal("opening a tab replaced the workspace MCP pool")
	}
	if first.ConversationID == second.ConversationID {
		t.Fatal("factory reused a conversation")
	}
}

func TestEmbeddedCloseStopsOnlyOwnedBackgroundWork(t *testing.T) {
	isolateEmbeddedSession(t)
	factory := NewEmbeddedSessionFactory(Config{Workspace: t.TempDir()})
	first, err := factory()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := factory()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	for _, sess := range []*Session{first, second} {
		id := sess.ConversationID + "/test-background"
		sess.TaskRegistry.Register(&task.Task{ID: id, OwnerID: sess.ConversationID, State: task.StateRunning})
	}
	first.Close()
	first.Close()
	if got := first.TaskRegistry.Get(first.ConversationID + "/test-background"); got == nil || got.State != task.StateKilled {
		t.Fatalf("closed session task: %+v", got)
	}
	if got := second.TaskRegistry.Get(second.ConversationID + "/test-background"); got == nil || got.State != task.StateRunning {
		t.Fatalf("other session task: %+v", got)
	}
}
