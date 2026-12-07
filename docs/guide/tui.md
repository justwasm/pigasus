# TUI surfaces

> The transcript display, the model picker, argument completion and bash mode.

## Embedded workbench viewport

`NewEmbeddedModel` uses a bounded alternate-screen viewport inside its host's
frame. The terminal workbench owns the actual terminal and mouse reporting;
the child still owns transcript scrolling, selection and page navigation.
Standalone `altScreenMode` preferences (including live changes to `never`)
cannot switch a hosted child to native scrollback: the host's fixed-height
frame has no native scrollback for that child. Standalone sessions continue
to follow their rendering preferences.

Hosted asynchronous sends and command results carry a `terminalapp.HostedMsg`
with their owning tab ID. Focus changes do not redirect streaming, completion,
spinner or delayed paste results; closed-tab messages are discarded. Nested
command batches and sequences preserve that ownership while terminal control
commands still reach the outer Bubble Tea program. Embedded turn bridges use
the injected sender for live reply, thinking, tool and notice events, without
requiring a child `tea.Program`. Bracketed paste is forwarded to the active
child's normal paste handler (shell tabs retain their PTY paste encoding).
Layout results from startup, tab creation, focus changes, close-to-neighbour and
resize take the same owner-scoped command path, including nested batches and
sequences; child initialization still runs once.

Interactive questions use the injected sender rather than requiring a child
`tea.Program`. Cancellation carries the original response channel, so a delayed
cancel cannot dismiss a successor question. Thinker bridges use the same sender
for questions and live progress events.

Each root also owns its task registry and task controller. The inline task tray,
`/tasks` list and task count read only that registry. Shell commands and schedules
capture the registry at creation, so completion and cancellation update the owning
session even after focus changes or tool catalogue replacement. Completion,
cancellation, timeout and schedule notifications also use that captured registry's
inbox sink, not the last process-wide notifier installed by another tab. Closing a
tab detaches its sink without returning late results to a global listener; timer
cancellation conditions only observe notifications from their owning registry.
Restored schedules and expired-schedule catch-up use the resuming root's registry.
Task management tools list, inspect, stop and send input only to tasks captured by
that root's registry. Closing a tab detaches
its subscriptions without killing its independent background tasks.

Each root owns its permission prompt state. Local tool approval, ACP bridge
approval, remote-agent approval and Thinker approval all use that same root's
manager; the exported default manager remains only for standalone compatibility
helpers. Active and queued cancellation deny only their own requests.

Closing an embedded session cancels its turn, denies its queued approvals and
permanently refuses late approval requests, dismisses its question, detaches
task/subagent notifications and drops future
host sends. The factory removes the closed model binding. `CloseAll` releases
both hosted and shell tabs idempotently. Engine and detached mesh transport
closure runs off the UI loop, so a slow engine close does not freeze another
tab; this does not promise a deadline for an engine that ignores cancellation.
Independent background tasks are not killed merely because their tab closes.

Reply data is appended to the session for every chunk, but full Markdown work
is coalesced: the first delta paints immediately, later bursts use a single
pending timer with a 50 ms minimum interval and a cooldown based on the previous
render cost. Animation ticks do not force the pending paint; row-changing events
flush it before changing transcript indexes. Generation-tagged timers cannot
repaint a reply after its pending paint has been superseded. This is not a fixed
frame-rate guarantee, nor a measured CPU reduction for an already-running binary.

## The run state model

`RootModel` is a thin host over three state buckets (`internal/tui/substates.go`)
and three component models. The buckets (`session`, `engine`, `viewport`) group
data the host still coordinates; the component models own their own state:

- **`PromptModel`** (`prompt_model.go`) owns the textarea, undo/Vim state,
  prompt history, completion popups, pasted blocks, pending media and the
  input-area mouse selection (the viewport's `InputSelection`, split out of
  `TextSelection`). The root only writes the clipboard and submits the turn.
- **`OverlayModel`** (`overlay_model.go`) owns the modal panel, resume
  picker, side-question cards, announcements, eligibility notice and login,
  plus the Escape dismissal chain. Its host seam is two methods
  (`overlay_host.go`): the terminal height and the panel key handler.
- **`StatusLineModel`** (`status_line_model.go`) owns the `statusLine` and
  `title` settings blocks, the external script's cached state and the window
  title store. The root still assembles the payload (it needs the session's
  model, cwd and token counts) and paints the row.
- **`ConversationModel`** (`conversation_model.go`) owns the rendered
  transcript rows, the block indexes a repaint uses to find a turn's tool
  group or an assistant reply, and the live turn's streaming state (reply
  buffers, step runs, thinking, batch and spinner). The domain session keeps
  the messages; this model owns their presentation and the turn's
  presentation lifecycle. Turn cancellation is not here: `session.TurnRuntime`
  (Tier 4) owns the cancel function and running flag, and `EngineBridge`
  delegates `CancelTurn`/`IsRunning` to it. The local stream path begins the
  runtime on the Update goroutine and runs the turn through the bridge, so
  the conversation no longer carries a fallback cancel function.
  (`BeginThinking`/`AppendThought`/`ClearThinking`, `BeginReply`/
  `AppendReplyChunk`, `BeginToolRun`/`BeginToolResult`, `EndStream`). The
  turn's message handlers live in `conversation_stream.go` and drive those
  transitions; the root still performs the I/O they imply (session appends,
  persistence, transcript-document edits).
- **`DiffModel`** (`diff_model.go`) owns the `/diff` panel and the remote
  turn-diff cache. The panel itself stays in `internal/ui/views/diffpanel`
  (its tabs, folds and cursor are the panel's); the model is the root's
  owner for it, so it is no longer a loose field on the slash-panel bucket.
- **`AuthModel`** (`auth_model.go`) owns the in-session login dialog, which
  used to sit in the overlay bucket. The dialog's own state machine stays in
  `internal/ui/views/loginui`; the root runs the Esc chain as
  auth → composer popups → overlays, and the modal predicates OR the auth
  dialog with the overlay stack.
- **`RewindModel`** (`rewind_model.go`) owns the `/rewind` panel, which was
  the last panel still stashed in the slash-panel bucket. The panel's cursor,
  preview and staged choice stay in `internal/ui/views/rewindpanel`; the
  model builds it lazily and replaces it on each `/rewind`.
- **`ActiveItemsModel`** (`active_items_model.go`) owns the inline block that
  lists running and pending tasks/subagents under the prompt. The block stays
  in `internal/ui/views/activeitemspanel` (cursor, window, rows, keys); the
  model is the root's owner for it, so it left the viewport bucket.
- **`HelpModel`** (`help_model.go`) owns the /help overlay, which had been a
  pointer on the viewport bucket. The panel's tabs, cursor, window and keys
  stay in `internal/ui/views/helppanel`.
- **`AudioModel`** (`audio_model.go`) owns the dictation surface and the
  host's connect seam. The phase machine, recorder and cancel flag stay in
  `internal/ui/views/voice`; the model is the root's owner for the surface.
- **`AskQuestionModel`** (`ask_question_model.go`) owns the turn-level
  `ask_question` form, the pending subagent questions and their picker.
  The interactive form itself is `internal/ui/views/askquestion`: while a
  turn's question is active it replaces the composer (`renderBodyPrompt`),
  owns every key before the keybinding dispatch, and answers with number
  shortcuts, ↑/↓ (j/k), ←/→ (h/l), Space/x for multi-select checkboxes,
  and a write-in row with an embedded textarea. Enter submits or advances,
  Esc skips the current question. The tool reaches it through
  `turnInteractionHost`: the host is installed on the turn's context and on
  the registered tool, so the local turn prefers the form over the picker.
  Pastes are routed to the write-in textarea only; the hidden composer never
  receives them. The real terminal cursor is suppressed while the form is
  up (the textarea draws its own), and `Cancel` keeps the answers already
  given while marking the rest skipped. Results are numbered the way the
  reference renders them (`A1: alpha`, `A2: User Skipped`).
  The subagent picker half still owns the app-tier manager and the
  `internal/ui/views/subagentquestionpanel` panel: `OnAsk` fires as soon as
  a question is enqueued, `requestAskQuestion` sends
  `askQuestionPendingMsg` to the running program, and `OpenParent` brings
  the picker up without Ctrl+K.
- **`TasksModel`** (`tasks_model.go`) owns the background-task registry, its
  change controller, the subagent manager /tasks kills through, and the
  subscription state, including the inbox of task notifications delivered
  between turns. The /tasks panel stays in `internal/ui/views/taskspanel`;
  the model owns the data behind it.
- **`AgentsModel`** (`agents_model.go`) owns the conversation-scoped
  subagent definition store, the live-child registry and the @-mention
  router, which had been loose engine fields.
- **`ToolsModel`** (`tools_model.go`) owns the advertised tool declarations,
  the runner, the sandbox and the tool catalogue, which had been loose
  transport-bucket fields.
- **`RemoteModel`** (`remote_model.go`) owns the attached-engine flag, the
  remote @ picker cache, the last `/terminal` id and the in-process Remote
  Control server (stop function, dispatcher and turn lock), which had been
  loose transport-bucket fields.
- **`CompactionModel`** (`compaction_model.go`) is the host handle on
  `session.CompactionRuntime`: the no-program result channel lives in
  Tier 4, and the model lazily creates the runtime so a bare RootModel
  literal still works. There is one compaction path — the generic
  summarizer; the PiG compactor seam was deleted with the runtime it was
  meant to wrap.
- **`TurnService`** (`turn_service.go`) owns the transport composition:
  the backend client, its model-change factory, the turn engine, the
  active `EngineBridge` and the running `*tea.Program`. `EngineBridge`
  remains the per-turn translation seam; `TurnService` is the session's
  composition around it.
- **`DisplayModel`** (`display_model.go`) owns the display/lifecycle flags:
  the quit flag, the two-step Ctrl+C confirmation, the verbosity override,
  the /usage spinner frame, the streaming-search gate, the last terminal
  program state and the attached-engine model-row cache.
- **`CommandsModel`** (`commands_model.go`) owns the one slash-command
  dispatcher, built on first use and reused for the session.

`model_tree_test.go` pins the shape: the root holds the components by name,
and a component file may not read `m.session` / `m.engine` / `m.viewport`.

Two ownership rules keep the buckets from drifting:

- **The domain session owns the transcript.** `sessionState.domain`
  (`internal/app/session.Session`, backed by its trajectory supervisor) is the
  only copy of the messages. The TUI reads through `SessionMessages` and writes
  through `appendMessage` / `setMessages` / `truncateMessages` /
  `setMessageContent` / `appendMessageContent`; there is no second
  `[]backend.Message` beside it. A resumed conversation therefore keeps the
  history it adopted when the next prompt arrives. The trajectory
  (`loaded` steps, calls, seeded length) is owned by the same supervisor.
- **One slash table per run.** `commandDispatcher()` builds the dispatcher on
  first use and caches it on `engineState.dispatcher`. A command lives in
  exactly one place: the legacy `slashHandlers` map or `internal/tui/commands`
  (`RegisterSessionCommands`, `RegisterEngineCommands`). Registration order no
  longer decides which of two handlers runs.

The trajectory's turn-local checkpoint queue is owned by the session
supervisor too: a compact turn queues its checkpoint with the call count that
preceded it (`QueueCheckpoint`) and flushes it into the call list
(`FlushCheckpoints`), so the TUI carries neither the queued steps nor their
insertion points.

The implicit (`!` command) trajectory is owned by the session supervisor:
`CollectImplicit` folds in new steps and `WireMessages` prepends them to a
turn, so the TUI carries no converted-message copy of its own.

The transcript epoch is owned by the domain session (`session.Session.Epoch`
/ `BumpEpoch`); the TUI's `sessionState.epoch`/`bumpEpoch` are thin adapters,
so the turn engines and the host read one counter rather than an engine-side
copy.

`internal/tui/commands` is the migration destination. Session commands
(clear/exit/help/copy/feedback/compact/model/resume) and engine commands
(steer) already live there; the rest still use `slashHandlers` and migrate one
at a time.

## The `/model` picker (cycle `model-picker-search`)

`internal/ui/views/modelpicker` draws the picker and owns its keys; `internal/cliapp/slash_panel_keymap.go`
routes them to it, and `internal/cliapp/model_host.go` holds its seams. The reference's picker is a **search field first** — every
printable character lands in `Search:` and the rows filter live (captured
live against agy 1.4.5, `docs/cycles/model-picker-search/captures.md`):

- the match is a **case-insensitive subsequence of the display label** —
  not a substring (`clauson` matches `Claude Sonnet 4.6 (Thinking)`) and
  not a match on the catalogue id (`cl-opus` matches nothing);
- a printable key **filters**; it does not navigate (`j` goes into the
  box). `handleModelKey` therefore does **not** use
  `tuilib.ClassifyListNavKey`, which reads `j`/`k`/`h`/`l`/`g`/`q` as
  navigation;
- the rows come back in a **relevance order**: an unselectable (dim) row
  last, then the rows whose match lands on a word boundary, then the
  shorter label, then the earlier first match. The reference's own score
  function was not recovered — this rule reproduces every measured query;
- no match renders `  No models match "<query>"` (256-colour 60) and the
  legend collapses to `esc Clear search`;
- Esc clears a live query and keeps the panel open; the legend's last
  entry reads `esc Clear search` while a query is live and `esc Go Back`
  when the box is empty.

Two things that are easy to get wrong:

- **The row count is not a constant.** `panelRowCount(panelModel)` is
  `len(m.modelRows())` — the reference's five static rows, plus the
  conditional Claude 5.5 rows, plus the configured models, filtered by the
  query. The hard-coded `6` it replaced made every row past the sixth
  unreachable (the configured `MiniMax M3.1 Flash` could not be selected).
- **Every cursor-indexed helper goes through `m.modelRows()`** — the
  renderer, the effort slider (`modelRowHasEffortSlider`), the selection
  and the effort cycling. The cursor always points at a row that is on
  screen.

Report: `docs/cycles/model-picker-search/`.

---


## The `/model` effort slider (cycle 362)

The picker's **effort slider** is the second half of the panel: while the
cursor sits on a row that offers more than one reasoning tier, the panel
draws a horizontal bar under the rows, and `←`/`→` move the marker.

The reference's own picker has exactly **one** such row — Gemini 3.8 Flash,
whose three tiers are `low`, `medium`, `high`. Every other reference row
is a fixed model, and the whole slider block (and the `←/→ Effort` legend
entry) disappears on it.

### One row per model, not one row per tier

A model the user configured declares its own tiers in
`providers.json`:

```json
{"id": "minimax-m3.1-flash", "name": "MiniMax M3.1 Flash",
 "reasoning_efforts": ["low", "medium", "high", "xhigh", "max"],
 "reasoning_effort": "medium"}
```

The clone lists it as **one row**, with the tiers on the slider — the
reference's own shape. So:

- `modelpicker.Row` carries `Tiers []string` and `DefaultTier string`.
  `Rows` (the reference's own rows) gives Gemini its three tiers and
  `DefaultTier: "high"`; the other reference rows carry none.
- `modelpicker.ConfiguredRows()` returns **one row per model**, not one
  per tier. It reads `cli.ConfiguredModelEntries()`, the tier-aware view
  of the catalogue.
- `cli.ModelCatalogue()` still lists **one entry per tier** — that is the
  shape the id↔label lookup needs (`CatalogueEntry("minimax-m3.1-flash-xhigh")`
  → `MiniMax M3.1 Flash (Xhigh)`). The two views answer different
  questions, and both are kept.
- `Row.CatalogueID(cursor)` spells the tier into the id:
  `minimax-m3.1-flash` + `xhigh` → `minimax-m3.1-flash-xhigh`. A row with
  no tiers keeps its fixed id.

### The geometry

The field between the two arrows is **45 cells wide, whatever the tier
count** — measured on the reference's own capture, and a longer bar packs
more tiers into the same field. The tiers divide it into equal groups:

```
w   = 45 / N, rounded down to the nearest odd number   (group width)
pad = (w - 1) / 2                                        (margin per side)
marker i sits at column pad + i*w                        (inside the field)
```

For the reference's three tiers: `w = 15`, `pad = 7` — the markers sit at
columns 7, 22 and 37 of the field, and the reference's own bar and label
row are reproduced byte for byte (`internal/ui/views/effortpanel/slider_test.go`).
For five tiers: `w = 9`, `pad = 4`.

The label row centres each tier word inside its own group, so the labels
follow the markers. The three-tier result is the reference's own:

```
  ◂        ◉──────────────○──────────────○        ▸
          low          medium          high      
```

### The colours

The first tier is green (`PanelEffLowOpen`), the last is red-orange
(`PanelEffHighOpen`) and everything between is orange
(`PanelEffMedOpen`). With the reference's three tiers that is exactly the
reference's own palette; with more tiers the middle colour repeats.

### The cursor is row-relative

The slider's position is an index **into the cursor row's own tier
list** — a five-tier row and a three-tier row never share a number. The
helpers that keep that true live in `internal/ui/views/modelpicker`, and
the panel owns them:

| helper | what it does |
|---|---|
| `p.currentRow()` | the row the cursor is on |
| `p.effortCursorFor(row)` | the slider index a row shows: the running model's own tier when the running model *is* that row, the row's default otherwise |
| `p.setCursor(idx)` | moves the cursor and re-seeds the slider for the row it lands on |

Every cursor move in the `/model` panel goes through `setCursor`. A row
**without** a slider leaves the position alone — the slider is not on
screen there, and the reference keeps the position so that coming back to
the row restores it.

### Clone-side text

The reference's slider has three places, so it says neither `xhigh` nor
`max`. The blurbs for those two tiers are the **clone's own** words
(`modelpicker.EffortDescription`), written in the reference's shape (a
speed clause and a strength clause joined by an em dash):

- `xhigh` — *Near-maximum reasoning for very hard problems — slower, barely stronger*
- `max` — *Maximum reasoning depth — slowest, strongest results*

The three tiers the reference does publish carry the reference's own text,
byte for byte.

---


## The `/model <name>` completion popup (cycle `model-argument-completion`)

The **argument** of `/model` completes in the composer. This is a *second
mode of the command popup*, not the Switch Model panel — do not confuse the
two (captured live against agy 1.4.6,
`docs/cycles/model-argument-completion/captures.md`):

| file | what it is |
|---|---|
| `internal/ui/tuilib/picker.go` | `PickerKindModel`, `ModelRow`, `SetModelCatalogueSource`, `modelQuery`, `filterModels` |
| `internal/ui/views/modelargpopup/` | the catalogue source, the argument's resolution and the invalid-model message (cycle 381) |
| `internal/cliapp/picker_model.go` | `applyModelArgument` and `submitModelCompletion` — the writes, which stay in the host |
| `internal/cliapp/picker_view.go` | `renderModelCompletionRow`, the model branch in the row loop, `commitPickerSelectionToBuffer` |
| `internal/ui/tuilib/composer_token.go` | `styleComposerCommandToken`, `composerArgumentHint`, `appendComposerHint` |

Six things that are easy to get wrong:

- **The trigger is `/model` + a space.** A bare `/model` is still a
  command prefix, and `/model` + Enter still opens the Switch Model panel.
  `modelQuery` is what decides, and it requires the space.
- **The filter is a substring of the label *or* of the id** — *not* the
  panel's subsequence matcher (`modelRowsFiltered`). `son` matches Sonnet
  and not Opus; `cl-opus` matches nothing.
- **The rows are `marker + label` padded to 30 columns, then two spaces,
  then the dim catalogue id** — the id starts at column 32 for every row,
  and the highlighted row colours the 30-column field *only*.
- **Enter has three outcomes**: the argument names a model (label or id,
  case-insensitively, in full) → the command runs (`Model set to …`); it
  does not but a row is highlighted → the row's label is completed into the
  composer; it does not and nothing matches → `Invalid model "x"
  (available: …)`. **Tab always completes the highlighted label** and
  never runs the command.
- **The composer colours the command token only when it is an exact
  command name** (`/model` blue, `/codesear` plain), and shows the `[model]`
  argument hint for an *empty* `/model ` argument. The hint is inserted at
  the *text's* column, not at the end of the padded line — the textarea
  pads the line, so `appendComposerHint` walks the visible columns
  (`visibleColumnOffset`).
- **The model popup drops the `esc to cancel` hint** the command popup
  carries (`statusLeftSegment`).

The catalogue is the CLI's own (`cli.ModelCatalogue`: the reference's rows
first, then the configured ones), re-read on every keystroke. So the
`↓ N more` tail and the `available:` list follow the clone's catalogue, not
the reference's.

**Two surfaces, two owners (cycle 381).** The *popup* filters the live
catalogue by substring over the label or the id, and resolves a typed
argument by a full, case-insensitive match. The *panel*
(`internal/ui/views/modelpicker`) is a static row list over the
reasoning-tier and effort models, matched by subsequence over the
reference's display labels. Different row source, different match rule,
different owner — so the popup's resolution lives in
`internal/ui/views/modelargpopup` and the rendering stays in
`slashpicker`.

Report: `docs/cycles/model-argument-completion/`.

---


## Prompt-history paging and the composer overlays (cycle 295)

`↑` / `↓` page the prompt history, and the reference's history **contains
slash commands** — `~/.gemini/antigravity-cli/history.jsonl` stores them with
`"type":"slash_command"` (the clone writes the same shape,
`internal/app/session/convstore/write.go`). Paging up therefore lands on a buffer that
starts with `/`.

The rule that keeps that from breaking the paging: **the composer overlays are
armed by the *typed* text, not by the buffer content.** A history recall is not
typing. 【一手】 measured against agy 1.4.7 on 2026-10-25 (tmux 220×40):

| keystroke | the composer | the popup |
|---|---|---|
| `↑` | `/agents` (a recalled slash command) | **closed** |
| `↑` | the next-older entry — the history pages across slash commands | closed |
| `↓` | `/agents` again | closed |
| `↑`, then `x` | `/agentsx` | **open** — the `No matches` row |

The `@` file-mention dropdown obeys the same rule, and `Enter` on a recalled
slash command runs the command — a recalled command behaves exactly like a
typed one.

