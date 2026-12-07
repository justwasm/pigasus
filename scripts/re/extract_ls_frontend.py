#!/usr/bin/env python3
"""Extract the `exa.language_server_pb` descriptor closure into a FileDescriptorSet.

The frontend bundle embedded in the supplied App `language_server` binary
contains FileDescriptorProto messages as base64 blobs. The descriptor for
`third_party/jetski/language_server_pb/language_server.proto` declares the
LanguageServerService that the Antigravity web UI speaks.

The clone needs the same schema to answer the UI in binary protobuf: the
v2 "binary unary" protocol puts `content-type: application/proto` on the
request and expects a binary protobuf body back. A JSON body fails to
decode in the UI ("invalid end group tag", "premature EOF").

Two things have to be repaired before the closure is usable:

  * The shipped descriptors carry **no `dependency` list** — the bundle
    embeds each file on its own. The closure therefore has to be
    computed from the *type references*, and every file's dependency
    list has to be rebuilt from them, or the registry cannot order the
    files.
  * The well-known types (`google.protobuf.Timestamp` and friends) are
    not in the bundle. They are taken from protoc's own include
    directory, which ships the canonical descriptors.

Usage:
    python3 scripts/re/extract_ls_frontend.py --bin /path/to/language_server out.protoset

Evidence grade: 一手 (the bundle blobs are the bytes the shipped
frontend parses; the well-known types are protoc's own).
"""
import argparse
import base64
import io
import re
import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path

from google.protobuf import descriptor_pb2

REPO = Path(__file__).resolve().parents[2]
DEFAULT_OUT = REPO / "out" / "ide-language-server" / "protos" / "frontend.protoset"
FILE_NAME = "third_party/jetski/language_server_pb/language_server.proto"

# The well-known types the closure can reference but the bundle does
# not carry. protoc ships the canonical descriptors for all of them.
WELL_KNOWN = {
    "google/protobuf/any.proto",
    "google/protobuf/duration.proto",
    "google/protobuf/empty.proto",
    "google/protobuf/field_mask.proto",
    "google/protobuf/timestamp.proto",
}

# These types are referenced but not defined in the shipped App 2.38.0
# frontend dialect. Preserve that evidence; reject additional missing types.
KNOWN_UNRESOLVED = frozenset({
    "exa.cortex_pb.CustomExtensions",
    "genai.CacheControl",
    "google.internal.cloud.code.v1internal.Entitlement",
    "google.rpc.Status",
})


def read_main_js_from_ls_bin(ls_bin: Path) -> str:
    """Extract main.js from the web-assets ZIP embedded in language_server."""
    data = ls_bin.read_bytes()
    zip_start = None
    for m in re.finditer(b"PK\x03\x04", data):
        off = m.start()
        if off + 30 >= len(data):
            continue
        fnlen = int.from_bytes(data[off + 26 : off + 28], "little")
        if 1 <= fnlen <= 128 and off + 30 + fnlen <= len(data):
            fn = data[off + 30 : off + 30 + fnlen]
            if fn == b"index.html":
                zip_start = off
                break
    if zip_start is None:
        raise RuntimeError(f"embedded web-assets zip not found in {ls_bin}")
    eocd = data.find(b"PK\x05\x06", zip_start)
    if eocd == -1 or eocd + 22 > len(data):
        raise RuntimeError(f"embedded web-assets zip EOCD not found in {ls_bin}")
    clen = int.from_bytes(data[eocd + 20 : eocd + 22], "little")
    with zipfile.ZipFile(io.BytesIO(data[zip_start : eocd + 22 + clen])) as zf:
        return zf.read("main.js").decode("utf8", "replace")


def resolve_ls_bin(explicit_bin: str) -> Path:
    """Require an explicit upstream binary; never use cloned frontend assets."""
    p = Path(explicit_bin).expanduser().resolve()
    if not p.is_file():
        raise FileNotFoundError(f"language_server binary not found: {explicit_bin}")
    return p


def load_descriptors(ls_bin: Path):
    """Read the descriptors shipped in the supplied binary's web bundle."""
    text = read_main_js_from_ls_bin(ls_bin)
    out = []
    seen = set()
    for m in re.finditer(r"[A-Za-z0-9+/=]{500,}", text):
        raw = m.group()
        try:
            data = base64.b64decode(raw + "=" * ((-len(raw)) % 4))
        except Exception:
            continue
        if data in seen:
            continue
        fd = descriptor_pb2.FileDescriptorProto()
        try:
            fd.ParseFromString(data)
        except Exception:
            continue
        if fd.name:
            seen.add(data)
            out.append(fd)
    return out


def type_references(fd):
    """Every type name the file mentions."""
    refs = set()

    def walk(md):
        for f in md.field:
            if f.type_name:
                refs.add(f.type_name.lstrip("."))
            if f.extendee:
                refs.add(f.extendee.lstrip("."))
        for nested in md.nested_type:
            walk(nested)

    for md in fd.message_type:
        walk(md)
    for svc in fd.service:
        for m in svc.method:
            if m.input_type:
                refs.add(m.input_type.lstrip("."))
            if m.output_type:
                refs.add(m.output_type.lstrip("."))
    return refs


