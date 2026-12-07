package mendel

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/justwasm/pigasus/internal/features/auth"
)

// TestWithLiveVoice checks offline and remote-disabled flags without mutating defaults.
func TestWithLiveVoice(t *testing.T) {
	keys := []string{"enable-voice-relay", "enable-voice-remote-control", "enable-audio-transcription"}
	for _, tc := range []struct {
		name   string
		remote []auth.MendelFlag
	}{
		{name: "offline"},
		{name: "remote disabled", remote: []auth.MendelFlag{
			{Name: "enable-voice-relay", Disabled: true},
			{Name: "enable-voice-remote-control", Disabled: true},
			{Name: "enable-audio-transcription", Disabled: true},
			{Name: "unrelated", Disabled: true},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installMendelFetcher(t, tc.remote)
			original := Answer(context.Background(), "")
			before := append([]Experiment(nil), original.ExperimentConfig.Experiments...)
			enabled := WithLiveVoice(original)
			if !reflect.DeepEqual(before, original.ExperimentConfig.Experiments) {
				t.Fatal("mutated original flags")
			}
			for _, key := range keys {
				count := 0
				for _, experiment := range enabled.ExperimentConfig.Experiments {
					if experiment.KeyString != key {
						continue
					}
					count++
					if experiment.Disabled || experiment.Source != experimentSourceLanguageServer {
						t.Errorf("invalid override: %+v", experiment)
					}
				}
				if count != 1 {
					t.Errorf("%s occurs %d times", key, count)
				}
			}
			var unrelated []Experiment
			for _, experiment := range enabled.ExperimentConfig.Experiments {
				if !slices.Contains(keys, experiment.KeyString) {
					unrelated = append(unrelated, experiment)
				}
			}
			var want []Experiment
			for _, experiment := range before {
				if !slices.Contains(keys, experiment.KeyString) {
					want = append(want, experiment)
				}
			}
			if !reflect.DeepEqual(unrelated, want) {
				t.Fatal("changed unrelated experiments")
			}
			if !reflect.DeepEqual(enabled, WithLiveVoice(enabled)) {
				t.Fatal("override is not idempotent")
			}
		})
	}
}
