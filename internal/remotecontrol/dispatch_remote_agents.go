package remotecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/justwasm/pigasus/internal/remotecontrol/rpc"
	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// remoteAgentMethods explicitly identifies the cloud agent surface that must
// never fall through to fabricated local default responses.
var remoteAgentMethods = newRemoteAgentMethods()

// newRemoteAgentMethods indexes the verified agent lifecycle/session surface.
func newRemoteAgentMethods() map[string]string {
	names := []string{
		"ListRemoteAgents", "CreateRemoteAgent", "ListRemoteAgentIdentities",
		"GetAgent", "GetAgentConfig", "UpdateAgent", "UpdateAgentConfig",
		"DisableAgent", "EnableAgent", "DeleteAgent", "GetOperation",
		"SyncAgentEnvironment", "ListAgentWorkspacePermissions", "SetAgentWorkspacePermissions",
		"ListAgentRemoteSessions", "GetAgentRemoteSession", "ListAgentParticipants",
		"PreviewAgentRemoteTopicRoute", "CreateAgentRemoteSession", "UpdateAgentRemoteSession",
		"UpdateAgentRemoteSessionViewerState", "ListAgentRemoteSessionMessages",
		"SearchAgentRemoteSessionMessages", "AppendAgentRemoteSessionMessage",
		"SetAgentRemoteSessionMessageReaction", "UploadAgentRemoteSessionAttachment",
		"GetAgentRemoteSessionAttachment", "WatchAgentRemoteSession", "ReadAgentFile",
		"ListAgentCoordinationMessages", "ListAgentConversations", "ListAgentSidecars",
		"ListAgentBlueprints", "ListAgentFiles",
	}
	methods := make(map[string]string, len(names)*2)
	for _, name := range names {
		methods[name] = name
		methods[strings.ToLower(name[:1])+name[1:]] = name
	}
	return methods
}

// routeRemoteAgentMethods validates protocol shape without replacing remote
// agents with local subagents. Production forwarding belongs to the existing
// explicitly configured reference-backend mode. Status choices here
// are local fail-closed contracts, not recovered upstream error-message parity.
func (d *Dispatcher) routeRemoteAgentMethods(ctx context.Context, method string, params json.RawMessage) (any, *rpc.ErrorBody, bool) {
	canonical, ok := remoteAgentMethods[method]
	if !ok {
		return nil, nil, false
	}
	codec, err := lsproto.Shared()
	if err != nil {
		return nil, rpc.InternalError(err.Error()), true
	}
	input, ok := codec.InputMessage(canonical)
	if !ok {
		return nil, remoteAgentStatus(12, "Remote agent method is not in the installed schema"), true
	}
	if len(strings.TrimSpace(string(params))) == 0 {
		params = json.RawMessage(`{}`)
	}
	if err := validateRemoteAgentJSON(input, params); err != nil {
		return nil, rpc.InvalidParams(err.Error()), true
	}
	if err := ctx.Err(); err != nil {
		return nil, remoteAgentError(err), true
	}
	if codec.IsServerStreaming(canonical) {
		return nil, remoteAgentStatus(12, "Remote agent streaming backend is not implemented"), true
	}
	return nil, remoteAgentStatus(12, "Remote agent backend is not implemented locally; use an explicitly configured reference backend"), true
}

// validateRemoteAgentJSON checks strict protobuf JSON types. Proto3 does not
// imply business-level required fields.
func validateRemoteAgentJSON(md protoreflect.MessageDescriptor, raw []byte) error {
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		return errors.New("expected a JSON object")
	}
	return protojson.Unmarshal(raw, dynamicpb.NewMessage(md))
}

// remoteAgentStatus attaches a transport-readable gRPC status to a local error.
func remoteAgentStatus(status int, message string) *rpc.ErrorBody {
	return &rpc.ErrorBody{Code: -32603, Message: message, Status: status}
}

// remoteAgentError maps context failures without implying local agent support.
func remoteAgentError(err error) *rpc.ErrorBody {
	var body *rpc.ErrorBody
	if errors.As(err, &body) {
		return body
	}
	if errors.Is(err, context.Canceled) {
		return remoteAgentStatus(1, err.Error())
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return remoteAgentStatus(4, err.Error())
	}
	return rpc.InternalError(err.Error())
}
