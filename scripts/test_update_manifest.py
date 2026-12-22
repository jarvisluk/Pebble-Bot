from __future__ import annotations

import base64
import importlib.util
import json
import os
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET
from pathlib import Path
from unittest import mock

SCRIPT_PATH = Path(__file__).resolve().parent / "release" / "update-manifest.py"
SPEC = importlib.util.spec_from_file_location("update_manifest", SCRIPT_PATH)
assert SPEC and SPEC.loader
MOD = importlib.util.module_from_spec(SPEC)
sys.modules["update_manifest"] = MOD
SPEC.loader.exec_module(MOD)


class UpdateManifestTests(unittest.TestCase):
    def _sample_releases(self) -> list[dict]:
        return [
            {
                "tag_name": "v1.2.0",
                "name": "Release 1.2.0",
                "html_url": "https://github.com/jarvisluk/Pebble-Bot/releases/tag/v1.2.0",
                "published_at": "2026-12-20T10:00:00Z",
                "body": "Stable release",
                "build": 120,
                "rolloutPercent": 50,
                "fallbackUrls": ["https://mirror.example.com/v1.2.0"],
                "compat": {
                    "minClientVersion": "1.0.0",
                    "minHostVersion": "1.1.0",
                    "minPeerVersion": "1.0.0",
                    "protocolVersion": 2,
                },
                "releaseNotes": {"en": "Hello", "zh-CN": "你好"},
                "assets": [
                    {
                        "name": "Pebble-darwin-arm64.zip",
                        "browser_download_url": "https://github.com/jarvisluk/Pebble-Bot/releases/download/v1.2.0/Pebble-darwin-arm64.zip",
                        "size": 123456,
                        "edSignature": "test-sparkle-sig==",
                    },
                    {
                        "name": "pebble-linux-amd64.tar.gz",
                        "browser_download_url": "https://github.com/jarvisluk/Pebble-Bot/releases/download/v1.2.0/pebble-linux-amd64.tar.gz",
                        "size": 99999,
                    },
                ],
            },
            {
                "tag_name": "v1.3.0-beta.1",
                "name": "Release 1.3.0-beta.1",
                "prerelease": True,
                "yanked": True,
                "published_at": "2026-12-21T10:00:00Z",
                "body": "Beta release",
            },
        ]

    def test_selects_highest_stable_and_prerelease(self) -> None:
        manifest = MOD.build_manifest(
            self._sample_releases(),
            repo="jarvisluk/Pebble-Bot",
            generated_at="2026-12-22T00:00:00Z",
        )
        self.assertEqual(manifest["schemaVersion"], 1)
        self.assertEqual(manifest["repo"], "jarvisluk/Pebble-Bot")
        stable = manifest["channels"]["stable"]
        pre = manifest["channels"]["prerelease"]
        self.assertEqual(stable["version"], "1.2.0")
        self.assertEqual(stable["build"], 120)
        self.assertEqual(stable["rolloutPercent"], 50)
        self.assertEqual(stable["fallbackUrls"], ["https://mirror.example.com/v1.2.0"])
        self.assertEqual(stable["compat"]["protocolVersion"], 2)
        self.assertEqual(stable["releaseNotes"]["zh-CN"], "你好")
        self.assertEqual(pre["version"], "1.3.0-beta.1")
        self.assertTrue(pre["yanked"])

    def test_cli_optional_signing_and_appcast(self) -> None:
        seed = bytes(range(32))
        key_b64 = base64.b64encode(seed).decode("ascii")
        with tempfile.TemporaryDirectory() as td:
            rel_path = Path(td) / "releases.json"
            out_path = Path(td) / "update.json"
            appcast_path = Path(td) / "appcast.xml"
            rel_path.write_text(json.dumps(self._sample_releases()), encoding="utf-8")

            with mock.patch.dict(os.environ, {}, clear=False):
                os.environ.pop("PEBBLE_UPDATE_SIGNING_KEY_B64", None)
                rc = MOD.main([
                    "--releases-json", str(rel_path),
                    "--output", str(out_path),
                    "--appcast-output", str(appcast_path),
                    "--generated-at", "2026-12-22T00:00:00Z",
                ])
            self.assertEqual(rc, 0)
            self.assertTrue(out_path.exists())
            self.assertFalse(Path(str(out_path) + ".sig").exists())
            self.assertTrue(appcast_path.exists())
            root = ET.fromstring(appcast_path.read_text(encoding="utf-8"))
            items = root.findall("./channel/item")
            self.assertEqual(len(items), 1)
            enc = items[0].find("enclosure")
            self.assertIsNotNone(enc)
            assert enc is not None
            self.assertEqual(enc.attrib["length"], "123456")
            self.assertEqual(enc.attrib[f"{{{MOD.SPARKLE_NS}}}edSignature"], "test-sparkle-sig==")

            with mock.patch.dict(os.environ, {"PEBBLE_UPDATE_SIGNING_KEY_B64": key_b64}, clear=False):
                rc2 = MOD.main([
                    "--releases-json", str(rel_path),
                    "--output", str(out_path),
                    "--generated-at", "2026-12-22T00:00:00Z",
                ])
            self.assertEqual(rc2, 0)
            sig_path = Path(str(out_path) + ".sig")
            self.assertTrue(sig_path.exists())
            self.assertEqual(len(base64.b64decode(sig_path.read_text(encoding="utf-8").strip())), 64)


if __name__ == "__main__":
    unittest.main()
