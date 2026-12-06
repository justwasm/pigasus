# Model routing and the provider configuration

> Which transport a model gets, the shape of `providers.json`, and the one writer that edits it.

## Model routing (`internal/cliapp/run.go`, cycle `provider-config-gateway`)

There are **two real transports**, and the selected model decides which one runs:

| The model is… | Transport | Endpoint |
|---|---|---|
| in the reference's catalogue (Gemini / Claude / GPT-OSS) | `backend.CloudCodeClient` | `https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse` |
| configured by the user | `backend.GatewayClient` | the configured endpoint: `<base>/chat/completions` (OpenAI) or `<base>/v1/messages` (Anthropic) |

`internal/infra/backend/backendselect`'s `PickWithLog` (called from
`internal/cliapp/run.go`) does the split at startup; the TUI
does it again on every `/model` change through `runMode.backendFor`
(`syncBackendForModel`). An explicit `--backend gateway` /
`OPENAGY_BACKEND=gateway` still forces the configured endpoint. `--backend cloudcode`
(`google`, `gemini`, `cc`) forces the official path. A model nobody configured
lands on the shim **with a warning that names `providers.json`** — answering
from the shim without saying so would look like a working model.

**The catalogue is configuration.** `~/.openagy/providers.json` (the
configuration home — `~/.openagy`, or `$OPENAGY_CONFIG_HOME`) holds one
entry per provider: the endpoint, the credential (`$NAME` is expanded from the
environment), the wire protocol (`openai` | `anthropic`) and the models that
provider serves. That file is the **only** *provider* configuration shape — the
legacy flat `~/.openagy/models.json` has been retired (read path, write
path and the `agw` provider-type alias with it; report:
`docs/cycles/legacy-config-retirement/`). `cli.ReferenceModels()` is
the *pure* reference catalogue; `cli.ModelCatalogue()` merges the configured
models in (reference rows first, configured rows sorted by id). The transport
has **no** built-in endpoint, credential or model — an unset endpoint is an
error, not a fallback. Report: `docs/cycles/provider-config-gateway/`.

**The services the clone itself talks to are a *different* file.**
`~/.openagy/config.json` carries the named service endpoints — the
CloudCode host, the OAuth2 token endpoint, the companion origin, the browser
Origin allowlist and the rest. `providers.json` answers *"which model talks to
which provider"*; `config.json` answers *"which service does the clone itself
talk to"*. See [`endpoints.md`](endpoints.md).

The CloudCode wire was transcribed from live 1.4.3 traffic (report:
`docs/cycles/cloudcode-model-switching/`). Five things are load-bearing:

- **`daily-` matters.** `cloudcode-pa.googleapis.com` answers 429 for this
  account; `daily-cloudcode-pa` answers 200. The proxy's upstream
  is the prod host, which is why it looked quota-exhausted.
- **`sessionId` is a JSON string**, not a number
  (`400 Invalid value at 'request.session_id' (TYPE_STRING)`).
- **Tool results are model-role contents** with
  `functionResponse{id,name,response:{output}}`, and the model's
  `thoughtSignature` is replayed on the `functionCall` part. Signatures are kept
  in memory per client.
- **Function declarations must be unique.** The clone advertises
  `invoke_subagent` twice (its catalogue + PiG); Gemini rejects the whole
  request. The transport keeps the first per name.
- **macOS token = keychain, not the files.** The reference stores the live token
  in the login keychain (`gemini`/`antigravity`); the on-disk cascade can be a
  stale fixture. The client prefers the keychain and refreshes there.
- **Reasoning is wrapped, not dropped.** CloudCode sends reasoning as
  `thought:true` text parts (Claude does; Gemini Flash's measured turns return
  only signature-only parts). The transport wraps each run in the reference's
  `<think>…</think>` markers, which is what `internal/agent.Sanitizer` already
  consumes for MiniMax — the TUI renders `▸ Thought for …` and ctrl+o expands
  the body, while print mode strips it.

The built-in catalogue follows current availability rather than retaining retired
reference defaults. **Gemini 4 Hydrogen (High)** is the default model; its
XHigh, High, Medium and Low tiers are available without `AGY_ADC_AUTH` or
`GEMINI_API_KEY`. **Gemini 3.8 Flash is retired** and is not listed as a
selectable built-in model. A saved selection that no longer resolves falls back
to the default with the existing unavailable-model warning. Models explicitly
configured in `providers.json` remain selectable, including an operator's own
model with a retired built-in name.

