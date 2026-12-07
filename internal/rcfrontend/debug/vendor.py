#!/usr/bin/env python3
"""Reproduce or verify the pinned, unmodified browser ESM distribution files."""
import argparse
import hashlib
import io
import json
from pathlib import Path
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parent / "assets" / "vendor"
MANIFEST = json.loads((ROOT / "manifest.json").read_text())

def check(data, expected, label):
    actual = hashlib.sha256(data).hexdigest()
    if actual != expected:
        raise SystemExit(f"SHA-256 mismatch for {label}: {actual}")

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--verify", action="store_true", help="verify checked-in files without network access")
args = parser.parse_args()
# Download and verify every archive and member before changing any vendored file.
pending = {}
for package in MANIFEST["packages"]:
    if args.verify:
        for file in package["files"]:
            check((ROOT / file["path"]).read_bytes(), file["sha256"], file["path"])
        continue
    with tempfile.TemporaryDirectory(prefix="debug-vendor-") as directory:
        archive = Path(directory) / "package.tgz"
        subprocess.run(["curl", "--fail", "--silent", "--show-error", "--location", "--proto", "=https", "--connect-timeout", "10", "--max-time", "90", "--output", str(archive), package["source"]], check=True)
        data = archive.read_bytes()
    check(data, package["sha256"], package["source"])
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        for file in package["files"]:
            # Read only individually named regular files; never extract archive paths.
            member = archive.getmember(file["source"])
            if not member.isfile():
                raise SystemExit("Expected regular file: " + file["source"])
            raw = archive.extractfile(member).read()
            check(raw, file["sha256"], file["source"])
            pending[ROOT / file["path"]] = raw
for path, data in pending.items():
    path.write_bytes(data)
print("Verified pinned Preact 10.26.4 and HTM 3.1.1" + (" (offline)" if args.verify else "; restored upstream files"))
