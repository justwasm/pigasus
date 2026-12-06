# Hub mode: the CLI's hidden local server

> `agy --hub --hub-port=<p>` boots a local Antigravity web server. The
> server is the reference's own; this page is what the clone replicates and
> what was measured.

## What it is

Next to the session TUI and the remote-control daemon, the reference CLI
carries a third, undocumented mode. `--hub` starts an HTTP server that

- serves the Antigravity web UI (the same bundle the IDE loads),
- answers the `LanguageServerService` over Connect-RPC (JSON and binary),
- upgrades `/connect-websocket` for the streaming transport, and
- answers `/healthz` and `/auth`.

Everything but the model request stays on that one port, so a browser on the
LAN reaches it with nothing more than a port-forward.

```sh
AGY_ENABLE_HUB=1 agy --hub --hub-port=18318
#   Antigravity server is running.
#   Server version:  2.37.0
#   CLI version:  1.5.22
#   ➜  Open in your browser:  http://localhost:18318/#t=<32 hex>
```

## The two modes

`AGY_ENABLE_HUB` does **not** gate the listener. The server starts either
way; the variable gates only whether the **web UI page** is served.

| Request | `AGY_ENABLE_HUB=1` | unset / `0` / `false` |
|---|---|---|
| `GET /` | 200, the page | 404 plain text |
| `GET /main.js` | 200, the bundle | 404 |
| `GET /healthz` | 200 `{"instanceId":…,"status":"ok"}` | 200 (same) |
| `POST /auth` (good token) | 200 `{"sessionToken":…}` | 401 |
| `POST /exa.…Service/*` (with token) | 200 | 401 |
| banner on stdout | printed | none |
| bind address | `127.0.0.1` | `127.0.0.1` |

Both modes bind the loopback, not `0.0.0.0`: the LAN reach comes from a
forward, which is what the banner tells the user to set up.

`AGY_ENABLE_HUB` truthiness (measured): `1`, `true` and any other non-empty
value except `0`/`false` enable the web UI; `""`, `0`, `false` do not.

## The `/auth` bootstrap

The banner's `#t=<hex>` is a **bootstrap token**. The page reads it from the
URL fragment and exchanges it:

```
POST /auth   {"bootstrapToken":"<#t value>"}
  → 200 {"sessionToken":"<uuid>"}
```

The session token is then presented as `x-codeium-csrf-token` on every
Connect call.

Measured contract:

| Case | Answer |
|---|---|
| good bootstrap token | 200, `{"sessionToken":"<uuid>"}` |
| missing / wrong token | 401, empty body |
| no `Origin` header | 403, `Forbidden Origin` |
| foreign `Origin` | 403, `Forbidden Origin` |
| GET (not POST) | 405 |
| web UI off | 401 even with a good token |
| token reused | same `sessionToken` every time |

The origin check runs **before** the token check: a request with a good token
but no `Origin` is 403, not 200.

## Startup errors

Byte for byte from the reference:

```text
# invalid --hub-port (stdlib flag parse failure)
invalid value "abc" for flag -hub-port: strconv.ParseInt: parsing "abc": invalid syntax
<the root usage>

# out-of-range port
Failed to start: listen tcp: address 99999: invalid port

# busy port
Failed to start: port 18318 is already in use, likely by another running instance.
Retry with a different port: --hub-port 18318.
```

## Where the clone implements it

| Piece | Location |
|---|---|
| `--hub` / `--hub-port` flag specs (hidden) | `internal/cli/parser.go` (`extraFlagsCore`) |
| root dispatch | `internal/clirunner/runner.go` (`dispatchHubMode`) |
| the bridge | `internal/cli/bridges.go` (`RegisterHubHandler`, `HubArgs`) |
| the server | `internal/rchost/hub.go` (`RunHub`, `hubAuth`, `originGated`, banner, errors) |
| `/auth` route plumbing | `remotetransport` (`TCPConfig.ExtraRoutes`) |
| the web page | `internal/rcfrontend` (the same bundle `pigasus web` serves) |
| the RPC service | `internal/rchost` dispatcher (the same one `pigasus web` uses) |

The clone reuses the servers it already has — the web UI from
`internal/rcfrontend`, the Connect-RPC transport from `remotetransport`, the
dispatcher from `internal/rchost` — so hub mode is a thin, measured binding
rather than a second stack.

