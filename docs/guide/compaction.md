# Compaction

> The actor's step-boundary checkpoint, the reference's per-model policy, and
> what is still unaligned.

## 1. Where it runs

Automatic compaction is a **checkpoint at a tool-step boundary, inside the
turn** — not a post-turn reset. The sequence is:

```text
step N completes tool calls
  -> actor asks TurnConfig.Checkpoint(probe)
  -> host policy decides (hard limit, soft threshold, step gate)
  -> summariser writes the continuation summary
  -> actor records a Checkpoint boundary
  -> the same turn calls the model again with:
       "# Resuming from a compaction" + the moving window
```

The turn is never cancelled by a checkpoint. `FinalOutput` keeps the text the
user already saw, and `TurnRecord.Steps` keeps every model/tool step; the
checkpoint is a separate trajectory record (`actor.Checkpoint`), not a turn
step.

The seam lives in `actor` (`TurnConfig.Checkpoint`); the policy lives in
`internal/features/checkpoint`; the reference's per-model numbers live in
`internal/features/models/modelctx`; the prompt/resume/accounting live in
`internal/core/compaction`.

## 2. The reference's policy

The profile is `CascadeConfig.checkpoint_config`. The fields the clone reads:

| field | behaviour |
|---|---|
| `enabled` | master switch |
| `strategy` | `SAME_MODEL` (session model), `SINGLE_PROMPT` (`checkpoint_model`), `UNSPECIFIED` |
| `max_token_limit` | effective window = `min(model input limit, max_token_limit)` |
| `max_output_tokens` | reserve held back for the next step |
| `token_threshold` | soft trigger (50 000 in every shipped payload; consumer not located; the clone keeps it **off by default**) |
| `max_overhead_ratio` | base-context budget (0.15; consumer not located) |
| `moving_window_size` | steps kept outside the summary (1 in every payload) |
| `checkpoint_model` | `MODEL_PLACEHOLDER_M50` = `gemini-3.1-flash-lite` |
| `use_last_planner_model` | overrides `checkpoint_model` |
| `is_sync` | `true` for `SAME_MODEL`, `false` for most `SINGLE_PROMPT`/`UNSPECIFIED` |
| `max_user_requests` | cap on the resume block's request list (10) |
| `include_last_user_message` | keep the last user message outside the summary |
| `include_conversation_log` | add the fixed `# Conversation Logs` tail (written when the profile sets it) |
| `include_*_snapshots` | artifact, running-task and subagent sections render from host-supplied refs |
| `retry_config` | checkpoint retries (`max_retries`, initial sleep, multiplier) |
| `session_summary_prompt_override` | the continuation-summary instruction |
| `use_model_reported_token_count` | 1.5.3 sets it `true` on every shipped profile; the policy prefers the model's reported count and falls back to 3 bytes/token |

The step filter is the reference's: it refuses to checkpoint right after a
user-input or model-response step, i.e. automatic checkpoints happen after
tool steps. The clone adds a **hard-limit override**: when the next call cannot
fit, a checkpoint is taken regardless of step type. Without it a single-step
turn or a pure-chat session could overflow before any tool step.

## Opt-in assistant-history trigger

A model in `providers.json` can set `compact_assistant_message_threshold`
alongside `compact_threshold` (which remains a **token** threshold):

```json
{
  "id": "your-model-id",
  "compact_threshold": 32000,
  "compact_assistant_message_threshold": 80
}
```

This is a local active-context policy, **disabled when omitted or nonpositive**.
The value `80` is an example early trigger, not an inferred provider allowance.
It counts assistant-role messages in the actor's checkpoint view, including
textless tool-call batches; parallel calls in one assistant message count once.
It is not HTTP attempts, user turns, lifetime generations, or exact Responses
`input[]` items. Protocol serialization can emit different counts.

The count condition is ORed with the existing token policy and does not use the
soft-token tool-step gate: pure-chat history can trigger it at the start of the
next turn. It waits for a synchronous summary, retaining complete recent steps
only while the remaining assistant history stays below the configured threshold.
The pending user input remains outside the summary. A successful checkpoint
replaces folded history with a resume block; durable history is not discarded.
Progress events use reason `assistant_messages` for count-triggered jobs.