| file | what it does |
|---|---|
| `internal/ui/foundations/history/history.go` | the history *list* — the remembered prompts, the navigation's index, the draft the navigation stashed on its way in, and `IsBlank` (the blank-prompt rule the submit path asks too) |
| `internal/cliapp/history.go` | `historyUp` / `historyDown` → `closeComposerOverlays()`: a recall **closes** the command popup and the `@` dropdown, it never re-derives them |
| `internal/cliapp/tui_update_keys_edit.go` | `handleKeyUp` / `handleKeyDown` consult the overlays **first** — an open popup owns the arrow keys, even when it is empty (`No matches`) |
| `internal/ui/editor/composer/` | `UpdateTextarea` re-derives both overlays on every *keystroke* — this is what arms them again after a recall (cycle 381) |

**The composer's editing is a ui-tier package (cycle 381).** The
selection *geometry* lives in `internal/ui/foundations/inputselection`;
the *decisions* — which key does what to the selection, the
backslash-newline fallback, how the textarea and the two dropdowns stay
in step — live in `internal/ui/editor/composer`. Three things cross
that seam, each in its own shape: the selection's **range** crosses as a
value (`composer.Range`), the **widget** crosses as an interface
(`composer.Editor`, whose `TextArea` adapter writes *through* to the
host's textarea — the host keeps ownership of it), and the **clipboard
write** stays host-side: the composer decides *that* a selection is
copied, the host performs `clipboard.Write`.

Two traps:

- **Do not re-derive the overlays from a recalled buffer.** That was the bug:
  the popup became visible on the recall, `handleKeyUp` handed it the arrow
  keys, and the history stopped paging at the first slash command in the list.
- **Do not gate the command popup on a trailing space.** That is the
  `/model <query>` *argument* popup's trigger, a different widget; the command
  popup opens on a bare `/` (the reference's own capture: `/a` →
  `/add-dir` highlighted).

The clone's **test suite** used to write into the user's real agy home —
every `go test` run appended fixture strings to the very `history.jsonl` the
reference pages through (15 entries per run; 1723 of the 2000 entries in the
file were fixtures). `internal/cliapp/main_test.go` now points
`$ANTIGRAVITY_HOME` at a scratch tree for the whole package.

Report: `docs/cycles/cycle-295-history-recall-popup/`.

---

## The paste key and the image attachments (cycle 362)

`ctrl+v` and the terminal's own bracketed paste land in **one** place —
`internal/cliapp/tui_paste_media.go`'s `handlePasteContent` — and that place
decides what the paste *means*:

| the paste delivered | the clone does |
|---|---|
| a path to an image file | **attaches the image**; the path is *not* inserted into the composer |
| any other text | inserts it as text (unchanged) |
| nothing | **probes the platform clipboard** — the "Cmd+V with only an image copied" case |

A terminal cannot hand a file to a program, so a dragged image arrives as
its **path**; that is the whole of "dragging image files into the prompt,
which attaches them instead of inserting their paths".

The attachment waits in `runMode.pendingMedia`, is shown above the composer
(`[Attached: <name>]`), and rides the **next** user turn as
`backend.Message.Images` — the shape the transports already carry
(CloudCode's `inlineData`, the gateway's and Anthropic's content parts,
PiG's `ImageContent`). The conversation store keeps the trajectory steps,
so the attachment lives in memory only.

### The three routes into one place

| the route | the user does | what arrives |
|---|---|---|
| the paste key | `ctrl+v` | a key event |
| the terminal's own paste | `Cmd+V` / `Ctrl+Shift+V` | the terminal's **bracketed paste** — an image-only clipboard delivers *nothing*, so the paste is empty |
| a dragged file | drags an image into the prompt | the file's **path**, as text |

The second route is why the empty paste has to probe the clipboard: the
terminal has no way to hand over image bytes, so "only an image copied"
reaches the program as an empty paste. The third route is why a paste that
*is* text still has to be checked against the file system.

The reference has the same two *code* routes and no more — reverse
engineering the 1.4.9 binary shows `model.PromptModel.handlePasteMedia`
(the explicit paste) and `model.PromptModel.handleImplicitPasteMedia` (the
empty paste's probe, whose closure carries the reference's own log line
`Implicit clipboard media probe: result=%v err=%v`). The clone's single
`handlePasteContent` covers both.

### The transport leg — where the picture must survive

The attachment is **not** delivered by the TUI. It travels as data, and the
chain has three links:

```
runMode.pendingMedia
   └─ appendUserTurn ──────────► backend.Message.Images
                                    └─ internal/agent/pig_messages.go
                                         └─ pi.UserContentBlocks
                                              └─ the transport
```

`internal/agent/pig_messages.go`'s `userContent` is the **only** place where
`backend.Message.Images` becomes PiG content, and it is where the chain used
to break: a user turn built as `pi.UserText` silently loses every picture,
so the model answered the text and never saw the image. The rule now:

- a turn with **no** picture stays the union's plain-text arm — every byte
  the clone sent before it learned to attach images goes out unchanged;
- a turn that **carries** pictures becomes a block list: the text first,
  then one `pi.ImageContent` per picture, the payload base64-encoded
  because PiG's image block holds it as a string;
- a picture with **no bytes** is dropped rather than sent as an empty one —
  the model would answer a broken image with a guess.

The transports read the image blocks and nothing else
(`piagentbridge.userImages` for CloudCode / Gemini / Anthropic,
`piagentbridge.userContentParts` for the gateway's OpenAI-shaped array), so
this one function is the whole leg.

The **`--print`** path carries no picture: the headless mode builds its turn
with `pigrt.Runtime.RunWith` (a plain prompt string), not `RunWithContent`.
An attachment is an interactive-path feature.

The read half is `internal/features/tools/clipboard`'s platform readers, and every
sentence they can show is the reference's own:

| when | the composer says |
|---|---|
| the clipboard holds no image | `No image or video found in the clipboard` |
| the clipboard helper is not installed | names the tool and its package (`wl-paste` / `wl-clipboard`) |
| the session is over SSH with no display | `Can't read your clipboard over SSH: connect with ssh -X (and install xclip on this host) to paste images` |

The macOS reader runs the reference's **two AppleScript sources verbatim** —
the file-URL one and the image one — and tries the class codes in the
reference's own order (`PNGf`, `JPEG`, `GIFf`, `TIFF`), converting what the
imagery pipeline cannot decode with `sips`. The Linux reader picks
`wl-paste` on Wayland and `xclip` on X11.

Three traps:

- **A paste never submits.** It attaches or inserts; the empty-paste probe
  must not touch the composer buffer.
- **A panel owns its own paste.** The `/rename` field pastes into its own
  input; the composer's paste path must not reach it.
- **An attachment must reach the transport.** Attaching is not delivering:
  a picture that is dropped on the way into PiG's transcript is invisible to
  the model, and the turn looks like it succeeded.

### The known gaps

- **No `alt+v`.** The reference has it — but as the **1.0.15** bullet
  ("an alternative paste shortcut on Windows to resolve issues where ctrl+v
  is intercepted by the terminal emulator"), not a 1.4.9 feature — and it
  collides with the Vim engine's `alt` chords, so the clone leaves it out.
- **One path per paste.** The reference splits **several** paths out of one
  paste (`model.splitPastedPaths`) and reads each of them; the clone's
  `clipboard.MediaFromPath` recognises one.
- **No `cli_clipboard_paste` action name, and no iTerm2 upload.** The
  reference registers an action name for the paste key and can ask iTerm2 to
  upload the picture itself (`model.isITerm2` → `model.startITermUpload`).

Report: `docs/cycles/cycle-362-agy-1.4.9-alignment/`.

---


## The transcript display (cycle 285)

`internal/ui/toolsteps` renders what the model *did*, and 1.4.3's display differs
from the tool result in three ways that cost a cycle to measure. Evidence is
byte-level pty captures (`docs/cycles/cycle-285-tool-display/`), not the
`tmux capture-pane` string table:

- **Two forms per call.** Collapsed is a summary (`● Ran (cmd) (ctrl+o to expand)`,
  `● Explored 1 file (base)`, ` failed` appended on a non-zero exit, red bullet);
  expanded is the call (`● Bash(cmd)` — **no space** before the paren, `● Read(path)`)
  with the hint on the *last detail row*. Expanded bullets stay green even on
  failure; red is collapsed-only.
- **The detail body is not the result body.** `run_command` shows
  `Command exited with code N.` + blank + `Command output:` (or
  `No output from the command.`), never `Created At`/`Completed At`; `view_file`
  shows `Read N lines`, not the file.
- **Blocks are interleaved, one blank row around each.** Prose that precedes a
  call stays above its block; sequential calls separated by text are separate
  blocks; only calls batched in one assistant message share a block, and that
  block prints **one summary row per category** (`● Explored 1 file (a)` then
  `● Edited 1 file (a)`), keeping those rows above the per-call heads when
  expanded. `finaliseLiveTurn` re-renders each batch in place
  (`toolStep.batch`), and the spinner label is `Generating` → `Working` →
  `Running command`/`Reading file`, painted `#657B83` with a five-character
  `#268BD2` shimmer (`spinnerText`).
- **File writes and edits.** Collapsed is `● Edited 1 file (base)` for both a
  create and an edit (a create is *not* "Wrote"); expanded is
  `● Create(path)` / `● Edit(path)`. A create's detail is `Wrote N line(s)`; an
  edit's is a unified hunk (`+A / -B lines`, 3 context lines, `#EEE8D5` stripe
  on changed rows, `#DC322F` / `#859900` text). A **one-line read prints no
  detail row** (the hint lands on the head); two or more print `Read N lines`.
  The detail chevron `⎿` is `#586E75`, not the warning blue.
- **The in-flight row is the summary with a present-participle verb** and the
  amber bullet: `● Running (cmd)`, `● Exploring 1 search (q)`,
  `● Exploring 1 file (x)`. Searches collapse to `● Explored 1 search (q)` and
  expand to `● WebSearch(q)`; the spinner says `Searching web`. A failed
  non-command call reddens the bullet but prints no ` failed` — that word is
  command-only.

### The transcript's own packages (cycle 381)

The transcript's *rendering* was always in `internal/ui/toolsteps`; its
*vocabulary* was not. Five tranches gave it one:

| package | owns |
|---|---|
| `internal/ui/transcript/` | the four record types (`Block`, `UserBlock`, `AssistantBlock`, `LiveStepRun`), the block's two-slot render cache, the user's prompt row and the turn separator — and the *document mechanics*: the range replacement, the blank line, the block deduplication, the live-step batching and the two finalisations |
| `internal/ui/foundations/viewport/` | the transcript's pure geometry: the separator test, the prompt-turn start, the visible-row test and the mouse-to-cell mapping |
| `internal/ui/foundations/inputselection/` | the composer's selection geometry: the line span, the column offset, the row highlight and the value highlight |
| `internal/app/agentturn/` | the turn's empty-turn classifier and the turn error's message (the app tier; the *row* is `toolsteps.ErrorRow`) |

Four things to know:

- **The buffer stays the host's; the mechanics moved.** `m.response` is
  read from twenty-odd files the transcript package does not own, so a
  type that *owned* the buffer would have put the whole host behind a
  constructor. `transcript.Document` is a **value**: the host builds it
  from its slices, hands it over and takes it back.
- **The turn's emptiness rule travels in as a value.** It stays in the
  host (`agentturn.IsEmptyAssistantTurn`) and arrives as
  `Options.EmptyTurn`, so the ui tier never imports the app tier's turn
  seam and through it never imports the engine host.

- **A move renames; it never re-exports.** The host's `turnBlock` is
  `transcript.Block` now — there is no `type turnBlock = transcript.Block`
  in the host.
- **A render cache has one owner.** The host cannot seed the block's
  collapsed/expanded cache any more; `transcript.NewBlock` picks the
  slot from the block's own `Expanded`.
- **The host's `m.expanded` and `m.effectiveExpanded(verb)` disagree, and
  the asymmetry is load-bearing.** The live-step streaming path paints
  with the raw `m.expanded`; the block repaint path paints with
  `m.effectiveExpanded(verb)`. They disagree when the verbosity is high
  and the user has not pressed ctrl+o: the live rows are painted
  collapsed and the final block is painted expanded. **Do not unify
  them.**


## Syntax highlighting (cycles 233, 271, 300)

Code is highlighted with **chroma**, on two surfaces, and the version is
pinned to the reference's.

| Surface | Where | What it does |
|---|---|---|
| fenced code blocks in the transcript | `internal/ui/mdrender/chroma_inline.go` | `quick.Highlight(…, "terminal256", "solarized-light")` |
| syntax-coloured diff hunks | `diffsyntax/syntax.go` | chroma token types → the TUI's diff token classes |

The **style** and the **formatter** are not taste: cycle 271 recovered them
from a live 1.4.2 pty capture — `package` renders `ESC[1m ESC[38;5;166m`,
`func` renders `ESC[38;5;100m`, punctuation falls back to the 242 base
colour. That triple is chroma's `solarized-light` through the **terminal256**
formatter, and no other embedded style matches it. The clone's
`ChromaStyleForScheme` maps the reference's colour-scheme names onto chroma
styles on top of that default.

The **version** is pinned too (cycle 300): the reference's binary embeds
chroma's own assets — 279 XML lexers under the embed FS root `embedded/` and
74 XML styles at its root — and all 353 files are **byte-identical to
upstream chroma v2.27.0**. The clone must stay on v2.27.0; v2.24.1 (what it
pinned before) cannot highlight Arturo, Gemfile.lock, LilyPond or Templ.
`internal/ui/mdrender/chroma_reference_test.go` is the fence: every one of the
reference's 279 lexers must resolve, and the list must still have 279
entries. The bump changes no rendered byte — 30 common languages hash
identically under both versions — so a rendering golden cannot catch a
downgrade; only the fence can.

The reference also links chroma's **HTML** and **SVG** formatters (28 and 8
recovered functions). The clone has no surface that renders code to HTML or
to an SVG image, so they have no consumer here yet.


## The diff row (cycle 361)

A diff row is **not** the git body with a `+` in front of it. The reference
draws three columns — a gutter, a marker column and the text:

```
   3 -  gamma
   3 +  GAMMA
   3    delta
```

`internal/ui/views/diff/row` owns the model; `internal/ui/tuitools` renders the
transcript's inline diff preview with it and `internal/ui/views/diff/action` renders the
`/diff` file view with it.

- The **gutter** is `fmt.Sprintf("%*d", numWidth, num)` — the number,
  right-aligned in `max(4, digits)` columns. Not a hardcoded `%4d`.
- The **marker column** is four wide: `" +  "`, `" -  "`, `"    "`. The
  added and removed bodies carry one space more than the unchanged body, so
  the text starts in the same column in all three.
- The **content width** is `max(1, width-numWidth-2)`. An added or a
  removed body is padded to it with spaces; an unchanged body is not. The
  padding is measured in runes against the **plain** text — an escape
  sequence is not a visible column — and that is what lets the row's
  background span the row.
- The **summary** is per change and has three forms: `Added N lines`,
  `Removed N lines`, and the `+N / -M lines` pair. A change shows **20
  rows** at most; the rest collapse into `… and N more lines`.
- The inline preview's block is indented by **five** columns, so its text
  lines up under the `⎿` bullet's text.

【一手】 the shape and the colours come from agy 1.4.3's captured diff
(`docs/cycles/cycle-285-tool-display/deliverable.md`); 【反编译】 the widths,
the summary forms and the cap come from agy 1.4.8's
`render.codeActionDetail`. The **palette** is not part of the model: the row
model assembles the escapes from `palette.*`'s current values, so the rows
follow the selected colour scheme.


## Bash mode (cycle `bash-mode`)

`!` at the start of an **empty** composer runs the buffer through the shell instead
of sending it to the model. The **block** lives in
`internal/features/tools/bashmode` (the tier-2 package that owns the rows);
`internal/cliapp/tui_bash_mode.go` keeps the **process** — the shell, the
`procgroup` kill and the trajectory write. The composer prompt becomes
a bold-blue `!`, the hint row becomes ` activated bash mode · esc to cancel`
(leading space, `#657B83`), and Enter prints a local block:

```
● ! pwd
  ⎿  /Users/gear/GitHub/openagy
```

Facts that are easy to get wrong, all 【一手】 from pty captures
(`docs/cycles/bash-mode/`):

- The mode is a **composer state**, not a prefix in the buffer: the `!` key is
  consumed when the buffer is empty; ` !echo hi` (leading space) is an ordinary
  prompt and *does* go to the model.
- The shell is the same `tools.DefaultShellArgv` the `run_command` tool uses
  (`zsh -c` on darwin), cwd = workspace; stdout+stderr merged, trailing newlines
  dropped.
- The `⎿` block only exists when there is output (`!true` prints the head row
  alone). A failed command **with** output prints just the output; the Go error text
  (`exit status 3`) appears only when a failed command printed nothing.
- Success is a green `●` with a `#586E75` body, failure a red `●` with `#DC322F`;
  the `  ⎿  ` prefix is bold blue in both, and only the first body row is indented.
- It behaves like a local turn: spinner `Generating...`, status `esc to cancel`, and
  Esc cancels it — leaving the head row, no body, and a **green** bullet (`agy` 1.4.5
  paints that interrupt bullet amber `#B58900`; the clone pins 1.4.4's green).
- A command submitted **while another shell command runs preempts it** (cycle
  `bash-mode-preempt`): the old process tree is killed, the output it had already
  produced becomes its body, its head keeps the hollow amber `○`, and the new command
  starts immediately. Only a command submitted during a **model** turn queues as
  `▸ <cmd>` (no `(alt+m …)` suffix). Up-arrow recalls a command into bash mode.
- Cancelling kills the **process group**, not just the shell: `sh -c 'sleep 30'` leaves
  a grandchild holding the stdout pipe, and a shell-only kill makes `exec.Cmd.Wait`
  (and the spinner) outlive the cancel by the orphan's lifetime. Ctrl+C also cancels
  and still arms the two-step exit confirmation on the same press.
- **Long output truncates to half the terminal height.** The collapsed block is
  `  ⎿  <output +N lines>` + the last `height/2` rows (`20` at a 40-row pty, `25` at 50,
  `30` at 60) with ` (ctrl+o to expand)` on the final row; a body of `height/2` rows or
  fewer never truncates. ctrl+o re-renders the block from its full body and flips the
  hint to ` (ctrl+o to collapse)` — bash blocks are recorded in `m.blocks` with a
  `bash *bashBlock`, so they ride the same re-render path as tool blocks.
- The command never enters `m.session`, so it is invisible to the model; it is also
  not persisted to the conversation store (the reference's "implicit trajectory"),
  which is the main documented gap.

---

## The rendering mode — alternate screen vs inline (cycle 294)

The session renders either in the terminal's **alternate screen buffer**
("no flickering (altscreen)") or **inline** ("native terminal (inline)"). The
choice is the reference's `altScreenMode` setting, and the reference's
vocabulary is narrow — 【一手】 measured against agy 1.4.7 on 2026-10-25 by
capturing the terminal bytes under a pty and counting `ESC[?1049h`:

| `altScreenMode` | the reference renders |
|---|---|
| `"always"` | the alternate screen (`ESC[?1049h`) |
| `"never"` | inline (no `ESC[?1049h`) |
| absent | the alternate screen — the default |
| anything else (`"off"`, `"inline"`, `"default"`, `"auto"`, `"none"`, `"false"`) | the default; the reference's settings validation rejects the value |

So only the word `"never"` means inline. Three places have to agree:

| file | what it does |
|---|---|
| `internal/cliapp/tui_entry.go` | `resolveAltScreen` — the clone's own `--alt-screen` / `--no-alt-screen` flags win, then the setting, then the default |
| `internal/cliapp/config_host.go` | `applyConfigValue` → `applyAltScreenLive` — the `/config` row switches the **running** session in the same keystroke |
| `internal/ui/views/configpanel/configpanel.go` | the row's catalogue: the alternate screen first, then inline (`"never"`) |

Four things that are easy to get wrong:

- **The reference's own panel writes an *empty* value for the inline stop**, which
  its `json:"altScreenMode,omitempty"` writer then drops from `settings.json` — so
  the reference's inline option does not survive a restart, because an absent key
  is the reference's *default* and its default is the alternate screen. The clone
  writes the reference's *own* inline value, `"never"`, which agy 1.4.7 accepts and
  honours. 【一手】
- **The row's order is load-bearing.** An absent key means the alternate screen,
  so the alternate screen has to be the row's *first* entry: otherwise the row
  labels the default "native terminal (inline)" while the session renders the
  alternate screen, and both ← and → walk away from that state — which is
  exactly the "the panel says inline but the UI is still altscreen" report.
- **Ctrl+L does not toggle the mode.** The reference's Ctrl+L clears the screen —
  its string table has "Clear CLI screen" and `cli.clear_screen`, and the 1.4.7
  changelog says "when clearing the screen with `Ctrl+L`". The clone's
  `/keybindings` panel and the `--alt-screen` usage used to advertise a Ctrl+L
  toggle; both were wrong and now say what the reference does. 【一手】
- **bubbletea reads the flag off the view, not off the program.** There is no
  `tea.WithAltScreen` in bubbletea v2: `applyTerminalSettings` sets `v.AltScreen`
  on every frame, and the renderer enters or leaves the alternate buffer when the
  flag flips (`cursed_renderer.go`). Flipping `m.altScreen` is therefore enough to
  switch modes mid-session — but only if the frame that carries the new flag is
  actually rendered.

Report: `docs/cycles/cycle-294-altscreen-rendering-mode/`.


---

## The custom status line and the custom window title (cycle 301)

Both are **user scripts**: the CLI pipes a JSON document to the script's
stdin and shows (or titles) what the script prints. The clone's own
example scripts live in the upstream repository —
`examples/statusline/statusline.sh` and `examples/title/title.sh` — and
they read members the clone's old four-field payload never wrote.

| file | what it is |
|---|---|
| `internal/ui/views/statusline/payload.go` | the document — the reference's `types.StatusLineData`, member for member |
| `internal/ui/views/statusline/config.go` | the `statusLine` / `title` blocks in `settings.json` |
| `internal/ui/views/statusline/script.go` | `sh -c "<command>"`, the payload on stdin, the 5 s timeout, the title's sanitising |
| `internal/ui/views/statusline/state.go` | the render cache, the tick counter, the 30-failure budget |
| `internal/ui/views/statusline/vcs.go` | the repository probe behind the payload's `vcs` member |
| `internal/ui/views/statusline/area.go` | the status area's rows: the layout rules, the padding and the error card (cycle 381) |
| `internal/ui/views/statusline/quota.go` | the payload's quota map, keyed by the bucket's wire id (cycle 381) |
| `internal/core/confhome/confhome.go` | `CLILogPath` — the CLI's log file's path (cycle 381) |
| `internal/cliapp/statusline_payload.go` | the payload builder — the host's facts gathered into a `PayloadState` |
| `internal/cliapp/statusline_render.go` | the host's collector: `statusAreaState()` |
| `internal/cliapp/slash_statusline_external.go` | the tick, the script runs |
| `internal/cliapp/windowtitle.go` | the synchronised window title |

Five things that are easy to get wrong:

- **The payload is 27 members in the reference's declaration order**, and
  the omit rules are not uniform: `model` is written as JSON **null** while
  it is unresolved, `exceeds_200k_tokens` and `context_window.current_usage`
  are written as **null** too, `product` is *absent* until the CLI knows
  it, and `version` is written as `""`. `payload_test.go` pins the order
  and the bytes against a payload agy 1.4.7 produced.
- **`vcs` carries the type only.** The reference has `branch` and `dirty`
  in its struct but 1.4.7 never filled them: 14 payloads from a clean and
  a dirty repository all read `"vcs": {"type": "git"}`. The upstream
  script's `// ""` fallback absorbs it.
- **`enabled` defaults to true.** A block without the member is *on* — the
  reference's documented default, and its observed behaviour. A boolean
  block is an object without a command, so no script runs.
- **`/statusline delete` removes the `statusLine` key** from
  `settings.json`; it does not leave an empty block behind. And
  `/statusline <command>` writes the block *without* an `enabled` member —
  which is why the script starts running immediately.
- **The title script's output is not ANSI.** The status line keeps its
  escape sequences (the upstream script uses them); the window title drops
  the control characters, joins the lines with single spaces and keeps the
  rest as literal text: `TITLE-A\nTITLE-B\t\e[31mCOLOR\a` becomes
  `TITLE-A TITLE-B[31mCOLOR`.

And one trap that is not about the reference at all:

- **The title is written on the tick goroutine and read on the render
  goroutine.** A Go string is two words, and the writer's store of the
  length can be observed before its store of the pointer — on arm64 the
  renderer saw an *empty* title and fell back to the program name. The
  title lives behind a mutex (`internal/cliapp/windowtitle.go`), and the
  payload is built on the model's own goroutine, because the session's
  quota cache is an unguarded map and a concurrent read during a write is
  a fatal error.

**The package owns the rows (cycle 381).** The status area's layout
rules, its padding, the disabled message and the **error card** are the
package's facts now — `statusline.AreaRows(AreaState)` and
`statusline.ErrorRows(err, logPath)`. The host keeps one *collector*,
`statusAreaState()`, which gathers the built-in row, the active flag,
the block, the state and the log path into a value. The three one-line
forwards that used to sit between them are gone, and two of their
guards moved with the expressions: `modelctx.ContextWindowFor("")`
returns the *default* window, not zero, and the task count's nil
`taskReg` check is load-bearing.

The CLI's log file's path was assembled in **three** places; it is
`confhome.CLILogPath(ts)` now.

### The payload's four empty members, and the row's status cells (cycle 383)

The slice-B ledger left five findings on the status line open; branch
`fix/b15` closed them (two partly). The tranche report is
`docs/cycles/cycle-383-docs-alignment/fix-b-statusline-surfaces.md`.

| member | now |
|---|---|
| `vim` | filled — the mode names are the payload package's own (`statusline.VimModeName`: `NORMAL`, `INSERT`, `VISUAL`, `VISUAL LINE`), **not** the engine's badge spelling. The member is present **only when vim editor mode is on**, and the engine is never built when it is off (invariant 155). |
| `pending_input_count` | the queued user messages — the queue mode's own prompt counts as one, the bash queue does not |
| `subagents` | the registry's own list, mapped into the payload's entry |
| `artifact_count` | filled — `len(artifacts.List(conversationID))`, the same list the /artifact panel and the checkpoint's resume block read. Omitted when 0. |
| `tool_confirmation_pending` | **empty** — the host's `pendingPermission` is a test-only seam (存疑) |

`agent_state` reaches **four** of the seven documented states: `idle`,
`working`, `tool_use`, `error`. `reviewing`, `authenticating` and
`initializing` are unreachable and are 存疑. The `error` state needed one
fact the host did not have — the turn's outcome is now recorded as
`tea.ProgramStateError` for a failed turn
(`internal/cliapp/tui_update_stream.go`), which also changes the
terminal's OSC 7501 report from `Done` to `Error` after a failed turn.

The **built-in row** carries three status cells at the end of its right
segment: the agent state (omitted while idle), the context window's
usage (`%.1f%%`) and the remaining AI credits. Every cell is omitted
when its fact is absent.

> The documentation's rich status line describes the downloadable
> **example script**, not the built-in row — 【一手】 agy 1.4.7's own
> built-in row carries the mode, the model and the effort tier and
> nothing else. So the cells are the clone's own reading of the
> documentation, and the **payload** carries everything a script needs.

The AI-credits cell is **rendered but never appears yet**: the format
string is the reference's own (【strings】 `"AI Credits: %d"` in agy
1.4.12's string table) but the host has no G1 balance to show — the
only reader is the print mode's on-demand `/credits`. The
documentation's **low-quota highlight** is not implemented: the warning
threshold is not recovered (存疑).

**The row's bytes are now pinned in the tree.** The pin used to be an
**out-of-tree** two-tree dump (cycle 381, tranche 46), so nothing in the
suite failed when the row changed; it is now
`internal/ui/views/statusrow/testdata/statusrow.golden`, rendered from
the fixture set in `internal/ui/views/statusrow/golden_test.go`. The
reference's two asymmetries — the queue mode's suffix excluded from the
built-in padding count and included in the `--agent` one, and the static
non-tty row's literal grey — are preserved.

Report: `docs/cycles/cycle-301-statusline-title-scripts/`.

---

## The `/tasks` panel and its two detail views (cycle 315)

`/tasks` is a **list panel**; Enter on a row opens a **detail view**. There
are two of them, because the reference has two detail models: the background
task's (`model.TaskDetailModel`) and the agent (subagent) task's
(`model.SubagentDetailModel`).

| file | what it is |
|---|---|
| `internal/ui/views/taskspanel/` | the panel itself: the list, the cursor, the two detail views, their scroll window and the keys (cycle 381) |
| `internal/cliapp/tasks_host.go` | the host's seams: the registry, the kill, the terminal's size and the way out |
| `internal/cliapp/slash_tasks_panel.go` | the session's side: the status row's `· N tasks` segment, the registry subscription and the kill |
| `internal/app/task/detail.go` | the two renderers and the reference's labels |
| `internal/app/task/format.go` | the reference's state vocabulary |

Five things that are easy to get wrong:

- **Enter opens the detail; `k` kills; `x` removes.** The reference's
  `/tasks` keybinding scope binds three separate actions (`KeyEnter`,
  `KeyTaskKill`, `KeyTaskRemove`). The clone used to kill on Enter, which
  is why the detail view never appeared.
- **The detail view is a sub-view, not a panel of its own.** Esc leaves it
  and returns to the list *without* the `Exited /tasks command` line; a
  second Esc leaves `/tasks` and prints it. The detail view is also modal —
  it owns every key, so `ctrl+g` and `ctrl+o` do not reach the editor while
  it is open. Since cycle 381 the sub-view is the *panel's* own state
  (`internal/ui/views/taskspanel`), not a second panel kind: the host's
  `panelTaskDetail` / `panelSubagentDetail` kinds are gone.
- **The arrows move the cursor.** The reference's `/tasks` scope binds
  `(KeyUp, KeyDown)` and `(KeyLeft, KeyRight)`, so ↑/↓ move the cursor over
  the rows and ←/→ page it. Before cycle 381 the host's generic list
  navigation never reached the panel, so the cursor stood still.
- **The state word is the reference's.** `model.taskStatus()` returns
  `running` / `completed` / `failed` / `cancelled` — four words, no fifth
  (cycle 318) — and appends ` (exit N)` to the completed and failed forms
  only. One function (`taskregistry.TaskStatus`) serves both the row and
  the detail view.
- **The task detail's labels are a nine-cell column** — `Command: `,
  `Status:  ` and `Type:    ` are the reference's own strings, and the
  values start at the same column. The reference's `Type:` carries the
  task's *origin* (`Agent` / `User`); the clone renders the task's *kind*
  there, because every task it registers is model-spawned and the origin
  would be constant.
- **The subagent detail is built from data the registry has to carry.**
  `Task.Prompt`, `Task.Output` and `Task.Tools` are filled by
  `internal/app/subagenttools` when the subagent runs — the prompt up front,
  the answer and the tool names afterwards.

Report: `docs/cycles/cycle-315-tui-subagent-task-panels/`.

## The detail views' shapes (cycle 316)

Cycle 315 built the two detail views but drew them from the binary's
*string table*. The decompilation of the two render functions
(`model.TaskDetailModel.buildTaskDetailLines`,
`model.SubagentDetailModel.buildHeaderLines` and
`model.SubagentDetailModel.buildContentLines`) shows the real shapes, and
they are not the same.

| | the task detail | the subagent detail |
|---|---|---|
| **the heading** | `Task Details` (`RenderHeader`) | none — the first header line *is* the title |
| **the header** | — | five lines: `main ▸ <name>`, the elapsed time, the steps line, `ID: <id>`, a rule |
| **the rule** | a fixed **forty** cells | `min(60, width-4)` cells |
| **the body's indent** | flush left | two cells; the tool list's items four |

Five things that are easy to get wrong:

- **`ID: ` has no brackets.** The binary carries the literal `ID: [%s]`,
  but the reference's header uses only its first four bytes.
- **The elapsed line changes with the state.** `worked 12s` once the
  agent is done; the bare `12s` while it runs.
- **The subagent detail has its own state vocabulary** —
  `running` / `done` / `error` / `killed`, each with the reference's own
  ANSI-256 colour (196 / 34 / 220). `model.taskStatus()`'s words
  (`completed` / `failed` / `cancelled`) belong to the `/tasks` row and
  the *task* detail.
- **The header's depth is chrome.** The body window is
  `height - 6 - (headerRows - 1)`, so the subagent detail's five-row
  header leaves four rows fewer than the task detail's one.
- **The step count is the trajectory's.** The reference counts the
  subagent's trajectory steps — the same number its trajectory section
  shows (cycle 317).

Report: `docs/cycles/cycle-316-tui-detail-headers/`.

## The subagent detail's trajectory section (cycle 317)

The reference's subagent detail has a **fourth** section, after the
answer: the agent's *trajectory* — the steps it took.

```
  Trajectory — <name> (<N> steps)
  No steps yet                              ← only when there are none
    1. read_file
    2. run_command
```

| | what it is |
|---|---|
| **the heading** | `Trajectory — %s (%d steps)` — the reference's own 28-byte literal |
| **the empty form** | `No steps yet` |
| **the items** | numbered rows, four-cell indent, one per step |

Four things that are easy to get wrong:

- **The section is last.** The reference renders prompt → tools → answer
  → trajectory. The order was recovered from the *offsets* of the
  literals inside `buildContentLines`, not from the decompiler's
  statement order.
- **The count is shared with the header.** The header's `· %d steps` and
  the trajectory's `(%d steps)` are the same `max(model step count,
  walked counter)` in the reference, so the clone reads both from
  `Task.Steps`.
- **The steps come from the subagent's own messages.**
  `internal/app/subagenttools` fills `Task.Steps` when the run ends — one
  step per assistant content block: a tool call by its name, a text
  block by its first line.
- **The clone fills the list when the run ends.** The reference's
  trajectory grows *live*; a running subagent there already shows a
  partial trajectory, while the clone shows `No steps yet`.

Report: `docs/cycles/cycle-317-tui-subagent-trajectory/`.

## The `/tasks` row's status cell (cycle 318)

The row's status cell is the reference's own, and it carries the exit
code.

```
  ● [15:04:05] npm test                                 completed (exit 0)
```

| | the reference |
|---|---|
| **the words** | `running` / `completed` / `failed` / `cancelled` — four, no fifth |
| **the exit code** | ` (exit N)` appended to `completed` and `failed` only |
| **the cell** | the word and the suffix are one styled span |

Three things that are easy to get wrong:

- **A task that has not started is a *running* one.** `model.taskStatus()`
  has four leaves and no `waiting` — cycle 315's fifth word was a guess,
  and cycle 318 removed it.
- **The exit code belongs to the cell**, not to a separate column: the
  reference formats ` (exit %d)` and concatenates it onto the word
  *before* it styles the cell.
- **A cancelled task never shows an exit code** — and neither does a
  running one.

The row's *rest* — the `●` marker, the `[15:04:05]` timestamp, the
name's truncation and the right-aligned padding — was mapped in the
cycle's report but **not implemented** then: the six `%s` arguments of
the reference's `%s%s %s %s%s%s` row format could not be paired.
Cycle 319 paired them and shipped the row.

Report: `docs/cycles/cycle-318-tui-tasks-row-status/`.

## The `/tasks` row's shape (cycle 319)

The row is the reference's own, cell for cell.

```
> ● [15:04:05] echo done                                     completed
  ● [15:04:51] ddgr --num=5 cats                             running
```

| | the reference |
|---|---|
| **the format** | `%s%s %s %s%s%s` — prefix, marker, time cell, name, padding, status |
| **the prefix** | `> ` on the cursor's row, `  ` on the others — two cells, always |
| **the marker** | `●` — the same glyph for every state, coloured by the state |
| **the time cell** | `[15:04:05]`, or `[          ]` when the task has no time |
| **the name** | cut to `max(10, width − len(status) − 17)` cells, with `...` |
| **the padding** | `max(2, width − len(status) − width(name) − 15)` spaces |
| **the status cell** | the word, plus ` (exit N)` on the completed and failed forms |

Five things that are easy to get wrong:

- **The status cell is right-aligned, not padded.** The gap in front of
  it is the row's own padding cell, so the row comes out exactly as
  wide as the panel and the status ends on its right edge. The clone
  used to pad the *word* to nine cells.
- **The row carries no id, no elapsed time and no error reason.** The
  clone invented all three; the reference has none of them.
- **The ellipsis is three dots**, not `…` — and a name cut to fewer
  than four cells becomes a single `.`.
- **A name is flattened before it is measured**, so a name with a
  newline in it becomes one line.
- **The prefix says *selected*, not *tool call*.** The clone's `⎿`
  bullet (borrowed from the transcript's tool steps) is gone.

Report: `docs/cycles/cycle-319-tui-tasks-row-layout/`.

## The `/codesearch` panel (cycle 228, cycle 381)

`/codesearch` is the only panel that *runs* something: it searches the
workspace and streams the matches in while the user watches.

| file | what it is |
|---|---|
| `internal/ui/views/codesearchpanel/` | the panel itself: the argument tail, the query, the hits, the file set, the spinner, the cursor and the scroll window, the keys and the rows (cycle 381) |
| `internal/cliapp/codesearch_host.go` | the host's seams: the search root, the terminal's size, the progressive flag, the runner factory and the way out |
| `internal/cliapp/slash_panel_args.go` | opening a panel that takes an argument tail |
| `internal/features/tools/codesearch/` | the search itself: the argument parser, the runner, the ripgrep child, the fallback walk and the row layout |

Seven things that are easy to get wrong:

- **A bare `/codesearch` does not open the panel.** It echoes
  `⎿  /codesearch needs a query.` — the argument tail *is* the query.
- **The usage line is the reference's own, byte for byte:**
  `Usage: /codesearch [-F|--literal] <query>`. The clone also accepts
  `f:<glob>` and `file:<glob>` (the include/exclude filters), but it does
  not advertise them: the 1.4.8 string table carries no such literal.
- **`f:`, `file:` and `path:` are *includes*, and `-` excludes.** The
  clone used to read them the other way round. A bare `-<glob>` (with no
  `f:`) is the exclude form; `path:` is the third spelling of the
  include (cycle 383, A-17).
- **A result opens a file viewer.** Enter on a hit opens the file in a
  viewer subview, and `Ctrl+G` opens the file in `$EDITOR` (cycle 383,
  A-18). The viewer's own key set is the subject of finding A-19.
- **The viewer leaves line comments.** `c` adds a comment on the
  current line, `d` edits one, and the comment is marked with 💬 in the
  gutter. When the viewer is left, the **Unsent Comments** screen asks
  whether the pending notes travel to the agent: `Y` sends and closes,
  `N` discards and closes, `Esc` returns. **The two keys are
  capital-only** — the small `y`/`n` do not answer the screen (cycle 383,
  A-19).

  The notes travel in the reference's own wire format:

  ```
  <file>PATH:LINE:BODY\n
  ```

  one per line. 【strings】 the format constant `<file>%s:%d:%s\n`
  occurs **exactly once** in agy 1.4.11 (file offset `0x359ebb2`), and
  its one reference (`0x102bed52c`) calls the fmt helper with three
  arguments — the function is `(*DiffModel).formatDiffComments`. The
  documentation's schematic is `<file>:<line>: <comment>`; **the binary
  wins** — this is a wire format, not a rendering.

  The model lives in `internal/ui/views/linecomments` (with the 💬
  marker and the Unsent screen) and the shared buffer in
  `internal/ui/foundations/textbuffer`. **The panel decides, the host
  closes**: `internal/cliapp/codesearch_host.go` has one seam,
  `SendComments`.
- **The panel owns the cursor.** ↑/↓ move it over the matches and ←/→
  jump to the previous/next file's first match. The host's generic list
  navigation must not see those keys — the panel is reached before it.
- **Esc does two different things.** During a live search it cancels the
  child and closes the panel; after the search has settled it falls
  through to the host's generic close, which closes the panel silently
  (`/codesearch` is one of the panels that do not echo `Exited /codesearch
  command`).
- **The matches channel is made by the panel, not by the runner.** The
  panel's first tick can arrive before the runner's goroutine has been
  scheduled; a nil channel would read as "the search is over" and the
  panel would sit on `Searching…` forever.
- **A search that is still running is stopped when the panel closes.**
  Both `closePanel` and `closePanelSilent` cancel it — otherwise the
  runner's goroutine and the ripgrep child it spawned outlive the panel.
- **The result list is capped at 1000 matches** (`codesearch.MaxHits`),
  and the panel shows the `[first-last of N items]` counter only when the
  list overflows the row budget.

Report: `docs/cycles/codesearch-panel/`.

## The `/rename` and `/add-dir` panels (cycle 381)

Both are **single-line input panels**, and both used to live in one
`internal/cliapp` file — one file for two panels, one of which had nothing
to do with the other.

| file | what it is |
|---|---|
| `internal/ui/views/renamepanel/` | the `/rename` panel: the bubbles textinput, the prompt, the placeholder, the rows and the keys |
| `internal/ui/views/adddirpanel/` | the `/add-dir` panel: the path buffer, the trusted-workspace list, the rows and the keys |
| `internal/cliapp/rename_host.go` | the `/rename` seams: the current name, the commit, the way out |
| `internal/cliapp/adddir_host.go` | the `/add-dir` seams: the trust store's list, the commit, the way out |
| `internal/cliapp/transcript_rows.go` | the transcript's own rows (`userPromptRow`, `renderLineHighlighted`) |

Five things that are easy to get wrong:

- **The bare `/rename` opens the panel through `openSlashPanel`,** not
  through the F2 handler. The panel therefore has to be built in
  `initOpenedSlashPanelData` — it was not, and the bare command opened
  a panel with an **empty, unfocused input and no prompt**: the typed
  name went nowhere.
- **The panel owns its input, so it owns its paste.** A bracketed paste
  or a Ctrl+V into the `/rename` field goes through the panel
  (`HandlePaste`), never into the composer below it.
- **The `/rename` input is a bubbles `textinput`,** not a hand-rolled
  rune buffer: arrow keys, Home/End, Ctrl+W and the 200-rune limit are
  the widget's own. The placeholder's colour is applied through the
  widget's *style*, because the widget slices the placeholder by its
  lipgloss visible width — an inline SGR ate 20 runes and truncated the
  text to "type a na".
- **The prompt's colour follows the scheme.** The "Rename:" prompt is
  built when the panel is built, not in a package-level `var`, so a
  scheme change is picked up on the next open.
- **`/add-dir` is not a panel in the reference.** It answers the
  command inline ("error: no directory specified"), and it never
  carries an "Exited /add-dir command" notice — so the clone's panel
  closes silently. The wording of the clone's own rows is the clone's
  own; the reference has no panel to compare against.

Report: `docs/cycles/cycle-381-cliapp-split/`.

## The `/effort` panel (cycle 381)

`/effort` opens a **horizontal slider** with three places — `low`,
`medium`, `high` — a `◉` marker on the tier the session runs at, and the
blurb of that tier below the labels. The slider's geometry is the
reference's own and is shared with the `/model` picker, which embeds it
under its row list.

| file | what it is |
|---|---|
| `internal/ui/views/effortpanel/slider.go` | the geometry: the bar, the two arrows, the tier labels, the marker, the blurb and the three tier colours |
| `internal/ui/views/effortpanel/effort.go` | the tier names — the three words the reference prints in `⎿  Effort set to <word>` |
| `internal/ui/views/effortpanel/panel.go` | the panel's state: the marker's position |
| `internal/ui/views/effortpanel/panel_render.go` | the frame: the title, the bar, the labels, the blurb and the legend |
| `internal/ui/views/effortpanel/panel_keys.go` | the keys: `←`/`→` move the marker, Enter applies, Esc leaves |
| `internal/cliapp/effort_host.go` | the seams: the tier the session runs at, the way a tier is applied, the way out |

Five things that are easy to get wrong:

- **The panel is the slider, and the slider is one package.** The `/model`
  picker borrows `effortpanel`'s geometry rather than holding a second
  copy of the rules, so the two never disagree about where the marker
  sits.
- **The marker starts on the tier the session runs at,** the way the
  reference opens the panel. The tier itself is the *host's*: it lives on
  the flag set (the `--effort` value at start-up, the value a
  `/effort <level>` shortcut writes at runtime, and the model's own label
  as the fallback). The panel only ever asks for it.
- **The slider is horizontal.** `↑`/`↓` are the panel's keys and do
  nothing — the marker stays where it is.
- **A page key moves the marker by ten,** and the bar only has three
  places, so a page always lands on one of the ends.
- **The colours are read when the panel is drawn,** so a scheme change is
  picked up on the next open. The tier colours themselves are the
  reference's hard-coded ones (`133;153;0`, `38;5;172`, `38;5;166`); the
  dim grey the arrows and labels are painted in comes from the palette.

Report: `docs/cycles/cycle-381-cliapp-split/`.

## The `/diff` panel (cycle 381)

`/diff` opens a **tabbed working-copy viewer**: `All Changes`, `Per Turn`
and `Commit Tree`. Enter on a file row opens the inline diff subview —
the file's `git diff` body, styled line by line — and `f` on a hunk
header folds the hunk.

| file | what it is |
|---|---|
| `internal/ui/views/diffpanel/panel.go` | the panel: the three tabs, the cursor, the visible window, the inline subview, its row cursor, the per-hunk fold state |
| `internal/ui/views/diffpanel/panel_render.go` | the rows: the tab row, the count row, the file list, the per-turn list, the commit tree, the inline body and the legend |
| `internal/ui/views/diffpanel/panel_keys.go` | the keys: `←`/`→` switch the tab, `↑`/`↓` move the cursor, Enter opens the inline subview, `f` folds a hunk, Esc leaves |
| `internal/ui/views/diffpanel/panel_fold.go` | the hunk folding: the toggle, the inline cursor's re-mapping, the view kinds |
| `internal/ui/views/diff/action/` | the git rules: the change list, the diff body, the tab row, the row renderers, the git runner, the VCS detection |
| `internal/ui/views/diff/fold/` | the pure folding primitives: the hunk split, the layout, the row lookup |
| `internal/cliapp/diff_host.go` | the seams: the workspace, the terminal's size, the conversation's turn count, the way out |

Six things that are easy to get wrong:

- **The panel owns its cursor and its window.** The host's shared
  `m.panel.cursor` / `m.panel.window` belong to the panels that do not
  own one (`/codesearch`, the `/tasks` detail views, `/usage`,
  `/changelog`, `/feature-diff`); `/diff` keeps its own, because the
  inline subview has a *second* cursor and one shared offset cannot
  describe both.
- **The panel is rebuilt on every open.** A panel that survives a close
  carries a stale cursor, a stale tab or a stale fold state into the
  next open.
- **Ctrl+O reaches the panel's fold, not the transcript's expansion.**
  The host's global handler runs before the panel's own key handler, so
  the panel exposes `ToggleFoldAtCursor()` for it. The host-level fact
  (Ctrl+O never mutates `m.expanded` while the `/diff` panel is open)
  is pinned by `internal/cliapp/diff_host_test.go`.
- **The git rules live in `internal/ui/views/diff`, not in the panel.**
  The change list, the diff body, the tab row and the row renderers are
  shared with the one-shot `/diff` feedback path; the panel drives them
  and does not reimplement them.
- **A test panel is 0×0.** A non-zero width changes the row styler's
  layout, and the rendered bytes with it.
- **The panel answers `handled=false` for the keys it does not own,** so
  Ctrl+C still reaches the host's global handlers.

Report: `docs/cycles/cycle-381-cliapp-split/`.

## The three viewer panels — `/usage`, `/changelog`, `/feature-diff` (cycle 381)

Three panels show a **document with a window over it**: the quota
document, the release notes and the feature-diff table. They share the
machinery and differ in their document.

| file | what it is |
|---|---|
| `internal/ui/views/viewerpanel/` | the shared machinery: the viewport, the pager keys, the scroll arithmetic |
| `internal/ui/foundations/viewer/` | the primitives the machinery is built from: the document spec, the window arithmetic, the counter row |
| `internal/ui/views/usagepanel/` | the `/usage` document, its chrome, its geometry, its legend — and the quota tick and the refresh countdown |
| `internal/ui/views/changelog/` | the `/changelog` document: the embedded markdown, the loaded reference file, the excerpt, the wrap rules |
| `internal/ui/views/diff/feat/` | the `/feature-diff` table |
| `internal/cliapp/viewer_host.go` | the host's seams: the document, the terminal's width, the page size, the way out |

Each of the three documents now owns its own build:

| package | API |
|---|---|
| `internal/ui/views/changelog/` | `Document(width, height)`, `VisibleRows(height)`, `PanelLines(rows, start, end, total)` |
| `internal/ui/views/diff/feat/` | `PanelLines()`, `Spec(height)` |
| `internal/ui/views/usagepanel/` | `StaticSpec()`, `StaticLines(rows, start, end, total)` |

The **window is an argument**, not something the panel computes: the host's
`m.panel.window` is shared with `/codesearch` and the `/tasks` detail views, so
the host clamps it and the panel renders the rows inside it. The
`/changelog` document is also parsed **once** now — it is built from 180 KB of
embedded markdown and the build ran on every TUI draw (511 760 ns/op), so the
parse is memoised with a `sync.Once` inside the package. The bytes are
unchanged.

Five things that are easy to get wrong:

- **A viewer panel does not own the offset.** The host's shared
  `m.panel.window` is scrolled by `/codesearch` and the `/tasks` detail
  views too, so the panel takes the offset as an argument and hands the
  clamped one back.
- **The document has three shapes for `/changelog`**: the reference's own
  release-notes file, the embedded markdown and the excerpt. All three
  live in `internal/ui/views/changelog`; the excerpt is the fallback for
  "neither a file nor a terminal size".
- **The `/usage` document has two shapes**: the height-aware one the TUI
  renders and the cycle-193 static one the unit tests render. The static
  path is a fallback for "the terminal size is unknown", which in the
  real TUI never happens.
- **The quota tick's message type is the panel's**, and the host names
  it in its update switch (`usageQuotaTickMsg = usagepanel.QuotaTickMsg`).
- **A fact belongs to the panel that owns it.** The three panels' facts
  used to sit in `internal/ui/foundations/viewer` — a "generic" package
  that held one panel's excerpt, another panel's countdown and a third
  panel's tick. That package is now only the machinery all three share.

Report: `docs/cycles/cycle-381-cliapp-split/`.

## The `/debug` inspector — one surface, six views

`/debug` is the tree's only **full-viewport diagnostics surface**: it takes
the whole terminal, replaces the transcript and the composer, and answers
"what is this session doing" six ways. The views are the panel's own
vocabulary, so the tree keeps exactly one `/debug` — not five panel kinds,
five route-table rows, five picker entries and five half-height layouts
for one question.

The command is `/debug` and **`/logs` is an alias**. It was called `/logs`
while its only view was the log file; the surface then grew the views that
answer the questions the log file provokes, and "logs" stopped describing
it — the log file is one of seven views. The alias is not politeness: `/logs`
is in every document in the tree and in every user's fingers, and a rename
that broke it would be a rename that took a working surface away.
`internal/tui/debug_command_test.go` fails if either name stops opening it.

`/debug` opens on **Summary**, and `/logs` opens there too: the two names are
one command, so an alias that landed on a different view would be a rename
that silently changed what is on screen. Summary brings together model, endpoint,
occupancy, exchange health, compactions and last error on one screen, instead of
requiring the user to page through the individual views.

`/debug <word>` opens the surface on that view, and the words are disjoint:
`summary`/`overview`/`dashboard` the index, `prompt`/`payload`/`next` the current
host prompt projection, `wire` the retained conversation-scoped model calls,
`requests`/`request`/`req` the recorded exchanges, `traj`/`steps` the
conversation, `context`/`ctx` active accounting plus recorded diagnostics, and
anything else leaves the landing view up rather than swallowing the command.

### Request performance history

Requests shows per-exchange **TTFT** and approximate output **tok/s** at widths
of 80 columns or more. At 100 columns it also shows provider-reported **in tok**
and **out tok**; request size returns at 110 columns. Narrow terminals keep the
compact table; Enter opens all measurements and exact input/output/total usage
in the exchange reader. Usage columns use abbreviated counts, never local
estimates. Missing or nonpositive stored counts display `—`; the recorder does
not distinguish unreported counts from explicitly reported zero usage.
The pinned header reports mean TTFT, nearest-rank P50/P95, and a weighted output
rate, each with its own valid sample count. On a terminal too short for the
full heading, that three-row summary is dropped before the column row so the
frame never clips its view bar.

- TTFT starts at HTTP dispatch and ends when the recorder first observes a
  non-empty model output event, including reasoning or tool-call deltas. This
  is distinct from the existing TTFB, which is stamped when response headers
  arrive; it is not a measurement of when the UI paints its first character.
- Approximate output tok/s is provider-reported completion tokens divided by
  `(exchange duration - TTFT)`. The weighted history rate divides total output
  tokens by total eligible post-first-output duration, not the mean of rates.
  This includes stream tail/usage latency and depends on the provider's output
  token definition; it is not an isolated server decode-speed measurement.
- Only successful completed exchanges with valid observed output timing count.
  Usage is additionally required for speed. Missing data, unsupported response
  formats, old records, and failed exchanges show `—`, not fabricated zeroes or
  HTTP-header timing. Timing is collected on reads without draining the stream.
- History is the **retained current-process wirelog ring**, including retries,
  subagents and other conversations. It is not persisted across restarts or
  filtered to the active conversation; eviction and clearing change the sample.

### Conversation-scoped Wire history

`/debug wire` (also `/logs wire`, or the seventh tab) shows retained model
calls separately from **Prompt**. Each call expands into system text, tool
declarations and ordered structured messages. `Enter` folds/unfolds the call;
`v` reads the retained body, including text beyond the one-line preview. `o`/`p`
expand/collapse all. Truncation is explicitly labeled.

The local actor engine records the final backend request after checkpointing,
including automatic summaries and manual `/compact` requests. `checkpoint`
classification comes from the request type, not from an empty tool list. Captures
use an immutable conversation ID per turn; changing the selected tab does not
reattribute requests. Remote/ACP transports that do not pass through this local
backend boundary do not fabricate captures.

The shared retention/comparison implementation is `internal/core/wirehistory`:
at most 16 conversations, 64 calls per conversation, 256 messages per call and
16 KiB per retained field. Hashes cover full fields before truncation. Records
are process-local, not restored from disk. The cumulative tool-enabled **call**
count is not the number of user turns: a tool loop can make several calls.

The comparison reports changed system/tool declarations and the first changed
message, including role changes. An unchanged prefix is only a cache heuristic,
not evidence of an upstream cache hit; provider envelopes, tokenization and cache
policy are outside this projection. **Requests** remains the raw HTTP capture.

### Payload counts and client activity

Prompt is a **current host-side prompt/history projection**, not a reconstruction
of a recorded HTTP request. Backend envelopes and provider-specific role
mapping can differ; Requests is the source for captured HTTP bodies. `/debug wire` and `/logs wire`
now open the separate **Wire** history; `/debug prompt`, `payload` and `next`
continue to open the projection.

Prompt separates **host/history message count** (the current transcript) from
**Responses input[]** (the latest completed exchange retained by wirelog).
The latter is counted by the Responses request builder from the exact input
slice being serialized: total items, `message`, `function_call`, and
`function_call_output`. It is carried as immutable request-context metadata
through HTTP retries and recording, never reconstructed from the bounded
request-body copy. A capped body therefore does not truncate these counts.
The latest record is completion order, not request-start order; its process
ring is not conversation-filtered. A missing or non-Responses record says
unavailable instead of borrowing an older Responses count.

Summary and Context show **client observed** activity with separate windows:

- User input records and stored model reply records come from the current
  `convstore.BuildSteps` trajectory (loaded records plus in-memory additions).
  Reply records are not all model generations: tool-only generations without
  a stored model-response record are excluded. Loaded/summarized records can
  remain present after compaction; these are not an active-window budget.
- HTTP request and failure counts cover completed exchanges **retained in the
  current-process wirelog ring**, including recorded retries and other
  conversations/subagents. Older records can be evicted or cleared; in-flight
  exchanges are not yet recorded. Failures mean an HTTP status >= 400 or a
  transport/read error; an error payload inside HTTP 200 is not relabeled an
  HTTP failure.
- Usage metadata and response-body diagnostics are **provider-reported**,
  distinct from serializer counts and client observations. Requests' reader
  preserves the upstream diagnostic rather than deriving a server-turn count
  from its text.

No client metric is a provider's "100 turns" progress bar or remaining quota.
These diagnostics do not trigger compaction, switch models, change retries,
or mutate conversation history.

```
Pigasus CLI   Summary    Logs    Prompt    Trajectory    Requests    Context   (←/→ or tab to cycle)

└ Prompt  ·  pigasus  ·  Gemini 3.8 Flash (High)
   current host prompt projection · not the actual HTTP request; Requests: captured HTTP
   host/history message count: 3 (client observed)
   Responses input[]: unavailable (no completed exchange retained)
   total    17.2 KB   5.9 K tok
   host-side sizes

> ▾ systemInstruction        3     5 KB   1.7 K tok
    <identity>                    900 B     300 tok
    <guidelines>                 2.9 KB     1 K tok
    <skills>                     1.2 KB     400 tok
  ▾ tools                    3   3.8 KB   1.3 K tok
    run_command                  2.1 KB     700 tok
    grep_search                  1.2 KB     400 tok
    read_file                     600 B     200 tok
  ▾ contents                 3   8.4 KB   2.9 K tok
  ▾ #1   user   envelope          400 B     139 tok
    #2   model  tool_call          200 B      69 tok
  ▾ #3   tool   response         7.8 KB   2.7 K tok
       line of output
  (1–12 of 14 lines)   L1/12
  enter open/read  ·  v read full  ·  esc close  ·  s size/order  ·  o expand  ·  p collapse  ·  tab next view
```

Members default to request order, so messages stay in conversation sequence
(`#1`, `#2`, `#3`) regardless of their sizes. The `s` key switches all three
groups to size order (largest first); pressing it again restores request order.

| view | answers | source of the numbers |
|---|---|---|
| **Summary** | is anything wrong, at a glance | every other view's facts, brought onto one screen; nothing of its own |
| **Logs** | what the session's log file says | `clilog.ResolveReadablePath` + `clilog.Tail` (reference's own `/logs`) |
| **Prompt** | why this turn costs more than the last one | `agyprompt.SectionTokenCount`, `cloudcode.WireToolsJSON`, `backend.UserContentTokenCount` |
| **Trajectory** | what the session actually did, folded by turn | `convstore.BuildSteps` |
| **Requests** | what this session put on the wire, and what came back | `wirelog.Shared()` — the recorder installed into every backend client |
| **Context** | how big the context really is, and how full the window really is | the provider's usage metadata + `wirelog.Shared()` + `modelctx` |
| **Wire** | what this conversation actually passed to the backend, call by call | `wirehistory.Shared()` populated by `wirecapture.Wrap` at the backend request boundary |

| file | what it is |
|---|---|
| `internal/ui/views/debugpanel/tabs.go` | the seven views, their labels, `Next`/`Prev`, and the name→view resolution for `/debug wire` |
| `internal/ui/views/debugpanel/summaryview.go` | the landing index: the six sections, and the jump rows that name another view |
| `internal/core/compaction/history.go` | the compaction history: one event per compaction, recorded where the frame is consumed |
| `internal/ui/views/debugpanel/inspect.go` | the frame: `layoutFor`, the one window arithmetic, the keys, the clicks, the wheel, and each view's per-frame seam read |
| `internal/ui/views/debugpanel/foldlist.go` | the fold tree the Prompt and Trajectory views share: fold state, cursor, window, copy |
| `internal/ui/views/debugpanel/wireview.go` | the Prompt view's rows: three groups, a shared name column, the caveat |
| `internal/ui/views/debugpanel/trajectoryview.go` | the Trajectory view's rows: turns, steps, the cold-body note |
| `internal/ui/views/debugpanel/panel.go` | the Logs view itself: `LoadState`, `Document`, `HeaderLines` (shared with the inline frame) |
| `internal/ui/views/debugpanel/requestsview.go` | the Requests view: the table, the session summary, and the reader's body |
| `internal/ui/views/debugpanel/contextview.go` | the Context view: the measures, the provenance of each, the cache split, the bar, and the compaction history |
| `internal/core/wirelog/streambody.go` | the response-body tee: records a stream while the caller reads it, and stamps the duration at its end |
| `internal/ui/views/debugpanel/reader.go` | the second level: a row's full body, its format, and the scroll that stays in the frame |
| `internal/ui/views/debugpanel/pretty.go` | the two structured renderings (indented JSON, YAML) and their order-preserving walk |
| `internal/tui/panel_seams_context_views.go` | the host's facts for Prompt and Trajectory: the sizes and the steps |
| `internal/tui/panel_seams_reader.go` | the host's half of the reader: row ID → `Body`, and the group table |
| `internal/tui/panel_seams_context.go` | `debugPanel()` — the seams, `debugPanelHeight()`, and `debugContextState()` |

### The Requests view — what replaced the capture habit

The tree already had one way to read a request body: run the reference binary
behind `internal/infra/agyproxy` and read the JSON it captures. That answers
"what does the *reference* send", and it is the wrong tool for "what did
*this* session send" — it needs a second process, it only sees traffic routed
through the proxy, and its records are files on disk (14 GiB of them on one
machine, each carrying a live OAuth token).

`internal/core/wirelog` records the exchanges the CLI itself performs. The
seam is the transport, not the clients: every backend this tree builds ends up
with an `*http.Client` whose `Transport` is unset, so one `http.RoundTripper`
covers the official backend, the configured gateway and every failover target
between them — and a backend added later is recorded without knowing the
package exists. The TUI's shared model/backend resolver calls
`backendselect.EnableRecording()` before constructing a client, so both
standalone sessions and embedded terminal-workbench tabs are recorded.

```
└ Requests  ·  3 exchange(s)  ·  1 failed  ·  1 slow  ·  avg 1.32 s
   cloudcode-pa.googleapis.com ×2  ·  gateway.example ×1

>   #12 POST  200  /v1internal:streamGenerateContent     850 ms   14.1 KB
    #11 POST  503  /v1internal:streamGenerateContent     3.00 s   14.1 KB
    #10 POST  ERR  gateway.example/v1/chat/completions    120 ms    900 B
```

The endpoint column drops the host when the session talked to exactly one: a
single-host session would otherwise repeat the same name on every row and
lose the path it is there to show. On a failover session the host comes back,
because it is then the column that explains the difference.

| property | decision | why |
|---|---|---|
| storage | in memory, ring of 500 | evidence is only useful while the session is live; no directory to prune, no token on disk, and the store cannot grow past its ceiling |
| body cap | 128 KiB per side, with a note | a request is tens of KiB, a streamed response can be megabytes; the note stops a half-JSON looking like the model's fault |
| credentials | redacted before the record is built | a diagnostics surface with a copy button must not hold a bearer; `authorization`/`cookie`/`x-api-key` are replaced whole, and the body goes through `clilog.Sanitize` |
| failure | never fails a request | the recorder recovers from its own panic and drops a record rather than the turn |
| analysis | host, method, path, status, duration, size, time-to-first-byte | the columns are what a failing turn raises; the body is the reader's (Enter) |

Two of those decisions cost more than the table says, and both were caught by
running the binary rather than by the unit tests:

- **The response body is teed, not buffered.** The first implementation read
  `resp.Body` to EOF inside `RoundTrip` and handed the caller a fresh reader
  over the bytes. Every unit test passed — the caller got its whole body, the
  record held it, the sizes matched — and streaming was gone: the answer
  appeared all at once, four and a half seconds after the request, because the
  renderer cannot draw a frame the recorder has not finished buffering.
  `wirelog/streambody.go` records through the caller's own `Read` instead, and
  `streambody_test.go` pins it from the caller's side: a gated body whose first
  chunk must reach the caller while the last has not been written yet.
- **`TTFB` is separate from `Duration`.** `RoundTrip` returns when the headers
  do, so the elapsed time there is the time to first byte, and the stream's end
  is stamped by the recording body. The header's `slow` count uses `TTFB`, not
  `Duration`: a nine-second answer that started in 200 ms is a long answer, not
  a hung endpoint, and only the second is worth flagging.

### The cap never touches the wire

The body cap is a **record's** limit, not a request's. That distinction was
learned the hard way: the first implementation read the request body through
the cap and put the capped bytes back on the request, which left the request
carrying its original `Content-Length` with a shorter body. net/http refuses
to send that at all —

```
http: ContentLength=204838 with Body length 131073
```

— so every turn whose prompt exceeded 128 KiB failed outright, and the
recorder had broken the thing it was only supposed to observe. A long
conversation crosses 128 KiB routinely (100 K tokens is roughly 300 KB), so
this was not an edge case.

Two things keep it from coming back:

- **The replay reader is preferred.** Every backend in this tree builds its
  request from a `bytes.Reader`, so `req.GetBody` is set; the recorder reads
  *that* copy and never touches the body the transport will send. The
  common path cannot corrupt a request even in principle, and
  `TestTheRecorderDoesNotTouchABodyItCanReplay` asserts `req.Body` is the
  same object after the round trip.
- **The fallback reads whole.** A request built some other way is read in
  full and restored in full — never through the cap. `ReadAllCapped` was
  deleted rather than fixed: its only caller was the bug, and a helper whose
  purpose is to produce a short body from a long one will eventually be used
  to produce a short *request*.

The same defect had a quieter twin in the truncation note. `capBody` printed
`len(buffered)`, and a capped read is always `MaxBodyBytes+1` bytes — so the
note said "the exchange carried 131073 bytes" for a request of any size
above the cap, and a two-megabyte prompt was reported as a 128 KiB one. The
note is the one number in the record a reader trusts most, so it now prints
`Captured.Total` (the bytes the exchange really carried), and
`TestTheTruncationNoteNamesTheRealSize` fails if it goes back to the kept
length.

A Requests row is a **leaf**, unlike a Prompt or Trajectory row: it carries no
inline detail, so Enter opens the reader on the first press. The other two
views need two keys (`enter` folds, `v` reads past the fold) because their
folded body is already on screen; here it is not, and a second key between the
user and the exchange the legend promises would be a lie.

The reader's body is built from the record itself, not fetched through a seam:
the store already holds the text, and a second read would be the same bytes
with a round trip between them. Headers and bodies are separate reader parts
rather than one block with a blank line between them — the reader offers `t`
for a part that parses as JSON, and a block that opens with `POST /v1internal…`
parses as nothing, so a combined block silently costs the format key the one
body in this panel big enough to need it.

### An oversized body keeps both ends, because the ends are what you read

A streamed response routinely exceeds the 128 KiB cap, and the first
implementation kept only the first 128 KiB. That is the wrong end of a stream:
`finish_reason`, `usageMetadata` and a trailing error frame are all in the
last few hundred bytes, which meant the one thing a reader opens the record
for — how did the turn end — was the thing the cap cut off.

The record now keeps **96 KiB of head and 32 KiB of tail**, joined by a note
that names the omitted count, the retained split and the real total:

```
… [203726 bytes truncated by wirelog: retained 98304 head + 32768 tail out
of 334798 total (the exchange carried 334798)] …
```

The same two ends are what the usage scan reads: `wirelog.ExtractUsage` looks
in the trailing 64 KiB, so a capped stream still yields its token counts and
`TestCaptureLiftsUsageFromAFramedResponse` fails if the tail is lost.

### Token usage rides on the exchange it belongs to

A usage count is the only number in the record the *provider* stated rather
than this process measured, and it is only useful next to the bytes that
produced it. So `Record` carries `PromptTokens` / `CompletionTokens` /
`TotalTokens`, lifted from the response body at capture time, and the reader
prints them with the ratio that makes them diagnostic:

```
   7      tokens      26000 prompt · 31 completion · 26031 total
   8      ratio       1.28 B/prompt token (byte-lean: a JSON wrapper's overhead)
```

The ratio is bytes sent over prompt tokens. Its purpose is the outlier — a
gateway that rewrote the prompt, or an endpoint charging for tokens it was not
sent — so the label says which side of the band the value fell on. It must
never name a band the value is outside of: the first version printed
`1.3 B/prompt token (normal ~3.0-4.0)`, a contradiction on one line, and
`TestTheRatioNeverContradictsItsOwnLabel` pins every edge.

The band is wide (2–6 B/token) because the ratio moves with the dialect:
CloudCode's JSON wrapper spends bytes on a project id, a request id and
escaped braces, so a real CloudCode exchange reads around 1.3, while a bare
Gemini REST call is near the ~3.5 a tokeniser averages. A "normal" band
narrower than the dialects would flag every healthy request.

### Active accounting and historical cache diagnostics

`/context` walks the host's active categories and sums them. `/logs` Context
now shares that total for its headline, while its `last turn`, cache and wire
rows retain the provider report and recorded bytes. Before those counts were
separated, prompt caching could make the panels appear to disagree by a factor
of six — 40.7k against 4.4k — with no explanation, because the transports were
dropping the cache counters.

The reconciliation is one field. `backend.ChunkMeta.CachedTokens` carries the
part of the prompt the provider served from its own cache, and it is parsed
from all three dialects:

| dialect | where the count lives | is it inside the prompt total? |
|---|---|---|
| [OI] | `usage.prompt_tokens_details.cached_tokens` | yes |
| DeepSeek | `usage.prompt_cache_hit_tokens` | yes |
| Anthropic | `usage.cache_read_input_tokens` | **no** — add it |

Anthropic is the one that needs arithmetic rather than a field read:
`input_tokens` counts only the uncached prompt, so occupancy is
`input + cache_read + cache_creation`. `models.AnthropicInputTokens` is that
sum, and both the native provider and the gateway's Anthropic dialect call it
— two copies would drift the moment one gained a counter the other did not.

`TestOIUsageCarriesCachedTokens` drives a real SSE body through the transport
rather than calling the mapping directly: the defect was a field missing from
the mapping, and a test that called the mapping would still pass if the
reader stopped calling it.

### `/context` reports what it measured, and nothing else

Every category used to fall back to a built-in constant — 13500 for System
messages, 10200 for Skills, and four more — whenever the measurement came
back empty, with a dim SGR span to mark it "estimated". The flag made the row
honest and left the *total* mostly invention: a fresh two-message session
reported 40.7k of context, 13.5k of which was one constant.

The constants are gone. A category that consumes nothing is not a row (the
reference's own visibility rule), and the total is the sum of the rows a
reader can see. `TestContextTotalIsTheSumOfItsRows` pins that, and
`TestNoCategoryIsFabricated` fails if a constant comes back.

Removing them also removed the last writer of the six `*Estimated` flags, so
the `~`/dim-span render path became a capability the UI claimed and could not
deliver. It is gone with them.

### The footer measures what the prompt charges

`/context`'s "Skill files" section used to walk the skill directories and
report each `SKILL.md` file's *size*, while the "Skills" row above it measured
the `<skills>` section the prompt actually renders — one
`- name (path): description` line per skill. The panel could report 2.8k in
the row and 10.9k in the footer for the same skills, and both were "right"
about different things.

Both now share `agyprompt.SkillListEntryTokens`: the footer measures the list
entry, which is what the prompt carries. A skill's body is not in the request
until the model reads it, and when it does, that read is a tool result and the
"Tool calls" row counts it. "Knowledge files" got the same treatment via
`agyprompt.RuleFileTokens`, which measures an inlined rule's framed body or a
model_decision rule's pointer line.

### The estimator is calibrated, and says so

`internal/core/tokenfmt`'s `TokenReconciler` was written, unit-tested and then
never wired, so every bytes-per-token estimate stayed at the reference's flat
divisor of 3 with no record of how far off it was. It is wired now, and the
cache work is what made it correct: it calibrates from `charCount /
reportedInput`, and calibrating against the *billed* prompt for a cache-heavy
session would have taught the estimator to run at ~19 bytes per token.
`tokenfmt.Observe` takes occupancy, not billing. Its bytes and token count
must come from the **same recorded exchange**. A tool-using turn can sum many
model calls: pairing its cumulative prompt tokens with just the last request's
bytes corrupts calibration. Exchanges without parsed usage do not supply a
sample. Anthropic input includes cache-read and cache-creation tokens; OpenAI
prompt counts already include cache reads and must not add them twice.

The Context view's `estimate` row prints the divisor actually in use rather
than the constant, because a row that says `÷ 3` while the arithmetic used 2.4
quotes a number nothing computed.

### Two copy keys, and the redaction is the feature

| key | what lands on the clipboard |
|---|---|
| `c` | a reproducible `curl` command for the exchange |
| `C` | a markdown report with both bodies in `<details>` blocks |
| `y` | the selected row, as text |

`C` is billed as *issue-ready*, which is what makes the redaction load-bearing
rather than defensive: the snippet exists to be pasted into a public tracker.
Both exporters redact for themselves instead of trusting that the record was
sanitised upstream — a copy helper cannot check its caller, and "the caller
was supposed to have sanitised this" is not a property a clipboard write can
assert.

That rule found a real leak. `Redact` is `clilog.Sanitize`, a set of patterns
over a *log line*, and it redacts a query parameter only when the value looks
like a key it knows (`AIza…`, `sk-…`, a long bearer). A URL is a structure,
not a line, and it says which parameter is a credential in the parameter's
name:

```
?key=<redacted>            the CloudCode endpoint's API key
?access_token=<redacted>   an OAuth grant
```

The pattern path missed `?access_token=xyz` outright — nothing that short
matches — and would have kept it in the record and in a `c`-copied curl
command. `wirelog.RedactURL` parses the query and replaces a parameter whose
*name* is on the credential list, whatever its value looks like; every other
parameter keeps its value, sanitised. The transport uses it too, so the record
is clean at the source and the exporters are a second line rather than the
only one.

### Compaction is recorded once, where every backend passes

The history answers "why did my context shrink, and when" — the action that
most changes how a long session feels, and the one the transcript's stats rows
cannot date. `internal/core/compaction/history.go` holds one `Event` per
compaction: reason, tokens before and after, steps summarised, duration, the
summary text.

The record point is the `KindCompact` frame's consumer (`turnCollector`), not
the engine's checkpoint policy. Both run in a local turn, and recording at
both put one compaction in the history twice — a history that says "2 runs"
for one is worse than no history, because the reader cannot tell which number
lies. A remote backend has no local policy to fire, so the engine was also the
*incomplete* choice: the frame is the one place every backend passes.

`TestOneCompactionIsOneHistoryEntry` records a frame, then renders the same
compaction through the handler, and fails if the count reaches two.

### The Context view — active usage and historical measurements

`/context` supplies the category breakdown; `/logs` → Context shares its
current active token total and published window. Both use the same compaction
boundary, excluding historical checkpoint buffers and compacted tool steps.
The Context view additionally shows the provider's completed-turn totals and
measured bytes from the latest retained exchange. These historical diagnostics need not describe the
current active conversation after compaction.

The active headline is explicitly marked `local estimate` (or `estimated after
compaction` in the header). The separate `last turn` row retains the original
provider report rather than relabelling an estimate as reported usage:

```
└ Context  ·  Gemini 3.8 Flash (High)  ·  100 K / 256 K tokens  ·  39.1%  ·  local estimate
   █████████████░░░░░░░░░░░░░░░░░░░

> ▸ context       100 K / 256 K  ·  39.1%    local estimate
  ▸ last turn     100 K in ·   1.2 K out · turn total    reported
  ▸ wire          32.1 KB sent ·   332 B received    measured
  ▸ estimate      32.1 KB ÷ 3 = 11 K ·   11 K vs 100 K reported  (+811.6%)    derived
  ▸ window        256 K  ·  auto-compact at the server's default    configured
  ▸ session       100 K in ·   1.2 K out ·   billed across every turn    reported
  ▸ conversation  2 message(s)    measured
  ▸ compactions   none recorded in this session    measured
```

The right-hand column is the design, not decoration. Different kinds of number
meet in this table and they are not interchangeable:

| source | what it means | where it comes from |
|---|---|---|
| `local estimate` | active category accounting | the same `contextUsageState` used by `/context` |
| `reported` | the provider said so | the response's usage metadata, already mapped onto one `backend.ChunkMeta` by the transports |
| `measured` | this process counted it | `wirelog` (bytes on the socket), `sessionState.messageCount()` |
| `derived` | arithmetic on the two above | the percentage, the estimator's drift |
| `configured` | the catalogue or the environment said so | `modelctx.ContextWindowFor`, `modelctx.AutoCompactWindow` |

A table that printed them in one column would invite reading a derived
percentage as a measurement and an estimate as a fact. So each row ends with
the word that says which kind it is, and Enter opens a paragraph on the
mechanism rather than a restatement of the number.

The Summary occupancy row uses the same active count, percentage and bar
renderer as Context. `last turn` is explicitly a **turn total**, potentially
summing multiple model requests, and is not divided by the context window.
Session totals remain billing diagnostics. A turn's 2.4 M input tokens can be
valid cumulative usage without implying 2.4 M tokens of simultaneous context.

Four decisions carry the view:

- **Active usage is shared with `/context`.** `contextUsageState` supplies
  the category sum, window and auto-compaction threshold to both views without
  collecting `/context`'s file footer on every debug repaint. Provider reports
  remain unchanged in `last turn`, cache and session rows. The active value is
  never labelled provider-reported, including after a subsequent turn.
- **Missing is not zero.** A host that supplies no active accounting falls
  back to a single recorded exchange's prompt; if neither exists the headline
  prints a dash and draws no fill. Turn totals are never an occupancy fallback.
  An explicitly accounted zero is rendered as zero.
- **The wire-byte estimator measures its own error.** Its `estimate` row
  compares bytes/divisor to the provider count **from that same exchange**, not
  to turn totals or the active local estimate.
  `TestTheEstimateRowMeasuresItsOwnError` pins that it is never printed without
  the comparison.
- **The bar is painted from the percentage the row prints**, so a bar that
  disagreed with its own number is impossible. An unknown window draws no
  bar at all rather than a wrong one.

Two implementation notes that cost a debug cycle each:

- **The seam is read every frame, not memoised by generation.** Two of the
  numbers come from the recorder (written on a transport goroutine) and one
  from the token store (written from the stream loop), and neither goes
  through the host's update loop that bumps the panel's generation. A
  generation-keyed memo froze the occupancy at whatever it was when
  something else last moved — the exact number the user opened the view to
  watch. `TestTheViewIsLive` moves the store between two draws with no key
  and no `Invalidate`, and fails if the row does not follow.
- **The rows are leaves.** A `Detail` makes a row foldable, and a foldable
  row eats the first Enter. The Requests view shipped that bug once — its
  legend said "enter read" while Enter unfolded a summary repeating the
  columns beside it — so Context rows carry no `Detail` and
  `TestEnterReadsOnTheFirstPress` asserts it for both.

### The interaction model

The keys are one set per view, plus the chrome keys that mean the same
thing everywhere. A hint that names a key the panel ignores is worse than
no hint, so the legend and the handler are written together.

| key | Logs | Prompt / Trajectory | Requests |
|---|---|---|---|
| `tab` / `shift+tab` / `←` / `→` | next / previous view | same | same |
| `1`–`6` | jump to Summary / Logs / Prompt / Trajectory / Requests / Context | same | same |
| `↑`/`↓` (`k`/`j`) | scroll one row | move the cursor one row | move the cursor one row |
| `pgup`/`pgdn` | page, one row short so the fold stays visible | page the *cursor*, not the window | same as Prompt |
| `ctrl+u`/`ctrl+d` (`u`/`d`) | half-page | — (the list classifier has no half-page) | — |
| `g` / `G` | top / end (end re-arms the tail) | first / last row | first / last row |
| `enter` | — | fold the row; read it when it has nothing to fold; load a cold body (Trajectory) | read the exchange (rows are leaves); in Context, read the row's provenance |
| `enter` (Context) | — | — | read the row's provenance (rows are leaves) |
| `v` | — | read the cursor's row in full, whatever its fold state | same as `enter` |
| `o` / `p` | — | expand all / collapse all | — (nothing folds) |
| `s` | — | size order ↔ request order (Prompt only) | — |
| `y` | — | copy the row, escapes stripped | same |
| `f` | toggle auto-tail | — | — |
| `esc` / `q` | close the panel | same (backs out of the reader first) | same |

The Logs view navigates differently on purpose. It moves a **window** over a
document whose cursor has no meaning; the other three move a **cursor** and
let `windowLines` follow it, because a user who steps onto a row expects to
see it. That is also why the footer's second cell says `L1/12` there and
nothing here.

The legend's entries are ordered most- to least-important, because a
narrow terminal drops them from the tail: `esc close` sits third and
`tab next view` last, since leaving the surface has to survive a split
pane and cycling to the next view does not.

Mouse: a click on the bar switches view, a click on a row puts the cursor
there and folds it, the wheel scrolls the visible view. Every other cell
belongs to the host's drag-selection. A wheel-selected window can contain
only a step's detail lines: repainting keeps that window instead of snapping
back to its owner's heading. Cursor navigation and folding resume following
the selected row; pressing a detail line for a drag preserves the window.

Five things that are easy to get wrong:

- **The frame is exactly `height` rows, always.** The host clips the frame
  to the terminal from the top, so a frame one row too tall loses its own
  first row — the view bar. `layoutFor` therefore subtracts
  `frameChrome` (bar, its blank, the blank under the heading, the counter
  and the legend) *and* the heading's own rows, which vary per view and
  are recorded per draw.
- **The window is computed once.** `layoutFor` is the only arithmetic; the
  render clips with it, the keys clamp against it, and a click is mapped
  through the same indices. The `/context` scroll bug — a render that
  reserved one budget and a key handler that clamped against another — is
  the failure this shape exists to prevent.
- **A click is three coordinate systems, not one.** Frame row → window
  offset → display line → selectable row. The body does not start at frame
  row 0 and it shows the list from its window, so `idx := l.window + row -
  start`; subtracting only `start` indexes the unscrolled list, and a click
  after a scroll folds the wrong branch *silently*, because it folds
  something.
- **The heading's height is recorded, not recomputed.** It comes from the
  host's facts, and asking again during a click could describe a frame that
  is not on screen.
- **Every row is clipped to the width, once, in `Lines()`.** Embedded line
  breaks, carriage returns and tabs are flattened before measurement, so one
  frame entry is one physical terminal row. Full bodies retain their line
  breaks in the reader's scrollable document. The host does not clip
  horizontally, so a row one column too wide wraps and pushes the
  frame down by one. `ansi.Truncate` cuts at a cell boundary and closes the
  escapes; a rune count would cut a styled row mid-sequence and leave the
  colour on for everything below.

### Degrading on a narrow terminal

A 40-column pane is a legitimate terminal, and the surface has three things
that can be too wide: the bar's labels, the bar's cycle hint, and the
legend. Each degrades in a different way, in order of what the user needs.

| thing | rule | why not truncation |
|---|---|---|
| the bar's labels | never cut | `TabBarWidth` → `tuilib.RenderTabBarTabsSpansWidth` drops the hint *before* anything is written, so the spans it reports are the spans of the line it returns |
| a half-visible label | not reported as clickable | `TabBarWidth` drops a span whose `End` is past the width: a click on half a word should not switch to a view whose name cannot be read |
| the legend | drop whole entries from the end | `legendRow` splits on `"  ·  "` and stops at the first entry that does not fit — `esc c…` names no key, and a hint that names no key is worse than a shorter hint that names four real ones |

The tab bar itself is `tuilib`'s, the same one `/help` draws: bold,
underlined and accented for the active label, separator grey for the
others. The surface's earlier bar was hand-rolled here and closed the
active label with a foreground-only reset, which let the bold and the
underline bleed into the rest of the row.

### The Prompt view's one table

The three groups — the system instruction's sections, the tool
declarations, the conversation's messages — are **one table of
measurements**, so all three share one name column:

- `wireNameWidth` measures over the whole view, group names included, so
  a heading's own numbers sit in the same columns as its members'. A group
  computing its own width is what put `tools  3  3.8 KB` three columns left
  of `run_command  2.1 KB`.
- Both numeric columns are **right-aligned**, so it is the *end* of each
  figure that has to agree: `900 B` and `2.9 KB` start at different columns
  and end at the same one, by design.
- `FoldRow.Flat` renders a member at the list's left edge even though it is
  a child. Indenting the members under their group moves their numbers two
  columns right, and a numeric column with a step in it reads as two
  unrelated lists. The tree's indentation is the right vocabulary for the
  Trajectory's hierarchy and the wrong one for a table.
- A group with no members says `(empty)`, not the shape of a measurement:
  `0 B  - tok` is what an unmeasured value looks like, and there is nothing
  there to have measured.

The sizes are **host-side** and the heading's `Note` says so: the backend
adds its own request envelope (`thinkingConfig`, `executionModel`, the
labels) that this view cannot see. Claiming byte-exactness here would be
the same class of dishonesty as naming a model the endpoint is not serving.

### The Trajectory view's folding and hydration

- **Turns open by default; steps stay folded.** The first frame is the
  outline. A flat step list (no `TurnsList`) stays wholly folded.
- **A folded step says so once.** `(summarized)` marks a step a checkpoint
  already replaced: it is no longer in the context window, and saying so is
  the point of the view.
- **A cold step is a load, not a fold.** Its `Detail` is the note that
  stands in for a body the host has not read — `cold · 2.8 KB on disk ·
  enter to load` — and that note is on screen from the first frame, so a
  fold could hide it and make a cold row indistinguishable from an empty
  one. `enter` calls the host's `Hydrate(index)`; `hydrated` remembers the
  request, so a second `enter` does not queue a second read. The answer
  arrives as `contextHydrateMsg`, and **it must have a handler**: before
  `updateContextHydrateMsg` existed the read ran, the answer was dropped
  on the floor, and the row kept saying `body not in memory` forever — the
  key was claimed and nothing visible happened, which is the worst of the
  three possible outcomes. `TestHydrateAnswerFoldsIntoTheRow` fails on
  that older shape.
- **Every count is pluralised by `countLabel`.** The heading never prints
  `1 checkpoint(s)` — the parenthesised hedge is what makes a reader
  distrust the numbers next to it.

### The reader — the second level

The lists carry **excerpts**: a message's first line (160 cells), a step's
first twelve lines, a section's byte count. Those clips are right for an
outline — a 40 KB tool result must not make the list unreadable — and
wrong for "show me what this actually says". So the reader is a second
level, not a taller first one: `v` (or `enter` on a row with nothing to
fold) pulls the body on demand from the host.

```
Pigasus CLI   Logs    Prompt    Trajectory    Requests    Context   (←/→ or tab to cycle)

└ traj/3 · tool  ·  raw
   tool run_command · tool call

         args
>   1      {
    2        "CommandLine": "go build ./...",
    3        "Cwd": "/tmp/x"
    4      }

         result
    5      ok
    6      second line

  [0%  L1  1-9/9]
  ↑/↓ line  ·  esc close  ·  g/G top/end  ·  t format  ·  y copy
```

**The body is a numbered document, in `/artifact`'s shape.** The reader is
a *line-cursor* viewer, not a scrolling one: the number in the gutter is
the line's position in the body it came from, `>` marks the line the keys
act on, and the counter under the window reports that line as `L<n>` rather
than an offset. The shape is deliberately the same one `/artifact` draws
(`internal/ui/foundations/viewer`), because two viewers of a line-numbered
body drifting apart is how the two surfaces stop agreeing about which line
the user is on.

Which rows are numbered is a rule, not a detail: **only the body's own text
lines.** A part's label (`args`, `result`) and the blank between parts are
the reader's furniture — numbering them would make every number below them
off by the count of labels above it, which is the one thing a line number
must never be. The cursor is clamped to the numbered lines for the same
reason, so it cannot rest on a label and print `L0`.

A label sits **one level out from the text it names** — two cells left of
the body's margin, not right. It sat right of it for a round because the
furniture branch trimmed the *body's* indent from a row indented by the
*label's*: the trim found nothing to remove, so the label kept its own two
spaces on top of the gutter and landed two cells past its own body. Page
102's frame is what made it visible; `TestReaderLabelSitsLeftOfItsBody`
is what keeps it fixed.

**Keys move the cursor; the wheel moves the window.** They are two
gestures and the reader keeps them apart, the way `/artifact` does. A
mouse wheel is a viewport gesture — it drags the cursor into view rather
than leaving it behind off-screen — while `j`/`k`/`↑`/`↓` move one line
and leave the window alone until the cursor reaches its edge. That split
is also what makes the wheel feel like the transcript's: the transcript
scrolls its viewport, and a panel that scrolled its *cursor* on the wheel
was the reason the two surfaces felt different.

**Enter stays in the originating tab.** In Requests it opens the captured
exchange reader; Esc returns to the Requests list, not Summary. The reader
keeps that tab highlighted, including while changing JSON presentation.
While the reader is open, unbound keys (including repeated Enter) are consumed
rather than reaching the composer or the list below it.

**The body comes from the host, not from the row.** `Seams.Read(id)` is a
command, so a cold step's database read happens off the update loop; the
answer is a `ReaderMsg` the host routes back. `ApplyReader` accepts it
only when `msg.ID == readPending` — an answer for a row the user has
already left would otherwise replace what they are reading. A host seam
that answers `nil` clears the pending ID rather than wedging the row.

**`esc` and `q` back out one level.** The reader was opened from the
list, so closing it must land on the list with its folds and cursor
intact; a key that closed the whole surface from here would lose the
position the user had been reading through. The bar stays painted above
the reader, so a click on a label leaves the body *and* switches view.

**`p` toggles pretty JSON; `t` cycles raw → JSON → YAML.** The reader
opens Requests and individual Prompt tool declarations on indented JSON when
any body part is valid JSON; other readers start on raw text. The `p pretty`
hint stays ahead of secondary
navigation keys so it is visible in a narrow terminal. The content never changes.
A part is reformatted only
if it parses as a top-level JSON object or array — a bare scalar like
`1480000` is valid JSON and offering to "pretty" it would put a format key
on the reader that changes nothing. A part the format cannot take is shown
unchanged, and its label omits the format name, which is how a reader
tells a converted block from one the format could not touch.

Both renderings **preserve the document's key order**, because a tool's
arguments are evidence in the order the model wrote them:

| format | how order survives |
|---|---|
| `json` | `encoding/json`'s `Indent`, which only inserts whitespace into the source bytes |
| `yaml` | a token walk into a `yaml.Node`, whose `Content` is document order |

`yaml.v3`'s `Marshal` of a `map[string]any` sorts keys, so the walk exists
to avoid ever building that map. JSON scalars carry an explicit `!!str` /
`!!int` / `!!float` / `!!bool` / `!!null` tag, without which the string
`"true"` would print as the boolean `true`.

**Copy takes the document, not the wrap.** `y` hands over the body in the
format on screen, unwrapped: a paste of the reader's line breaks would
corrupt any document pasted back into a file.

**Wrapping, not clipping.** The reader exists to show text the list could
not, so `wrapBody` wraps long lines and expands tabs to the next stop
(the terminal's own tab stops are not this package's to know). Each line's
right edge is trimmed, because a wrap usually breaks after a space and a
trailing blank is invisible to a reader and becomes part of whatever a
selection copies.

`readerMaxLines` (4000) bounds the layout, and past it the reader says how
much it left out and that `y` still copies the whole body — a bound is
honest only when it is announced.

The host resolves the panel's own row IDs
(`wire/system/<tag>`, `wire/tools/<name>`, `wire/msg/<n>`, the three group
IDs, `traj/turn/<n>`, `traj/<idx>`). Reading the IDs rather than keeping a
second index is what keeps the body and the row from disagreeing. A group
heading is readable too, and its body is its members written out as a
table.

### Why `/context` has no tabs

`/context` is the reference's own **single view**: a usage breakdown with
an inline percentage, drawn inline (see `internal/ui/views/contextpanel`).
Giving it tabs made it the only panel in the tree whose bar was not
`tuilib`'s, and it put two views there that answer a different question
than the one `/context` asks. The reference's `/context` is byte-exact
again and this surface owns the two extra views.

### The pins

The surface's geometry is pinned by behaviour rather than by a golden
frame, because the frame carries the host's facts and a golden would pin
them too:

| test | pins |
|---|---|
| `TestFrameNeverExceedsTheWidth` | every row of every view fits at 40/60/80/100/120 columns |
| `TestTabBarDropsTheHintBeforeALabel` | the hint goes before a label, and every painted label is clickable |
| `TestLegendDropsWholeEntries` | the legend loses whole entries, never a fragment |
| `TestWireColumnsAlignAcrossGroups` | the two numeric columns end at one cell down the whole view |
| `TestClickAfterScrollHitsTheDrawnRow` | a click after a scroll selects the row drawn there |
| `TestTrajectoryHeadingPluralises` | no `(s)` hedge, and `1 turn` not `1 turns` |
| `TestQClosesLikeEsc` | `q` closes in all three views, not just `esc` |
| `TestEmptyGroupsSayEmpty` | an empty group says `(empty)`, not `- tok` |
| `TestSurfaceFrameFitsTheHeight` | the frame is exactly as tall as the terminal gives it |
| `TestReaderOpensTheCursorRow` | `v` asks for the row the cursor is on, by that row's ID |
| `TestReaderEnterReadsAnUnfoldableRow` | `enter` reads a row with nothing to fold instead of doing nothing |
| `TestReaderEscBacksOutOneLevel` | `esc`/`q` close the reader, not the panel, keeping view and cursor |
| `TestReaderStaleAnswerIsDropped` | an answer for a row nobody asked about cannot replace the open body |
| `TestReaderFormatsChangeTheTextNotTheContent` | `t` reformats; raw ↔ json ↔ yaml round-trips |
| `TestReaderKeepsTheDocumentOrder` | neither rendering reorders keys |
| `TestReaderOffersNoFormatForPlainText` | no format key for a body that would not change |
| `TestReaderUnparseablePartPassesThrough` | a part the format cannot take is shown, and its label says so |
| `TestReaderWrapsInsteadOfClipping` | long lines wrap, fit the width, and lose no words |
| `TestReaderLabelSitsLeftOfItsBody` | a part label sits one level out from the text it names |
| `TestReaderLegendKeepsTheWayOut` | the hint never drops `esc close`, down to 32 columns |
| `TestReaderLegendDropsWholeEntries` | the hint loses whole entries, never a fragment |
| `TestReaderTextColumnIsFixed` | the text starts at one column on every row, cursor or not |
| `TestReaderNumbersOnlyTheBody` | a part label and a blank separator carry no number |
| `TestReaderCursorSkipsFurnitureRows` | the cursor never rests on a label, so the counter never reads `L0` |
| `TestReaderCursorMarkMatchesTheFooter` | the `>` and the counter's `L<n>` name the same line |
| `TestReaderKeysMoveTheCursorNotTheWindow` | `j` inside the window does not scroll |
| `TestReaderWheelScrollsTheWindow` | the wheel moves the window and drags the cursor into view |
| `TestReaderCopiesTheDocumentNotTheWrap` | `y` hands over the document, not the reader's line breaks |
| `TestReaderFrameFitsTheHeight` | the reader is the same frame and owes the same height/width guarantee |
| `TestReaderResolvesEveryWireRow` / `…TrajectoryRow` | **every** row the views draw has a body the host can answer for |
| `TestReaderShowsTheWholeMessageNotThePreview` | the body is longer than the row's preview — the reader reads the conversation, not the row |
| `TestHydrateAnswerFoldsIntoTheRow` | a cold step's answer actually replaces `body not in memory` |

`TestWireColumnsAlignAcrossGroups` measures **display cells**, not byte
offsets: `▾` is one cell and three bytes, so a byte index reports every
foldable row two columns right of its neighbour and calls a correctly
aligned table misaligned. This test failed on its first run for exactly
that reason, against a renderer that was already correct.

### Why a tool row never says "Ran Ran"

`toolsteps.Step.Summary` is the **display** line — "Ran (go build ./...)" —
verb already included. `render_info` stores a call in two fields instead:

| field | holds | example |
|---|---|---|
| 5 `ToolPrefix` | the verb, by the tool's category | `Ran` |
| 9 `ToolSummary` | the noun phrase the verb applies to | `go build ./...` |

A reader joins them, so field 9 must not already carry the verb. Writing
the display line into field 9 made every reader that re-attached the
prefix print **"Ran Ran (go build ./...)"** — and the write path did
exactly that, because `Step.Summary` was the only string it had.

Two independent fixes, because the bug has two halves:

- **the write** (`convstore.TitleFromSummary`) unwraps the display line
  before storing it, so new sessions hold the noun phrase;
- **the read** (`toolStepSummary`) recognises a session written before
  that — its field 9 *is* the display line — and hands it back whole
  rather than stacking a second verb on it.

Unwrapping is by **shape**, not by a verb list: `tuitools` renders a read
as `Explored 1 file (x)` while field 5 records `Analyzed`, so a list of
store verbs would miss the second spelling. "The text in the trailing
parentheses is the noun phrase" catches both. `convstore.RenderPrefix` and
`convstore.TitleFromSummary` are the two derivations the writer and the
encoder share, in one file, for the same reason the geometry is shared:
a second copy is a second answer.

The trajectory *view* also takes its verb from `tuitools.ToolStepSummary`
rather than from field 5, because the two vocabularies differ on purpose —
the store says `Analyzed`, the transcript says `Explored 1 file`. A step
whose arguments can no longer describe the call falls back to rebuilding
the line around the stored noun phrase in that category's shape, not to
field 5's storage verb: "Analyzed deliverable.md" is a line the reference
never draws.

### Provenance

This surface is an openagy addition, so it has no reference report to
cite: the reference's `/logs` is the Logs view and nothing else.

- `dcb8d766` — the move out of `/context`, the full-viewport frame, and
  the `/context` revert.
- `1f3e3d83` — the geometry work this section describes: the width clip,
  the shared name column, the click's window offset, `q`, the
  narrow-terminal degradations, the pluralised heading, and
  `render_test.go`'s nine pins.
- the reader — the second level (`v`, `t`, `esc` one level up), the
  host's row-ID resolution, and the cold-step handler that was missing.
- the reader's gutter, the `Ran Ran` write-side fix, and the scroll split
  — this section's `L<n>` counter, the shared `foundations/viewer`
  geometry, `convstore/rendertitle.go`, and the wheel/cursor division.

## The auto-compaction spinner (cycle 381)

While a turn compacts its context on its own, the status row shows a
Braille spinner and the token counts around it.

- **The spinner's tick is one fact: the message the command produces and
  the message the host's update switch handles have to be the same
  type.** They were not, for two years: commit `64e71d67` moved the tick
  commands into a shared viewer package and aliased the `/usage` panel's
  message type, but left the compaction spinner's message behind as a
  second, distinct type in the host. The command produced the shared
  package's type, the host's switch named the host's own — so nothing
  matched, the frame never advanced, and the status row sat on its first
  glyph for the whole compaction.
- **The message and the command that arms it live in one file**
  (`internal/cliapp/tui_compact_spinner.go`), so a second type cannot be
  introduced beside them.
- **The host owns the tick**, because the host owns the compaction
  events themselves and draws the row that carries the spinner. The ui
  tier has no owner for it, and the tiers below it do not import the
  terminal framework at all.
- **The pin is end to end**: `internal/cliapp/tui_compact_spinner_test.go`
  runs the command, feeds its message to `Update` and asserts that the
  frame advanced.

Report: `docs/cycles/cycle-381-cliapp-split/`.

## The status row — the line under the input box (cycle 381)

The one line the TUI draws under the composer carries the session's
identity and the hint the user needs right now:

```
? for shortcuts                    Gemini 3.8 Flash · high · 2 tasks
esc to cancel                      plan · MiniMax M3
press ctrl+c again to exit         MiniMax M3
⠿  Compacting context… (12s)        MiniMax M3
```

The mode prefix is drawn for every mode that has a word. `plan`,
`accept-edits` and `auto` add `<mode> · `; only the **default** mode — the
stored-empty `""` — adds nothing, so its row is just the model. The three
real modes are separate Shift+Tab stops and each names itself, so no stop
renders identically to another.

Each mode word takes one of the scheme's slots, so all three follow
`/config`: `auto` the warning foreground, `plan` the accent, `accept-edits`
the agent foreground. Two truecolour captures of the reference under two
schemes agree on the slot and disagree on the value (`#CB4B16` under
solarized light, `#F9AB00` under dark), which is the signature of a slot
rather than a hard-coded colour; `palette.StatusModeColor` reads them from
the scheme for that reason. Drawing `auto` at all is a deliberate
divergence — agy 1.5.18 was measured painting no prefix for it — and
`TestStatusModePrefixFollowsTheScheme` is what keeps the slot honest.

The cycle is the one `official-docs/cli/modes.md` states:

```
default → accept-edits → auto → plan → default
```

(`auto` is skipped on a host where the terminal sandbox is unavailable.)
`permissions.CycleModes` is that sequence and `permissions.NextMode` is its
only reader; `49_mode_cycle_order` walks it a press at a time and checks each
landing against the mode and banner it expects.

| file | what it is |
|---|---|
| `internal/ui/views/statusrow/` | the row itself: the left segment, the right segment, the padding arithmetic and the compaction label (cycle 381) |
| `internal/cliapp/statusrow_host.go` | the host's facts: the model, the mode, the effort tier, the running tasks, the compaction state, the composer and the pickers |
| `internal/core/tokenfmt/` | the token formatter ("184 K" / "1.2 M"), below every tier (cycle 381) |

Six things that are easy to get wrong:

- **The row is a view, not a panel.** It has no keys and no writes of its
  own — the host asks it for a line — so it takes a `State` of values
  rather than a `Seams` of callbacks. The host's facts reach it through
  `statusRowState()`.
- **Only the default is anonymous.** Every mode with a word names itself,
  `auto` included, so a Shift+Tab stop can never render identically to the
  one before it. The host hands the row the mode word through
  `modeLabelFor(mode)`, which returns `""` only for the stored-empty
  default, and the prompt placeholder follows the same rule
  (`modePlaceholder`), so an idle prompt in default mode is a bare `>` while
  auto shows the `Auto mode: edits & safe commands auto-approved (shift+tab
  to cycle)` banner. The status-line payload's `cycle_mode` is documented the
  same way ("omitted in the default mode").
- **The left half is five rules and four overrides.** The rules decide the
  hint: the slash popup says "esc to cancel" (except in the `/model
  <query>` mode, which leaves the segment empty), a streaming turn says
  the same, queued messages ask for "up", a non-empty composer clears the
  hint, and the bash mode replaces it with its own. The overrides then
  replace the segment: the vim badge in front of it, the `/help` overlay
  and the modal panels' clearing of it, the two-step Ctrl+C confirmation,
  and the compaction label.
- **The right-padding count is not the right segment's length.** The mode
  label is painted in the mode's colour and counted on its own; the
  `" · Queue mode"` marker is **excluded** from the count in the
  built-in case and **included** in the `--agent` case. Both look like
  mistakes and neither is one — the two-tree dump pins them.
- **The static (non-tty) row is a second form of the row.**
  `statusrow.Static` paints the hint, the model and a literal `" · high"`
  in the reference's own grey (`38;2;154;160;166`), which is not the
  palette's grey. The path that draws it has no session to read the mode,
  the effort tier or the tasks from.
- **The token formatter is below every tier.** It used to be
  `printmode.TokenK`, and `internal/printmode` is an entry surface above
  tier 5 — a ui-tier package may not import it. It lives in
  `internal/core/tokenfmt` now, and the old name is gone rather than left
  behind as an alias.
- **The vim badge's bytes and the "is vim on" fact have two owners.**
  The three badge strings belong to the engine (`vim.Mode.Badge()`);
  whether vim is on is the host's fact, so
  `internal/ui/editor/vimkeys.Badge(enabled, mode)` takes it as a
  parameter. The host's collector must **not** build the engine to ask it
  a question — the engine must not exist when vim is off.

Report: `docs/cycles/cycle-381-cliapp-split/`.

## The vim mode (cycle 383)

The engine is the public `vim/` package — a pure state machine: the host
owns the terminal widget and hands the engine one normalised key at a
time, then reads the text, the cursor and the mode back out. The
**host's** half is `internal/ui/editor/vimkeys` (the bubbletea key →
engine key mapping and the badge).

Cycle 383 closed four divergences between the engine and the
documentation:

| key | before | now |
|---|---|---|
| `ctrl+r` | redid | is **consumed** and does **not** redo — it opens artifact review |
| `U` | nothing | **redoes** (NORMAL mode only) |
| `r{char}` (VISUAL) | nothing | replaces every selected character |
| `/`, `!` (NORMAL) | inert | insert the character and enter INSERT |

**VISUAL claims `U` first.** `parseVisual` takes `U` for uppercase
before the action command is reached, so `U` redoes **only** in NORMAL
mode. The same guard applies to `/` and `!`: a VISUAL selection is not
dropped — the engine bells instead.

The host's call sites moved with the engine:

- with vim on, `!` is no longer swallowed into the bash-mode marker —
  the engine owns it now;
- a submitted vim prompt that begins with `!` runs as a **shell
  command** with the `!` stripped, and never reaches the model.

Outside vim mode nothing changes.

Two pins were **updated, not deleted**: `vim/vim_test.go:TestUndoRedo`
and `vim/spec_test.go:TestInsertRunUndoAcrossLines` asserted that
`ctrl+r` redoes. They now use `U`, with the reason written next to the
assertion. The `/help` overlay's VIM golden follows `vim/help.go` — a
new `/ !` row, `u, ctrl+r` → `u, U`, the `r{char}` description, and the
item count 20 → 21.

### The engine takes no count prefix

The documentation says "Commands take no count prefix, so `3dd` deletes
one line" (`official-docs/cli/vim-editor-mode.md:132`). The clone used
to read a leading count and thread it into every command, so `3dd`
deleted three lines.

The count plumbing is **removed, not zeroed**: the `count`/`opCount`
fields of the parsed command, `readCount`, and the count parameter of
every motion, find, word, object and action helper are gone. A leading
digit is now an **invalid key** — it rings the bell and is dropped. `0`
still works, because it is a motion, not a count.

The `/help` VIM tab no longer advertises a count prefix; it reads
`no count prefix` / `3dd deletes one line`.

**The `vim` package is a public compatibility surface** (a third party's
API). No exported name was added, removed or changed — only the
behaviour and the unexported internals moved.

> **存疑**: the reference's own documentation contradicts itself on
> the counts. `official-docs/cli/vim-editor-mode.md` says there is no
> count prefix, while the 1.2.9 changelog entry announced numeric count
> multipliers (`3dw`, `2d3w`, `3dd`, `3x`, `3rX`, `3p`, `3u`,
> `[count]G`/`gg`/`$`, `2di(`) — and the 1.4.11 binary still carries
> `vim.extendWordRangeForCount` and
> `vim.extendAroundWordRangeForCount`
> (`out/local-macos/seeds/seeds.txt`). The **documentation** wins here,
> because it is the newer statement about the current behaviour; the
> conflict is recorded in `vim/nocount_test.go` and in the `vim`
> package's own doc.

### The redo is a stack of its own

The documentation says only "`u` `U` | Undo, redo" — it names the two
keys and not the arithmetic behind them. The clone's redo is a
**separate stack** (`vim/operator.go`): `u` pushes the step it undid
onto it, `U` pops it, and a new edit empties it. The steps come back in
the order they were undone, most recent first, so one `U` repeats
exactly one step and never a run of them. A `U` with an empty stack is
consumed and rings no bell.

The **insert run** is one step. The `/` and the `!` reuse the insert
mode's rune path, so the character and the text typed after it undo as a
single step — `/settings` is one undo, not eight keystrokes.

The `vim` package's pins live in `vim/official_docs_test.go`: the two
documented keys, the redo stack's arithmetic, the insert entries the
new bindings did not change, and the bell an unbound key still rings.

> **存疑**: the documentation does not say whether the reference's redo
> is a separate stack or an undo-of-undo, and it does not say what a
> redo does after a new edit. The clone's answer — a separate stack,
> emptied by a new edit — is the ordinary editor behaviour, but it is
> 【推测】, not 【一手】.
>
> **存疑**: the slash command's **completion popup** does not open in
> vim's NORMAL mode. The `/` reaches the composer and the command
> dispatches when the prompt is submitted, so `/settings` opens the
> settings panel — but the popup the non-vim composer shows while the
> command is being typed is not opened. The documentation describes only
> the insertion and the mode switch, so the popup is outside the
> documented surface.

Report: `docs/cycles/cycle-383-docs-alignment/deliverable.md`.

## The composer's own keys (cycle 383)

Three keys of the composer were out of step with the documentation.

| key | before | now |
|---|---|---|
| `Esc` | cleared a non-empty prompt on the **first** press | the first press **arms** the clear, the second empties the composer |
| `Ctrl+G` | the `/keybindings` panel named `Ctrl+T` | the panel, the `/help` catalogue and the code all name `Ctrl+G` |
| `?` | opened the help overlay only when the prompt was empty | opens it **whether or not** the composer holds text |

**"Type `esc esc` to clear your prompt box (when no streaming is
active)"** — `official-docs/cli/using.md:22`.

The arming lives in `runMode.escArmedFor`, and it carries the **composer
content it was armed on**: a composer that changed in the meantime (a
submit, a history recall) is not the one the user armed.

**An `Esc` that ends up elsewhere is never the second half of a pair.**
Closing an overlay, cancelling a turn and dismissing a card all keep
their old meaning; the arming is dropped at the top of the handler.

**`?` keeps the draft.** The overlay is a view over the session, not an
owner of the composer's text. The one exception is the vim engine's
INSERT mode, where `?` is a character of the buffer — the reference's
own guide scopes the key to NORMAL mode
(`official-docs/cli/vim-editor-mode.md:73`).

> **存疑**: `?` with text in the composer contradicts cycle 181's own
> 【推测】 ("with-text `?` is a literal rune", verified against REF
> 1.4.0). The ledger is newer and `using.md:24` is explicit, so the
> documentation wins — but the consequence is that `?` is unreachable as
> a literal character in the default editor mode. Worth a live check
> against the reference binary.

Report: `docs/cycles/cycle-383-docs-alignment/deliverable.md`.

## The voice dictation's state machine (cycle 381)

The dictation overlay is a four-phase state machine — **idle, connecting,
recording, finishing** — and every view it draws (the banner, the running
timer, the failure notice) follows from the phase. The views lived in
`internal/ui/views/voice`; the machine that chose between them lived in the
host's `tui_help.go`.

| file | what it does |
|---|---|
| `internal/ui/views/voice/surface.go` | `voice.Surface` — the phase, the trigger, the recorder and the cancel flag |
| `internal/cliapp/voice_host.go` | the wiring: how a transcription session is established, where a confirmed draft is written, how a failure is echoed |

The surface answers "which phase are we in?" and "what does the banner say?".
It cannot answer "how is a transcription session established?" or "where does
a confirmed draft go?" — those are the **seams**, and every one of them is
optional, so the package is usable from a test without a running TUI. The
surface is safe on a nil receiver: a host that never built one has no
dictation and asks it nothing.

The bytes are pinned by `internal/ui/views/voice/testdata/surface.golden` —
the host's rendering before the move, after it and the surface's own
rendering were all **1 231 bytes**, byte for byte identical.

## The panel registry's key routing (cycle 381)

The host used to answer "which panel owns this key?" with two hand-written
`if` chains, and "how many rows does this panel have?" with a fourteen-case
`switch` on the panel's kind. Both belong to the registry — the package that
already knows which panel a command opens.

| file | what it does |
|---|---|
| `internal/ui/panelregistry/route.go` | the route table: `RouteNone` / `RoutePanel` / `RouteSearch` / `RouteList` / `RouteViewer` |
| `internal/ui/panelregistry/registry.go` | `Registry.HandleKey` — the two early-route chains — and `Registry.RowCount(kind)` |
| `internal/ui/panelregistry/command.go` | `CommandPanel(cmd)` — the command → panel table |
| `internal/ui/foundations/viewport/panelcursor.go` | `PanelCursor(cursor, action, total)` — the ↑/↓/PgUp/PgDn/Home/End arithmetic, built on `ListNav` with `PanelPageRows = 10` |
| `internal/cliapp/slash_panel_wiring.go` | the host's facts the registry cannot answer: the row counts per kind, the `/codesearch` "did the panel claim this key?" handler and the two seams |

The registry keeps the fan-out; the host keeps the facts. The golden is
`internal/cliapp/testdata/panel_keymap_golden.txt` — the command table and
every kind's key decisions. The viewer's scroll window is deliberately not
pinned: the document viewers own their offset.

## The `/agents` panel's own keys (cycle 383)

The `/agents` panel's legend advertised `k Kill Active Subagent`, and the
panel **swallowed the key**: a panel kind owns every key it receives
(`internal/ui/panelregistry/route.go`), so `k` did nothing at all. The
same was true of the inline approvals.

| key | before | now |
|---|---|---|
| `K` | swallowed | kills the highlighted **running** subagent |
| `A` | swallowed | approves the highlighted row's pending tool call |
| `D` | swallowed | denies it |

**The panel names; the manager mutates.** The panel owns its keys, its
rows and its cursor; it names the subagent to kill and the approval to
answer. The **manager** owns the state both mutate
(`internal/app/subagent/core/kill.go`, `approvals.go`) — a panel that
mutates a slice it does not own cannot write the result back, and that
is the bug, not an implementation detail.

The kill is the subagent's own: `Subagent.Kill` terminates the process
and moves it to the killed state, so the row **keeps its place** in the
panel and shows its final status. The reference's status list has
"killed: Terminated manually by you or the parent process"
(`official-docs/cli/commands/agents.md:88`).

> **存疑**: the reference's "and all its child threads" (the same
> document, line 99) is a descendant kill. The reference's own recovered
> message is "Successfully killed %d subagent(s) and their descendants.\nKilled
> roles: %s", so the clone kills the named subagent and records the
> reference's own wording.

