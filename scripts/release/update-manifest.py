#!/usr/bin/env python3
# GENERATED FROM pebble-kit/tooling/release/update-manifest.py
# DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-tooling.sh to update.
from __future__ import annotations

import argparse
import base64
import datetime as dt
import functools
import json
import os
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
from dataclasses import dataclass
from pathlib import Path
from typing import Any

DEFAULT_REPO = "jarvisluk/Pebble-Bot"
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


def release_to_entry(
    rel: dict[str, Any],
    repo: str,
    *,
    rollout_percent: int | None = None,
    yanked_tags: set[str] | None = None,
    fallback_urls: list[str] | None = None,
    min_client_version: str | None = None,
    hard_gate: bool = False,
) -> tuple[SemVer, dict[str, Any]] | None:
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
    entry: dict[str, Any] = {"version": ver.normalized, "tag": tag, "name": name, "url": url}
    if notes:
        entry["notes"] = notes
    if published_at:
        entry["publishedAt"] = published_at
    if is_prerelease:
        entry["prerelease"] = True
    build_raw = rel.get("build")
    if isinstance(build_raw, int) and build_raw > 0:
        entry["build"] = build_raw
    else:
        # Derive monotonic build from SemVer when explicit build is omitted.
        entry["build"] = ver.major * 1_000_000 + ver.minor * 1_000 + ver.patch
    if rollout_percent is not None:
        entry["rolloutPercent"] = max(0, min(100, int(rollout_percent)))
    elif isinstance(rel.get("rolloutPercent"), int):
        entry["rolloutPercent"] = max(0, min(100, int(rel["rolloutPercent"])))
    yanked = bool(rel.get("yanked")) or (yanked_tags is not None and (tag in yanked_tags or ver.normalized in yanked_tags))
    if yanked:
        entry["yanked"] = True
    fb_list: list[str] = []
    if isinstance(rel.get("fallbackUrls"), list):
        fb_list.extend(str(u).strip() for u in rel["fallbackUrls"] if str(u).strip().startswith("https://"))
    if fallback_urls:
        for u in fallback_urls:
            su = str(u).strip()
            if su.startswith("https://") and su not in fb_list:
                fb_list.append(su)
    if fb_list:
        entry["fallbackUrls"] = fb_list
    compat: dict[str, Any] = {}
    if isinstance(rel.get("compat"), dict):
        for k in ("minClientVersion", "minHubVersion"):
            if rel["compat"].get(k):
                compat[k] = str(rel["compat"][k]).strip()
        if rel["compat"].get("hardGate"):
            compat["hardGate"] = True
    if min_client_version:
        compat["minClientVersion"] = min_client_version.strip()
        entry["minClientVersion"] = min_client_version.strip()
    elif compat.get("minClientVersion"):
        entry["minClientVersion"] = compat["minClientVersion"]
    if hard_gate:
        compat["hardGate"] = True
    if compat:
        entry["compat"] = compat
    return ver, entry


def build_manifest(
    releases: list[dict[str, Any]],
    repo: str,
    generated_at: str | None = None,
    *,
    rollout_percent: int | None = None,
    yanked_tags: set[str] | None = None,
    fallback_urls: list[str] | None = None,
    min_client_version: str | None = None,
    hard_gate: bool = False,
) -> dict[str, Any]:
    parsed: list[tuple[SemVer, dict[str, Any]]] = []
    for rel in releases:
        if not isinstance(rel, dict):
            continue
        item = release_to_entry(
            rel,
            repo,
            rollout_percent=rollout_percent,
            yanked_tags=yanked_tags,
            fallback_urls=fallback_urls,
            min_client_version=min_client_version,
            hard_gate=hard_gate,
        )
        if item is not None:
            parsed.append(item)

    def _cmp_item(x: tuple[SemVer, dict[str, Any]], y: tuple[SemVer, dict[str, Any]]) -> int:
        return compare_semver(x[0], y[0])

    parsed.sort(key=functools.cmp_to_key(_cmp_item), reverse=True)
    active = [(v, e) for v, e in parsed if not e.get("yanked")]
    best_prerelease: dict[str, Any] | None = active[0][1] if active else None
    best_stable: dict[str, Any] | None = next((entry for _, entry in active if not entry.get("prerelease")), None)
    ts = generated_at or dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return {
        "schemaVersion": 2,
        "repo": repo,
        "generatedAt": ts,
        "channels": {"stable": best_stable, "prerelease": best_prerelease},
    }


