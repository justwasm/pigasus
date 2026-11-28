package agentturn

import "testing"

// RemoteAgentEngine's nil-safety is about the CLIENT, not the engine, and this
// file records that distinction.
//
// `nilguard inconsistent` reported 28 guarded methods and 5 unguarded. The
// guards are mostly compound — 22 of the 27 are `if e == nil || e.client ==
// nil` — and the client half is the one with evidence behind it:
// TestCodeActionStepPaths builds `NewRemoteAgentEngine(RemoteAgentConfig{
// Workspace: "/ws"})`, which leaves Client nil, so `e.client == nil` is a real
// state the engine has to survive.
//
// The engine itself is never nil: NewRemoteAgentEngine returns a value, the
// session holds it for the conversation's life, and no test or caller nils it.
// Probing the five unguarded methods on a nil receiver confirms they panic —
// DefaultModel, ResetSession, Close and ResumeCascade all dereference E — and
// that is correct, because nothing hands them one.
//
// So this test pins what actually matters: the engine built without a client
// answers every client-backed method instead of panicking. That is the state
// the type does occupy.
func TestRemoteAgentEngine_NilClientIsTheRealState(t *testing.T) {
	e := NewRemoteAgentEngine(RemoteAgentConfig{Model: "m", Workspace: "/ws"})
	if e == nil {
		t.Fatal("NewRemoteAgentEngine returned nil")
	}
	if e.client != nil {
		t.Fatal("this test depends on a nil Client")
	}

	// The client-backed methods answer rather than dereference. Each of these
	// carries `if e == nil || e.client == nil`.
	if got := e.AvailableCommands(); got != nil {
		t.Errorf("AvailableCommands with a nil client = %v, want nil", got)
	}
	if _, err := e.PermissionSettings(t.Context()); err == nil {
		t.Error("PermissionSettings with a nil client returned no error")
	}
	if err := e.SetPermissionPreset(t.Context(), "auto"); err == nil {
		t.Error("SetPermissionPreset with a nil client returned no error")
	}
	// Plugins reports the missing client as an error, not as an empty success:
	// a caller that got (nil, nil, nil) would render an empty plugin list and
	// conclude the account has none.
	if plugins, installs, err := e.Plugins(t.Context()); err == nil {
		t.Errorf("Plugins with a nil client = (%v, %v, nil), want the no-client error", plugins, installs)
	}

	// The methods that need no client still work: they read the engine's own
	// fields, which a clientless engine does have.
	if got := e.DefaultModel(); got != "m" {
		t.Errorf("DefaultModel = %q, want %q", got, "m")
	}
	if got := e.CascadeID(); got != "" {
		t.Errorf("CascadeID before attaching = %q, want empty", got)
	}

	// And the lifecycle calls are safe on a clientless engine.
	e.ResetSession()
	if err := e.Close(); err != nil {
		t.Errorf("Close on a clientless engine = %v, want nil", err)
	}
}
