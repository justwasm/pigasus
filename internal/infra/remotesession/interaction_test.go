package remotesession

// interaction_test.go — the shape a parked turn comes in.
//
// A step with `requestedInteraction` is a turn that will not advance until the
// answer arrives, so misreading it hangs the turn rather than dropping a row.
// The shapes here are the host's own (lsRequestedInteraction).

import "testing"

func TestParseTrajectory_ReadsPermissionRequest(t *testing.T) {
	body := `{
	  "trajectory": {"steps": [
	    {"type": 138, "status": 9,
	     "metadata": {"toolCall": {"name": "run_command"}},
	     "requestedInteraction": {"permission": {
	       "interactionId": "int-42",
	       "resource": {"action": "run_command", "target": "rm -rf /tmp/x"},
	       "dangerous": true,
	       "options": [
	         {"id": "allow", "name": "Allow", "kind": "allow"},
	         {"id": "deny", "name": "Deny", "kind": "deny"}
	       ]
	     }}}
	  ]}
	}`
	traj, err := ParseTrajectory([]byte(body))
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	if len(traj.Steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(traj.Steps))
	}
	s := traj.Steps[0]
	if !s.Waiting() {
		t.Fatalf("step must be Waiting (it parks the turn): %+v", s)
	}
	in := s.Interaction
	if in == nil {
		t.Fatal("permission request not parsed")
	}
	if in.ID != "int-42" || in.Kind != "permission" {
		t.Errorf("interaction = %+v, want id int-42 kind permission", in)
	}
	if in.Action != "run_command" || in.Target != "rm -rf /tmp/x" {
		t.Errorf("resource = %q/%q", in.Action, in.Target)
	}
	if !in.Dangerous {
		t.Error("dangerous flag lost")
	}
	if len(in.Options) != 2 || in.Options[0].ID != "allow" {
		t.Errorf("options = %+v", in.Options)
	}
}

func TestParseTrajectory_ReadsQuestionRequest(t *testing.T) {
	body := `{
	  "trajectory": {"steps": [
	    {"type": 138, "status": 9,
	     "requestedInteraction": {"askQuestion": {
	       "interactionId": "int-q",
	       "questions": [{"question": "Which branch?"}]
	     }}}
	  ]}
	}`
	traj, err := ParseTrajectory([]byte(body))
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	in := traj.Steps[0].Interaction
	if in == nil || in.Kind != "question" || in.ID != "int-q" {
		t.Fatalf("question interaction = %+v", in)
	}
	if in.Prompt != "Which branch?" {
		t.Errorf("prompt = %q", in.Prompt)
	}
}

func TestParseTrajectory_NoInteractionOnAnAnsweringStep(t *testing.T) {
	// A finished planner response is not parked on anybody; reading it as
	// waiting would make the client answer a turn that is already moving.
	body := `{"trajectory": {"steps": [
	  {"type": 15, "status": 3, "plannerResponse": {"response": "done"}}
	]}}`
	traj, err := ParseTrajectory([]byte(body))
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	if traj.Steps[0].Waiting() {
		t.Error("a done planner response must not be Waiting")
	}
	if traj.Steps[0].Interaction != nil {
		t.Error("no interaction expected")
	}
}
