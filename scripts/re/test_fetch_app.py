"""Offline regressions for the App's own updater channel."""

import base64
import hashlib
import io
import pathlib
import tempfile
import unittest
import zipfile
from unittest import mock

import fetch_binaries as fetch


class AppDownloadTests(unittest.TestCase):
    """Keep Hub App downloads distinct from the independent IDE product."""

    def test_darwin_uses_app_manifest_and_verified_archive(self):
        archive = io.BytesIO()
        with zipfile.ZipFile(archive, "w") as package:
            package.writestr("Antigravity.app/Contents/Resources/bin/language_server", b"server")
        data = archive.getvalue()
        digest = base64.b64encode(hashlib.sha512(data).digest()).decode()
        manifest = (f"version: 2.38.0\nfiles:\n  - url: https://example.test/App.zip\n"
                    f"    sha512: {digest}\n    size: {len(data)}\n").encode()
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            cached = root / "app/2.38.0/darwin_arm64/Antigravity.zip"
            cached.parent.mkdir(parents=True)
            cached.write_bytes(data)
            with mock.patch.object(fetch.urllib.request, "urlopen", return_value=io.BytesIO(manifest)) as request, \
                    mock.patch.object(fetch, "download_file") as download:
                binary = fetch.fetch_language_server("2.38.0", "darwin", "arm64", root)
                self.assertEqual(binary.read_bytes(), b"server")
                self.assertTrue(request.call_args.args[0].full_url.endswith("/manifest/latest-arm64-mac.yml"))
                download.assert_not_called()

    def test_wrong_version_is_rejected(self):
        with tempfile.TemporaryDirectory() as tmp, \
                mock.patch.object(fetch.urllib.request, "urlopen", return_value=io.BytesIO(b"version: 2.38.0\n")), \
                mock.patch.object(fetch, "download_file") as download:
            with self.assertRaisesRegex(ValueError, "not requested"):
                fetch.fetch_language_server("2.36.0", "darwin", "arm64", pathlib.Path(tmp))
            download.assert_not_called()

    def test_base64_checksum_is_verified(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            source, target = root / "source", root / "target"
            source.write_bytes(b"package")
            digest = base64.b64encode(hashlib.sha512(b"package").digest()).decode()
            fetch.download_file(source.as_uri(), target, expected_sha512=digest)
            self.assertEqual(target.read_bytes(), b"package")
            with self.assertRaisesRegex(ValueError, "SHA-512 mismatch"):
                fetch.download_file(source.as_uri(), target, expected_sha512="wrong")


if __name__ == "__main__":
    unittest.main()
