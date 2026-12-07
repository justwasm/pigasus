package lsproto

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// newTestCodec builds a codec and fails the test if the embedded
// descriptor set does not load.
func newTestCodec(t *testing.T) *Codec {
	t.Helper()
	c, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// TestEmbeddedSchemaMatchesActiveExtraction prevents silent baseline drift.
func TestEmbeddedSchemaMatchesActiveExtraction(t *testing.T) {
	active, err := os.ReadFile("../out/ide-language-server/protos/frontend.protoset")
	if err != nil {
		t.Fatalf("read active frontend descriptor: %v", err)
	}
	if !bytes.Equal(protoset, active) {
		t.Fatal("embedded schema differs from the active App frontend extraction")
	}
}

// TestRPCInventoryMatchesEmbeddedSchema keeps the versioned signature fixture live.
func TestRPCInventoryMatchesEmbeddedSchema(t *testing.T) {
	c := newTestCodec(t)
	data, err := os.ReadFile("../internal/remotecontrol/testdata/language_server_rpcs_2.38.0.txt")
	if err != nil {
		t.Fatalf("read RPC inventory: %v", err)
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			t.Fatalf("invalid inventory row: %q", line)
		}
		name := fields[0]
		if seen[name] {
			t.Fatalf("duplicate inventory method: %s", name)
		}
		seen[name] = true
		method, ok := c.methods[name]
		if !ok {
			t.Errorf("inventory method %s is absent from embedded schema", name)
			continue
		}
		if fields[1] != "."+string(method.Input().FullName()) || fields[2] != "."+string(method.Output().FullName()) {
			t.Errorf("inventory signature differs from embedded schema: %s", line)
		}
	}
	if len(seen) != c.MethodCount() {
		t.Errorf("inventory has %d methods, schema has %d", len(seen), c.MethodCount())
	}
}

// TestServiceMethodCount pins the size of the surface the web UI speaks.
//
// 【一手】 App 2.38.0 declares 378 RPCs: 13 added and 5 removed from
// 2.36.0's 370. The 2.36.0 history below describes the previous reshuffle.
// Antigravity 2.36.0 was down from 378 at 2.34.0. That is a NET figure over a
// large reshuffle, measured by diffing the two descriptor sets:
//
//	added   43 methods, almost all of them agent/remote-agent surface
//	        (CreateRemoteAgent, ListRemoteAgents, WatchAgentRemoteSession,
//	        ListAgentSidecars, ManageConversationSidecar, …)
//	removed 51 methods, of which only 7 moved to ApiServerService
//	        (GetMcpServerTemplates, GetTeamOrganizationalControls,
//	        GetTranscription, RecordChatPanelSession, RecordEvent,
//	        RecordSearchDocOpen, RecordSearchResultsView). The other 44 are
//	        GONE from the descriptor closure entirely — the onboarding,
//	        experiment, recording, replay and browser-whitelist families.
//
// None of the removed RPCs is called by this clone (checked by name across
// the tree), so the drop is a contract change to record, not a breakage.
func TestServiceMethodCount(t *testing.T) {
	c := newTestCodec(t)
	if got := c.MethodCount(); got != 378 {
		t.Fatalf("MethodCount = %d, want 378", got)
	}
	// Check new methods across releases:
	for _, m := range []string{
		"GetMarketplaceFeatured", "CallMcpAppTool", "WarmUpEnvironment",
		"SetPluginAuthAccountLabel", "GetVoiceCallDebug", "ListBackgroundTasks",
		"DeleteAllUserData", "GetGitHubPullRequests", "GetGoogleChatLinkInfo",
		"GetPermissionSettings", "GetUserDataDeletionStatus",
		"RunTrigger", "UpdatePermissionSettings",
		"FetchSandboxPort", "GetDefinition", "GetReferences", "StartMcpOAuthSignIn",
		"CancelLogin", "GetLoginSession", "GetOnboardingPersonas",
		"SearchGcpProjects", "SubmitLoginAuthCode", "SwitchLoginToAuthCode",
		"CloneGitHubRepo", "GetHubOAuthAccessToken", "GetProjectTrustStatus",
		"IncludeBundleMember", "SetWorkspaceTrust",
		// New at Antigravity 2.36.0 (the agent/remote-agent surface):
		"CreateRemoteAgent", "ListRemoteAgents", "ListRemoteAgentIdentities",
		"WatchAgentRemoteSession", "CreateAgentRemoteSession",
		"ListAgentRemoteSessions", "ListAgentSidecars",
		"ManageConversationSidecar", "ListAvailableModels",
		// New at App 2.38.0; presence asserts the schema, not implementation.
		"DeleteRemoteUserCredential", "GetAgentRemoteSession",
		"GetAgentRemoteSessionAttachment", "GetChatskiNotificationCount",
		"GetGeminiApiKeyStatus", "GetRemoteUserCredentialsConfig",
		"ListAgentParticipants", "ListRemoteUserCredentials",
		"PreviewAgentRemoteTopicRoute", "SaveRemoteUserCredential",
		"SetGeminiApiKey", "StreamModelResponse", "UploadAgentRemoteSessionAttachment",
	} {
		if !c.HasMethod(m) {
			t.Errorf("expected method %s to exist", m)
		}
	}
	// Check removed methods:
	for _, m := range []string{
		"GetResolvedCascadeConfig", "GetWorkspaceGitHubPullRequests",
		// Removed at App 2.38.0.
		"DeleteCascadeMemory", "GetAllCustomAgentConfigs", "GetCascadeMemories",
		"SendAllQueuedMessages", "SendStepsToBackground",
		// Removed at 2.36.0 and NOT relocated anywhere in the closure.
		"AcceptTermsOfService", "SkipOnboarding", "ResetOnboarding",
		"GetUserMemories", "GetUserTrajectory", "WellSupportedLanguages",
		"StartScreenRecording", "SaveScreenRecording", "RecordLints",
		"ImportFromCursor", "LoginWithBrowser", "MigrateApiKey",
		"AddToBrowserWhitelist", "GetBrowserWhitelistFilePath",
		"SetBaseExperiments", "UpdateDevExperiments", "GetUnleashData",
		"StreamCascadePanelReactiveUpdates", "UpdateCascadeMemory",
	} {
		if c.HasMethod(m) {
			t.Errorf("%s should be absent from the current descriptor", m)
		}
	}
	// The seven that MOVED to ApiServerService rather than vanishing are
	// reached through a different service, and HasMethod is
	// LanguageServerService-scoped, so they must now be ABSENT here. The move
	// itself was verified against the descriptor set (see this test's
	// comment); what this loop pins is that a future bump re-adding one to
	// LanguageServerService does not go unnoticed.
	for _, m := range []string{
		"GetMcpServerTemplates", "GetTeamOrganizationalControls",
		"GetTranscription", "RecordChatPanelSession", "RecordEvent",
		"RecordSearchDocOpen", "RecordSearchResultsView",
	} {
		if c.HasMethod(m) {
			t.Errorf("%s moved to ApiServerService at 2.36.0 and must not be on LanguageServerService", m)
		}
	}
}

