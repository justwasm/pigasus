package mendel

import (
	"reflect"
	"testing"
)

// TestWithGitReviewPreservesOtherFlags pins the local capability without changing remote policy flags.
func TestWithGitReviewPreservesOtherFlags(t *testing.T) {
	for _, experiments := range [][]Experiment{nil, {{KeyString: "unrelated", Disabled: true}, {KeyString: "enable-git-vcs-ui", Disabled: true}}} {
		original := Flags{ExperimentConfig: ExperimentConfig{Experiments: experiments}}
		before := append([]Experiment(nil), experiments...)
		enabled := WithGitReview(original)
		if !reflect.DeepEqual(original.ExperimentConfig.Experiments, before) {
			t.Fatal("mutated source flags")
		}
		count := 0
		for _, flag := range enabled.ExperimentConfig.Experiments {
			if flag.KeyString == "enable-git-vcs-ui" {
				count++
				if flag.Disabled || flag.Source != experimentSourceLanguageServer {
					t.Fatal(flag)
				}
			} else if flag != experiments[0] {
				t.Fatal("unrelated flag changed")
			}
		}
		if count != 1 || !reflect.DeepEqual(enabled, WithGitReview(enabled)) {
			t.Fatal("capability is duplicated or unstable")
		}
	}
}
