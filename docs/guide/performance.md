# Where the time goes, and what was measured

This page exists so a performance claim can be re-taken instead of re-argued.
Every number here came from a run on this machine; the ones that are *not*
measured are marked as such.

## The shape of a turn

A turn is a sequence of **model round trips**. Each one costs whatever the model
costs (10-20 s for the models used here) plus the time its tool calls take. The
tool calls of one round trip are emitted together, so they are the only part of
the loop that can be overlapped without changing what the model is asked.

Before `419f78c6` every tool call ran one after another, so a round trip asking
for four files paid four round trips' worth of file I/O. That is what the
"independent calls" case is: the model already decided it needed all four.

## Tool calls of one step run in parallel

`actor/step_run.go` (`execTools`) runs the tool calls of one step concurrently,
up to **8 at a time**, and stores the results in the model's own order.

Measured with `devutils/condemo` — four tools that each sleep 400 ms:

```
4 x 400ms tool calls: 400 ms      (sequential would be >= 1.6 s)
```

And measured with `devutils/partool`, which runs the **same batch through the
same binary twice**, switching only `OPENAGY_SERIAL_TOOLS` (the escape hatch
that forces the pre-`419f78c6` executor):

```
parallel n=8 cost=300ms ->  301ms
serial   n=8 cost=300ms -> 2.407s
```

8x on a batch of eight. That is the change's own contribution, with the model
and the provider taken out of the equation.

**A live-model comparison cannot see this effect, and one attempt proved it.**
The first version of this measurement ran the same task with the same model
twice per round (`OPENAGY_SERIAL_TOOLS` on and off) and reported the parallel
arm 51 % *slower*:

```
serial  : n=5 wall median=61.9s   tools=[19, 19, 20, 19, 18]
parallel: n=5 wall median=93.4s   tools=[24, 27, 21, 17, 27]
```

The executor was not slower. The two arms ran different experiments: the
**model chose a different number of tool calls each time** (17-27 within one
arm), and it also chose different tools — one parallel run made 27 calls of
647-byte payloads (small shell commands) where another made 21 large reads. A
1.9 s tool-time saving cannot be seen through a 60-90 s run whose shape the
model re-rolls every time. The numbers above are kept here as the record of a
measurement that was set up wrong, and `partool` is what replaced it.

Two things are deliberately *not* parallel:

| What | Why |
|---|---|
| **A call that needs approval** | `awaitApproval` drives the actor's state machine (`StateWaitingApproval` → approve/deny) and parks on **one** `approvalWake` channel, so it can only ask about one call at a time. A gated call is a barrier: the batch drains, the question is asked, the next batch starts after the answer. |
| **Result ordering** | `results[i]` belongs to `ToolCalls[i]`; one goroutine per index writes it and nothing reads until the batch finishes. A slow first call is still reported first. |

A step whose calls all need approval therefore degrades to the old sequential
behaviour. That is the correct outcome, not a regression.

### A decision this change took, on purpose

**Shell commands are overlapped too, and they are not serialised.** Two
`run_command` calls in one step now run together, so two commands that write the
same file race and the last writer wins. Measured (`actor/concurrent_shell_test.go`):
both ran, the file held the second command's value.

That was reviewed and kept. The reasoning, so it is not re-litigated by the next
person who notices the race:

| Option | Why not |
|---|---|
| serialise every `run_command` | gives back the whole win (8 x 300 ms: 301 ms → 2.407 s) |
| keep only read-only tools concurrent | needs a "which tools are safe" list to maintain, and the list is wrong the first time someone adds a tool |
| **leave it concurrent** (chosen) | the executor cannot know which paths a command touches — it is a string handed to a shell — and a model that needs ordering already emits the commands in separate steps |

The failure mode is "later write wins", the same as a user typing both commands
into a terminal — not corruption, not a hang. A model that wants ordering is
saying so by splitting the steps.

## An empty step is not a step

