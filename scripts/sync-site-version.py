#!/usr/bin/env python3
"""Sync static website version references to the latest public GitHub Release.

Keeps JSON-LD ``softwareVersion``, ``llms.txt``, ``llms-full.txt``,
``site/modules/releases.js`` fallback version, and interactive demo version
strings aligned with the latest published (non-draft, non-prerelease) GitHub
Release so internal unreleased bumps in ``version.json`` never leak to the
public website.

Usage:
  python3 scripts/sync-site-version.py --from-github-release
  python3 scripts/sync-site-version.py --version 0.3.161 --build 554
  python3 scripts/sync-site-version.py --from-github-release --check
"""

from __future__ import annotations

import argparse
import base64
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Callable

DEFAULT_REPO = "jarvisluk/Pebble-Bot"
SEMVER_RE = re.compile(r"^\d+\.\d+\.\d+$")


def _detect_github_token() -> str:
    for key in ("GH_TOKEN", "GITHUB_TOKEN"):
        val = os.environ.get(key, "").strip()
        if val:
            return val
    try:
        proc = subprocess.run(
            ["gh", "auth", "token"],
            check=False,
            capture_output=True,
            text=True,
            timeout=5,
        )
        if proc.returncode == 0 and proc.stdout.strip():
            return proc.stdout.strip()
    except OSError:
        pass
    return ""


