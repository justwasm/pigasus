package tui

import "testing"

// RootModel's nil-safety is not a blanket rule, and this file records what it
// actually is.
//
// An audit of the type turned up 79 methods with a leading `if m == nil` guard
// and 307 without one. That looks like an inconsistency worth closing, so the
// question was measured rather than assumed: every zero-argument method was
// called on a nil receiver, and 117 of them panic.
//
// The panics are not defects. RootModel is the TUI's root model; tea.NewProgram
// holds it for the life of the program, and it is never nil in production. A
// method that dereferences it is doing the right thing.
//
// What the 79 guards are, then, is not a convention but a set of individually
// motivated defensive checks. Exactly two methods are actually reached with a
// nil receiver, and each has a test:
//
//	enginePlan        engine_plan_test.go    (the plan label, read before the
//	                                          model is fully built)
//	recordTurnUsage   tui_run_test.go        (a chunk can arrive after the
//	                                          model was replaced)
//
// So this test pins the two that matter and says why the rest are out of
// scope. A future audit should not read the 307 as a backlog: closing them
// would add guards for a state the type never occupies.
func TestRootModel_NilSafetyIsPerMethodNotATypeRule(t *testing.T) {
	var nilM *RootModel

	// The two methods a nil receiver actually reaches.
	if got := nilM.enginePlan(); got != "" {
		t.Errorf("nil enginePlan() = %q, want empty", got)
	}
	nilM.recordTurnUsage(nil) // must not panic

	// A representative method from the 117 that panic: it reads state the
	// root model always has. Asserting the panic documents the decision, so a
	// later "make everything nil-safe" pass has to argue with a test rather
	// than with nothing.
	defer func() {
		if r := recover(); r == nil {
			t.Error("ConversationID() on a nil RootModel did not panic; " +
				"if the type became nil-safe on purpose, update this test and the note above")
		}
	}()
	_ = nilM.ConversationID()
}
