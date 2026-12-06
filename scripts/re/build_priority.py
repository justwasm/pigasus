#!/usr/bin/env python3
"""Select the auth/eligibility-relevant functions from seeds.txt for decompilation.

Same package selection the Linux-sandbox pass used (out/decompile/priority-funcs.txt),
re-expressed as patterns so it can be re-run against any agy build.

Usage:
    build_priority.py <seeds.txt> > priority-funcs.txt
"""
import re
import sys

PACKAGES = [
    # The whole main package is small (137 funcs) and carries the CLI flag surface:
    # hideFlagsForExternal, the daemon commands, host bridge, hub server.
    r"^main\.",
    r"^google3/third_party/jetski/cli/store/store\.",
    r"^google3/third_party/jetski/cli/backend/backend\.",
    r"^google3/third_party/jetski/cli/backend/auth/auth\.",
    r"^google3/third_party/jetski/cli/printmode/printmode\.",
    r"^google3/third_party/jetski/cli/commands/commands\.",
    r"^google3/third_party/jetski/cli/updater/updater\.",
    r"^google3/third_party/jetski/language_server/code_assist_client/codeassistclient\.",
    # 1.5.19 added `agy conversations` (a whole cli/conversations package) and
    # the transcript/rewind surface in cli/model; 1.5.20 added `compact` to
    # that package. All three are user-visible CLI behaviour, which is what
    # this list exists to cover.
    r"^google3/third_party/jetski/cli/conversations/conversations\.",
    r"^google3/third_party/jetski/cli/model/model\.",
    # 1.5.20's `conversations compact` does its work through dbtrajectory:
    # CompactCopy rebuilds the file, dedupExecutorMetadataRows is the payload
    # de-duplication the release note calls "deduplicating repeated turn
    # metadata", and vacuumInto is the rewrite. Without this package the
    # decompiled tree showed the CLI half of compact and none of the database
    # half.
    #
    # These functions were decompiled to recover that rule; the rule itself is
    # now reproduced (see internal/app/session/conversations/compact.go), and
    # was in fact recovered by diffing real conversations rather than by
    # reading this C. Keep the package listed anyway: it is the only place the
    # database half of compact is visible, and the next reader will want it.
    r"^google3/third_party/jetski/cortex/trajectory/dbtrajectory/dbtrajectory\.",
    r"^google3/third_party/jetski/cortex/trajectory/internal/internal\.",
]
# Generated protobuf/grpc boilerplate — huge, low value, slows the run down.
SKIP = re.compile(
    r"\.(Marshal|Unmarshal|Size|String|Reset|ProtoMessage|ProtoReflect|Descriptor|"
    r"Enum|Equal|Get[A-Z][A-Za-z]*)\b"
    r"|_Handler$|go\.(init|func[0-9])$|\.(deferwrap|gowrap)[0-9]"
)
# Explicitly keep these even if they match SKIP — they are the interesting ones.
KEEP = re.compile(
    r"(\(\*AuthStatus\)\.(EligibilityError|IsAuthenticated|GetAuthState)|"
    r"auth\.(RunLogin|getOauthParams|defaultTokenStorage|Logout)|"
    r"codeassistclient\.(shouldBypassKeyring|keyringRecentlyUnavailable)|"
    r"updater\.GetManifestURLFromBase)"
)

kept = 0
for line in open(sys.argv[1]):
    parts = line.rstrip("\n").split("\t")
    if len(parts) != 3 or parts[1] != "function":
        continue
    _, _, name = parts
    if not any(re.search(p, name) for p in PACKAGES):
        continue
    if SKIP.search(name) and not KEEP.search(name):
        continue
    print(line.rstrip("\n"))
    kept += 1

print(f"# selected {kept} functions", file=sys.stderr)
