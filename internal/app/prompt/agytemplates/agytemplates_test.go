package agytemplates

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// templateDigests pins the recovered templates byte for byte.
//
// The files under templates/ are the reference's, taken out of the agy
// binary (see templates/PROVENANCE.md). They are the *source* of the prompt
// and of the step strings now, so an accidental edit — a whitespace fix, a
// reformat, a "typo fix" — would silently change what the clone sends. The
// digests make that a test failure instead.
//
// Re-synced to 1.5.22 (2026-12-03): eight files changed upstream and every
// digest below is the 1.5.22 byte. The two files with no upstream counterpart
// at 1.5.22 — system_prompts/planning_mode_artifacts.tmpl and
// system_prompts/plugins.tmpl — keep the 1.5.5 bytes they were recovered at;
// they are the clone's, not the reference's, and PROVENANCE.md says so.
var templateDigests = map[string]string{
	"helpers/errors.tmpl": "5d37ed29f71d8da88f2eea9a1ebf5db8cbee22be4bde63506f1887f7da0ff0ea",
	"step_strings/helpers/default_status_output_string.tmpl": "0cda6db312d7a9c22b7ccf5f5264a3068288e5303cb89247c924ceca11e9eaad",
	"step_strings/run_command.tmpl":                          "ec20c317cc5ac0090b010726da9837922111012aa1a6707a1c31520ff548de5b",
	"step_strings/send_command_input.tmpl":                   "cb5061e890d4263acd232a227a35a32a0d731646316e08a0e8e33783018ad742",
	"system_prompts/artifacts.tmpl":                          "22c117600914ee9b07cdefb558bc00c5baecd663c45fde96c529a508304fdce8",
	"system_prompts/communication_style.tmpl":                "8f2b92552fcf3a12fbc3801c75e9d170df1c48cb66abfdb0aa502eb7f1548720",
	"system_prompts/conversation_transcript.tmpl":            "170a19257a0012e19aeefd707ffcbad9146125e2d698bcb882a142f624bdc6de",
	"system_prompts/ephemeral_message.tmpl":                  "d4ced5dc63c1faad5adf01169cb1e52fd986d39fa2649f1e8a854b016eaa0ec4",
	"system_prompts/function_call.tmpl":                      "959cde80246a35b7042b42ddc2cfa55616aa7d60bf9bb8d6d2b3b7b26810ce58",
	"system_prompts/guidelines.tmpl":                         "f4ede326caaa79f7454af6dac251cf0436ab8375c1b06eade975bcaf85a7c439",
	"system_prompts/guidelines_mixin.tmpl":                   "332984e33c92efa8de5ad75ab0fe5391ae4955263ffde60512551f4bc4cbedff",
	"system_prompts/helpers/async_termination_rule.tmpl":     "1314701504f2b452dee278583104b7e588ca094e05ae49d7f5af26314f1c1722",
	"system_prompts/identity.tmpl":                           "bd8957e589c97f9fa5d5fe3077b01c49b0329f0987bd58cf73bab123ea0a199b",
	"system_prompts/persistent_context.tmpl":                 "9d707bc641421bf7bfeef7c9b81b40d61a8c6dee3ffc93c049f0c73b04b39ff5",
	"system_prompts/planning_mode_artifacts.tmpl":            "6a65b6a2769d01e8928d4b3aa5326438b0109933d073ff1bd4b93b1301c2235b",
	"system_prompts/plugins.tmpl":                            "8f76c5269140ee4b891f390b54d4d596925e4a390267ebb447a18c40e6de3402",
	"system_prompts/skills.tmpl":                             "1af287308b28acf33b8acb08580610618989c477fd06487eeb7c69e959dfedd0",
	"system_prompts/slash_commands.tmpl":                     "a23c2be8606e85a62a41c837293d89785f6a53e0f3af2ae126e69d4ac451d27e",
	"system_prompts/test_funcmap.tmpl":                       "07623bcaa7fb48a5a9ca99db3fc87b7080b845a280cc61227977bccceae2559c",
}

func TestRecoveredTemplatesAreUnmodified(t *testing.T) {
	found := map[string]bool{}
	for _, rel := range Paths() {
		found[rel] = true
		body, err := Read(rel)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		want, ok := templateDigests[rel]
		if !ok {
			t.Errorf("%s is not in templateDigests", rel)
			continue
		}
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s changed: sha256 %s, want %s", rel, got, want)
		}
	}
	for rel := range templateDigests {
		if !found[rel] {
			t.Errorf("%s is missing from the embedded bundle", rel)
		}
	}
}

// TestBundleIsTheReferences checks the bundle's shape. Two files in it are the
// clone's own, not the reference's: guidelines.tmpl is superseded at runtime by
// guidelines_mixin.tmpl (the 1.5.22 per-model <guidelines> override, embedded
// from model_profiles.json), and planning_mode_artifacts.tmpl / plugins.tmpl
// have no counterpart in the 1.5.22 embed tree. See PROVENANCE.md.
func TestBundleIsTheReferences(t *testing.T) {
	paths := Paths()
	if len(paths) != 19 {
		t.Fatalf("%d templates in the bundle, want 19: %v", len(paths), paths)
	}
	for _, want := range []string{
		"step_strings/run_command.tmpl",
		"step_strings/send_command_input.tmpl",
		"system_prompts/identity.tmpl",
		"system_prompts/guidelines_mixin.tmpl",
	} {
		if !contains(paths, want) {
			t.Errorf("%s is missing from the bundle", want)
		}
	}
}

// TestEveryTemplateParses is a smoke test over the whole bundle: a template
// that does not parse would blow up at render time, in whichever consumer
// happened to touch it first.
func TestEveryTemplateParses(t *testing.T) {
	set := NewSet(nil)
	for _, rel := range Paths() {
		if set.Lookup(rel) == nil {
			t.Errorf("%s did not parse into the set", rel)
		}
	}
}

// TestStepStringsShareTheHelperSet checks the cross-file definition the
// step-string templates rely on: run_command.tmpl and
// send_command_input.tmpl both call "defaultStatusOutputString", which is
// defined in step_strings/helpers/. A set that carried only one of the two
// would fail at render time, not at parse time.
func TestStepStringsShareTheHelperSet(t *testing.T) {
	set := NewSet(nil)
	for _, name := range []string{"defaultStatusOutputString", "templateError"} {
		if set.Lookup(name) == nil {
			t.Errorf("%s is not defined in the shared set", name)
		}
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
