package checkpoint

// profile_fixture_test.go — why this package's tests name the models they do.
//
// Every model a test here picks is chosen for the *profile the document ships
// for it*, not for its name. That coupling has already broken once: the
// asynchronous test used `gpt-oss-120b-medium`, the alias map dropped that enum
// at 1.5.21, ProfileFor started returning false, the policy fell back to the
// synchronous derived profile, and the test failed on its very first assertion
// with a message ("the async summary was not started") that described the wrong
// cause. It sat red through two release cycles.
//
// So the two facts the tests depend on are asserted directly, here, where a
// failure names the right reason:
//
//   - the SINGLE_PROMPT fixture still resolves to an asynchronous profile;
//   - the retired id really has no profile, so nothing "fixes" it by accident.

import (
	"testing"

	"github.com/justwasm/pigasus/internal/features/models/modelctx"
)

// TestGptOssHasNoProfileAt1523 records the disappearance that broke the async
// test, so the migration to gemini-3-flash is legible instead of mysterious.
//
// 【一手】 the 1.5.19 and 1.5.20 documents map MODEL_OPENAI_GPT_OSS_120B_MEDIUM
// to a payload (CHECKPOINT_STRATEGY_UNSPECIFIED, 80000/8192, threshold 50000,
// is_sync false — which the clone reads as asynchronous). The 1.5.21, 1.5.22 and
// 1.5.23 documents do not carry the enum in `models` at all, so ProfileFor
// returns false and the documented fallback applies: a synchronous,
// same-model, hard-limit-only profile.
//
// If a future release re-introduces the alias, this test fails and the async
// test may be re-pointed at it — a deliberate choice, not a silent one.
func TestGptOssHasNoProfileAt1523(t *testing.T) {
	const id = "gpt-oss-120b-medium"

	p, ok := modelctx.ProfileFor(id)
	if ok {
		t.Fatalf("ProfileFor(%q) now resolves (%+v); this package's async test was moved off it because it did NOT resolve. "+
			"Re-point TestBeforeStep_SinglePromptUsesCheckpointModel deliberately if that is intended", id, p)
	}

	// And the documented consequence: the fallback is synchronous. The policy
	// must not take the async branch for this model, because a hard-limit
	// checkpoint cannot wait for a summary it may never get.
	pol := New(Config{Model: id, SystemPrompt: "sys", EnableSoftThreshold: true})
	defer pol.Close()
	if !pol.Profile().IsSync {
		t.Errorf("%q fell back to an asynchronous profile; the documented fallback is synchronous", id)
	}
}

// TestSinglePromptFixtureIsAsynchronous is the positive half: the model the
// async test names must still carry a SINGLE_PROMPT payload, and that payload
// must still name a checkpoint model that resolves to a public id. Without this
// the test could pass for the wrong reason (an async profile that summarises
// with the session model would also reach startAsync).
func TestSinglePromptFixtureIsAsynchronous(t *testing.T) {
	const id = "gemini-3-flash"

	prof, ok := modelctx.ProfileFor(id)
	if !ok {
		t.Fatalf("ProfileFor(%q) no longer resolves; the async test depends on it", id)
	}
	if prof.Strategy != modelctx.StrategySinglePrompt {
		t.Errorf("%q strategy = %q, want %q", id, prof.Strategy, modelctx.StrategySinglePrompt)
	}
	if prof.IsSync {
		t.Errorf("%q is marked synchronous, so the async branch is unreachable for it", id)
	}

	pol := New(Config{Model: id, SystemPrompt: "sys", EnableSoftThreshold: true})
	defer pol.Close()
	got := pol.summaryModel()
	const want = "gemini-3.1-flash-lite" // MODEL_PLACEHOLDER_M50
	if got != want {
		t.Errorf("summary model for %q = %q, want %q (the profile's checkpoint_model)", id, got, want)
	}
	if got == id {
		t.Errorf("summary model for %q is the session model; the SINGLE_PROMPT branch would be indistinguishable from SAME_MODEL", id)
	}
}
