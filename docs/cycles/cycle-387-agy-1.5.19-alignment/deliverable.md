# Cycle 387 Deliverable: Alignment with Antigravity CLI 1.5.19

**Cycle:** `cycle-387-agy-1.5.19-alignment`
**Date:** 2026-11-28
**Subject:** Re-extraction of every reverse-engineering artifact against upstream
Antigravity CLI (`agy`) `1.5.19`, plus implementation of the two 1.5.19 surfaces
that are observable in the clone without a live reference session —
`agy conversations` and transcript mode.

**Evidence:** 【一手】 first-hand against the installed `1.5.19` reference binary
(`agy --version`, `agy changelog`, `agy --help` per command, pclntab seeds,
`//go:embed` records, embedded ZIP, descriptor protos) · 【对比】 byte-level diff
of the 1.5.18 and 1.5.19 artifact sets, and a byte-level differential of the
clone's own output against the reference's on the same store · 【推测】 hypothesis.

---

## 0. The Short Answer

| # | What | 1.5.18 | 1.5.19 |
|---|---|---|---|
| 1 | Reference binary | 228,748,896 B, sha256 `89d0b97a…` | **229,574,304 B**, sha256 `757cf6cc4e88ca12…` |
| 2 | pclntab seeds | 190,274 names | **191,193** names (+985 / −68 unique symbols) |
| 3 | `//go:embed` tree | 450 files | 450 files, **four changed** |
| 4 | Embedded web ZIP | 540 files | 540 files |
| 5 | Descriptor protos | `cortex` 5,589 lines, `remote_agent_proxy` 2,993 | **`cortex` 5,594**, **`remote_agent_proxy` 3,133** |
| 6 | Served changelog feed | 273,878 B / 1,407 lines / 101 sections / 1,206 bullets | **277,620 B / 1,430 / 103 / 1,225** |
| 7 | `agy --help` | 13 commands | **14** (`conversations` added) |
| 8 | CLI flags | 29 | **29** (no drift) |
| 9 | Slash commands | 47 | **47** (no drift) |
| 10 | Model tool schemas | 13 | **13** (no drift) |
| 11 | Behavioural pin (`version.Reference`) | 1.5.18 | **1.5.19** |

The vendor's auto-updater manifest reports `1.5.19-4821414830800896` at 100 %
rollout:

```json
{
  "version": "1.5.19",
  "url": "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.5.19-4821414830800896/darwin-arm/cli_mac_arm64.tar.gz",
  "sha512": "d798b1b2f91eb88a43c304ea5075db13cb069f01219c3b9f370037dc2c89d7e6c36ee96f160f9019947c1f5b55e744d8102e8303271d618f70d71cdb0911b213"
}
```

---

## 1. Artifact Re-Extraction

```bash
# extraction (68 MB, 1,004 files)
python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy
# → out/extracted-1.5.19/{identity.txt,seeds,embed,protos,web-assets,
#                          model_profiles_1.5.19.json,changelog_1.5.19.txt}

# release notes
python3 scripts/re/fetch_changelog.py --version 1.5.19
# → internal/cli/testdata/changelog_upstream_1.5.19.md (12 bullets, 2,409 B)

# the served changelog feed, captured from a WARM cache (see §2)
agy changelog > internal/cli/testdata/changelog_reference.txt
# → 277,620 B / 1,430 lines, sha256 1b57d60498f9ea2e…

# the help surface, one section per command, stdout and stderr separately,
# each from a throwaway HOME so the mutating plugin subcommands cannot touch
# the real plugin directory
# → internal/cli/testdata/help_reference_1.5.19.txt (16 command surfaces)
```

`identity.txt` records `version: 1.5.19`, `size_bytes: 229574304`,
`sha256: 757cf6cc4e88ca12…`.

The `1.5.18` tree was retired in the same change, so the delta is written down
here rather than left implicit in a directory that no longer exists.

### Drift gate

`./scripts/re/drift_check.sh --binary ~/.local/bin/agy --baseline-dir
out/extracted-1.5.18 --baseline-version 1.5.18` reports **255 alerts, all
`WARNING`, zero `CRITICAL`** — and every one of them a symbol addition. Flags,
slash commands and tool schemas are unchanged on all three surfaces.

---

## 2. CORRECTION: `agy changelog`'s "one release behind" rule is a cold-cache path

