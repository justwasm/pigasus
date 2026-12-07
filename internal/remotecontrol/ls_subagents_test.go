package remotecontrol

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/dynamicpb"
)

type webSubagentRuntime struct {
	mu       sync.Mutex
	children []SubagentSession
	stopped  []string
}

func (r *webSubagentRuntime) SubagentSessions() []SubagentSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SubagentSession(nil), r.children...)
}
func (r *webSubagentRuntime) StopSubagent(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.children {
		if r.children[i].ConversationID == id {
			r.children[i].State = "stopped"
			r.stopped = append(r.stopped, id)
			return true
		}
	}
	return false
}

func newWebSubagentDispatcher(t *testing.T) (*Dispatcher, *webSubagentRuntime) {
	t.Helper()
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	runtime := &webSubagentRuntime{children: []SubagentSession{{ConversationID: "child", ParentID: "parent", RootID: "parent", TypeName: "research", Role: "Find evidence", State: "running", StartedAt: time.Now(), Steps: []map[string]any{lsUserInputStep("Inspect runtime"), lsPlannerResponseStep("first delta", "", 0)}}}}
	d, err := NewDispatcher(Config{Session: NewSessionState("test"), Subagents: runtime})
	if err != nil {
		t.Fatal(err)
	}
	return d, runtime
}

func TestWebSubagentListOpenAndStop(t *testing.T) {
	d, runtime := newWebSubagentDispatcher(t)
	for _, method := range []string{"JetboxSubscribeToSummaries", "GetAllCascadeTrajectories"} {
		raw, err := d.DispatchDirect(context.Background(), method, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			t.Fatal(err)
		}
		codec, err := lsproto.Shared()
		if err != nil {
			t.Fatal(err)
		}
		descriptor, ok := codec.OutputMessage(method)
		if !ok {
			t.Fatalf("no schema for %s", method)
		}
		if err := protojson.Unmarshal([]byte(raw), dynamicpb.NewMessage(descriptor)); err != nil {
			t.Fatalf("invalid %s payload: %v", method, err)
		}
		key := "updates"
		if method == "GetAllCascadeTrajectories" {
			key = "trajectorySummaries"
		}
		child := obj[key].(map[string]any)["child"].(map[string]any)
		metadata := child["trajectoryMetadata"].(map[string]any)
		if metadata["parentConversationId"] != "parent" {
			t.Fatalf("missing parent link: %s", raw)
		}
		if metadata["subagentSpec"].(map[string]any)["role"] != "Find evidence" {
			t.Fatalf("missing role: %s", raw)
		}
	}
	raw, err := d.DispatchDirect(context.Background(), "GetCascadeTrajectory", `{"cascadeId":"child"}`)
	if err != nil {
		t.Fatal(err)
	}
	var opened map[string]any
	_ = json.Unmarshal([]byte(raw), &opened)
	trajectory := opened["trajectory"].(map[string]any)
	if len(trajectory["steps"].([]any)) != 2 || trajectory["metadata"].(map[string]any)["parentConversationId"] != "parent" {
		t.Fatalf("wrong child transcript: %s", raw)
	}
	if _, err := d.DispatchDirect(context.Background(), "CancelCascadeInvocation", `{"cascadeId":"child","killBackgroundTasks":true}`); err != nil {
		t.Fatal(err)
	}
	if runtime.SubagentSessions()[0].State != "stopped" {
		t.Fatal("Stop did not reach child registry")
	}
	if _, ok := d.subagentSnapshot("child"); !ok {
		t.Fatal("stopped child transcript disappeared")
	}
	// A page request may create a local trajectory before the child reader opens.
	d.trajectories.Get("child")
	snap, ok := d.lsSnapshotByTrajectory("traj-child")
	if !ok || len(snap.Steps) != 2 {
		t.Fatal("page request masked runtime child transcript")
	}
	if _, ok := d.subagentSnapshot("unknown"); ok {
		t.Fatal("invented unknown child")
	}
}

func TestWebSubagentStateSubscriptionChanges(t *testing.T) {
	d, runtime := newWebSubagentDispatcher(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	frames := 0
	handled, err := d.streamAgentStateUpdates(ctx, `{"conversationId":"child"}`, func(raw json.RawMessage) error {
		frames++
		var frame map[string]any
		if err := json.Unmarshal(raw, &frame); err != nil {
			return err
		}
		codec, err := lsproto.Shared()
		if err != nil {
			return err
		}
		descriptor, ok := codec.OutputMessage("StreamAgentStateUpdates")
		if !ok {
			t.Fatal("missing stream schema")
		}
		if err := protojson.Unmarshal(raw, dynamicpb.NewMessage(descriptor)); err != nil {
			t.Fatalf("invalid child state frame: %v: %s", err, raw)
		}
		update := frame["update"].(map[string]any)
		if update["mainTrajectoryUpdate"].(map[string]any)["metadata"].(map[string]any)["parentConversationId"] != "parent" {
			t.Fatalf("stream lost parent metadata: %s", raw)
		}
		if update["conversationId"] != "child" {
			t.Fatalf("wrong conversation: %s", raw)
		}
		if frames == 1 {
			runtime.mu.Lock()
			runtime.children[0].Steps = []map[string]any{lsUserInputStep("Inspect runtime"), lsPlannerResponseStep("final answer", "", 0)}
			runtime.children[0].State = "idle"
			runtime.mu.Unlock()
		} else {
			if update["fullyIdle"] != true {
				t.Fatalf("child never became idle: %s", raw)
			}
			cancel()
		}
		return nil
	})
	if !handled || err != nil || frames != 2 {
		t.Fatalf("handled=%v err=%v frames=%d", handled, err, frames)
	}
}

func TestWebSubagentForceStopTree(t *testing.T) {
	d, runtime := newWebSubagentDispatcher(t)
	runtime.children = append(runtime.children, SubagentSession{ConversationID: "grandchild", ParentID: "child", RootID: "parent", TypeName: "self", State: "running"})
	raw, err := d.DispatchDirect(context.Background(), "ForceStopCascadeTree", `{"conversationId":"parent"}`)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		IDs []string `json:"stoppedConversationIds"`
	}
	if err := json.Unmarshal([]byte(raw), &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.IDs) != 2 || answer.IDs[0] != "grandchild" || answer.IDs[1] != "child" {
		t.Fatalf("stopped tree=%s", raw)
	}
	for _, child := range runtime.SubagentSessions() {
		if child.State != "stopped" {
			t.Fatalf("child still running: %s", child.ConversationID)
		}
	}
}

