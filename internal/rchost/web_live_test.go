package rchost

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/features/auth"
	"github.com/justwasm/pigasus/internal/remotecontrol"
	"github.com/justwasm/pigasus/internal/remotecontrol/mendel"
)

// TestWebLiveMendelAnswer exercises the web host through the serialized RPC answer.
func TestWebLiveMendelAnswer(t *testing.T) {
	old := mendel.Fetcher
	t.Cleanup(func() { mendel.Fetcher = old })
	mendel.Fetcher = func(context.Context, string) ([]auth.MendelFlag, error) {
		return []auth.MendelFlag{
			{Name: "enable-voice-relay", Disabled: true},
			{Name: "enable-voice-remote-control", Disabled: true},
			{Name: "enable-audio-transcription", Disabled: true},
		}, nil
	}
	for _, desktop := range []bool{false, true} {
		for _, live := range []bool{false, true} {
			t.Run(fmt.Sprintf("desktop=%v/live=%v", desktop, live), func(t *testing.T) {
				raw, proc, _, err := buildWebDispatcher(t.TempDir(), "127.0.0.1:0", remotecontrol.NewSessionState(cli.ReferenceVersion), "", desktop, live)
				if err != nil {
					t.Fatal(err)
				}
				if proc != nil {
					t.Fatal("unexpected reference process")
				}
				dispatcher := raw.(*remotecontrol.Dispatcher)
				if dispatcher.MendelUserAgent() != desktopMendelUserAgent(desktop) {
					t.Fatal("live changed product identity")
				}
				text, err := dispatcher.DispatchDirect(context.Background(), "GetMendelFlags", "{}")
				if err != nil {
					t.Fatal(err)
				}
				var flags mendel.Flags
				if err := json.Unmarshal([]byte(text), &flags); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"enable-voice-relay", "enable-voice-remote-control", "enable-audio-transcription"} {
					count := 0
					for _, experiment := range flags.ExperimentConfig.Experiments {
						if experiment.KeyString == key {
							count++
							if experiment.Disabled == live {
								t.Errorf("%s disabled=%v, live=%v", key, experiment.Disabled, live)
							}
						}
					}
					if count != 1 {
						t.Errorf("%s occurs %d times", key, count)
					}
				}
			})
		}
	}
}

// TestWebLiveRejectsReferenceBackend ensures failure happens before any reference dial.
func TestWebLiveRejectsReferenceBackend(t *testing.T) {
	_, _, _, err := buildWebDispatcher(t.TempDir(), "", remotecontrol.NewSessionState("test"), "127.0.0.1:1", false, true)
	if err == nil {
		t.Fatal("accepted live override for reference backend")
	}
}
