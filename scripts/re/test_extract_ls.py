#!/usr/bin/env python3
"""Regression tests: python3 -m unittest discover -s scripts/re -p 'test_extract_ls*.py'."""

import contextlib
import io
import pathlib
import plistlib
import subprocess
import tempfile
import unittest
from unittest import mock

from google.protobuf import descriptor_pb2

import extract_ls
import extract_ls_protoset as protos


def descriptor(name, dependencies=(), package="test"):
    fd = descriptor_pb2.FileDescriptorProto(name=name, package=package, syntax="proto3")
    fd.dependency.extend(dependencies)
    fd.message_type.add(name="Example")
    return fd


def binary(*files):
    return b"\x00".join(fd.SerializeToString() for fd in files) + b"\x00"


class ProtosetTests(unittest.TestCase):
    def test_discovery_and_dependency_closure_are_deterministic(self):
        root = descriptor(protos.LANGUAGE_SERVER_PROTO, ["dep.proto"])
        dep = descriptor("dep.proto", ["leaf.proto"])
        leaf = descriptor("leaf.proto")
        data = binary(root, leaf, dep)
        expected = sorted([root.name, dep.name, leaf.name])
        self.assertEqual(protos.discover_proto_names(data), expected)
        result = protos.extract_protoset(data)
        self.assertEqual([fd.name for fd in result.file], expected)
        reordered = protos.extract_protoset(binary(dep, root, leaf))
        self.assertEqual(result.SerializeToString(), reordered.SerializeToString())
        self.assertEqual(list(result.file[expected.index(root.name)].dependency), [dep.name])

    def test_dependency_not_matched_by_discovery_is_still_required(self):
        root = descriptor(protos.LANGUAGE_SERVER_PROTO, ["nested/odd+name.proto"])
        dep = descriptor("nested/odd+name.proto")
        result = protos.extract_protoset(binary(root, dep))
        self.assertEqual({fd.name for fd in result.file}, {root.name, dep.name})

    def test_missing_required_descriptor_fails(self):
        with self.assertRaisesRegex(ValueError, "Missing descriptor.*language_server.proto"):
            protos.extract_protoset(binary(descriptor("unrelated.proto")))

    def test_missing_option_dependency_fails(self):
        root = descriptor(protos.LANGUAGE_SERVER_PROTO)
        root.option_dependency.append("missing-options.proto")
        with self.assertRaisesRegex(ValueError, "missing-options.proto"):
            protos.extract_protoset(binary(root))

    def test_missing_transitive_dependency_fails(self):
        root = descriptor(protos.LANGUAGE_SERVER_PROTO, ["dep.proto"])
        dep = descriptor("dep.proto", ["missing.proto"])
        with self.assertRaisesRegex(ValueError, "missing.proto.*needed by dep.proto"):
            protos.extract_protoset(binary(root, dep))

    def test_adjacent_options_and_invalid_enum_bytes_do_not_corrupt_descriptor(self):
        root = descriptor(protos.LANGUAGE_SERVER_PROTO)
        root.options.java_package = "test"
        for suffix in (b"Browser subagent that operates a built-in webview browser", b"**Core Safety Principles:**\n"):
            with self.subTest(suffix=suffix):
                result = protos.extract_protoset(root.SerializeToString() + suffix)
                self.assertEqual(result.file[0], root)

    def test_trailing_index_and_edition_lookalikes_are_excluded(self):
        root = descriptor(protos.LANGUAGE_SERVER_PROTO)
        for suffix in (b"P\\", b"p\x00", b"\x1a\x07x.proto"):
            with self.subTest(suffix=suffix):
                result = protos.extract_protoset(root.SerializeToString() + suffix)
                self.assertEqual(result.file[0], root)

    def test_adjacent_descriptors_and_long_name_varint(self):
        root = descriptor(protos.LANGUAGE_SERVER_PROTO)
        dep = descriptor("nested/" + "x" * 150 + ".proto")
        data = root.SerializeToString() + dep.SerializeToString()
        self.assertEqual(set(protos.discover_proto_names(data)), {root.name, dep.name})
        self.assertEqual(len(protos.extract_protoset(data).file), 2)

    def test_annotation_with_name_and_package_is_not_a_descriptor(self):
        annotation = descriptor_pb2.FileDescriptorProto(
            name="annotation.proto", package="service", dependency=["v1beta"]
        )
        root = descriptor(protos.LANGUAGE_SERVER_PROTO)
        result = protos.extract_protoset(binary(annotation, root))
        self.assertEqual([fd.name for fd in result.file], [root.name])

    def test_invalid_name_length_and_prototype_strings_are_ignored(self):
        self.assertEqual(protos.discover_proto_names(b"\x0a\x01wrong.proto\x00Array.prototype"), [])

    def test_missing_dependency_preserves_previous_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            source = pathlib.Path(tmp) / "binary"
            target = pathlib.Path(tmp) / "out.protoset"
            target.write_bytes(b"previous output")
            source.write_bytes(binary(descriptor(protos.LANGUAGE_SERVER_PROTO, ["missing.proto"])))
            with self.assertRaises(ValueError):
                protos.write_protoset(source, target)
            self.assertEqual(target.read_bytes(), b"previous output")


class ExtractionTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.base = pathlib.Path(self.temp.name)
        self.app = self.base / "Antigravity.app"
        self.resources = self.app / "Contents" / "Resources"
        (self.resources / "bin").mkdir(parents=True)
        (self.resources / "bin" / "language_server").write_bytes(b"binary")
        (self.app / "Contents" / "Info.plist").write_bytes(
            plistlib.dumps({"CFBundleShortVersionString": "2.38.0"})
        )
        (self.resources / "app-update.yml").write_bytes(b"provider: generic\n# preserve comment\n")
        (self.resources / "app.asar").write_bytes(b"asar bytes")
        self.out = self.base / "output"

    def completed(self, code=0):
        return subprocess.CompletedProcess([], code, stdout="", stderr="diagnostic")

    def extract(self, runner):
        with contextlib.redirect_stdout(io.StringIO()), mock.patch.object(
            extract_ls.subprocess, "run", side_effect=runner
        ), mock.patch.object(extract_ls, "asar_unpack_dist"):
            extract_ls.extract_language_server(self.app, self.out, "2.38.0")

    def test_mismatched_app_version_fails(self):
        with contextlib.redirect_stdout(io.StringIO()), self.assertRaisesRegex(ValueError, "does not match"):
            extract_ls.extract_language_server(self.app, self.out, "2.36.0")
        self.assertFalse(self.out.exists())

    def test_seed_failure_is_fatal(self):
        with self.assertRaisesRegex(RuntimeError, "rea-go-seeds failed.*diagnostic"):
            self.extract([self.completed(), self.completed(1)])

    def test_embed_failure_is_fatal(self):
        with self.assertRaisesRegex(RuntimeError, "embedextract failed.*diagnostic"):
            self.extract([self.completed(), self.completed(), self.completed(1)])

    def test_protoset_failure_cannot_be_masked_by_stale_output(self):
        (self.out / "protos").mkdir(parents=True)
        (self.out / "protos/language_server.protoset").write_bytes(b"stale")
        failure = subprocess.CalledProcessError(1, "extract_ls_protoset")
        with self.assertRaises(subprocess.CalledProcessError):
            self.extract([self.completed(), self.completed(), self.completed(), failure])

    def test_success_uses_repository_script_and_copies_metadata_exactly(self):
        calls = []

        def runner(command, **kwargs):
            calls.append(command)
            if pathlib.Path(command[1]).name in ("extract_ls_protoset.py", "extract_ls_frontend.py"):
                pathlib.Path(command[-1]).write_bytes(binary(descriptor(protos.LANGUAGE_SERVER_PROTO)))
            return self.completed()

        self.extract(runner)
        self.assertEqual(pathlib.Path(calls[3][1]), extract_ls.REPO / "scripts/re/extract_ls_protoset.py")
        self.assertEqual(pathlib.Path(calls[4][1]), extract_ls.REPO / "scripts/re/extract_ls_frontend.py")
        first = {p.name: p.read_bytes() for p in (self.out / "app-metadata").iterdir()}
        self.extract(runner)
        second = {p.name: p.read_bytes() for p in (self.out / "app-metadata").iterdir()}
        self.assertEqual(first, second)
        for source in (self.app / "Contents/Info.plist", self.resources / "app-update.yml"):
            self.assertEqual(first[source.name], source.read_bytes())

    def test_success_without_protoset_output_fails(self):
        with self.assertRaisesRegex(RuntimeError, "Descriptor extraction produced no output"):
            self.extract([self.completed()] * 4)


if __name__ == "__main__":
    unittest.main()
