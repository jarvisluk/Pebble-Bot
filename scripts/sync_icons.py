#!/usr/bin/env python3
"""Generate, sync, and verify Pebble icon assets across Apple, Android, Web, Site, and Desktop.

Usage:
  python3 scripts/sync_icons.py                # Regenerate icons, sync harness SVGs, update scripts/icons.manifest.json
  python3 scripts/sync_icons.py --refresh-syso # Refresh Windows .syso files & manifest hashes (pure Python stdlib)
  python3 scripts/sync_icons.py --check        # Cross-platform CI check (pure Python stdlib, no swift/iconutil/PIL)
"""

from __future__ import annotations

import argparse
import hashlib
import json
import shutil
import struct
import subprocess
import sys
from pathlib import Path
from typing import Any

PNG_SIGNATURE = b"\x89PNG\r\n\x1a\n"

GENERATOR_SCRIPTS = (
    "scripts/generate-icons.swift",
    "scripts/generate-win-syso.py",
)

STATIC_OUTPUTS = (
    "apps/apple/Pebble/Assets.xcassets/AppIcon.appiconset/icon.png",
    "apps/apple/Pebble/Assets.xcassets/AppIcon.appiconset/icon-dark.png",
    "apps/apple/Pebble/Assets.xcassets/AppIcon.appiconset/icon-tinted.png",
    "apps/apple/Pebble/Assets.xcassets/MenuBarIcon.imageset/menubar@1x.png",
    "apps/apple/Pebble/Assets.xcassets/MenuBarIcon.imageset/menubar@2x.png",
    "apps/apple/Pebble/Assets.xcassets/MenuBarIcon.imageset/menubar@3x.png",
    "apps/android/app/src/main/res/drawable-nodpi/ic_launcher_background_img.png",
    "apps/android/app/src/main/res/drawable-nodpi/ic_launcher_foreground_img.png",
    "apps/android/app/src/main/res/drawable-nodpi/ic_launcher_monochrome_img.png",
    "build/darwin/AppIcon.icns",
    "cmd/bot-hub-desktop/assets/app_icon.ico",
    "cmd/bot-hub-desktop/assets/app_icon.png",
    "cmd/bot-hub-desktop/assets/tray_color.png",
    "cmd/bot-hub-desktop/assets/tray_mac_template.png",
    "cmd/bot-hub-desktop/rsrc_windows_amd64.syso",
    "cmd/bot-hub-desktop/rsrc_windows_arm64.syso",
    "cmd/pebble/rsrc_windows_amd64.syso",
    "cmd/pebble/rsrc_windows_arm64.syso",
    "web/public/apple-touch-icon.png",
    "web/public/favicon.ico",
    "web/public/favicon.png",
    "web/public/favicon.svg",
    "site/apple-touch-icon.png",
    "site/favicon-48.png",
    "site/favicon-192.png",
    "site/favicon.ico",
    "site/favicon.png",
    "site/favicon.svg",
)

NO_ALPHA_PNGS = (
    "apps/apple/Pebble/Assets.xcassets/AppIcon.appiconset/icon.png",
    "apps/apple/Pebble/Assets.xcassets/AppIcon.appiconset/icon-dark.png",
    "apps/apple/Pebble/Assets.xcassets/AppIcon.appiconset/icon-tinted.png",
    "web/public/apple-touch-icon.png",
    "site/apple-touch-icon.png",
)

PARITY_PAIRS = (
    ("web/public/favicon.svg", "site/favicon.svg"),
    ("web/public/favicon.png", "site/favicon.png"),
    ("web/public/favicon.ico", "site/favicon.ico"),
    ("web/public/apple-touch-icon.png", "site/apple-touch-icon.png"),
)

WEB_HARNESS_DIR = "web/src/assets/harnesses"
SITE_HARNESS_DIR = "site/assets/harnesses"
MANIFEST_REL = "scripts/icons.manifest.json"
SYSO_OUTPUTS = (
    "cmd/bot-hub-desktop/rsrc_windows_amd64.syso",
    "cmd/bot-hub-desktop/rsrc_windows_arm64.syso",
    "cmd/pebble/rsrc_windows_amd64.syso",
    "cmd/pebble/rsrc_windows_arm64.syso",
)