The remaining built-in families include `gemini-3.7-flash-{high,medium,low}`,
`gemini-3.6-flash-{high,medium,low}`, `gemini-3.1-pro-{high,low}`,
`claude-sonnet-4-6`, `claude-opus-4-6-thinking` and `gpt-oss-120b-medium`.
Neon and Carbon retain their ADC/API-key gates; other advertised-but-unavailable
rows retain their explicit plan reasons in
`internal/features/models/catalog.ReferenceGatedModels`.

Historical catalogue captures are documented in
`docs/cycles/model-catalogue-argon-gate/`.

The three Gemini families the documentation names (`official-docs/models.md:23-25`)
are **Enterprise-only**, and the server's catalogue for a free account does not
carry them (`out/refbackend-custom-models/available_models.json`). The
reference's own catalogue is server-driven — it prints them when the account's
server advertises them — while the clone's is static and carries no plan
dimension, so a turn pinned to one of them fails **at the server**, not in the
clone. Their ids are recovered, not guessed: 【一手】 agy 1.4.2's own `agy
models` output and 【strings】 agy 1.4.12's tier table. Report:
`out/model-catalogue-3x/`.

### Undocumented ids (`internal/features/models/catalog/undocumented.go`)

The CloudCode endpoint answers a few ids the reference's catalogue has no row
for: the model is served, the vendor picker simply never draws it. The table
ships one of them today:

| Wire id | Label | Where it comes from |
|---|---|---|
| `gemini-4-hydrogen-sonar` | Gemini 4 Hydrogen (Sonar) | 【一手】 2026-11-17: a Jio account reached through a reverse-proxied CloudCode host answers it; the vendor tier table has no `sonar` tier and `agy models` prints none |

Sonar is an **additional** model, not an alias or replacement for ordinary
Hydrogen. It is enabled by default on stock, loopback and reverse-proxied
CloudCode hosts. `OPENAGY_UNDOCUMENTED_MODELS=0|false|off|no` explicitly hides
the undocumented rows; it does not disable ordinary Hydrogen. Being listed
means selectable by this client, not that every account has upstream access;
a server-side permission or account suspension still fails the request.

When enabled, Sonar's base row and XHigh, High, Medium and Low tier rows appear
in `/model` and `pigasus models`. The base id resolves to the default tier;
`--effort` selects an offered tier. The dispatch sends it to CloudCode
(`catalog.ReferenceServedModels`, consumed by `backendselect.IsReferenceModel`)
rather than falling through to an unconfigured endpoint. Sonar remains outside
`ReferenceModels()` and is appended as an extension.

```sh
# Ordinary Hydrogen is the default, and Sonar is independently selectable.
pigasus --model gemini-4-hydrogen-sonar -p "ping"