The lifecycle package's integration test moved to the subagent package:
the manager now depends on the lifecycle's queue, and the test follows
the dependency — the two formed a **test-only** import cycle, which the
architecture guard rejects (R5).

## The session flags' policies (cycle 381)

`--project`, `--browser` and `--log-file` say what a value *means*, so their
policies are tier-1 facts. Their **registration** — the flag table, the
defaults, the aliases and the help texts — is the parser's own vocabulary
(`cli.FlagSpec`) and stayed in `internal/cli/parser_flags.go`.

| package | owns |
|---|---|
| `internal/core/cliflags/projects` | the default, the explicit id, the explicit name, the new-project path and the projects cache |
| `internal/core/cliflags/browser` | the CDP port, the headless flag, the user-data dir and the local-Chrome flag |
| `internal/core/cliflags/logfile` | the log file's path |

The wiring is `internal/cliapp/session_flags.go`. A new project's id *is* a
conversation id, and the generator lives in tier 4 — so it arrives at the
tier-1 policy as a seam.

## The themed startup banner (cycle 381)

The reference's themed banner is one of the seasonal event's own five
scenes, the session's four information rows in the column that follows the art,
and a seasonal sentence addressed to the account's local part.

| file | what it is |
|---|---|
| `internal/ui/views/seasonal/banner.go` | the themed banner: `RenderBanner(w, ev, st State)` and the two process-wide picks (the scene and the sentence) |
| `internal/cliapp/tui_help.go` | the **plain** banner: `renderBanner`, `logoLines`, the logo art |
| `internal/cliapp/seasonal.go` | the theme lookup (`seasonalTheme`) and the themed spinner |