A count-triggered summary is attempted once, without replaying the same history
on failure. If summarization fails, no checkpoint is applied and the next normal model call
is blocked with `ErrCheckpointRequired`; original history remains available.
An already-running async summary is also checked against the latest retained
history before it may be applied. Summary calls still use the existing profile's
model/backend selection and carry their selected history: a provider may reject
the summary too, especially if this option is enabled only after reaching a
remote limit. This trigger does **not** reset a server counter or select another
provider; the one reaction to a provider's own rejection is the measured one
described below. Use a supported `/compact` or a new conversation when the
provider rejects the summary itself.

### The count is a step count, not the provider's item count

The trigger counts assistant-role messages in the actor's checkpoint view: one
per **step**, whether or not that step carried text. The wire is not that
shape. `geminicode`/`gateway` serialise a step as:

| step | local count | wire items |
|---|---|---|
| assistant with text | +1 | 1 `message` |
| assistant, text + 3 calls | +1 | 1 `message` + 3 `function_call` |
| assistant, calls only (textless) | +1 | **0** `message` + N `function_call` |
| assistant, thought only | +1 | **0** items |
| N tool results | 0 | N `function_call_output` |

So the two counts are neither equal nor proportional: a textless tool batch is
1 locally and N on the wire, a 40-way parallel batch is 1 locally and 81 items,
and a thought-only step is 1 locally and 0. Only pure chat (one user, one
assistant) makes them agree, which is exactly where the trigger is precise —
and everywhere else it is a step budget wearing the name of a message budget.

`devutils/xcwireprobe` measures this without the actor: `send` builds the exact
message list and hands it to the product's own gateway encoder, and prints both
the local shape and the upstream's `promptTokens`.

### What the provider actually refuses (measured 2026-12-06)

【一手】 the real xingchi Responses endpoint, through the product's encoder,
with the local triggers removed from the config copy:

| history | msgs | promptTokens | result |
|---|---|---|---|
| 100 assistant, 1 user | 101 | — | 200 |
| 1 assistant, 300 users | 301 | — | 200 |
| 99 / 100 alternating | 199 | 18898 | 200 |
| 100 / 101 alternating | 201 | — | **200** |
| 400 / 401 | 801 | — | 200 |
| 2000 / 2001 | 4001 | 31303 | 200 |
| 5000 / 5001 | 10001 | 52304 | 200 |
| 1 assistant, 40 parallel calls | items 81 | — | 200 |
| 2 assistant, 140 parallel calls | items 282 | — | 200 |

`promptTokens` grows linearly with the message count (about 3.3 tokens each),
which is what proves the whole history reached the model rather than being
trimmed between the probe and the provider.

Two consequences:

- **The `400 session_turn_limit_exceeded` recorded in commit b18004e8 does not
  reproduce on this endpoint today.** Neither the assistant count, the user
  count, the message total nor the item total is refused up to 10 001 messages
  and 282 items. Whatever produced that boundary then is not a property of the
  request shape alone; it may be per-account state, and this measurement cannot
  separate the two. Treat the number as historical, not as a provider constant.
- **The count trigger is still worth keeping**, because it is the only local
  signal that a pure-chat session is growing without bound — but it is a step
  budget. Setting it to the provider's suspected turn cap would be a guess on a
top of a guess.

The rejection path described below stays as written: it reacts to the error if
it ever arrives, and costs nothing when it does not.

### The environment door

`providers.json` only holds models the user configured, so a session on a
catalogue model (Gemini / Claude / GPT through CloudCode) has nowhere to put the
field. `OPENAGY_COMPACT_ASSISTANT_MESSAGE_THRESHOLD` is that door, mirroring
`OPENAGY_COMPACT_TOKEN_THRESHOLD`:

```sh
OPENAGY_COMPACT_ASSISTANT_MESSAGE_THRESHOLD=95 pigasus
```