def sign_manifest_bytes(payload: bytes, key_pem_or_b64: str) -> str:
    """Sign manifest bytes with an Ed25519 private key (PEM via openssl or cryptography)."""
    key_text = (key_pem_or_b64 or "").strip()
    if not key_text:
        raise ValueError("empty Ed25519 signing key")
    try:
        from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
        from cryptography.hazmat.primitives.serialization import load_pem_private_key

        if "BEGIN" in key_text:
            priv = load_pem_private_key(key_text.encode("utf-8"), password=None)
        else:
            raw_seed = base64.b64decode(key_text)
            priv = Ed25519PrivateKey.from_private_bytes(raw_seed[:32])
        assert isinstance(priv, Ed25519PrivateKey)
        return base64.b64encode(priv.sign(payload)).decode("ascii")
    except ImportError:
        pass
    with tempfile.TemporaryDirectory() as tmp:
        key_path = Path(tmp) / "key.pem"
        data_path = Path(tmp) / "manifest.json"
        sig_path = Path(tmp) / "manifest.sig"
        key_path.write_text(key_text, encoding="utf-8")
        key_path.chmod(0o600)
        data_path.write_bytes(payload)
        subprocess.run(
            ["openssl", "pkeyutl", "-sign", "-inkey", str(key_path), "-rawin", "-in", str(data_path), "-out", str(sig_path)],
            check=True,
            capture_output=True,
        )
        return base64.b64encode(sig_path.read_bytes()).decode("ascii")


def build_sparkle_appcast(manifest: dict[str, Any], signature_b64: str = "") -> str:
    """Generate a Sparkle 2 compatible appcast.xml RSS feed from a Pebble manifest."""
    rss = ET.Element("rss", {"version": "2.0", "xmlns:sparkle": "http://www.andymatuschak.org/xml-namespaces/sparkle"})
    channel = ET.SubElement(rss, "channel")
    repo = str(manifest.get("repo") or DEFAULT_REPO)
    ET.SubElement(channel, "title").text = f"Pebble Updates ({repo})"
    ET.SubElement(channel, "link").text = f"https://github.com/{repo}/releases"
    ET.SubElement(channel, "description").text = "Signed update feed for Pebble"
    seen: set[str] = set()
    for ch_name in ("stable", "prerelease"):
        entry = (manifest.get("channels") or {}).get(ch_name)
        if not isinstance(entry, dict) or entry.get("yanked"):
            continue
        ver = str(entry.get("version") or "").strip()
        if not ver or ver in seen:
            continue
        seen.add(ver)
        item = ET.SubElement(channel, "item")
        ET.SubElement(item, "title").text = str(entry.get("name") or entry.get("tag") or ver)
        if entry.get("publishedAt"):
            ET.SubElement(item, "pubDate").text = str(entry["publishedAt"])
        if entry.get("notes"):
            ET.SubElement(item, "description").text = str(entry["notes"])
        ET.SubElement(item, "sparkle:shortVersionString").text = ver
        ET.SubElement(item, "sparkle:version").text = str(entry.get("build") or ver)
        if ch_name == "prerelease" or entry.get("prerelease"):
            ET.SubElement(item, "sparkle:channel").text = "prerelease"
        if isinstance(entry.get("compat"), dict) and entry["compat"].get("minClientVersion"):
            ET.SubElement(item, "sparkle:minimumSystemVersion").text = str(entry["compat"]["minClientVersion"])
        enc_attrs: dict[str, str] = {
            "url": str(entry.get("url") or f"https://github.com/{repo}/releases/latest"),
            "type": "application/octet-stream",
            "length": "0",
        }
        if signature_b64:
            enc_attrs["sparkle:edSignature"] = signature_b64
        ET.SubElement(item, "enclosure", enc_attrs)
    return '<?xml version="1.0" encoding="utf-8"?>\n' + ET.tostring(rss, encoding="unicode") + "\n"


