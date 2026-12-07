# language_server.protoset

The `exa.language_server_pb` descriptor set is extracted from the upstream
App's `language_server` binary. The active extraction alias is
`out/ide-language-server` (App/Hub 2.38.0); the separately distributed IDE
must not be used as an interchangeable version source.

Regenerate with:

    python3 scripts/re/extract_ls.py            # writes out/ide-language-server-<ver>/protos/
    cp out/ide-language-server/protos/frontend.protoset \
        lsproto/descriptor/language_server.protoset

Raw descriptor extraction lives in `scripts/re/extract_ls_protoset.py` and
writes `protos/language_server.protoset` as binary evidence. Its internal
`.proto2.*` options are not suitable for the public Go descriptor registry.
The runtime instead uses `protos/frontend.protoset`, recovered from the
binary's embedded web bundle by `scripts/re/extract_ls_frontend.py`.
Both generators live outside `out/`, so retiring a baseline cannot remove
them. The closed-source schema is recovered from shipped bytes, not guessed
from method names. A successful extraction is not evidence that every RPC
is implemented.
