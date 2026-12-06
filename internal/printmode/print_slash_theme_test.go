package printmode

import (
	"encoding/json"
	"flag"
	"io"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/core/backend"
)

const themePrintRejection = "/theme is not available in print mode (it configures the TUI color scheme); pass --disable-slash-commands to send /theme to the model as literal text"

// TestRunThemeRejectedBeforeBackend covers the name-only rejection in every output format.
func TestRunThemeRejectedBeforeBackend(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	prompts := []string{"/theme", "/theme light", "/theme bogus", "/theme tokyo night"}
	calls := 0
	originalPicker := BackendPicker
	BackendPicker = func(fs *flag.FlagSet, modelName string, w io.Writer) backend.Client {
		calls++
		return backend.NewMock()
	}
	t.Cleanup(func() { BackendPicker = originalPicker })

	for _, format := range []string{printFormatText, printFormatJSON, printFormatStreamJSON} {
		for _, prompt := range prompts {
			t.Run(format+"/"+strings.TrimPrefix(prompt, "/"), func(t *testing.T) {
				var out strings.Builder
				fs := newStandardFlagSetForTest(t, []string{"--output-format", format})
				err := Run(&out, prompt, fs)
				if err == nil {
					t.Fatal("Run returned nil; want print-mode rejection")
				}
				if code, ok := cli.ExitCodeOf(err); !ok || code != 2 {
					t.Fatalf("exit code = %d (ok=%v), want 2", code, ok)
				}
				if got := err.Error(); got != "error: "+themePrintRejection {
					t.Errorf("error = %q, want %q", got, "error: "+themePrintRejection)
				}
				if calls != 0 {
					t.Fatalf("backend picker called %d times for a local rejection", calls)
				}
				if format == printFormatText {
					if out.Len() != 0 {
						t.Errorf("text rejection wrote stdout %q, want empty", out.String())
					}
					return
				}

				var env jsonEnvelope
				if format == printFormatStreamJSON {
					lines := strings.Split(strings.TrimSpace(out.String()), "\n")
					if len(lines) != 1 {
						t.Fatalf("stream emitted %d lines, want only the result: %q", len(lines), out.String())
					}
					var event jsonStreamEvent
					if err := json.Unmarshal([]byte(lines[0]), &event); err != nil {
						t.Fatalf("stream rejection = %q: %v", lines[0], err)
					}
					if event.Event != streamEventResult || event.Result == nil || event.Command != nil {
						t.Fatalf("stream event = %+v, want only an error result", event)
					}
					env = *event.Result
				} else if err := json.Unmarshal([]byte(out.String()), &env); err != nil {
					t.Fatalf("JSON rejection = %q: %v", out.String(), err)
				}
				if env.Status != printStatusError || env.Error != themePrintRejection {
					t.Errorf("rejection envelope = %+v", env)
				}
				if env.Command != nil || env.Response != "" || env.NumTurns != 0 || env.Usage != (jsonUsage{}) {
					t.Errorf("rejection carries a command or model result: %+v", env)
				}
			})
		}
	}
}

// TestDispatchThemeDisableSlashCommands preserves literal forwarding without validating schemes.
func TestDispatchThemeDisableSlashCommands(t *testing.T) {
	fs := newStandardFlagSetForTest(t, []string{"--disable-slash-commands"})
	for _, prompt := range []string{"/theme", "/theme light", "/theme bogus", "/theme tokyo night"} {
		t.Run(prompt, func(t *testing.T) {
			if got := dispatchPrintSlash(prompt, fs); got.Handled || got.Err != nil || got.Prompt != "" {
				t.Errorf("dispatchPrintSlash(%q) = %+v, want literal forwarding", prompt, got)
			}
		})
	}
}
