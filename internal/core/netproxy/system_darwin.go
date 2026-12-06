//go:build darwin

package netproxy

import (
	"context"
	"os/exec"
	"time"
)

// readSystemProxy asks System Settings, through scutil, for the active
// proxy. A machine with no proxy answers with enable flags at 0, and a
// machine with scutil missing (a stripped image) answers with an error;
// both mean "no system proxy".
func readSystemProxy() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
	if err != nil {
		return ""
	}
	return parseScutilProxy(string(out))
}
