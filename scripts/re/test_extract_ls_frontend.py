#!/usr/bin/env python3
"""Regression tests for the shipped frontend descriptor extraction dialect."""

import contextlib
import io
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

from google.protobuf import descriptor_pb2

import extract_ls_frontend as frontend


def descriptor(name, package, message):
    """Build a small descriptor for closure and dependency tests."""
    fd = descriptor_pb2.FileDescriptorProto(name=name, package=package, syntax="proto3")
    fd.message_type.add(name=message)
    return fd


class FrontendDescriptorTests(unittest.TestCase):
    def test_explicit_binary_is_required(self):
        result = subprocess.run(
            [sys.executable, str(Path(frontend.__file__).resolve())],
            capture_output=True, text=True,
        )
        self.assertEqual(result.returncode, 2)
        self.assertIn("--bin", result.stderr)

    def test_missing_binary_cannot_fall_back(self):
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaises(FileNotFoundError):
                frontend.resolve_ls_bin(str(Path(tmp) / "missing"))

    def test_invalid_binary_cannot_use_clone_assets(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "language_server"
            path.write_bytes(b"not an embedded zip")
            with self.assertRaisesRegex(RuntimeError, "zip not found"):
                frontend.load_descriptors(path)

    def test_closure_and_dependency_wiring_are_sorted(self):
        root = descriptor("root.proto", "root", "Request")
        dep = descriptor("dep.proto", "dep", "Response")
        unrelated = descriptor("unrelated.proto", "other", "Ignored")
        nested = root.message_type[0].nested_type.add(name="Nested")
        nested.field.add(name="response", number=1, type=11, type_name=".dep.Response")
        files = [root, unrelated, dep]
        defines = frontend.index_types(files)
        self.assertEqual(defines["root.Request.Nested"], "root.proto")
        result = frontend.closure(files, root, defines)
        self.assertEqual([fd.name for fd in result], ["dep.proto", "root.proto"])
        frontend.wire_dependencies(result, defines)
        self.assertEqual(list(root.dependency), ["dep.proto"])
        self.assertEqual(frontend.unresolved_types(result, defines), set())

    def test_only_documented_missing_types_are_accepted(self):
        fd = descriptor("root.proto", "root", "Request")
        field = fd.message_type[0].field.add(name="missing", number=1, type=11)
        defines = frontend.index_types([fd])
        for name in sorted(frontend.KNOWN_UNRESOLVED):
            field.type_name = "." + name
            self.assertEqual(frontend.unresolved_types([fd], defines), {name})
        field.type_name = ".unexpected.Missing"
        with self.assertRaisesRegex(ValueError, "unexpected.Missing"):
            frontend.unresolved_types([fd], defines)

    def test_main_writes_deterministic_closure(self):
        root = descriptor(frontend.FILE_NAME, "root", "Request")
        dep = descriptor("dep.proto", "dep", "Response")
        root.message_type[0].field.add(
            name="response", number=1, type=11, type_name=".dep.Response",
        )
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "language_server"
            binary.write_bytes(b"test")
            output = Path(tmp) / "frontend.protoset"
            results = []
            for files in ([root, dep], [dep, root]):
                with mock.patch.object(sys, "argv", ["extract", "--bin", str(binary), str(output)]), \
                        mock.patch.object(frontend, "load_descriptors", return_value=files), \
                        contextlib.redirect_stdout(io.StringIO()):
                    frontend.main()
                results.append(output.read_bytes())
            self.assertEqual(results[0], results[1])
            fds = descriptor_pb2.FileDescriptorSet.FromString(results[0])
            self.assertEqual([fd.name for fd in fds.file], sorted([root.name, dep.name]))


if __name__ == "__main__":
    unittest.main()
