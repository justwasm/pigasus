# Offline diagnostics frontend

`/debug/` is a separate buildless Preact/HTM application, embedded by `debug.go`.
It uses the read-only `/__agy/api/diagnostics/v1/` API; the host must mount that
API behind the independent sensitive diagnostics authorization/origin gate.
No npm, bundler, runtime CDN, or external font is required to run the page.

## Dependencies and reproducibility

`assets/vendor/manifest.json` records exact versions, upstream npm tarball
sources, archive SHA-256, individual member SHA-256, and licenses. Preact is
10.26.4 (MIT), including its matching hooks module; HTM is 3.1.1 (Apache-2.0).
License texts are retained beside the modules. These are genuine upstream
browser ESM distribution files, copied without transformations; hooks imports
`preact`, resolved by the same-origin import map. The source-map comments in
Preact are upstream comments; maps are optional development aids, not runtime
imports, and are not included.

From the repository root:

```sh
# Verify checked-in dependencies without a network.
python3 internal/rcfrontend/debug/vendor.py --verify
# Reacquire exact upstream archives, verify everything, restore identical files.
python3 internal/rcfrontend/debug/vendor.py
```

Acquisition needs Python 3 and curl with HTTPS access to registry.npmjs.org.
It reads only named regular archive members, never extracts arbitrary paths,
and writes only after all hashes match. Update versions by reviewing upstream
release/license/source and generating fresh reviewed manifest hashes, filenames,
and `debugImportMap` together. Never silently refresh a pinned version.

## Behavior and evidence boundaries

A missing conversation shows a selector. An explicitly unknown conversation
stays selected and surfaces its API error; it never falls back to another one.
Requests and Logs remain process scoped even with a conversation deep link.
Null measurements remain unavailable; raw server metadata carries provenance,
scope, truncation, and availability. Large bodies are fetched only on demand.
Bodies are displayed through escaped text nodes, and JSON formatting is opt-in;
Raw text remains the original retained evidence. The reader freezes polling and
keeps its format and scroll state until closed or the selection changes.

The token is held only in module memory, removed from the startup meta element
and URL, and sent in the same-origin auth header. It is never written to browser
storage. All subsequent generated deep links omit the token and URL fragment.
Use an authenticated cookie/session or reopen with a token when opening a clean
link on a remote browser; the application does not persist credentials.

Polling is serial with a two-second post-settlement interval, bounded exponential
backoff, abort on selection/visibility/pause, and stale-response guards. Pages
with retained cursors are revision-bound by the API; an expired cursor surfaces
an error and offers First page. There are no mutation controls.

## Verification

```sh
node --check internal/rcfrontend/debug/assets/app.js
node --check internal/rcfrontend/debug/assets/runtime.mjs
node --test internal/rcfrontend/debug/tests/runtime.test.mjs
go test ./internal/rcfrontend
# Optional real-Chrome fixture integration (no npm modules required):
DEBUG_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' \
  go test ./internal/rcfrontend -run TestDebugBrowser -v
```

The browser test starts the real Go debug handler with deliberately synthetic
API fixtures. In normal HTTP mode it verifies same-origin loading and CSP. The
rendering assertions cover six views, keyboard navigation and focus, unknown
conversation handling, delayed-response cancellation, safe plaintext, request
and response selection, copy failure, reader stability, pause/visibility,
credential cleanup, and narrow layout. It does not claim fixture metrics are
live execution data; host/API integration tests cover actual retained facts.

The browser test uses only normal same-origin HTTP navigation, with no file
bridge, proxy override, local-network-check override, or file-access exemption.
If Chrome cannot navigate to the fixture server, report the failure; do not
substitute a file/data page for HTTP/CSP acceptance. A successful Node fetch is
not proof that Chrome can reach the server. `DEBUG_BROWSER_SCREENSHOT` optionally
saves a narrow-viewport screenshot. `DEBUG_BROWSER_VERBOSE=1` logs redacted
fixture route activity for troubleshooting.

See [the operator guide](../../../../docs/guide/web-debug.md) for authentication,
evidence bounds and current context-accounting limitations.
