package remotesession

import (
	"strings"
	"testing"
)

// TestParseReplyReadsThePlannerResponse pins the rule that decides whether a
// turn produced an answer: the text lives on the step whose type is 15, in
// plannerResponse.response — not on the user-input step, which the same
// trajectory also carries.
func TestParseReplyReadsThePlannerResponse(t *testing.T) {
	raw := []byte(`{"trajectory":{"trajectoryId":"traj-x","cascadeId":"x","steps":[
		{"type":14,"status":3,"userInput":{"items":[{"text":"reply READY"}]}},
		{"type":15,"status":3,"plannerResponse":{"response":"READY"}}
	]},"status":"CASCADE_RUN_STATUS_IDLE","numTotalSteps":2}`)

	got, err := ParseReply(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got != "READY" {
		t.Fatalf("reply = %q, want READY", got)
	}
}

// TestParseReplyIgnoresTheUserInputOnly pins the failure this session actually
// hit: a trajectory with the user's message and no assistant step was reported
// as a successful call with an empty reply.
func TestParseReplyRejectsAUserInputOnlyTrajectory(t *testing.T) {
	raw := []byte(`{"trajectory":{"steps":[{"type":14,"status":3,
		"userInput":{"items":[{"text":"reply READY"}]}}]},"numTotalSteps":1}`)

	// A trajectory with steps but no answer means this parser misread the
	// shape. Reporting it as an empty turn is what hid the enum-encoding bug.
	if _, err := ParseReply(raw); err == nil {
		t.Fatal("expected an error naming the missing planner response")
	}
}

// TestParseReplyTakesTheLastResponse covers a multi-turn conversation: a
// follow-up appends steps, so the newest answer is the one to return.
func TestParseReplyTakesTheLastResponse(t *testing.T) {
	raw := []byte(`{"trajectory":{"steps":[
		{"type":14,"userInput":{"items":[{"text":"first"}]}},
		{"type":15,"plannerResponse":{"response":"one"}},
		{"type":14,"userInput":{"items":[{"text":"second"}]}},
		{"type":15,"plannerResponse":{"response":"two"}}
	]}}`)

	got, err := ParseReply(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got != "two" {
		t.Fatalf("reply = %q, want two", got)
	}
}

// TestParseReplyRejectsAMalformedBody keeps a broken answer from looking like an
// empty turn.
func TestParseReplyRejectsAMalformedBody(t *testing.T) {
	if _, err := ParseReply([]byte(`not json`)); err == nil {
		t.Fatal("expected an error")
	}
}

// TestParseReplyAcceptsTheEnumName pins the encoding a real host sends.
//
// protojson renders an enum as its name, and antigravity-desktop sends
// "CORTEX_STEP_TYPE_PLANNER_RESPONSE". Decoding `type` as an int made every turn
// against that host fail with "cannot unmarshal string into ... type int".
func TestParseReplyAcceptsTheEnumName(t *testing.T) {
	raw := []byte(`{"trajectory":{"steps":[
		{"type":"CORTEX_STEP_TYPE_USER_INPUT","userInput":{"items":[{"text":"hi"}]}},
		{"type":"CORTEX_STEP_TYPE_PLANNER_RESPONSE","plannerResponse":{"response":"hello"}}
	]}}`)

	got, err := ParseReply(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got != "hello" {
		t.Fatalf("reply = %q, want hello", got)
	}
}

// TestParseReplyAcceptsTheEnumNumber keeps the form the mesh bridge produced in
// earlier measurements ("type":15) working.
func TestParseReplyAcceptsTheEnumNumber(t *testing.T) {
	raw := []byte(`{"trajectory":{"steps":[{"type":15,"plannerResponse":{"response":"numeric"}}]}}`)

	got, err := ParseReply(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got != "numeric" {
		t.Fatalf("reply = %q", got)
	}
}

// TestParseReplyReportsTheBodyOnFailure keeps a shape we do not know from
// looking like an empty turn.
func TestParseReplyReportsTheBodyOnFailure(t *testing.T) {
	_, err := ParseReply([]byte(`{"trajectory":"not-a-message"}`))
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "body") {
		t.Errorf("error should carry the body: %v", err)
	}
}