# Hide Sonar while retaining ordinary Hydrogen.
OPENAGY_UNDOCUMENTED_MODELS=0 pigasus models
```

---

## The per-model budget (`internal/features/models/modelctx`, cycle `303-cascade-model-profiles`)

Every model the clone builds a handle for carries a **window** and a
**reserve**. `internal/features/models/modelctx.For(modelID)` returns both, and it reads
**two** sources, in this order:

1. **The reference's own catalogue.** agy 1.4.8 embeds a
   `model_profiles.json` (57 984 bytes at file offset `0x9ab160a` of the
   Mach-O) that carries one `CASCADE_USE_EXPERIMENT_CHECKPOINTER` payload
   per model family, the alias map folding the model ids onto those
   families, and the per-profile variant payloads. It is committed at
   `internal/features/models/modelctx/testdata/model_profiles_1.4.8.json` and mirrored by
   `internal/features/models/modelctx/profiles.go`.
2. **The server's catalogue**, as captured at 1.4.4
   (`docs/cycles/model-catalogue-argon-gate/fetchAvailableModels_1.4.4.json`)
   — the fallback for the models the embedded catalogue does not carry.

The two agree on every number the clone uses:

| | the rule |
|---|---|
| **window** | `min(model input limit, checkpoint max_token_limit)` — the checkpoint's limit is ignored when the checkpoint is disabled |
| **reserve** | the checkpoint's `max_output_tokens`; for a model with no checkpoint experiment, the catalogue's own output cap |

Normal **Gemini 4 Hydrogen**, including its four reasoning tiers, publishes
**1,048,576 input tokens**, but its effective checkpoint window is **512,000**
with a **32,768-token reserve** (479,232 tokens before that reserve). The
captured Hydrogen family row in
[`devutils/tuialign/fixtures/models.json`](../../devutils/tuialign/fixtures/models.json)
identifies `MODEL_PLACEHOLDER_M529`; the current pinned
[`model_profiles_1.5.25.json`](../../internal/features/models/modelctx/testdata/model_profiles_1.5.25.json)
folds that enum onto `M432`, which supplies the checkpoint numbers. This is
normal Hydrogen's metadata, not an alias of Sonar's context policy. Configured
models using retired 3.8 IDs or labels retain their configured budgets rather
than inheriting historical builtin profiles.

The table is pinned to **agy 1.5.20**'s document
(`testdata/model_profiles_1.5.20.json`: 13 families, 56 aliases). Its numbers
at that baseline:

| family | window | reserve | hard limit |
|---|---|---|---|
| `gemini-3.8-flash-*` (`M318` group) | 256 000 | 32 768 | 223 232 |
| the 512 K `SAME_MODEL` families (`M417`, `M432`, `M465`, `M537`, `M667`) | 512 000 | 32 768 | 479 232 |
| the Claude 4.6 family (`M26` group) | 160 000 | 16 384 | 143 616 |
| `gpt-oss-120b-medium` | 80 000 | 8 192 | 71 808 |
| `gemini-2.5-flash` (and `M18`) | 128 000 | 16 384 | 111 616 |

【一手】 the `SAME_MODEL` families' reserve went 16 384 → 32 768 at 1.5.19, so
their hard-limit checkpoint fires 16 384 tokens earlier than it did at 1.5.3.
`gemini-2.5-pro` no longer resolves to a **profile**: `MODEL_GOOGLE_GEMINI_2_5_PRO`
left the alias map at 1.5.19. It keeps a 128 000 / 16 384 budget because the
catalogue entry still carries its own checkpoint numbers, but it now takes the
policy's no-profile fallback rather than a shipped payload. A model the clone
cannot name falls back to `modelctx.DefaultContextWindow`; a **configured**
model takes its numbers from the user's own `context_window` /
`default_max_tokens`. Picker-generated reasoning-tier labels (for example
`Custom Sol (High)`) resolve through the same configured tier rows as model
IDs, so diagnostics and compaction retain the model's window, output reserve
and configured threshold instead of falling back to the unknown-model defaults.

`MODEL_PLACEHOLDER_M578` is the one family the document ships without a
checkpointer payload, so it has no `profiles` entry — the reference's fallback
(`Model %s is falling back to a default checkpoint config.`) is what a model on
it gets, and `TestEveryAliasResolvesToAProfile` allows exactly that one miss.

The checkpoint configuration itself is mirrored too — the profile table, the
alias map, the `claude-1m_840k` variant (an 840 000-token window for
`MODEL_PLACEHOLDER_M400`), the validator (the reference's four messages,
byte for byte) and the clamps — `internal/features/models/modelctx/validate.go`.
The table is re-derived from the pinned document by `profiles_test.go`, and
`profiles_1519_test.go` records the 1.5.3 → 1.5.19 delta. The
**cascade runtime** (the planner/executor split, the steps, the trajectory)
is still not implemented; see
[`docs/guide/compaction.md`](compaction.md) and
`docs/cycles/cycle-303-cascade-model-profiles/deliverable.md`.

**Known gap:** the binary's string table carries a newer model catalogue
than the clone's static one (`gemini-4-argon-{high,medium,low}`,
`claude-opus-5-5-*`, `gemini-3.1-pro-*`), and the mapping from those slugs
to the binary's model enums is **not resolved**. Until it is, the 840 000
variant is unreachable through `For()`.

---


## The per-model marker: `supports_images` (`internal/features/models`, cycle `model-image-marker`)

A model entry may say it takes pictures:

```json
{"id": "minimax-m3", "name": "MiniMax M3", "model": "MiniMax-M3",
 "context_window": 1000000, "supports_images": true}