The environment value wins over the model's own field; zero or an unparsable
value means off.

### When the provider refuses the request

Both triggers are opt-in, so a session that reached a provider's cap before
either was configured — or a provider whose cap is below the configured
threshold — used to end the turn with the provider's 400. The actor now offers
that failed call to the checkpoint seam (`CheckpointProbe.Rejected`), and the
policy answers it once per turn:

- only measured rejections are recognised: 4xx carrying
  `session_turn_limit_exceeded` (xingchi's Responses endpoint at 100 assistant
  messages: 99 → 200, 100 and 101 → 400) or `context_length_exceeded` (the
  OpenAI Responses/Completions code, observed on the same endpoint failing whole
  web turns on 2026-12-06);
- the history is folded as far as it goes, synchronously, **regardless of the
  profile being enabled or the count trigger being set** — the user is already
  at the wall, and a threshold that would fire later cannot help now;
- the step is retried on the resume block. A second refusal after a successful
  fold means the retained context is not the problem, so the turn keeps the
  provider's error rather than folding again;
- an unrelated 4xx, nothing left to fold, or a failed summary all leave the
  provider's own error in place. No checkpoint is invented for those.

What it does not do: it does not recognise other providers' spellings (only
measured tokens are listed, and a wrong match would replace history on an
unrelated failure), and it does not reset a server-side counter.

The refusal is offered to the seam wherever it surfaces. It used to be read only
from `Provider.Generate`, i.e. only when the call never opened a stream, on the
assumption that a request-validation failure always arrives before the stream.
The 2026-12-06 log shows the same endpoint answering `response.failed` with
`context_length_exceeded` at `sequence_number` 4 on an already-open 200 stream;
that path reached `streamError`, which had no rejection case, so the turn failed
with the provider's 400 while carrying nothing the user had seen. `streamError`
now asks the same seam, and the refused step (empty by construction — the refusal
is a validation failure) is discarded before the retry, so the trajectory does not
gain a blank row and the retry does not duplicate text.

A rejection-triggered job emits its progress event with reason
`history_rejected`.

## 2.1. Memory Reclamation (Post-Compaction Heap Release)

Compaction across multi-turn sessions (100+ turns) generates temporary JSON buffers, token arrays, and candidate message blocks that leave large freed heap spans in the Go runtime. 

To prevent memory bloat:
- **Manual `/compact`**: `applyGenericCompactSuccess` in `internal/tui/slash_compact.go` calls `memtrim.Release()` immediately after setting the new single resume turn.
- **Step-Boundary Checkpoints**: `emitCheckpointEvent` in `internal/app/agentturn/actor_adapter.go` triggers `go memtrim.Release()` on `checkpoint.EventEnd` when the checkpoint finishes successfully without abort.
- `memtrim.Release()` executes `runtime/debug.FreeOSMemory()`, returning unmapped virtual memory pages directly to the operating system.

The current baseline is the 1.5.20 document,
`internal/features/models/modelctx/testdata/model_profiles_1.5.20.json`
(98 668 bytes, 13 families, 56 aliases, one variant payload). It differs from
the 1.5.3 document the table used to be pinned to in four ways that matter:

| | 1.5.3 | 1.5.19 |
|---|---|---|
| families | 7 (`M124`, `M408` …) | **13** (`M124`/`M408` retired; `M18`, `M318`, `M417`, `M429`, `M432`, `M465`, `M537`, `M578`, `M667` arrived) |
| aliases | 37 | **56** |
| `max_output_tokens` on `SAME_MODEL` families | 16 384 | **32 768** |
| `use_model_reported_token_count` | true everywhere (1.5.3 change) | true everywhere |

The reserve raise is the one with behaviour behind it: the hard-limit
checkpoint is `window - reserve`, so `gemini-3.8-flash-high` moved from
239 616 to **223 232** — 16 384 tokens earlier. `SINGLE_PROMPT` families kept
16 384 and the gpt-oss profile kept 8 192.

