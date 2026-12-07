package subagenttools

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	builtinsubagent "github.com/justwasm/pigasus/internal/app/subagent/builtin"
)

// resetBuiltinRegistry ensures the singleton is the package-default
// before each test runs.
func resetBuiltinRegistry(t *testing.T) {
	t.Helper()
	SetBuiltinSubagentRegistry(builtinsubagent.Default())
}

func TestInvokeSubagentBuiltinRouting_ImageGenerator(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	resetBuiltinRegistry(t)

	tool := &invokeTool{deps: Deps{
		CWD: t.TempDir(),
	}}

	args, _ := json.Marshal(invokeArgs{
		AgentName: "image-generator",
		Prompt:    "a calm orange sunset over still water",
	})
	res, err := tool.Execute(context.Background(), string(args))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(res.Output), &env); err != nil {
		t.Fatalf("envelope unmarshal: %v (raw=%q)", err, res.Output)
	}
	if ok, _ := env["ok"].(bool); !ok {
		t.Fatalf("envelope.ok = %v, want true", env["ok"])
	}
	if name, _ := env["agent_name"].(string); name != "image-generator" {
		t.Errorf("envelope.agent_name = %q, want %q", name, "image-generator")
	}
	if path, _ := env["path"].(string); path == "" {
		t.Errorf("envelope.path is empty")
	}
	if mime, _ := env["mime_type"].(string); mime != "image/png" {
		t.Errorf("envelope.mime_type = %q, want image/png", mime)
	}
}

func TestInvokeSubagentBuiltinRouting_UnknownName(t *testing.T) {
	resetBuiltinRegistry(t)
	tool := &invokeTool{deps: Deps{
		CWD: t.TempDir(),
	}}

	args, _ := json.Marshal(invokeArgs{
		AgentName: "ghost-subagent",
		Prompt:    "x",
	})
	res, err := tool.Execute(context.Background(), string(args))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(res.Output), &env); err != nil {
		t.Fatalf("envelope unmarshal: %v (raw=%q)", err, res.Output)
	}
	if env["ok"] != false {
		t.Errorf("envelope.ok = %v, want false", env["ok"])
	}
	if name, _ := env["agent_name"].(string); name != "ghost-subagent" {
		t.Errorf("envelope.agent_name = %q, want ghost-subagent", name)
	}
	if msg, _ := env["error"].(string); !strings.Contains(msg, "ghost-subagent") {
		t.Errorf("envelope.error = %q, want substring %q", msg, "ghost-subagent")
	}
}

func TestInvokeSubagentBuiltinRouting_SchemaMatchesAGY159(t *testing.T) {
	resetBuiltinRegistry(t)
	tool := &invokeTool{}
	def := tool.Definition()
	if strings.Contains(def.Description, "Built-in subagents") {
		t.Errorf("def.Description should not include catalogue block in 1.5.9:\n%s", def.Description)
	}
	if !strings.Contains(def.Description, "Guidelines:\n* The subagent is identified by the conversationId returned") {
		t.Errorf("def.Description missing guidelines:\n%s", def.Description)
	}
	props, ok := def.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatalf("def.Parameters properties is %T, want map[string]any", def.Parameters["properties"])
	}
	typeName, ok := props["TypeName"].(map[string]any)
	if !ok {
		t.Fatalf("def.Parameters missing TypeName entry: %+v", props)
	}
	if desc, _ := typeName["description"].(string); desc == "" {
		t.Errorf("TypeName.description is empty")
	}
}

