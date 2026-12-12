#!/usr/bin/env python3

from __future__ import annotations

import argparse
import datetime as dt
import functools
import json
import os
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path
from typing import Any

DEFAULT_REPO = "jarvisluk/pebble"
MAX_NOTES_CHARS = 8000


@dataclass(frozen=True)
class SemVer:
    major: int
    minor: int
    patch: int
    prerelease: tuple[str, ...]
    normalized: str


def _parse_non_neg_int(raw: str) -> int | None:
    if not raw or (len(raw) > 1 and raw[0] == "0") or not raw.isdigit():
        return None
    return int(raw)


def _is_valid_prerelease_id(ident: str) -> bool:
    if not ident:
        return False
    all_digits = True
    for ch in ident:
        if "0" <= ch <= "9":
            continue
        all_digits = False
        if ("a" <= ch <= "z") or ("A" <= ch <= "Z") or ch == "-":
            continue
        return False
    if all_digits and len(ident) > 1 and ident[0] == "0":
        return False
    return True


def parse_semver(raw: str) -> SemVer | None:
    text = (raw or "").strip()
    if text.startswith(("v", "V")):
        text = text[1:]
    if not text:
        return None
    if "+" in text:
        text = text.split("+", 1)[0]

    pre_str = ""
    core = text
    if "-" in text:
        core, pre_str = text.split("-", 1)
        if not pre_str:
            return None

    parts = core.split(".")
    if len(parts) != 3:
        return None
    maj = _parse_non_neg_int(parts[0])
    minor = _parse_non_neg_int(parts[1])
    patch = _parse_non_neg_int(parts[2])
    if maj is None or minor is None or patch is None:
        return None

    pre: tuple[str, ...] = ()
    if pre_str:
        ids = pre_str.split(".")
        if not all(_is_valid_prerelease_id(i) for i in ids):
            return None
        pre = tuple(ids)

    norm = f"{maj}.{minor}.{patch}"
    if pre_str:
        norm += f"-{pre_str}"
    return SemVer(maj, minor, patch, pre, norm)


def compare_semver(a: SemVer, b: SemVer) -> int:
    for xa, xb in ((a.major, b.major), (a.minor, b.minor), (a.patch, b.patch)):
        if xa != xb:
            return -1 if xa < xb else 1

    a_pre, b_pre = bool(a.prerelease), bool(b.prerelease)
    if not a_pre and not b_pre:
        return 0
    if not a_pre and b_pre:
        return 1
    if a_pre and not b_pre:
        return -1

    for ai, bi in zip(a.prerelease, b.prerelease):
        if ai == bi:
            continue
        a_num = ai.isdigit()
        b_num = bi.isdigit()
        if a_num and b_num:
            return -1 if int(ai) < int(bi) else 1
        if a_num and not b_num:
            return -1
        if not a_num and b_num:
            return 1
        return -1 if ai < bi else 1

    if len(a.prerelease) != len(b.prerelease):
        return -1 if len(a.prerelease) < len(b.prerelease) else 1
    return 0


def clamp_notes(raw: str | None) -> str:
    notes = (raw or "").strip()
    if len(notes) > MAX_NOTES_CHARS:
        return notes[: MAX_NOTES_CHARS - 1] + "…"
    return notes


def release_to_entry(rel: dict[str, Any], repo: str) -> tuple[SemVer, dict[str, Any]] | None:
    if rel.get("draft"):
        return None
    tag = str(rel.get("tag_name") or "").strip()
    ver = parse_semver(tag)
    if ver is None:
        return None

    url = str(rel.get("html_url") or "").strip() or f"https://github.com/{repo}/releases/tag/{tag}"
    name = str(rel.get("name") or "").strip() or tag
    notes = clamp_notes(str(rel.get("body") or ""))
    published_at = str(rel.get("published_at") or "").strip()
    is_prerelease = bool(rel.get("prerelease")) or bool(ver.prerelease)

    entry: dict[str, Any] = {
        "version": ver.normalized,
        "tag": tag,
        "name": name,
        "url": url,
    }
    if notes:
        entry["notes"] = notes
    if published_at:
        entry["publishedAt"] = published_at
    if is_prerelease:
        entry["prerelease"] = True
    return ver, entry


def build_manifest(
    releases: list[dict[str, Any]],
    repo: str,
    generated_at: str | None = None,
) -> dict[str, Any]:
    parsed: list[tuple[SemVer, dict[str, Any]]] = []
    for rel in releases:
        if not isinstance(rel, dict):
            continue
        item = release_to_entry(rel, repo)
        if item is not None:
            parsed.append(item)

    def _cmp_item(x: tuple[SemVer, dict[str, Any]], y: tuple[SemVer, dict[str, Any]]) -> int:
        return compare_semver(x[0], y[0])

    parsed.sort(key=functools.cmp_to_key(_cmp_item), reverse=True)

    best_prerelease: dict[str, Any] | None = parsed[0][1] if parsed else None
    best_stable: dict[str, Any] | None = next(
        (entry for _, entry in parsed if not entry.get("prerelease")),
        None,
    )

    ts = generated_at or dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return {
        "schemaVersion": 1,
        "repo": repo,
        "generatedAt": ts,
        "channels": {
            "stable": best_stable,
            "prerelease": best_prerelease,
        },
    }


def fetch_releases_via_gh(
    repo: str,
    per_page: int = 100,
    max_pages: int = 20,
) -> list[dict[str, Any]]:
    all_releases: list[dict[str, Any]] = []
    for page in range(1, max_pages + 1):
        proc = subprocess.run(
            ["gh", "api", f"repos/{repo}/releases?per_page={per_page}&page={page}"],
            check=True,
            capture_output=True,
            text=True,
        )
        data = json.loads(proc.stdout)
        if not isinstance(data, list):
            raise ValueError("expected JSON array from GitHub releases API")
        all_releases.extend(data)
        if len(data) < per_page:
            break
    return all_releases


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Build static Pebble update.json manifest")
    parser.add_argument(
        "--repo",
        default=os.environ.get("GITHUB_REPOSITORY", "").strip() or DEFAULT_REPO,
        help=f"GitHub owner/repo (default: GITHUB_REPOSITORY or {DEFAULT_REPO})",
    )
    parser.add_argument(
        "--releases-json",
        help="Path to a JSON file containing GitHub Releases API array (skips gh api call)",
    )
    parser.add_argument(
        "--generated-at",
        help="Override generatedAt RFC3339 UTC timestamp",
    )
    parser.add_argument(
        "--output",
        default="-",
        help="Output file path (default: stdout)",
    )
    args = parser.parse_args(argv)

    repo = args.repo.strip("/")
    if args.releases_json:
        releases = json.loads(Path(args.releases_json).read_text(encoding="utf-8"))
        if not isinstance(releases, list):
            raise SystemExit("ERROR: --releases-json must contain a JSON array")
    else:
        releases = fetch_releases_via_gh(repo)

    manifest = build_manifest(releases, repo=repo, generated_at=args.generated_at)
    rendered = json.dumps(manifest, indent=2, ensure_ascii=False) + "\n"

    if args.output == "-":
        sys.stdout.write(rendered)
    else:
        out_path = Path(args.output)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(rendered, encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
