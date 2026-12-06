package agentserver

// autoReview: the ACP extension that tells a client the agent can review tool
// calls itself.
//
// 【一手】 agy 1.5.25 changelog: "Added `autoReview` metadata in `agy acp`
// (advertised via `agentCapabilities._meta.antigravity.autoReview` in
// `initialize` and attached to `tool_call` notifications and
// `session/request_permission` requests in `auto` and `accept-edits` modes) so
// ACP clients can distinguish auto-approved tool calls from escalated ones and
// inspect the escalation trigger."
//
// Measured 2026-12-05 against agy 1.5.25 (`agy acp --stdio`, driven by a stdio
// client over the repo's own CloudCode mock, devutils/refcapture):
//
//   - `initialize` carries the flag as a *boolean* member of the `antigravity`
//     meta object the clone already sends, and carries it in every mode:
//
//     "_meta": {"antigravity": {"tier": true,
//     "systemPrompt": {"append": true},
//     "autoReview": true}}
//
//   - In `auto` mode an auto-approved `run_command` produced a `tool_call`
//     notification with NO `_meta` at all:
//
//     {"sessionUpdate": "tool_call", "toolCallId": "call_…",
//     "name": "run_command", "status": "in_progress", "kind": "execute", …}
//
//   - In `default` and `accept-edits` mode a workspace write was auto-approved
//     as well and likewise carried no `_meta`, and no
//     `session/request_permission` was sent in any run.
//
// So the per-call half of the bullet is NOT reproduced here: emitting an
// `autoReview` marker on a tool call or a permission request would contradict
// the capture. The reference binary does carry an `AutoReview` field tagged
// `json:"autoReview,omitempty"` for those messages, so the key exists, but no
// fixture shows it populated or shows what an escalation trigger looks like.
// Both are recorded gaps in docs/cycles/cycle-390-agy-1.5.25-alignment.
//
// What this file provides is the one measured half: the capability flag.
const autoReviewCapabilityMeta = `{"tier":true,"systemPrompt":{"append":true},"autoReview":true}`