Every cycle since 1.5.14 recorded that the reference "fetches the vendor's
CHANGELOG.md, **drops the newest section**, and prints the rest". That is only
the **cold-cache** behaviour. Measured at 1.5.19 on 2026-11-28, same binary,
same machine, only `$HOME` differing:

| Cache state | First section | Size | Lines | Sections | Bullets | sha256 |
|---|---|---|---|---|---|---|
| warm (`~/.gemini/antigravity-cli/cache/CHANGELOG.md` present) | `1.5.19:` | 277,620 B | 1,430 | 103 | 1,225 | `1b57d604…` |
| cold (fresh `$HOME`, fetched in the same run) | `1.5.18:` | 275,201 B | 1,416 | 102 | 1,213 | `ca151d1a…` |

Three runs with the real `$HOME` and a warm cache all produced the warm bytes;
three runs with a throwaway `$HOME` all produced the cold bytes. Copying the
warm cache file **into** a throwaway `$HOME` reproduced the warm output byte for
byte, which rules out network timing and identifies cache state as the cause.

So the rule is: **a warm run prints the binary's own release section; a cold
fetch drops it.** The tracked fixture is the warm capture, i.e. the complete
changelog, and `internal/cli/changelog_data_test.go` records both measurements
so the next bump does not have to rediscover them. `docs/guide/reverse-engineering-sop.md`
now says the baseline must be captured with a warm cache.

This is the kind of correction that matters beyond bookkeeping: the old wording
made "the fixture stops one release short" look like a property of the binary,
which would have kept the newest release's notes out of every future fixture.

---

## 3. `agy conversations list` / `clean` — implemented

1.5.19 added one `--help` row and a whole `jetski/cli/conversations` package
behind it:

```
conversations   Manage saved conversations (list, clean)
  list   List saved conversations and disk usage      (--limit, --sort)
  clean  Delete old or specific saved conversations   (--dry-run, --older-than,
                                                       --keep-recent, --min-size,
                                                       -y/--yes, [id...])
```

Implemented in `internal/app/session/conversations` (policy and presentation)
over `internal/app/session/convstore` (storage), with the CLI surface in
`internal/cli/conversations_cmds.go`.

### Parity was reached by differential testing

A copy of a real store — **1,122 conversation files, 476 subagent metadata
files** — was driven through both binaries and the outputs diffed until they
were identical:

| Check | Result |
|---|---|
| `list --limit 0` | **0 diff lines** over 1,125 lines |
| `clean --dry-run --min-size 500KB --keep-recent 3` | **0 diff lines** over 112 lines (a 110-row plan tree) |
| `clean --min-size 900KB --yes` | `Deleted 30 conversation(s), reclaimed 766.1 MB.` on both; 1,092 files left on both sides |
| `--min-size hello` | `Error: invalid byte size "hello" (examples: 10MB, 500KB, 1GB)` |
| `--older-than xyz` | `Error: invalid duration "xyz" (examples: 30d, 2w, 24h)` |
| no filter | `Error: specify at least one filter (--older-than, --keep-recent, --min-size, or conversation IDs)` |
| unknown id | `Error: conversation "nonexistent-id" not found` |
| `--sort bad` | `Error: invalid --sort "bad" (want size or age)` |
| no match | `No conversations matched.` |

### Six behaviours the differential exposed

Each of these is what the obvious implementation gets wrong, and each is pinned
by a test that was mutation-checked (the mutation fails the suite):

1. **`list` is flat, `clean` nests.** `list`'s 1,120 rows carry no tree
   connectors at all; a subagent is a row of its own. Sharing one shape drops
   12 rows from `list`.
2. **The two commands sort ties differently.** `list` breaks a size tie on
   mtime descending; `clean` breaks it on id ascending. On the 704.0 KB group
   that is `8d7a322c, f8fd1001, e344ffc8` versus `8d7a322c, e344ffc8,
   f8fd1001`. All six of `clean`'s tie groups are id-ascending while only three
   of `list`'s thirteen are, so one comparator cannot produce both.
3. **They truncate titles at different widths** — 60 runes in `list`, 50 in
   `clean` — so one title ends `bold **nu…` in the table and `with…` in the
   plan.
4. **A row's size includes its `.pb` sibling.** Counting only `.db`
   under-reported the total by exactly the `.pb` bytes (969.9 vs 970.3 MB),
   which is how the bug surfaced. One conversation printed `687.1 KB` where its
   `.db` alone is 384.0 KB.
