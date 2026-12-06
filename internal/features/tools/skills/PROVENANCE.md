# Provenance — the reference's builtin skill bundle

These files are the Antigravity CLI's own, recovered verbatim from the binary.

## Source

| | |
|---|---|
| Binary | `~/.local/bin/agy` — the Antigravity CLI, agy **1.5.23** |
| Size | 234,095,040 B |
| SHA-256 | `11b89f933b5657a42eb487f3ba20ede6520441989d89776a4a30a41ceb4b7744` |
| Container | `assets/external/skills/` and `assets/shared/skills/` inside the binary's `//go:embed` file system |

Re-synced at 1.5.23 (2026-12-03) from `out/extracted-1.5.23/embed/assets/`.
One file had drifted — `agy-customizations/docs/rules.md`, which now documents
that a standalone `AGENTS.md` / `GEMINI.md` may carry optional YAML frontmatter
and that only a leading `description` or `summary` is extracted (the file's own
content is untouched). The other twenty-six were byte-identical.

The 1.5.23 and 1.5.22 extraction directories this section cites were pruned when
the evidence baseline moved to 1.5.25; only `out/extracted-1.5.25/` is kept on
disk. The paths below are the historical record of where each sync came from.
The current bundle is the one under that directory, and
`internal/features/tools/skills/embed_parity_test.go` checks it against the
newest extraction automatically.

Re-synced at 1.5.22 (2026-12-03) from `out/extracted-1.5.22/embed/assets/`.
Five files had drifted since 1.5.18 — every one a real upstream edit, and all
five behaviourally load-bearing (the `automation` and `mcp-app-development`
files teach the model what the reference accepts, and the two `swarm_*` files
teach it how to read the board):

| File | Drift | Now |
|---|---|---|
| `external/skills/agy-customizations/docs/hooks.md` | the `PostToolUse` contract said its stdout must be `{}`; 1.5.22 documents `{"overwriteResult": "…"}`, which hooks use to replace a tool's result (the 1.5.21 release note; the prose lagged a release) | 1.5.22 bytes |
| `shared/skills/automation/SKILL.md` | a scheduled sidecar can now `--reuse-conversation` to land every run in one conversation instead of a fresh one | 1.5.22 bytes |
| `external/skills/mcp-app-development/SKILL.md` | the app-tool in-flight cap moved from 4 to 24 | 1.5.22 bytes |
| `shared/skills/swarm_monitor/SKILL.md` | `read_board{status:true}` now returns a live-member table (killed members omitted and counted) with `parked on` / `read` / `last post` columns | 1.5.22 bytes |
| `shared/skills/swarm_narrator/SKILL.md` | board paging is driven by the returned `head` rather than "exactly 200 came back", because a page can come back short to fit the output limit | 1.5.22 bytes |

The other twenty-two files were byte-identical, which is again why the drift
went unnoticed: a spot check of the tree looks perfect. The
`TestEmbeddedBundleMatchesTheExtraction` gate in `embed_parity_test.go`
compares every file in both directions, so the next drift fails a test instead
of surviving a release — that is exactly how these five were found, by bumping
the evidence tree to 1.5.22 and letting the gate fail.

Earlier re-syncs, for the record:

- **1.5.18** (2026-11-26) from `out/extracted-1.5.18/embed/assets/`. Two files
  had drifted against *every* release since the bundle was first committed:
  `automation/SKILL.md` (sidecar recipe) and `run-workflow/SKILL.md` (a
  top-level trailing `return` is the workflow's result). sha256 `6e44bfaa…`
  and `4a524107…` respectively.
- **1.5.11** (2026-11-19) from `out/extracted-1.5.11/embed/assets/`. Six skills
  were new since 1.4.12 (`mcp-app-development`, `migrate-agent-settings`,
  `native_swarm`, `swarm_monitor`, `swarm_narrator`, `swarm_pane`) and four
  files had drifted (`agy-customizations/docs/hooks.md`,
  `antigravity_guide/references/app.md`, `generative_ui/SKILL.md`,
  `plugin/SKILL.md`). The two files above were *not* part of that re-sync's
  drift list, and that is the gap this cycle closes.
- **1.4.12** (2026-11-01) re-synced `plugin/SKILL.md` and
  `agy-customizations/docs/plugins.md`, the latter replacing text that had been
  hand-added ahead of the binary (commit `8f6b7d36`).

## How they were recovered

```bash
go build -o /tmp/embedextract ./devutils/embedextract
/tmp/embedextract -bin ~/.local/bin/agy -embed-out /tmp/agy-embed
cp -R /tmp/agy-embed/assets/external/skills/* internal/features/tools/skills/skills/
cp -R /tmp/agy-embed/assets/shared/skills/*  internal/features/tools/skills/skills/
go test ./internal/features/tools/skills/ -run TestEmbeddedBundleMatchesTheExtraction
```

The bundle is flattened on the way in: the reference's asset paths split the
skills into `external/` and `shared/`, but the tree it unpacks on disk
(`<AppDataDir>/builtin/skills/`) is flat, one directory per skill.

## The reference's own install, observed on this machine

`~/.gemini/antigravity-cli/builtin/` holds the bundle the reference unpacked,
and at 1.5.18 it has sixteen skill directories (fifteen at 1.5.11 —
`conversations` arrived later):

```
agy-customizations     migrate-agent-settings  swarm_monitor
antigravity_guide      migrate-workflows       swarm_narrator
automation             native_swarm            swarm_pane
generative_ui          permissioned-github     ui-plugin-navigation
mcp-app-development    plugin
run-workflow
```

next to a `keep.txt` (also an embedded asset) and a `.checksum` file holding
`builtin:e274d1adccd5eb649b4e3c3ab1f44aed51403c45f446cbffeff84efa0ba0567e` at
1.5.18 (`builtin:f900c2beded56d722d3385cf8ed71bb443695def8d0a1b0652c2ab8dc354ecaa`
at 1.5.11) —
the reference re-unpacks the bundle whenever that checksum changes, which is
how a version bump replaces the tree on disk.

The installed tree is a second, independent witness to this bundle: at 1.5.18
every file under `~/.gemini/antigravity-cli/builtin/skills/` is byte-identical
to the copy here, which is stronger evidence than the extraction alone — the
extraction could in principle be misread, but the reference's own unpacking
cannot.

## Which skills the prompt lists

The reference advertises two of the sixteen in the CLI's `<skills>` section. The
others sit behind server-side feature flags the CLI does not turn on, so
`agyprompt.BuiltinSkillDirs` is the allowlist of those two.