`MODEL_PLACEHOLDER_M578` is a family in the document that ships **no**
checkpointer payload — only `retry_model_capacity_exhausted`. It therefore has
no entry in the clone's table either. 【一手】 the binary carries the message
that covers exactly this case: `Model %s is falling back to a default
checkpoint config. This uses the model's defined maxTokens parameter to define
the MaxTokenLimit.` A profile-less model is a documented state, not a gap.

The payloads still omit `moving_window_size`; the clone keeps the 1.4.4 value
(1) and marks the omission as an open item.

The soft `token_threshold` trigger is **off by default**
(`checkpoint.Config.EnableSoftThreshold`). The 13 automatic checkpoints in the
live 1.5.3 transcript on this machine all fired with `cache_read_tokens` around
252k-255k — hard-limit checkpoints at ~258k context, not 50k soft checkpoints.
Tests that pin the soft path opt in explicitly. Until the threshold's consumer
is located in the binary, firing at 50k would be a guess with visible
consequences (far more frequent summaries).

**Known unknowns** (documented, not guessed):

- the `shouldCheckpoint` sentinel comparison (`+0x10`) was not identified;
- the consumers of `token_threshold` and `max_overhead_ratio` were not located
  (the soft trigger is therefore opt-in, see above);
- the automatic instruction tail was never captured (the clone sends the body
  with **no** on-demand tail);
- the exact runtime semantics of `is_sync` / `full_async` were not observed;
- `include_last_user_message` was only observed on a manual 3.8 checkpoint,
  where it produced no separate section (the last request stayed in
  `# User Requests`); the automatic shape is still unverified;
- `moving_window_size = 0` still has no direct observation (see above).

## 3. What a checkpoint carries

The actor applies `CheckpointDecision`:

```go
type CheckpointDecision struct {
    Apply               bool
    ResumeText          string
    IncludedThroughStep int
    KeepRecent          int
    KeepInput           bool
    ...
}
```

`Trajectory.ToConversationMessages` starts at the latest checkpoint's
`ResumeText` and then includes only steps with a global index greater than
`IncludedThroughStep`. The checkpoint view is grouped by global step so the
policy can cut `moving_window_size` steps out of the summary and keep them in
context. `KeepInput` preserves the current turn's user message when the
checkpoint happened at the start of a turn and the input is still pending.

`ResetEpoch` changes only on `ResetHistory`/`SeedHistory`; a checkpoint bumps
`Revision` but not `ResetEpoch`. `agentturn.Local` uses this to keep its actor
across a checkpoint and rebuild it only when the host replaced the transcript.

## 4. The resume block

`internal/core/compaction` builds the reference's block:

```text
# Resuming from a compaction

<continuation preamble>

# User Requests
1. ...
...

<summary>...</summary>
```

`max_user_requests` is 10; the `<summary>` wrapper comes from the instruction.

When the profile sets `include_conversation_log`, the block ends with the
reference's fixed tail. The paths are the reference's own placeholders — it
does not expand `<appDataDir>` or `<conversation-id>` at checkpoint time:

```text
# Conversation Logs
Start with the compact transcript; if a step has `truncated_fields`, read only that specific line in `transcript_full.jsonl`:
- `<appDataDir>/brain/<conversation-id>/.system_generated/logs/transcript.jsonl`
- `<appDataDir>/brain/<conversation-id>/.system_generated/logs/transcript_full.jsonl`
```

When the host supplies artifacts, the block also carries the captured
snapshot section (header, then one three-line entry per artifact):

```text
You have the N following artifacts written to the artifacts directory:

[ARTIFACT: name]
Path: file:///…
Last Edited: 2026-11-07T16:01:33Z
```

The running-task section (【一手】 the checkpoints from step 23467 of
conversation `43966145-…`) is:

```text
# Running Background Tasks
The following background tasks were running at the time this checkpoint was created.
Use the manage_task tool to interact with them (e.g. to kill them or check their status).

{
  "taskId":  "43966145-…/task-23437",
  "toolName":  "run_command",
  "toolSummary":  "Start proxy on port 19998",
  "description":  "/Users/gear/go/bin/pigasus proxy serve -addr 127.0.0.1:19998",
  "startTime":  "2026-11-03T04:05:44.024948Z",
  "stepIndex":  23437,
  "logUri":  "file:///…/tasks/task-23437.log",
  "isDaemon":  true
}
```