Three things that are easy to get wrong:

- **The state carries the facts the package cannot reach.** `internal/ui/tuilib`
  imports `internal/ui/views/seasonal`, so the seasonal package may not import
  tuilib — the **host** shortens the working directory and passes the result in
  as `State.Cwd`. The CLI's name and the version travel in the state as well.
- **The picks are chosen once per process** and kept for the whole session:
  the reference draws one of five scenes and one of four sentences per launch.
  `seasonal.SetBannerPicks(art, greeting)` lets a test pin them without an
  alias back into the host.
- **The tagline's style is a literal** — `\x1b[1m\x1b[38;2;255;117;24m`, bold
  24-bit orange, closed by a full reset — not a palette slot.

The rendered bytes are pinned by `internal/ui/views/seasonal/testdata/banner.golden`
(five branches, 32 717 bytes); the golden's version is a fixture literal, so a
version bump does not break it.

## The ActiveItems row — the block under the input box (cycle 320)

The row the active-items block draws is the reference's own shared task
row, and it is *not* the `/tasks` row.

```
  ● [15:04:05] Search Shanghai Weather running
> ● [15:04:05] Running tests in background running
```

| | the reference |
|---|---|
| **the renderer** | `render.RenderTaskItem` — the same one the reference uses wherever a task is listed |
| **the prefix** | `> ` on the focused cursor's row, `  ` on the others — two cells, always |
| **the marker** | `●` — the same glyph for every state, coloured by the state |
| **the time cell** | `[15:04:05] ` — the format carries the trailing space |
| **the name** | cut to `max(0, width − width(cell) − width(statusCell))` cells, with `...` |
| **the status cell** | a space and the state word, in the state's colour |
| **the overflow lines** | `  ↑ %d more` in front, `  ↓ %d more` behind |