```

The marker is a **pointer** in the Go shape (`ProviderModel.SupportsImages
*bool`, `models.Model.SupportsImages *bool`): "not stated" is an answer of
its own. A model that says nothing carries **no key at all**, and the
catalogue's family table decides for it (`internal/remotecontrol/
model_mime_types.go` — gemini / claude / gpt-4o / gpt-5 / the MiniMax M3
generation take pictures, gpt-oss does not). A **stated** value is the user's
answer and nothing overrides it: `false` turns the capability off for a
family the table would have enabled, `true` turns it on for a family the
table knows nothing about.

Three front-ends write it:

| Front-end | How |
|---|---|
| `~/.openagy/providers.json` | the `supports_images` key — hand-edited |
| `agy model add <id> --provider <p> --supports-images` | the flag; `--supports-images=false` states the opposite, and **not passing the flag keeps the file's value** |
| the `/provider` TUI panel | the generic JSON editor writes the key like any other |

crush's own model list carries the same marker per model
(`catwalk.Model.SupportsImages`, json `supports_attachments`), and its UI
reads it off the selected model the same way — the clone mirrors that
shape.

**Why the marker exists at all:** the Web UI's attachment check reads one
field — the model config's `supportedMimeTypes` — and an *absent* map reads
as an *empty* one, which refuses every picture ("Selected model does not
support this media type"). A model that takes pictures has to say so.

The chain, end to end:

```
providers.json → models.ProviderModel.SupportsImages
               → models.Model.SupportsImages           (ProviderConfig.Flatten)
               → remotecontrol.ModelInfo.SupportsImages (rchost.hostListModels)
               → GetUserStatus's clientModelConfigs → supportedMimeTypes
```

Report: `docs/cycles/cycle-331-model-image-marker/deliverable.md`.

---

## The per-model attributes (`internal/features/models`, `internal/remotecontrol`, cycle `model-config-alignment`)

The image marker grew into a **set of per-model attributes**. The names are
the reference's own — the `ClientModelConfig` proto (21 fields, field
numbers in the table below) — so the field the Web UI reads is the field
the reference sends.

| Config key (`providers.json`) | Go shape | Wire field (`ClientModelConfig`) |
|---|---|---|
| `supported_mime_types` | `[]string` | 18 `supported_mime_types` → `supportedMimeTypes` |
| `supports_images` | `*bool` | the shorthand of the above |
| `disabled` | `bool` | 4 `disabled` |
| `quota_info` | `*QuotaInfo` | 15 `quota_info` → `quotaInfo` |
| `quota_info.remaining_fraction` | `*float64` | `quotaInfo.remainingFraction` |
| `quota_info.reset_time` | `string` | `quotaInfo.resetTime` |
| `supports_thought_circulation` | `*bool` | 19 `supports_thought_circulation` |
| `model_url` | `string` | 20 `model_url` |
| `tag_title` | `string` | 16 `tag_title` |
| `tag_description` | `string` | 17 `tag_description` |
| `effort_supported` | `*bool` | — (the clone's own list field; the picker never reads it) |

`model_id` (21) is **derived**, not configured: it is the upstream model
id (the `model` key). The file already has `id` (the catalogue handle)
and `model` (the upstream name) — a third id field would only confuse.

The **decision order** for each attribute:

| Attribute | 1st | 2nd | 3rd |
|---|---|---|---|
| media types | the configured list | `supports_images` | the family table |
| the tag line | the configured words | the id's guess (`flash` → "Fast") | — |
| the reasoning level | `effort_supported` | the clone's default (`true`) | — |
| disabled | the configuration only | — | — |

**proto-JSON's rule on the wire: a field that holds its default is not
emitted.** `disabled: false` is absent, an empty `supportedMimeTypes` is
absent, an empty `modelUrl` is absent — exactly as the reference's own
catalogue answers (`out/ide-language-server/live/reference/GetUserStatus.json`).
The frontend reads an absent field as "not set", so the bytes differ but
the behaviour does not.

`quotaInfo.resetTime` is spelled **protojson's** way
(`"2026-10-25T22:33:00.530076Z"` — 0, 3, 6 or 9 fractional digits), not
the configuration's own string. A string protojson cannot parse is passed
through unchanged.

### The alignment with the picker's mapper

The Web UI maps every model config through **one** function — the `Rk`
mapper in `internal/rcfrontend/assets/main.js`. It reads **11** fields
(the ten it names, plus `provider`):

`label` · `modelOrAlias` · `provider` · `disabled` ·
`supportedMimeTypes` · `quotaInfo` · `tagTitle` · `tagDescription` ·
`supportsThoughtCirculation` · `modelUrl` · `modelId`

The clone used to fill **five** of them. It fills all of them now, and
`internal/remotecontrol/model_config_alignment_test.go` pins both
directions: every field the picker reads has a source, and the clone
emits nothing the picker cannot use.

What the picker *does* with them:

- `disabled` — the entry is filtered out (`filter(b => !b.disabled)`). It
  is the **picker's** field, as in the reference: the clone's own
  `--model` list still offers the model.
- `quotaInfo` — `remainingFraction` of 0 with a `resetTime` in the
  future is the model the picker warns about.
- `tagTitle` — the badge under the model's name; the title `NEW` is what
  the picker looks for when it marks a model as new.
- `supportedMimeTypes` — the attachment check (`b.get(c) === true`), and
  the microphone button (the frontend's audio list is
  `audio/wav … audio/webm;codecs=opus`, so an `audio/webm` entry enables
  voice input).
- `supportsThoughtCirculation` and `modelUrl` — read by the mapper and
  used by nothing yet; the clone sends them for the field set's sake.

The chain, end to end:

```
providers.json → models.ProviderModel.*        (the attributes)
               → models.Model.*                 (ProviderConfig.Flatten)
               → remotecontrol.ModelInfo.*      (rchost.hostListModels)
               → GetUserStatus's clientModelConfigs (model_config_fields.go)
