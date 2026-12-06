// subcommand_rc_list.go — `pigasus remote-control list`.
//
// Lists the instances registered to the signed-in account, so a user can pick a
// remote host by name instead of pasting a UUID. This is the discovery half of
// remote control: the daemon side (`start`/`stop`/`status`) makes *this* machine
// findable, and `list` shows the machines that are findable.
//
// Evidence:
//
//	POST https://antigravity.google.com/$rpc/devtools_jetski_boq_api_proto.ApiService/ListInstances
//	content-type: application/json+protobuf
//	authorization: Bearer <CLI OAuth>      ← no API key; see meshdial
//	[]
//
//	→ [[[uuid, [name, version], status, [sec, nanos]], …], maxConnectedInstances]
//
// InstanceStatus: 0 UNSPECIFIED, 1 CONNECTED, 2 DISCONNECTED, 3 IDLE.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/justwasm/pigasus/internal/infra/meshdial"
)

// statusLabel renders an InstanceStatus the way the dashboard does.
func statusLabel(status int) string {
	switch status {
	case meshdial.StatusConnected:
		return "CONNECTED"
	case meshdial.StatusDisconnected:
		return "DISCONNECTED"
	case 3:
		return "IDLE"
	default:
		return "UNSPECIFIED"
	}
}

func usageRCList(name string) string {
	return fmt.Sprintf(`Usage: %s remote-control list [flags]

List the machines registered to the signed-in account.

Only a CONNECTED machine can be driven: it is the one running a daemon with
mesh signaling. Pick one by name (or id) to drive its terminals with /terminal
in a TUI started with --remote-host.

Flags:
  --json      Emit JSON instead of a table
  --timeout   How long to wait for the account's instance list (default 20s)
  -h, --help  Show help
`, name)
}

func runRCList(j *JetskiCLI, args []string) error {
	usage := usageRCList(j.Name)
	asJSON := false
	timeout := 20 * time.Second
	for i := 0; i < len(args); i++ {
		a := args[i]
		if eq := strings.IndexByte(a, '='); eq >= 0 {
			a = a[:eq]
		}
		switch a {
		case "-h", "--help":
			fmt.Fprint(j.ErrOut, usage)
			return nil
		case "--json":
			asJSON = true
		case "--timeout":
			if i+1 >= len(args) {
				return ExitCodeError(2, "Error: --timeout needs a duration")
			}
			i++
			d, err := time.ParseDuration(args[i])
			if err != nil {
				return ExitCodeError(2, fmt.Sprintf("Error: --timeout: %v", err))
			}
			timeout = d
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	instances, err := meshdial.ListInstances(ctx)
	if err != nil {
		return ExitCodeError(1, fmt.Sprintf("Error: cannot list instances: %v", err))
	}

	if asJSON {
		out, err := json.MarshalIndent(instances, "", "  ")
		if err != nil {
			return ExitCodeError(1, fmt.Sprintf("Error: encode: %v", err))
		}
		fmt.Fprintln(j.Out, string(out))
		return nil
	}

	if len(instances) == 0 {
		fmt.Fprintln(j.Out, "No machines registered to this account.")
		fmt.Fprintln(j.Out, "Start one with: "+j.Name+" remote-control start")
		return nil
	}
	fmt.Fprintf(j.Out, "%-46s %-28s %-16s %s\n", "ID", "NAME", "VERSION", "STATUS")
	connected := 0
	for _, in := range instances {
		if in.Status == meshdial.StatusConnected {
			connected++
		}
		fmt.Fprintf(j.Out, "%-46s %-28s %-16s %s\n", in.ID, in.Name, in.Version, statusLabel(in.Status))
	}
	fmt.Fprintf(j.Out, "\n%d of %d CONNECTED\n", connected, len(instances))
	return nil
}
