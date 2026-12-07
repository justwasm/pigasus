package agyproxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justwasm/pigasus/endpoints"
	"github.com/justwasm/pigasus/internal/features/models"
)

func TestResolveDefaultUpstreamIgnoresTerminalProxyLoop(t *testing.T) {
	t.Setenv(EnvTerminalProxy, "http://127.0.0.1:54321")
	t.Setenv("CLOUD_CODE_URL", "http://127.0.0.1:54321")

	if got := resolveDefaultUpstream(); got != endpoints.DefaultCloudCode {
		t.Fatalf("resolveDefaultUpstream() = %q, want %q when CLOUD_CODE_URL matches %s", got, endpoints.DefaultCloudCode, EnvTerminalProxy)
	}

	// An explicit user override to a different URL still wins.
	t.Setenv("CLOUD_CODE_URL", "http://127.0.0.1:61111")
	if got := resolveDefaultUpstream(); got != "http://127.0.0.1:61111" {
		t.Fatalf("resolveDefaultUpstream() = %q, want explicit CLOUD_CODE_URL", got)
	}
}

func TestStartEmbeddedNeverLogsToStderrAndReloadsModels(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENAGY_CONFIG_HOME", dir)
	t.Setenv("OPENAGY_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("OPENAGY_PROVIDERS_CONFIG", filepath.Join(dir, "providers.json"))
	t.Setenv("OPENAGY_CAPTURE_DIR", "")
	t.Setenv(EnvLog, "stderr")

	// Capture os.Stderr to verify StartEmbedded never writes to fd 2.
	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	defer func() {
		os.Stderr = origStderr
	}()

	srv, addr, cleanup, err := StartEmbedded()
	if err != nil {
		_ = w.Close()
		t.Fatalf("StartEmbedded: %v", err)
	}
	defer cleanup()

	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("StartEmbedded addr = %q, want 127.0.0.1:<port>", addr)
	}

	// Write providers.json AFTER StartEmbedded started and verify /v1/models sees it dynamically.
	providersJSON := `{
  "providers": {
    "local": {
      "type": "openai",
      "base_url": "http://127.0.0.1:11434/v1",
      "api_key": "-",
      "models": [
        {
          "id": "dynamic-qwen",
          "model": "qwen3:8b",
          "name": "Dynamic Qwen"
        }
      ]
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "providers.json"), []byte(providersJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	models.InvalidateProvidersCache()

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/models = %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range payload.Data {
		if item.ID == "dynamic-qwen" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("dynamic model missing from /v1/models after StartEmbedded: %s", rec.Body.String())
	}

	_ = w.Close()
	buf := make([]byte, 4096)
	n, _ := r.Read(buf)
	_ = r.Close()
	if n > 0 {
		t.Fatalf("StartEmbedded wrote to stderr despite embedded mode: %q", string(buf[:n]))
	}
}