// TestSharedIsCached checks that the process-wide codec is built once.
func TestSharedIsCached(t *testing.T) {
	a, err := Shared()
	if err != nil {
		t.Fatalf("Shared: %v", err)
	}
	b, err := Shared()
	if err != nil {
		t.Fatalf("Shared: %v", err)
	}
	if a != b {
		t.Fatal("Shared returned two different codecs")
	}
}

// TestDecodeRequest covers the inbound direction: a binary protobuf
// body becomes the proto-JSON the dispatcher expects.
func TestDecodeRequest(t *testing.T) {
	c := newTestCodec(t)
	md, ok := c.InputMessage("GetStatus")
	if !ok {
		t.Fatal("GetStatus is not in the descriptor set")
	}
	msg := dynamicpb.NewMessage(md)
	metaFd := md.Fields().ByName("metadata")
	msg.Set(metaFd, protoreflect.ValueOfMessage(dynamicpb.NewMessage(metaFd.Message())))
	body, err := proto.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	out, err := c.DecodeRequest("GetStatus", body)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, out)
	}
	if _, ok := got["metadata"]; !ok {
		t.Fatalf("decoded request has no metadata key: %s", out)
	}
}

// TestDecodeEmptyRequest checks that a body-less Connect request — the
// shape of GetMendelFlags — decodes to an empty object.
func TestDecodeEmptyRequest(t *testing.T) {
	c := newTestCodec(t)
	out, err := c.DecodeRequest("GetMendelFlags", nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if string(out) != "{}" {
		t.Fatalf("DecodeRequest = %s, want {}", out)
	}
}

// TestEncodeResponse covers the outbound direction: the dispatcher's
// proto-JSON answer becomes a binary protobuf body.
func TestEncodeResponse(t *testing.T) {
	c := newTestCodec(t)
	answer := `{"webrtcMeshReady":true,"experimentConfig":{"experiments":[{"key":"a"}]}}`
	body, err := c.EncodeResponse("GetMendelFlags", []byte(answer))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if len(body) == 0 {
		t.Fatal("EncodeResponse produced an empty body")
	}
	round, err := c.DecodeResponse("GetMendelFlags", body)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(round, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, round)
	}
	if got["webrtcMeshReady"] != true {
		t.Fatalf("webrtcMeshReady = %v, want true (%s)", got["webrtcMeshReady"], round)
	}
}

