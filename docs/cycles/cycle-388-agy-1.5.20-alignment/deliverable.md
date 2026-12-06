# Cycle 388 Deliverable: Alignment with Antigravity CLI 1.5.20

**Cycle:** `cycle-388-agy-1.5.20-alignment`
**Date:** 2026-11-29
**Subject:** Re-extraction of every reverse-engineering artifact against upstream
Antigravity CLI (`agy`) `1.5.20`, plus every 1.5.20 behaviour that is observable
without a signed-in session: `agy conversations compact` (new command, both
selection gates bisected, four output shapes byte-equal), the unknown
`--conversation` refusal in all three output formats, and the two
`conversations list` changes (the GB-decimal rule and the backup trailer).

**Evidence:** 【一手】 first-hand against the installed `1.5.20` reference binary
(`agy --version`, `agy changelog`, `agy --help` per command, `agy conversations
{list,clean,compact}`, `--effort` validation, pclntab seeds, `//go:embed`
records, embedded ZIP, descriptor protos) · 【对比】 byte-level diff of the
1.5.19 and 1.5.20 artifact sets, and a byte-level differential of the clone's
own output against the reference's on the same store · 【推测】 hypothesis.

---

## 0. The Short Answer

| # | What | 1.5.19 | 1.5.20 |
|---|---|---|---|
| 1 | Reference binary | 229,574,304 B, sha256 `757cf6cc…` | **229,837,584 B**, sha256 `5928eb6c…` |
| 2 | pclntab seeds | 191,193 names | **191,197** names (+143 / −21) |
| 3 | `//go:embed` tree | 450 files | 450 files |
| 4 | Descriptor protos | `cortex` 5,594 lines, `remote_agent_proxy` 3,133 | **`cortex` 197,192 B**, **`remote_agent_proxy` 106,191 B** |
| 5 | Served changelog feed (warm) | 277,620 B / 1,430 / 103 / 1,225 | **279,416 B / 1,438 / 104 / 1,231** |
| 6 | `agy --help` | 14 commands | **14** — no row added; `conversations` parenthetical became `(list, clean, compact)` |
| 7 | CLI flags | 29 | **29** (no drift) |
| 8 | Slash commands | 47 | **47** (no drift) |
| 9 | Model tool schemas | 13 | **13** (no drift) |
| 10 | Behavioural pin (`version.Reference`) | 1.5.19 | **1.5.20** |

The vendor's auto-updater manifest reports `1.5.20-6722198040346624` at 100 %
rollout:

```json
{
  "version": "1.5.20",
  "url": "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.5.20-6722198040346624/darwin-arm/cli_mac_arm64.tar.gz",
  "sha512": "06e86a6cf6d7a23b81228675603bd7550bdb5d491d78fb01100dad8880b07e87435c40f636399bf3437ab377712d5d35f180041c7324b8a1c4860428e60779c0"
}
```

---

## 1. Artifact Re-Extraction

```bash
# extraction (68 MB, 191,197 seeds)
python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy
# → out/extracted-1.5.20/{identity.txt,seeds,embed,protos,web-assets,
#                          model_profiles_1.5.20.json,changelog_1.5.20.txt}

# release notes
python3 scripts/re/fetch_changelog.py --version 1.5.20
# → internal/cli/testdata/changelog_upstream_1.5.20.md (6 bullets, 1,788 B)

# the served changelog feed, captured from a WARM cache (see §2)
HOME=<warm-home> agy changelog > internal/cli/testdata/changelog_reference.txt
# → 279,416 B / 1,438 lines, sha256 669aa638751bf49171df54fcf6a57a2265a6813a9d2e685331e5a5c6a022a8e

# the help surface, one section per command, stdout and stderr separately
./scripts/re/capture_help_1.5.20.sh
# → internal/cli/testdata/help_reference_1.5.20.txt (17 command surfaces)
```

`identity.txt` records `version: 1.5.20`, `size_bytes: 229837584`,
`sha256: 5928eb6cde4b8d0b…`.

The `1.5.19` tree was retired in the same change, so the delta is written down
in `docs/guide/reference-drift.md` ("The 1.5.19 → 1.5.20 delta") rather than
left implicit in a directory that no longer exists.

### Drift gate

