#!/usr/bin/env python3
"""Build Logos release artifacts: executable, manifest.json, SHA256SUMS.txt and
incremental BSDIFF40 patches from previous versions.

Manifest schema 1:

    {
      "schema": 1,
      "generated": "2026-12-15T00:00:00Z",
      "channels": {
        "windows-amd64": {
          "app": {
            "version": "0.1.1",
            "asset": "logos.exe",
            "size": 17579520,
            "sha256": "...",
            "patches": [
              {"from": "0.1.0", "asset": "logos-0.1.0-to-0.1.1-win64.bsdiff",
               "size": 123456, "sha256": "..."}
            ]
          }
        }
      }
    }

Examples:

    python scripts/make-release.py --version 0.1.0 --exe build/bin/logos.exe
    python scripts/make-release.py --version 0.1.1 --exe build/bin/logos.exe \
        --from-version 0.1.0 --from-exe prev/logos.exe \
        --prev-manifest prev/manifest.json --prev-assets-dir prev
"""

import argparse
import copy
import datetime
import hashlib
import json
import os
import re
import shutil
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCHEMA = 1
SEMVER_RE = re.compile(r"^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$")
SHA_RE = re.compile(r"^[0-9a-f]{64}$")
CHANNEL_TAGS = {
    "windows-amd64": "win64",
    "windows-arm64": "win-arm64",
    "linux-amd64": "linux64",
    "linux-arm64": "linux-arm64",
    "darwin-amd64": "mac-amd64",
    "darwin-arm64": "mac-arm64",
}


def die(message):
    raise SystemExit("make-release: " + message)


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def atomic_write_bytes(path, data):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(path.name + ".tmp")
    with open(tmp, "wb") as stream:
        stream.write(data)
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(tmp, path)


def atomic_write_json(path, obj):
    atomic_write_bytes(path, (json.dumps(obj, ensure_ascii=False, indent=2) + "\n").encode("utf-8"))


def atomic_copy(src, dst):
    src, dst = Path(src), Path(dst)
    if src.resolve() == dst.resolve():
        return
    dst.parent.mkdir(parents=True, exist_ok=True)
    tmp = dst.with_name(dst.name + ".tmp")
    shutil.copyfile(src, tmp)
    os.replace(tmp, dst)


def validate_version(value, label):
    value = (value or "").strip().lstrip("vV")
    if not SEMVER_RE.match(value):
        die(f"invalid {label}: {value!r}")
    return value


def valid_asset_name(name):
    return (isinstance(name, str) and name.strip() == name and name not in ("", ".", "..")
            and "/" not in name and "\\" not in name and "\x00" not in name)


