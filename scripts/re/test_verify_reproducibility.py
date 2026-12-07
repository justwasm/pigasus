"""Regression tests for extraction baseline verification."""

import pathlib
import tempfile
import unittest
from unittest import mock

import verify_reproducibility as verify


class CompareTreesTests(unittest.TestCase):
    """Reject empty and incomplete baselines instead of phantom passes."""

    def test_empty_trees_fail(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            self.assertFalse(verify.compare_trees("empty", root, root))

    def test_only_ignored_metadata_fails(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "identity.txt").write_text("version: test")
            self.assertFalse(verify.compare_trees("metadata", root, root))

    def test_missing_and_changed_files_fail(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            golden, actual = root / "golden", root / "actual"
            golden.mkdir()
            actual.mkdir()
            (golden / "contract").write_bytes(b"expected")
            (actual / "contract").write_bytes(b"changed")
            self.assertFalse(verify.compare_trees("changed", golden, actual))
            (actual / "contract").unlink()
            self.assertFalse(verify.compare_trees("missing", golden, actual))
            (actual / "contract").write_bytes(b"expected")
            self.assertTrue(verify.compare_trees("equal", golden, actual))

    def test_ls_rejects_version_mismatch_before_extraction(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            baseline = root / "out" / "ide-language-server-1.0.0"
            baseline.mkdir(parents=True)
            (baseline.parent / "ide-language-server").symlink_to(baseline.name)
            with mock.patch.object(verify, "REPO", root), \
                    mock.patch("extract_ls.find_app_bundle", return_value=root), \
                    mock.patch("extract_ls.get_app_version", return_value="2.0.0"), \
                    mock.patch("extract_ls.extract_language_server") as extract:
                self.assertFalse(verify.verify_ls(root))
                extract.assert_not_called()


if __name__ == "__main__":
    unittest.main()
