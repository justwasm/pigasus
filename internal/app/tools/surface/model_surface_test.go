package surface

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fifteen declarations are 【一手】: the exact functionDeclarations array
// from a 1.5.23 streamGenerateContent body captured 2026-12-03. Order is part of
// the fixture — the reference does not sort this list.
//
// It was twelve until 1.5.23. The three additions are update_steps (4th),
// run_workflow (13th) and swarm (14th), and the positions show the clone had been
// lying in two ways: it did not declare them at all, and it appended swarm at the
// END from its own helper while the reference places it 14th.
func TestModelDeclarationsMatchCapture(t *testing.T) {
	want := []string{
		"read_file", "run_command", "manage_task", "update_steps", "send_message",
		"schedule", "invoke_subagent", "define_subagent", "manage_subagents",
		"write_file", "edit_file", "search_web", "run_workflow", "swarm",
		"ask_question",
	}
	decls := ModelDeclarations()
	if len(decls) != len(want) {
		t.Fatalf("declaration count = %d, want %d", len(decls), len(want))
	}
	for i, name := range want {
		if decls[i].Name != name {
			t.Errorf("declaration %d = %q, want %q", i, decls[i].Name, name)
		}
		if strings.TrimSpace(decls[i].Description) == "" {
			t.Errorf("%s: empty description", name)
		}
		var params struct {
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(decls[i].Parameters, &params); err != nil {
			t.Errorf("%s: parameters: %v", name, err)
		}
		// Not every declaration has a required property, and that is the
		// reference's own shape rather than a defect: 【一手】 at 1.5.23
		// run_workflow has no `required` at all, and edit_file requires only
		// Path (it accepts either Target/Replacement or Edits). Asserting a
		// non-empty list here would fail on input the reference really sends.
		if name == "run_workflow" && len(params.Required) != 0 {
			t.Errorf("run_workflow gained required properties (%v); the 1.5.23 capture has none", params.Required)
		}
	}
}

// The embedded fixture must be the file on disk, byte for byte: the wire
// bytes come from the fixture, not from a reconstruction.
func TestModelToolsFixtureMatchesDisk(t *testing.T) {
	onDisk, err := os.ReadFile("model_tools_1.4.6.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if !bytes.Equal(onDisk, ModelToolsJSON()) {
		t.Errorf("embedded fixture differs from model_tools_1.4.6.json (%d vs %d bytes)",
			len(ModelToolsJSON()), len(onDisk))
	}
}

// TestModelTools1514MatchesReference pins the 1.5.14 mirror fixture to be byte-identical.
func TestModelTools1514MatchesReference(t *testing.T) {
	onDisk146, err := os.ReadFile("model_tools_1.4.6.json")
	if err != nil {
		t.Fatalf("read 1.4.6 fixture: %v", err)
	}
	onDisk1514, err := os.ReadFile("model_tools_1.5.14.json")
	if err != nil {
		t.Fatalf("read 1.5.14 fixture: %v", err)
	}
	if !bytes.Equal(onDisk146, onDisk1514) {
		t.Errorf("model_tools_1.5.14.json differs from model_tools_1.4.6.json (%d vs %d bytes)",
			len(onDisk1514), len(onDisk146))
	}
	if !bytes.Equal(onDisk1514, ModelTools1514JSON()) {
		t.Errorf("embedded fixture differs from model_tools_1.5.14.json (%d vs %d bytes)",
			len(ModelTools1514JSON()), len(onDisk1514))
	}
}

// 1.4.6 added a BypassSandbox flag to the run_command declaration (【一手】,
// live 1.4.6 request body; the 1.4.5 capture does not have it).
// In AGY 1.4.7+, BypassSandbox is conditional on running with --sandbox.
func TestRunCommandDeclarationCarriesBypassSandbox(t *testing.T) {
	var decl ModelToolDecl
	for _, d := range ModelDeclarationsFor(true) {
		if d.Name == "run_command" {
			decl = d
		}
	}
	if decl.Name == "" {
		t.Fatal("no run_command declaration")
	}
	var params struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(decl.Parameters, &params); err != nil {
		t.Fatalf("parameters: %v", err)
	}
	bypass, ok := params.Properties["BypassSandbox"]
	if !ok {
		t.Fatalf("run_command declaration has no BypassSandbox property: %v", params.Properties)
	}
	if bypass.Type != "BOOLEAN" {
		t.Errorf("BypassSandbox type = %q, want BOOLEAN", bypass.Type)
	}
	if !strings.Contains(bypass.Description, "Set to true to run outside the sandbox") {
		t.Errorf("BypassSandbox description is not the 1.4.6 text: %q", bypass.Description)
	}
}

func TestRunCommandDeclarationOmitsBypassSandboxWhenUnsandboxed(t *testing.T) {
	var decl ModelToolDecl
	for _, d := range ModelDeclarationsFor(false) {
		if d.Name == "run_command" {
			decl = d
		}
	}
	if decl.Name == "" {
		t.Fatal("no run_command declaration")
	}
	if strings.Contains(string(decl.Parameters), "BypassSandbox") {
		t.Fatalf("unsandboxed run_command declaration has BypassSandbox: %s", decl.Parameters)
	}
}

func TestInvokeSubagentDeclarationMatchesAGY159(t *testing.T) {
	var decl ModelToolDecl
	for _, d := range ModelDeclarations() {
		if d.Name == "invoke_subagent" {
			decl = d
		}
	}
	if strings.Contains(decl.Description, "Default the Model argument to 'inherit'") {
		t.Errorf("invoke_subagent description still contains redundant model default bullet")
	}
	if !strings.Contains(string(decl.Parameters), "Default to 'inherit' unless the user explicitly requests a different model") {
		t.Errorf("invoke_subagent parameters missing model default description")
	}
}

// 1.4.5 added an ExactTiming flag to the schedule declaration (【一手】, live
// 1.4.5 request body; the 1.4.4 capture does not have it).
func TestScheduleDeclarationCarriesExactTiming(t *testing.T) {
	var decl ModelToolDecl
	for _, d := range ModelDeclarations() {
		if d.Name == "schedule" {
			decl = d
		}
	}
	if decl.Name == "" {
		t.Fatal("no schedule declaration")
	}
	var params struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(decl.Parameters, &params); err != nil {
		t.Fatalf("parameters: %v", err)
	}
	exact, ok := params.Properties["ExactTiming"]
	if !ok {
		t.Fatalf("schedule declaration has no ExactTiming property: %v", params.Properties)
	}
	if exact.Type != "BOOLEAN" {
		t.Errorf("ExactTiming type = %q, want BOOLEAN", exact.Type)
	}
	if !strings.Contains(decl.Description, "Set ExactTiming only when a cron must fire at the exact wall-clock time without jitter.") {
		t.Errorf("schedule description is not the 1.4.5 text: %q", decl.Description)
	}
}

// The three reference-shaped calls that used to fail: read_file, write_file
// and edit_file. Their argument names are CamelCase and edit_file's halves are
// Target / Replacement, not the clone's oldString / newString.
func TestRuntimeCatalogExecutesReferenceFileTools(t *testing.T) {
	ws := t.TempDir()
	reg := RuntimeCatalog(ws)
	ctx := context.Background()

	if _, err := reg.Dispatch(ctx, "write_file", json.RawMessage(
		`{"Path":"note.txt","Content":"alpha\nbeta\n"}`)); err != nil {
		t.Fatalf("write_file: %v", err)
	}
	got, err := reg.Dispatch(ctx, "read_file", json.RawMessage(`{"Path":"note.txt"}`))
	if err != nil {
		t.Fatalf("read_file: %v", err)
	}
	if !strings.Contains(got, "Showing lines 1-2 of 2\n1: alpha\n2: beta") {
		t.Fatalf("read_file = %q", got)
	}
	if _, err := reg.Dispatch(ctx, "edit_file", json.RawMessage(
		`{"Path":"note.txt","Target":"beta","Replacement":"gamma"}`)); err != nil {
		t.Fatalf("edit_file: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(ws, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "alpha\ngamma\n" {
		t.Fatalf("edited content = %q", data)
	}

	// write_file's Append flag (1.4.4 declaration) must not truncate.
	if _, err := reg.Dispatch(ctx, "write_file", json.RawMessage(
		`{"Path":"note.txt","Content":"delta\n","Append":true}`)); err != nil {
		t.Fatalf("write_file append: %v", err)
	}
	data, err = os.ReadFile(filepath.Join(ws, "note.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "alpha\ngamma\ndelta\n" {
		t.Fatalf("appended content = %q", data)
	}
}

func TestRuntimeCatalogRunsReferenceCommand(t *testing.T) {
	reg := RuntimeCatalog(t.TempDir())
	out, err := reg.Dispatch(context.Background(), "run_command",
		json.RawMessage(`{"CommandLine":"printf hi","toolSummary":"print hi","WaitMsBeforeAsync":0}`))
	if err != nil {
		t.Fatalf("run_command: %v", err)
	}
	if !strings.Contains(out, "hi") {
		t.Fatalf("run_command output = %q", out)
	}
}

// RuntimeCatalog is a superset of Catalog: adding the 1.4.4 executors must not
// drop any of the 60 names print mode reports in init.tools.
func TestRuntimeCatalogKeepsCatalogue(t *testing.T) {
	reg := RuntimeCatalog(t.TempDir())
	for _, name := range []string{"view_file", "write_to_file", "replace_file_content", "read_file", "write_file", "edit_file", "update_steps"} {
		if _, ok := reg.Get(name); !ok {
			t.Errorf("missing %q", name)
		}
	}
	if got, want := len(reg.List()), 64; got != want {
		t.Fatalf("registry size = %d, want %d", got, want)
	}
}

// TestSchemaParamsCoercesProtoInts pins the PiG-side half of the protojson
// round trip. The captured declarations spell minItems/minLength as strings
// ("minItems":"2"); draft 2020-12 requires integers, and PiG's metaschema
// check rejects the whole tool otherwise ("got string, want integer"), which
// made send_message and define_subagent unusable.
func TestSchemaParamsCoercesProtoInts(t *testing.T) {
	schema := SchemaParams(json.RawMessage(`{"type":"OBJECT","minItems":"2","properties":{"Name":{"type":"STRING","minLength":"1"}}}`))
	if schema["type"] != "object" {
		t.Errorf("type = %v, want object", schema["type"])
	}
	if schema["minItems"] != 2 {
		t.Errorf("minItems = %#v, want the integer 2", schema["minItems"])
	}
	props, _ := schema["properties"].(map[string]any)
	name, _ := props["Name"].(map[string]any)
	if name["minLength"] != 1 {
		t.Errorf("minLength = %#v, want the integer 1", name["minLength"])
	}
	if name["type"] != "string" {
		t.Errorf("nested type = %v, want string", name["type"])
	}
}

// TestTheWireDeclarationCarriesTheNotificationTimeout is the 1.5.23 correction.
//
// Until this cycle the test here asserted the OPPOSITE: that the reference's
// default declaration does not carry NotificationTimeoutSeconds, so the clone
// must not either. 【一手】 a live 1.5.23 request body on 2026-12-03 carries it,
// with the same 386-byte description the executor's schema already had:
//
//	"NotificationTimeoutSeconds":{"type":"INTEGER","description":"Optional. If the
//	 command runs for longer than this duration (in seconds) …"}
//
// So the two halves are no longer apart — the declaration caught up with the
// schema — and the old assertion would now pin the clone to a stale wire.
func TestTheWireDeclarationCarriesTheNotificationTimeout(t *testing.T) {
	for _, decl := range ModelDeclarations() {
		if decl.Name != "run_command" {
			continue
		}
		if !strings.Contains(string(decl.Parameters), "NotificationTimeoutSeconds") {
			t.Fatal("the wire declaration is missing NotificationTimeoutSeconds, which the 1.5.23 capture carries")
		}
		return
	}
	t.Fatal("the wire declarations have no run_command")
}