def sha256_file(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def parse_png_info(path: Path) -> dict[str, Any]:
    data = path.read_bytes()
    if len(data) < 33 or data[:8] != PNG_SIGNATURE or data[12:16] != b"IHDR":
        raise ValueError(f"Invalid PNG header: {path}")
    width, height, _bit_depth, color_type = struct.unpack(">IIBB", data[16:26])
    # PNG color types: 0=grayscale, 2=RGB, 3=indexed, 4=gray+alpha, 6=RGBA.
    # Also check for tRNS chunk for indexed/opaque transparency.
    has_trns = False
    pos = 8
    while pos + 12 <= len(data):
        length = struct.unpack(">I", data[pos : pos + 4])[0]
        ctype = data[pos + 4 : pos + 8]
        if ctype == b"tRNS":
            has_trns = True
            break
        if ctype == b"IDAT" or ctype == b"IEND":
            break
        pos += 12 + length
    has_alpha = color_type in (4, 6) or has_trns
    return {
        "width": width,
        "height": height,
        "has_alpha": has_alpha,
    }


def describe_file(root: Path, rel: str) -> dict[str, Any]:
    path = root / rel
    entry: dict[str, Any] = {
        "sha256": sha256_file(path),
        "bytes": path.stat().st_size,
    }
    if path.suffix.lower() == ".png":
        entry.update(parse_png_info(path))
    return entry


def list_harness_svgs(root: Path, rel_dir: str) -> list[str]:
    d = root / rel_dir
    if not d.is_dir():
        return []
    return sorted(p.name for p in d.iterdir() if p.is_file() and p.suffix.lower() == ".svg")


def sync_harnesses(root: Path) -> None:
    src_dir = root / WEB_HARNESS_DIR
    dst_dir = root / SITE_HARNESS_DIR
    dst_dir.mkdir(parents=True, exist_ok=True)

    src_names = set(list_harness_svgs(root, WEB_HARNESS_DIR))
    for name in sorted(src_names):
        shutil.copyfile(src_dir / name, dst_dir / name)
    for existing in list_harness_svgs(root, SITE_HARNESS_DIR):
        if existing not in src_names:
            (dst_dir / existing).unlink()


def build_manifest(root: Path) -> dict[str, Any]:
    generators = {rel: sha256_file(root / rel) for rel in GENERATOR_SCRIPTS}
    harness_sources = {
        f"{WEB_HARNESS_DIR}/{name}": sha256_file(root / WEB_HARNESS_DIR / name)
        for name in list_harness_svgs(root, WEB_HARNESS_DIR)
    }

    output_rels = list(STATIC_OUTPUTS)
    for name in list_harness_svgs(root, SITE_HARNESS_DIR):
        output_rels.append(f"{SITE_HARNESS_DIR}/{name}")

    outputs = {rel: describe_file(root, rel) for rel in sorted(set(output_rels))}
    return {
        "version": 1,
        "generators": generators,
        "harness_sources": harness_sources,
        "outputs": outputs,
    }


def run_generate(root: Path) -> None:
    subprocess.run(["swift", "scripts/generate-icons.swift"], cwd=root, check=True)
    subprocess.run([sys.executable, "scripts/generate-win-syso.py"], cwd=root, check=True)
    sync_harnesses(root)
    manifest = build_manifest(root)
    manifest_path = root / MANIFEST_REL
    manifest_path.write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    print(f"Synced {len(manifest['outputs'])} icon assets and updated {MANIFEST_REL}.")


def run_refresh_syso(root: Path) -> None:
    subprocess.run([sys.executable, "scripts/generate-win-syso.py", "--syso-only"], cwd=root, check=True)
    manifest_path = root / MANIFEST_REL
    if not manifest_path.is_file():
        raise SystemExit(f"Missing {MANIFEST_REL}; run `python3 scripts/sync_icons.py` first.")
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    generators = manifest.setdefault("generators", {})
    generators["scripts/generate-win-syso.py"] = sha256_file(root / "scripts/generate-win-syso.py")
    outputs = manifest.setdefault("outputs", {})
    for rel in SYSO_OUTPUTS:
        outputs[rel] = describe_file(root, rel)
    manifest_path.write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    print(f"Refreshed {len(SYSO_OUTPUTS)} Windows .syso files and updated {MANIFEST_REL}.")


def run_check(root: Path) -> int:
    errors: list[str] = []
    manifest_path = root / MANIFEST_REL
    if not manifest_path.is_file():
        print(f"ERROR: Missing {MANIFEST_REL}; run `python3 scripts/sync_icons.py`.", file=sys.stderr)
        return 1

    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except Exception as exc:
        print(f"ERROR: Failed to parse {MANIFEST_REL}: {exc}", file=sys.stderr)
        return 1

    # 1. Verify generator script hashes
    recorded_gens = manifest.get("generators", {})
    for rel in GENERATOR_SCRIPTS:
        p = root / rel
        if not p.is_file():
            errors.append(f"Missing generator script: {rel}")
            continue
        actual = sha256_file(p)
        expected = recorded_gens.get(rel)
        if actual != expected:
            errors.append(
                f"Generator drift in {rel}: manifest has {expected}, working tree has {actual} "
                f"(run `python3 scripts/sync_icons.py` on macOS)"
            )

    # 2. Verify harness SVG sources & site parity
    web_harnesses = list_harness_svgs(root, WEB_HARNESS_DIR)
    site_harnesses = list_harness_svgs(root, SITE_HARNESS_DIR)
    if web_harnesses != site_harnesses:
        errors.append(
            f"Harness SVG set mismatch between {WEB_HARNESS_DIR} ({web_harnesses}) "
            f"and {SITE_HARNESS_DIR} ({site_harnesses})"
        )
    recorded_harnesses = manifest.get("harness_sources", {})
    for name in web_harnesses:
        web_rel = f"{WEB_HARNESS_DIR}/{name}"
        site_rel = f"{SITE_HARNESS_DIR}/{name}"
        web_hash = sha256_file(root / web_rel)
        if recorded_harnesses.get(web_rel) != web_hash:
            errors.append(f"Harness source drift in {web_rel} (run `python3 scripts/sync_icons.py`)")
        site_path = root / site_rel
        if site_path.is_file() and sha256_file(site_path) != web_hash:
            errors.append(f"Harness SVG parity mismatch: {web_rel} != {site_rel}")

    # 3. Verify all manifest outputs exist & match sha256 + PNG metadata
    recorded_outputs = manifest.get("outputs", {})
    for req in STATIC_OUTPUTS:
        if req not in recorded_outputs:
            errors.append(f"Required output missing from {MANIFEST_REL}: {req}")

    for rel, expected in sorted(recorded_outputs.items()):
        p = root / rel
        if not p.is_file():
            errors.append(f"Missing icon output: {rel}")
            continue
        try:
            actual = describe_file(root, rel)
        except Exception as exc:
            errors.append(f"Failed to inspect {rel}: {exc}")
            continue
        if actual["sha256"] != expected.get("sha256"):
            errors.append(
                f"Output hash mismatch for {rel}: expected {expected.get('sha256')}, got {actual['sha256']}"
            )
        if p.suffix.lower() == ".png":
            for key in ("width", "height", "has_alpha"):
                if actual.get(key) != expected.get(key):
                    errors.append(
                        f"PNG metadata mismatch for {rel} ({key}): expected {expected.get(key)}, got {actual.get(key)}"
                    )

    # 4. Verify opaque (no alpha) requirement on Apple AppIcon & apple-touch-icon.png
    for rel in NO_ALPHA_PNGS:
        p = root / rel
        if not p.is_file():
            errors.append(f"Missing required opaque PNG: {rel}")
            continue
        try:
            info = parse_png_info(p)
        except Exception as exc:
            errors.append(f"Failed to parse PNG header for {rel}: {exc}")
            continue
        if info["has_alpha"]:
            errors.append(f"Opaque PNG required (App Store / Apple touch icon), but {rel} has an alpha channel")

    # 5. Verify web/public vs site parity
    for left, right in PARITY_PAIRS:
        lp, rp = root / left, root / right
        if not lp.is_file() or not rp.is_file():
            errors.append(f"Missing parity pair file: {left} / {right}")
            continue
        if sha256_file(lp) != sha256_file(rp):
            errors.append(f"Parity mismatch: {left} != {right}")

    if errors:
        print("Icon sync check FAILED:", file=sys.stderr)
        for err in errors:
            print(f"  - {err}", file=sys.stderr)
        return 1

    print(f"Icon sync check passed ({len(recorded_outputs)} assets, {len(web_harnesses)} harness SVGs verified).")
    return 0


def main() -> None:
    parser = argparse.ArgumentParser(description="Generate or verify Pebble icon assets.")
    parser.add_argument("--check", action="store_true", help="Verify icons and manifest without regenerating.")
    parser.add_argument("--refresh-syso", action="store_true", help="Refresh Windows .syso files and manifest hashes using pure stdlib.")
    parser.add_argument("--root", default=None, help="Repository root directory.")
    args = parser.parse_args()

    root = Path(args.root).resolve() if args.root else Path(__file__).resolve().parent.parent
    if args.check:
        raise SystemExit(run_check(root))
    if args.refresh_syso:
        run_refresh_syso(root)
        return
    run_generate(root)


if __name__ == "__main__":
    main()