The entries are protojson `TaskSnapshot` objects, pretty-printed with
`Multiline:true` and a two-space indent, joined by newlines. `startTime` is
protojson's timestamp form (0/3/6/9 fractional digits).

The subagent section (【一手】 checkpoint at step 7414 of conversation
`43966145-…`) is:

```text
# Subagents
The following subagents were spawned during this conversation (up to 20).

{
  "spec":  {
    "typeName":  "DeepCoder",
    "role":  "…"
  },
  "result":  {
    "conversationId":  "…",
    "logAbsoluteUri":  "file:///…",
    "workspaceUris":  [
      "file:///…"
    ]
  },
  "spawnStepIndex":  7363
}
```

A subagent's *own* checkpoint is different: its carried half is
`# Parent Agent Messages`, not `# User Requests`. `compaction.ParentBlock`
renders the task the parent gave the child and the parent's later messages,
one `agentmessage.RenderLine` entry each; the child policy receives them
through `checkpoint.Snapshot.ParentMessages`. The capped variant's preamble is
`The following were the most recent messages from your parent agent in
chronological order:`.

When the 20-snapshot cap hides older subagents, the header becomes
`# Subagents (%d total, showing %d most recent)` and the preamble becomes
`The following are the most recent subagents spawned during this conversation.`
## 4.1 Host supply points

The three snapshot sections describe live session state, so the host supplies
them per turn through `agentturn.Env.CheckpointSnapshot`; `Local` copies the
result into the session policy's `checkpoint.Snapshot` before the turn runs.
`checkpoint.Config.Artifacts` / `RunningTasks` / `Subagents` remain the static
form for hosts that do not keep state across turns.

| host | artifacts | running tasks | subagents |
|---|---|---|---|
| TUI (`agentturn.Local`) | `artifacts.List(conversationID)` | `shell.RunningTaskSnapshots` | `subagenttools.Registry.SnapshotSection` |
| agent server / `rchost` | `artifacts.List` | `shell.RunningTaskSnapshots` | `subagenttools.Registry.SnapshotSection` |
| `--print`, `cmd/harness` | none | none | none |

The TUI's `(*RootModel).checkpointSnapshot` and the server's
`(*Session).checkpointSnapshot` supply the same three sections, and a test
pins the server half. The two hosts drive the same engine and a checkpoint is
the only thing that survives a compaction, so a host that forgot the roster
would lose every live subagent's type name, role and transcript URI at the
moment the transcript is truncated.

Both apply the same guard: a checkpoint only describes subagents spawned by
the conversation it belongs to (`Registry.ParentID() == conversationID`), so a
registry owned by another conversation cannot leak its roster in.

`artifacts.List` reads `<appDataDir>/brain/<conversation-id>/<name>.<ext>` and
its `<name>.<ext>.metadata.json` sidecar. A file without the sidecar was not
written through the artifact layer, so it is not listed; `userFacing:false`
is dropped; the timestamp is truncated to whole seconds.

The writer lives in the same package: `artifacts.WriteMetadata` writes the
sidecar, `IsArtifactFile` decides which writes are artifacts (directly in the
artifact directory, not `scratch/` or `.system_generated/`, artifact
extension), and `artifacts.InstallWriteRoot` names the directory as a tool
write root. The native file tools (`create_file` / `write_file` /
`append_file` / `edit_file`) call `filesystem.ArtifactWriteHook`, which the
host installs — so a markdown or HTML file the model writes there is listed.
Shell and script writes bypass the hook, which is the reference's own rule
("not shell or Python scripts, which skip `ArtifactMetadata`").

## The `/artifact` surface

The TUI's `/artifact` panel is the same list, shown as a two-layer surface —
the shape official-docs/cli/artifacts.md documents:

- the **picker**: one row per artifact, the filename **with its extension**
  (`artifact-alignment-plan.md`), the cursor's row marked `›` and carrying an
  inline `open` button; ↑/↓ move the cursor, `ctrl+g` opens the configured
  editor and `enter` opens the viewer. `p` toggles an inline preview under the
  selected row: twelve content rows behind a dim `    │ ` gutter, each cut at
  the preview's width with `…`, then a gutter-less `      ... N more lines`
  when the file has more;
- the **detail viewer**: the selected file full-screen with a **line cursor**
  (`>` in the gutter), a line-number gutter, a
  `[<pct>%  L<cursor>  <start>-<end>/<total>]` counter and a two-row pager
  footer. `j`/`k` (and ↑/↓) move the **cursor**, `g`/`G` go to the first/last
  line, `ctrl+u`/`ctrl+d` move half a page; the window follows the cursor only
  when the cursor would leave it. It takes the whole viewport, the way
  /changelog does; `esc` returns to the picker and a second `esc` leaves the
  panel.

The viewer's shapes are not guessed: they come from a live capture of agy
1.5.17 over a real conversation (`scratch/capture-artifact-viewer.sh`,
`MODE=real`, which drives the binary through `tuialign`'s mock CloudCode
server). The two frames that pin the cursor model are the top of a 102-line
file (`>   1` with `[0%  L1  1-28/102]`) and the same file after `j j j`
(`>   4` with `[0%  L4  1-28/102]` — cursor moved, window did not).

Rows come from `artifacts.List` through `RootModel.ArtifactRefs`, so the panel
shows the current conversation rather than the one it opened on. The empty
frame ("No artifacts") stays byte-identical to the reference capture
(`internal/ui/storybook/testdata/snapshots/panel-artifacts_empty-state.golden`).

The reference's picker also carries a review workflow — `[ ]`/`[✓]`/`[✗]`
markers, `y`/`n` approve/reject, bulk approve — and its viewer offers
`c comment`, `t outline`, `l hide lines` and `/ search`. That state lives in
the agent thread (or in a comment store, outline model and artifact search the
clone does not have), so neither the markers nor those footer keys are painted:
a UI that prints a key it cannot honour is the thing AGENTS.md §13 forbids.
The clone shows, previews, opens and navigates artifacts; the footer names
exactly those bindings.

`h`/`l` are documented as moving between the row's inline buttons, but on
1.5.17 they change nothing: three captures with `l`, `l`, `h` are byte-identical
to the frame before them. The clone therefore does not bind them — the `open`
button is the selected row's "Enter opens the viewer" affordance, and Enter is
what opens it.

A background task records its creating tool, `toolSummary`, `isDaemon` and
global step when it is launched; `RunningTaskSnapshots` skips tasks that
already completed or were killed. A subagent records its spawn step and log
URI at launch; `SnapshotSection` keeps every child (not only the running
ones) and caps the list at 20, newest first.

The block is sent as the first user message after the checkpoint.

## 5. Sync and async

- `SAME_MODEL` profiles (Gemini 3.8) are synchronous: the turn pauses at the
  step boundary, the status row shows `Compacting context…`, and the next call
  starts from the resume block.
- `SINGLE_PROMPT`/`UNSPECIFIED` profiles with `is_sync=false` are allowed to
  run the summary in the background. The actor keeps using the full context
  until the summary is ready; the next `BeforeStep` applies it. A hard-limit
  call waits for the summary (or fails with `ErrCheckpointRequired`).
- The async job snapshots its cut at plan time; steps generated later are not
  folded into a late-arriving summary.

## 6. Persistence and `/resume`

`convstore` treats `CORTEX_STEP_TYPE_CHECKPOINT = 23` as a checkpoint, not a
subagent. The parser reads `CortexStepCheckpoint` from `step_payload` field
30 (`included_step_index_start/end`, `included_step_indices`,
`session_summary`, `user_requests`, `user_intent`). A checkpoint with no
payload is opaque and is ignored.