func TestInvokeSubagentBuiltinRouting_TypeNameReachesTheBuiltin(t *testing.T) {
	resetBuiltinRegistry(t)

	reg := builtinsubagent.NewRegistry()
	var gotPrompt string
	if err := reg.Register(builtinsubagent.Spec{
		Name:        builtinsubagent.KindBrowser,
		Description: "the browser agent",
		Handler: func(_ context.Context, prompt string) (builtinsubagent.Result, error) {
			gotPrompt = prompt
			return builtinsubagent.Result{Text: "the page said Example Domain"}, nil
		},
	}); err != nil {
		t.Fatalf("register the fake browser agent: %v", err)
	}
	SetBuiltinSubagentRegistry(reg)
	t.Cleanup(func() { resetBuiltinRegistry(t) })

	tool := &invokeTool{deps: Deps{
		CWD: t.TempDir(),
	}}

	args, _ := json.Marshal(invokeArgs{
		TypeName: string(builtinsubagent.KindBrowser),
		Prompt:   "open https://example.com and report the title",
	})
	res, err := tool.Execute(context.Background(), string(args))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gotPrompt != "open https://example.com and report the title" {
		t.Errorf("the handler saw %q", gotPrompt)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(res.Output), &env); err != nil {
		t.Fatalf("envelope unmarshal: %v (raw=%q)", err, res.Output)
	}
	if ok, _ := env["ok"].(bool); !ok {
		t.Fatalf("envelope.ok = %v, want true", env["ok"])
	}
	if name, _ := env["agent_name"].(string); name != string(builtinsubagent.KindBrowser) {
		t.Errorf("envelope.agent_name = %q, want %q", name, builtinsubagent.KindBrowser)
	}
	if text, _ := env["text"].(string); !strings.Contains(text, "Example Domain") {
		t.Errorf("envelope.text = %q, want the agent's answer", text)
	}
}

func TestSetBuiltinSubagentRegistrySurvivesTheFirstRead(t *testing.T) {
	builtinRegistryMu.Lock()
	oldOnce, oldReg := builtinRegistryOnce, builtinRegistry
	builtinRegistryOnce, builtinRegistry = new(sync.Once), nil
	builtinRegistryMu.Unlock()
	t.Cleanup(func() {
		builtinRegistryMu.Lock()
		builtinRegistryOnce, builtinRegistry = oldOnce, oldReg
		builtinRegistryMu.Unlock()
	})

	reg := builtinsubagent.Default()
	if err := reg.Register(builtinsubagent.Spec{
		Name:        builtinsubagent.KindBrowser,
		Description: "the browser agent",
		Handler: func(_ context.Context, _ string) (builtinsubagent.Result, error) {
			return builtinsubagent.Result{Text: "ok"}, nil
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	SetBuiltinSubagentRegistry(reg)

	if catalog := BuiltinSubagentCatalog(); !strings.Contains(catalog, string(builtinsubagent.KindBrowser)) {
		t.Errorf("the installed registry did not survive the first read; catalogue:\n%s", catalog)
	}
}

// TestBuiltinHandlersStayWithOriginatingDeps covers both accepted builtin names.
func TestBuiltinHandlersStayWithOriginatingDeps(t *testing.T) {
	previous := builtinSubagentRegistry()
	t.Cleanup(func() { SetBuiltinSubagentRegistry(previous) })
	tools := make([]*invokeTool, 2)
	for i, owner := range []string{"first", "second"} {
		registry := builtinsubagent.NewRegistry()
		if err := registry.Register(builtinsubagent.Spec{
			Name: builtinsubagent.KindBrowser, Description: "owned browser",
			Handler: func(context.Context, string) (builtinsubagent.Result, error) {
				return builtinsubagent.Result{Text: owner}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		tools[i] = &invokeTool{deps: Deps{Builtins: registry}}
		// Replacing the legacy singleton must not redirect an existing tool.
		SetBuiltinSubagentRegistry(registry)
	}
	for i, tool := range tools {
		for _, field := range []string{"TypeName", "agent_name"} {
			args, err := json.Marshal(map[string]string{field: string(builtinsubagent.KindBrowser), "Prompt": "identify owner"})
			if err != nil {
				t.Fatal(err)
			}
			result, err := tool.Execute(context.Background(), string(args))
			if err != nil || result.Error != "" {
				t.Fatalf("builtin execution failed: %+v, %v", result, err)
			}
			var envelope struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal([]byte(result.Output), &envelope); err != nil {
				t.Fatal(err)
			}
			if want := []string{"first", "second"}[i]; envelope.Text != want {
				t.Fatalf("%s routed session %d to %q, want %q", field, i, envelope.Text, want)
			}
		}
	}
}