`./scripts/re/drift_check.sh --binary ~/.local/bin/agy --baseline-dir
out/extracted-1.5.19 --baseline-version 1.5.19` reports **13 alerts, all
`WARNING`, zero `CRITICAL`**. Flags, slash commands and tool schemas are
unchanged on all three surfaces.

---

## 2. The changelog cache rule, re-measured

The rule recorded at 1.5.19 was re-measured at 1.5.20 rather than inherited:

| Cache state | First section | Size | Lines | Sections | Bullets | sha256 |
|---|---|---|---|---|---|---|
| warm | `1.5.20:` | 279,416 B | 1,438 | 104 | 1,231 | `669aa638…` |
| cold (fresh `$HOME`) | `1.5.19:` | 277,620 B | 1,430 | 103 | 1,225 | `1b57d604…` |

The cold capture is **byte-for-byte the 1.5.19 fixture this change replaced**,
which is the strongest possible confirmation that the rule is about cache state
and not about the release: the vendor's `CHANGELOG.md` is one release ahead of
what a cold fetch renders. The tracked fixture is the warm capture.

---

## 3. Three behaviours, measured rather than inferred

This is the first bump where the reference's *argument surface* could be
driven. The account is still suspended — a turn answers `PERMISSION_DENIED
(403)` — but `--help`, `changelog`, `conversations` and `--effort` validation
all run before authentication. Three of the six bullets live there.

### 3.1 An unknown `--conversation` must fail — FIXED

| | reference 1.5.20 | clone (before) |
|---|---|---|
| `-p --conversation <bad>` | `error: conversation "…" not found`, exit **1** | `warning: … not found`, answered the prompt, exit **0**, new conversation created |
| `--output-format json` | bare envelope, `status:"ERROR"`, exit 1 | `warning:` + a fresh UUID's `init` event |
| `--input-format stream-json` | same error + result event `status:"ERROR"`, exit 1 | `warning:` + `{"event":"init",…}` with a fresh id, exit 0 |

The clone's `convstore.ResolveSelection` printed a warning and returned an
empty `Selection{}`, which downstream treats as "start a new conversation".

All three formats now match byte for byte except the `duration_seconds` VALUE,
which is the reference's own elapsed time and therefore not reproducible; its
member and position match.

The interactive surface is deliberately NOT changed, because the reference does
not change it: `agy --conversation <bad>` in a TUI warns once and opens the
login screen, continuing with a fresh conversation. That was measured too.

Two things this deleted, both invented by the clone rather than the reference:

- a UUID-shape diagnostic and a did-you-mean hint — the reference prints the
  single warning line for a truncated id, a well-formed missing id and an
  8-character prefix alike;
- prefix resolution. `--conversation 00196fc9`, naming a conversation that
  exists, is reported not found; prefixes belong to the `conversations`
  subcommands only.

### 3.2 `conversations list`'s total takes two decimals at GB — FIXED

Same store, same row count:

```
reference: Saved conversations: 1209 (total 1.02 GB)
clone:     Saved conversations: 1209 (total 1.0 GB)
```

`FormatBytes` used a uniform `%.1f`. The reference renders one decimal at KB
and MB and **two** at GB and above. A ~5 MiB store renders `5.0 MB`, which
rules out "two decimals whenever the mantissa is small" — the tier decides.

A second, latent bug surfaced while diffing the same command: the SIZE column
is ADAPTIVE, not fixed. A lone `20.7 MB` row prints a 7-wide cell and
`273.3 MB` prints 8, so the same header renders `SIZE     MODIFIED` on one
store and `SIZE      MODIFIED` on the next. The first attempt hard-coded 8 and
was right on one store and wrong on the other. Both `list` and `compact` now
size the column to the widest value they actually print.

### 3.3 `conversations compact` — IMPLEMENTED

```
$ agy conversations compact --dry-run
Matched 10 conversation(s) to compact (683.0 MB on disk):
  ID                                    SIZE      MODIFIED    TITLE
  5d8b143e-ab08-49d9-96cf-2ae2761bd2bf  273.3 MB  2026-11-23  Verify AGY Data Uploads
  …
Skipping 1 conversation(s) open in another process.
Originals are kept as backups in …/conversations_precompact until you delete them.

Dry run only; no changes made.
```

