# language_server.protoset

The `exa.language_server_pb` descriptor closure, extracted from the
frontend bundle the clone already embeds
(`internal/rcfrontend/assets/main.js`).

Regenerate with:

    python3 scripts/re/extract_ls.py            # writes out/ide-language-server-<ver>/protos/
    cp out/ide-language-server-2.36.0/protos/language_server.protoset \
        lsproto/descriptor/language_server.protoset

The bytes are the ones the shipped Antigravity web UI parses — the
bundle embeds every FileDescriptorProto it needs as a base64 blob
(【一手】). Nothing here is regenerated from a `.proto` source: the
reference's schema is closed-source.
