#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT_PATH = ROOT / "scripts" / "release" / "update-manifest.py"

SPEC = importlib.util.spec_from_file_location("update_manifest", SCRIPT_PATH)
assert SPEC is not None and SPEC.loader is not None
MOD = importlib.util.module_from_spec(SPEC)
sys.modules["update_manifest"] = MOD
SPEC.loader.exec_module(MOD)


class UpdateManifestTests(unittest.TestCase):
    def test_selects_highest_stable_and_prerelease(self) -> None:
        releases = [
            {
                "tag_name": "v0.9.0",
                "name": "Draft release",
                "draft": True,
                "prerelease": False,
                "html_url": "https://github.com/jarvisluk/pebble/releases/tag/v0.9.0",
            },
            {
                "tag_name": "not-a-semver",
                "draft": False,
                "prerelease": False,
            },
            {
                "tag_name": "v0.2.0-beta.2",
                "name": "Beta 2",
                "body": "beta 2 notes",
                "draft": False,
                "prerelease": True,
                "html_url": "https://github.com/jarvisluk/pebble/releases/tag/v0.2.0-beta.2",
                "published_at": "2026-11-20T00:00:00Z",
            },
            {
                "tag_name": "v0.2.0-beta.10",
                "name": "Beta 10",
                "body": "beta 10 notes",
                "draft": False,
                "prerelease": True,
                "html_url": "https://github.com/jarvisluk/pebble/releases/tag/v0.2.0-beta.10",
                "published_at": "2026-11-21T00:00:00Z",
            },
            {
                "tag_name": "v0.1.0",
                "name": "v0.1.0",
                "body": "initial",
                "draft": False,
                "prerelease": False,
                "html_url": "https://github.com/jarvisluk/pebble/releases/tag/v0.1.0",
                "published_at": "2026-11-19T00:00:00Z",
            },
        ]

        manifest = MOD.build_manifest(
            releases,
            repo="jarvisluk/pebble",
            generated_at="2026-11-30T00:00:00Z",
        )
        self.assertEqual(manifest["schemaVersion"], 1)
        self.assertEqual(manifest["repo"], "jarvisluk/pebble")
        self.assertEqual(manifest["generatedAt"], "2026-11-30T00:00:00Z")
        self.assertEqual(manifest["channels"]["stable"]["version"], "0.1.0")
        self.assertNotIn("prerelease", manifest["channels"]["stable"])
        self.assertEqual(manifest["channels"]["prerelease"]["version"], "0.2.0-beta.10")
        self.assertTrue(manifest["channels"]["prerelease"]["prerelease"])

    def test_stable_newer_than_prerelease_wins_both_channels(self) -> None:
        releases = [
            {
                "tag_name": "v0.3.0-rc.2",
                "draft": False,
                "prerelease": True,
            },
            {
                "tag_name": "v0.3.0",
                "draft": False,
                "prerelease": False,
            },
        ]
        manifest = MOD.build_manifest(releases, repo="jarvisluk/pebble", generated_at="2026-11-30T00:00:00Z")
        self.assertEqual(manifest["channels"]["stable"]["version"], "0.3.0")
        self.assertEqual(manifest["channels"]["prerelease"]["version"], "0.3.0")

    def test_only_prereleases_or_empty(self) -> None:
        only_pre = MOD.build_manifest(
            [{"tag_name": "v0.2.0-rc.1", "draft": False, "prerelease": True}],
            repo="jarvisluk/pebble",
            generated_at="2026-11-30T00:00:00Z",
        )
        self.assertIsNone(only_pre["channels"]["stable"])
        self.assertEqual(only_pre["channels"]["prerelease"]["version"], "0.2.0-rc.1")

        empty = MOD.build_manifest([], repo="jarvisluk/pebble", generated_at="2026-11-30T00:00:00Z")
        self.assertIsNone(empty["channels"]["stable"])
        self.assertIsNone(empty["channels"]["prerelease"])

    def test_cli_outputs_json_and_clamps_long_notes(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            in_path = Path(tmp) / "releases.json"
            out_path = Path(tmp) / "update.json"
            in_path.write_text(
                json.dumps(
                    [
                        {
                            "tag_name": "v1.0.0",
                            "name": "Pebble 1.0.0",
                            "body": "x" * 9000,
                            "draft": False,
                            "prerelease": False,
                        }
                    ]
                ),
                encoding="utf-8",
            )
            proc = subprocess.run(
                [
                    sys.executable,
                    str(SCRIPT_PATH),
                    "--repo",
                    "jarvisluk/pebble",
                    "--releases-json",
                    str(in_path),
                    "--generated-at",
                    "2026-11-30T00:00:00Z",
                    "--output",
                    str(out_path),
                ],
                check=True,
                capture_output=True,
                text=True,
            )
            self.assertEqual(proc.returncode, 0)
            doc = json.loads(out_path.read_text(encoding="utf-8"))
            stable = doc["channels"]["stable"]
            self.assertEqual(stable["version"], "1.0.0")
            self.assertEqual(len(stable["notes"]), MOD.MAX_NOTES_CHARS)
            self.assertTrue(stable["notes"].endswith("…"))


if __name__ == "__main__":
    unittest.main()