`--help` for the command, captured verbatim:

```
Usage: agy conversations compact [flags] [id...]

Shrink idle conversations, keeping the originals as backups

Flags:
  --delete-backups  Delete pre-compact backups (all, or only the given IDs)
  --dry-run         Preview matched conversations without modifying disk
  -h                Show help
  --help            Show help
  --undo            Restore the given conversations from their pre-compact backups
  -y                Short alias for --yes
  --yes             Skip confirmation prompt
```

### 3.4 The two selection gates, neither mentioned in the release notes

Both were found by bisection on copies of a real store, because the release
notes do not describe them at all:

| Gate | Evidence |
|---|---|
| IDLE: 10 minutes | a `.db` modified 9 min ago is skipped, 11 min ago matched, and the skip line interpolates the window as `10m0s` |
| SIZE: exactly 10 MiB | bisected to the page: 10,354,688 B (9.875 MiB) skipped, 10,584,064 B (10.094 MiB) matched |

Four output shapes are byte-equal to the reference across four stores: the
parent `--help`, `compact --help`, the matched plan, the "nothing matched"
plan (which prints NO `Dry run only` trailer even under `--dry-run`), both skip
lines, and the `list` backup trailer.

### 3.5 What `compact` actually changes, and the one thing not reproduced

Measured by compacting a copy and diffing the file. On a 20.7 MB conversation
(21,659,648 B → 17,465,344 B): every table keeps its ROW COUNT, rows 1..17 of
`executor_metadata` each lose exactly 14,192 B, the after-bytes are a strict
SUBSET of the before-bytes (8,756 B only before, 0 B only after), and the
freelist goes 31 pages → 0.

So the operation deletes repeated protobuf field entries inside
`executor_metadata.data` and rewrites the file. The clone does the part that is
established (back up the original to `conversations_precompact/`, rewrite the
live file through VACUUM, report the size) and **does not** reproduce the
per-row de-duplication, because that schema is not modelled here. The
difference is visible and stated: the reference reaches 17,465,344 B, the clone
17,825,792 B. A guard test fails if that note is removed without the gap being
closed.

---

## 3.6 The six release bullets, one by one