```

The front-ends:

| Front-end | How |
|---|---|
| `~/.openagy/providers.json` | the keys above — hand-edited |
| `agy model add <id> --provider <p> --supported-mime-types … ` | the flags; **not passing a flag keeps the file's value**, and `--flag=false` states the opposite |
| the `/provider` TUI panel | the generic JSON editor writes the keys like any other |

The flags: `--supported-mime-types` (comma separated) · `--disabled` ·
`--quota-reset-time` (RFC 3339) · `--quota-remaining-fraction` (a share
of the quota, 0…1) · `--supports-thought-circulation` · `--model-url` ·
`--tag-title` · `--tag-description` · `--effort-supported`. A broken
timestamp or a share above one is rejected at the flag, not at the
picker's screen.

Evidence: `out/model-config-alignment/README.md` (zh-CN).
Report: `docs/cycles/cycle-333-model-config-alignment/deliverable.md`.

---

## The per-model reasoning tiers (`internal/features/models`, cycle `model-reasoning-tiers`)

A **tier** is the reasoning level a model runs at. The reference has one
vocabulary for it — `low` `medium` `high` `xhigh` `max` — and it spells the
tier into the model's own catalogue id: `gemini-4-hydrogen-high` is the
**high** tier of `gemini-4-hydrogen`, and the catalogue lists one row per
tier (`Gemini 4 Hydrogen (High)`).

A model the operator configured has no such id, so it declares its tiers:

```json
{
  "id": "minimax-m3.1-flash",
  "name": "MiniMax M3.1 Flash",
  "model": "MiniMax-M3.1-Flash",
  "reasoning_efforts": ["low", "medium", "high", "xhigh", "max"],
  "reasoning_effort": "high"
}
```

| Key | Meaning |
|---|---|
| `reasoning_efforts` | the tiers the model **offers** — the closed set `low, medium, high, xhigh, max` |
| `reasoning_effort` | the tier it runs at when nothing else says — also the OpenAI `reasoning_effort` hint on the wire |

The canonical vocabulary lives in the leaf package `internal/features/models`
(`EffortLevels`, `IsEffortLevel`, `NormalizeEfforts`, `ValidateEfforts`);
`internal/features/models/catalog.ValidEfforts` is that same list.

### The rows

A model that declares tiers is listed **once per tier**, the reference's own
shape:

```
minimax-m3.1-flash-low     MiniMax M3.1 Flash (Low)
minimax-m3.1-flash-medium  MiniMax M3.1 Flash (Medium)
minimax-m3.1-flash-high    MiniMax M3.1 Flash (High)
minimax-m3.1-flash-xhigh   MiniMax M3.1 Flash (Xhigh)
minimax-m3.1-flash-max     MiniMax M3.1 Flash (Max)
```

The tier rides the **id**, so both pickers work without a frontend change:
the Web UI's picker shows the label it is handed and sends the row's id
back; the TUI's `/model` panel does the same.

The expansion happens at the catalogue layer, not in the registry — the
registry keeps **one entry per configured model** (`List()` is unchanged),
and `models.TierRows(...)` expands the list where a catalogue is built
(`cli.ModelCatalogue()` for the CLI and the TUI panel, `rchost.hostListModels`
for the Web UI).

### The resolution

| The user writes | The catalogue id |
|---|---|
| `--model minimax-m3.1-flash --effort xhigh` | `minimax-m3.1-flash-xhigh` |
| `--model minimax-m3.1-flash` | `minimax-m3.1-flash-<the default tier>` |
| `--model minimax-m3.1-flash-max` | `minimax-m3.1-flash-max` |
| `--model minimax-m3.1-flash --effort minimal` | refused — `minimal` is not a tier |
| `--model minimax-m3 --effort high` (no tiers) | refused — the reference's own conflict error |

The **default tier** is the model's own `reasoning_effort` when that names a
tier, else `medium` when the model offers it, else the first tier — the
reference's own rule ("`--model <name>` without `--effort` picks the model's
server default").

The bare id resolves in the **catalogue** (`cli.ConfiguredModelDefaultLabel`,
consulted by `modelcatalog.CanonicalModelLabel`), because a tiered model is
listed once per tier and its bare id is not a row of its own. That lookup is
load-bearing: a configured model that missed the catalogue fell through to
the reference's default model, and the request went to the **CloudCode
account** instead of the configured endpoint — so the quota that ran out was
the Google account's, not the reader's. The reference resolves a bare id the
same way (`gemini-4-hydrogen` answers `Gemini 4 Hydrogen (High)`).

**The dispatch resolves the same way.** `backendselect` is handed whatever
spelling the caller had — the picker's label, the catalogue id, the upstream
id, or the tier-less label of a tiered model — and resolves it through the
same catalogue path (`catalogueSlug` → `models.Registry.GetByName`, with the
display label and the upstream spelling as the last resort). Its own exact
lookup alone was not enough: a tier-less label such as `DeepSeek-V4-Flash`
has no catalogue row, and the miss silently sent a configured model to the
**shim** — a turn of `mock reply from model=…` that looked like a working
answer (2026-11-14). Only a name nobody configured reaches the shim, with the
`… is not configured` warning.

### The wire

The tier rides the request as the OpenAI dialect's `reasoning_effort` hint.
Three transports carry it:

| Transport | Where |
|---|---|
| the configured transport (`internal/infra/backend/gateway/gateway_request.go`) | `backend.GatewayConfig.ReasoningEffort` → the body |
| the PiG-native provider (`internal/piagentbridge/gatewayprovider_request.go`) | `ProviderConfig.ReasoningEffort` → the body |
| the models package's provider (`internal/features/models/openai.go`) | the model's own `ReasoningEffort` |

The **Anthropic** dialect has no such field, so the hint is dropped there:
the Messages API spells its thinking budget differently.

The operator's own gateway (`https://agw.k0s.io`) **reads** the field: an
unknown word is refused with a 400 whose message names the allowed set —
`low, medium, high, xhigh, max`, the reference's own five words 【一手】
(`out/model-reasoning-tiers/upstream-effort-probe.txt`).

