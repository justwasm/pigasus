// trajectory_interaction_wire_test.go — the answer's wire shape, and the key it
// names the prompt by.
//
// Two separate defects met in the middle of a permission prompt:
//
//   - `PendingInteraction.ID` was filled from `interactionId`, a field the
//     reference's schema does not have — `RequestedInteraction` and
//     `gemini_coder.Step` both carry no id. So the id was always empty, and
//     `AnswerInteraction` refused to send anything ("answer needs an
//     interaction id"): the client could see the prompt and never answer it.
//   - the request body was the legacy dashboard's (`cascade_id`,
//     `interaction_id`, `response`). The host's IDE decoder reads `cascadeId`
//     and an `interaction` object, so it saw no cascade and answered `{}`
//     without resolving anything.
package remotesession

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// recordingConn is a Conn whose transport records the request body instead of
// reaching a host.
func recordingConn(t *testing.T) (*Conn, *map[string]any) {
	t.Helper()
	captured := map[string]any{}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &captured)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{}`)),
			Header:     make(http.Header),
		}, nil
	})}
	return &Conn{client: client}, &captured
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestAnswerInteractionNamesTheStep is the shape the host's decoder reads.
func TestAnswerInteractionNamesTheStep(t *testing.T) {
	conn, captured := recordingConn(t)
	err := conn.AnswerInteractionAt(context.Background(), "cas-1", "traj-cas-1", 7, "",
		`{"permission":{"allow":true}}`)
	if err != nil {
		t.Fatalf("AnswerInteractionAt: %v", err)
	}
	body := *captured
	// camelCase: the IDE decoder reads `cascadeId`; the legacy `cascade_id`
	// reads as an empty cascade, and the handler then answers `{}` having
	// resolved nothing.
	if got := body["cascadeId"]; got != "cas-1" {
		t.Errorf("cascadeId = %v, want cas-1 (the decoder does not read cascade_id)", got)
	}
	if _, ok := body["cascade_id"]; ok {
		t.Error("body carries the legacy cascade_id, which the IDE route ignores")
	}
	intr, ok := body["interaction"].(map[string]any)
	if !ok {
		t.Fatalf("no interaction object: %v", body)
	}
	if intr["trajectoryId"] != "traj-cas-1" || intr["stepIndex"] != float64(7) {
		t.Errorf("interaction = %v, want trajectoryId/stepIndex to name the step", intr)
	}
	perm, _ := intr["permission"].(map[string]any)
	if perm["allow"] != true {
		t.Errorf("permission = %v, want allow=true", perm)
	}
}

// TestTrajectoryStepCarriesTheAnswerKey: a prompt parsed off the wire must know
// the trajectory and the index, or the client has nothing truthful to answer by.
func TestTrajectoryStepCarriesTheAnswerKey(t *testing.T) {
	raw := []byte(`{
	  "trajectory": {
	    "trajectoryId": "traj-cas-9",
	    "steps": [
	      {"type": "CORTEX_STEP_TYPE_USER_INPUT", "status": "CORTEX_STEP_STATUS_DONE",
	       "userInput": {"items": [{"text": "list the directory"}]}},
	      {"type": "CORTEX_STEP_TYPE_GENERIC", "status": "CORTEX_STEP_STATUS_WAITING",
	       "metadata": {"toolCall": {"name": "run_command"}, "sourceTrajectoryStepInfo": {"stepIndex": 1}},
	       "requestedInteraction": {"permission": {"resource": {"action": "run_command", "target": "ls -la"}}}}
	    ]
	  },
	  "status": "CASCADE_RUN_STATUS_IDLE"
	}`)
	traj, err := ParseTrajectory(raw)
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	if len(traj.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(traj.Steps))
	}
	prompt := traj.Steps[1]
	if prompt.Interaction == nil {
		t.Fatal("the prompt step carries no interaction: the client would never ask")
	}
	if prompt.Interaction.TrajectoryID != "traj-cas-9" {
		t.Errorf("TrajectoryID = %q, want traj-cas-9", prompt.Interaction.TrajectoryID)
	}
	if prompt.Interaction.StepIndex != 1 {
		t.Errorf("StepIndex = %d, want 1", prompt.Interaction.StepIndex)
	}
	if prompt.TrajectoryID != "traj-cas-9" {
		t.Errorf("step TrajectoryID = %q", prompt.TrajectoryID)
	}
	// The id the schema does not have stays empty; answering by it was what
	// failed, so emptiness here is the honest reading and must not be what the
	// client keys on.
	if prompt.Interaction.ID != "" {
		t.Logf("host named an interaction id %q; it is not in the schema but it is honoured if present", prompt.Interaction.ID)
	}
}
