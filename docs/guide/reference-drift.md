# Reference drift

> The gate that notices when the reference binary moves, and how to re-evidence an artefact.

## Reference drift (`internal/infra/referencedrift`, cycle `reference-drift`)

The parity claim in the README — "byte-level parity with `agy X.Y.Z`" — expires, and
Google's auto-updates expire it without asking. `internal/infra/referencedrift` is what notices.

`reference.lock.json` records three things:

| Field | Meaning |
|---|---|
| `version` | the reference release the clone emulates. Must equal `cli.ReferenceVersion`; `internal/cli`'s `TestReferenceVersion_MatchesDriftLock` pins the two together. |
| `lag_acknowledged_through` | the newest upstream release we have **consciously declined** to re-evidence, with `lag_note` saying why. |
| `artifacts[]` | every version-scoped fixture: `path`, `captured_at`, `digest` (sha256), `live`, and `how` to re-verify. |

The gate's semantics are the non-obvious part, and they are deliberate:

- A **digest mismatch or missing artifact** is a bug in *this* repo. Always fails.
- The live binary **past** `lag_acknowledged_through` fails — nobody has looked at that release.
- The live binary **within** the acknowledged ceiling passes, but the report lists which
  artifacts are now suspect.

So the gate is **not** "live version must equal the pin". Lagging upstream is normal for a
reverse-engineering workspace, and a gate phrased that way goes permanently red on every
patch release, gets skipped, and recreates the exact false confidence it exists to remove.
Accepting drift is a committed decision with a `git blame`, not an env var.

`CompareVersions` orders numerically; `"1.4.10" < "1.4.9"` lexicographically, which would let a
patch release read as *older* than the pin and walk drift straight through the gate.

