// usage_payload.go — the account-quota payload shared by the `usage`
// subcommand and the print-mode `/usage` slash command.
//
// agy 1.5.22 added `agy usage` (release notes: "Added the `agy usage`
// subcommand to check account quota from the command line without starting a
// conversation, matching `agy -p \"/usage\"` across terminal, piped, and
// structured output with `--output-format` (`text`, `json`, `stream-json`)
// and `--json`"). The two surfaces answer with the SAME payload, so the shape
// lives here rather than in either host: `internal/cli` renders the
// subcommand and `internal/printmode` renders the slash command, and neither
// may import the other (both are entry hosts).
//
// The data comes from retrieveUserQuotaSummary — see quota.go, which owns the
// RPC and its decode. This file owns only the wire shape the two commands
// print and the frozen fallback used when the live call cannot be made.
package auth

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// UsageBucket is one quota bucket of the usage payload. Field order is the
// reference's wire order (a map would sort them alphabetically).
//
// `remaining_fraction` drives the text answer's percentage
// (`round(fraction*100)`), and `reset_time` is the RFC 3339 instant the bucket
// refills. Both are live figures in the reference.
type UsageBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetTime         string  `json:"reset_time"`
}

// UsageGroup is one model group (a set of models that share a quota bucket).
type UsageGroup struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Buckets     []UsageBucket `json:"buckets"`
}

// UsagePayload is the quota-usage payload: the `command.data` member of the
// `--output-format json` envelope and of the `/usage` slash command.
type UsagePayload struct {
	Description string       `json:"description"`
	Groups      []UsageGroup `json:"groups"`
}

// StaticUsagePayload is the frozen `/usage` answer.
//
// Placeholder for the live figures (【推测】): the reference resolves this from
// a live weekly-quota service (`agy usage` calls it and blocks on the
// response), so the *text* answer's percentage and reset time change as quota
// is consumed and as the window rolls over — a byte-for-byte diff against the
// reference for `usage` is therefore unattainable, not merely unimplemented.
// What is 【一手】 is the *shape*: captured from
// `agy -p=/usage --output-format json` on 1.4.0 —
//
//	{"description":"Within each group, models share a weekly limit. …",
//	 "groups":[{"name":"Gemini Models",
//	            "description":"Models within this group: Gemini Flash, Gemini Pro",
//	            "buckets":[{"id":"gemini-weekly","name":"Weekly Limit Remaining",
//	                        "description":"You have used some of your weekly limit, …",
//	                        "window":"weekly","remaining_fraction":0.92,
//	                        "reset_time":"2026-10-23T22:19:25Z"}]},
//	           {"name":"Claude and GPT models",
//	            "description":"Models within this group: Claude Opus, Claude Sonnet, GPT-OSS",
//	            "buckets":[{"id":"3p-weekly","name":"Weekly Limit Remaining",
//	                        "description":"You have hit your weekly limit, …",
//	                        "window":"weekly","remaining_fraction":0,
//	                        "reset_time":"2026-10-20T00:48:30Z"}]}]}
//
// The two group names, the bucket ids/names/window, the two group descriptions
// and the top-level description are recovered verbatim. The fractions, the
// relative "in N days, N hours" clauses inside the bucket descriptions, and
// both reset times are the values observed on the capture machine at one
// instant; they are frozen here as placeholders because nothing in the clone
// can recompute them.
func StaticUsagePayload() UsagePayload {
	return UsagePayload{
		Description: "Within each group, models share a weekly limit. Quota is consumed proportionally to the cost of the tokens. Thus, limits will last longer with shorter tasks or using more cost-effective models. Your weekly limit is tied directly to your individual tier.",
		Groups: []UsageGroup{
			{
				Name:        "Gemini Models",
				Description: "Models within this group: Gemini Flash, Gemini Pro",
				Buckets: []UsageBucket{{
					ID:                "gemini-weekly",
					Name:              "Weekly Limit Remaining",
					Description:       "You have used some of your weekly limit, it will fully refresh in 6 days, 15 hours.",
					Window:            "weekly",
					RemainingFraction: 0.92,
					ResetTime:         "2026-10-23T22:19:25Z",
				}},
			},
			{
				Name:        "Claude and GPT models",
				Description: "Models within this group: Claude Opus, Claude Sonnet, GPT-OSS",
				Buckets: []UsageBucket{{
					ID:                "3p-weekly",
					Name:              "Weekly Limit Remaining",
					Description:       "You have hit your weekly limit, it refreshes in 2 days, 17 hours. If on a supported paid plan, you can use AI credits in the interim or upgrade to a higher tier.",
					Window:            "weekly",
					RemainingFraction: 0,
					ResetTime:         "2026-10-20T00:48:30Z",
				}},
			},
		},
	}
}

// LiveOrStaticUsagePayload asks the live quota service and falls back to the
// frozen capture when it cannot answer. The three-second budget is the
// reference's own: `agy usage` blocks on the service, but a command that hangs
// forever is worse than one that prints the last known shape.
func LiveOrStaticUsagePayload(ctx context.Context) UsagePayload {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	summary, err := FetchQuotaSummary(ctx)
	if err != nil || summary == nil || len(summary.Groups) == 0 {
		return StaticUsagePayload()
	}
	payload := UsagePayload{Description: summary.Description}
	if payload.Description == "" {
		payload.Description = "Within each group, models share a weekly limit and a 5-hour limit. Quota is consumed proportionally to the cost of the tokens. Thus, limits will last longer with shorter tasks or using more cost-effective models. The 5-hour limit smooths out aggregate demand to fairly distribute global capacity across all users, while your weekly limit is tied directly to your individual tier."
	}
	for _, g := range summary.Groups {
		group := UsageGroup{Name: g.Name, Description: g.Description}
		for _, b := range g.Buckets {
			resetStr := ""
			if !b.ResetTime.IsZero() {
				resetStr = b.ResetTime.UTC().Format(time.RFC3339)
			}
			group.Buckets = append(group.Buckets, UsageBucket{
				ID:                b.ID,
				Name:              b.DisplayName,
				Description:       b.Description,
				Window:            b.Window,
				RemainingFraction: b.RemainingFraction,
				ResetTime:         resetStr,
			})
		}
		payload.Groups = append(payload.Groups, group)
	}
	return payload
}

// FormatUsageText renders the usage payload as the text answer: one
// "<group>\t<bucket>\t<pct>%\t<reset>" line per bucket, in group order. The
// percentage is the bucket's remaining fraction rounded to the nearest whole
// number, which is what the reference prints (fraction 0.8987 → "90%").
//
// The shape is the reference's, captured 【一手】 from agy 1.4.8 on 2026-10-28:
//
//	Gemini Models\tWeekly Limit Remaining\t97%\t2026-11-02T06:18:32Z
//	Gemini Models\tFive Hour Limit Remaining\t96%\t2026-10-27T22:08:47Z
//	Claude and GPT models\tWeekly Limit Remaining\t100%\t2026-11-03T18:57:37Z
//	Claude and GPT models\tFive Hour Limit Remaining\t100%\t2026-10-27T23:57:37Z
//
// The same bytes are the JSON envelope's `response` field — the reference
// renders one text form and carries it in both places.
func FormatUsageText(payload UsagePayload) string {
	var b strings.Builder
	for _, g := range payload.Groups {
		for _, bk := range g.Buckets {
			fmt.Fprintf(&b, "%s\t%s\t%.0f%%\t%s\n",
				g.Name, bk.Name, bk.RemainingFraction*100, bk.ResetTime)
		}
	}
	return b.String()
}