The registry's lookup is tier-aware: `GetByName("minimax-m3.1-flash-xhigh")`
finds the base model and answers with the tier applied, so every existing
caller (the transport, the context window, the catalogue) works unchanged.

### The TUI

The `/model` panel lists the tier rows ✓. The `/effort` **slider** is the
reference's own geometry — three places — so a five-tier model cannot ride
it: the tier is a *row*, and the row's label carries it. The per-turn
runtime level reads the tier from the model's label
(`cliapp.currentEffortName` → `models.TierFromLabel`), and the `--effort`
flag still wins over it.

The `/provider` panel can **declare** the tiers: the "Reasoning tiers" field
(a comma-separated list) writes `reasoning_efforts`, and a tier outside the
closed set is refused before the file is written.

### The flags

`agy model add <id> --provider <p> --reasoning-efforts low,medium,high,xhigh,max`
(also spelled `--reasoning_efforts`) — and `--reasoning-effort <tier>` says
which one the model runs at. `agy model show <id>` prints the tiers.

Evidence: `out/model-reasoning-tiers/README.md` (zh-CN).
Report: `docs/cycles/cycle-335-model-reasoning-tiers/deliverable.md`.

---

## Editing the configuration (`internal/features/models/edit.go`, cycle `provider-model-editor`)

`~/.openagy/providers.json` has **one writer** and **three front-ends**.

