package isolation

import (
	"testing"
)

// TestIsolatedWorkspace_CwdRestoredAfterExit pins the "CWD restored"
// half of the changelog promise. We capture a parent value, mutate
// the sandbox CWD inside Run, and assert that post-exit the
// workspace is back to the captured value.
func TestIsolatedWorkspace_CwdRestoredAfterExit(t *testing.T) {
	iw := New()
	iw.Capture("/parent/workspace", map[string]string{})
	out := iw.Run(func(sandbox *Workspace) {
		if got := sandbox.Cwd(); got != "/parent/workspace" {
			t.Errorf("sandbox Cwd() before SetCwd = %q, want /parent/workspace", got)
		}
		sandbox.SetCwd("/sandbox/workspace")
		if got := sandbox.Cwd(); got != "/sandbox/workspace" {
			t.Errorf("sandbox Cwd() after SetCwd = %q, want /sandbox/workspace", got)
		}
		sandbox.CaptureOutput("ran in sandbox")
	})
	if len(out) != 1 || out[0] != "ran in sandbox" {
		t.Errorf("captured output = %v, want [\"ran in sandbox\"]", out)
	}
	if got := iw.Cwd(); got != "/parent/workspace" {
		t.Errorf("post-exit Cwd() = %q, want /parent/workspace (parent value must be restored)", got)
	}
	if iw.Active() {
		t.Error("workspace should not be active after Exit")
	}
}

// TestIsolatedWorkspace_EnvVarsRestoredAfterExit pins the "env vars
// restored" half. We snapshot parent env values, mutate them inside
// the sandbox, and assert that the parent-side parentEnv map (and
// the sandbox env after Exit) match what we captured.
func TestIsolatedWorkspace_EnvVarsRestoredAfterExit(t *testing.T) {
	iw := New()
	parentEnv := map[string]string{
		"HOME":             "/parent/home",
		"TMPDIR":           "/parent/tmp",
		"PWD":              "/parent/workspace",
		"AGY_HOME":         "/parent/.agy",
		"ANTIGRAVITY_HOME": "/parent/.antigravity",
		"AGY_CONFIG_DIR":   "/parent/.config",
		"PATH":             "/usr/bin:/bin", // outside the allow-list
	}
	iw.Capture("/parent/workspace", parentEnv)
	out := iw.Run(func(sandbox *Workspace) {
		// Sandbox can read captured values.
		if got := sandbox.Getenv("HOME"); got != "/parent/home" {
			t.Errorf("sandbox Getenv(HOME) = %q, want /parent/home", got)
		}
		// Sandbox can mutate captured keys.
		if ok := sandbox.Setenv("HOME", "/sandbox/home"); !ok {
			t.Error("Setenv on captured key should succeed")
		}
		if got := sandbox.Getenv("HOME"); got != "/sandbox/home" {
			t.Errorf("after Setenv, sandbox Getenv(HOME) = %q, want /sandbox/home", got)
		}
		// Unsetenv is also reachable.
		if ok := sandbox.Unsetenv("TMPDIR"); !ok {
			t.Error("Unsetenv on captured key should succeed")
		}
		if got := sandbox.Getenv("TMPDIR"); got != "" {
			t.Errorf("after Unsetenv, sandbox Getenv(TMPDIR) = %q, want empty", got)
		}
		// PATH is outside the allow-list — both Setenv and
		// Getenv should treat it as invisible.
		if got := sandbox.Getenv("PATH"); got != "" {
			t.Errorf("sandbox Getenv(PATH) = %q, want empty (PATH is not in the allow-list)", got)
		}
		if ok := sandbox.Setenv("PATH", "/sandbox/bin"); ok {
			t.Error("Setenv on non-allowed key should fail silently")
		}
	})
	if len(out) != 0 {
		t.Errorf("captured output should be empty, got %v", out)
	}
	// Post-exit, the sandbox env must match the captured parent
	// values: HOME re-restored, AGY_HOME untouched, etc.
	for _, k := range EnvKeys {
		got := iw.Getenv(k)
		want := parentEnv[k]
		if got != want {
			t.Errorf("post-exit Getenv(%s) = %q, want %q", k, got, want)
		}
	}
}