Four things that are easy to get wrong:

- **The row carries no id, no elapsed time and no error reason.** The
  clone invented all three; the reference's record has no other string
  field.
- **The row has no padding cell.** The `/tasks` row pads the name so
  that the status lands on the panel's right edge; this row puts the
  status right behind the name, separated by one space.
- **The empty time cell is `[] `, not `[          ]`.** The two rows pad
  the time column differently.
- **Only the prefix reacts to the focus.** The clone used to bold the
  whole row; the reference styles the `"> "` and nothing else.

The row's body is laid out in the block's width minus the prefix's two
cells — the same two cells the prefix occupies.

**Focus order.** While the block has the focus its key handler runs
before the keybinding dispatch and the global handlers: ↑/↓ move the
cursor, plain Enter opens the row's detail view in `/tasks`, Esc hands the
focus back, and any other key hands it back before that key is dispatched
normally. Dispatching `cli.enter` first is a regression: Enter submitted
the prompt and the detail view never opened.

Report: `docs/cycles/cycle-320-tui-active-items-row/`.

## The ActiveItems row for a subagent (cycle 321)

A subagent in the active-items block is **not** drawn as a task — the
dispatcher picks the renderer by the record's kind, and a subagent gets
the reference's own subagent row.

```
  ● Agent(Search Shanghai Weather)  Processing... · 1m35s
```

