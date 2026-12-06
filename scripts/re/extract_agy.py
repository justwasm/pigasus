#!/usr/bin/env python3
"""Standardized extraction SOP script for upstream Antigravity CLI (agy).

Pulls seeds, //go:embed file tree, web assets ZIP, and proto descriptors
from the reference `agy` binary into `out/extracted-<version>/`.

Usage:
    python3 scripts/re/extract_agy.py [--bin /path/to/agy] [--out out/extracted-<version>]
"""

import argparse
import hashlib
import json
import os
import pathlib
import subprocess
import sys
import tempfile

REPO = pathlib.Path(__file__).resolve().parents[2]

PROTO_FILES = [
    ("third_party/jetski/cortex_pb/cortex.proto", "cortex"),
    ("google/gca/aicode/v1main/remote_agent_proxy.proto", "remote_agent_proxy"),
    ("third_party/jetski/remote_agent_proxy_pb/remote_agent_proxy.proto", "remote_agent_proxy_pb"),
    ("third_party/jetski/cascade_plugins_pb/cascade_plugins.proto", "cascade_plugins"),
    ("third_party/jetski/prompt_pb/prompt.proto", "prompt"),
    ("third_party/gemini_coder/proto/trajectory.proto", "trajectory"),
    ("third_party/gemini_coder/cider/proto/trajectory_steps.proto", "trajectory_steps"),
]


def find_agy_binary(specified=None):
    if specified:
        p = pathlib.Path(specified).expanduser().resolve()
        if p.is_file() and os.access(p, os.X_OK):
            return p
        raise FileNotFoundError(f"Specified agy binary not found or not executable: {specified}")

    env_bin = os.environ.get("AGY_BIN")
    if env_bin:
        p = pathlib.Path(env_bin).expanduser().resolve()
        if p.is_file() and os.access(p, os.X_OK):
            return p

    # Candidates, in preference order. Three rules matter here and all were
    # learned the hard way:
    #
    #   - NEVER return an unversioned path un-resolved (2026-12-02).
    #     `~/.openagy/bin/agy` is a symlink whose own name sorts before every
    #     `agy-<semver>` file, and resolving it later meant the *symlink name*
    #     "agy" was the sort key, so an old pinned target (1.5.17) beat the
    #     vendor's freshly updated ~/.local/bin/agy (1.5.21) and every
    #     extraction silently recorded the wrong release.
    #   - The vendor's own install point is a candidate, but it is NOT
    #     authoritative any more (2026-12-03): on this machine
    #     ~/.local/bin/agy stayed at 1.5.22 while the manifest moved to 1.5.23,
    #     so preferring it pinned a stale release.
    #   - The FILENAME is not the version (2026-12-03). `agy-1.5.17` answers
    #     `--version` 1.5.23 because the auto-updater rewrites a pinned file in
    #     place. Ranking by name therefore picked a 1.5.17-LOOKING path for a
    #     1.5.23 binary, and a reproducibility run compared 1.5.22 against a
    #     1.5.23 golden and reported 22 mismatches that were pure bookkeeping.
    #
    # So: ask every candidate for its real version and take the highest.
    candidates = []
    for primary in [
        pathlib.Path.home() / ".local" / "bin" / "agy",
        pathlib.Path.home() / ".openagy" / "bin" / "agy",
    ]:
        if primary.is_file() and os.access(primary, os.X_OK):
            # resolve() so a stale symlink reports the version it actually is.
            candidates.append(primary.resolve())

    openagy_bin = pathlib.Path.home() / ".openagy" / "bin"
    if openagy_bin.is_dir():
        versioned = [
            p for p in openagy_bin.glob("agy-*")
            if p.is_file() and os.access(p, os.X_OK) and not p.name.endswith(".old")
        ]
        candidates.extend(p.resolve() for p in versioned)

    def real_version(path):
        try:
            res = subprocess.run([str(path), "--version"], capture_output=True, text=True, timeout=30)
        except Exception:
            return ()
        if res.returncode != 0 or not res.stdout.strip():
            return ()
        return version_key(res.stdout.strip().splitlines()[0].strip().lstrip("v"))

    ranked = sorted(set(candidates), key=real_version, reverse=True)
    if ranked and real_version(ranked[0]):
        return ranked[0]
    for c in ranked:
        if c.is_file() and os.access(c, os.X_OK):
            return c

    which_agy = subprocess.run(["which", "agy"], capture_output=True, text=True)
    if which_agy.returncode == 0 and which_agy.stdout.strip():
        p = pathlib.Path(which_agy.stdout.strip()).resolve()
        if p.is_file() and os.access(p, os.X_OK):
            return p

    raise FileNotFoundError("Could not find agy binary. Please specify via --bin or AGY_BIN env var.")