// TestEncodeDropsUnknownFields checks the lenient path: a key the
// schema does not know is dropped, the known fields survive.
func TestEncodeDropsUnknownFields(t *testing.T) {
	c := newTestCodec(t)
	answer := `{"webrtcMeshReady":true,"bogusKey":123}`
	body, err := c.EncodeResponse("GetMendelFlags", []byte(answer))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	round, err := c.DecodeResponse("GetMendelFlags", body)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(round, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, round)
	}
	if _, ok := got["bogusKey"]; ok {
		t.Fatalf("unknown key survived: %s", round)
	}
	if got["webrtcMeshReady"] != true {
		t.Fatalf("webrtcMeshReady = %v, want true (%s)", got["webrtcMeshReady"], round)
	}
}

// TestEncodeDropsBadField checks that a field whose JSON type does
// not fit the schema is dropped without taking the message with it.
func TestEncodeDropsBadField(t *testing.T) {
	c := newTestCodec(t)
	answer := `{"webrtcMeshReady":"yes"}`
	body, err := c.EncodeResponse("GetMendelFlags", []byte(answer))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	round, err := c.DecodeResponse("GetMendelFlags", body)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(round, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, round)
	}
	if _, ok := got["webrtcMeshReady"]; ok {
		t.Fatalf("bad field survived: %s", round)
	}
}

// TestEncodeAcceptsBothSpellings checks that a dispatcher answer may
// use either the JSON name or the protobuf name.
func TestEncodeAcceptsBothSpellings(t *testing.T) {
	c := newTestCodec(t)
	body, err := c.EncodeResponse("GetMendelFlags", []byte(`{"webrtc_mesh_ready":true}`))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	round, err := c.DecodeResponse("GetMendelFlags", body)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(round, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, round)
	}
	if got["webrtcMeshReady"] != true {
		t.Fatalf("webrtcMeshReady = %v, want true (%s)", got["webrtcMeshReady"], round)
	}
}

// TestEncodeServerConfiguration covers the nested message the web UI
// fetches first.
func TestEncodeServerConfiguration(t *testing.T) {
	c := newTestCodec(t)
	answer := `{"config":{"devMode":true,"standalone":true,"workspaceId":"ws-1","maxNumTrackedWorkspaces":7}}`
	body, err := c.EncodeResponse("GetServerConfiguration", []byte(answer))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	round, err := c.DecodeResponse("GetServerConfiguration", body)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got struct {
		Config struct {
			DevMode                 bool   `json:"devMode"`
			Standalone              bool   `json:"standalone"`
			WorkspaceID             string `json:"workspaceId"`
			MaxNumTrackedWorkspaces int32  `json:"maxNumTrackedWorkspaces"`
		} `json:"config"`
	}
	if err := json.Unmarshal(round, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, round)
	}
	if !got.Config.DevMode || !got.Config.Standalone {
		t.Fatalf("config = %+v, want devMode and standalone set", got.Config)
	}
	if got.Config.WorkspaceID != "ws-1" {
		t.Fatalf("workspaceId = %q, want ws-1", got.Config.WorkspaceID)
	}
	if got.Config.MaxNumTrackedWorkspaces != 7 {
		t.Fatalf("maxNumTrackedWorkspaces = %d, want 7", got.Config.MaxNumTrackedWorkspaces)
	}
}

// TestEncodeEmptyListIsSafe is a regression test: assigning an unset
// list to a dynamic message panics ("assigning invalid type
// dynamicpb.emptyList"), and the panic used to take the whole daemon
// down from the tunnel's goroutine.
func TestEncodeEmptyListIsSafe(t *testing.T) {
	c := newTestCodec(t)
	body, err := c.EncodeResponse("ListProjects", []byte(`{"projectIds":[]}`))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	round, err := c.DecodeResponse("ListProjects", body)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(round, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, round)
	}
}

// TestEncodeEmptyListOfMessages is the same regression with a repeated
// *message* field, which is the shape the panic was reported on.
func TestEncodeEmptyListOfMessages(t *testing.T) {
	c := newTestCodec(t)
	body, err := c.EncodeResponse("SubscribeToPlugins", []byte(`{"plugins":[]}`))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if _, err := c.DecodeResponse("SubscribeToPlugins", body); err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
}

// TestEncodeNonEmptyListKeepsItsElements checks that a populated
// repeated field still survives the copy.
func TestEncodeNonEmptyListKeepsItsElements(t *testing.T) {
	c := newTestCodec(t)
	body, err := c.EncodeResponse("ListProjects", []byte(`{"projectIds":["a","b"]}`))
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	round, err := c.DecodeResponse("ListProjects", body)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	var got struct {
		ProjectIDs []string `json:"projectIds"`
	}
	if err := json.Unmarshal(round, &got); err != nil {
		t.Fatalf("decode json: %v (%s)", err, round)
	}
	if len(got.ProjectIDs) != 2 || got.ProjectIDs[0] != "a" {
		t.Fatalf("projectIds = %v, want [a b]", got.ProjectIDs)
	}
}

