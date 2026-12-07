# Web `/debug/` diagnostics

The local Web host exposes an independent, read-only diagnostics workbench.
It does not modify or depend on the reference chat bundle.

## Open the workbench

Start `pigasus web` and use the printed local address and **Secret**:

```text
http://127.0.0.1:<port>/debug/?token=<server-secret>
```

The token is required even on loopback, even when ordinary static pages allow
anonymous access. Treat it as a credential: do not paste the authenticated URL
into tickets or shared logs. After startup the page removes the token and
fragment from the address bar, removes its bootstrap meta element, and keeps
its JavaScript copy only in module memory. The transport also bootstraps a
SameSite=Strict session cookie after validating the token. No browser storage
is used. URL cleanup cannot erase credentials already recorded by an external
proxy or browser history service; prefer an existing authenticated session.

A credential-free deep link is `/debug/?conversation=<id>&view=requests`.
Without a conversation, choose one in the selector. An unknown explicit ID
stays selected and shows an error; it never silently selects another session.
Requests and Logs remain process scoped regardless of the selected ID.

> [!WARNING]
> Request headers and URLs are sanitized, but retained bodies can contain user
> prompts, file contents, tool results or secrets. Do not expose diagnostics
> publicly. The gate accepts only the server's token and expected browser
> origin; anonymous-page, loopback and tunnel exemptions do not apply.

## Evidence in the seven views

| View | Current evidence and limits |
|---|---|
| Summary | Retained conversation identity, model, running state, trajectory size, pending-message/background-task counts and prompt-capture metadata. Request health remains process scoped, not attributed to the selected conversation. |
| Logs | A bounded tail of the current process's configured log. Only metadata is listed; open a row to fetch its text. Filtering searches listed metadata, not unfetched log bodies. No caller-selected file path is accepted. |
| Prompt | Most recent actual provider projection captured immediately before generation, after checkpointing. System prompt, declarations and structured history are retained separately. This is not a reconstructed historical prompt or necessarily the final HTTP request. Child actor projections are not mislabeled as parent captures; separate child captures are not currently exposed. |
| Wire | The conversation's model calls in order, as a collapsible tree: the system prompt, the tool declarations and every message, each identified by a digest and readable on demand. Each call is compared with the previous one, and the comparison is stated: whether the fixed prologue moved, whether the list only grew, the index of the first changed message, and how many leading messages a provider's prompt cache could still reuse. The legacy `turns` value counts tool-enabled model calls, not user turns. A no-tools call does not by itself establish compaction. Prefix comparisons are diagnostic heuristics, not confirmed upstream cache hits. Retention and comparisons share `internal/core/wirehistory` with TUI; each dispatcher owns an isolated store. |
| Trajectory | The execution dispatcher's retained steps and status. Lists omit step bodies; opening a step retrieves its retained JSON. |
| Requests | Retained process wire ring, including other sessions, retries and subagents. Conversation attribution is unknown. Generation-qualified IDs prevent recorder resets from pointing old links at new requests. TTFT percentiles and weighted throughput use shared Go calculations, not JavaScript recomputation. Recording is opt-in and armed by the dispatcher constructor that `pigasus web` and `pigasus serve` share, before any backend client exists. A host that builds its own dispatcher without arming it reports the view as unavailable with that reason, instead of serving an empty list that would read as "no requests happened". |
| Context | Text estimate of the latest captured provider projection, effective checkpoint-policy window budget and their ratio. The window can include catalog/default fallback values; it is not a claim about a provider's independently verified advertised limit. Images make the active estimate unavailable rather than fabricating their cost. |

The text estimate uses the same byte-count arithmetic as checkpointing:
message content/tool-call arguments plus system prompt and encoded tool
declarations. It is labeled **estimated**, not provider-reported tokenization.
The ratio is **derived** and describes that captured model call, not continuous
live occupancy after subsequent tool results arrive.

**Execution accounting is reported by the host, not derived.** The turn
path reports turn boundaries, the provider usage of each model call and every
applied checkpoint through `ObserveExecution`, and the snapshot renders them as
`summary.turn`, `summary.lastError`, `context.providerUsage`,
`context.cumulativeUsage` and `context.compactionEvents`.

- `turn` is the count of turns the host started for the conversation, its
  status, and its start/end times.
- `lastError` carries the last failed turn's message. An available field with
  a null value means a turn ran and did not fail; it is not the same fact as
  "nobody captured this".
- `providerUsage` is the last model call's usage; `cumulativeUsage` sums every
  call the host reported in this process. Neither is the process wire ring's
  total, which includes other conversations, retries and subagents.