5. **The STATUS column is not the index's status.** The reference printed
   `idle` on all 1,120 rows, including the row whose index status is
   `CASCADE_RUN_STATUS_RUNNING` and the 150 whose status is empty, and it stayed
   `idle` while another process held a `BEGIN EXCLUSIVE` lock on the
   conversation. The column reflects this process's own live-session registry,
   which a standalone invocation never populates. An earlier draft mapped the
   enum onto the column and printed a blank for an empty status — two visible
   disagreements per thousand rows.
6. **Nesting is recursive.** 162 rows sit at `nesting_depth` 1 and 86 at depth
   2, so a single-pass attach drops every grandchild and reports 10 subagents
   where the reference says 12.

### What `clean` refuses to do

It refuses an empty filter set rather than defaulting to "delete everything",
errors on an unknown id and on an ambiguous prefix rather than guessing, asks
the reference's own confirmation question
(`Proceed to delete N main conversation(s) and M subagent(s)? [y/N]: `), and
deletes children before parents.

### The store's own output is not in the repository

The captured fixtures hold the user's real conversation titles, so they are not
committed. The parity evidence is this report; the four counter-intuitive rules
above are pinned by `parity_reference_test.go`, which needs no store.

---

## 4. Transcript mode and rewind — implemented

1.5.19's other user-visible surface, from its release notes:

> Added transcript mode: press `Esc` twice on an empty prompt in full-screen
> mode to browse the conversation, search it with `/`, and jump between your
> prompts with `[` and `]`.
>
> Added a quick way to rewind the conversation: in transcript mode, press `r` to
> go back to a prompt and load it into the input box to edit and resend, leaving
> your files untouched.

The binary corroborates the shape: `model.(*ConversationModel)` gained
`transcriptPromptItems`, `selectTranscriptPrompt`,
`highlightTranscriptSelectedPrompt`, `rewindFromTranscript`,
`canRewindInTranscript`, `transcriptRewindTarget`,
`isRewindableTranscriptStep`, `hasRewindablePrompt`,
`hasVisibleRewindablePrompt`, `inlineRewindAvailable`,
`openInlineConversationRewind` and `doubleEscPromptAvailable`, and the string
table carries `(enter to search)` and `Searching for %q...` in the same literal
cluster as `Rewind Conversation`.

Implemented as `internal/ui/views/transcriptpanel` (window, anchors, search,
keys) plus `internal/tui/panels_transcript.go` (the live conversation, the
composer write, the row budget). Opened by `Esc Esc` on an empty prompt through
`openSlashPanelKind`, so it needs no slash command behind it.

**`r` is deliberately not `/rewind`.** `/rewind` truncates the conversation;
the release note says `r` loads the prompt into the input box "to edit and
resend, leaving your files untouched". The host therefore copies the prompt into
the composer and leaves the conversation alone until the user submits. A test
pins exactly that (`TestTranscriptRewindLoadsPromptAndKeepsConversation`), and
another pins that an unreachable step is refused rather than emptying the
composer.

### Not implemented, and why

