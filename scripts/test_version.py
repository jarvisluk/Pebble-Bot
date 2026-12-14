#!/usr/bin/env python3

from __future__ import annotations

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import version as vm  # noqa: E402


PLIST_SAMPLE = """<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>Pebble</string>
  <key>CFBundleShortVersionString</key><string>0.0.1</string>
  <key>CFBundleVersion</key><string>0</string>
</dict>
</plist>
"""


class VersionManagerTests(unittest.TestCase):
    def _make_repo_fixture(self, tmp: Path, ver: str = "0.1.0", build: int = 1) -> None:
        (tmp / "version.json").write_text(
            json.dumps({"version": ver, "build": build}, indent=2) + "\n",
            encoding="utf-8",
        )
        (tmp / "internal/protocol").mkdir(parents=True)
        (tmp / "internal/protocol/protocol.go").write_text(
            'package protocol\n\nvar AppVersion = "0.0.0"\n',
            encoding="utf-8",
        )
        (tmp / "web").mkdir(parents=True)
        (tmp / "web/package.json").write_text(
            json.dumps({"name": "bot-hub-web", "version": "0.0.0"}, indent=2) + "\n",
            encoding="utf-8",
        )
        (tmp / "web/package-lock.json").write_text(
            json.dumps(
                {
                    "name": "bot-hub-web",
                    "version": "0.0.0",
                    "packages": {"": {"name": "bot-hub-web", "version": "0.0.0"}},
                },
                indent=2,
            )
            + "\n",
            encoding="utf-8",
        )
        (tmp / "apps/apple/Config").mkdir(parents=True)
        (tmp / "apps/apple/Pebble.xcodeproj").mkdir(parents=True)
        (tmp / "apps/apple/Pebble.xcodeproj/project.pbxproj").write_text(
            "// clean project without hardcoded versions\n",
            encoding="utf-8",
        )
        (tmp / "apps/android").mkdir(parents=True)
        (tmp / "build/darwin").mkdir(parents=True)
        (tmp / "build/darwin/Info.plist").write_text(PLIST_SAMPLE, encoding="utf-8")

    def test_bump_transitions(self) -> None:
        s0 = vm.VersionState("0.1.0", 1, 0, 1, 0, None)
        self.assertEqual(vm.compute_bump(s0, "patch"), ("0.1.1", 2))
        self.assertEqual(vm.compute_bump(s0, "minor"), ("0.2.0", 2))
        self.assertEqual(vm.compute_bump(s0, "major"), ("1.0.0", 2))
        self.assertEqual(vm.compute_bump(s0, "build"), ("0.1.0", 2))
        self.assertEqual(vm.compute_bump(s0, "current"), ("0.1.0", 1))
        self.assertEqual(vm.compute_bump(s0, "alpha"), ("0.2.0-alpha.1", 2))
        self.assertEqual(vm.compute_bump(s0, "rc", base_bump="patch"), ("0.1.1-rc.1", 2))
        self.assertEqual(vm.compute_bump(s0, "v0.3.0-beta.2", explicit_build=10), ("0.3.0-beta.2", 10))

        s_alpha = vm.VersionState("0.2.0-alpha.1", 2, 0, 2, 0, "alpha.1")
        self.assertEqual(vm.compute_bump(s_alpha, "alpha"), ("0.2.0-alpha.2", 3))
        self.assertEqual(vm.compute_bump(s_alpha, "beta"), ("0.2.0-beta.1", 3))
        self.assertEqual(vm.compute_bump(s_alpha, "rc"), ("0.2.0-rc.1", 3))

        s_rc = vm.VersionState("0.2.0-rc.2", 4, 0, 2, 0, "rc.2")
        self.assertEqual(vm.compute_bump(s_rc, "patch"), ("0.2.0", 5))
        self.assertEqual(vm.compute_bump(s_rc, "minor"), ("0.2.0", 5))
        with self.assertRaises(ValueError):
            vm.compute_bump(s_rc, "beta")

        s_major_rc = vm.VersionState("1.0.0-rc.1", 8, 1, 0, 0, "rc.1")
        self.assertEqual(vm.compute_bump(s_major_rc, "major"), ("1.0.0", 9))

        with self.assertRaises(ValueError):
            vm.compute_bump(s0, "not-a-version")

    def test_sync_and_check_drift_detection(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            self._make_repo_fixture(root, ver="0.2.0-rc.1", build=7)
            state = vm.load_version(root)
            self.assertEqual(state.base, "0.2.0")
            self.assertTrue(state.is_prerelease)

            changed = vm.sync_all(root, state)
            self.assertGreaterEqual(len(changed), 5)
            self.assertEqual(vm.check_all(root, state, expect_tag="refs/tags/v0.2.0-rc.1"), [])

            xcconfig = (root / "apps/apple/Config/Version.xcconfig").read_text(encoding="utf-8")
            self.assertIn("MARKETING_VERSION = 0.2.0", xcconfig)
            self.assertIn("CURRENT_PROJECT_VERSION = 7", xcconfig)

            aprops = (root / "apps/android/version.properties").read_text(encoding="utf-8")
            self.assertIn("VERSION_NAME=0.2.0-rc.1", aprops)
            self.assertIn("VERSION_CODE=7", aprops)

            (root / "apps/apple/Pebble.xcodeproj/project.pbxproj").write_text(
                "\t\tMARKETING_VERSION = 1.0;\n",
                encoding="utf-8",
            )
            (root / "internal/protocol/protocol.go").write_text(
                'package protocol\n\nvar AppVersion = "0.0.1"\n',
                encoding="utf-8",
            )
            errs = vm.check_all(root, state)
            self.assertEqual(len(errs), 2)

    def test_changelog_grouping_and_idempotent_write(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            subprocess.run(["git", "init"], cwd=root, check=True, capture_output=True)
            subprocess.run(["git", "config", "user.name", "Tester"], cwd=root, check=True)
            subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=root, check=True)

            def commit(msg: str, filename: str) -> None:
                (root / filename).write_text(msg, encoding="utf-8")
                subprocess.run(["git", "add", filename], cwd=root, check=True, capture_output=True)
                subprocess.run(["git", "commit", "-m", msg], cwd=root, check=True, capture_output=True)

            commit("feat(cli): add version subcommand", "a.txt")
            commit("fix(android): send X-Pebble-Version header", "b.txt")
            commit("feat(api)!: drop legacy v0 endpoint", "c.txt")
            commit("chore(release): bump version to v0.1.0", "b1.txt")
            commit("chore(version): bump to v0.1.0 (build 2)", "b2.txt")
            commit("chore(release): v0.1.0", "d.txt")

            notes = vm.render_release_notes(root, version="0.1.0", date_str="2026-11-26")
            self.assertIn("## [v0.1.0] - 2026-11-26", notes)
            self.assertIn("### Breaking Changes", notes)
            self.assertIn("### Features", notes)
            self.assertIn("### Bug Fixes", notes)
            self.assertNotIn("chore(release)", notes)
            self.assertNotIn("bump version", notes)
            self.assertNotIn("bump to v0.1.0", notes)

            cl = root / "CHANGELOG.md"
            vm.update_changelog_file(cl, notes, "0.1.0")
            vm.update_changelog_file(cl, notes, "0.1.0")
            text = cl.read_text(encoding="utf-8")
            self.assertEqual(text.count("## [v0.1.0]"), 1)

    def test_plan_release_rules_and_detect_release_commit(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            self._make_repo_fixture(root, ver="0.1.0", build=1)
            subprocess.run(["git", "init"], cwd=root, check=True, capture_output=True)
            subprocess.run(["git", "config", "user.name", "Tester"], cwd=root, check=True)
            subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=root, check=True)

            def commit(msg: str, filename: str, content: str | None = None) -> None:
                (root / filename).write_text(content or msg, encoding="utf-8")
                subprocess.run(["git", "add", "."], cwd=root, check=True, capture_output=True)
                subprocess.run(["git", "commit", "-m", msg], cwd=root, check=True, capture_output=True)

            # Docs/chore only -> no release
            commit("docs(rules): clarify workflow", "d1.txt")
            commit("chore: clean formatting", "d2.txt")
            plan = vm.plan_release(root)
            self.assertFalse(plan["shouldRelease"])
            self.assertEqual(plan["bump"], "none")

            # [skip release] fix -> still no release
            commit("fix(ui): tweak spacing [skip release]", "d3.txt")
            plan = vm.plan_release(root)
            self.assertFalse(plan["shouldRelease"])
            self.assertEqual(plan["counts"]["skipped"], 1)

            # Regular fix -> patch
            commit("fix(chat): align bubble width", "f1.txt")
            plan = vm.plan_release(root)
            self.assertTrue(plan["shouldRelease"])
            self.assertEqual(plan["bump"], "patch")
            self.assertEqual(plan["nextVersion"], "0.1.1")
            self.assertEqual(plan["nextBuild"], 2)

            # Breaking change on 0.x -> stays minor (never auto-jumps to 1.0.0)
            commit("feat(api)!: change wire format", "b1.txt")
            plan = vm.plan_release(root)
            self.assertTrue(plan["shouldRelease"])
            self.assertEqual(plan["bump"], "minor")
            self.assertEqual(plan["nextVersion"], "0.2.0")
            self.assertEqual(plan["nextBuild"], 2)

            # Release commit detection before & after tagging
            vm.save_version(root, "0.2.0", 2)
            vm.sync_all(root, vm.load_version(root))
            commit("chore(release): v0.2.0 (#42)", "CHANGELOG.md", "## [v0.2.0]\n")
            det = vm.detect_release_commit(root)
            self.assertTrue(det["isReleaseCommit"])
            self.assertEqual(det["tag"], "v0.2.0")
            self.assertTrue(det["needsTag"])

            subprocess.run(["git", "tag", "-a", "v0.2.0", "-m", "Release v0.2.0"], cwd=root, check=True)
            det_after = vm.detect_release_commit(root)
            self.assertTrue(det_after["isReleaseCommit"])
            self.assertFalse(det_after["needsTag"])

            # After tag, no new commits -> no release
            plan_after = vm.plan_release(root)
            self.assertFalse(plan_after["shouldRelease"])

            # Local monotonic dev bump past last tag -> plan_release reuses current version without double-bumping
            vm.save_version(root, "0.2.1", 3)
            vm.sync_all(root, vm.load_version(root))
            commit("fix(net): local dev fix", "f2.txt")
            plan_prebumped = vm.plan_release(root)
            self.assertTrue(plan_prebumped["shouldRelease"])
            self.assertEqual(plan_prebumped["bump"], "current")
            self.assertEqual(plan_prebumped["reason"], "already_bumped")
            self.assertEqual(plan_prebumped["nextVersion"], "0.2.1")
            self.assertEqual(plan_prebumped["nextBuild"], 3)
            self.assertEqual(plan_prebumped["nextTag"], "v0.2.1")

            # Breaking change on 1.x -> major
            vm.save_version(root, "1.0.0", 10)
            commit("chore(release): v1.0.0", "CHANGELOG.md", "## [v1.0.0]\n")
            subprocess.run(["git", "tag", "-a", "v1.0.0", "-m", "Release v1.0.0"], cwd=root, check=True)
            commit("feat(core)!: drop v1 protocol", "b2.txt")
            plan_v2 = vm.plan_release(root)
            self.assertTrue(plan_v2["shouldRelease"])
            self.assertEqual(plan_v2["bump"], "major")
            self.assertEqual(plan_v2["nextVersion"], "2.0.0")
            self.assertEqual(plan_v2["nextBuild"], 11)

    def test_auto_release_threshold_logic(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            self._make_repo_fixture(root, ver="0.2.0", build=1)
            subprocess.run(["git", "init"], cwd=root, check=True, capture_output=True)
            subprocess.run(["git", "config", "user.name", "Tester"], cwd=root, check=True)
            subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=root, check=True)

            def commit(msg: str, filename: str) -> None:
                (root / filename).write_text(msg, encoding="utf-8")
                subprocess.run(["git", "add", "."], cwd=root, check=True, capture_output=True)
                subprocess.run(["git", "commit", "-m", msg], cwd=root, check=True, capture_output=True)

            commit("chore(release): v0.2.0", "init.txt")
            subprocess.run(["git", "tag", "-a", "v0.2.0", "-m", "Release v0.2.0"], cwd=root, check=True)

            commit("fix(a): first fix", "f1.txt")
            commit("perf(b): second change", "f2.txt")
            commit("docs(c): readme tweak", "d1.txt")
            commit("fix(d): ignored [skip release]", "s1.txt")
            vm.save_version(root, "0.2.1", 2)
            vm.sync_all(root, vm.load_version(root))
            commit("chore(release): bump version to v0.2.1", "bump1.txt")

            det = vm.detect_release_commit(root)
            self.assertFalse(det["isReleaseCommit"])

            below = vm.plan_release(root, auto_release_threshold=3)
            self.assertTrue(below["shouldRelease"])
            self.assertEqual(below["bump"], "current")
            self.assertEqual(below["releasableCount"], 2)
            self.assertEqual(below["autoReleaseThreshold"], 3)
            self.assertFalse(below["shouldAutoRelease"])

            disabled = vm.plan_release(root, auto_release_threshold=0)
            self.assertFalse(disabled["shouldAutoRelease"])

            commit("feat(e): third releasable change", "f3.txt")
            reached = vm.plan_release(root, auto_release_threshold=3)
            self.assertTrue(reached["shouldRelease"])
            self.assertEqual(reached["releasableCount"], 3)
            self.assertTrue(reached["shouldAutoRelease"])
            self.assertEqual(reached["nextTag"], "v0.2.1")

            exceeded = vm.plan_release(root, auto_release_threshold=2)
            self.assertTrue(exceeded["shouldAutoRelease"])

    def test_compat_sync_check_and_validation(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            self._make_repo_fixture(root, ver="0.3.0", build=5)
            (root / "version.json").write_text(
                json.dumps(
                    {
                        "version": "0.3.0",
                        "build": 5,
                        "compat": {
                            "minPeerVersion": "0.2.0",
                            "minNodeVersion": "0.2.1",
                            "minClientVersion": "0.1.0",
                        },
                    },
                    indent=2,
                )
                + "\n",
                encoding="utf-8",
            )
            (root / "internal/protocol/protocol.go").write_text(
                'package protocol\n\nvar AppVersion = "0.0.0"\n\nvar (\n'
                '\tMinPeerVersion   = "0.0.0"\n'
                '\tMinNodeVersion   = "0.0.0"\n'
                '\tMinClientVersion = "0.0.0"\n'
                ')\n',
                encoding="utf-8",
            )
            state = vm.load_version(root)
            assert state.compat is not None
            self.assertEqual(state.compat.min_peer_version, "0.2.0")
            self.assertEqual(state.compat.min_node_version, "0.2.1")
            self.assertEqual(state.compat.min_client_version, "0.1.0")

            vm.sync_all(root, state)
            self.assertEqual(vm.check_all(root, state), [])

            proto_txt = (root / "internal/protocol/protocol.go").read_text(encoding="utf-8")
            self.assertIn('MinPeerVersion   = "0.2.0"', proto_txt)
            self.assertIn('MinNodeVersion   = "0.2.1"', proto_txt)
            self.assertIn('MinClientVersion = "0.1.0"', proto_txt)

            # Drift on MinPeerVersion should be caught
            (root / "internal/protocol/protocol.go").write_text(
                proto_txt.replace('"0.2.0"', '"0.1.0"'),
                encoding="utf-8",
            )
            errs = vm.check_all(root, state)
            self.assertEqual(len(errs), 1)
            self.assertIn("MinPeerVersion", errs[0])

            # Invalid compat > version must fail load
            (root / "version.json").write_text(
                json.dumps(
                    {
                        "version": "0.3.0",
                        "build": 5,
                        "compat": {
                            "minPeerVersion": "0.4.0",
                            "minNodeVersion": "0.2.0",
                            "minClientVersion": "0.1.0",
                        },
                    }
                )
                + "\n",
                encoding="utf-8",
            )
            with self.assertRaises(ValueError):
                vm.load_version(root)


if __name__ == "__main__":
    unittest.main()
