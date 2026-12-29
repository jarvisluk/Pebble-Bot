#!/usr/bin/env python3
"""Unit tests for scripts/sync-site-version.py."""

from __future__ import annotations

import base64
import importlib.util
import json
import tempfile
import unittest
from pathlib import Path
from unittest import mock

SCRIPT_PATH = Path(__file__).resolve().parent / "sync-site-version.py"
SPEC = importlib.util.spec_from_file_location("sync_site_version", SCRIPT_PATH)
assert SPEC and SPEC.loader
MOD = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MOD)


def _create_fixture_site(root: Path, version: str = "0.3.160", build: int = 553) -> Path:
    site = root / "site"
    (site / "zh").mkdir(parents=True)
    (site / "modules").mkdir(parents=True)
    (site / "demo").mkdir(parents=True)

    (site / "index.html").write_text(
        f'{{\n  "softwareVersion": "{version}",\n  "name": "Pebble"\n}}\n',
        encoding="utf-8",
    )
    (site / "zh" / "index.html").write_text(
        f'{{\n  "softwareVersion": "{version}",\n  "name": "Pebble"\n}}\n',
        encoding="utf-8",
    )
    (site / "llms.txt").write_text(
        f"# Pebble\n\n> Private-mesh persistent bots & multi-agent orchestrator (v{version}) unifying 14+ harnesses.\n",
        encoding="utf-8",
    )
    (site / "llms-full.txt").write_text(
        f"## Metadata\n- **Version**: {version} (build {build})\n",
        encoding="utf-8",
    )
    (site / "modules" / "releases.js").write_text(
        f"export function createReleaseManager() {{\n  const FALLBACK_VERSION = '{version}';\n}}\n",
        encoding="utf-8",
    )
    (site / "demo" / "panels.js").write_text(
        (
            f"const a = 'Pebble v{version} · 所有偏好仅存于本地设备。';\n"
            f"const b = 'Pebble v{version} · Preferences stay local on device.';\n"
            f"const c = '<div>Pebble v{version}</div>';\n"
        ),
        encoding="utf-8",
    )
    return site


class SyncSiteVersionTests(unittest.TestCase):
    def test_sync_with_version_and_build_is_idempotent(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site = _create_fixture_site(Path(tmp), version="0.3.160", build=553)

            changed = MOD.sync_site_files(site, "0.3.161", build=554)
            self.assertEqual(
                changed,
                [
                    "index.html",
                    "zh/index.html",
                    "llms.txt",
                    "llms-full.txt",
                    "modules/releases.js",
                    "demo/panels.js",
                ],
            )
            self.assertIn('"softwareVersion": "0.3.161"', (site / "index.html").read_text())
            self.assertIn('"softwareVersion": "0.3.161"', (site / "zh/index.html").read_text())
            self.assertIn("(v0.3.161)", (site / "llms.txt").read_text())
            self.assertIn("- **Version**: 0.3.161 (build 554)", (site / "llms-full.txt").read_text())
            self.assertIn("const FALLBACK_VERSION = '0.3.161';", (site / "modules/releases.js").read_text())
            self.assertEqual((site / "demo/panels.js").read_text().count("Pebble v0.3.161"), 3)

            # Second pass is a no-op and --check passes
            self.assertEqual(MOD.sync_site_files(site, "0.3.161", build=554, check_only=True), [])

    def test_sync_without_build_removes_stale_build_and_restores_when_provided(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site = _create_fixture_site(Path(tmp), version="0.3.160", build=553)

            MOD.sync_site_files(site, "0.3.165", build=None)
            self.assertEqual(
                (site / "llms-full.txt").read_text(),
                "## Metadata\n- **Version**: 0.3.165\n",
            )

            MOD.sync_site_files(site, "0.3.166", build=560)
            self.assertEqual(
                (site / "llms-full.txt").read_text(),
                "## Metadata\n- **Version**: 0.3.166 (build 560)\n",
            )

    def test_check_detects_single_file_drift(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site = _create_fixture_site(Path(tmp), version="0.3.161", build=554)
            (site / "llms.txt").write_text(
                "# Pebble\n\n> Private-mesh persistent bots & multi-agent orchestrator (v0.3.156) unifying.\n",
                encoding="utf-8",
            )
            rc = MOD.main(["--version", "0.3.161", "--build", "554", "--site-dir", str(site), "--check"])
            self.assertEqual(rc, 1)

    def test_missing_pattern_raises(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site = _create_fixture_site(Path(tmp))
            (site / "index.html").write_text("<html>no json-ld</html>", encoding="utf-8")
            with self.assertRaises(RuntimeError):
                MOD.sync_site_files(site, "0.3.161", build=554)

    def test_from_github_release_fetches_latest_and_build(self) -> None:
        version_json_b64 = base64.b64encode(
            json.dumps({"version": "0.3.161", "build": 554}).encode("utf-8")
        ).decode("ascii")

        def fake_api(url: str, token: str = "", retries: int = 3):
            if url.endswith("/releases/latest"):
                return {"tag_name": "v0.3.161", "draft": False, "prerelease": False}
            if "/contents/version.json?ref=v0.3.161" in url:
                return {"content": version_json_b64}
            raise AssertionError(f"Unexpected URL: {url}")

        with tempfile.TemporaryDirectory() as tmp:
            site = _create_fixture_site(Path(tmp), version="0.3.160", build=553)
            with (
                mock.patch.object(MOD, "_github_api_json", side_effect=fake_api),
                mock.patch.object(MOD, "_resolve_build_from_local_git", return_value=None),
                mock.patch.object(MOD, "_detect_github_token", return_value=""),
            ):
                rc = MOD.main(["--from-github-release", "--repo", "jarvisluk/Pebble-Bot", "--site-dir", str(site)])
            self.assertEqual(rc, 0)
            self.assertIn("- **Version**: 0.3.161 (build 554)", (site / "llms-full.txt").read_text())

    def test_from_github_release_404_skips_unless_strict(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            site = _create_fixture_site(Path(tmp), version="0.3.160", build=553)
            with (
                mock.patch.object(MOD, "_github_api_json", return_value=None),
                mock.patch.object(MOD, "_detect_github_token", return_value=""),
            ):
                self.assertEqual(
                    MOD.main(["--from-github-release", "--site-dir", str(site)]),
                    0,
                )
                self.assertEqual(
                    MOD.main(["--from-github-release", "--site-dir", str(site), "--strict-release"]),
                    1,
                )


if __name__ == "__main__":
    unittest.main()