// TestUnknownMethod checks that an unknown method is an error rather
// than a silent empty message.
func TestUnknownMethod(t *testing.T) {
	c := newTestCodec(t)
	if c.HasMethod("NoSuchMethod") {
		t.Fatal("HasMethod(NoSuchMethod) = true")
	}
	if _, err := c.EncodeResponse("NoSuchMethod", []byte(`{}`)); err == nil {
		t.Fatal("EncodeResponse on an unknown method returned no error")
	}
	if _, err := c.DecodeRequest("NoSuchMethod", nil); err == nil {
		t.Fatal("DecodeRequest on an unknown method returned no error")
	}
}

// TestOutputMessageIsCallable checks that a method's output type
// resolves — the schema closure is complete.
func TestOutputMessageIsCallable(t *testing.T) {
	c := newTestCodec(t)
	md, ok := c.OutputMessage("HandleStreamingCommand")
	if !ok {
		t.Skip("HandleStreamingCommand is not in the descriptor set")
	}
	if md.FullName() == "" {
		t.Fatal("output message has no name")
	}
	var _ protoreflect.MessageDescriptor = md
}

func TestStreamTerminalOutputCodec(t *testing.T) {
	c := newTestCodec(t)

	// Test title frame
	titleJSON := `{"title":"bash"}`
	bTitle, err := c.EncodeResponse("StreamTerminalOutput", []byte(titleJSON))
	if err != nil {
		t.Fatalf("Encode title failed: %v", err)
	}
	t.Logf("bTitle len=%d: %x", len(bTitle), bTitle)

	// Test output frame
	outJSON := `{"output":"aGVsbG8=","isScrollback":true}`
	bOut, err := c.EncodeResponse("StreamTerminalOutput", []byte(outJSON))
	if err != nil {
		t.Fatalf("Encode output failed: %v", err)
	}
	t.Logf("bOut len=%d: %x", len(bOut), bOut)

	// Test exitCode frame
	exitJSON := `{"exitCode":0}`
	bExit, err := c.EncodeResponse("StreamTerminalOutput", []byte(exitJSON))
	if err != nil {
		t.Fatalf("Encode exitCode failed: %v", err)
	}
	t.Logf("bExit len=%d: %x", len(bExit), bExit)

	// Decode back
	decTitle, err := c.DecodeResponse("StreamTerminalOutput", bTitle)
	if err != nil {
		t.Fatalf("DecodeResponse title failed: %v", err)
	}
	t.Logf("decTitle: %s", string(decTitle))

	decOut, err := c.DecodeResponse("StreamTerminalOutput", bOut)
	if err != nil {
		t.Fatalf("DecodeResponse output failed: %v", err)
	}
	t.Logf("decOut: %s", string(decOut))

	decExit, err := c.DecodeResponse("StreamTerminalOutput", bExit)
	if err != nil {
		t.Fatalf("DecodeResponse exit failed: %v", err)
	}
	t.Logf("decExit: %s", string(decExit))

	// Test CreateTerminal response
	createJSON := `{"terminal":{"terminalId":"term-1","pid":1234,"title":"bash","createdAt":"2026-10-30T12:00:00Z"}}`
	bCreate, err := c.EncodeResponse("CreateTerminal", []byte(createJSON))
	if err != nil {
		t.Fatalf("Encode CreateTerminal failed: %v", err)
	}
	decCreate, err := c.DecodeResponse("CreateTerminal", bCreate)
	if err != nil {
		t.Fatalf("Decode CreateTerminal failed: %v", err)
	}
	t.Logf("decCreate: %s", string(decCreate))

	// Test StreamTerminalOutput request decode
	inMsg, ok := c.InputMessage("StreamTerminalOutput")
	if !ok {
		t.Fatalf("InputMessage(StreamTerminalOutput) not found")
	}
	t.Logf("StreamTerminalOutput input msg: %s", inMsg.FullName())
	for i := 0; i < inMsg.Fields().Len(); i++ {
		fd := inMsg.Fields().Get(i)
		t.Logf("  field %d: %s (%s, json_name=%s)", fd.Number(), fd.Name(), fd.Kind(), fd.JSONName())
	}

	dynReq := dynamicpb.NewMessage(inMsg)
	dynReq.Set(inMsg.Fields().ByName("terminal_id"), protoreflect.ValueOfString("term-1234"))
	bReq, err := proto.Marshal(dynReq)
	if err != nil {
		t.Fatalf("Marshal dynReq failed: %v", err)
	}
	decReq, err := c.DecodeRequest("StreamTerminalOutput", bReq)
	if err != nil {
		t.Fatalf("DecodeRequest failed: %v", err)
	}
	t.Logf("decReq: %s", string(decReq))
}