| | the reference |
|---|---|
| **the renderer** | `render.RenderSubagentItem` — its own row, not the task row |
| **the format** | `%s %s  ` — the marker, the tool info, two spaces |
| **the tool info** | `Agent(<name>)` while the subagent calls no tool, `<tool> › <name>` while it is inside one |
| **the status word** | `Done`, `Error: <message>`, `Killed`, `Processing...` — the subagent's own vocabulary, not the task's `running` / `completed` / `failed` |
| **the elapsed cell** | ` · 1m30s` while the subagent runs, ` · worked 1m30s` once it is done |
| **the marker** | `●` in the ANSI-256 palette — `220` while it runs, `34` once it is done, `196` when it failed or was killed |
| **the flexible cell** | the status word, cut to `max(0, width − width(cell) − width(elapsedCell))` cells |

Six things that are easy to get wrong:

- **The status word is cut, never the name.** A long name overflows the
  row; the reference does not shorten it.
- **The elapsed cell has two forms.** A running subagent shows the bare
  duration, a finished one the duration behind a `worked` — the same
  rule the subagent detail's second header line follows.
- **The status word is the subagent's own, not the task's.** The
  reference never says `running` here; it says `Processing...`.
- **The marker uses the ANSI-256 palette**, not the true-colour one the
  rest of the clone's palette carries.
