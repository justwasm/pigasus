package tui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/justwasm/pigasus/internal/cli"
	"github.com/justwasm/pigasus/internal/core/backend"
	"github.com/justwasm/pigasus/internal/core/wirelog"
	"github.com/justwasm/pigasus/internal/features/models/configtest"
	"github.com/justwasm/pigasus/internal/infra/backend/backendselect"
)

// TestRequestsRecordingAtTUIStartup checks both entries in fresh processes so
// another test cannot hide a missing call to the process-global recorder.
func TestRequestsRecordingAtTUIStartup(t *testing.T) {
	const childMode = "PIGASUS_TEST_REQUESTS_STARTUP"
	mode := os.Getenv(childMode)
	if mode == "" {
		for _, entry := range []string{"standalone", "embedded"} {
			t.Run(entry, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRequestsRecordingAtTUIStartup$", "-test.count=1")
				cmd.Env = append(os.Environ(), childMode+"="+entry)
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s startup: %v\n%s", entry, err, output)
				}
			})
		}
		return
	}
	assertRequestsAtStartup(t, mode)
}

// assertRequestsAtStartup sends a real exchange and inspects the rendered views.
func assertRequestsAtStartup(t *testing.T, mode string) {
	t.Helper()
	if backendselect.RecordingEnabled() {
		t.Fatal("recorder already enabled before TUI startup")
	}

	cycle196TestHome(t, nil)
	t.Setenv("OPENAGY_BACKEND", "gateway")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"startup reply\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	configtest.WriteProviders(t, fmt.Sprintf(`{"providers":{"fixture":{"type":"openai","base_url":%q,"models":[{"id":"requests-startup-fixture","name":"Requests Startup Fixture","model":"startup-upstream"}]}}}`, server.URL+"/v1"))

	m, be := requestsStartupModel(t, mode)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	chunks, err := be.Stream(ctx, backend.StreamRequest{Messages: []backend.Message{{Role: "user", Content: "startup request"}}})
	if err != nil {
		t.Fatal(err)
	}
	var reply strings.Builder
	for chunk := range chunks {
		if chunk.Error != nil {
			t.Fatal(chunk.Error)
		}
		reply.WriteString(chunk.Text)
	}
	if reply.String() != "startup reply" {
		t.Fatalf("reply = %q", reply.String())
	}
	if records := wirelog.Shared().Records(); len(records) != 1 {
		t.Fatalf("recorded %d exchanges after %s startup, want 1", len(records), mode)
	}

	m.viewport.width, m.viewport.height = 140, 60
	if !m.openSlashPanelArgs("logs", "requests") {
		t.Fatal("Requests did not open")
	}
	frame := ansi.Strip(m.View().Content)
	for _, want := range []string{"1 exchange(s)", "/v1/chat/completions", "200"} {
		if !strings.Contains(frame, want) {
			t.Errorf("Requests missing %q:\n%s", want, frame)
		}
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	frame = ansi.Strip(m.View().Content)
	for _, want := range []string{"startup request", "startup reply", "startup-upstream"} {
		if !strings.Contains(frame, want) {
			t.Errorf("request reader missing %q:\n%s", want, frame)
		}
	}
}

// requestsStartupModel constructs the session through the selected host entry.
func requestsStartupModel(t *testing.T, mode string) (*RootModel, backend.Client) {
	t.Helper()
	args := []string{"--model", "requests-startup-fixture"}
	if mode == "embedded" {
		embedded, err := NewEmbeddedModel(EmbeddedOptions{Workspace: t.TempDir(), Args: args})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(embedded.Close)
		return embedded.RootModel, embedded.turn.Backend()
	}
	fs := cli.NewFlagSet("pigasus", append(cli.StandardFlags(), cli.ExtraFlags()...))
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	modelName, _, _, be := resolveTUIModelAndBackend(fs)
	return newRootModel(be, "fixture@example.test", modelName, "", t.TempDir(), false), be
}