// TestIsolatedWorkspace_CapturesAndRestoresStateCleanly is the
// lifecycle test: a single workspace handles multiple Enter/Exit
// cycles without bleeding state across them. The "state is captured
// and restored cleanly" guarantee is what lets the parent session
// run /branch, then /share, then chat — each run is independent.
func TestIsolatedWorkspace_CapturesAndRestoresStateCleanly(t *testing.T) {
	iw := New()
	iw.Capture("/parent/workspace", map[string]string{
		"HOME":   "/parent/home",
		"PWD":    "/parent/workspace",
		"TMPDIR": "/parent/tmp",
	})
	// First cycle: register a skill + agent.
	first := iw.Run(func(sandbox *Workspace) {
		sandbox.SetCwd("/first/sandbox")
		sandbox.Setenv("HOME", "/first/home")
		sandbox.RegisterSkill("first:skill")
		sandbox.RegisterAgent("first:agent")
		sandbox.CaptureOutput("first-cycle-output")
	})
	if len(first) != 1 || first[0] != "first-cycle-output" {
		t.Errorf("first cycle output = %v", first)
	}
	if iw.Cwd() != "/parent/workspace" {
		t.Errorf("after first cycle, Cwd() = %q, want /parent/workspace", iw.Cwd())
	}
	if got := iw.Getenv("HOME"); got != "/parent/home" {
		t.Errorf("after first cycle, Getenv(HOME) = %q, want /parent/home", got)
	}
	if skills := iw.RegisteredSkills(); len(skills) != 0 {
		t.Errorf("after first cycle, RegisteredSkills = %v, want empty (must not leak)", skills)
	}
	if agents := iw.RegisteredAgents(); len(agents) != 0 {
		t.Errorf("after first cycle, RegisteredAgents = %v, want empty (must not leak)", agents)
	}
	// Second cycle: prove the workspace is reusable and the first
	// cycle's registrations didn't bleed.
	second := iw.Run(func(sandbox *Workspace) {
		sandbox.SetCwd("/second/sandbox")
		sandbox.RegisterSkill("second:skill")
		if skills := sandbox.RegisteredSkills(); len(skills) != 1 || skills[0] != "second:skill" {
			t.Errorf("second cycle sandbox skills = %v, want [second:skill]", skills)
		}
	})
	if len(second) != 0 {
		t.Errorf("second cycle captured %v, want empty", second)
	}
	if iw.Cwd() != "/parent/workspace" {
		t.Errorf("after second cycle, Cwd() = %q, want /parent/workspace", iw.Cwd())
	}
	// Idempotent Exit: calling Exit again is safe.
	dup := iw.Exit()
	if dup != nil {
		t.Errorf("double Exit returned %v, want nil (Exit is idempotent)", dup)
	}
}

// TestIsolatedWorkspace_RunInvokesCallback pins the Run helper's
// invocation contract — the callback runs, sees an entered sandbox,
// and any captured output is returned.
func TestIsolatedWorkspace_RunInvokesCallback(t *testing.T) {
	iw := New()
	iw.Capture("/parent/workspace", map[string]string{
		"HOME": "/parent/home",
	})
	called := false
	out := iw.Run(func(sandbox *Workspace) {
		called = true
		if !sandbox.Active() {
			t.Error("sandbox should be active inside Run's callback")
		}
		sandbox.Capturef("formatted: %d", 42)
		sandbox.CaptureOutput("second line")
	})
	if !called {
		t.Error("Run did not invoke the callback")
	}
	if len(out) != 2 {
		t.Fatalf("captured %d lines, want 2", len(out))
	}
	if out[0] != "formatted: 42" || out[1] != "second line" {
		t.Errorf("captured = %v, want [formatted: 42 second line]", out)
	}
	if iw.Active() {
		t.Error("sandbox should be inactive after Run returns")
	}
}