| File | What it is |
|---|---|
| `internal/features/models/edit.go` | `Editor` — `List` / `PutProvider` / `DeleteProvider` / `PutModel` / `DeleteModel`, the lock (`<path>.lock`, `O_CREATE|O_EXCL`, 5 s wait, 30 s stale) and the atomic `0600` write |
| `internal/features/models/jsonedit.go` | the ordered JSON object: a write replaces the one field that changed, so the key order and the unknown fields survive |
| `internal/features/models/render.go` | the shared renderers (`SortedProviderIDs`, `MaskAPIKey`, `RenderProviderTable`, `RenderModelTable`, `RenderProviderDetail`, `RenderModelDetail`) |
| `internal/features/models/verify.go` | the verification probe: one request against the endpoint, classified by the HTTP status |
| `internal/features/models/errors.go` | `UpstreamError` / `UpstreamStatus` — the typed upstream failure (the message is unchanged: `upstream 401: …`) |
| `internal/cli/provider_cmds.go` | the `pigasus provider` / `pigasus model` subcommands — **the only** registry CLI since cycle `wrapper-merge` (`providers` is its plural alias) |
| `internal/ui/views/providerpanel/` | the `/provider` TUI panel: its state, its rows, its keys and its writes |
| `internal/cliapp/provider_host.go` | the `/provider` panel's seams: the way out, the verification probe and the writes |
| `cmd/openagy-models/main.go` | the legacy tool, repointed at the provider-centric file |

Six things to know:

- **Merge, not replace.** Every `add` keeps the fields the user did not
  pass. Clearing a field is an explicit act.
- **The credential is never rendered.** `MaskAPIKey` shows `$NAME` verbatim
  and masks a literal as `**** (literal, hidden)`. The panel's credential
  field starts *empty* for a literal and an empty field **keeps** the
  stored value.
- **The mutated child must be re-attached to its parent** (`providers.Set(id, obj)`
  *then* `doc.Set("providers", providers)`). A `DeleteModel` that forgets
  the second call reports success and changes nothing — the bug class that
  `internal/features/models/edit_test.go` exists to catch.
- **`provider` and `model` are the clone's own visible subcommands.** The
  reference's `agy --help` lists twelve subcommands and neither of them; the
  clone's lists eighteen, and the two that *change* the configuration are
  among them (they became visible in commit `78f4a3b9`). The identifier may
  come before or after the flags (`splitPositionalID` knows which flags take
  a value).
- **`/provider` is invocable but *not* listed.** `internal/app/prompt/agyprompt.DefaultSlashCommands`
  holds the built-in slash-command catalogue (**102** at the time of writing —
  the v1.3.5 capture pinned 99, the 1.4.x catalogue grew), and the reference's
  own "↓ 94 more" hint is byte-pinned, so the panel is routed through
  `commandPanels` / `slashHandlers` only. The clone's own tail count is
  *derived* from its catalogue and the scroll position
  (`internal/cliapp/picker_view.go`), not fixed. Keys: `↑/↓`
  navigate, `enter` edit, `a` add provider, `m` add model, `d` delete
  (twice), `v` verify, `esc` exit; the form's `←/→` cycles a choice field
  like `/config`.
- **The credential is verified, like crush.** `v` probes the endpoint with
  the credential **the user has typed** (the probe takes the credential as
  an argument, so an unsaved key is what is probed); a save starts a probe
  too. The probe is one request — a minimal chat completion when the
  provider has a model, a `GET <base>/models` listing when it does not —
  and its verdict is classified by the status (`the credential was
  rejected (HTTP 401)`, `the endpoint could not be reached: …`). The headless
  twin is `agy provider test <id>` (exit code 1 on a failed probe). The
  probe runs as a `tea.Cmd`, so the modal never blocks on the network.
- **The provider type is the *wire dialect*, and there is no alias for it.**
  `NewProvider`'s switch accepts `openai`, `anthropic`, `ollama`, `openrouter`,
  `google` and `custom`. Earlier versions of this clone wrote a tenant name
  into the field (`"provider": "agw"`), and the rename to the generic names
  dropped that value from the switch — every such configuration then failed
  with `models: unknown provider "agw"`, which the `agy` wrapper answers with
  a `502` (and the TUI hangs at *generating*). A read-only alias
  (`legacyProviderTypes`) papered over it for one cycle; it is **gone** now
  that the flat configuration file it belonged to is retired. A tenant that
  wants a label of its own puts it in the provider's `name` field and keeps
  `type: openai`. Report: `docs/cycles/legacy-config-retirement/`.

Report: `docs/cycles/provider-model-editor/`.