def _github_api_json(url: str, token: str = "", retries: int = 3) -> dict | None:
    headers = {
        "Accept": "application/vnd.github+json",
        "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": "pebble-site-version-sync",
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"

    last_err: Exception | None = None
    for attempt in range(1, retries + 1):
        req = urllib.request.Request(url, headers=headers)
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as err:
            if err.code == 404:
                return None
            last_err = err
            if err.code < 500 and err.code != 429:
                raise
        except (urllib.error.URLError, TimeoutError, json.JSONDecodeError) as err:
            last_err = err
        if attempt < retries:
            time.sleep(2 * attempt)
    assert last_err is not None
    raise last_err


def _resolve_build_from_local_git(repo_root: Path, tag: str) -> int | None:
    try:
        proc = subprocess.run(
            ["git", "-C", str(repo_root), "show", f"{tag}:version.json"],
            check=False,
            capture_output=True,
            text=True,
            timeout=5,
        )
        if proc.returncode == 0 and proc.stdout.strip():
            data = json.loads(proc.stdout)
            build = data.get("build")
            if isinstance(build, int) and build > 0:
                return build
    except (OSError, json.JSONDecodeError, ValueError):
        pass
    return None


def _resolve_build_from_github(repo: str, tag: str, token: str) -> int | None:
    url = f"https://api.github.com/repos/{repo}/contents/version.json?ref={tag}"
    payload = _github_api_json(url, token=token)
    if not payload or "content" not in payload:
        return None
    try:
        raw = base64.b64decode(payload["content"]).decode("utf-8")
        data = json.loads(raw)
        build = data.get("build")
        if isinstance(build, int) and build > 0:
            return build
    except (ValueError, json.JSONDecodeError):
        return None
    return None


def fetch_latest_public_release(
    repo: str,
    repo_root: Path,
    token: str = "",
) -> tuple[str, int | None] | None:
    """Return ``(version, build)`` for the latest public GitHub Release, or None if 404."""
    url = f"https://api.github.com/repos/{repo}/releases/latest"
    payload = _github_api_json(url, token=token)
    if payload is None:
        return None
    if payload.get("draft") or payload.get("prerelease"):
        raise RuntimeError(
            f"Unexpected draft/prerelease returned by /releases/latest: {payload.get('tag_name')!r}"
        )
    tag = str(payload.get("tag_name") or "").strip()
    version = tag[1:] if tag.startswith("v") else tag
    if not SEMVER_RE.match(version):
        raise RuntimeError(f"Latest public release tag {tag!r} is not a strict X.Y.Z SemVer tag")

    build = _resolve_build_from_local_git(repo_root, tag)
    if build is None:
        build = _resolve_build_from_github(repo, tag, token=token)
    return version, build


def _replace_required(
    content: str,
    pattern: str,
    replacement: str | Callable[[re.Match[str]], str],
    *,
    rel_path: str,
    min_count: int = 1,
) -> str:
    updated, count = re.subn(pattern, replacement, content)
    if count < min_count:
        raise RuntimeError(
            f"Expected at least {min_count} match(es) for {pattern!r} in {rel_path}, found {count}"
        )
    return updated


def sync_site_files(
    site_dir: Path,
    version: str,
    build: int | None = None,
    *,
    check_only: bool = False,
    dry_run: bool = False,
) -> list[str]:
    """Update or verify all static version references under ``site_dir``."""
    if not SEMVER_RE.match(version):
        raise ValueError(f"Invalid version {version!r}; expected strict X.Y.Z")
    if build is not None and (not isinstance(build, int) or build <= 0):
        raise ValueError(f"Invalid build {build!r}; expected positive integer")

    llms_full_version = f"{version} (build {build})" if build is not None else version

    targets: list[tuple[str, list[tuple[str, str, int]]]] = [
        (
            "index.html",
            [
                (
                    r'("softwareVersion"\s*:\s*")\d+\.\d+\.\d+(")',
                    rf"\g<1>{version}\g<2>",
                    1,
                ),
            ],
        ),
        (
            "zh/index.html",
            [
                (
                    r'("softwareVersion"\s*:\s*")\d+\.\d+\.\d+(")',
                    rf"\g<1>{version}\g<2>",
                    1,
                ),
            ],
        ),
        (
            "llms.txt",
            [
                (
                    r"(> Private-mesh persistent bots & multi-agent orchestrator \(v)\d+\.\d+\.\d+(\))",
                    rf"\g<1>{version}\g<2>",
                    1,
                ),
            ],
        ),
        (
            "llms-full.txt",
            [
                (
                    r"(- \*\*Version\*\*:\s*)\d+\.\d+\.\d+(?:\s*\(build \d+\))?",
                    rf"\g<1>{llms_full_version}",
                    1,
                ),
            ],
        ),
        (
            "modules/releases.js",
            [
                (
                    r"(const FALLBACK_VERSION\s*=\s*['\"])\d+\.\d+\.\d+(['\"];)",
                    rf"\g<1>{version}\g<2>",
                    1,
                ),
            ],
        ),
        (
            "demo/panels.js",
            [
                (
                    r"(Pebble v)\d+\.\d+\.\d+",
                    rf"\g<1>{version}",
                    3,
                ),
            ],
        ),
    ]

    changed: list[str] = []
    for rel_path, rules in targets:
        file_path = site_dir / rel_path
        if not file_path.is_file():
            raise FileNotFoundError(f"Expected site file not found: {file_path}")
        original = file_path.read_text(encoding="utf-8")
        updated = original
        for pattern, replacement, min_count in rules:
            updated = _replace_required(
                updated,
                pattern,
                replacement,
                rel_path=rel_path,
                min_count=min_count,
            )
        if updated != original:
            changed.append(rel_path)
            if not check_only and not dry_run:
                file_path.write_text(updated, encoding="utf-8")

    return changed


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Sync static website version fields to the latest public GitHub Release."
    )
    src = parser.add_mutually_exclusive_group(required=True)
    src.add_argument(
        "--from-github-release",
        action="store_true",
        help="Resolve version (and build) from GitHub /releases/latest (non-draft, non-prerelease).",
    )
    src.add_argument(
        "--version",
        help="Explicit SemVer version (X.Y.Z) to stamp into site/.",
    )
    parser.add_argument(
        "--build",
        type=int,
        default=None,
        help="Optional positive integer build number (used in llms-full.txt).",
    )
    parser.add_argument(
        "--repo",
        default=os.environ.get("GITHUB_REPOSITORY") or DEFAULT_REPO,
        help=f"GitHub repository slug (default: GITHUB_REPOSITORY or {DEFAULT_REPO}).",
    )
    parser.add_argument(
        "--site-dir",
        default=None,
        help="Path to site directory (default: <repo_root>/site).",
    )
    parser.add_argument(
        "--check",
        action="store_true",
        help="Exit non-zero if any site file differs from the target version.",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Show which files would change without writing.",
    )
    parser.add_argument(
        "--strict-release",
        action="store_true",
        help="Fail instead of skipping when the repository has no public GitHub Release yet (HTTP 404).",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    repo_root = Path(__file__).resolve().parent.parent
    site_dir = Path(args.site_dir) if args.site_dir else repo_root / "site"

    if args.from_github_release:
        token = _detect_github_token()
        resolved = fetch_latest_public_release(args.repo, repo_root=repo_root, token=token)
        if resolved is None:
            msg = f"[sync-site-version] No public GitHub Release found for {args.repo}"
            if args.strict_release:
                print(f"ERROR: {msg}", file=sys.stderr)
                return 1
            print(f"{msg}; keeping existing site/ version untouched.")
            return 0
        version, build = resolved
    else:
        version = args.version.lstrip("v")
        build = args.build

    changed = sync_site_files(
        site_dir=site_dir,
        version=version,
        build=build,
        check_only=args.check,
        dry_run=args.dry_run,
    )

    label = f"v{version} (build {build})" if build is not None else f"v{version}"
    if args.check:
        if changed:
            print(
                f"[sync-site-version] DRIFT detected against {label}: {', '.join(changed)}",
                file=sys.stderr,
            )
            return 1
        print(f"[sync-site-version] OK: site/ matches {label}.")
        return 0

    if args.dry_run:
        if changed:
            print(f"[sync-site-version] DRY-RUN would update for {label}: {', '.join(changed)}")
        else:
            print(f"[sync-site-version] DRY-RUN already aligned with {label}.")
        return 0

    if changed:
        print(f"[sync-site-version] Synced site/ to {label}: {', '.join(changed)}")
    else:
        print(f"[sync-site-version] site/ already at {label}.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