def index_types(descriptors):
    """Map every fully-qualified type name to the file that defines it."""
    defines = {}

    def walk(md, pkg, path, fd):
        full = "%s.%s" % (pkg, path)
        defines.setdefault(full, fd.name)
        for nested in md.nested_type:
            walk(nested, pkg, path + "." + nested.name, fd)
        for enum in md.enum_type:
            defines.setdefault("%s.%s.%s" % (pkg, path, enum.name), fd.name)

    for fd in descriptors:
        for md in fd.message_type:
            walk(md, fd.package, md.name, fd)
        for enum in fd.enum_type:
            defines.setdefault("%s.%s" % (fd.package, enum.name), fd.name)
    return defines


def closure(descriptors, root, defines):
    """The files the root needs, resolved by type name.

    The shipped `language_server.proto` declares no dependencies even
    though it names types across packages, so the closure has to be
    computed from the type references.
    """
    by_name = {fd.name: fd for fd in descriptors}
    wanted = set()
    stack = [root.name]
    while stack:
        name = stack.pop()
        if name in wanted:
            continue
        wanted.add(name)
        fd = by_name.get(name)
        if fd is None:
            continue
        for ref in type_references(fd):
            owner = defines.get(ref)
            if owner is not None and owner not in wanted:
                stack.append(owner)
    return [by_name[n] for n in sorted(wanted) if n in by_name]


def well_known_descriptors(paths):
    """protoc's own descriptors for the well-known types."""
    if not paths:
        return []
    with tempfile.TemporaryDirectory() as tmp:
        out = Path(tmp) / "wk.bin"
        cmd = ["protoc", "--descriptor_set_out=%s" % out, "--include_imports"]
        cmd.extend(sorted(paths))
        subprocess.run(cmd, check=True, capture_output=True)
        fds = descriptor_pb2.FileDescriptorSet()
        fds.ParseFromString(out.read_bytes())
        return list(fds.file)


def wire_dependencies(files, defines):
    """Rebuild each file's dependency list from its type references."""
    present = {fd.name for fd in files}
    for fd in files:
        deps = set(fd.dependency)
        for ref in type_references(fd):
            owner = defines.get(ref)
            if owner is None or owner == fd.name:
                continue
            if owner in present:
                deps.add(owner)
        del fd.dependency[:]
        fd.dependency.extend(sorted(deps))


def unresolved_types(files, defines):
    """Return shipped missing types, rejecting new unresolved dependencies."""
    unresolved = {ref for fd in files for ref in type_references(fd) if ref not in defines}
    unexpected = unresolved - KNOWN_UNRESOLVED
    if unexpected:
        raise ValueError("Unexpected unresolved types: " + ", ".join(sorted(unexpected)))
    return unresolved


def main():
    """Extract and write the frontend dialect from an explicit App binary."""
    parser = argparse.ArgumentParser(description="Extract frontend.protoset from an App language_server binary.")
    parser.add_argument("out", nargs="?", default=str(DEFAULT_OUT), help="Output protoset path")
    parser.add_argument("--bin", dest="ls_bin", required=True, help="Path to Antigravity App language_server binary")
    args = parser.parse_args()

    ls_bin = resolve_ls_bin(args.ls_bin)
    descriptors = load_descriptors(ls_bin)
    root = next((fd for fd in descriptors if fd.name == FILE_NAME), None)
    if root is None:
        raise SystemExit("language_server.proto descriptor not found in the bundle")

    defines = index_types(descriptors)
    files = closure(descriptors, root, defines)

    # The well-known types the closure references but the bundle lacks.
    present = {fd.name for fd in files}
    needed_wk = set()
    for fd in files:
        for ref in type_references(fd):
            if ref in defines or ref.split(".")[0] != "google":
                continue
            for wk in WELL_KNOWN:
                if wk in present:
                    continue
                needed_wk.add(wk)
    for wk in sorted(needed_wk):
        for fd in well_known_descriptors({wk}):
            if fd.name not in present:
                files.append(fd)
                present.add(fd.name)

    # The well-known types are now part of the set, so the type index
    # has to be rebuilt before the dependency lists are wired.
    defines = index_types(files)
    wire_dependencies(files, defines)
    unresolved = unresolved_types(files, defines)

    fds = descriptor_pb2.FileDescriptorSet()
    for fd in sorted(files, key=lambda fd: fd.name):
        fds.file.add().CopyFrom(fd)

    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_bytes(fds.SerializeToString(deterministic=True))

    print("root: %s" % root.name)
    print("files in closure: %d" % len(files))
    print("bytes: %d" % out.stat().st_size)
    print("well-known added: %s" % (", ".join(sorted(needed_wk)) or "none"))
    if unresolved:
        print("UNRESOLVED TYPES (%d): %s" % (len(unresolved), ", ".join(sorted(unresolved))))


if __name__ == "__main__":
    main()
