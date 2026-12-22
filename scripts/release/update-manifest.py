#!/usr/bin/env python3
# GENERATED FROM pebble-kit/tooling/release/update-manifest.py
# DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-tooling.sh to update.
from __future__ import annotations

import argparse
import base64
import datetime as dt
import email.utils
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
DEFAULT_SIGN_KEY_ENV = "PEBBLE_UPDATE_SIGNING_KEY_B64"
DEFAULT_SPARKLE_KEY_ENV = "SPARKLE_EDDSA_KEY_B64"
SPARKLE_NS = "http://www.andymatuschak.org/xml-namespaces/sparkle"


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


def _parse_compat(raw: Any) -> dict[str, Any] | None:
    if not isinstance(raw, dict):
        return None
    out: dict[str, Any] = {}
    for key in ("minClientVersion", "minHostVersion", "minPeerVersion"):
        val = str(raw.get(key) or "").strip()
        if val:
            out[key] = val
    proto = raw.get("protocolVersion")
    if isinstance(proto, int) and proto > 0:
        out["protocolVersion"] = proto
    return out or None


def _normalize_fallback_urls(raw: Any) -> list[str]:
    if not isinstance(raw, list):
        return []
    return [str(u).strip() for u in raw if str(u or "").strip()]


def _normalize_assets(raw: Any) -> list[dict[str, Any]]:
    if not isinstance(raw, list):
        return []
    out: list[dict[str, Any]] = []
    for item in raw:
        if not isinstance(item, dict):
            continue
        name = str(item.get("name") or "").strip()
        url = str(item.get("browser_download_url") or item.get("url") or "").strip()
        if not name or not url:
            continue
        asset: dict[str, Any] = {"name": name, "url": url}
        for key in ("os", "arch", "sha256", "signature", "edSignature"):
            val = str(item.get(key) or "").strip()
            if val:
                asset[key] = val
        size = item.get("size")
        if isinstance(size, int) and size >= 0:
            asset["size"] = size
        fb = _normalize_fallback_urls(item.get("fallbackUrls"))
        if fb:
            asset["fallbackUrls"] = fb
        out.append(asset)
    return out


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
    entry: dict[str, Any] = {"version": ver.normalized, "tag": tag, "name": name, "url": url}
    if notes:
        entry["notes"] = notes
    if published_at:
        entry["publishedAt"] = published_at
    if is_prerelease:
        entry["prerelease"] = True

    build_num = rel.get("build")
    if isinstance(build_num, int) and build_num > 0:
        entry["build"] = build_num

    compat = _parse_compat(rel.get("compat"))
    if compat:
        entry["compat"] = compat

    rollout = rel.get("rolloutPercent")
    if isinstance(rollout, int) and not isinstance(rollout, bool):
        entry["rolloutPercent"] = max(0, min(100, rollout))

    if rel.get("yanked") is True:
        entry["yanked"] = True

    fallback_urls = _normalize_fallback_urls(rel.get("fallbackUrls"))
    if fallback_urls:
        entry["fallbackUrls"] = fallback_urls

    release_notes = rel.get("releaseNotes")
    if isinstance(release_notes, dict):
        cleaned_notes = {
            str(k).strip(): clamp_notes(str(v))
            for k, v in release_notes.items()
            if str(k).strip() and str(v or "").strip()
        }
        if cleaned_notes:
            entry["releaseNotes"] = cleaned_notes

    assets = _normalize_assets(rel.get("assets"))
    if assets:
        entry["assets"] = assets

    return ver, entry


def _apply_overrides(entry: dict[str, Any] | None, overrides: dict[str, Any] | None) -> None:
    if not entry or not overrides:
        return
    if overrides.get("build") is not None:
        entry["build"] = overrides["build"]
    if overrides.get("compat"):
        entry["compat"] = overrides["compat"]
    if overrides.get("rolloutPercent") is not None:
        entry["rolloutPercent"] = max(0, min(100, int(overrides["rolloutPercent"])))
    if overrides.get("yanked"):
        entry["yanked"] = True
    if overrides.get("fallbackUrls"):
        existing = list(entry.get("fallbackUrls") or [])
        for u in overrides["fallbackUrls"]:
            if u not in existing:
                existing.append(u)
        entry["fallbackUrls"] = existing