- `compactionEvents` lists the checkpoints that replaced the context, with the
  reason the policy recorded. The list is bounded; `truncated` says the count
  is larger than the retained events.

A host that does not report execution facts (the Unix-socket and foreground
daemons) leaves all five fields explicitly unavailable, and historical sessions
without a capture, evicted bodies and unavailable logs are likewise
distinguished from numeric zero.

## Resource bounds and reading behavior

- Prompt store: at most 32 captures across dispatchers/conversations, 1 MiB
  retained text per capture, 128 KiB per text body, 256 entries per category.
- Request recorder default: 500 exchanges; each side retains at most 128 KiB.
- Log tail: at most 256 KiB read, at most 256 retained line entries.
- Lists: default 100 rows, maximum 256; cursors are bound to evidence revisions.
  When evidence changes, an expired cursor produces an error; use First page.
- IDs are controlled resources, not paths. Eviction/reset returns not-found;
  truncated data is labeled and cannot be recovered through this API.

The page uses serial short polling with a two-second delay after settlement,
error backoff, cancellation/stale-response checks, pause and hidden-page
suspension. Opening the body reader freezes polling and keeps the loaded text
stable. Raw is retained evidence; JSON pretty-printing is optional. Text is
escaped, never injected as HTML. Copy failures are visible.

## API and host modes

All endpoints are under `/__agy/api/diagnostics/v1/`; only GET/HEAD are allowed.
The envelope includes schema version, generation time, revision, scope and
availability. The API and documents use no-store; the document has a same-origin
CSP with a hash-authorized import map, not unsafe-inline.

| Endpoint | Parameters / purpose |
|---|---|
| `capabilities` | Backend mode, per-view availability/scope, limits, sensitive-body warning |
| `conversations` | Bounded selector metadata; `cursor`, `limit` |
| `snapshot` | `conversation`; Summary/Context facts without large bodies |
| `prompt` | `conversation`; lazy-body references for sections/tools/history |
| `trajectory` | `conversation`, `cursor`, `limit`; retained step metadata |
| `requests` | Optional `scope=process`, `cursor`, `limit`; no conversation filtering |
| `requests/<generation>-<sequence>` | Saved request/response evidence |
| `logs` | Optional `scope=process`, `cursor`, `limit`; fixed current-process source |
| `body` | Controlled `id`, plus `conversation` for conversation evidence |

Authenticated CLI clients can send `Authorization: Bearer <server-secret>`.
Browser-origin metadata, when present, must match the actual request origin;
forwarded proxy headers confer no trust.

- Native local/LAN Web and reusable `NewWebHandler`/`NewAPIHandler` use the
  execution dispatcher, not a separate synthetic diagnostics session.
- `--api-only`: API exists, page is 404.
- `--ui-only`: static shell exists; capabilities explicitly report no backend.
- Reference backend: the host reserves its own `/debug/` page before reference
  asset fallback; runtime diagnostics report unavailable, not invented parity.
- Cloud tunnel REST access is **not validated or promised**. No protocol or
  authentication boundary is bypassed to make this GET API traverse a tunnel.

## Maintenance and verification

Embedded Preact 10.26.4 and HTM 3.1.1 are pinned, licensed and hash-verified.
There is no runtime CDN/npm dependency. See the
[frontend maintenance notes](../../internal/rcfrontend/debug/README.md).

```sh
python3 internal/rcfrontend/debug/vendor.py --verify
node --check internal/rcfrontend/debug/assets/app.js
node --check internal/rcfrontend/debug/assets/runtime.mjs
node --check internal/rcfrontend/debug/tests/browser.mjs
node --test internal/rcfrontend/debug/tests/runtime.test.mjs
go test ./internal/features/checkpoint ./internal/remotecontrol ./internal/rchost \
  ./internal/rcfrontend ./internal/core/wirelog ./remotetransport \
  ./internal/ui/views/debugpanel -count=1
go test -race ./internal/remotecontrol ./internal/rchost -run '^TestDiagnostics' -count=1
make arch
make build
DEBUG_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' \
  go test ./internal/rcfrontend -run '^TestDebugBrowser$' -count=1 -v
```

The optional Chrome test uses real embedded assets over HTTP with synthetic API
fixtures. Host tests separately execute an actual Actor turn with a scripted
provider and fetch the retained prompt/context through authenticated HTTP.
Neither is a live external-provider or cloud-tunnel acceptance test. Without
`DEBUG_CHROME`, the optional browser test is skipped. If HTTP navigation is
blocked or hangs, report the failure rather than disabling browser security,
proxy/network policy, or substituting a file bridge.