def fetch_releases_via_gh(repo: str, per_page: int = 100, max_pages: int = 20) -> list[dict[str, Any]]:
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
    parser.add_argument("--generated-at", help="Override generatedAt RFC3339 UTC timestamp")
    parser.add_argument("--output", default="-", help="Output file path (default: stdout)")
    parser.add_argument("--sig-output", help="Optional output path for base64 Ed25519 signature (update.json.sig)")
    parser.add_argument("--signing-key-file", help="Path to Ed25519 private key PEM file for signing")
    parser.add_argument("--signing-key-env", default="PEBBLE_MANIFEST_SIGNING_KEY", help="Env var holding Ed25519 private key PEM/base64")
    parser.add_argument("--appcast-output", help="Optional output path for Sparkle 2 appcast.xml")
    parser.add_argument("--rollout-percent", type=int, help="Optional rolloutPercent (0-100) for published entries")
    parser.add_argument("--yanked-tags", help="Comma-separated release tags to mark as yanked")
    parser.add_argument("--fallback-url", action="append", default=[], help="HTTPS mirror fallback URL (repeatable)")
    parser.add_argument("--min-client-version", help="Minimum compatible client version for compat metadata")
    parser.add_argument("--hard-gate", action="store_true", help="Mark compat gate as hardGate")
    args = parser.parse_args(argv)
    repo = args.repo.strip("/")
    if args.releases_json:
        releases = json.loads(Path(args.releases_json).read_text(encoding="utf-8"))
        if not isinstance(releases, list):
            raise SystemExit("ERROR: --releases-json must contain a JSON array")
    else:
        releases = fetch_releases_via_gh(repo)
    yanked_set = {t.strip() for t in (args.yanked_tags or "").split(",") if t.strip()} or None
    manifest = build_manifest(
        releases,
        repo=repo,
        generated_at=args.generated_at,
        rollout_percent=args.rollout_percent,
        yanked_tags=yanked_set,
        fallback_urls=args.fallback_url or None,
        min_client_version=args.min_client_version,
        hard_gate=bool(args.hard_gate),
    )
    rendered = json.dumps(manifest, indent=2, ensure_ascii=False) + "\n"
    rendered_bytes = rendered.encode("utf-8")
    if args.output == "-":
        sys.stdout.write(rendered)
    else:
        out_path = Path(args.output)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(rendered, encoding="utf-8")
    sig_b64 = ""
    key_material = ""
    if args.signing_key_file:
        key_material = Path(args.signing_key_file).read_text(encoding="utf-8")
    elif args.signing_key_env and os.environ.get(args.signing_key_env, "").strip():
        key_material = os.environ[args.signing_key_env]
    if key_material and args.sig_output:
        sig_b64 = sign_manifest_bytes(rendered_bytes, key_material)
        sig_path = Path(args.sig_output)
        sig_path.parent.mkdir(parents=True, exist_ok=True)
        sig_path.write_text(sig_b64 + "\n", encoding="utf-8")
    if args.appcast_output:
        appcast_xml = build_sparkle_appcast(manifest, signature_b64=sig_b64)
        ac_path = Path(args.appcast_output)
        ac_path.parent.mkdir(parents=True, exist_ok=True)
        ac_path.write_text(appcast_xml, encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