An artifact's `captured_at` is allowed to exceed `version` — the changelog is captured at 1.4.3
while the clone still emulates 1.4.2. The two fields answer different questions ("what do we
emulate" vs "when was this recorded"). What is forbidden is an artifact stamped from a release
*newer than the installed binary*.

When the reference moves:

```sh
go test ./internal/referencedrift/                          # see what is now suspect
agy changelog > internal/cli/testdata/changelog_reference.txt   # re-capture what you can
go test ./internal/referencedrift/ -run TestReferenceLock -update   # reseal the digests
```

`-update` is idempotent. It rewrites digests only — `captured_at` stays put, because moving an
artifact onto a newer reference is the decision the gate is meant to make loud.

Reports: `docs/cycles/reference-drift/deliverable.md`. Known still-unverified against 1.4.3:
`internal/app/prompt/agyprompt/testdata/capture_1.4.4.{txt,json}` (re-evidenced at 1.4.4) and
`internal/app/tools/surface/testdata/advertised_tools_1.4.3.txt` (re-verified at 1.4.4).

**Re-evidenced at 1.4.5** (`docs/cycles/reference-drift-145/`): eight of the
gate's ten SUSPECT artifacts were re-captured live and compared byte for byte.
Only `capture_1.4.4.json` (its inputs are environment-specific) and
`internal/app/tools/testdata/result_texts_1.4.4.txt` (the 32 result texts need a
tool-using turn under a pty harness) are still unverified. The re-verification
found four real drifts, all fixed in that cycle: the `<user_rules>` semantics,
a new `ExactTiming` parameter on `schedule`, a 72nd RPC
(`FetchSandboxPort`) in the public proto, and `ConfigOverrides.autonomous` in
the internal one.

**Re-evidenced at 1.4.6** (`docs/cycles/reference-drift-146/`): the prompt
changed, so the 1.4.4 pair was *superseded* by `capture_1.4.6.{txt,json}` and
the model-declaration fixture by `model_tools_1.4.6.json`; the shared
`~/.gemini/skills` library **is** in the prompt (the earlier "`/skills`-only"
claim came from captures taken on a machine whose library was empty), the
custom agent's body is split at level-1 Markdown headings, the public proto
grew 72 → 77 RPCs, and `run_command` gained `BypassSandbox`. The clone's
`agyprompt.Build()` now reproduces the live 1.4.6 prompt **byte for byte**
(70,853 B). `result_texts_1.4.4.txt` is the one artifact still SUSPECT — it
was not re-captured, and the gate keeps saying so.

**Re-evidenced at 1.4.7** (`docs/cycles/reference-drift-147/`): the clone is
pinned to 1.4.7 and the changelog feed grew the `1.4.6:` section. The
`--help` surface (30 commands), the 60-name advertised list and the twelve
model declarations are all **byte-identical** to 1.4.6 — the `<terminal_sandbox>`
section and `run_command.BypassSandbox` are conditional on `--sandbox`, not on
the version. The one real behaviour change was the **custom-agent tool
surface**: all seven declarations were rewritten (`toolSummary`/`toolAction`
dropped, descriptions reworded, `minLength`/`enum`/`maxItems` added). The
public proto grew 77 → 79 RPCs (`ListAgents`, `GetChangelistStatus`) and the
internal one gained `ConfigOverrides.is_cel_only` / `cel_type`.
`result_texts_1.4.4.txt` is still the one artifact SUSPECT — it was not
re-captured, and the gate keeps saying so.

**Re-evidenced at 1.4.8** (`docs/cycles/cycle-350-agy-1.4.8-alignment/`): the
clone is pinned to 1.4.8. The **served changelog feed did not grow** — its
newest section is still 1.4.7, so the 1.4.8 release notes (published in the
public repository) are not in the feed the reference reads. `--help`, the
60-name advertised list, the twelve model declarations and the prompt's static
sections are all **byte-identical**; the public proto kept its 79 RPCs and
gained one field (`ProjectResource.default_branch`), the internal proto and
the prompt descriptor are byte-identical, and chroma is still upstream
v2.27.0. What did move: the **language server's** proto grew 351 → 358 RPCs
(eight arrived, `GetResolvedCascadeConfig` left), the embedded
`model_profiles.json` changed (three new aliases, the browser-subagent
placeholder, the marketplace-search flag), the seed set moved 165,692 →
166,181 names, and the one **behavioural** change on the wire: a failed tool
call now comes back under `response.error` instead of `response.output`
(【一手】, captured live — `internal/app/tools/surface/testdata/tool_errors_1.4.8.txt`).

**Re-evidenced at 1.4.9** (`docs/cycles/cycle-362-agy-1.4.9-alignment/`): the
clone is pinned to 1.4.9 (sha256 `a66421b7…`). The **served changelog feed
grew by one section** — the 1.4.8 section arrived, so the feed is now
180,524 bytes / 1,038 lines / 79 sections / 881 bullets — but its newest
section is **still 1.4.8**: the 1.4.9 release notes live in the vendor's
public repository only, and they are recorded verbatim in
`internal/cli/testdata/changelog_upstream_1.4.9.md`, the way the 1.4.8 notes
were. `--help` is byte-identical to the 1.4.6 capture once the clone's own
four commands are removed. What did move is **behaviour**, and the clone
implements six of the fourteen 1.4.9 bullets: an unmatched tool call or
result is left out of the request (both the CloudCode dialect and the
Gemini API-key dialect), the invisible U+FFF9 / U+FFFA never reach the
terminal, the plugin validator checks the name and the logo, Vim's empty
last line and carried operator behave, a corrupt image is rejected with the
real header offset, and image pasting attaches an image from the clipboard
or from a dropped file. The other eight are documented in the cycle report
— four are not applicable to the clone's architecture, four are open.

**Not** re-verified at 1.4.9, and therefore still stamped 1.4.8: the sixty
advertised tool names, the twelve model declarations, the system prompt's
static sections, the remote-control and language-server descriptors, chroma,
the embedded `model_profiles.json`, the overflow message, the
session-summary prompt and the tool result texts.

**Re-evidenced at 1.4.10** (`docs/cycles/cycle-363-agy-1.4.10-alignment/`): the
clone is pinned to 1.4.10 (sha256 `35605054…`). The **served changelog feed
grew by one section** — the 1.4.9 section arrived, so the feed is now
184,882 bytes / 1,054 lines / 80 sections / 895 bullets — but its newest
section is **still 1.4.9**: the 1.4.10 release notes live in the vendor's
public repository only, and they are recorded verbatim in
`internal/cli/testdata/changelog_upstream_1.4.10.md`, the way the 1.4.9 notes
were. `--help` is byte-identical to the 1.4.6 capture once the clone's own
four commands are removed. What did move is **behaviour**, and the clone
implements four of the six 1.4.10 bullets: startup memory trim after 15 seconds
via `runtime/debug.FreeOSMemory` (`internal/infra/memtrim`), post-compaction size
counts carried content (`internal/core/compaction`), subagent compaction keeps
parent's task, ID, and 10 most recent parent messages (`internal/app/subagenttools`),
and image limits are capped at 2000px per side with large PNG converted to JPEG
and MIME type following bytes (`imagery`). The pclntab seed set is regenerated
from the 1.4.10 binary (167,678 names recovered, 3,751 added and 2,255 removed
vs 1.4.8), the Ghidra project was rebuilt (167,658 functions created, 0 failed),
and 2,366/2,366 priority functions were decompiled with 0 errors across 110 packages
(345,662 LOC).

**Re-evidenced at 1.4.11** (`docs/cycles/cycle-365-agy-1.4.11-version-alignment/`):
the clone is pinned to 1.4.11 (sha256 `09cefed6…`). Cycle 364 had already
mapped the 1.4.11 *behaviour* onto the clone; this cycle moves the **version
number** with it — `internal/cli.ReferenceVersion`, the drift lock, the npm
wrapper's `version` / `pigasusVersion`, the wasm runner's `1.4.11-wasm`, and
the `README.md` / `AGENTS.md` statements (which still said 1.4.9). The
**served changelog feed grew by one section** — the 1.4.10 section arrived,
so the feed is now 186,601 bytes / 1,062 lines / 81 sections / 901 bullets —
but its newest section is **still 1.4.10**: the 1.4.11 release notes live in
the vendor's public repository only, and they are recorded verbatim in
`internal/cli/testdata/changelog_upstream_1.4.11.md`, the way the 1.4.10
notes were. Because the pin now equals the live binary's version, the lock's
`lag_acknowledged_through` was **removed** (a lag acknowledgement must be
strictly newer than the pin) and the gate reports the twenty-odd artefacts
that were captured from an older binary as SUSPECT.

**The RE pipeline was regenerated at 1.4.11** (commit `cc4690f8`, "regenerate
priority function decompiles for agy 1.4.11"). The seed set
(`out/local-macos/seeds/`) holds **168,548** functions and the lock records it
as captured at 1.4.11; the Ghidra project, the decompiled output, the priority
list and the **112** per-package `out/local-macos/decompile-*.md` reports were
rebuilt from it — **2,397/2,397** priority addresses resolved, 0 unresolved,
350,577 LOC across 111 Go packages. `out/local-macos/decompile-summary.md` is
the headline table; `out/local-macos/FINDINGS.md` still carries the older
1.4.6 numbers in its "current tree" section, and the summary is the newer
record.

The seed set was last regenerated at 1.4.6 (`out/local-macos/seeds/`, 161,286
functions), and so was everything derived from it — the Ghidra project
(`out/local-macos/proj`), the decompiled output (`out/local-macos/dec/`), the
priority list, the MCP query plan and the 102 per-package
`out/local-macos/decompile-*.md` reports (2,290/2,290 addresses resolved, 0
skipped). The seed set is a registered lock artifact, so the gate now watches
it too. **It was *not* regenerated at 1.4.7 or 1.4.8** — every address moves on every
release, so the RE pipeline is a separate cycle. The 1.4.8 seed set is not
committed either: only the *name-level* difference is
(`out/local-macos/seeds/diff_1.4.7_1.4.8.txt`, 782 names added, 293 removed).

### Re-anchoring the citations without rebuilding the pipeline

The seed *set* staying at 1.4.7 does **not** mean the repository's addresses
stay at 1.4.7. Cycle `359` re-anchored every address this repository cites
against the 1.4.8 binary without touching the RE pipeline:

| what | how it was re-anchored |
|---|---|
| function entries | each 1.4.7 address was looked up in the 1.4.7 seed set, its *name* taken from there, and that name looked up again in the 1.4.8 seed set |
| rodata literals | each 1.4.7 address was resolved to its bytes in the 1.4.7 binary, the bytes matched against the 1.4.8 binary, and the 1.4.8 address taken from the match |
| data globals | slice headers and string headers were re-read out of the 1.4.8 binary's data section |

The second row is the one that cannot be skipped: a *name* is not a unique
key in a Go binary (a method is emitted once per receiver shape), so a
function address was never remapped by arithmetic — it was remapped by name
lookup plus a byte-level confirmation. Every remapped pair was then checked
back against the 1.4.8 seed set, and every literal against the 1.4.8
binary's bytes. Report:
[`cycle-359-agy-1.4.8-reanchor`](../cycles/cycle-359-agy-1.4.8-reanchor/deliverable.md).

Two things this cycle could **not** do, and therefore did not do:

- the **IDE language server** is a *different binary* with its own address
  space. Its 170,786-name seed set is byte-identical to the committed one, so
  every `LS 0x…` citation in the tree is still correct and was left alone.
  The `localharness` binary is a third address space and was left alone for
  the same reason.
- the **type descriptor** addresses (`abi.Type` pointers) cannot be resolved
  out of a stripped Go binary — the `namedata` layout they point at is not
  recoverable statically. Two citations that used one were replaced with
  evidence that *is* recoverable, rather than being carried forward.

---

## The 1.5.16 → 1.5.17 delta

> Recorded 2026-11-26. This section is the durable evidence for the bump: the
> `out/extracted-1.5.16/` tree was retired in the same change, so the
> differences are written down here rather than left implicit in a directory
> that no longer exists.

Extracted with `python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy` into
`out/extracted-1.5.17/`. The release notes came from
`python3 scripts/re/fetch_changelog.py --version 1.5.17`, stored as
`internal/cli/testdata/changelog_upstream_1.5.17.md`.

### Unchanged

| Artifact | Evidence |
|---|---|
| Built-in changelog feed | byte-identical: 259,799 bytes / 1,352 lines / sha256 `b777354c…25e521`. `changelog_reference.txt` and the five constants in `changelog_data_test.go` did not change. |
| Embedded chroma lexers | all 353 XML files, same file set and same bytes |
| `prompt`, `trajectory`, `trajectory_steps`, `cascade_plugins` protos | descriptor bytes unchanged (only the file offset moved) |

### Changed

`cortex` proto (`exa.cortex_pb`, 516 messages / 90 enums in both releases):

```
RunCommandToolConfig:
  + 28 repeated RunCommandToolConfig.EnvEntry env;

PolicyGuardianConfig:
  + 26 TYPE_BOOL enable_proctor_read_budget;
  + 27 PolicyGuardianConfig.SkillScanMode proctor_skill_scan_mode;

PolicyGuardianCoverage.Area (new values 7..16):
  + url_data_exfil, destructive_action, remote_code_exec, dependency_install,
    skill_supply_chain, mcp_tool_use, recon, user_coercion,
    post_exec_tampering, network_exposure
```

`remote_agent_proxy` proto (`google.gca.aicode.v1main`): 368 → 391 messages,
20 → 26 enums. New messages include `MemoryConfig` (client_id, root_dir, mounts,
memory_rules_disabled, ambient_memory_disabled), `MemoryMount` (dumbo,
description), `DumboMemoryMount` (group, read_only) and `AgentPluginConfig`
(plugin_id, enabled, argument_values).

Six RemoteAgentProxy RPCs are genuinely new — they are absent from the 1.5.16
symbol table and present in 1.5.17:

| RPC | 1.5.16 | 1.5.17 | clone |
|---|---|---|---|
| `UploadSkill` | 0 | 17 | not implemented |
| `ListAgentSidecars` | 0 | 19 | not implemented |
| `SummarizeVoiceChat` | 0 | 18 | not implemented |
| `UpdateAgentRemoteSession` | 0 | 39 | not implemented |
| `UpdateAgentRemoteSessionViewerState` | 0 | — | not implemented |
| `ListAgentConfiguredPlugins` | 0 | 16 | not implemented |
| `DeleteSkill` | 33 | 48 | served (`remotecontrol/plugins_ls.go`) |

New upstream symbols also include
`openaiconverter.(*ResponsesStreamState).recordReasoningDelta` /
`extractReasoningSummaryText` (reasoning-summary streaming on the OpenAI
Responses path) and the `PolicyGuardianMonitor` post-tool verdict helpers.

### Deliberately not implemented

The six RPCs, the altscreen mouse-selection input model, the `/model`
Orchestrator rework, and the auth/quota/stream-resume fixes each need their own
cycle with wire evidence. That evidence is currently unavailable: the reference
account is suspended, so the binary could be extracted but not driven. **No live
parity was performed for 1.5.17.** The `how` notes in `reference.lock.json` say
so, and only the artifacts that were statically re-verified against the new
extraction carry a 1.5.17 re-verification claim.

## The 1.5.17 → 1.5.18 delta

> Recorded 2026-11-26. The `out/extracted-1.5.17/` tree was retired in the
> same change, so the differences are written down here rather than left
> implicit in a directory that no longer exists.

Extracted with `python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy` into
`out/extracted-1.5.18/` (67 MB, 1,002 files). The release notes came from
`python3 scripts/re/fetch_changelog.py --version 1.5.18`, stored as
`internal/cli/testdata/changelog_upstream_1.5.18.md`.

Reference binary: 228,748,896 B, sha256 `89d0b97a9ebcefca…` — the installed
`~/.local/bin/agy` prints `1.5.18`.

### `agy changelog` is not an embedded feed

Every earlier cycle described the fixture as an "embedded changelog feed". It is
not. The reference **fetches** the vendor's public
`https://raw.githubusercontent.com/google-antigravity/antigravity-cli/refs/heads/main/CHANGELOG.md`,
caches it at `~/.gemini/antigravity-cli/cache/CHANGELOG.md`, drops the newest
section (the binary always ships one release behind), and re-renders the rest:

```
## 1.5.18        →  1.5.18:
- Fixed …        →  · Fixed …
(blank line between sections)
```

Converting the 1.5.18 fetch that way reproduces the capture **byte for byte**
(273,878 B). Two consequences the old wording hid:

- the fixture is only as fresh as the machine's cache — the 1.5.17 fixture was
  a 2026-11-22 cache, not a 1.5.17 fetch;
- a new release *does* move the fixture, because a new section appears at the
  top. 1.5.17 → 1.5.18 grew it 259,799 → **273,878 B**, 1,352 → **1,407
  lines**, 98 → **101 sections**, 1,157 → **1,206 bullets**, sha256
  `b777354c…` → `ef967da8…`, and the newest section is now `1.5.17:`.

### Unchanged

| Artifact | Evidence |
|---|---|
| Embedded chroma lexers | all **353** XML files, same file set, same bytes |
| `cortex` proto | 516 messages / 90 enums, unchanged |
| `trajectory`, `trajectory_steps` protos | unchanged |
| `agy --help` (13 commands) | byte-identical to the 1.5.17 capture — re-captured verbatim as `internal/cli/testdata/help_reference_1.5.18.txt` |
| 63 known tool names | every name still present in the binary |
| Context-overflow message | unchanged |
| Session-summary prompt (3,931 chars) | unchanged |

### Changed

`remote_agent_proxy` proto (`google.gca.aicode.v1main`): 391 → **406
messages**, 26 → 26 enums. New: `ManageConversationSidecar`,
`ListConversationSidecars`, `GetConversationSidecarLogs`, `LaunchMcpApp`,
`CallMcpAppTool`, `GetMcpAppResource`, `ListMcpServerTools` (each with its
`Request`/`Response` pair) and `McpServerToolInfo`.

`remote_agent_proxy_pb` (`exa.remote_agent_proxy_pb`): 14 → **18 messages**
(`ConversationSidecarIngress`, `PluginSidecarSummary`, `PluginVariable`,
`PluginVariableSpec`), 7 → **9 enums** (`ConversationSidecarAction`,
`ConversationSidecarCallbackMode`).

The language server gained `ListAgentWorkspacePermissions` /
`SetAgentWorkspacePermissions` and the `AgentWorkspacePermission` enum.

The embedded `model_profiles.json` gained
`base.remote-human-identity-survey-percent: 30` and one science-shelf plugin
(`antigravity-plugins-official/plugin/mass-spectrometry`).

New pclntab symbols include `media.decodeImageMedia` (and the removal of
`media.ResolveMediaMetadata`), i.e. the reference now fully decodes an image
before attaching it — the "half-written image" fix.

### Implemented here (and where)

| 1.5.18 bullet | Where | Evidence |
|---|---|---|
| Reject truncated or corrupt images when viewing files | already decoded by `imagery.Prepare`; now **pinned** | `internal/app/tools/filesystem/image_attach_test.go` — six broken-image shapes, plus the control case |
| File permission rules apply to `file:///` URIs | `internal/core/fileuri` (new Tier-1 package) consumed by `permissions.normalisePath`, `tools.ReadPath` and `tools.WorkspacePath` | `internal/core/fileuri/fileuri_test.go`, `internal/core/policy/permissions/fileuri_test.go`, `internal/app/tools/filesystem/fileuri_test.go` |
| Remote Control: copy keeps blank lines; LaTeX in subagent replies; `$var` not math; quota panel empty state | the whole 1.5.18 web bundle replaced verbatim | `internal/rcfrontend/bundle_1_5_18_test.go` — bundle digest + one assertion per bullet |
| Windows plugin cross-drive load | **not applicable**: the clone resolves plugin roots with `filepath.Join` on a single config home and has no drive-letter relativisation to fix | — |

The `file:///` fix is the one with a measured before/after. On the 1.5.17
clone, `deny(read_file(/etc/passwd))` answered:

```
target="/etc/passwd"        verdict=deny
target="file:///etc/passwd" verdict=allow     ← the bypass
```

and `read_file("file:///…/secret.txt")` failed with
`open …/ws/file:/…/secret.txt: no such file or directory`, i.e. the tool and
the permission engine disagreed about which file the call was about. Both
halves now resolve the URI through the same package.

### Deliberately not implemented

The conversation-sidecar and MCP-app RPCs, `List/SetAgentWorkspacePermissions`,
and the `PolicyGuardian` additions each need their own cycle with wire
evidence. That evidence is unavailable: the reference account is suspended, so
the binary can be extracted but not driven. **No live parity was performed for
1.5.18.** The fifteen artifacts still stamped `captured_at` ≤ 1.5.16 need a
live session to re-record (the tool-error and result-text captures need
`CLOUD_CODE_URL` pointed at `devutils/refcapture`, the custom-agent
declarations need `--agent`, the model declarations need a sandboxed
`streamGenerateContent` body), and `reference.lock.json`'s `lag_note` says so
rather than implying verification.

## The 1.5.18 → 1.5.19 delta

> Recorded 2026-11-28. The `out/extracted-1.5.18/` tree was retired in the
> same change, so the differences are written down here rather than left
> implicit in a directory that no longer exists.

Extracted with `python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy` into
`out/extracted-1.5.19/` (68 MB, 1,004 files). The release notes came from
`python3 scripts/re/fetch_changelog.py --version 1.5.19`, stored as
`internal/cli/testdata/changelog_upstream_1.5.19.md` (12 bullets).

Reference binary: 229,574,304 B, sha256 `757cf6cc4e88ca12…` — the installed
`~/.local/bin/agy` prints `1.5.19`. The vendor's auto-updater manifest
(`darwin_arm64.json`) reports `1.5.19-4821414830800896` at 100 % rollout,
sha512 `d798b1b2…`.

### `agy changelog`'s "one release behind" rule is a COLD-CACHE path

The 1.5.17 → 1.5.18 section above states that the reference "drops the newest
section (the binary always ships one release behind)". That is only true when
the vendor's `CHANGELOG.md` is not already cached. Measured on 1.5.19
(2026-11-28), same binary, same machine, only `$HOME` differing:

| Cache state | First section | Size | Lines | Sections | Bullets |
|---|---|---|---|---|---|
| warm (`~/.gemini/antigravity-cli/cache/CHANGELOG.md` present) | `1.5.19:` | 277,620 B | 1,430 | 103 | 1,225 |
| cold (fresh `$HOME`, fetched in the same run) | `1.5.18:` | 275,201 B | 1,416 | 102 | 1,213 |

Copying the warm cache file into a throwaway `$HOME` reproduces the warm output
**byte for byte** (`1b57d604…`), so the difference is cache state, not network
or timing. A warm run prints the binary's own release section; a cold fetch
drops it. The tracked fixture is the warm capture, i.e. the complete changelog,
and `changelog_data_test.go` records both measurements so the next bump does
not have to rediscover them.

### Changed

| Field | 1.5.18 | 1.5.19 |
|---|---|---|
| Binary | 228,748,896 B, `89d0b97a…` | **229,574,304 B**, `757cf6cc…` |
| pclntab seeds | 190,274 names | **191,193** names (+985 / −68 unique symbols) |
| `agy changelog` feed (warm) | 273,878 B / 1,407 lines / 101 sections / 1,206 bullets | **277,620 B / 1,430 / 103 / 1,225**, `ef967da8…` → `1b57d604…` |
| `agy --help` | 13 commands | **14** — `conversations   Manage saved conversations (list, clean)` |
| `cortex` proto | 5,589 lines | **5,594** lines |
| `remote_agent_proxy` proto | 2,993 lines | **3,133** lines |
| `//go:embed` tree | 450 files | 450 files, **four changed**: `swarm/sidecars/swarm_board/{app.js,board_cache.mjs,main.mjs}` and `skills/generative_ui/SKILL.md` |
| Behavioural pin (`version.Reference`) | 1.5.18 | **1.5.19** |

The new `conversations` subcommand is backed by a whole `jetski/cli/conversations`
package (`List`, `PlanClean`, `ExecuteClean`, `ParseByteSize`, `ParseDuration`,
`FormatBytes`, `buildCleanTree`, `collectGuardIDs`, `anyLockHeld`,
`isOwnedSideQuestion`, …) plus `main.handleConversation{,List,Clean}`. The TUI
side gained eighteen `ConversationModel` methods for the transcript/rewind
surface: `doubleEscPromptAvailable`, `transcriptPromptItems`,
`selectTranscriptPrompt`, `rewindFromTranscript`, `canRewindInTranscript`,
`hasRewindablePrompt`, `hasVisibleRewindablePrompt`, `inlineRewindAvailable`,
`openInlineConversationRewind`, `highlightTranscriptSelectedPrompt`,
`isRewindableTranscriptStep`, `transcriptRewindTarget`,
`activeSelectedPromptStep`, `scrollIndicatorAt`, `frameScrollIndicatorSpan`,
`jumpToBottom`, `pendingLineLayout`, `hintLineLayout`.

New symbols also name the other 1.5.19 fixes directly:
`oneharness/internal/agentexecutor.(*idleNudger)` (`.run`, `.maybeStart`,
`.workStatus`, `.stop`, `formatIdleNudgeMessage`) and
`jetski/cli/backend.applyBackgroundTaskIdleNudgeOverride` with
`CascadeExecutorConfig.BackgroundTaskIdleNudgeSeconds` — the quiet-session
resume; `cortex_go_proto.(*PermissionConfig).AdminControlsApplied` and the
`management_service.AdminControls_AgentControls_PermissionPreset` enum — the
admin-removed permission rule fix; `statusSlot.fitWithScroll` — the scroll
indicator.

### Unchanged

| Surface | Evidence |
|---|---|
| CLI flags | 29 → **29**, no additions or removals (`drift_check.sh`) |
| Slash commands | 47 → **47**, no additions or removals |
| Model tool schemas | 13 → **13**, no added / removed / modified tools |
| `trajectory`, `trajectory_steps` protos | unchanged (189 / 128 lines) |
| Embedded chroma lexers | unchanged file set and bytes |

Drift gate result for this bump: **255 alerts, all `WARNING`, zero `CRITICAL`**,
and every one of them a symbol addition in an unreleased-by-the-clone subsystem.
No live parity was performed — the reference account is suspended.

## The 1.5.19 → 1.5.20 delta

> Recorded 2026-11-29. The `out/extracted-1.5.19/` tree was retired in the
> same change, so the differences are written down here rather than left
> implicit in a directory that no longer exists.

Extracted with `python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy` into
`out/extracted-1.5.20/` (68 MB, 191,197 seeds). The release notes came from
`python3 scripts/re/fetch_changelog.py --version 1.5.20`, stored as
`internal/cli/testdata/changelog_upstream_1.5.20.md` (6 bullets).

Reference binary: 229,837,584 B, sha256 `5928eb6cde4b8d0b…` — the installed
`~/.local/bin/agy` prints `1.5.20`. The vendor's auto-updater manifest
(`darwin_arm64.json`) reports `1.5.20-6722198040346624` at 100 % rollout,
sha512 `06e86a6c…`.

### What could be measured, and what could not

The account is still suspended: a turn answers

```
error: This service has been disabled in this account for violation of Terms
of Service. …
AGY_ERROR: {"short_error":"PERMISSION_DENIED (code 403): …","retryable":false}
```

so **no turn was run**. Unlike the 1.5.19 bump, though, the *argument surface*
was driven, which is where three of the six bullets live. These are first-hand:

| Surface | Why it works without an account |
|---|---|
| `agy --help`, `agy <cmd> --help` | prints before any auth |
| `agy changelog` | reads/fetches the vendor's `CHANGELOG.md` only |
| `agy conversations list` / `clean` / `compact` | operates on the local store |
| `agy --model … --effort …` validation | rejects before any request |
| `agy acp` `initialize` | handshakes; `session/list` then answers `-32000 Authentication required` |
| the TUI's first frame | renders the login screen |

The TUI login screen is a hard gate: `Esc` does not dismiss it, and
`GEMINI_API_KEY` / `GOOGLE_API_KEY` / `ANTIGRAVITY_API_KEY` are all ignored (each
still reaches the same 403). Anything that needs a signed-in session — the
`/config` panel, an inline-mode redraw — **could not be observed at all** and is
recorded below as unverified rather than implemented from inference.

### Changed

| Field | 1.5.19 | 1.5.20 |
|---|---|---|
| Binary | 229,574,304 B, `757cf6cc…` | **229,837,584 B**, `5928eb6c…` |
| pclntab seeds | 191,193 names | **191,197** names (+143 / −21) |
| `agy changelog` feed (warm) | 277,620 B / 1,430 / 103 / 1,225 | **279,416 B / 1,438 / 104 / 1,231**, `1b57d604…` → `669aa638…` |
| `agy --help` rows | 14 | **14** — no row added; the `conversations` row's parenthetical became `(list, clean, compact)` |
| `agy conversations compact` | absent | **new** (`--dry-run`, `--yes`/`-y`, `--undo`, `--delete-backups`) |
| `cortex` proto text | 5,594 lines | **197,192 B** (`cortex_1.5.20.txt`) |
| `remote_agent_proxy` proto text | 3,133 lines | **106,191 B** (`remote_agent_proxy_1.5.20.txt`) |
| Behavioural pin (`version.Reference`) | 1.5.19 | **1.5.20** |

The `/boost`, `/goal`, `/plan`, `/teamwork`, `/learn`, `/grill-me` and
`/schedule` literals all moved in the string table and **none of them changed**:
the six pinned bodies are byte-identical at both releases, so
`slashprompts_binary_test.go` only needed new offsets. That is the cleanest
possible answer for the slash surface.

The new symbols name the three 1.5.20 behaviour changes directly:

- `dbtrajectory.CompactCopy`, `dbtrajectory.dedupExecutorMetadataRows`,
  `dbtrajectory.vacuumInto`, `internal.DedupExecutorMetadata` — the
  `conversations compact` half (SQLite rebuild + metadata de-duplication).
- `cli/conversations.conversations.{BackupDir, ListBackups, PlanCompact,
  ExecuteCompact, UndoCompact, compactOne, undoOne, DeleteBackups, moveSQLite,
  removeSQLite, backupPath}` — its command surface.
- `admincontrols.(*Manager).{Snapshot, ApplyPermissionModelWithSnapshot,
  OverrideCascadeConfigWithSnapshot, enforcePermissionPresetCeiling}` and
  `(*PermissionModel).{EnforcesPresetCeiling, SettingsOptions}` — the
  `WithSnapshot` family that replaced `overrideCascadeConfigV2` and
  `applyPermissionPresetCeiling`, which are gone from this release.
- `cli/acp/server.(*Server).handleSessionList.func1` / `.gowrap1` — the ACP
  `session/list` rewrite the bullet describes, and the only symbol whose
  *removal* is also part of the story (the old body is gone).

### Three behaviours the clone gets wrong, proven today

These are the first 1.5.20 findings backed by a live differential rather than
by symbol names, and they are the reason this delta is not purely evidential.

**1. An unknown `--conversation` must fail, not silently start a new
conversation.** 1.5.20's fifth bullet. The reference:

```
$ agy -p "hi" --conversation 00000000-0000-0000-0000-000000000000
error: conversation "00000000-0000-0000-0000-000000000000" not found
$ echo $?
1
```

and in stream-json mode it emits `status:"ERROR"` with the same message as the
last event and also exits non-zero. The clone printed
`warning: … not found`, created a fresh conversation, answered the prompt and
exited 0.

**2. `conversations list`'s total line prints two decimals at GB scale.** Same
store, same rows: the reference prints `Saved conversations: 1203 (total 1.01 GB)`,
the clone `… (total 1.0 GB)`. The KB and MB rows agree, so the difference is the
rounding at GB, not the byte count.

**3. `conversations compact` does not exist in the clone at all.** The
reference's `--dry-run` on the same store:

```
Matched 10 conversation(s) to compact (683.0 MB on disk):
  ID                                    SIZE      MODIFIED    TITLE
  5d8b143e-ab08-49d9-96cf-2ae2761bd2bf  273.3 MB  2026-11-23  Verify AGY Data Uploads
  …
Skipping 1 conversation(s) open in another process.
Originals are kept as backups in …/conversations_precompact until you delete them.

Dry run only; no changes made.
```

### Not verified, and deliberately not implemented

Two of the six bullets need a signed-in TUI to observe. They are **not**
implemented from inference; they are recorded as known gaps:

| Bullet | Why it could not be measured |
|---|---|
| `/config` collapsing `Editor Mode` and `Voice` into `Settings › <Group>` sub-pages | the panel is behind the login screen; `Esc`, API-key env vars and OAuth-without-a-browser all fail |
| inline-mode redraw erasing reprinted conversation lines | the trigger ("change the colour scheme in `/config`") needs the panel above |

The clone's `/config` is still 26 flat rows with `›`-prefixed child labels and
has no sub-page model at all, so the first one is a genuine functional gap, not
a wording difference.

### Unchanged

| Surface | Evidence |
|---|---|
| CLI flags | 29 → **29**, no additions or removals (`drift_check.sh`) |
| Slash commands | 47 → **47**, no additions or removals |
| Model tool schemas | 13 → **13**, no added / removed / modified tools |
| Slash prompt bodies | all six pins byte-identical; only file offsets moved |
| Warm/cold changelog rule | unchanged; the cold capture is byte-for-byte the 1.5.19 fixture |

Drift gate result for this bump: **13 alerts, all `WARNING`, zero `CRITICAL`**.
No turn was run — the reference account is suspended — but the argument surface
was driven, so the three findings above are measurements rather than inferences.

## The 1.5.20 → 1.5.21 delta

> Recorded 2026-12-02. The `out/extracted-1.5.20/` tree was retired in the
> same change, so the differences are written down here rather than left
> implicit in a directory that no longer exists.

Extracted with `python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy` into
`out/extracted-1.5.21/`. The release notes came from
`python3 scripts/re/fetch_changelog.py --version 1.5.21`, stored as
`internal/cli/testdata/changelog_upstream_1.5.21.md` (23 bullets).

Reference binary: 231,602,128 B, sha256 `fcfb9a1f8858539d…` — the installed
`~/.local/bin/agy` prints `1.5.21`. The vendor's auto-updater manifest
(`manifests/darwin_arm64.json`) reports `1.5.21-6662629461196800` at 100 %
rollout, sha512 `57774b4d…`.

### What could be measured, and what could not

The account is still suspended, so **no turn was run**. The argument surface
was driven, and this time the changelog capture is a *real* `agy changelog`
run rather than a reconstruction — a warm cache in a throwaway `$HOME` is
enough, because the command only reads/fetches the vendor's `CHANGELOG.md`:

```sh
SCR=$(mktemp -d); mkdir -p "$SCR/.gemini/antigravity-cli/cache"
cp CHANGELOG.md "$SCR/.gemini/antigravity-cli/cache/"
HOME="$SCR" agy changelog > internal/cli/testdata/changelog_reference.txt   # exit 0
```

Same first-hand surfaces as 1.5.20: `agy --help` (all seventeen command
sections), `agy changelog`, and `agy conversations list|clean|compact`.
Anything that needs a signed-in session — the `/diff` mouse handling, the
`/config` panel, inline-mode redraw — **could not be observed** and is not
claimed.

### The feed is reproducible from the publisher's CHANGELOG.md

The feed is the reference's rendering of
[`google-antigravity/antigravity-cli/CHANGELOG.md`](https://github.com/google-antigravity/antigravity-cli/blob/main/CHANGELOG.md),
and it is worth having a mechanical check rather than "trust the capture":
re-fetch the publisher's file and re-derive the feed. Verified 2026-12-02,
after the fact, against a fresh fetch:

| Step | Rule |
|---|---|
| section header | `## X.Y.Z` → `X.Y.Z:` |
| bullet | leading `- ` → `· ` |
| blank after a header | dropped (the binary prints none) |
| **indented** heading | **dropped entirely** |

The last rule is the non-obvious one and it is a publisher typo, not a
transformation: the upstream file has exactly one indented heading,
` ## 1.1.4` (one leading space), which Markdown renders as an indented heading
and the reference's own renderer therefore does not treat as a section. Its
bullets fold into the `1.1.5:` block — which is why the feed has 105 sections
while upstream has 105 plain headings *plus* one indented one, and why the
string `1.1.4:` never appears as a header in the fixture at all.

Result of that transform on a fresh fetch: **284,970 bytes, byte-identical to
`internal/cli/testdata/changelog_reference.txt`** (sha256 `3c26a9a7…`). Two
independent paths therefore agree on the same bytes: the binary's warm-cache
capture, and the publisher's Markdown.

Content check, independently of bytes: upstream 1.5.21 has **23 bullets and the
feed carries the same 23, in the same order**, and the feed's 1.5.21 block is
the 5,533-byte body committed as
`internal/cli/testdata/changelog_upstream_1.5.21.md`. The whole feed agrees
section-by-section: 105/105 sections present, 1,254/1,254 bullets, and
**0 sections whose bullet lists differ**.

### Changed

| Field | 1.5.20 | 1.5.21 |
|---|---|---|
| Binary | 229,837,584 B, `5928eb6c…` | **231,602,128 B**, `fcfb9a1f…` |
| pclntab seeds | 191,316 names (`funcs.txt`) | **192,838** names |
| `agy changelog` feed (warm) | 279,416 B / 1,438 lines / 104 sections / 1,231 bullets, `669aa638…` | **284,970 B / 1,463 / 105 / 1,254**, `3c26a9a7…` |
| `agy --help` surface | 17 sections, 9,789 B | **byte-identical** (renamed `help_reference_1.5.21.txt`) |
| `cortex.proto` | 197,192 B, 516 messages | **198,016 B, 518 messages** |
| `remote_agent_proxy.proto` | 106,191 B | **110,811 B** |
| `remote_agent_proxy_pb.proto` | not extractable (0 B) | **8,751 B** — now extractable |
| `trajectory_steps.proto` | 4,752 B | 4,752 B, unchanged |
| `trajectory.proto` | 10,362 B | **not extractable** — see below; the empty `trajectory_1.5.21.txt` is committed on purpose |
| model catalogue | 13 families / 56 aliases | **10 payload families / 48 aliases** |

### Two SOP bugs this bump exposed

Both were latent, and both were found by *running* the documented routine rather
than reading it.

**`extract_agy.py` preferred the wrong binary.** `find_agy_binary` returned
`~/.openagy/bin/agy` — an unversioned symlink — *without resolving it*, so the
candidate list was sorted by the name `"agy"`, which sorts before every
`agy-<semver>` file. The symlink pointed at 1.5.17, so every extraction
recorded the wrong release and `verify_reproducibility` reported "Extracted
1.5.20 …" against a 1.5.21 golden. The fix: resolve each candidate before
sorting, prefer the vendor's own install point (`~/.local/bin/agy`, which is
what the auto-updater keeps current), and skip `*.old`. Proven:

```
$ python3 -c "from extract_agy import find_agy_binary; print(find_agy_binary())"
/Users/gear/.openagy/bin/agy-1.5.17     # before
/Users/gear/.local/bin/agy              # after, and its --version is 1.5.21
```

**The extracted changelog was a COLD capture.** `extract_agy.py` ran
`agy changelog` in the parent process, whose `$HOME` has no
`~/.gemini/antigravity-cli/cache/CHANGELOG.md` — so the run fetched, dropped the
newest section and printed `1.5.19:` (1,430 lines) into a file named
`changelog_1.5.21.txt`. The retired 1.5.20 tree shipped the same defect
(its `changelog_1.5.20.txt` also starts at `1.5.19:`, sha256 `1b57d604…`), so
this was pre-existing, not introduced here. The fix seeds a throwaway `$HOME`
with the vendor's `CHANGELOG.md` and warns if the capture does not start at the
requested version. The tracked file is now the warm capture — 1,463 lines from
`1.5.21:`, sha256 `3c26a9a7…`, byte-identical to
`internal/cli/testdata/changelog_reference.txt`.

With both fixed, `python3 scripts/re/verify_reproducibility.py --target agy`
reports **1000 identical files, 0 mismatches** against the 1.5.21 tree.

### `cortex.proto` gained a step type

The diff is 28 lines, all additions:

| Addition | Detail |
|---|---|
| `CORTEX_STEP_TYPE_CONFIG = 141` | a new step type. The clone does not emit it; a trajectory carrying one renders as an unknown step, which is the correct degradation until a turn can be observed |
| `message CustomizationRollout` | `id`, `version`, `channel`, `rollout_id`, `arm`, `reason`, `bucket_id_source`, `is_dirty_override` — with nested `Arm` / `Reason` / `BucketIdSource` enums |
| `CortexStepConfig` | `{full, delta}` |
| `CortexStepPlannerResponse` | nothing; the `steps` field kept its number and type |
| `CustomizationState` | `2 repeated CustomizationRollout rollouts` |
| sandbox settings | `7 allow_unrestricted_network` |
| a response message | `29 treat_whitespace_response_as_empty` |

### `trajectory.proto` is no longer an embedded descriptor

The extractor finds only *import-list* references to
`third_party/gemini_coder/proto/trajectory.proto` at 1.5.21 — the only
`0x0a <len> <path> 0x12 <len> "gemini_coder"` candidate is a different file's
descriptor that happens to follow the string, and `walk_end` runs into the
neighbouring `index_pb` descriptor. A gzip scan for Go's compressed rawDesc form
found nothing either. So `trajectory_1.5.21.txt` is empty and **the 1.5.20
capture is the last one**. This is a property of the binary, not of the
extractor: `trajectory_steps.proto`, which is the *same* family and import, is
still extractable in full.

Consequence for the clone: `internal/infra/remotesession` reads trajectory JSON
rather than a descriptor, so nothing there depends on it. What does depend on it
is the claim "*the proto has no interaction id*" (see
[`remote-control.md`](remote-control.md) §known limits): that claim was verified
against the 1.5.20 descriptor and cannot be re-verified from 1.5.21's binary.
It is left as measured-at-1.5.20 rather than re-asserted.

### The model catalogue moved, and the clone was re-aligned

This is the only change with a behavioural consequence in the clone.
`model_profiles_1.5.21.json` is committed and `internal/features/models/modelctx`
is pinned to it:

| 1.5.20 | 1.5.21 | Effect |
|---|---|---|
| `M318` + aliases `M319`, `M320` | retired; **`M322`** arrives | all three 3.8 Flash tiers fold onto M322 (256 000 checkpoint / 32 768 reserve) |
| `M417` + aliases `M418`, `M419`, `M421` | retired; **`M420`** arrives | `M427`/`M437`/`M438`/`M670` re-fold onto M420 (512 000) |
| `M26` (the 160 k Claude family) | retired | `claude-opus-4-6-thinking` now resolves to M420 |
| `M35` | retired | `claude-sonnet-4-6` now resolves to M400 (256 000) |
| `MODEL_OPENAI_GPT_OSS_120B_MEDIUM` | retired | no profile; the catalogue row stays at its captured limits |
| — | **`M538`, `M539`** arrive | fold onto M400 |
| `base` flags | `enable-holiday-frost`, `enable-settings-search` | new feature flags |

The 3.8 Flash hard-limit checkpoint is unchanged at 223 232
(`256 000 − 32 768`): M322 kept M318's numbers. The Claude families moved:
160 000 → 256 000 (M400) and → 512 000 (M420), both with a 32 768 reserve.

Two tests were wrong in a way only this release exposed:

- `TestProfilesDeltaFromThe153Document` called `loadDocument` — the *live*
  baseline — so it silently became a "1.5.3 vs whatever is current" test. It
  stayed green at 1.5.20 only because 1.5.19 and 1.5.20 shared a catalogue. It
  now reads the 1.5.19 document explicitly, and its per-family assertions read
  from that document rather than from the live table.
- the changelog byte pin compares `len(string)`, i.e. **bytes**, while the feed
  has 2 879 `·` characters at two bytes each: 284 970 B vs 283 469 characters.

The 1.5.21 delta has its own test, `profiles_1521_test.go`.

### Not verified, and deliberately not implemented

| Bullet | Why |
|---|---|
| `/diff` mouse support | a signed-in TUI surface |
| `PostToolUse` `overwriteResult` | needs a hook round trip through a live turn |
| startup / sign-in latency and reliability | needs the network path the suspended account blocks |
| skill discovery: one version per package | needs a live `.skills/<pkg>/<version>` tree to observe |
| ZWJ / zero-width prompt preservation | needs a turn |
| symlink-loop fix, viewport-drift fix, Vim grapheme fix, compaction signature fix, `GEMINI_API_KEY` finish-reason and token-sum fixes | behavioural, measured only on a live session |
| image decode caps, `read_board` cursor, proxy 407, account-switch credential scope, enterprise license parsing, `--remote-agent` pagination, `.agent/` manifest paths, WebRTC on Android, voice dictation | same |

### Unchanged

`cascade_plugins.proto`, `prompt.proto`, `trajectory_steps.proto`; `agy --help`
(byte-identical); the flag surface, the slash commands and the twelve model tool
schemas (not re-derived this cycle — nothing in the delta suggests they moved,
and none of the 23 bullets touch them).

---

## The 1.5.21 → 1.5.22 delta

> Recorded 2026-12-03. The `out/extracted-1.5.21/` tree was retired in the
> same change, so the differences are written down here rather than left
> implicit in a directory that no longer exists.

Extracted with `python3 scripts/re/extract_agy.py --bin ~/.local/bin/agy` into
`out/extracted-1.5.22/`. The release notes came from
`python3 scripts/re/fetch_changelog.py --version 1.5.22`, stored as
`internal/cli/testdata/changelog_upstream_1.5.22.md` (27 bullets).

Reference binary: 233,169,680 B, sha256 `3c7890dbe3ecd931…` — the installed
`~/.local/bin/agy` prints `1.5.22`. The vendor's auto-updater manifest
(`manifests/darwin_arm64.json`) reports `1.5.22-5241614164164608` at 100 %
rollout, sha512 `0c48778d…`.

### What could be measured

**A live turn now succeeds.** Unlike 1.5.21 — where the reference account was
suspended and no turn could be run — the 1.5.22 binary answered a probe turn
(`agy -p "Reply with exactly: PGREF_OK" --output-format json` → `status:
SUCCESS`, 1 turn, 10,936 tokens). That reopens live re-evidencing in principle,
but this pass deliberately did **not** re-record the signed-in artifacts: it
re-evidenced what needs no account and left the rest marked SUSPECT-for-live,
so the gate keeps telling the truth about what has and has not been observed.
First-hand surfaces used here: `agy --help` (now eighteen command sections),
`agy usage` (the new subcommand, every flag and output format), `agy changelog`,
and `agy conversations`.

### The headline: `usage` is a new visible subcommand

The one user-facing addition in `agy --help`:

```
  usage           Show account quota usage
```

```sh
$ agy usage --help            # stderr, exit 0
Usage: agy usage [flags]

Show account quota usage

Flags:
  -h               Show help
  --help           Show help
  --json           Shorthand for --output-format json
  --output-format  Output format (text, json, stream-json)

$ agy usage                   # stdout, exit 0, one <group>\t<bucket>\t<pct>%\t<reset> line per bucket
$ agy usage --json            # the same `-p … --output-format json` envelope, command.name = "usage"
$ agy usage --output-format stream-json   # command_result event, then the result envelope
$ agy -p /usage               # identical text to `agy usage`
```

The release notes name the equivalence themselves: "matching `agy -p
\"/usage\"`". The clone therefore made the payload **one** thing, in
`internal/features/auth` (tier 2), which both `internal/cli` (the subcommand)
and `internal/printmode` (the `/usage` slash command) bind to — neither host
may import the other. The subcommand lives in
`internal/cli/subcommand_usage.go`; the payload shape, the static capture and
the text renderer live in `internal/features/auth/usage_payload.go`.

The error paths were captured first-hand and are pinned in
`internal/cli/subcommand_usage_test.go`:

| Invocation | stderr | exit |
|---|---|---|
| `agy usage --output-format bogus` | `Error: unknown --output-format "bogus" (want text, json, or stream-json)` | 2 |
| `agy usage --bogus` | the usage block, then `Error: flags provided but not defined: -bogus` | 2 |
| `agy usage extra` | `Error: unexpected arguments: [extra]` | 2 |
| `agy usage` (not signed in) | `Error: Please sign in to view account usage. Launch the CLI without arguments to sign in.` | 1 |

### `agy --help` gained exactly one row

Every other section is byte-identical to 1.5.21. The golden
`internal/cli/testdata/help_1.4.6.txt` (which pins the *clone's* parser-level
rows, superset included) gained the `usage` row and its `usage --help` block;
the reference's own capture is now `help_reference_1.5.22.txt` (18 sections,
10,154 B, up from 17 / 9,789 B).

### Changed

| Field | 1.5.21 | 1.5.22 |
|---|---|---|
| Binary | 231,602,128 B, `fcfb9a1f…` | **233,169,680 B**, `3c7890db…` |
| pclntab seeds | 192,838 names (`funcs.txt`) | **194,405** names |
| `agy changelog` feed (warm) | 284,970 B / 1,463 lines / 105 sections / 1,254 bullets, `3c26a9a7…` | **290,559 B / 1,492 / 106 / 1,281**, `378d9ec8…` |
| `agy --help` surface | 17 sections, 9,789 B | **18 sections, 10,154 B** — `usage` added |
| `cortex.proto` | 198,016 B, 518 messages / 90 enums | **198,682 B, 520 messages / 91 enums** |
| `remote_agent_proxy.proto` | 110,811 B, 438 messages / 27 enums | **118,513 B, 455 messages / 34 enums** |
| `remote_agent_proxy_pb.proto` | 8,751 B | 8,751 B, unchanged |
| `trajectory_steps.proto` | 4,752 B | 4,752 B, unchanged |
| `trajectory.proto` | not extractable | **still not extractable** — the empty `trajectory_1.5.22.txt` is committed on purpose |
| model catalogue | 10 payload families / 48 aliases | **unchanged** — only the flag layer moved |

### `cortex.proto`: swarm carriers, no new step type

Unlike 1.5.21 (which added `CORTEX_STEP_TYPE_CONFIG = 141`), 1.5.22 added **no
step type** — the 119 `CORTEX_STEP_TYPE_*` values are identical. What it added
is data carried *on* steps and interactions:

| Addition | Detail |
|---|---|
| `WorkflowSpec.backends` (21) | `repeated .exa.project_pb.BackendType` |
| `PermissionRequest.workflow_call` (11) | a new `WorkflowCallContext` message — `tool_name`, `workflow_description`, `call_index` — so a permission prompt can name the workflow that raised it |
| `message WorkflowCallContext` | as above |
| `message DefaultOrgPolicyConfig` | `recommended_plugin_bundles`, `recommended_plugins`, `disable_legacy_shared_config` — org-policy plumbing |
| `McpAppTabKey` enum (and `McpAppEntrypoint.tab_key`) | `RESOURCE_URI` |
| **removed** `DiffBlock.include_original_content` (4) | a field dropped, not added — the diff renderer no longer carries it |

### `remote_agent_proxy.proto`: the swarm overview + topic-routing family

This is the bulk of the delta — 234 added lines across one RPC family, all
additive:

| Group | Messages / enums |
|---|---|
| Swarm carriers | `SwarmContext`, `SwarmCounts`, `SwarmBreadcrumb`, `SwarmVmSummary`, `SwarmPodSummary`, `SwarmChannelSummary`, `SwarmMemberSummary`, `SwarmBoardMessage` |
| Swarm RPCs | `GetSwarmOverview{Request,Response}`, `ListSwarmMembers{Request,Response}`, `ListSwarmMessages{Request,Response}` |
| Topic routing | `AgentRemoteTopicRouteCandidate`, `PreviewAgentRemoteTopicRoute{Request,Response}` |
| New enums | `SwarmState`, `SwarmMemberPhase`, `SwarmMemberRole`, `SwarmChannelFilterMode`, `SwarmMessageKind`, `AgentRemoteTopicRouteMode`, `AgentRemoteTopicRouteDecision` |
| Scalar additions | `StartCascadeRequest.swarm_context` (10), `Agent.proactive_sweeps_enabled` (9), an `AgentRemoteSessionLiveness liveness` field (20) on the session message |

`remote_agent_proxy_pb.proto` is byte-unchanged, so the PB-side descriptors did
not move; only the main proxy surface did.

### The model catalogue did NOT move

`model_profiles`, `models`, `os` and `enterprise` are byte-identical to
1.5.21's — every checkpoint number, every alias. Only the flag layer moved, and
only in three names plus one list:

| Flag | 1.5.21 | 1.5.22 |
|---|---|---|
| `base.enable-command-assessor` | true | **removed** |
| `base.enable-file-viewer-keyboard-navigation` | — | **true** |
| `base.enable-remote-agent-model-fallback` | — | **true** |
| `subclients.CLI.cli-seasonal-theme-periods` | `halloween=2026-10-23..2026-11-01` | `winter=2026-12-05..2027-01-01` |

`TestProfilesDeltaFromThe1521Document` pins the unchanged catalogue and
`TestProfilesFlagDeltaFromThe1521Document` pins the flag movement, so a later
re-copy that silently moved a checkpoint number fails.

### Prompt templates moved (documented, not yet re-synced)

Seven `//go:embed` template files differ between 1.5.21 and 1.5.22, and they
matter to the clone's rendered system prompt:

| File | Change |
|---|---|
| `system_prompts/communication_style.tmpl` | dropped the `- Format your responses in github-style markdown.` bullet; the LINT.ThenChange marker added |
| `system_prompts/skills.tmpl` | the paragraph that introduced "Each skill folder contains … SKILL.md / scripts / examples / resources / references" was **removed** |
| `system_prompts/slash_commands.tmpl` | the three-paragraph preamble collapsed to one line: "Slash commands are user-only chat shortcuts: you cannot run them yourself…" |
| `system_prompts/artifacts.tmpl` | the "# Scratch Scripts and Files" section collapsed to a single `**Scratch files:** …` line |
| `step_strings/run_command.tmpl` | `CORTEX_STEP_STATUS_INTERRUPTED` handled beside `CANCELED`; `hasOutput`/`hasPartialOutput` guards |
| `step_strings/send_command_input.tmpl` | the `!= DONE` restructure and the partial-output branch |
| `step_strings/helpers/default_status_output_string.tmpl` | the matching interrupted-state text |

Two brand-new embed directories also arrived: `embed/mixed_tape_prompts/voice/`
(eight `.tmpl` files) and `embed/scenes/` (six `.png`). They are extracted and
recorded; the clone's `internal/app/prompt/agytemplates` bundle is **now
re-synced** to 1.5.22 (see "Prompt templates and sections" below).

### Prompt templates and sections: re-synced, measured against a live request

The eight changed template files were copied into
`internal/app/prompt/agytemplates/templates/` and every digest in
`agytemplates_test.go` plus `templates/PROVENANCE.md` is the 1.5.22 byte.

A live request captured through the clone's own proxy
(`pigasus agy -p … --output-format json`, `OPENAGY_CAPTURE_DIR=…`) then gave the
real 1.5.22 prompt (57,992 B for that turn) and made the remaining gap plain.
Against the same inputs, **8 of 12 sections are byte-identical** after the
sync (`identity`, `artifacts`, `conversation_transcript`, `guidelines`,
`communication_style`, `slash_commands`, `messaging`, `user_information`),
and the three structural additions are now implemented:

| Section | Where | Source |
|---|---|---|
| `<efficient_code_reading>` | inside `<guidelines>`, after the bullets | the reference ships a per-model `<guidelines>` override in `model_profiles.json` (`MODEL_PLACEHOLDER_M432`, 7,228 B). The clone embeds that template verbatim as `system_prompts/guidelines_mixin.tmpl` and renders it against a `DeclarativeMixinConfig`, so the section is emitted only when the config's tools include `read_file` or `view_file` — and it names whichever is present |
| `<code_quality>` | inside `<guidelines>` | as above |
| `<final_answer_accuracy>` | inside `<guidelines>` | as above |
| `<cli_overrides>` | between `</user_rules>` and `<user_information>` | a fixed section for the terminal product |

With these added, `guidelines` is byte-identical to the live request (4,364 B)
and `cli_overrides` matches exactly (340 B). The bytes are pinned in
`agyprompt/prompt_1522_test.go` (body length + SHA-256), which is the
machine-independent part of the request; the full prompt is not committed
because a real capture carries the machine's own rules and paths.

### The declarative-mixin branches are modelled, not hardcoded

The override template branches on
`CascadeConfig.GetPlannerConfig.GetDeclarativeMixinConfig`; the clone renders
that template verbatim (`guidelines_mixin.tmpl`, embedded from the JSON) and
supplies the data (`agyprompt/declarative_mixin.go`), rather than re-implementing
the conditionals. All four branches are pinned in
`agyprompt/declarative_mixin_test.go`:

| Config | Result |
|---|---|
| nil | falls back to `view_file` + `code_search`; `<efficient_code_reading>` names `view_file` |
| tools have `read_file` | names `read_file` (the measured 1.5.22 case) |
| tools have neither read nor view | `<efficient_code_reading>` suppressed |
| a section named/titled `code_quality` (or `final_answer_accuracy`) | that built-in block suppressed; the others stay |

`DefaultOptions` — which every real prompt path uses (`printmode`,
`rchost`, `engine/stream`, `tui`, `agentserver`) — carries the measured config
`{tools: [read_file]}`, so the shipped prompt is the observed one. Verified end
to end: a live `pigasus agy` turn after the change carries `guidelines` at
4,364 B naming `read_file`, identical to the reference capture and to the
pre-change binary's output.

A new fixture pair, `testdata/capture_1.5.22.{json,txt}`, drives
`TestBuildMatchesCapture` on a sanitized (synthetic single rule) input; the
1.5.14 pair stays for the history.

The remaining section-level differences in a live run are **inputs**, not
structure: `subagents` and `skills` differ only because that run had a
different subagent/skill roster, and `user_rules` because it carried the
machine's real rules.

### Reproducibility

```sh
python3 scripts/re/verify_reproducibility.py --target agy
```

reports the 1.5.22 tree reproduces byte for byte from
`~/.local/bin/agy`.

---

## The 1.5.22 → 1.5.23 delta

> Recorded 2026-12-03. `out/extracted-1.5.22/` stays on disk as the previous
> baseline.

### Which binary, and the bug that made this question hard

The vendor manifest (`manifests/darwin_arm64.json`) moved to
`1.5.23-4790387785728000`, sha512 `cb909cb8…`. The binary was taken from that
URL, not from the machine:

```sh
python3 scripts/re/fetch_binaries.py --target agy --version 1.5.23
# .cache/upstream/agy/1.5.23/darwin_arm64/agy
#   234,095,040 B, sha256 11b89f933b5657a42eb487f3ba20ede6520441989d89776a4a30a41ceb4b7744
python3 scripts/re/extract_agy.py --bin .cache/upstream/agy/1.5.23/darwin_arm64/agy
```

`--version` on `~/.local/bin/agy` still printed **1.5.22**: the vendor's install
point had not updated itself. The only 1.5.23 binary on the machine was
`~/.openagy/bin/agy-1.5.17` — a file whose *name* says 1.5.17 and whose bytes
say 1.5.23, because the auto-updater rewrites a pinned file in place.

That naming lie surfaced two real bugs, both the same mistake in two places:

| Tool | Symptom |
|---|---|
| `scripts/re/extract_agy.py` | ranked candidates by **filename**, so a reproducibility run extracted the 1.5.22 install and diffed it against a 1.5.23 golden — 22 "mismatches" that were pure bookkeeping |
| `scripts/re/drift_analyzer.py` | same ranking, so a 1.5.22-baseline run resolved the candidate as `…/agy-1.5.17`, was told `--version` 1.5.23, and labelled the candidate "1.5.23" while comparing 1.5.22 symbols |
| `internal/infra/referencedrift.FindBinary` | returned the first path that *existed*, i.e. `~/.local/bin/agy` = 1.5.22, so the gate believed 1.5.23 evidence came "from a newer binary than we can run" |

All three now ask each candidate for its real `--version` and keep the highest.
With that fixed the run reports **1015 identical files, 0 mismatches**, and
`drift_check.sh` reports **CLEAN** against 1.5.23 itself.

This is the second time the same class of bug bit: 1.5.21 fixed the *unresolved
symlink* half of it in `extract_agy.py` and left the *filename-is-not-version*
half in place. The lesson recorded here is the general one — **a version must be
read from the binary, never from a path**.

### What moved

| Surface | 1.5.22 | 1.5.23 |
|---|---|---|
| Binary | 233,169,680 B, `3c7890db…` | **234,095,040 B**, `11b89f93…` |
| pclntab seeds | 194,405 names | **200,612** names |
| `agy changelog` feed (warm) | 290,559 B / 1,492 lines / 106 sections / 1,281 bullets | **295,178 B / 1,513 lines / 107 sections / 1,300 bullets**, `8728dd6b…` |
| `agy --help` surface | 18 sections, 10,154 B | **byte-identical** — recaptured, diffed, unchanged |
| `cortex.proto` | 198,682 B, 520 messages / 91 enums | **198,723 B**, same counts — one added boolean |
| `remote_agent_proxy.proto` | 118,513 B, 455 messages / 34 enums | **125,373 B, 477 / 36** |
| `remote_agent_proxy_pb.proto` | 8,751 B | 8,751 B, unchanged |
| `trajectory_steps.proto` | 4,752 B | 4,752 B, unchanged |
| `trajectory.proto` | not extractable | **still not extractable** |
| model catalogue | 10 payload families / 48 aliases | **13 / 50** — M736 and M737 arrived |
| embed tree | 465 files | 465 files, **2 changed bytes** |
| web assets | 540 files | 540 files, **2 changed bytes** (`main.js`, `compiled_tailwind.css`) |

The 1.5.22 changelog row in the table above is the *pre-bump* figure: the
fixture before this change was 290,559 B / 1,492 lines / 106 sections /
1,281 bullets. The feed grew by 1.5.23's own 19 bullets.

### The model catalogue moved — the first time since 1.5.21

This is the substantive change, and the only one that alters clone behaviour:

| Addition | Detail |
|---|---|
| `MODEL_PLACEHOLDER_M736` | 512,000-token `SAME_MODEL` payload, `max_output_tokens` 32,768, synchronous, `use_last_planner_model`, plus the session-summary override |
| `MODEL_PLACEHOLDER_M737` | the same payload; its only distinguishing entry is that it carries **no** `task-details-suffix` |
| aliases | both are **identity** aliases (M736 → M736, M737 → M737) |

Nothing was retired and no existing alias re-folded onto the new families, so
every window the clone already derived is unchanged. That is why
`TestProfilesDeltaFromThe1522Document` asserts both the growth *and* the two
concrete numbers (`gemini-3.8-flash-high`'s 223,232 hard limit, M420's 250,000
window): a re-fold would move them.

The flag layer moved as well — three `hats-survey-*` settings arrived,
`agy-plugin-shelves` re-published its catalogue, and `subclients.CLI` gained
`enable-remote-conversation-terminal`.

### `cortex.proto`: one boolean, no new step type

`SidecarSandboxConfig.allow_unrestricted_rpcs` (8). The 119
`CORTEX_STEP_TYPE_*` values are untouched, and so is every message the clone
reads.

### `remote_agent_proxy.proto`: jj, search, avatars, outbound deliveries

455 → 477 messages and 34 → 36 enums, all additive:

| Group | Messages / enums |
|---|---|
| Jujutsu (jj) actions | `JjAction` (+ eight nested actions), `Jj*Response` fields on `RunVersionControlActionResponse`, `jj_commit_id` |
| Conversation search | `SearchConversations{Request,Response}` |
| Agent avatars | `RegenerateAgentAvatar{Request,Response}`, `Agent.avatar_uri` |
| Gchat deliveries | `GchatOutboundTarget`, `OutboundDeliveryTarget`, `AgentOutboundDelivery`, `ClaimAgentOutboundDeliveries{Request,Response}` |
| Unread state | `AgentRemoteSessionUnreadState`, `GetAgentRemoteSessionUnreadStates{Request,Response}` |
| Swarm | `SwarmModelSummary`, `SwarmWakeMode`, working/waiting member counts, `head_seq`, `models_truncated` |
| Topic routing | `AgentRemoteTopicRouteProgress`, `StreamPreviewAgentRemoteTopicRouteResponse`, the progress-stage enum |
| Workspace watch | `RefreshWorkspaceWatch{Request,Response}` |
| Misc | `UpdateAgentPlugins{Request,Response}`, `GetVersionControlCommitDetails{Request,Response}`, `merge_target_session_id`, `mention_states` |

### The embedded skill bundle drifted by one file

`assets/external/skills/agy-customizations/docs/rules.md` now says a standalone
`AGENTS.md` / `GEMINI.md` **may** carry optional YAML frontmatter, of which only
a leading `description` or `summary` is extracted without modifying the file.
The other twenty-six files were byte-identical. Re-synced;
`TestEmbeddedBundleMatchesTheExtraction` is what caught it.

The other changed embed file is
`composite_prompts/voice/tools/call_thinker_agent.tmpl`, which **lost** its
`{{define "param.query"}}` line. The clone does not render the voice bundle, so
it is recorded rather than ported.

### Reproducibility

```sh
python3 scripts/re/verify_reproducibility.py --target agy
# Result: 1015 identical files, 0 mismatches.
bash scripts/re/drift_check.sh --no-update-docs
# Baseline: agy 1.5.23 (extracted-1.5.23) | Candidate: 1.5.23
# Pclntab Symbols: 195,417 vs 195,417 (+0, -0) | Total Alerts: 0
```

### The model tool surface moved, and the gate had been self-certifying

The 1.5.22 section above lists "the twelve model tool schemas" as unchanged.
That was true then; it is not true now, and the way it was missed is worth
recording.

【一手】 A live 1.5.23 request body (`pigasus agy -p … OPENAGY_CAPTURE_DIR=…`)
carries **fifteen** `functionDeclarations`, not twelve:

```
read_file, run_command, manage_task, update_steps, send_message, schedule,
invoke_subagent, define_subagent, manage_subagents, write_file, edit_file,
search_web, run_workflow, swarm, ask_question
```

`update_steps`, `run_workflow` and `swarm` are new *declarations* — all three
were already implemented in the clone and simply never sent, which is why
nothing failed. Five of the twelve common tools also carry new descriptions;
`run_command`'s is now the text the 1.4.7 fixture had recorded as its
*alternate* variant, and the other four are third texts that appear in neither
old fixture.

`devutils/wirealign` reported `tools: 12 — MATCH` throughout, and the reason is
the important part: it built its "reference" wire from
`surface.ModelDeclarationsFor`, i.e. from the clone's own table. It compared the
clone to the clone, so a wrong list passed by construction. The fixture was a
1.5.14 capture and nothing compared it to the binary.

Both are fixed:

- `model_tools_1.5.23.json` is the live capture, committed verbatim, and it is
  what `ModelDeclarations()` now returns;
- `TestShippedDeclarationsMatchThe1523Capture` (wirealign) compares the
  generated wire to that capture byte for byte. Negative control: restoring the
  twelve-entry list makes it fail with "the clone declares 12 tools, the 1.5.23
  capture has 15".

`edit_file`'s new `Edits` form was implemented before it was advertised — see
[`tools.md`](tools.md#what-1523-changed-five-descriptions-and-a-new-edit_file-form)
— because a declaration the clone cannot honour is worse than a missing one.

### Not done, and why

**No live parity.** This pass re-evidenced only what needs no account
(`--help`, `usage --help`, `changelog`, the protos, the profiles, the embed
tree). Every artifact in `reference.lock.json` that still carries
`captured_at` below 1.5.23 needs a signed-in session, and the gate keeps
reporting them as SUSPECT rather than implying verification.

**The prompt template bundle was not re-synced.** No template under
`embed/` changed at 1.5.23 except the voice one above, so the 1.5.22 sync
stands.

---

## The Antigravity IDE 2.34.0 → 2.36.0 delta (language_server)

> Recorded 2026-11-29. The IDE ships on its own cadence, so this is a separate
> delta from the `agy` CLI's. The `out/ide-language-server-2.34.0/` tree is
> retired in the same change.

Extracted with `python3 scripts/re/extract_ls.py`, which reads the installed
`/Applications/Antigravity.app`:

| Field | 2.34.0 | 2.36.0 |
|---|---|---|
| `language_server` binary | 196,898,624 B, `bf66ad9f…` | **196,625,792 B**, `013cc125…` |
| pclntab seeds | 189,435 names | **193,369** (+3,934) |
| `FileDescriptorSet` | 810,736 B | **834,752 B**, `0babd3b3…` |
| `//go:embed` file tree | 95 files | **97** |
| `ide-js` (unpacked from `app.asar`) | 179 files | **180** |
| Build CL | — | `1031268331` |

### The service surface SHRANK, by a lot

`LanguageServerService` went **378 → 370** RPCs. That net −8 hides a large
reshuffle, measured by diffing the two descriptor sets:

    added   43, almost all agent / remote-agent surface:
            CreateRemoteAgent, ListRemoteAgents, ListRemoteAgentIdentities,
            WatchAgentRemoteSession, CreateAgentRemoteSession,
            ListAgentRemoteSessions, ListAgentSidecars,
            ManageConversationSidecar, ListAvailableModels, GetFeedPost,
            ClaimBankedQuotaReset, and the rest of the Agent* family

    removed 51, of which only 7 MOVED to ApiServerService
            (GetMcpServerTemplates, GetTeamOrganizationalControls,
            GetTranscription, RecordChatPanelSession, RecordEvent,
            RecordSearchDocOpen, RecordSearchResultsView)

The other **44 are gone from the descriptor closure entirely**: the
onboarding (`SkipOnboarding`, `ResetOnboarding`, `AcceptTermsOfService`),
experiment (`SetBaseExperiments`, `UpdateDevExperiments`, `GetUnleashData`,
`ShouldEnableUnleash`), recording (`StartScreenRecording`,
`SaveScreenRecording`, `RecordLints`), replay (`LoadReplayConversation`,
`ReplayGroundTruthTrajectory`) and browser-whitelist
(`AddToBrowserWhitelist`, `GetBrowserWhitelistFilePath`) families, plus
`GetUserMemories`, `GetUserTrajectory`, `WellSupportedLanguages`,
`ImportFromCursor`, `LoginWithBrowser`, `MigrateApiKey`,
`SearchMarketplaceCustomizations` and `GetSkillMarketplaceLink`.

Server-streaming went **23 → 22**, and the membership changed more than the
count: the three `Stream*ReactiveUpdates` methods are gone and
`SubscribeToRemoteControlLocations` + `WatchAgentRemoteSession` are new. That
is why `internal/infra/refbackend/connect.go`'s hand-written
`streamingMethods` table needed a real edit, not a number bump — its
descriptor-vs-table guard caught the drift.

### What the clone does about the removals

Nothing, deliberately, and the tests say so rather than hiding it:

- `SearchMarketplaceCustomizations` and `GetSkillMarketplaceLink` are still
  answered by the dispatcher. A 2.36.0 client never calls them; an older one
  might. Deleting the handlers would be a product decision, so
  `plugins_ls_test.go` records them as a declared superset
  (`goneFromReferenceSchema`) instead of failing on a method the descriptor
  no longer carries.
- `SubscribeToRemoteControlLocations` and `WatchAgentRemoteSession` are NOT
  implemented. `ls_streams_parity_test.go` asserts `handled=false` for them,
  which is this clone's honest current state, not a green light.
- No removed RPC is called anywhere in the tree (checked by name).

### Reproducibility

**Only the newest extraction is kept.** `out/extracted-<version>/` is a
per-release evidence tree (changelog, embedded assets, seeds, web assets), and it
is large: roughly 70-80 MB and about 1,000 tracked files per release. Keeping
several made the repository carry the same embedded bundle three times over with
no extra evidence — a superseded tree answers no question the newest one does not,
and the per-release facts that mattered (fingerprints, changelog deltas, model
profiles) live in fixtures and deliverables, not in the tree. When a new baseline
lands, prune the old one:

```sh
git rm -r out/extracted-<old-version>       # after the new tree is committed
```

Live tooling resolves the tree instead of hard-coding a version
(`scripts/re/parity_fuzz.py` and `scripts/re/verify_reproducibility.py` both call
`newest_extraction()`; `embed_parity_test.go` globs the newest
`out/extracted-*/embed`). Paths inside historical cycle deliverables and
PROVENANCE entries name where a sync *came from*; they are records, and the
directory they name may since have been pruned.

`python3 scripts/re/verify_reproducibility.py --target ls` 现在读取活动链接
`out/ide-language-server`，当前指向 App/Hub **2.38.0**。2.36.0 提取树与
2.34.0 残留目录已经淘汰；历史报告中的来源版本不改写。运行时采用
`protos/frontend.protoset`（53 文件、378 RPC、23 服务端流式 RPC），原始
Go 二进制另提取 `protos/language_server.protoset`（640 文件），两者不能
直接互换：原始描述符含内部 `proto2.*` option 类型名。重建脚本归属
`scripts/re/`，不依赖已淘汰产物。CLI 和 SDK 的独立版本基线保持不变。

2.38.0 相对 2.36.0 的 LanguageServerService：新增 13、移除 5、保留方法
签名未改变。新增 `StreamModelResponse` 只登记为契约，当前流式测试明确
标记其未实现；描述符更新不是所有上游功能已经对齐的证明。完整 RPC 清单
位于 `internal/remotecontrol/testdata/language_server_rpcs_2.38.0.txt`。

<!-- BEGIN AUTOMATED DRIFT REPORT -->
## Automated Reference Drift Inspection & Parity Audit

> **Inspection Timestamp**: `2026-11-22T17:51:48Z`  
> **Baseline Version**: `agy 1.5.14` | **Candidate**: `1.5.14`  
> **Overall Parity Status**: `CLEAN`

### 1. Parity Audit Summary

| Surface / Subsystem | Baseline (1.5.14) | Candidate (1.5.14) | Status | Unaligned Diff |
|---|---|---|---|---|
| **Pclntab Symbols** | 183,446 | 183,446 | CLEAN | +0 / -0 |
| **CLI Flags** | 28 | 28 | CLEAN | +0 / unmapped: 0 |
| **Slash Commands** | 47 | 47 | CLEAN | +0 / missing: 0 |
| **Tool Schemas** | 13 tools | 13 tools | CLEAN | +0 / modified: 0 |

### 2. Surface Breakdown

#### Architectural Symbols by Subsystem
| Subsystem | Baseline Count | Candidate Count | Delta |
|---|---|---|---|
| `cascade_plugins` | 93 | 93 | 0 |
| `cortex_agent` | 67,390 | 67,390 | 0 |
| `language_server` | 412 | 412 | 0 |
| `other` | 99,709 | 99,709 | 0 |
| `prompt_engine` | 574 | 574 | 0 |
| `remote_agent_proxy` | 6,328 | 6,328 | 0 |
| `subagent_swarm` | 111 | 111 | 0 |
| `tools_pb` | 8,829 | 8,829 | 0 |

### 3. Actionable Drift Alerts & Remediation

All upstream reference contracts align with Pigasus implementation. Zero unaligned drift detected.

<!-- END AUTOMATED DRIFT REPORT -->