## `--hub` versus `pigasus web`

These are easy to confuse, and the honest answer is that they are **the same
server configured two opposite ways**. `web` is the clone's own command;
`--hub` is the reference's hidden flag. Neither is a second implementation.

### What they share (the majority)

| Shared | Detail |
|---|---|
| The server | `remotetransport.NewTCPServer` — both call it, with the same `Path: "/rpc"` |
| The route table | `tcp_server.go` registers `/rpc`, `/connect-websocket` and the `/` (WebUI + RPC) split for both. Optional routes differ: hub adds `/healthz` and `/auth`; `web` adds `/voice/` and leaves `/healthz` unmounted (measured: `web` answers `/healthz` with 404, hub with 200) |
| The protocol | Connect-RPC with prefix `/exa.language_server_pb.`, JSON and binary dialects, the same `handleWS` upgrade |
| The dispatcher | the same `remotecontrol.Dispatcher` family, so both serve the same **229** implemented `LanguageServerService` methods out of the reference's 379. A method the clone has not implemented answers `200 {}` (measured: `SendAgentMessage` returns an empty object), so a caller sees "no data", not an error |
| The web UI | the same `rcfrontend` bundle (the reference's own `main.js` + `compiled_tailwind.css` from `web-assets/`) |
| The secret gate | the same `tcp_auth.go` `handleTokenCheck`, reading the same four channels (`x-codeium-csrf-token`, `Authorization: Bearer`, cookie, `?token=`) |
| The purpose | *everything but the model request stays local* — one port carries session, trajectory, terminal, files and UI; only the model call leaves for CloudCode |

### What differs (policy, not code)

| | `--hub` (reference's hidden flag) | `web` (clone's own subcommand) |
|---|---|---|
| Origin | absent from `--help`; a root flag | a listed subcommand |
| Default bind | `127.0.0.1:4400` — loopback only | `0.0.0.0:8787` — all interfaces |
| Web UI | only when `AGY_ENABLE_HUB` is truthy; else `/` is 404 | served by default |
| Page identity | `ReferencePage`, `ProductName: antigravity-ide`, `AppVersion: 2.37.0`, no account switcher | the clone's page, touch patches on, account switcher widget |
| Credential | `/auth` exchanges a `#t=<32hex>` bootstrap token for a session uuid | a CSRF token handed straight to the client |
| Loopback trust | **not** trusted: `RequireTokenOnLoopback`, an RPC with no token is 401 even locally | loopback trusted (default) |
| Page gate | `AllowUnauthenticatedWebUI` — the page is public, the RPC calls are not | the page sits behind the CSRF gate |
| Origin rule | dedicated same-origin gate on `/auth`; **no `Origin` header → 403** | general `originpolicy`; empty `Origin` allowed, and there is no `/auth` route at all (measured: `405`) |
| Voice | none | `VoiceHandler` mounted at `/voice/` |
| Banner | the reference's (`Antigravity server is running.` / Server version / ➜ Open in your browser) | the clone's (`pigasus web: server listening on …` plus `- Local URL` rows) |
| Backend | its own dispatcher | may proxy to a reference `language_server` via `--reference-backend` |
| Extra flags | only `--hub-port` | `--addr --port --host --workspace --dir --open --desktop --persona --skin --api-only --ui-only --reference-backend` |

Two of these run in *opposite* directions, and both are deliberate:

- **hub's origin rule is stricter** (it refuses a missing `Origin`), while
- **hub's page is more open** (the page needs no token; only the RPC calls do).

Both were measured, not chosen: the reference's hub assumes the network
boundary is the port-forward the banner tells the user to set up, so it binds
the loopback and authenticates each *call*; `web` is meant to be handed to
other people directly, so it binds `0.0.0.0` and demands a secret.

`--hub` has no `--reference-backend` on purpose: proxying the RPCs to a real
`agy` would defeat the mode's whole point of not going through the vendor's
server.

## Related modes the reference also carries

The binary's string table names these next to `--hub`, and they are the
surface a future pass should look at:

- `headless [flags]` — a usage block exists in the binary but no `headless`
  subcommand answers to its own `--help` (measured: `agy headless --help`
  falls back to the root help), so it is a usage string for a mode the CLI
  does not expose on the command line.
- `--subclient_type hub` on `internal/lsserver`'s language server — the IDE
  side that *loads* this page.