Verified against https://github.com/google-antigravity/antigravity-cli/blob/main/CHANGELOG.md#1520
(the upstream file's `## 1.5.20` section, 6 bullets) and against the clone.

The fixture `internal/cli/testdata/changelog_upstream_1.5.20.md` was diffed
against the live upstream file: **all six bullets are byte-identical**, so the
contract this cycle pins is the real one.

| # | Bullet | Status |
|---|---|---|
| 1 | `conversations compact` (+ `list` backup usage, `clean` removes backups) | **DONE** — compact implemented and byte-equal; `list` trailer added; `clean` now removes backups |
| 2 | `/config` collapses `Editor Mode` / `Voice` into `Settings › <Group>` sub-pages | **GAP** — clone has 26 flat rows, no sub-page model; unobservable behind the login screen |
| 3 | `customModels` / `gemini-api://` URLs accept `xhigh` and `max` | **GAP** — clone has no customModels parser at all; recorded in the feature table |
| 4 | `acp` `session/list` hides other apps' sessions; `load`/`resume` reject them with `-32002` | **STRUCTURALLY ALIGNED** — clone's ACP store is in-memory only, so it cannot list another app's disk sessions in the first place; `-32002` already exists |
| 5 | headless `--conversation <unknown>` exits non-zero instead of starting a new conversation | **DONE** — fixed in all three output formats |
| 6 | inline mode no longer erases reprinted lines on a redraw without resize | **GAP** — trigger is "change the colour scheme in `/config`", i.e. behind the same login screen |

Three further divergences surfaced while checking bullet 1, all fixed:

- `conversations list`'s ID column is adaptive, not a fixed 36. A store whose
  only id is `bbb` prints a 3-wide cell; the clone hard-coded 36 and printed
  33 extra spaces.
- `conversations clean`'s ID/SIZE/ROLE columns were hard-coded at 44/10/8 and
  did not match the reference's adaptive 36/8/4 on a normal store. Both now
  size to the widest value printed, with the header word as the floor.
- `conversations clean` did not delete pre-compact backups. Measured: with
  `conversations_precompact/<id>.db` beside a matching conversation,
  `clean --yes --min-size 1KB` leaves the backup directory EMPTY in the
  reference, and left the backup behind in the clone.

## 3.7 The model-profile document moved to 1.5.20

`model_profiles_1.5.20.json` (98,717 B) replaces the 1.5.19 document as the
committed baseline. 【一手】 The catalogue itself did NOT move — `model_profiles`,
`models`, `os` and `enterprise` are byte-identical — so every checkpoint number
in `profiles.go` is unchanged. Two FLAG entries moved:

- `base`: `enable-work-efficiently-reminder` became
  `disable-prompt_section-work_efficiently` (the work-efficiency prompt section
  is now opt-OUT);
- `subclients.CLI`: `cli-enable-transcript-mode` appeared.

## 4. Not verified, and deliberately not implemented

Two bullets need a signed-in TUI:

| Bullet | Why it could not be measured |
|---|---|
| `/config` collapsing `Editor Mode` and `Voice` into `Settings › <Group>` sub-pages | the panel is behind the login screen. `Esc` does not dismiss it; `GEMINI_API_KEY`, `GOOGLE_API_KEY` and `ANTIGRAVITY_API_KEY` are all ignored; OAuth needs a browser |
| inline-mode redraw erasing reprinted conversation lines | the trigger is "change the colour scheme in `/config`", i.e. the panel above |

The clone's `/config` is 26 flat rows with `›`-prefixed child labels and has no
sub-page model, so the first is a genuine functional gap. Both are now recorded
in `feature_diff_table.json` as `clone: false` rows with `agy: true` — they were
absent from the table entirely, which is worse than being wrong in it: an
unrecorded gap reads as an aligned feature.

A note on why they are `clone: false` rather than entries in the
`gapRows` map in `evidence_test.go`: that map classifies `clone: true` rows
that name no evidence path, i.e. "we claim this and cannot point at it". A
`clone: false` row is a declared gap by construction and must not name
evidence, so listing it there would duplicate the `clone` column. The guard
caught exactly that mistake when it was first attempted.

---

## 5. Files Changed

| Area | Files |
|---|---|
| Version pin | `internal/core/version/version.go`, `AGENTS.md` |
| Extraction baseline | `out/extracted-1.5.20/` (new), `out/extracted-1.5.19/` (retired) |
| Changelog contract | `internal/cli/testdata/changelog_reference.txt`, `changelog_upstream_1.5.20.md`, `changelog_data_test.go`, `changelog_stubs_test.go` |
| Help contract | `internal/cli/testdata/help_reference_1.5.20.txt` (new), `help_reference_1.5.19.txt` (removed), `scripts/re/capture_help_1.5.20.sh` (new) |
| Drift lock | `internal/infra/referencedrift/reference.lock.json` (version, lag_note, 22 artifact digests) |
| RE tooling defaults | `scripts/re/{drift_analyzer.py,drift_check.sh,verify_reproducibility.py,parity_fuzz.py,fetch_changelog.py}`, `cmd/tui-inventory/main.go` |
| Slash prompt offsets | `devutils/wirealign/slashprompts.go`, `slashprompts_binary_test.go` |
| Conversations: byte formatting | `internal/app/session/conversations/format.go`, `conversations_test.go` |
| Conversations: `compact` | `internal/app/session/conversations/compact.go`, `compact_test.go`, `list.go`, `store.go`, `internal/cli/conversations_cmds.go` |
| Conversations: unknown `--conversation` | `internal/app/session/convstore/metadata_cache.go`, `internal/printmode/conversation_refusal.go` (+tests) |
| Docs | `docs/guide/reference-drift.md` (new delta section), this file |

---

## 6. What the slash surface said

All seven pinned prompt literals moved in the string table and **none of them
changed**: `/learn`, `/grill-me`, `/plan`, `/teamwork`, `/goal`, `/schedule` and
the `/boost` `<ORCHESTRATOR>` wrapper are byte-identical at 1.5.19 and 1.5.20.
Only the file offsets needed updating. That is the cleanest possible answer for
this surface — no body was re-pinned, no `NotSent` classification moved.

The measurement also confirmed the 1.5.19 reading of `/boost`: the reference
still ships the body and still does not send it on this account, so the
contingent pin stands unchanged.
