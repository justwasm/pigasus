# Provenance — the reference's prompt and step-string templates

These files are the Antigravity CLI's own, recovered verbatim from the binary
and used here unmodified.

Two consumers share the bundle: `internal/agyprompt` renders the
`system_prompts/*.tmpl` sections, and `internal/agystep` renders the
`step_strings/*.tmpl` step strings.

## Source

| | |
|---|---|
| Binary | `~/.local/bin/agy` — the Antigravity CLI, agy **1.5.22** |
| Size | 233,169,680 B |
| Container | `google3/third_party/jetski/prompt/template_provider/templates/` inside the binary's `//go:embed` file system |

Re-synced to 1.5.22 (2026-12-03): eight of the sixteen upstream files
changed and every one below is the 1.5.22 byte. The changes are the
*less-is-more* pass — `communication_style` dropped its "github-style
markdown" bullet, `skills` dropped its "each skill folder contains…"
paragraph, `slash_commands` collapsed a three-paragraph preamble to one
line, `artifacts` collapsed its Scratch section, and the three step strings
gained INTERRUPTED handling. `planning_mode_artifacts.tmpl` and
`plugins.tmpl` have no counterpart in the 1.5.22 embed tree; they keep
their 1.5.5 bytes and are the clone's own, not the reference's.

Earlier: the files were first recovered at 1.5.5 (2026-11-11) from the
live 1.5.5 binary with `devutils/embedextract`.

## `guidelines_mixin.tmpl` — not from the embed tree

This one file does **not** come from
`google3/.../template_provider/templates/`. It is the value of
`model_profiles.MODEL_PLACEHOLDER_M432.template__system_prompts__guidelines`
in the `model_profiles.json` the binary embeds (7,228 B), i.e. a per-model
override of `<guidelines>` the reference ships as data rather than as an
embedded template.

It is embedded here because the prompt must be rendered from the reference's
own source, not from a hand-written re-implementation of its branches. The
override:

