package remotesession

// trajectory_test.go — the parser and the watcher's diffing.
//
// Both rules are pinned here because both were wrong in ways that only showed on
// a real host: protojson spells enums as names on one transport and numbers on
// another, and the tool payloads are oneof members whose field presence is what
// says which tool ran.

import (
	"testing"
)

func TestParseTrajectory_ReadsToolSteps(t *testing.T) {
	// A turn with the four shapes the transcript draws: a user prompt, a
	// command, a file change, and the answer.
	body := `{
	  "trajectory": {"steps": [
	    {"type": "CORTEX_STEP_TYPE_USER_INPUT", "status": "CORTEX_STEP_STATUS_DONE",
	     "userInput": {"query": "list the files"}},
	    {"type": "CORTEX_STEP_TYPE_RUN_COMMAND", "status": "CORTEX_STEP_STATUS_DONE",
	     "metadata": {"toolCall": {"name": "run_command"}},
	     "runCommand": {"commandLine": "ls -1", "exitCode": 0, "stdout": "a.go\nb.go\n"}},
	    {"type": "CORTEX_STEP_TYPE_FILE_CHANGE", "status": "CORTEX_STEP_STATUS_DONE",
	     "fileChange": {"absolutePathUri": "file:///tmp/x.go",
	       "diff": {"unifiedDiff": {"lines": [
	         {"type": "INSERT", "text": "package x"},
	         {"type": "DELETE", "text": "package y"}
	       ]}}}},
	    {"type": "CORTEX_STEP_TYPE_PLANNER_RESPONSE", "status": "CORTEX_STEP_STATUS_DONE",
	     "plannerResponse": {"response": "two files", "thinking": "counted them"}}
	  ]}
	}`
	traj, err := ParseTrajectory([]byte(body))
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	if got := len(traj.Steps); got != 4 {
		t.Fatalf("steps = %d, want 4", got)
	}

	if s := traj.Steps[1]; !s.IsTool() || s.Text != "ls -1" || s.Output != "a.go\nb.go\n" || s.Err {
		t.Errorf("run_command step = %+v", s)
	}
	if s := traj.Steps[1]; s.ToolName != "run_command" {
		t.Errorf("tool name = %q, want run_command", s.ToolName)
	}
	if s := traj.Steps[2]; s.Text != "file:///tmp/x.go" || s.Output != "+ package x\n- package y" {
		t.Errorf("file_change step = %+v", s)
	}
	last := traj.Steps[3]
	if !last.IsPlannerResponse() || last.Text != "two files" || last.Thinking != "counted them" {
		t.Errorf("planner response step = %+v", last)
	}
}

func TestParseTrajectory_AcceptsNumericEnums(t *testing.T) {
	// The mesh bridge forwards numbers; a parser that only knew names dropped
	// the whole step, and the turn then looked empty.
	body := `{"trajectory": {"steps": [
	  {"type": 21, "status": 3, "runCommand": {"commandLine": "pwd", "stdout": "/tmp\n"}},
	  {"type": 15, "status": 3, "plannerResponse": {"response": "done"}}
	]}}`
	traj, err := ParseTrajectory([]byte(body))
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	if got := len(traj.Steps); got != 2 {
		t.Fatalf("steps = %d, want 2", got)
	}
	if !traj.Steps[0].IsTool() || traj.Steps[0].Text != "pwd" {
		t.Errorf("numeric run_command = %+v", traj.Steps[0])
	}
	if !traj.Steps[1].IsPlannerResponse() || traj.Steps[1].Text != "done" {
		t.Errorf("numeric planner response = %+v", traj.Steps[1])
	}
}

func TestParseTrajectory_FailedCommandSetsErr(t *testing.T) {
	body := `{"trajectory": {"steps": [
	  {"type": "CORTEX_STEP_TYPE_RUN_COMMAND", "status": "CORTEX_STEP_STATUS_DONE",
	   "runCommand": {"commandLine": "false", "exitCode": 1, "stderr": "boom"}}
	]}}`
	traj, err := ParseTrajectory([]byte(body))
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	if s := traj.Steps[0]; !s.Err || s.Output != "boom" {
		t.Errorf("failed command = %+v", s)
	}
}

func TestParseTrajectory_RunningStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"generating", `{"status": "CORTEX_STEP_STATUS_GENERATING", "trajectory": {"steps": []}}`, true},
		{"done", `{"status": "CORTEX_STEP_STATUS_DONE", "trajectory": {"steps": []}}`, false},
		{"absent", `{"trajectory": {"steps": []}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			traj, err := ParseTrajectory([]byte(tc.body))
			if err != nil {
				t.Fatalf("ParseTrajectory: %v", err)
			}
			if traj.Running != tc.want {
				t.Errorf("Running = %v, want %v", traj.Running, tc.want)
			}
		})
	}
}

func TestParseTrajectory_OneBadStepDoesNotLoseTheRest(t *testing.T) {
	body := `{"trajectory": {"steps": [
	  "not an object",
	  {"type": "CORTEX_STEP_TYPE_PLANNER_RESPONSE", "status": "CORTEX_STEP_STATUS_DONE",
	   "plannerResponse": {"response": "still here"}}
	]}}`
	traj, err := ParseTrajectory([]byte(body))
	if err != nil {
		t.Fatalf("ParseTrajectory: %v", err)
	}
	if len(traj.Steps) != 1 || traj.Steps[0].Text != "still here" {
		t.Errorf("steps = %+v, want the readable one", traj.Steps)
	}
}
