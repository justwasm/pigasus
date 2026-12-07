package rchost

import (
	"testing"

	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirelog"
	"github.com/justwasm/pigasus/internal/remotecontrol"
)

// TestServeDispatcherArmsRequestsBeforeBuildingTheBackend is the regression for
// the /logs Requests view reading empty in `pigasus web`.
//
// The recorder is opt-in and reaches clients through a package-level switch, so
// a host that never arms it sends every request through a plain transport. The
// view then lists nothing, which reads exactly like "no requests happened" while
// turns are running. `serve` and `web` share this constructor, so the arming has
// to happen here, and it has to happen before the first backend client exists.
//
// The order is what this test pins, and it is why the arming goes through
// armRequestRecording rather than backendselect.EnableRecording directly:
// EnableRecording is a sync.Once, so once any test in this package has armed the
// process, RecordingEnabled() answers true no matter what this constructor did,
// and a test that only checked it would pass for the wrong reason.
func TestServeDispatcherArmsRequestsBeforeBuildingTheBackend(t *testing.T) {
	t.Setenv("ANTIGRAVITY_HOME", t.TempDir())
	t.Setenv("OPENAGY_CONFIG_HOME", t.TempDir())

	order := make([]string, 0, 2)

	prevArm := armRequestRecording
	armRequestRecording = func() *wirelog.Store {
		order = append(order, "arm")
		return prevArm()
	}
	t.Cleanup(func() { armRequestRecording = prevArm })

	prevPicker := BackendPickerErr
	BackendPickerErr = func(string) (backend.Client, error) {
		order = append(order, "backend")
		return backend.NewMock(), nil
	}
	t.Cleanup(func() { BackendPickerErr = prevPicker })

	if _, err := buildServeDispatcherWithOptions(
		t.TempDir(), "127.0.0.1:0",
		remotecontrol.NewSessionState(cli.ReferenceVersion),
		"", "", serveDispatcherOptions{},
	); err != nil {
		t.Fatalf("build dispatcher: %v", err)
	}

	if len(order) < 2 {
		t.Fatalf("constructor reached %v, want the recorder armed and then a backend built", order)
	}
	if order[0] != "arm" {
		t.Fatalf("request recording was armed %v; the backend client is built first, so its transport would not record", order)
	}
}