【一手】 agy 1.5.3, the database behind the live manual `/compact`
(conversation `e9bd3e8a-…`) pins the field numbers: the checkpoint index is
30.1, the summary 30.5 (plain bytes, the whole `<summary>…</summary>`), the
included range 30.11/30.12, and each user request is its own 30.30 entry — a
nested message whose field 1 is the text. (An older cycle guessed 19; no
reference database uses it. The reader keeps 19 only as a fallback for stores
written by that older clone.) The same payload also carries the artifact
snapshot at 30.14, so `/resume` can rebuild the artifact section.

The writer emits that shape. A checkpoint persisted without it is not just
lossy: `Checkpoint()` treats a payload-less type-23 step as an opaque
placeholder, so a clone restart would replay the whole pre-compaction history
instead of the summary. A live pigasus `/compact` on Gemini 3.8 Flash High
confirmed the round trip after the writer was fixed.

The summary is normalized to the `<summary>…</summary>` span before it is
stored. CloudCode can prepend the model's `<think>…</think>` block to the same
stream; the reference's stored summaries never contain it.

`Conversation.Checkpoint()` returns the latest usable boundary.
`Conversation.ChatTurns()` then starts at the resume block and returns only
the user/model steps with `Idx >= IncludedEnd`. `/resume`, `/continue` and
`--continue` therefore seed the model with the compacted context instead of
the full pre-checkpoint history; the transcript shows `Conversation
compacted` and the post-checkpoint steps.

On save, a turn's checkpoint is placed in `convstore.Trajectory.Calls` at the
number of calls that preceded it. `BuildSteps` assigns the step index and sets
`IncludedStart`/`IncludedEnd` (end exclusive), so the next `/resume` reads the
same boundary. The placement is approximate when a checkpoint happens before
a later tool call in the same turn; it preserves the boundary but may put the
marker after the turn's calls.

## 7. Host coverage

| host | checkpoint path |
|---|---|
| TUI / ACP / AHP (`agentturn.Local`) | full policy, `Compact` frames, host session update |
| `--print` (`printmode`) | policy on each actor turn; no UI notice yet |
| `pigasus agent-server` / `rchost` | policy on each remote cascade turn |
| `cmd/harness` | policy on each turn; emits the compaction step and calls `session_before_compact` |
| subagents (`subagenttools.Launch` / `Execute`) | policy when the parent supplies `Deps.Backend` |

`agentturn.Local` keeps one policy (and one emitter) alive across turns for
the same model, so an asynchronous summary that finishes after a turn is
applied by the next one. It also refreshes the policy's snapshot sections from
the host before each turn, so a task or subagent started by an earlier turn
appears in the next checkpoint. Print, remote and harness create a policy per
turn; their asynchronous summaries are lost if the turn ends first, and only
the local hosts have live artifact/task/subagent registries. The synchronous
`SAME_MODEL` profiles (Gemini 3.8) are complete everywhere.

## 8. Manual `/compact`

`/compact` still uses the generic summariser (`compaction.ComputeSummary`, with
the on-demand tail). The TUI replaces the host session, bumps the session
epoch so the local actor rebuilds from the compacted history, and appends a
`StepCheckpoint` to the durable trajectory. It does not yet run through the
actor seam, so the in-flight turn is not involved. The automatic path uses
`compaction.ComputeSummaryAuto`, which sends the instruction body with no
tail.

The manual checkpoint carries the same four tails as the automatic one. A live
`agy 1.5.3` `/compact` on Gemini 3.8 Flash High (conversation
`e9bd3e8a-…`) ended with the artifact section and the fixed `# Conversation
Logs` tail. The profile (3.8's family — `MODEL_PLACEHOLDER_M124` at 1.5.3,
`MODEL_PLACEHOLDER_M318` at 1.5.19) has
`include_conversation_log: false`, so the manual path does **not** consult that
flag; the clone always includes the tail for `/compact`.