- repeats the three guideline bullets (so it is a full replacement of
  `guidelines.tmpl`, which therefore stays in the bundle but is no longer the
  prompt's source), and
- conditionally appends `<efficient_code_reading>`, `<code_quality>` and
  `<final_answer_accuracy>` depending on
  `CascadeConfig.GetPlannerConfig.GetDeclarativeMixinConfig`.

`agyprompt/declarative_mixin.go` supplies the data it reads;
`agyprompt/declarative_mixin_test.go` pins each of its four branches. The
measured 1.5.22 request carries a config of `{tools: [read_file]}` with no
native sections, and the clone's `DefaultOptions` reproduces exactly that, so
the rendered `<guidelines>` is the measured 4,364 bytes.

`planning_mode_artifacts.tmpl` and `plugins.tmpl` also have no counterpart in
the 1.5.22 embed tree; they keep their 1.5.5 bytes and are the clone's own.

## How they were recovered

```bash
go build -o /tmp/embedextract ./devutils/embedextract
/tmp/embedextract -bin ~/.local/bin/agy -embed-out /tmp/agy-embed
cp -R /tmp/agy-embed/google3/third_party/jetski/prompt/template_provider/templates/* \
      internal/agytemplates/templates/
```

The extractor only accepts a record whose content hash verifies, so a false
positive is not possible; re-running it reproduces this tree byte for byte.
The same tool and the same recipe are documented in
`docs/guide/reverse-engineering.md` and
`out/ide-language-server/embedded-assets.md`.

## Digests (SHA-256)

```
5d37ed29f71d8da88f2eea9a1ebf5db8cbee22be4bde63506f1887f7da0ff0ea  helpers/errors.tmpl
0cda6db312d7a9c22b7ccf5f5264a3068288e5303cb89247c924ceca11e9eaad  step_strings/helpers/default_status_output_string.tmpl
ec20c317cc5ac0090b010726da9837922111012aa1a6707a1c31520ff548de5b  step_strings/run_command.tmpl
cb5061e890d4263acd232a227a35a32a0d731646316e08a0e8e33783018ad742  step_strings/send_command_input.tmpl
22c117600914ee9b07cdefb558bc00c5baecd663c45fde96c529a508304fdce8  system_prompts/artifacts.tmpl
8f2b92552fcf3a12fbc3801c75e9d170df1c48cb66abfdb0aa502eb7f1548720  system_prompts/communication_style.tmpl
170a19257a0012e19aeefd707ffcbad9146125e2d698bcb882a142f624bdc6de  system_prompts/conversation_transcript.tmpl
d4ced5dc63c1faad5adf01169cb1e52fd986d39fa2649f1e8a854b016eaa0ec4  system_prompts/ephemeral_message.tmpl
959cde80246a35b7042b42ddc2cfa55616aa7d60bf9bb8d6d2b3b7b26810ce58  system_prompts/function_call.tmpl
f4ede326caaa79f7454af6dac251cf0436ab8375c1b06eade975bcaf85a7c439  system_prompts/guidelines.tmpl
332984e33c92efa8de5ad75ab0fe5391ae4955263ffde60512551f4bc4cbedff  system_prompts/guidelines_mixin.tmpl
1314701504f2b452dee278583104b7e588ca094e05ae49d7f5af26314f1c1722  system_prompts/helpers/async_termination_rule.tmpl
bd8957e589c97f9fa5d5fe3077b01c49b0329f0987bd58cf73bab123ea0a199b  system_prompts/identity.tmpl
9d707bc641421bf7bfeef7c9b81b40d61a8c6dee3ffc93c049f0c73b04b39ff5  system_prompts/persistent_context.tmpl
6a65b6a2769d01e8928d4b3aa5326438b0109933d073ff1bd4b93b1301c2235b  system_prompts/planning_mode_artifacts.tmpl
8f76c5269140ee4b891f390b54d4d596925e4a390267ebb447a18c40e6de3402  system_prompts/plugins.tmpl
1af287308b28acf33b8acb08580610618989c477fd06487eeb7c69e959dfedd0  system_prompts/skills.tmpl
a23c2be8606e85a62a41c837293d89785f6a53e0f3af2ae126e69d4ac451d27e  system_prompts/slash_commands.tmpl
07623bcaa7fb48a5a9ca99db3fc87b7080b845a280cc61227977bccceae2559c  system_prompts/test_funcmap.tmpl
```

## The IDE's copies differ — use the CLI's

The Antigravity IDE's `language_server` embeds the same directory but not the
same bytes. The IDE's 17 template files have been retired with the rest of the
rebuildable `out/` bulk — they were byte-identical to the CLI's, so the
surviving copy of the templates is this one
(`internal/app/prompt/agytemplates/templates/`); the rest of the IDE's
`embed-fs/` (the builtin skills and the JSON metaschemas) is still there. The
difference the retirement removed is the history below.

**The two binaries have converged.** At 1.4.7 two files differed and the
CLI's were the newer ones:

| File | CLI (1.4.7) | IDE (1.4.7) |
|---|---|---|
| `system_prompts/guidelines.tmpl` | 1,292 B | 688 B |
| `system_prompts/communication_style.tmpl` | 3,388 B | 3,329 B |

As of the IDE's 2.28.2 build (2026-10-28) **all 17 template files are
byte-identical between the two binaries** — re-verified 2026-11-01 by
extracting both and diffing. The clone renders the CLI's copies, which are
now also the IDE's.

The historical reason the CLI's copy is the one the clone has to render: the
CLI's `guidelines.tmpl` carries one bullet the IDE's did not:

```
- Never defeat or bypass an access control, permission check, credential
  requirement, network/proxy restriction, or sandbox/environment boundary …
```

That bullet is in the clone's captured 1.4.6 request body, so the CLI's copy
is the one the clone has to render. Taking the IDE's would have *dropped* a
line the reference sends.

The `communication_style.tmpl` difference was one rewording of the LaTeX
bullet ("file paths" → "file paths … but not URLs"), which the captured
request does not exercise (the LaTeX branch is off).