// TestIsolatedWorkspace_NilReceiverIsInert pins the nil-receiver rule every
// Workspace method carries: a nil *Workspace is a valid "there is no sandbox"
// value, so every method must answer instead of dereferencing.
//
// The package's other tests always hold a real *Workspace, so deleting any one
// of these guards leaves the suite green — `nilguard mutate` reports twelve
// survivors here for exactly that reason. This test is what makes the guards'
// existence visible to `go test`, and it names every method so a new one
// without a guard shows up as a panic rather than as a silent gap.
func TestIsolatedWorkspace_NilReceiverIsInert(t *testing.T) {
	var iw *Workspace

	// Lifecycle: Enter, Exit, Run, Active.
	iw.Enter() // must not panic
	if iw.Active() {
		t.Error("nil Active() = true, want false")
	}
	if got := iw.Exit(); len(got) != 0 {
		t.Errorf("nil Exit() = %v, want empty", got)
	}
	// Exit is idempotent: a second call answers the same way.
	if got := iw.Exit(); len(got) != 0 {
		t.Errorf("nil Exit() called twice = %v, want empty", got)
	}
	if got := iw.Run(func(*Workspace) { t.Error("nil Run invoked its callback") }); len(got) != 0 {
		t.Errorf("nil Run() = %v, want empty", got)
	}
	// Run's guard is `iw == nil || fn == nil`, two conditions in one branch.
	// The nil receiver is the first half; a nil callback on a real workspace is
	// the second, and it must not Enter the sandbox either.
	real := New()
	real.Capture("/parent", map[string]string{})
	if got := real.Run(nil); len(got) != 0 {
		t.Errorf("Run(nil) = %v, want empty", got)
	}
	if real.Active() {
		t.Error("Run(nil) entered the sandbox; a nil callback must leave it untouched")
	}

	// The CWD view.
	if got := iw.Cwd(); got != "" {
		t.Errorf("nil Cwd() = %q, want empty", got)
	}
	iw.SetCwd("/somewhere") // must not panic
	if got := iw.Cwd(); got != "" {
		t.Errorf("after nil SetCwd: Cwd() = %q, want still empty", got)
	}

	// The environment view. Setenv and Unsetenv answer false: a nil workspace
	// holds no allow-list, so nothing is writable.
	if got := iw.Getenv("HOME"); got != "" {
		t.Errorf("nil Getenv(HOME) = %q, want empty", got)
	}
	if iw.Setenv("HOME", "/x") {
		t.Error("nil Setenv returned true, want false (no allow-list to write through)")
	}
	if iw.Unsetenv("HOME") {
		t.Error("nil Unsetenv returned true, want false (no allow-list to write through)")
	}

	// Capture is the snapshot the rest reads from; on nil there is nothing to
	// snapshot into.
	iw.Capture("/parent", map[string]string{"HOME": "/parent/home"}) // must not panic
	if got := iw.Cwd(); got != "" {
		t.Errorf("after nil Capture: Cwd() = %q, want empty", got)
	}

	// The registry view. Every Register* answers false and every Registered*
	// answers empty, so a caller iterating the result sees nothing to do.
	if iw.RegisterSkill("s") {
		t.Error("nil RegisterSkill returned true, want false")
	}
	if iw.RegisterAgent("a") {
		t.Error("nil RegisterAgent returned true, want false")
	}
	if got := iw.RegisteredSkills(); len(got) != 0 {
		t.Errorf("nil RegisteredSkills() = %v, want empty", got)
	}
	if got := iw.RegisteredAgents(); len(got) != 0 {
		t.Errorf("nil RegisteredAgents() = %v, want empty", got)
	}

	// The transcript buffer.
	iw.CaptureOutput("line")        // must not panic
	iw.Capturef("formatted %d", 42) // must not panic
	if got := iw.Output(); len(got) != 0 {
		t.Errorf("nil Output() = %v, want empty", got)
	}
}