The live list also pins the request bookkeeping: `/compact` is itself a user
request, every earlier `/compact` stays in the list, and the list is carried
across the session replacement. The clone therefore seeds the list from the
last persisted checkpoint, appends the session's new user messages, appends
the current `/compact`, and caps at ten. `compaction.UserRequests` ignores the
resume block itself, so a rebuilt actor cannot mistake it for a request.

## 9. A subagent compacts twice over

A subagent's conversation is two conversations in one, and the two halves are
summarized by two different mechanisms — deliberately, because the reference
does it that way:

| half | who summarizes it | where it enters the block |
|---|---|---|
| the parent's task, id and recent messages | nobody — it is carried verbatim | `checkpoint.Snapshot.ParentMessages` → `# Parent Agent Messages` |
| the child's own turns | the model, via `compaction.ComputeSummaryAuto` | the `<summary>` body |

【一手】 agy 1.5.17 keeps them apart rather than composing them. The reference
has a symmetric pair of helpers —

```
utils.CaptureUserRequests            utils.CaptureParentMessages
utils.FormatCheckpointUserRequests   utils.FormatCheckpointParentMessages
```

— feeding two parallel `CortexStepCheckpoint` fields
(`captured_user_requests = 30`, `captured_parent_messages = 31`), and
`ResumeBlock` emits **one or the other**: `ParentMessages` replaces the
`# User Requests` section. The child's own half is the model-written
`session_summary`.

The parent's half is refreshed before **every** turn
(`subagenttools/launch.go`), not once at spawn, so a message the parent sends
after an earlier checkpoint still reaches the next one. System wakeup
notifications are excluded (`From == "system"`), so a chatty board cannot
crowd out the coordinator's instructions.

The cap on the parent's messages bounds **the messages only, never the task**.
The task is the delegation itself and it is the *oldest* thing the parent
said, so a cap over the combined list would drop it first — exactly the defect
agy 1.4.10 fixed. `ParentContext.Record` is the single place the cap is
enforced.

### Harness-level subagents have no compaction

`internal/app/subagent/core` launches a *subprocess*; it does not run an
in-process actor, so it never reaches `checkpoint.Policy` and never compacts.
A long enough harness subagent therefore grows without bound. Measured on one
that drifted off-task: 1.7 KB at turn 1, 13.3 KB at turn 3, 49.4 KB at turn 9,
122.7 KB at turn 19, 214.7 KB at turn 34 — 126× growth, monotonic, with zero
compaction records in its transcript. It did not crash and its JSON stayed
valid; it simply kept reading files.

That is a brief-design constraint, not something the engine can fix:

- cap the files a subagent may read (~10) and make it report findings early
- tell it to stop and report rather than keep reading when it has no edit yet
- never give it a repo-wide `grep -rn`; name the packages
- forbid leaving probe files behind
- ask for a short report (≤40 lines), not a transcript

## 10. Evidence

- `docs/cycles/auto-compact-parity/captures.md` — live `/compact` captures,
  checkpoint proto, profile payloads, trigger decompilation.
- `docs/cycles/auto-compact-parity/deliverable.md` — the parity table, hard
  constraints and open questions.
- `docs/cycles/cycle-303-cascade-model-profiles/deliverable.md` — the 1.4.8
  catalogue, clamps and model profiles.
- `internal/features/models/modelctx/profiles.go` + `testdata/` — the shipped
  per-model checkpoint payloads.
- `docs/cycles/auto-compact-parity/evidence-1.5.3.md` — the 1.5.3 profile
  extraction, the Go 1.28 pclntab offset, `shouldCheckpoint` and the default
  config.
- `docs/cycles/auto-compact-parity/parity-table.md` — every open behaviour,
  its observable surface, confidence, cost and next action.
- `docs/guide/agent-loop.md` — the subagent's parent context, and why the two
  halves stay apart.
- `out/extracted-1.5.21/seeds/funcs.txt` — `utils.CaptureParentMessages`,
  `utils.FormatCheckpointParentMessages`.
- `out/extracted-1.5.21/protos/cortex_1.5.21.txt` — `CortexStepCheckpoint`,
  fields 30/31 (`captured_user_requests`, `captured_parent_messages`).
