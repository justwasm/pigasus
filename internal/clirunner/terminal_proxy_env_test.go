package clirunner

import (
	"os"
	"testing"

	"github.com/justwasm/pigasus/internal/infra/agyproxy"
)

func TestClearAutoInjectedTerminalProxyEnv(t *testing.T) {
	t.Setenv(agyproxy.EnvTerminalProxy, "http://127.0.0.1:54321")
	t.Setenv("CLOUD_CODE_URL", "http://127.0.0.1:54321")

	clearAutoInjectedTerminalProxyEnv()

	if got := os.Getenv("CLOUD_CODE_URL"); got != "" {
		t.Fatalf("CLOUD_CODE_URL = %q, want cleared when matching %s", got, agyproxy.EnvTerminalProxy)
	}
	if got := os.Getenv(agyproxy.EnvTerminalProxy); got != "" {
		t.Fatalf("%s = %q, want cleared", agyproxy.EnvTerminalProxy, got)
	}

	// Explicit user override to a different URL must be preserved.
	t.Setenv(agyproxy.EnvTerminalProxy, "http://127.0.0.1:54321")
	t.Setenv("CLOUD_CODE_URL", "http://127.0.0.1:61111")

	clearAutoInjectedTerminalProxyEnv()

	if got := os.Getenv("CLOUD_CODE_URL"); got != "http://127.0.0.1:61111" {
		t.Fatalf("CLOUD_CODE_URL = %q, want explicit override preserved", got)
	}
}
