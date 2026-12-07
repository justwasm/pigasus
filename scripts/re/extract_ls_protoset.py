#!/usr/bin/env python3
"""Recover a complete FileDescriptorSet from the language server binary.

Discover protobuf filenames from their framed name fields, then use the existing
extract_descriptors helper to recover descriptors and their dependency closure.
No retired out/ artifact, frontend bundle, protoc installation, or local runtime
descriptor is used as a fallback.

Usage:
    python3 scripts/re/extract_ls_protoset.py --bin /path/to/language_server out.protoset
"""

import argparse
import pathlib
import re

from google.protobuf import descriptor_pb2
from google.protobuf.message import DecodeError

import extract_descriptors


LANGUAGE_SERVER_PROTO = "third_party/jetski/language_server_pb/language_server.proto"

# Look ahead so a false candidate cannot consume a real name field. Raw string
# searches also find Go symbols and JavaScript's many uses of .prototype.
NAME_FIELD = re.compile(
    rb"(?=\x0a[\x80-\xff]{0,9}[\x00-\x7f]([A-Za-z_][A-Za-z0-9_./-]*\.proto))"
)


def discover_proto_names(data):
    """Return sorted names whose protobuf field length matches their path."""
    names = set()
    for match in NAME_FIELD.finditer(data):
        length, end = extract_descriptors.read_varint(data, match.start() + 1)
        if end == match.start(1) and length == len(match[1]):
            names.add(match[1].decode("ascii"))
    return sorted(names)


def descriptor_end(data, start):
    """Stop at non-descriptor bytes, including repeated singular fields.

    Go can place arbitrary strings immediately after a raw descriptor. A
    following ASCII 'B' looks like another options field, making the generic
    helper's wire walk consume bytes beyond the descriptor. Bound that walk
    using the FileDescriptorProto schema without changing the shared helper.
    """
    fields = descriptor_pb2.FileDescriptorProto.DESCRIPTOR.fields_by_number
    seen = set()
    dependency_count = 0
    offset = start
    while offset < len(data):
        try:
            tag, value_start = extract_descriptors.read_varint(data, offset)
            number, wire = tag >> 3, tag & 7
            field = fields.get(number)
            if field is None or (number in seen and not field.is_repeated):
                break
            if 12 in seen and number < 12:
                break
            if 14 in seen and number < 14:
                break
            expected_wire = 0 if field.type in (field.TYPE_INT32, field.TYPE_ENUM) else 2
            if wire != expected_wire:
                break
            if wire == 0:
                value, end = extract_descriptors.read_varint(data, value_start)
                if number in (10, 11) and value >= dependency_count:
                    break
                if number == 14 and value == 0:
                    break
            else:
                length, content = extract_descriptors.read_varint(data, value_start)
                end = content + length
            if end > len(data):
                break
            # A following '*' can mimic an enum field, for example. Validate
            # nested protobuf bytes before accepting the field as descriptor data.
            descriptor_pb2.FileDescriptorProto.FromString(data[offset:end])
        except (IndexError, ValueError, DecodeError):
            break
        seen.add(number)
        if number == 3:
            dependency_count += 1
        offset = end
    return offset


def recover_descriptor(data, name):
    encoded = name.encode("ascii")
    position = data.find(encoded)
    while position >= 0:
        # The helper's backwards length scan misses multi-byte varints. Locate
        # those starts explicitly, then retain its extraction and wire walker.
        for length_start in range(max(1, position - 10), position):
            if data[length_start - 1] != 0x0A:
                continue
            try:
                length, after = extract_descriptors.read_varint(data, length_start)
            except (IndexError, ValueError):
                continue
            if after != position or length != len(encoded):
                continue
            start = length_start - 1
            end = descriptor_end(data, start)
            bounded = data[start:end]
            fd, _, _ = extract_descriptors.extract(bounded, name)
            if fd is None and len(encoded) >= 128:
                try:
                    fd = descriptor_pb2.FileDescriptorProto.FromString(
                        bounded[:extract_descriptors.walk_end(bounded, 0)]
                    )
                except DecodeError:
                    continue
            if fd is None or fd.name != name:
                continue
            # Some method annotations contain name/package/version fields with
            # the same numbers. A version such as 'v1beta' is not a proto import.
            if any(not dependency.endswith(".proto") for dependency in fd.dependency):
                continue
            if fd.syntax not in ("", "proto2", "proto3", "editions"):
                continue
            return fd
        position = data.find(encoded, position + 1)
    return None


def dependencies(fd):
    """Include option-only imports carried by edition-based descriptors too."""
    return list(fd.dependency) + list(getattr(fd, "option_dependency", ()))


def extract_protoset(data, required_names=(LANGUAGE_SERVER_PROTO,)):
    """Extract discovered files and transitive imports in stable name order.

    Framed names can also occur inside unrelated binary data, so only successfully
    parsed descriptors become roots. Required files and all dependencies must
    parse, even if their names did not match the discovery pattern.
    """
    descriptors = {}
    for name in discover_proto_names(data):
        fd = recover_descriptor(data, name)
        if fd is not None:
            descriptors[name] = fd

    pending = [(name, "required descriptor") for name in sorted(set(required_names))]
    pending.extend(
        (dependency, name)
        for name, fd in sorted(descriptors.items())
        for dependency in dependencies(fd)
    )
    checked = set()
    while pending:
        name, importer = pending.pop()
        if name in checked:
            continue
        fd = descriptors.get(name)
        if fd is None:
            fd = recover_descriptor(data, name)
            if fd is None:
                raise ValueError(f"Missing descriptor {name!r} (needed by {importer})")
            descriptors[name] = fd
        checked.add(name)
        pending.extend((dependency, name) for dependency in dependencies(fd))

    result = descriptor_pb2.FileDescriptorSet()
    for name in sorted(descriptors):
        result.file.add().CopyFrom(descriptors[name])
    return result


def write_protoset(binary, target):
    """Validate the complete set before replacing an existing output file."""
    result = extract_protoset(pathlib.Path(binary).read_bytes())
    target = pathlib.Path(target)
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(result.SerializeToString(deterministic=True))
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bin", required=True, type=pathlib.Path, help="Language server binary")
    parser.add_argument("out", type=pathlib.Path, help="Output FileDescriptorSet")
    args = parser.parse_args()
    try:
        result = write_protoset(args.bin, args.out)
    except (OSError, ValueError) as exc:
        parser.exit(1, f"Descriptor extraction failed: {exc}\n")
    print(f"Extracted {len(result.file)} descriptors to {args.out} ({args.out.stat().st_size:,} B)")


if __name__ == "__main__":
    main()
