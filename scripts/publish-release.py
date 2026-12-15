#!/usr/bin/env python3
"""Publish a verified Logos release through a draft transaction.

Reads the output of scripts/make-release.py, verifies every file against
manifest.json / SHA256SUMS.txt, uploads to a draft GitHub Release, checks the
remote size and sha256 digest for each asset, then publishes it as latest.

Requires the GitHub CLI (`gh`) with GH_TOKEN/GITHUB_TOKEN in the environment:

    python scripts/publish-release.py --version 0.1.0
    python scripts/publish-release.py --version 0.1.0 --republish
"""

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DEFAULT_REPO = "ProbiusOfficial/logos"
SEMVER_RE = re.compile(r"^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$")
SHA_RE = re.compile(r"^[0-9a-f]{64}$")


def die(message):
    raise SystemExit("publish-release: " + message)


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def gh(*args, capture=True, check=True):
    cmd = ["gh", *args]
    proc = subprocess.run(cmd, text=True, capture_output=capture)
    if proc.stderr and proc.stderr.strip():
        print(proc.stderr.rstrip(), file=sys.stderr)
    if check and proc.returncode != 0:
        die(f"command failed ({proc.returncode}): gh {' '.join(args)}")
    return proc


def load_and_verify(assets_dir, version):
    manifest_path = assets_dir / "manifest.json"
    sums_path = assets_dir / "SHA256SUMS.txt"
    if not manifest_path.is_file():
        die(f"missing {manifest_path}")
    if not sums_path.is_file():
        die(f"missing {sums_path}")
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    if manifest.get("schema") != 1:
        die(f"unsupported manifest schema: {manifest.get('schema')!r}")

    channels = manifest.get("channels")
    if not isinstance(channels, dict) or not channels:
        die("manifest has no channels")
    versions = set()
    referenced = set()
    for key, channel in channels.items():
        app = (channel or {}).get("app")
        if not isinstance(app, dict):
            die(f"channel {key} has no app node")
        versions.add(str(app.get("version") or ""))
        nodes = [app, *(app.get("patches") or [])]
        for node in nodes:
            asset = node.get("asset")
            if not isinstance(asset, str) or not asset or "/" in asset or "\\" in asset:
                die(f"channel {key} has unsafe asset name: {asset!r}")
            path = assets_dir / asset
            if not path.is_file():
                die(f"missing asset referenced by manifest: {asset}")
            size = node.get("size")
            digest = str(node.get("sha256") or "").lower()
            if not isinstance(size, int) or path.stat().st_size != size:
                die(f"size mismatch for {asset} vs manifest")
            if not SHA_RE.match(digest) or sha256_file(path) != digest:
                die(f"sha256 mismatch for {asset} vs manifest")
            referenced.add(asset)
    if version not in versions:
        die(f"manifest does not contain version {version} (found {sorted(versions)})")

    # Cross-check SHA256SUMS.txt covers exactly the release files.
    sums = {}
    for line in sums_path.read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        parts = line.split(None, 1)
        if len(parts) != 2 or not SHA_RE.match(parts[0]):
            die(f"invalid SHA256SUMS line: {line!r}")
        name = parts[1].strip().lstrip("*")
        if name in sums:
            die(f"duplicate checksum entry: {name}")
        sums[name] = parts[0]
    expected = {"manifest.json", "SHA256SUMS.txt"} | referenced
    actual = {p.name for p in assets_dir.iterdir()
              if p.is_file() and not p.name.endswith((".tmp", ".part"))}
    if actual != expected:
        die(f"release directory contents mismatch: extra={sorted(actual - expected)} "
            f"missing={sorted(expected - actual)}")
    for name in sorted(expected - {"SHA256SUMS.txt"}):
        path = assets_dir / name
        if sums.get(name) != sha256_file(path):
            die(f"SHA256SUMS mismatch for {name}")
    if sums.get("SHA256SUMS.txt") is not None:
        die("SHA256SUMS.txt must not list itself")

    items = {}
    for name in sorted(expected):
        path = assets_dir / name
        items[name] = {"path": str(path), "size": path.stat().st_size, "sha256": sha256_file(path)}
    return items


def resolve_tag(repo, tag):
    proc = gh("api", f"repos/{repo}/git/ref/tags/{tag}", check=False)
    if proc.returncode != 0:
        return None
    try:
        obj = json.loads(proc.stdout)["object"]
    except (ValueError, KeyError, TypeError):
        return None
    while obj.get("type") == "tag":
        peeled = gh("api", f"repos/{repo}/git/tags/{obj.get('sha')}")
        obj = json.loads(peeled.stdout).get("object") or {}
    return str(obj.get("sha") or "").lower()


def release_info(repo, tag, required=True):
    proc = gh("release", "view", tag, "--repo", repo,
              "--json", "tagName,isDraft,isPrerelease,targetCommitish,assets", check=False)
    if proc.returncode != 0:
        if required:
            die(f"unable to read release {tag}")
        return None
    return json.loads(proc.stdout)