`finalizeStep` drops a step with no text, no reasoning and no tool call. It used
to be gated on `dropIfEmpty`, which only the *error* exit set, so a clean stream
that produced nothing was recorded — measured 2026-12-02 on a live remote host,
where a turn whose permission card was answered "deny" carried a blank
planner-response row between the user message and the tool step.

Interrupted and errored steps keep their row: those exits set `o.status`, and
the user is owed the line that says the turn stopped there.

## The rule-plugin comparison (oil-oil/agy-fast-io)

`fast-io` is a rule-only plugin — no tools, no MCP — that asks the agent to
grep-then-read-in-bulk, batch commands, and answer briefly. Its README reports
about a 50 % wall-clock win on a 2,000-file Swift project, on the **desktop**
agent.

Measured here with `devutils/rcbench`, model `deepseek-v4.1-flash-1017`, one
task ("find where `Validate` is defined and list every file that references
it"), a 45-file workspace, interleaved A/B, 4 runs per arm:

| arm | wall median | wall range | tool calls |
|---|---|---|---|
| without rules | 109.2 s | 51.0-262.8 s | 17, 22, 8, 31 |
| with rules | 99.3 s | 63.8-143.3 s | 24, 10, 11, 20 |

The median moved ~9 % in the rules' favour and the tool-call median fell
19.5 → 15.5 — but **every run varies more than the effect**: 8 vs 31 tool calls
inside one arm. Four runs cannot call this a win.

Three reasons the rule's headline number does not transfer:

1. **Its main lever does not exist here.** fast-io's largest saving is avoiding
   the desktop's cloud review hop (~2-3 s per non-whitelisted command). pigasus
   has no review hop, so there is nothing to avoid; only the
   fewer-round-trips half can show up.
2. **The task mix differs.** A 45-file workspace with one grep-shaped question is
   not a 2,000-file project with cross-module tracing.
3. **The measurement is noisy.** The README says so itself ("同一任务最快和最慢
   能差一倍"), and these runs confirm it.

So: the rule loads and reaches the prompt (`2ca86830`), but this environment
cannot show it making anything faster.

## What to reach for instead

| Lever | Status |
|---|---|
| Parallel tool calls | done, measured above |
| Fewer model round trips | **not** driven by rules here — the model decides; the rule's effect is inside the noise |
| Prompt size | the prompt is rebuilt per turn; a rule adds ~4.6 KB to it |
| Provider latency | dominates everything else (10-20 s per round trip) |

## Two harness traps this work exposed

Both produced **plausible wrong numbers** before being caught, and both are now
impossible to hit silently.

**`stream-json` is not a step counter.** A `step_update` is re-emitted as the
same `step_index` moves `ACTIVE → DONE`, and its `step_type` is only ever
`user_input` or `agent_response` — **no tool steps at all**. A first version read
"85 model turns" for a run that made one search and "0 tool calls" for a run
that made nine. The authoritative count is the conversation's own trajectory
db (`steps.step_type = 132`).

**A live-model A/B cannot measure an executor change.** The model re-rolls its
own plan each run — 17 to 27 tool calls within one arm, and different tools
between arms — so anything cheaper than the model's own variance is invisible.
Measure the executor with a fixed batch (`devutils/partool`), and use the live
A/B only for things that change what the model does (rules, prompts).

**A flag after a positional is silently ignored.** Go's `flag` package stops at
the first non-flag argument, so `rcbench <ws> <prompt> --rules x` ran the rules
arm **without** the rules. The first comparison therefore had two arms that were
the same experiment and reported a 48 % "win". `rcbench` now refuses that form.

## Where to look

| Path | What |
|---|---|
| `actor/step_run.go` | `execTools` (parallel batches), `finalizeStep` (empty-step rule) |
| `actor/concurrent_tools_test.go` | overlap, ordering, approval serialisation, in-batch failure |
| `actor/empty_step_test.go` | a contentless step is not recorded |
| `devutils/condemo/` | the 4 × 400 ms measurement |
| `devutils/rcbench/` | the A/B harness (`--rules`, trajectory-db tool counts) |
