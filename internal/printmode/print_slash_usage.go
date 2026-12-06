package printmode

import (
	"context"

	"github.com/justwasm/pigasus/internal/features/auth"
)

// The `/usage` slash command and the `usage` subcommand answer with the same
// payload — agy 1.5.22's release notes say so in as many words ("matching
// `agy -p \"/usage\"`"). The shape therefore lives once, in
// internal/features/auth (both `internal/cli` and `internal/printmode` are
// entry hosts and may not import each other), and this file is the slash
// command's thin binding to it.

// jsonUsageBucket, jsonUsageGroup and jsonUsagePayload are aliases so the
// slash command's payload keeps the name the print-mode tests and envelope
// code already use.
type jsonUsageBucket = auth.UsageBucket
type jsonUsageGroup = auth.UsageGroup
type jsonUsagePayload = auth.UsagePayload

// printSlashUsagePayload is the frozen `/usage` answer (the static capture).
func printSlashUsagePayload() jsonUsagePayload {
	return auth.StaticUsagePayload()
}

// liveOrStaticUsagePayload asks the live quota service, falling back to the
// frozen capture.
func liveOrStaticUsagePayload() jsonUsagePayload {
	return auth.LiveOrStaticUsagePayload(context.Background())
}

// printSlashUsage renders the frozen payload as the text answer.
func printSlashUsage() string {
	return printSlashUsageWithPayload(printSlashUsagePayload())
}

// printSlashUsageWithPayload renders a payload as the text answer.
func printSlashUsageWithPayload(payload jsonUsagePayload) string {
	return auth.FormatUsageText(payload)
}