def differences(info, items):
    assets = info.get("assets") or []
    remote = {a.get("name"): a for a in assets}
    problems = []
    if len(remote) != len(assets):
        problems.append("duplicate remote asset names")
    for name in sorted(set(items) - set(remote)):
        problems.append(f"missing:{name}")
    for name in sorted(set(remote) - set(items)):
        problems.append(f"extra:{name}")
    for name, item in items.items():
        asset = remote.get(name)
        if not asset:
            continue
        if (asset.get("state") != "uploaded" or asset.get("size") != item["size"]
                or asset.get("digest") != f"sha256:{item['sha256']}"):
            problems.append(
                f"invalid:{name}(state={asset.get('state')},size={asset.get('size')},"
                f"digest={asset.get('digest')})")
    return problems


def wait_valid(repo, tag, items):
    info = release_info(repo, tag)
    for _ in range(15):
        problems = differences(info, items)
        if not problems:
            return info
        time.sleep(2)
        info = release_info(repo, tag)
    die("remote release verification failed: " + ", ".join(differences(info, items)))


def main():
    parser = argparse.ArgumentParser(description="Publish a Logos release via verified draft transaction")
    parser.add_argument("--version", required=True)
    parser.add_argument("--assets-dir", default=str(ROOT / "out" / "release"))
    parser.add_argument("--repo", default=DEFAULT_REPO)
    parser.add_argument("--tag")
    parser.add_argument("--target", help="target commit SHA (defaults to HEAD)")
    parser.add_argument("--republish", action="store_true", help="replace an existing release whose assets differ")
    args = parser.parse_args()

    version = args.version.strip().lstrip("vV")
    if not SEMVER_RE.match(version):
        die(f"invalid version: {args.version!r}")
    tag = args.tag or ("v" + version)
    target = (args.target or "").strip().lower()
    if not target:
        proc = subprocess.run(["git", "rev-parse", "HEAD"], text=True, capture_output=True)
        if proc.returncode != 0:
            die("cannot resolve git HEAD: " + proc.stderr.strip())
        target = proc.stdout.strip().lower()
    if not re.fullmatch(r"[0-9a-f]{40}", target):
        die(f"invalid target commit: {target!r}")

    assets_dir = Path(args.assets_dir)
    items = load_and_verify(assets_dir, version)
    print(f"verified {len(items)} release assets for {tag}")

    remote_sha = resolve_tag(args.repo, tag)
    if remote_sha and remote_sha != target:
        die(f"tag {tag} points to {remote_sha}, but this run targets {target}")

    info = release_info(args.repo, tag, required=False)
    if info and info.get("isDraft"):
        info_target = str(info.get("targetCommitish") or "").lower()
        if info_target and info_target != target:
            if not args.republish:
                die(f"existing draft target {info_target} differs from {target}; pass --republish")
            gh("release", "edit", tag, "--repo", args.repo, "--target", target)
            info = release_info(args.repo, tag)
    if info and not info.get("isDraft"):
        problems = differences(info, items)
        if info.get("isPrerelease"):
            problems.append("prerelease:true")
        if not problems:
            print(f"published release {tag} already matches all verified assets")
            return
        if not args.republish:
            die(f"published release {tag} differs ({', '.join(problems)}); "
                "rerun with --republish to replace it")
        gh("release", "edit", tag, "--repo", args.repo, "--draft", "--target", target)
        info = release_info(args.repo, tag)
        if not info.get("isDraft"):
            die(f"failed to demote {tag} to a draft")

    if not info:
        gh("release", "create", tag, "--repo", args.repo, "--draft", "--target", target,
           "--title", tag, "--generate-notes", "--latest=false")
        info = release_info(args.repo, tag)
        if not info.get("isDraft"):
            die(f"new release {tag} was not created as a draft")

    paths = [item["path"] for item in items.values()]
    gh("release", "upload", tag, "--repo", args.repo, "--clobber", *paths)
    info = release_info(args.repo, tag)
    expected_names = set(items)
    for asset in info.get("assets") or []:
        if asset.get("name") not in expected_names:
            gh("api", "--method", "DELETE",
               f"repos/{args.repo}/releases/assets/{asset['id']}")
    wait_valid(args.repo, tag, items)
    gh("release", "edit", tag, "--repo", args.repo, "--draft=false", "--prerelease=false", "--latest")
    published = wait_valid(args.repo, tag, items)
    if published.get("isDraft") or published.get("isPrerelease"):
        die("release did not become a published stable release")
    remote_sha = resolve_tag(args.repo, tag)
    if remote_sha != target:
        die(f"published tag {tag} points to {remote_sha}, expected {target}")
    print(f"published {tag}: {len(items)} verified assets, latest")


if __name__ == "__main__":
    main()