- **The status word's own style is the theme's** — cycle 323 recovered
  the scheme table the theme comes from; the clone still paints the
  status word in the subagent's state colour, the colour its marker
  carries.
- **A blocked subagent gets `Blocked · ` in front of the status word**,
  painted in the orange `214`. The clone has no approval flow yet, so
  the prefix never appears.

Report: `docs/cycles/cycle-321-tui-active-items-subagent-row/`.

## The interrupted hint — a cancelled turn answers in the composer (cycle 353)

Pressing `Esc` during a turn does **not** leave an error row in the
transcript. The reference answers the cancelled turn in the **composer**,
under the input box:

```
  ⎿  Interrupted · What should Antigravity CLI do instead?
```

【反编译】 agy 1.4.8 — the literal is 48 bytes at `0x103617a41`, and
`cli/model/model.(*PromptModel).View` (`0x102bb49f0`) renders it through
`(*PromptModel).interruptedLine` (`0x102bb48b0`) when
`PromptModel.IsInterrupted` (`0x102bb4800`) says the latest turn was
interrupted. The `%s` is the name of the CLI the user is talking to
(`Antigravity CLI`, or `Jetski CLI` in the internal build); the clone
fills it with `branding.Current().CLIName`.

| | the reference | the clone |
|---|---|---|
| the transcript | stays empty | stays empty — no error row, and the cancelled turn's own `"context canceled"` chunk is dropped |
| the composer | one hint row | the same hint row, under the input box |
| the next turn | the hint is gone | the same — the flag is cleared when the next turn starts |

The clone's own pieces:

| | |
|---|---|
| the literal | `internal/agent/interrupted.go` — `InterruptedHintFormat`, `InterruptedHintLine` |
| the flag | `runMode.turnInterrupted` — set by the `Esc`, cleared by the next turn |
| the row | `internal/cliapp/tui_interrupted.go` — `interruptedHintRow()` |

The colours are the clone's own: the `⎿` hook in the blue the other `⎿`
rows use, the sentence in dim gray. The reference paints the line with one
lipgloss style that the decompilation does not name.

Report: `docs/cycles/cycle-353-subagent-peers-interrupt/deliverable.md`.

## The colour schemes and the style tree (cycle 323)

The reference paints its panels from a **colour scheme**: `palette`
carries all eight of them, the twenty slots each one holds and the
whole style tree — the ninety-one styles, and where each one's colour
comes from.

```go
scheme, _ := palette.SchemeByName("solarized light")
color, _ := palette.StyleColor(scheme, palette.StyleToolDone)
```

| | the reference |
|---|---|
| **the schemes** | eight — `light`, `solarized light`, `colorblind-friendly light`, `dark`, `solarized dark`, `colorblind-friendly dark`, `tokyo night`, `terminal` |
| **a scheme** | twenty slots of sixteen bytes: `Bg`, `Fg`, `Accent`, `Border`, `UserFg`, `AgentFg`, `AddFg`, `AddBg`, `AddWordBg`, `RemoveFg`, `RemoveBg`, `RemoveWordBg`, `LineNumFg`, `ToolFg`, `TaskFg`, `ErrorFg`, `WarningFg`, `LinkFg`, `MutedFg`, `DimFg` |
| **the colours** | true colours (`#rrggbb`) in seven of the schemes, terminal indices in `terminal` |
| **the resolver** | `render.resolveStyles` — **two branches**: the scheme path (the name was in the map) and the fallback path (it was not) |
| **the style set** | `render.Styles` — 91 fields, 57,720 bytes, passed by value |
| **the four task styles** | `ToolDone`, `ToolRunning`, `ToolCanceled`, `ToolError` — the marker and the status word both use them, so they always carry the same colour |

Four things that are easy to get wrong:

- **The two branches disagree.** On the scheme path a *failed* task is
  painted with the scheme's **agent** colour (green in solarized
  light) and a *running* one with the **error** colour; on the
  fallback path a failed task is index 1 (red) and a running one index
  3 (yellow). The clone keeps the colours its own capture produced
  rather than either branch.
- **`AgentFg` and `AddFg` are the same colour in every scheme**, so a
  capture cannot tell an agent's colour from an added line's.
- **`SharedStyles` resolves once per process** — the first caller's
  name decides the colours for the whole run, and a later caller with
  a different name gets the first one's set.
- **The clone's captured palette is the "solarized light" scheme** —
  nine of its constants are scheme slots, five of which differ between
  the solarized light and the solarized dark scheme. A test pins this.

Report: `docs/cycles/cycle-323-tui-render-style-scheme-table/`.

## The Color Scheme preview card, and the live palette (cycle 362)

`/config` → **Color Scheme** shows a 63-column, 22-line card beside the
eight schemes. The card is painted in the **hovered** scheme, and the
whole interface follows it.

| | the reference |
|---|---|
| **the card** | `internal/ui/views/themepreview.Render` — the border, the user's line, the heading, the diff, the thought, the tool/task/error/warning rows, the link, the accent and the dim hint |
| **the code roles** | 24-bit escapes under the seven true-colour schemes; under `terminal` the basic sixteen-colour codes — `94` the keyword, `33` the string, `34` the function, `35` the type — and the keyword is bold |
| **the escape form** | the colour **and** the attribute in **one** escape: `38;2;25;103;210;1` for the user's line, `38;2;26;115;232;4` for the link |
| **the body after a bold run** | the body colour and `;22` in one escape, or a full reset when the body colour is unset |
| **the palette** | live — `palette.PushScheme` around the frame's `Update` and `View`; `palette.OnSchemeChange` for the packages that copy the palette's colours |

The card's palette is read off the reference's own output bytes, in a
true-colour pty, one run per scheme: `palette.SyntaxColorsFor` holds the
eight schemes' code palettes. `palette.Syntax` — the 256 indices — stays
for `internal/ui/views/onboarding`, the pre-TUI wizard.

Two things that are easy to get wrong:

- **The palette is live, not a table.** `palette`'s colours are recomputed
  from the scheme's slots when the scheme changes, so a package that
  copies a colour into its own variable has to refresh it
  (`palette.OnSchemeChange`) — otherwise the copy keeps the old scheme's
  escape.
- **The reference's *first* paint of the card is not its *hover* paint.**
  The first paint leaves the blank row's left border unpainted; every
  hover paint draws it. The clone always renders the whole card, so it
  matches the reference's **hovered** card on all eight schemes.

Report: `docs/cycles/cycle-362-theme-live-parity/`.

## The task record and its four-way rule (cycle 324)

The reference's task row renders a **record**, and the record has a name:
`types.BackgroundTaskInfo` — 120 bytes, eleven fields, in the package
`google3/third_party/jetski/cli/types` (the same package that holds
`types.ColorScheme` and `types.SchemeColors`).

| offset | field | what the row does with it |
|---|---|---|
| +0x00 | `Index` | — |
| +0x08 | `Command` | the row's name — via `model.activeItem.name` |
| +0x18 | `Running` | the running branch |
| +0x20 | `Result` | — |
| +0x30 | `IsError` | the failed branch |
| +0x38 | `ExitCode` | the `(exit N)` suffix |
| +0x40 | `NoExitCode` | suppresses that suffix |
| +0x41 | `IsAgentTask` | the cancelled branch |
| +0x44 | `Status` | the cancelled branch |
| +0x48 | `StartTime` | the row's time cell |
| +0x60 | `LastUpdatedTime` | — |

The rule the row and the marker both run — `render.RenderTaskItem`
(0x1028a0d60) and `render.StatusMarker` (0x10289fe70) run the same one
on the same four fields:

1. `Running` → **running**, `ToolRunning`
2. `IsAgentTask` **and** `Status == CORTEX_STEP_STATUS_CANCELED` →
   **cancelled**, `ToolCanceled`
3. `IsError` → **failed**, `ToolError`
4. everything else → **completed**, `ToolDone`

Four things that are easy to get wrong:

- **Six is a step status, not an exit code.** The int32 at +0x44 is
  the record's `Status`, a `cortex_go_proto.CortexStepStatus`, and 6 is
  `CORTEX_STEP_STATUS_CANCELED`. Reading it as a process exit code
  sends the whole rule down the wrong path.
- **The cancelled branch needs both fields.** `IsAgentTask` alone is
  not enough — the status has to be the cancelled one.
- **The exit code belongs to the completed and the failed word only.**
  A running and a cancelled task never carry one, and `NoExitCode`
  suppresses it even then.
- **The record's `Command` is the row's name.** `getActiveItems` copies
  it into `model.activeItem.name`; the renderer takes it as a separate
  argument, which is why reading the row alone makes it look like it
  comes from somewhere else. `Result` is copied into the record and
  read by none of the row's rules.

The clone already renders the reference's four words, the `(exit N)`
suffix and the same rule; cycle 324 only named the fields. The
clone's `taskregistry.ExitCodeUnset` is the reference's `NoExitCode`.

Report: `docs/cycles/cycle-324-tui-task-record-type/`.

## The record's producer (cycle 325)

The record the row renders is **not** what the store holds. The store's
own record is `types.CommandOutput` (120 bytes, eleven fields); the
row's record is `types.BackgroundTaskInfo` (120 bytes, eleven fields),
and three producers fill it.

| producer | the source | `Status` | `IsAgentTask` |
|---|---|---|---|
| `store.(*TaskManager).GetBackgroundTasks` (0x1029a39b0) | the store's `[]types.CommandOutput`, filtered on `Backgrounded` | 0 | false |
| `model.activeTasks` (0x102bc0160) | the same slice, filtered on `Backgrounded` **and** `Running` | 0 | false |
| `model.agentTaskInfo` (0x102bc0730) | a **cortex step** | the step's own status | **true** |

`model.activeTasks` and `model.backgroundTasks` each have both paths:
the projection for the shell commands, and a call to
`model.agentTaskInfo` for the agent steps (0x102bc04a8 and
0x102bbff3c).

The first two are **projections**, field by field: `Command` ← +0x00,
`Result` ← +0x10, `Running` ← +0x39, `IsError` ← +0x38,
`ExitCode` ← +0x40, `StartTime` ← +0x48, `LastUpdatedTime` ← +0x60, and
`Index` ← the loop counter — the record's index in the **source**
list, not in the result. `NoExitCode`, `IsAgentTask` and `Status` are
left zero.

The third is the agent path, and it is the only one that can reach the
cancelled word:

- `Status` ← the step's own int32 status, and `IsError` ←
  (`Status == CORTEX_STEP_STATUS_ERROR`, 7).
- `NoExitCode` ← the same boolean as `Running` — a running task has no
  exit code yet.
- `IsAgentTask` is **true**, and it is set by the *static composite
  literal* the compiler copies into the record (120 bytes at
  0x103da8138 in `__rodata`), not by a store. That is why a search for
  a store at +0x41 finds nothing and the field is nevertheless true.

The row's **name cell** is the record's `Command` — `getActiveItems`
copies it into `model.activeItem.name` — and the row's **time cell** is
the record's `StartTime`, not `LastUpdatedTime`.

The enum's tenth number has no value: `CORTEX_STEP_STATUS_HALTED` is a
**reserved name** and 10 a **reserved range** (`start = 10`,
`end = 10`) in the enum's protobuf descriptor. It is never compared
against.

Report: `docs/cycles/cycle-325-tui-task-record-producer/`.

## The `/resume` picker — the workspace tree (cycle 336)

`internal/ui/resumepicker/render.go` draws the flat list and the picker's
palette; `internal/ui/resumepicker/tree.go` draws the **tree**, which
is agy 1.4.7's default view of the picker. The model lives in its own
package, `internal/app/session/tree`: the label rule, the grouping, the
comparator and the pin (captured live against agy 1.4.7,
`docs/cycles/cycle-336-resume-workspace-tree/deliverable.md`).

| file | what it is |
|---|---|
| `internal/app/session/tree/resumetree.go` | `Build`, `WorkspaceLabels`, `BaseWorkspaceLabel`, `ItemWorkspaceURI`, the comparator |
| `internal/app/session/tree/store.go` | the readers of the reference's `conversation_summaries.db` and its metadata cache |
| `internal/ui/resumepicker/tree.go` | the rows, the marker, the five-children cap, the hint, the keys, the cursor's target |

Five things that are easy to get wrong:

- **The tree is the default view.** `ctrl+f` switches between the tree and
  the flat "Conversation View"; the flat list's hint reads `ctrl+f Grouped
  View`, the tree's `ctrl+f Conversation View`. A *search* leaves the tree
  and draws the flat filtered list, and then there is no `ctrl+e` at all.
- **The group order is the reference's comparator** (0x102bde610): the group
  of the session's current conversation first, then the other workspaces by
  their newest conversation (descending), then by label, and the
  workspace-less group (`[No Workspace]`) last. The pin is what puts the
  reference's own `gear` group on top although its timestamp is older than
  the next group's — it is not a different comparator.
- **A group shows at most five conversations.** The cap is on the *model*,
  not on the window: expanding the reference's 486-conversation group grew
  its tree from 12 rows to 15.
- **`enter` and `ctrl+e` both toggle the group under the cursor**, and the
  cursor stays where it was (a group row stays a group row; a conversation
  stays its conversation). `f2` and `f4` act on a *conversation* and do
  nothing at all on a group row.
- **The picker's palette is its own**, not the command picker's: the cursor
  and the hint's keys are `38;2;66;133;244`, the right-hand cells of a row
  are `38;2;60;64;67`, the hint's labels and the page indicator are
  `38;2;95;99;104`, the inactive tab is `38;2;218;220;224`.

The geometry, measured at a 200-column window — **both** rows are 200 cells
wide and both right-hand blocks end at the last column:

```
group row         2 cursor + 2 marker + 170 label + 12 count + 14 age
conversation row  2 cursor + 2 indent + 170 title + 12 steps + 2 + 12 age
```

Measure the rows in **cells**, not in runes: a CJK title is two cells wide,
so the reference's own conversation row reads 194 runes but 200 cells.

Report: `docs/cycles/cycle-336-resume-workspace-tree/`.

---

## The `/resume` picker's **Other** tab — the Antigravity app's threads

The picker's tab bar carries two tabs: **CLI** (the clone's own store) and
**Other** (the Antigravity desktop app's store). `tab` cycles between them.

The **Other** tab is not a placeholder: it lists the conversations the
desktop app wrote, and `enter` **imports** the one under the cursor.

| | |
|---|---|
| the desktop app's store | `~/.gemini/antigravity` — the **sibling** of the CLI's own `~/.gemini/antigravity-cli` |
| the reader | `internal/app/session/convstore/desktop.go` — `DesktopStoreRoot`, `ListDesktopConversations`, `ImportConversation` |
| the import | a byte-for-byte copy of the conversation's database (its write-ahead log folded in), a copy of `annotations/<id>.pbtxt`, and a row upserted into the CLI's own `conversation_summaries.db` |
| the confirmation | `[Import this conversation? (y/n)]`, drawn next to the row's title, exactly where `[Delete? (y/n)]` goes |
| the answers | `enter` / `y` import and resume, `esc` / `n` cancel |

Three things that are easy to get wrong:

- **The Other tab is a flat list, never the tree.** The workspace tree is
  the CLI tab's own view (`treeActive()` requires `tab == 0`), and the
  desktop app's conversations carry no workspace cell.
- **The Other tab's hint is the reference's own** — `↑/↓ Navigate  enter
  Select  tab Switch Tab  esc Go back / Clear search`. No page keys, no
  `ctrl+f` view switch, no `f2` rename, no `f4` delete: the desktop app's
  conversations are imported, and the CLI's own store holds nothing of the
  user's to rename or to delete.
- **The import never overwrites.** A conversation the CLI's own store
  already holds is not offered on the Other tab at all, and the import
  refuses it if it is asked for by hand; a file outside the desktop
  store is refused too.

Report: `docs/cycles/resume-other-tab/`.

---

## The slash-command surface (cycle 351)

The reference's slash surface is three surfaces that share one command
vocabulary: the **picker** (`/` at an empty prefix), the **TUI panels**
(the commands that open one), and the **print mode** (`agy -p /<cmd>`).
This section records what agy 1.4.8 does on each, and the three places the
clone was wrong.

### The picker's catalogue

The reference's picker lists **105** entries — the `/help` COMMANDS tab
reports the same count ("[1-33 of 105 items]"). The clone's catalogue holds
**109**: the reference's 105 plus four documented clone-only commands
(`/feature-diff`, `/accounts`, `/provider`, `/pool`).

| | |
|---|---|
| the reference's rows | 105 — 59 built-in commands and workspace skills, 41 `/science:*` skills, 6 `/chrome-devtools-plugin:*` skills, 2 `/modern-web-guidance-plugin:*` skills |
| the clone's own four | `/feature-diff`, `/accounts`, `/provider`, `/pool` |
| the filter | **none** — 1.4.8 shows every row, including the `chrome-devtools-plugin:*` ones the 1.3.6 filter used to hide |

The plugin rows are environment state: the reference enumerates the installed
plugins at runtime, and the clone keeps a snapshot of them
(`internal/ui/tuilib/commands.go`).

### Which panels echo "Exited /<cmd> command"

Escaping a panel leaves a `⎿  Exited /<cmd> command` line in the
transcript — for **ten** commands only. The reference's own binary carries
ten literal messages ("Exited /diff command", "/help", "/hooks", "/model",
"/tasks", "/agents", "/effort", "/skills", "/credits", "/artifact") plus one
generic format string ("Exited %-*s %s"), which is how `/config`'s own
message is built. Every other panel closes silently.

| echoes | closes silently |
|---|---|
| `/config`, `/diff`, `/skills`, `/agents`, `/effort`, `/credits`, `/artifact`, `/model`, `/hooks`, `/tasks`, `/help` | `/usage`, `/permissions`, `/context`, `/codesearch`, `/changelog`, `/plugin`, `/mcp`, `/feedback`, `/rewind`, `/add-dir` |

`/add-dir` is not a panel at all in the reference — it answers
`error: no directory specified` inline — so it does not echo either.

### `/statusline` is a toggle

A **bare** `/statusline` toggles the status line:

| input | answer |
|---|---|
| `/statusline` (off → on) | `Statusline on.` |
| `/statusline` (on → off) | `Statusline off. Run /statusline to re-enable.` |
| `/statusline on` / `/statusline enable` | `Statusline on.` |
| `/statusline off` / `/statusline disable` | `Statusline off.` |

The explicit `off` answers with the **short** form; only the bare toggle
answers with the long one, which also tells the user how to switch it back
on (`internal/ui/tuilib/feedback.go`).

### The `/skills` panel renders the icon next to the name

The catalogue keeps the **bare** frontmatter name — `agy -p /skills` prints
`automation`, and the JSON payload carries the six keys `name`,
`description`, `path`, `plugin`, `builtin`, `model_invocable` and **no**
icon. The *panel* is the surface that renders the icon: the frontmatter's
`metadata.icon`, one space, then the name.

```
metadata:            name: automation
  icon: schedule   →  "schedule automation"
```

The icon is rendered **verbatim** — the reference filters it against no table
of known glyphs, so a skill with `metadata.icon: zzznotanicon` lists as
`zzznotanicon zziconprobe`. It travels next to the name rather than inside
it (`printmode.SkillInfo.Icon` is `json:"-"`), and it heads the skill's
detail view as well.

The built-in group is sorted by the **bare** name — `agy-customizations`,
`antigravity-guide`, `automation`, `migrate-workflows`, `run-workflow` —
which is why "automation" sits between "antigravity-guide" and
"migrate-workflows" even though its row reads "schedule automation".

### `/skills reload` (cycle 383)

`/skills` with **no argument** is unchanged: in the TUI it opens the
`/skills` panel, and the headless `agy -p /skills` prints the listing.

`/skills reload` **re-scans the skill roots from disk** and answers the
reference's own line:

```
Reload skills from disk
demo  A demo skill.
```

The first line is the reference's literal 【strings】; the listing rows
follow it, and the **prompt token** recorded is the listing, not the
line.

**The reload is best-effort.** The discovery's roots are *units*, and a
root that cannot be read (missing, `EACCES`, `ENOTDIR`) **keeps the
entries the previous scan found for it**. A read error never drops a
loaded skill, and the reload never panics.

The verb's spelling rule (case-insensitive, trimmed) lives **with the
reload it selects** — `skills.IsReload` in the skills package — and not
in the slash-command vocabulary: the vocabulary owns the *commands* and
has no notion of a command's arguments, and the reference's picker
advertises no argument completion.

> **存疑**: the wording *after* `Reload skills from disk` is
> unrecovered. The clone keeps the listing the bare command prints.

### The slash grammar has one owner (`internal/core/slashparse`, cycle 381)

The tree holds **two** slash grammars, and they are not the same rule.

| | the host's rule | the print mode's rule |
|---|---|---|
| a leading `/` | required | optional |
| the separators | space, tab, newline | `strings.Fields`' set (every Unicode space) |
| the tail's trim | space + tab | `strings.TrimSpace` (every Unicode space) |
| API | `slashparse.Split`, `SplitVerb`, `Trim` | `slashparse.SplitFields`, `TrimUnicode` |

The difference is **reachable from a real dispatcher**: `agy -p $'/help\vfoo'`
dispatches `/help` under the print mode's rule and is an unknown command
under the host's. So the two rules are **named neighbours in one package**,
not one rule — unifying them would be a behaviour change, not a refactor.

`/help` and `/effort` are the two commands the difference is visible on:
under the print rule a vertical tab still separates the command from its
argument; under the host's rule it is part of the command name.

The package's golden (`internal/core/slashparse/testdata/golden.txt`) is
byte-identical to the **pre-move** dump, so the pin is the old behaviour and
not the new one.

### The print-mode surfaces: `/config`, `/usage`, `/changelog`

- **`/config` is a union.** The dump carries the reference's 36 known keys
  **plus every key in `settings.json`** — a file-only key
  (`dismissedAnnouncements`) sits at its alphabetical place. The keys are
  sorted globally, and a value renders by its JSON type: a string bare, an
  object or a list as compact JSON on one line, a number or a boolean as its
  literal, and a null as an **empty cell**.
- **The defaults are the reference's 1.4.8 defaults**, not the 1.3.6 ones
  the clone carried: `artifactReviewPolicy` is `asks-for-review`,
  `toolPermission` is `request-review` and `colorScheme` is `terminal`. The
  seven nullable keys (`customModelsConfig`, `gcp`, `permissions`,
  `sandboxProxy`, `statusLine`, `title`, `trustedWorkspaces`) are **null**
  when they are absent — not an empty object and not an empty list. The
  official settings reference agrees on every default it lists.
- **An explicit `null` decodes to the zero value of the key's type**: a
  string key becomes `""` (not its default), a number key `0`, a boolean key
  `false`; a key the reference does not know keeps its `null`.
- **`init.permission_mode` follows the same setting.** With an empty
  `settings.json` the reference's init event reports `request-review` — the
  value the 1.1.0 changelog calls the default. The `always-proceed` the
  cycle-113 capture carries came from a capture machine whose `settings.json`
  set `toolPermission` explicitly; the file value wins.
- **`/usage` is tab-separated**, four columns per row —
  `<group>\t<bucket>\t<pct>%\t<RFC3339 UTC>` — and the text answer is the
  payload rendered, not a separate "Quota:" line.
- **`/changelog` prints the reference's own release blob** — 176 788 bytes
  at 1.4.8, topping out at `## 1.4.7` — with a single trailing newline.

Report: `docs/cycles/cycle-351-slash-command-alignment/deliverable.md`.

### The settings file is normalised at start-up (C-26)

【一手】 `official-docs/settings.md:123` — "**The file is normalized at
startup.** When the CLI starts with a valid file, it rewrites the file in
its own format, which also removes keys that are set to their default
values." The same page: "**Only non-default values are saved.**" and
"**Unknown keys are kept.**"

`internal/core/settings/normalize.go` is the implementation;
`internal/cliapp/run.go` and `internal/cliapp/tui_entry.go` call it — the
two start-up paths. The error is advisory: a settings file that cannot be
normalised must not keep the CLI from starting.

The rules, and the reasons:

- **A missing file stays missing.** The start-up path must not create one.
- **A file that is not a JSON object is reported and left byte for byte.**
  The reference opens a "Settings Error" screen for it; the clone has no
  such screen, and a settings file that cannot be parsed must never be
  truncated.
- **An unknown key is kept**, whatever it holds.
- **A key whose value equals the compiled default is dropped** — the
  reference persists only the values that differ from the defaults, and
  "setting an option back to its default removes its key".
- **A file whose normalised bytes equal the bytes on disk is not written
  at all**: no churn, no mtime change.
- **The file is written 0600**, like every other write of the store.

**Two keys are kept even when they hold their default value.** A key may
only be dropped when the clone's *absent* case and its default mean the
same thing, and two of the 36 do not agree:

- `toolPermission` — the reference's default is `request-review`, but the
  clone's absent case is allow-by-default (the clone's own absent case,
  recorded in AGENTS.md). Dropping the key would turn a review request
  into a silent approval.
- `colorScheme` — the reference's default is `terminal`, but the clone's
  absent case resolves to the palette's own default scheme
  (`solarized light`). Dropping the key would repaint the session.

Every other key of the 36 was audited; the absent case and the default
agree (`altScreenMode` → the alternate screen, `editorMode` → "not vim",
`verbosity` → medium, `editor` → the same branch as `auto`, `statusLine`
and `title` → "no block", `permissions` and `trustedWorkspaces` → "no
rule", `showTips` → "on", `enableTerminalSandbox` / `hideActiveItems` /
`vimInsertFirst` → "off").

**The defaults table has one owner.** It used to live in
`internal/printmode` (the `/config` dump's own copy); it moved down to
`internal/core/settings/defaults.go`, because the normalisation needs it
and `internal/printmode` is an entry surface above every tier. The print
mode asks the tier-1 package now (`settings.Default(key)` and
`settings.DefaultString(key)`) — there is no second copy and no alias.

### A tabbed panel: `/accounts` (cycle 361)

The reference's panels are single-view. The clone's `/accounts` panel has
**two**: the accounts the user signed in to, and the **Pool** tab — the
account-routing policy that decides which of them serves a turn. The tab bar
is the `/resume` picker's own: the active tab is bold, underlined and blue, the
inactive one is the separator grey, and the row ends with *"(tab to cycle)"*.

`/pool` is the same panel opened on the Pool tab, so the policy has a command
of its own as well as a place in the account list.

The rules that make it work:

- **The cursor belongs to the view.** `m.panel.cursor` is shared by every
  panel kind, so a tab change resets it — the Pool tab opens on its first row,
  the account list on its first account.
- **The panel owns every key.** The Pool tab turns `←/→` into "change this
  value" and `enter` into "edit this field", so its handler runs *before* the
  generic list navigation (`internal/cliapp/slash_panel_keymap.go`) and never
  falls through to it.
- **A change is written out at once.** The policy is read per turn, so a
  policy changed in the panel is the policy the next turn runs on. See
  [`accounts.md`](accounts.md) for the writer and the router.

Report: `docs/cycles/cycle-361-account-pool-panel/deliverable.md`.

## The start-up memory trim (`internal/infra/memtrim`, cycle 363, agy 1.4.10)

【一手】 agy 1.4.10: "Improved memory use shortly after startup: the CLI
now returns about 100 MB of memory left over from startup to the operating
system 15 seconds after the interactive UI opens; print and headless modes
are unaffected."

The interactive UI is where the memory is: the start-up path builds the tool
catalogue, the plugin registry, the prompt and the banner before the first
frame, and most of it is dead once the first turn is on screen. The Go
runtime keeps those pages for the next allocation instead of handing them
back, so the process looks like it is holding a hundred megabytes it is not
using.

`runtime/debug.FreeOSMemory` is the call that gives the pages back — it runs
a collection and then returns as much of the freed heap to the OS as it can.

| what | where |
|---|---|
| the delay (15 s) | `memtrim.Delay` |
| the trim itself | `memtrim.Release` / `memtrim.After` (the cancellable schedule) |
| the only arming site | `internal/cliapp/tui_entry.go` — `runLiveTUI` |

The trim is armed **only in the interactive TUI**, which is the reference's
own scope: print and headless modes are explicitly unaffected, so arming it
there would be a behaviour the reference does not have. `memtrim.After`
returns the cancel function, and the entry point defers it, so a session that
ends before the delay does not leave a timer behind.

Report: `docs/cycles/cycle-363-agy-1.4.10-alignment/deliverable.md` §2.

## The scrollback (cycle 363, agy 1.4.10) — **open**

【一手】 agy 1.4.10: "Improved streaming performance: the CLI now streams
model output into the terminal scrollback instead of redrawing the whole
conversation, and uses about 70% fewer bytes on the wire."

The reference owns the mechanism in its own view layer, and the clone can
see it in the 1.4.10 symbol table:

| reference symbol | address |
|---|---|
| `jetski/cli/viewport.InlineStrategy.FlushToScrollback` | `0x102aeb830` |
| `jetski/cli/viewport.InlineStrategy.CommitScrollback` | `0x102aec2f0` |
| `jetski/cli/viewport.buildScrollbackContent` | `0x102aec400` |
| `jetski/cli/viewport.prepareScrollbackContent` | `0x102aecaa0` |
| `jetski/cli/viewport.computeSplitPoint` | `0x102aec380` |
| `model.(*ConversationModel).pushToScrollback` | `0x102b68a00` |

The shape is: the live region is an **inline** strategy over the terminal's
scrollback, and a completed turn is *committed* into it — the content is
split at a computed point, the finished part is written to the scrollback
once, and only the unfinished tail stays in the live region.

The clone **does not implement this yet**, and the reason is structural
rather than a missing feature:

- The clone's TUI renders through **bubbletea v2** (`charm.land/bubbletea/v2`
  v2.1.0). Its renderer (`cursed_renderer.go`) has **no** notion of a
  scrollback — the string "scrollback" does not appear in it — so the
  terminal's own scrollback is never written to; the alternate screen is
  used instead (see *The rendering mode* above).
- The clone's turn output therefore **redraws the whole conversation** on
  every frame, which is the half of the 1.4.10 note the clone does not
  match.
- The "70% fewer bytes on the wire" half is the reference's *transport*
  change (streaming deltas instead of whole-message payloads). The clone's
  CloudCode dialect (`geminicode/`) carries its own framing and was not
  changed by this cycle.

To close the gap the clone would need a renderer it owns — one that writes
to the terminal's scrollback directly and keeps a live region on top of it —
which means replacing or wrapping bubbletea's renderer rather than
configuring it. That is a separate cycle.

Report: `docs/cycles/cycle-363-agy-1.4.10-alignment/deliverable.md` §1.

---

## Model Contract, Panel Registry, and State Ownership (Cycle 382)

In agy 1.4.12, the TUI is composed of 49 distinct models, a shared store manager,
and a `baseModel` struct that provides 7 inherited default methods across the 10-method
Model interface (`Init`, `Update`, `View`, `Store`, `Layout`, `UIPhase`, `Keybindings`,
`ActionFromMsg`, `HasArtifacts`, `SetLayout`).

### The three-tier split

1. **`internal/ui/tuimodel/` (Tier 5)**:
   - `Model`: the 10-method interface matching the reference model contract.
   - `Base`: struct supplying default implementations of the 7 inherited methods, matching `baseModel`.
   - `Layout`: exact 7-metric vertical frame metrics (`PromptHeight`, `InputAreaHeight`, `PendingLineHeight`, `HintHeight`, `BtwHeight`, `SubagentAlertHeight`, `StatusLineHeight`).
   - `UIPhase`: the canonical 26-phase enum recovered from agy 1.4.12's binary.

2. **`internal/ui/panelregistry/` (Tier 5)**:
   - Eliminates hardcoded `switch m.panel.kind` dispatches across the host (`slash_panel_keymap.go`, `slash_panel_routing.go`, `slash_viewer_spec.go`).
   - Replaces them with a dynamic `Registry` where handlers implement `Lines`, `HandleKey`, and `Spec`.
   - Populated at host startup, ensuring zero host imports inside Tier 5.

3. **`internal/app/tuistore/` (Tier 4)**:
   - Extracts session state that outlives individual frames from `runMode`:
     - `Selection` & `InputSelection`: mouse and keyboard selection ranges.
     - `Bash`: in-flight shell command execution, preemption, generation, and output buffer.
     - `Compaction`: auto-compaction spinner frames and token telemetry.
     - `Queue`: prompt queue mode and stream queue buffers.
     - `Tokens`: session and last-turn token totals.


---

## Process-global colour and width state (and the tests that leaked it)

Three pieces of rendering state are **process-global**, not per-model. They are
correct in a single-session process, but in a test binary — where hundreds of
`RootModel`s share one process — a test that sets one and does not restore it
changes what every later test renders.

| global | setter | scope |
|---|---|---|
| the palette's live scheme | `palette.SetScheme` | frame-scoped in production: `Update` and `View` each `PushScheme`/pop |
| the markdown renderer's scheme | `mdrender.SetColorScheme` | process-wide; **no** push/pop exists |
| the markdown renderer's width | `mdrender.SetCurrentWidth` | process-wide; only a fallback when a render is given width ≤ 0 |

### The rule

**A constructor must not set the palette's global.** `RootModel` construction
builds the prompt styles from the configured scheme directly, and sets
`mdrender`'s scheme (which has no frame-scoped form, so the constructor is its
only chance). It must *not* call `applyThemeLive`, which also sets the palette
global: that is licensed only inside a frame, and doing it at construction
leaves the whole process — every later render outside a frame, and every later
test — wearing a scheme nobody selected. `TestNewRootModelInstallsTheScheme
WhereItBelongs` pins both halves.

**A rendering test must give its model a size.** `tea` delivers
`WindowSizeMsg` before a user can type, so a real session always has one.
A test model left at `width == 0` makes every render fall back to
`mdrender`'s process-global width, so its wrapping silently depends on whatever
another test pinned. Set `m.viewport.width/height` explicitly.

**A test that exercises the credential must isolate the account registry.**
`backendselect.HasOAuthToken` and `rclink.ActiveAccount` read
`~/.openagy/accounts.json` (or `$OPENAGY_ACCOUNTS_CONFIG`). `ANTIGRAVITY_HOME`
does **not** cover it. On a signed-in developer's machine an unisolated test
sees a real account, which changes both the `/login` short-circuit and the
remote-control card's URL form. Set `OPENAGY_ACCOUNTS_CONFIG` to a path inside
the test's own `t.TempDir()`.

### Asserting on a hard-wrapped URL

The remote-control card wraps its link into one transcript row per
`urlchunk` chunk, so only the **first** row carries `https://`. Two helpers
must therefore agree with the card, not with intuition:

- `linkRows` follows the URL *run* (first row mentioning a URL, then the
  indented space-free continuation rows). Matching on `https://` alone drops
  the continuations and truncates every wrapped link.
- `transcriptContainsURL` joins the expected chunks with the newline that
  separates the rows. Joining them with nothing can only match a URL that fits
  on one row.

Because the card resolves the account at render time, a test must ask the same
question at assertion time (`renderedBrowserURL`) rather than hard-coding the
chooser form — otherwise the expectation depends on ambient account state.

### Checking this class of bug

Run the package with `-shuffle=on` across several seeds. Sequential order can
hide a leak entirely: the leaked state only reaches a test that runs *after*
the setter. `-shuffle` is the test that the fixes hold.