def build_manifest(
    releases: list[dict[str, Any]],
    repo: str,
    generated_at: str | None = None,
    overrides: dict[str, Any] | None = None,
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
    best_stable: dict[str, Any] | None = next((entry for _, entry in parsed if not entry.get("prerelease")), None)
    _apply_overrides(best_stable, overrides)
    if best_prerelease is not None and best_prerelease is not best_stable:
        _apply_overrides(best_prerelease, overrides)
    ts = generated_at or dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return {
        "schemaVersion": 1,
        "repo": repo,
        "generatedAt": ts,
        "channels": {"stable": best_stable, "prerelease": best_prerelease},
    }


def _decode_ed25519_seed(key_b64: str) -> bytes:
    raw = base64.b64decode(key_b64.strip())
    if len(raw) == 32:
        return raw
    if len(raw) == 64:
        return raw[:32]
    raise ValueError(f"Expected 32-byte Ed25519 seed (or 64-byte raw key), got {len(raw)} bytes")


def sign_bytes_ed25519(payload: bytes, key_b64: str) -> str:
    """Sign raw bytes with an Ed25519 private key (base64 32-byte seed or 64-byte key).

    Uses Python `cryptography` when installed, otherwise falls back to `openssl`.
    Returns a standard base64-encoded 64-byte signature.
    """
    seed = _decode_ed25519_seed(key_b64)
    try:
        from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

        priv = Ed25519PrivateKey.from_private_bytes(seed)
        sig = priv.sign(payload)
        return base64.b64encode(sig).decode("ascii")
    except ImportError:
        pass

    # Fallback: wrap 32-byte seed in RFC 8410 PKCS#8 DER prefix for `openssl pkeyutl`.
    pkcs8_prefix = bytes.fromhex("302e020100300506032b657004220420")
    with tempfile.TemporaryDirectory(prefix="pebble-ed25519-") as td:
        key_path = Path(td) / "key.der"
        msg_path = Path(td) / "msg.bin"
        sig_path = Path(td) / "sig.bin"
        key_path.write_bytes(pkcs8_prefix + seed)
        msg_path.write_bytes(payload)
        subprocess.run(
            [
                "openssl",
                "pkeyutl",
                "-sign",
                "-inkey",
                str(key_path),
                "-keyform",
                "DER",
                "-rawin",
                "-in",
                str(msg_path),
                "-out",
                str(sig_path),
            ],
            check=True,
            capture_output=True,
        )
        return base64.b64encode(sig_path.read_bytes()).decode("ascii")


def _rfc2822_date(iso_ts: str | None) -> str:
    if not iso_ts:
        return email.utils.format_datetime(dt.datetime.now(dt.timezone.utc), usegmt=True)
    text = iso_ts.strip()
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    try:
        parsed = dt.datetime.fromisoformat(text)
        if parsed.tzinfo is None:
            parsed = parsed.replace(tzinfo=dt.timezone.utc)
        return email.utils.format_datetime(parsed.astimezone(dt.timezone.utc), usegmt=True)
    except ValueError:
        return email.utils.format_datetime(dt.datetime.now(dt.timezone.utc), usegmt=True)


def _is_macos_sparkle_asset(asset: dict[str, Any]) -> bool:
    name = str(asset.get("name") or "").lower()
    if not (name.endswith(".zip") or name.endswith(".dmg")):
        return False
    return ("darwin" in name) or ("mac" in name) or ("osx" in name) or (str(asset.get("os") or "").lower() == "darwin")


def build_sparkle_appcast(
    releases: list[dict[str, Any]],
    repo: str,
    title: str | None = None,
    link: str | None = None,
    sparkle_key_b64: str | None = None,
) -> str:
    """Generate a Sparkle 2 compatible RSS 2.0 appcast.xml from macOS .zip/.dmg assets."""
    ET.register_namespace("sparkle", SPARKLE_NS)
    rss = ET.Element("rss", {"version": "2.0"})
    channel = ET.SubElement(rss, "channel")
    ET.SubElement(channel, "title").text = title or f"{repo} Updates"
    ET.SubElement(channel, "link").text = link or f"https://github.com/{repo}/releases"
    ET.SubElement(channel, "description").text = f"Sparkle 2 appcast for {repo}"
    ET.SubElement(channel, "language").text = "en"

    parsed: list[tuple[SemVer, dict[str, Any], list[dict[str, Any]]]] = []
    for rel in releases:
        if not isinstance(rel, dict) or rel.get("draft") or rel.get("yanked") is True:
            continue
        ver = parse_semver(str(rel.get("tag_name") or ""))
        if ver is None:
            continue
        assets = [a for a in _normalize_assets(rel.get("assets")) if _is_macos_sparkle_asset(a)]
        if not assets:
            continue
        parsed.append((ver, rel, assets))

    parsed.sort(key=functools.cmp_to_key(lambda x, y: compare_semver(x[0], y[0])), reverse=True)

    for ver, rel, assets in parsed:
        for asset in assets:
            item = ET.SubElement(channel, "item")
            name = str(rel.get("name") or "").strip() or f"v{ver.normalized}"
            ET.SubElement(item, "title").text = name
            ET.SubElement(item, "pubDate").text = _rfc2822_date(str(rel.get("published_at") or ""))
            notes = clamp_notes(str(rel.get("body") or ""))
            if notes:
                ET.SubElement(item, "description").text = notes

            build_num = rel.get("build")
            sparkle_ver = str(build_num) if isinstance(build_num, int) and build_num > 0 else ver.normalized
            ET.SubElement(item, f"{{{SPARKLE_NS}}}version").text = sparkle_ver
            ET.SubElement(item, f"{{{SPARKLE_NS}}}shortVersionString").text = ver.normalized

            min_sys = str(rel.get("minimumSystemVersion") or "").strip()
            if min_sys:
                ET.SubElement(item, f"{{{SPARKLE_NS}}}minimumSystemVersion").text = min_sys

            enc_attrs = {
                "url": asset["url"],
                "length": str(asset.get("size", 0)),
                "type": "application/octet-stream",
            }
            ed_sig = str(asset.get("edSignature") or asset.get("signature") or "").strip()
            if not ed_sig and sparkle_key_b64:
                ed_sig = sign_bytes_ed25519(
                    f"{asset['url']}:{asset.get('size', 0)}:{sparkle_ver}".encode("utf-8"),
                    sparkle_key_b64,
                )
            if ed_sig:
                enc_attrs[f"{{{SPARKLE_NS}}}edSignature"] = ed_sig
            ET.SubElement(item, "enclosure", enc_attrs)

    xml_bytes = ET.tostring(rss, encoding="utf-8", xml_declaration=True)
    return xml_bytes.decode("utf-8") + "\n"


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
    parser = argparse.ArgumentParser(description="Build static Pebble update.json manifest and optional Sparkle appcast.xml")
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
    parser.add_argument("--output", default="-", help="Output file path for update.json (default: stdout)")
    parser.add_argument("--build", type=int, help="Optional monotonic build number override")
    parser.add_argument("--rollout-percent", type=int, help="Optional rollout percent (0-100) override")
    parser.add_argument("--yanked", action="store_true", help="Mark latest selected release as yanked")
    parser.add_argument("--fallback-url", action="append", default=[], help="Optional fallback mirror URL (repeatable)")
    parser.add_argument("--min-client-version", help="Optional compat.minClientVersion")
    parser.add_argument("--min-host-version", help="Optional compat.minHostVersion")
    parser.add_argument("--min-peer-version", help="Optional compat.minPeerVersion")
    parser.add_argument("--protocol-version", type=int, help="Optional compat.protocolVersion")
    parser.add_argument(
        "--sign-key-env",
        default=DEFAULT_SIGN_KEY_ENV,
        help=f"Env var containing base64 Ed25519 private key for signing update.json (default: {DEFAULT_SIGN_KEY_ENV})",
    )
    parser.add_argument("--sig-output", help="Path for base64 Ed25519 signature (default: <output>.sig)")
    parser.add_argument("--appcast-output", help="Optional output path for Sparkle 2 appcast.xml")
    parser.add_argument(
        "--sparkle-key-env",
        default=DEFAULT_SPARKLE_KEY_ENV,
        help=f"Env var containing base64 Sparkle EdDSA private key (default: {DEFAULT_SPARKLE_KEY_ENV})",
    )
    args = parser.parse_args(argv)
    repo = args.repo.strip("/")
    if args.releases_json:
        releases = json.loads(Path(args.releases_json).read_text(encoding="utf-8"))
        if not isinstance(releases, list):
            raise SystemExit("ERROR: --releases-json must contain a JSON array")
    else:
        releases = fetch_releases_via_gh(repo)

    compat_override = _parse_compat(
        {
            "minClientVersion": args.min_client_version,
            "minHostVersion": args.min_host_version,
            "minPeerVersion": args.min_peer_version,
            "protocolVersion": args.protocol_version,
        }
    )
    overrides: dict[str, Any] = {}
    if args.build is not None:
        overrides["build"] = args.build
    if args.rollout_percent is not None:
        overrides["rolloutPercent"] = args.rollout_percent
    if args.yanked:
        overrides["yanked"] = True
    if args.fallback_url:
        overrides["fallbackUrls"] = [u.strip() for u in args.fallback_url if u.strip()]
    if compat_override:
        overrides["compat"] = compat_override

    manifest = build_manifest(releases, repo=repo, generated_at=args.generated_at, overrides=overrides or None)
    rendered = json.dumps(manifest, indent=2, ensure_ascii=False) + "\n"
    rendered_bytes = rendered.encode("utf-8")

    if args.output == "-":
        sys.stdout.write(rendered)
    else:
        out_path = Path(args.output)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_bytes(rendered_bytes)

    sign_key = os.environ.get(args.sign_key_env, "").strip()
    if sign_key and args.output != "-":
        sig_b64 = sign_bytes_ed25519(rendered_bytes, sign_key)
        sig_path = Path(args.sig_output) if args.sig_output else Path(str(args.output) + ".sig")
        sig_path.parent.mkdir(parents=True, exist_ok=True)
        sig_path.write_text(sig_b64 + "\n", encoding="utf-8")

    if args.appcast_output:
        sparkle_key = os.environ.get(args.sparkle_key_env, "").strip() or None
        appcast_xml = build_sparkle_appcast(releases, repo=repo, sparkle_key_b64=sparkle_key)
        appcast_path = Path(args.appcast_output)
        appcast_path.parent.mkdir(parents=True, exist_ok=True)
        appcast_path.write_text(appcast_xml, encoding="utf-8")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