func TestWebSubagentSummarySubscriptionChanges(t *testing.T) {
	d, runtime := newWebSubagentDispatcher(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	frames := 0
	_, err := d.streamJetboxSubscribeToSummaries(ctx, `{}`, func(raw json.RawMessage) error {
		frames++
		var frame struct {
			Updates map[string]struct {
				Status string `json:"status"`
			} `json:"updates"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			return err
		}
		if frames == 1 {
			runtime.StopSubagent("child")
		} else {
			if frame.Updates["child"].Status != "CASCADE_RUN_STATUS_IDLE" {
				t.Fatalf("stopped child still running: %s", raw)
			}
			cancel()
		}
		return nil
	})
	if err != nil || frames != 2 {
		t.Fatalf("frames=%d err=%v", frames, err)
	}
}

// summaryCountingRuntime detects detail enumeration reentered from the sidebar.
type summaryCountingRuntime struct {
	calls    int
	children []SubagentSession
}

func (r *summaryCountingRuntime) SubagentSessions() []SubagentSession {
	r.calls++
	return r.children
}
func (r *summaryCountingRuntime) StopSubagent(string) bool { return false }

// TestSummarySubscriptionEnumeratesChildrenOnce keeps orphan history from blocking the first frame.
func TestSummarySubscriptionEnumeratesChildrenOnce(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	runtime := &summaryCountingRuntime{children: []SubagentSession{
		{ConversationID: "orphan-a", ParentID: "missing", State: "stopped"},
		{ConversationID: "orphan-b", ParentID: "missing", State: "stopped"},
		{ConversationID: "live-child", ParentID: "live-parent", State: "running"},
	}}
	d, err := NewDispatcher(Config{Session: NewSessionState("test"), Subagents: runtime})
	if err != nil {
		t.Fatal(err)
	}
	d.trajectories.Get("live-parent").Append(lsUserInputStep("Live parent"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err = d.DispatchStream(ctx, "JetboxSubscribeToSummaries", "{}", func(raw json.RawMessage) error {
		var frame struct {
			Updates map[string]struct {
				HasRunningSubagents bool `json:"hasRunningSubagents"`
			} `json:"updates"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}
		if !frame.Updates["live-parent"].HasRunningSubagents {
			t.Fatalf("live parent state missing: %s", raw)
		}
		if _, exists := frame.Updates["missing"]; exists {
			t.Fatal("invented orphan parent")
		}
		cancel()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if runtime.calls != 1 {
		t.Fatalf("summary frame enumerated child history %d times, want once", runtime.calls)
	}
	if d.trajectories.Lookup("missing") != nil {
		t.Fatal("hydrated unknown parent")
	}
}

// lightweightSummaryRuntime fails if the sidebar requests detailed transcripts.
type lightweightSummaryRuntime struct{ summaryCountingRuntime }

func (r *lightweightSummaryRuntime) SubagentSessions() []SubagentSession {
	panic("sidebar requested full child transcripts")
}
func (r *lightweightSummaryRuntime) SubagentSummaries() []SubagentSession {
	return r.summaryCountingRuntime.SubagentSessions()
}

// TestSummarySubscriptionUsesMetadataReader checks serialized summary fields from the lightweight seam.
func TestSummarySubscriptionUsesMetadataReader(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	runtime := &lightweightSummaryRuntime{summaryCountingRuntime{children: []SubagentSession{{
		ConversationID: "child", ParentID: "parent", Role: "Inspect", StepCount: 42, State: "running",
	}}}}
	d, err := NewDispatcher(Config{Session: NewSessionState("test"), Subagents: runtime})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := d.DispatchDirect(context.Background(), "JetboxSubscribeToSummaries", "{}")
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Updates map[string]struct {
			StepCount    int    `json:"stepCount"`
			Summary      string `json:"summary"`
			NotFullyIdle bool   `json:"notFullyIdle"`
		} `json:"updates"`
	}
	if err := json.Unmarshal([]byte(raw), &frame); err != nil {
		t.Fatal(err)
	}
	child := frame.Updates["child"]
	if child.StepCount != 42 || child.Summary != "Inspect" || !child.NotFullyIdle || runtime.calls != 1 {
		t.Fatalf("incorrect lightweight summary: %s (calls=%d)", raw, runtime.calls)
	}
}