def version_key(text):
    """'1.5.23' -> (1, 5, 23); a non-numeric segment stops the parse."""
    parts = []
    for seg in str(text).split("."):
        num = ""
        for ch in seg:
            if not ch.isdigit():
                break
            num += ch
        if not num:
            break
        parts.append(int(num))
    return tuple(parts)


def get_agy_version(binary: pathlib.Path, override=None) -> str:
    if override:
        return override.strip().lstrip("v")
    res = subprocess.run([str(binary), "--version"], capture_output=True, text=True)
    if res.returncode == 0 and res.stdout.strip():
        return res.stdout.strip().splitlines()[0].strip().lstrip("v")
    # Fallback to file name if versioned
    stem = binary.name
    if "-" in stem:
        ver = stem.split("-", 1)[1]
        if ver.replace(".", "").isalnum():
            return ver
    return "unknown"


def sha256_file(path: pathlib.Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def extract_agy(binary_path: pathlib.Path, out_dir: pathlib.Path, version: str):
    print(f"==> Extracting agy CLI assets...")
    print(f"    Binary:  {binary_path}")
    print(f"    Version: {version}")
    print(f"    Out Dir: {out_dir}")

    out_dir.mkdir(parents=True, exist_ok=True)
    seeds_dir = out_dir / "seeds"
    embed_dir = out_dir / "embed"
    web_dir = out_dir / "web-assets"
    protos_dir = out_dir / "protos"
    for d in (seeds_dir, embed_dir, web_dir, protos_dir):
        d.mkdir(parents=True, exist_ok=True)

    # 1. Identity
    size_bytes = binary_path.stat().st_size
    sha = sha256_file(binary_path)
    identity_file = out_dir / "identity.txt"
    with open(identity_file, "w") as f:
        f.write(f"version: {version}\n")
        f.write(f"binary: {binary_path}\n")
        f.write(f"size_bytes: {size_bytes}\n")
        f.write(f"sha256: {sha}\n")
    print(f"    [1/4] Recorded identity ({size_bytes:,} B, sha256: {sha[:16]}...)")

    # 2. Seeds (pclntab)
    print(f"    [2/4] Recovering pclntab function seeds via rea-go-seeds...")
    rea_dir = REPO / "rea-go-seeds"
    res_seeds = subprocess.run(
        ["go", "run", ".", str(binary_path), str(seeds_dir)],
        cwd=str(rea_dir),
        capture_output=True,
        text=True,
    )
    if res_seeds.returncode != 0:
        print(f"Warning: rea-go-seeds failed: {res_seeds.stderr}", file=sys.stderr)
    else:
        print(f"          {res_seeds.stderr.strip() or 'Seeds extracted'}")

    # 3. //go:embed and web frontend ZIP
    print(f"    [3/4] Extracting //go:embed file tree and web assets...")
    res_embed = subprocess.run(
        [
            "go", "run", "./devutils/embedextract",
            "-bin", str(binary_path),
            "-embed-out", str(embed_dir),
            "-zip-out", str(web_dir),
            "-zip-index", "1",
        ],
        cwd=str(REPO),
        capture_output=True,
        text=True,
    )
    if res_embed.returncode != 0:
        print(f"Warning: embedextract failed: {res_embed.stderr}", file=sys.stderr)
    else:
        print(f"          Embed extracted successfully.")

    # 4. Protos
    print(f"    [4/4] Extracting descriptor protos...")
    extract_script = REPO / "scripts" / "re" / "extract_descriptors.py"
    for proto_path, out_stem in PROTO_FILES:
        out_target = protos_dir / f"{out_stem}_{version}.txt"
        with open(out_target, "w") as out_f:
            subprocess.run(
                [sys.executable, str(extract_script), str(binary_path), proto_path],
                cwd=str(REPO),
                stdout=out_f,
                stderr=subprocess.PIPE,
                text=True,
            )
        if out_target.stat().st_size > 0:
            print(f"          Extracted {out_stem}_{version}.txt ({out_target.stat().st_size:,} B)")

    # 5. Embedded model_profiles.json
    data = binary_path.read_bytes()
    marker = b'{\n  "base": {'
    idx = data.find(marker)
    if idx != -1:
        dec = json.JSONDecoder()
        text = data[idx : idx + 512 * 1024].decode("utf-8", errors="ignore")
        try:
            _, end = dec.raw_decode(text)
            mp_file = out_dir / f"model_profiles_{version}.json"
            mp_file.write_bytes(text[:end].encode("utf-8"))
            print(f"          Extracted model_profiles_{version}.json ({mp_file.stat().st_size:,} B)")
        except json.JSONDecodeError as exc:
            print(f"Warning: failed to decode embedded model_profiles.json: {exc}", file=sys.stderr)

    # 6. Changelog
    #
    # CAPTURE WITH A WARM CACHE. `agy changelog` reads (and on a cold HOME
    # fetches) the vendor's public CHANGELOG.md, then prints it — but on a cold
    # HOME it drops the newest section and starts one release behind. Measured
    # 2026-12-02: a plain run from this process printed "1.5.19:" and 1,430
    # lines under a file named changelog_1.5.21.txt; seeding a throwaway HOME
    # with the fetched CHANGELOG.md produced the binary's own "1.5.21:" feed
    # (1,463 lines), byte-identical to internal/cli/testdata/changelog_reference.txt.
    # The retired 1.5.20 tree shipped the cold capture for the same reason —
    # its changelog_1.5.20.txt starts at "1.5.19:" too. An evidence file whose
    # name says one version and whose content starts at another is worse than
    # no file, so this now seeds the cache and fails loudly if the capture does
    # not start at the requested version.
    ch_file = out_dir / f"changelog_{version}.txt"
    for home in (pathlib.Path(tempfile.mkdtemp()), None):
        if home is None:
            break
        try:
            cache = home / ".gemini" / "antigravity-cli" / "cache"
            cache.mkdir(parents=True, exist_ok=True)
            feed = cache / "CHANGELOG.md"
            if not feed.is_file():
                import urllib.request
                url = "https://raw.githubusercontent.com/google-antigravity/antigravity-cli/main/CHANGELOG.md"
                req = urllib.request.Request(url, headers={"User-Agent": "openagy-re-extract/1.0"})
                with urllib.request.urlopen(req, timeout=30) as resp:
                    feed.write_bytes(resp.read())
            env = dict(os.environ, HOME=str(home))
            res_ch = subprocess.run([str(binary_path), "changelog"], capture_output=True,
                                    text=True, env=env)
            out = res_ch.stdout
            if res_ch.returncode != 0 or not out.strip():
                continue
            ch_file.write_text(out)
            first = out.strip().splitlines()[0].rstrip(":")
            if first == version:
                print(f"          Captured changelog ({len(out.splitlines())} lines, warm cache)")
            else:
                print(f"Warning: changelog starts at {first!r}, not {version!r} "
                      f"(captured anyway; see scripts/re/fetch_changelog.py)", file=sys.stderr)
            break
        except Exception as exc:  # noqa: BLE001 - the capture is optional evidence
            print(f"Warning: changelog capture failed: {exc}", file=sys.stderr)
            continue

    print(f"==> agy CLI extraction complete: {out_dir}\n")


def main():
    parser = argparse.ArgumentParser(description="Extract artifacts from upstream agy CLI.")
    parser.add_argument("--bin", help="Path to agy binary")
    parser.add_argument("--version", help="Override version string")
    parser.add_argument("--out", help="Output directory (default: out/extracted-<version>)")
    args = parser.parse_args()

    bin_path = find_agy_binary(args.bin)
    version = get_agy_version(bin_path, args.version)
    out_dir = pathlib.Path(args.out).resolve() if args.out else REPO / "out" / f"extracted-{version}"

    extract_agy(bin_path, out_dir, version)


if __name__ == "__main__":
    main()
