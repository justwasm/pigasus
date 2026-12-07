package remotecontrol

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/justwasm/pigasus/internal/app/session/convstore"
	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/dynamicpb"
)

// TestLSWorkspaceReachesReviewSubscription verifies metadata on the actual state stream and reads.
func TestLSWorkspaceReachesReviewSubscription(t *testing.T) {
	d, repo := reviewFixture(t)
	d.trajectories.Get("review").Append(lsUserInputStep("Inspect changes"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := false
	_, err := d.DispatchStream(ctx, "StreamAgentStateUpdates", `{"conversationId":"review"}`, func(raw json.RawMessage) error {
		codec, err := lsproto.Shared()
		if err != nil {
			t.Fatal(err)
		}
		md, _ := codec.OutputMessage("StreamAgentStateUpdates")
		if err := protojson.Unmarshal(raw, dynamicpb.NewMessage(md)); err != nil {
			t.Fatalf("workspace state wire: %v: %s", err, raw)
		}
		var frame struct {
			Update struct {
				Main struct {
					Metadata struct {
						WorkspaceURIs []string `json:"workspaceUris"`
					} `json:"metadata"`
				} `json:"mainTrajectoryUpdate"`
			} `json:"update"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(frame.Update.Main.Metadata.WorkspaceURIs, []string{lsReviewURI(repo)}) {
			t.Fatalf("Review cannot subscribe without workspace metadata: %s", raw)
		}
		seen = true
		cancel()
		return nil
	})
	if err != nil || !seen {
		t.Fatalf("stream seen=%v err=%v", seen, err)
	}
	for _, snap := range d.lsSnapshots() {
		if !reflect.DeepEqual(snap.Metadata["workspaceUris"], []string{lsReviewURI(repo)}) {
			t.Fatal(snap.Metadata)
		}
	}
	snap, ok := d.lsSnapshot("review")
	if !ok || !reflect.DeepEqual(snap.Metadata["workspaceUris"], []string{lsReviewURI(repo)}) {
		t.Fatal(snap.Metadata)
	}
}

// TestLSWorkspacePreservesChildMetadata prevents replacing a child's isolated workspace with its parent.
func TestLSWorkspacePreservesChildMetadata(t *testing.T) {
	d, _ := reviewFixture(t)
	metadata := map[string]any{"workspaceUris": []string{"file:///child"}, "parentConversationId": "parent"}
	snap := d.lsWorkspaceSnapshot(lsSnapshot{Metadata: metadata})
	if !reflect.DeepEqual(snap.Metadata, metadata) {
		t.Fatal(snap.Metadata)
	}
}

// TestLSWorkspaceSummaryPreservesMetadata covers the workspace selector used by Review.
func TestLSWorkspaceSummaryPreservesMetadata(t *testing.T) {
	d, repo := reviewFixture(t)
	raw := d.lsSummaryWorkspace(json.RawMessage(`{"summary":"Review","trajectoryMetadata":{"projectId":"project"},"annotations":{"archived":true}}`))
	var summary map[string]any
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatal(err)
	}
	metadata := summary["trajectoryMetadata"].(map[string]any)
	if metadata["projectId"] != "project" || !reflect.DeepEqual(metadata["workspaceUris"], []any{lsReviewURI(repo)}) || summary["annotations"].(map[string]any)["archived"] != true {
		t.Fatalf("summary metadata lost: %s", raw)
	}
	for _, input := range []string{
		`{"trajectoryMetadata":{"workspaceUris":["file:///historical"]}}`,
		`{"workspaces":[{"workspaceFolderAbsoluteUri":"file:///historical"}]}`,
		`null`, `invalid`,
	} {
		if got := d.lsSummaryWorkspace(json.RawMessage(input)); string(got) != input {
			t.Fatalf("rewrote existing/invalid workspace: %s", got)
		}
	}
}

// TestLSChildConversationMetadataKeepsWorkspace verifies the direct metadata endpoint.
func TestLSChildConversationMetadataKeepsWorkspace(t *testing.T) {
	d, runtime := newWebSubagentDispatcher(t)
	runtime.children[0].WorkspaceURI = "file:///isolated-child"
	result := reviewCall(t, d, "GetConversationMetadata", map[string]any{"conversationId": "child"})
	metadata := result["metadata"].(map[string]any)
	if metadata["parentConversationId"] != "parent" || !reflect.DeepEqual(metadata["workspaceUris"], []any{"file:///isolated-child"}) {
		t.Fatalf("child metadata replaced: %#v", result)
	}
}

// TestLSWorkspaceSummaryStreamEnrichesOnlyLoadedConversations verifies the browser's subscription wire.
func TestLSWorkspaceSummaryStreamEnrichesOnlyLoadedConversations(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	d, repo := reviewFixture(t)
	for _, id := range []string{"loaded", "historical"} {
		if err := convstore.SaveConversation(id, "", []convstore.Step{{Type: convstore.StepUserInput, Text: "Review", Status: 3}}); err != nil {
			t.Fatal(err)
		}
		if err := convstore.WriteSummaryRow(convstore.SummaryRow{ConversationID: id, Title: id, ProjectID: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	d.trajectories.Get("loaded").Append(lsUserInputStep("Review"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := false
	_, err := d.DispatchStream(ctx, "JetboxSubscribeToSummaries", `{}`, func(raw json.RawMessage) error {
		codec, err := lsproto.Shared()
		if err != nil {
			t.Fatal(err)
		}
		md, _ := codec.OutputMessage("JetboxSubscribeToSummaries")
		if err := protojson.Unmarshal(raw, dynamicpb.NewMessage(md)); err != nil {
			t.Fatalf("summary wire: %v: %s", err, raw)
		}
		var frame struct {
			Updates map[string]struct {
				Metadata struct {
					ProjectID     string   `json:"projectId"`
					WorkspaceURIs []string `json:"workspaceUris"`
				} `json:"trajectoryMetadata"`
			} `json:"updates"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}
		if got := frame.Updates["loaded"].Metadata; got.ProjectID != "project" || !reflect.DeepEqual(got.WorkspaceURIs, []string{lsReviewURI(repo)}) {
			t.Fatalf("loaded summary: %s", raw)
		}
		if len(frame.Updates["historical"].Metadata.WorkspaceURIs) != 0 {
			t.Fatalf("historical workspace fabricated: %s", raw)
		}
		seen = true
		cancel()
		return nil
	})
	if err != nil || !seen {
		t.Fatalf("seen=%v err=%v", seen, err)
	}
}
