# Cycle 389 Deliverable: Alignment with Antigravity CLI 1.5.24

**Cycle:** `cycle-389-agy-1.5.24-alignment`
**Date:** 2026-12-05
**Subject:** Reference asset update, changelog verification, plus selected behaviour parity from the 1.5.24 release notes.

> [!IMPORTANT]
> This cycle updates the evidence version pin but does **not** claim complete implementation of all 36 release-note bullets. Separate manual audit is still required for voice/remote-agent behaviour, Rex graphics/truecolor, customization budgeting, conversation-store performance, SSH capability batching, remote control repository listing, and browser-only Remote Control fixes. No broad behavioural claim is made for these.

## Evidence

- Installed binary `~/.local/bin/agy` reports 1.5.24; `identity.txt` records 235,497,168 B, SHA-256 `2a55687111c4328a8bcc21357c89f830f4af594a7e69925024f2b0fe7538c0f9`.
- `scripts/re/fetch_binaries.py` distribution fetch failed with curl exit 56. Therefore the baseline derives from the installed binary, **not** a checksum-verified archive.
- Official Markdown `CHANGELOG.md#1524` was fetched and its section matched `internal/cli/testdata/changelog_upstream_1.5.24.md` byte-for-byte: 36 bullets / 6,525 bytes / SHA-256 `0ac20cbe6e1584cae759b82d383b709e0727613791587157351d4f16d834c482`.
- A throwaway HOME with a warm official changelog cache produced `agy changelog`: 301,737 bytes, SHA-256 `669dd125cd3405d7bc4b7d88fdc13a8328260a935c3aa3c81e323a2975bd3946`, byte-identical to `changelog_reference.txt`.
- Running with the normal HOME produced the older 295,178-byte 1.5.23 output. This is the previously observed warm/cold cache distinction, not grounds to rewrite the warm capture.
- `agy --help` capture is 10,154 bytes / 18 sections and byte-identical to the prior 1.5.23 capture (same SHA-256 `16f49f5f…`).
- Model profile JSON baseline advanced to the extracted 1.5.24 document; tests pin aliases/families/flags.

## Changelog bullets with direct coverage in this cycle

| Release-note item | Evidence / implementation | State |
|---|---|---|
| `/theme` picker, immediate switch, tab completion | Direct config Color Scheme submenu entry, rendered live preview, scheme argument + persistence, filtered multiword completion; unit tests and live `.align` scenario | Implemented; `50_theme_picker_1524.align` passed in the live run below |
| Non-strict permissions on `.env`, `.git`, `.vscode`, `~/.gemini`; explicit `Ask`, `force_ask` | Protected write subtree / home-config guards, read-side deny, and regression tests | Focused permissions suite passed |
| Print mode `/theme` refusal | Refusal by command name with regression test | Focused printmode suite passed |
| Model profile catalogue changes | Raw 1.5.24 fixture and profile/alias updates | Focused modelctx suite passed |

All other changelog items are **not yet fully reviewed/implemented**. Extracted 1.5.24 source assets were retained under `out/extracted-1.5.24/` for follow-up; that directory was pruned when the baseline moved to 1.5.25, so the durable evidence for this cycle is the 1.5.24 text recorded in the deliverables and fixtures, not the extraction tree.

## tuialign / wirealign recheck

- Rebuilt `bin/pigasus` from current tree; `--version` printed `1.5.24`.
- Ran `AGY_REAL_BIN="$HOME/.local/bin/agy" PIGASUS_BIN="$PWD/bin/pigasus" go test -count=1 ./devutils/tuialign/... -run TestScenariosPass -v`: passed. The new `50_theme_picker_1524.align` scenario passed. `42_swarm_command_and_board.align` was skipped for its documented reference-side registration drift.
- `go test -count=1 ./internal/tui` passed after updating the slash catalog test expectation for the new `/theme` command (119 commands).
- Focused tests passed for `internal/core/policy/permissions`, `internal/features/models/modelctx`, `internal/printmode`, `internal/ui/slashcommands`, `internal/ui/views/configpanel`, `internal/ui/views/slashpicker`, `devutils/wirealign`, and `palette`.
- `go test -count=1 ./internal/cli ./internal/infra/referencedrift ./internal/core/architecture/...` passed.
- `AGY_REAL_BIN="$HOME/.local/bin/agy" go test -count=1 ./devutils/wirealign/... -v` passed, including six binary prompt literal/span checks. This does not validate the live request wire: tool declarations remain pinned to a 1.5.23 live capture, and no 1.5.24 authenticated request capture was made.
- The local changelog fixture and mechanical transform tests passed as part of `internal/cli`; the upstream Markdown was not re-fetched during this verification pass. The release-wide bullet audit remains incomplete.

## Version-lock caveat

`version.Reference` and `reference.lock.json` were moved to 1.5.24. The changelog lock artifact was resealed against the measured warm capture and the help fixture entry was advanced after an equal-hash comparison. Older artifacts retain their `captured_at` labels. Do not interpret the overall version pin as a blanket re-capture of live evidence.

## Verification still needed

1. Revisit lock artifact inventory: either add explicit `1.5.24` captures (notably model-tools) or retain a clear note that these remain on 1.5.23.
2. Finish the changelog bullet-by-bullet audit before claiming release-wide parity.
3. Obtain a safe, authorized 1.5.24 live request-wire capture if that evidence is needed; current tests establish binary literal and local template/schema checks only.