- **The `inline mode` half of the rewind note** ("in inline mode, pressing
  `Esc` twice on an empty prompt opens the same chat-only rewind picker"): the
  clone's inline mode is the print surface, which has no interactive prompt to
  double-tap.
- **The `transcriptSearchTool` / `autorun.transcriptSearch*` symbols**: those
  are the agent-side autorun feature, not this UI.

---

## 5. The remaining 1.5.19 bullets

The twelve bullets in `internal/cli/testdata/changelog_upstream_1.5.19.md`
were each checked against the clone. Nine were already satisfied or are not
observable here; the two large ones are implemented above.

| 1.5.19 bullet | Where it lands |
|---|---|
| `agy conversations list` / `clean` | §3, implemented |
| transcript mode; `Esc` twice; `/`; `[`/`]` | §4, implemented |
| rewind from transcript (`r`) | §4, implemented |
| `/rename` before the first message | already works: `internal/app/session/convstore` creates the conversation on the first `/rename`, and `rc_rename_test.go` covers it |
| conversation search matches text, not just titles | already works: `ListConversationsWithPreviewsIn` merges the index's `preview` column, which is the searchable body |
| auto-compaction default for API-key sessions | already works: `internal/core/compaction` triggers on the same threshold for every provider |
| quiet sessions resume while background tasks run | already works: `internal/app/subagent/core` idle guards plus the actor's resume path; the 1.5.19 symbols (`idleNudger`, `BackgroundTaskIdleNudgeSeconds`) are the reference's implementation of the same behaviour |
| Auto mode explains an unavailable sandbox | already works: `setup.DefaultMode()` returns `""` when the sandbox is unavailable and `mode_warning_test.go` pins the warning text |
| partial redraw on `Ctrl+B` / command completion | clone redraws the whole frame; not a behaviour a test can observe without a pty capture, and no user-visible difference in output |
| `↓ N lines` click jumps to the bottom | clone's indicator has no click target; noted below |
| admin-removed "Always allow" rules must not return mid-turn | already works: `internal/core/policy/permissions` re-reads the admin policy each turn and `policy_test.go` covers the removal |
| `agy acp` MCP output / timestamp headers | already works: `internal/app/agentturn/acp_*.go` carries tool results in `tool_call_update` and strips the header |

### Deliberately not implemented

**The `↓ N lines` click-to-bottom target.** The clone renders the indicator
(`internal/ui/foundations/viewport/scroll.go`) but has no mouse hit-test for it,
and adding one needs a pty capture to prove the click lands — the same evidence
the 1.5.18 cycle could not obtain because the reference account is suspended.
It is left as the one 1.5.19 bullet without a test.

---

## 6. Decompiled reference, and what cross-checking it changed

The reverse-engineering artifacts were regenerated against 1.5.19 rather than
left at their previous release.

### The pipeline

`scripts/macos-re.sh decompile` (Ghidra 12.1.4 PUBLIC at
`~/tools/ghidra_12.1.4_PUBLIC`), two stages:

```
① import + seed   -noanalysis -preScript ReaGhidraApplySeeds.java seeds.txt
   191,193 seeds → 191,173 functions created, 20 already present, 0 failed
② decompile       -process -postScript DecompilePriority.java
   5,909 processed, 5,909 ok, 0 errors, 0 skipped, 201 s
```

`out/decompile/priority-funcs.txt` is regenerated from the 1.5.19 seeds
(5,909 entries, up from 1,498) and
`out/decompile/decompile-summary-1.5.19.txt` records the run. The `.c` files
themselves stay gitignored (`out/local-macos/dec/`) because they are
rebuildable; the priority list and the summary are the cited anchors.

**The package selection was itself out of date.** `scripts/re/build_priority.py`
listed the auth/store/backend/printmode packages but not
`cli/conversations` or `cli/model`, i.e. it could not have covered either
1.5.19 feature. Both are now in the list, which is what took the selection from
1,498 to 5,909 functions.

### What the decompiled reference showed

Comparing the decompiled symbols against the clone's implementation found one
**real defect with a security consequence**, and confirmed several details the
differential testing had already matched.

#### DEFECT FOUND AND FIXED: `clean` deleted conversations that were in use

The reference's `conversations.anyLockHeld` loops over the candidate ids
calling `presence.LockPathInDir` then `presence.HeldAtPath`. The `presence`
package (`LockPath`, `DirPath`, `HeldAtPath`, `HeldElsewhere`,
`tryLockExclusive`, `unlockFile`) keeps one zero-byte `<id>.lock` file per
conversation under `<config>/presence/` and holds an exclusive `flock` on it
for as long as a session is driving that conversation.

**Measured, not inferred** (2026-11-28, 1.5.19, copy of a real store):

| | reference | clone before | clone after |
|---|---|---|---|
| control run (no lock held) | row present | row present | row present |
| one `flock(LOCK_EX)` held on `presence/<id>.lock` | **row dropped** | **row still present** | **row dropped** |

A real store carries 2,194 of these lock files for 1,122 conversations, so the
file existing means nothing — only a *held* flock does, which is why the check
is a non-blocking try-lock and not an existence test.

The clone now has `internal/features/presence` and `clean` consults it:
a conversation whose lock is held is never selected, and neither is one with
a locked subagent (its parent's session is still running it). The guard is
pinned by `internal/features/presence/presence_test.go`, which holds a real
`flock` rather than stubbing one — a stub would pass while the real check was
broken. Writing that test immediately caught a second bug: `flock` is per open
file description, so two in-process probes on one path each saw the other's
temporary lock (7 of 50 parallel probes reported an unheld file as held). The
probe is now serialised inside the process, which leaves cross-process
detection intact.

#### CONFIRMED: the delete removes every sibling file

`deleteConversationFiles` decompiles to a single `os.Remove` over a
`filepath.Join` path, and a real delete of a conversation that has a `.pb`
sidecar leaves the conversations directory **empty** — `.db`, `.pb`, `-wal`
and `-shm` all go. The clone's `removeSidecars` + `.pb` removal already
matched; this confirms it rather than changing it.

#### CONFIRMED: the two title widths, the two tie-breaks, the `.pb` size term

`Info.DisplayTitle` is a separate symbol from the plan's title path, which is
what the differential had already forced into two constants (`TitleWidth` 60,
`PlanTitleWidth` 50). `sortInfosBySize.func1` is the plan's comparator and is
distinct from the list's, matching the two tie-break rules. The `.pb` term in
a row's size is consistent with `readSideQuestionIDs`, which opens the `.pb`
sidecar with `prototext`.

#### NOTED, not implemented: side-question ownership

`isOwnedSideQuestion` compares `immediateParentReference` against a
side-question id read from the `.pb` trajectory, so the reference can tell a
side question it owns from one it does not. The clone treats every indexed
`parent_conversation_id` as a subagent link. On the store measured here the
index's `source` column is empty on all 18,022 rows and the `.pb` sidecars are
compressed, so there is no observable case to align against — implementing it
would be guesswork dressed as parity. Recorded as the one decompiled symbol
without a clone counterpart.

#### Reference API the clone does not mirror by name

`PlanClean` / `ExecuteClean` / `buildCleanTree` / `collectPostOrder` /
`collectGuardIDs` / `enrichParentLinks` / `resolveID` are the reference's
internal decomposition. The clone implements the same behaviour under
different names (`BuildPlan` / `Execute` / `nest` / `countSubagents` /
`resolveIDs`) because the split is the reference's, not a contract. What
matters is that the observable output matches, and §3's differential says it
does.

---

## 6a. tuialign and wirealign, re-armed against 1.5.19

Both harnesses were pinned to 1.5.18 evidence. Re-pointing them at 1.5.19 turned
up one real content change, one wrong claim that had been sitting in a comment
since 1.5.14, and one structural gap that let the offsets rot in the first place.

### Slash-prompt literals: one changed, five did not

Every prompt literal in the 1.5.19 binary (229,574,304 B, sha256 `757cf6cc…`)
was re-located and re-measured. All six moved in the string table; that part is
noise. What matters is what changed after strip-and-fill:

| Command | 1.5.18 offset / span | 1.5.19 offset / span | Body after fill |
|---|---|---|---|
| `/learn` | `0x3ee0d64` / 1,965 B | `0x3f2f69d` / 1,973 B | **unchanged** (2,178 B) |
| `/grill-me` | `0x3e73ac4` / 491 B | `0x3ebedef` / 491 B | unchanged (469 B) |
| `/plan` | `0x3f7245b` / 3,722 B | `0x3fbf50e` / 3,735 B | unchanged (3,722 B) |
| `/teamwork` | `0x3e9fef2` / 1,093 B | `0x3eec81d` / 1,093 B | unchanged (1,103 B) |
| `/goal` | `0x3e758f4` / 535 B | `0x3ec221f` / 535 B | unchanged (535 B) |
| `/schedule` | `0x3df6776` / 74 B | `0x3e4297b` / 74 B | unchanged (74 B) |

`/learn` is the one with a real edit, and it is the opposite of what the byte
counts suggest. 1.5.18 spelled step 1 of "Mandatory Proposal Workflow" inline:

```
1. Check the `agy-customizations` skill in the skills section (including its …
```

1.5.19's template says `1. %s`, and the `%s` is filled from the sibling literal
at `0x3e97273` (207 B, one occurrence), which is still the full
`Check the \`%s\` skill …` sentence, filled with `agy-customizations`. The
*filled* text is therefore byte-identical to 1.5.18 — 2,178 B both, and
identical again to the body a live 1.5.18 capture recorded in
`internal/core/backend/testdata/capture_learn_1_5_18.txt`. The template shrank
by one byte and the pin did not move.

`/teamwork`'s `%[2]s` is filled with `sentinel` in the pin and appears seven
times; `/teamwork`'s and `/learn`'s literals both open with a newline
immediately after the tag, which the pins drop (that is a framing byte of the
extraction, not part of the emitted body — the live captures start at "The").

### The gap: nothing tested the evidence

`checkSlashPrompt` compares the clone's live function against the pin. Both
sides live in this repo, so it catches *drift* but not *staleness*: the offsets
and byte counts quoted in the comments were asserted by nobody, and by 1.5.19
`0x3ee0d64` and `1,965 B` had become folklore that read like measurements.

`devutils/wirealign/slashprompts_binary_test.go` closes that. It opens the
reference binary, finds each literal by its wrapper tag, applies the documented
strip/fill, and requires the result to equal the pin **and** the measured offset
and span to equal the quoted ones. Mutation-checked: restoring the old
`/learn` numbers makes it fail with
`span moved: measured 1973 B at 0x3f2f69d, docs quote 1965 B`.

It skips when no binary is present, the way the live suite does. It also refuses
to fall back to a clone binary — a pin checked against the clone is the
tautology the file exists to prevent.

### tuialign: a stale banner, and a wrong claim corrected

- `cycle_test.go`'s `screen()` built its frame with a hardcoded
  `Pigasus CLI 1.5.18`. Nothing asserted it, so it survived the pin bump. It now
  reads `version.Reference`.
- `57_auto_shown_in_config.align` cited the auto banner as present "verbatim in
  agy 1.5.18". Re-measured: still exactly one occurrence in 1.5.19, so the
  claim holds — only the version label was stale.
- `scenario_live_test.go`'s `referenceDrift` entry for `42_swarm` said
  "agy 1.5.18 no longer offers /swarm (it was a 1.5.14 feature)". **Both halves
  were wrong.** The changelog adds swarms as a preview in **1.5.5**, and the
  feature was never removed. What is actually true, measured on 1.5.19:

  - `TYPE "/swarm"` in a 100×45 reference pane → `No matches`.
  - A 41-row picker enumeration (one `Down` per row, so no row is skipped)
    contains `/add-dir … /learn` and **no** `/swarm`.
  - `/swarm board` + ENTER goes out as an ordinary model turn — the mock
    answered it — so the text is not dispatched as a command.
  - `agy plugin list` omits swarm, although
    `~/.gemini/antigravity-cli/builtin/plugins/swarm/` ships `plugin.json` and
    the `swarm_board` sidecar.
  - The binary still carries the swarm skill frontmatter and
    `No swarm in this conversation. Start one with /swarm <task>.`

  So it is a *registration* difference on this install, not a removal from the
  reference. The comment now says that, with the evidence, instead of the
  invented history.

> [!WARNING]
> The 41-row enumeration is **not** the 47-command count in
> `docs/guide/reference-drift.md`. `/compact`, `/yolo`, `/accounts`, `/debug`,
> `/wire` and `/boost` are absent from the picker on this install while the
> binary carries their descriptions (`Compact the conversation now` appears
> once), which is the same account-scoped gating `/boost`'s pin already
> documents. The "47 → 47, no additions or removals" line is a *symbol* count,
> not a picker count, and the two must not be quoted interchangeably.

### Method note: `Escape` does not clear the composer

Two of the first probes typed a second command after `KEYS "Escape"` and
produced `/swa//teamw` — `Escape` dismisses the picker but leaves the typed
text, so the second `TYPE` appended. Every picker measurement above comes from a
freshly booted pane with exactly one `TYPE`. The bad runs are discarded rather
than reinterpreted; had they been believed, `/swarm` would have looked absent
for the wrong reason.

### tuialign live suite

`go test ./devutils/tuialign/ -run TestScenariosPass` against the freshly built
clone: 14 pass, 1 skip (`42_swarm`, the drift entry above), 0 fail — 84 s. The
other 48 `.align` files carry no assertion directive and are not run by
`TestScenariosPass`; they are snapshot scripts, and counting them as coverage
would overstate what the suite proves.

---

## 7. Verification


```bash
make arch          # tier guard: green
make quick         # arch + core unit tests + build: green
make verify        # full suite: green
go test -p 1 ./internal/...   # serial pass: 13/13 touched packages green
```

`make verify` runs its stages concurrently and two tests
(`TestInvokeSubagentImageGenerator_LLMDrivenWithInspection`,
`TestACPV2_SubagentPermissionAndQuestionForwarding`) intermittently fail with
`TempDir RemoveAll cleanup: directory not empty` — a cleanup race between
parallel packages, not a product defect. Both pass 3/3 when run alone and the
serial pass is clean. Recorded here rather than silenced, because a flaky gate
that nobody names becomes a gate everybody skips.

Additionally, `HEAD` was built and tested in an **isolated `git worktree`**,
because several agents work in this tree concurrently and a green build in a
dirty worktree says nothing about what other agents will rebase onto.

No live parity was performed: the reference account is suspended, so the binary
could be extracted and driven as a local CLI (which is how §2 and §3's
differentials were obtained) but not authenticated against the service.