def release_timestamp():
    raw = os.environ.get("SOURCE_DATE_EPOCH", "").strip()
    if not raw:
        return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    try:
        epoch = int(raw)
    except ValueError:
        die("SOURCE_DATE_EPOCH must be an integer Unix timestamp")
    if epoch < 0:
        die("SOURCE_DATE_EPOCH must not be negative")
    return datetime.datetime.fromtimestamp(epoch, datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def channel_tag(channel):
    return CHANNEL_TAGS.get(channel, channel.replace("-", ""))


def load_previous(args, out_dir):
    """Return (channels, carried_patches) copied from the previous release."""
    channels = {}
    if not args.prev_manifest:
        return channels, []
    prev_path = Path(args.prev_manifest)
    if not prev_path.is_file():
        die(f"previous manifest not found: {prev_path}")
    try:
        prev = json.loads(prev_path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        die(f"cannot read previous manifest: {exc}")
    if not isinstance(prev, dict) or prev.get("schema") != SCHEMA:
        die(f"previous manifest must use schema {SCHEMA}")
    prev_channels = prev.get("channels")
    if not isinstance(prev_channels, dict):
        die("previous manifest has no channels")
    channels = copy.deepcopy(prev_channels)
    if not args.prev_assets_dir:
        return channels, []

    prev_assets = Path(args.prev_assets_dir)
    carried = []
    channel = channels.get(args.channel) or {}
    app = channel.get("app") or {}
    for patch in app.get("patches") or []:
        if not isinstance(patch, dict):
            die("previous manifest has a non-object patch entry")
        asset = patch.get("asset")
        source_version = patch.get("from")
        if not valid_asset_name(asset):
            die(f"previous manifest has unsafe patch asset name: {asset!r}")
        if not isinstance(source_version, str) or not SEMVER_RE.match(source_version.lstrip("vV")):
            die(f"previous manifest has invalid patch source version: {source_version!r}")
        candidates = [out_dir / asset, prev_assets / asset]
        src = next((p for p in candidates if p.is_file()), None)
        if src is None:
            die(f"historical patch asset missing: {asset} (download it into --prev-assets-dir)")
        dst = out_dir / asset
        if src.resolve() != dst.resolve():
            atomic_copy(src, dst)
        size = dst.stat().st_size
        digest = sha256_file(dst)
        if patch.get("size") not in (None, size) or (patch.get("sha256") or "").lower() != digest:
            die(f"historical patch {asset} does not match previous manifest")
        entry = {"from": source_version, "asset": asset, "size": size, "sha256": digest}
        carried.append(entry)
    return channels, carried


def build_patch(args, old_exe, new_exe, out_dir, channel):
    try:
        import bsdiff4
    except ImportError:
        die("missing bsdiff4: pip install bsdiff4 (or omit --from-exe)")

    old_bytes = Path(old_exe).read_bytes()
    new_bytes = Path(new_exe).read_bytes()
    if not old_bytes:
        die(f"previous executable is empty: {old_exe}")
    if old_bytes == new_bytes:
        print("      previous and current executable are identical; skipping new patch")
        return None
    patch = bsdiff4.diff(old_bytes, new_bytes)
    asset = f"logos-{args.from_version}-to-{args.version}-{channel_tag(channel)}.bsdiff"
    path = out_dir / asset
    existing = path.read_bytes() if path.is_file() else None
    if existing != patch:
        atomic_write_bytes(path, patch)
    digest = hashlib.sha256(patch).hexdigest()
    saved = 100.0 - (len(patch) * 100.0 / len(new_bytes)) if new_bytes else 0.0
    print(f"      {asset}  {len(patch)} bytes (full {len(new_bytes)}, saved {saved:.1f}%)")
    return {"from": args.from_version, "asset": asset, "size": len(patch), "sha256": digest}


def write_checksums(out_dir):
    entries = []
    for path in sorted(out_dir.iterdir(), key=lambda p: p.name):
        if not path.is_file() or path.name in ("SHA256SUMS.txt",) or path.name.endswith(".tmp"):
            continue
        entries.append((path.name, path.stat().st_size, sha256_file(path)))
    lines = [f"{digest}  {name}" for name, _, digest in entries]
    atomic_write_bytes(out_dir / "SHA256SUMS.txt", ("\n".join(lines) + "\n").encode("utf-8"))
    return entries


def verify_release(out_dir, manifest, channel):
    if manifest.get("schema") != SCHEMA:
        die("self-check: manifest schema mismatch")
    ch = (manifest.get("channels") or {}).get(channel) or {}
    app = ch.get("app") or {}
    for name in (app.get("asset"), *[p.get("asset") for p in app.get("patches") or []]):
        if not valid_asset_name(name):
            die(f"self-check: unsafe asset name {name!r}")
        path = out_dir / name
        if not path.is_file():
            die(f"self-check: missing asset {name}")
    for name in [app.get("asset")] + [p.get("asset") for p in app.get("patches") or []]:
        path = out_dir / name
        node = app if name == app.get("asset") else next(p for p in app["patches"] if p["asset"] == name)
        if not SHA_RE.match(node.get("sha256") or ""):
            die(f"self-check: invalid sha256 for {name}")
        if path.stat().st_size != node.get("size"):
            die(f"self-check: size mismatch for {name}")
        if sha256_file(path) != node["sha256"]:
            die(f"self-check: sha256 mismatch for {name}")
    for patch in app.get("patches") or []:
        if patch.get("from") == app.get("version"):
            die("self-check: patch from current version")
    return app


def main():
    parser = argparse.ArgumentParser(description="Build Logos release assets and manifest (schema 1)")
    parser.add_argument("--version", required=True, help="release version, e.g. 0.1.1")
    parser.add_argument("--exe", default=str(ROOT / "build" / "bin" / "logos.exe"), help="built executable path")
    parser.add_argument("--out", default=str(ROOT / "out" / "release"), help="release output directory")
    parser.add_argument("--channel", default="windows-amd64", help="GOOS-GOARCH channel key")
    parser.add_argument("--asset", default="logos.exe", help="asset filename in manifest")
    parser.add_argument("--from-version", help="previous version used to generate an incremental patch")
    parser.add_argument("--from-exe", help="previous executable path")
    parser.add_argument("--prev-manifest", help="previous manifest.json (preserves channels and patches)")
    parser.add_argument("--prev-assets-dir", help="directory containing previous patch assets")
    args = parser.parse_args()

    args.version = validate_version(args.version, "version")
    if args.from_version:
        args.from_version = validate_version(args.from_version, "from-version")
        if args.from_version == args.version:
            die("--from-version must differ from --version")
    if bool(args.from_version) != bool(args.from_exe):
        die("--from-version and --from-exe must be provided together")
    if not valid_asset_name(args.asset):
        die(f"unsafe --asset name: {args.asset!r}")

    exe_path = Path(args.exe)
    if not exe_path.is_file():
        die(f"missing executable: {exe_path}")
    out_dir = Path(args.out)
    out_dir.mkdir(parents=True, exist_ok=True)

    print(f"[1/4] executable {exe_path}")
    target = out_dir / args.asset
    atomic_copy(exe_path, target)
    size = target.stat().st_size
    digest = sha256_file(target)
    print(f"      {args.asset}  {size} bytes  sha256 {digest[:12]}…")

    print("[2/4] channel history and patches")
    channels, carried = load_previous(args, out_dir)
    patches = [p for p in carried if p["from"] != args.from_version]
    if args.from_exe:
        old_path = Path(args.from_exe)
        if not old_path.is_file():
            die(f"previous executable not found: {old_path}")
        entry = build_patch(args, old_path, target, out_dir, args.channel)
        if entry:
            patches.append(entry)
    patches.sort(key=lambda p: p["from"])
    for patch in patches:
        print(f"      {patch['from']} -> {args.version}: {patch['asset']}")

    print("[3/4] manifest")
    app_node = {
        "version": args.version,
        "asset": args.asset,
        "size": size,
        "sha256": digest,
        "patches": patches,
    }
    channels[args.channel] = {"app": app_node}
    manifest = {
        "schema": SCHEMA,
        "generated": release_timestamp(),
        "channels": channels,
    }
    manifest_path = out_dir / "manifest.json"
    atomic_write_json(manifest_path, manifest)

    print("[4/4] checksums and self-check")
    entries = write_checksums(out_dir)
    loaded = json.loads(manifest_path.read_text(encoding="utf-8"))
    app = verify_release(out_dir, loaded, args.channel)
    print(f"      manifest: channel={args.channel} version={app['version']} patches={len(app['patches'])}")
    print(f"      assets: {', '.join(name for name, _, _ in entries)}")
    print(f"release directory: {out_dir}")


if __name__ == "__main__":
    main()
