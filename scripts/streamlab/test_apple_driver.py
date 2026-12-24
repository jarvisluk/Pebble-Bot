#!/usr/bin/env python3
"""Unit tests for macOS --macos-app preflight handling and window activation helper."""
from __future__ import annotations

from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

STREAMLAB_DIR = Path(__file__).resolve().parent
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import apple_driver  # noqa: E402
import orchestrator  # noqa: E402
import run as streamlab_run  # noqa: E402


class MacOSPreflightTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="pebble-test-macos-pf-"))
        self.out_dir = self.tmp / "out"
        self.empty_repo = self.tmp / "empty-repo"
        self.empty_repo.mkdir(parents=True, exist_ok=True)
        self.fake_app = self.tmp / "custom" / "Pebble.app"
        ad_path = self.fake_app / "Contents" / "Resources" / "bin" / "agent-desktop"
        ad_path.parent.mkdir(parents=True, exist_ok=True)
        ad_path.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
        ad_path.chmod(0o755)

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp, ignore_errors=True)

    def test_preflight_macos_app_exists_returns_ready_and_active_target(self) -> None:
        pf = orchestrator.preflight_check(
            ["macos"],
            repo_root=self.empty_repo,
            macos_app=self.fake_app,
        )
        macos = pf["macos"]
        self.assertEqual(macos["status"], "READY")
        self.assertEqual(macos["details"]["appPath"], str(self.fake_app.resolve()))
        self.assertTrue(macos["details"]["appExists"])

        res = orchestrator.run_streamlab(
            targets=["macos"],
            cases=["ST-01"],
            out_dir=self.out_dir,
            mode="perf",
            macos_app=self.fake_app,
            dry_run=True,
            run_id="macos-app-ready",
        )
        self.assertEqual(res["preflight"]["macos"]["status"], "READY")
        self.assertIn("macos", res["activeTargets"])

    def test_preflight_macos_app_missing_returns_unavailable(self) -> None:
        missing_app = self.tmp / "does-not-exist" / "Pebble.app"
        with mock.patch("orchestrator.shutil.which", return_value="/usr/local/bin/agent-desktop"):
            pf = orchestrator.preflight_check(
                ["macos"],
                repo_root=self.empty_repo,
                macos_app=missing_app,
            )
        macos = pf["macos"]
        self.assertEqual(macos["status"], "UNAVAILABLE")
        self.assertEqual(macos["reason"], "MISSING_MACOS_APP")
        self.assertEqual(macos["details"]["appPath"], str(missing_app.resolve()))
        self.assertFalse(macos["details"]["appExists"])

    def test_preflight_macos_default_fallback_keeps_missing_bin_pebble_app(self) -> None:
        with mock.patch("orchestrator.shutil.which", return_value="/usr/local/bin/agent-desktop"):
            pf = orchestrator.preflight_check(
                ["macos"],
                repo_root=self.empty_repo,
            )
        macos = pf["macos"]
        self.assertEqual(macos["status"], "UNAVAILABLE")
        self.assertEqual(macos["reason"], "MISSING_BIN_PEBBLE_APP")
        self.assertEqual(macos["details"]["appPath"], str(self.empty_repo / "bin" / "Pebble.app"))

    def test_cli_forwards_macos_app_to_run_streamlab(self) -> None:
        with mock.patch.object(streamlab_run, "run_streamlab", return_value={"ok": True, "preflight": {}}) as mocked:
            rc = streamlab_run.main([
                "--targets", "macos",
                "--cases", "ST-01",
                "--mode", "perf",
                "--dry-run",
                "--out-dir", str(self.out_dir),
                "--macos-app", str(self.fake_app),
                "--json",
            ])
        self.assertEqual(rc, 0)
        mocked.assert_called_once()
        self.assertEqual(mocked.call_args.kwargs.get("macos_app"), str(self.fake_app))


class MacOSWindowActivationTests(unittest.TestCase):
    def test_activate_macos_window_success(self) -> None:
        seen: list[list[str]] = []

        def _fake_runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
            seen.append(cmd)
            return subprocess.CompletedProcess(cmd, 0, "", "")

        ok = apple_driver.activate_macos_window(4242, cmd_runner=_fake_runner)
        self.assertTrue(ok)
        self.assertEqual(len(seen), 1)
        self.assertEqual(seen[0][0], "osascript")
        self.assertIn("unix id is 4242", seen[0][2])

    def test_activate_macos_window_nonzero_degrades_gracefully(self) -> None:
        def _fail_runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
            return subprocess.CompletedProcess(cmd, 1, "", "System Events error")

        self.assertFalse(apple_driver.activate_macos_window(4242, cmd_runner=_fail_runner))

    def test_activate_macos_window_exception_degrades_gracefully(self) -> None:
        def _boom_runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
            raise RuntimeError("permission denied")

        self.assertFalse(apple_driver.activate_macos_window(4242, cmd_runner=_boom_runner))

    def test_activate_macos_window_invalid_pid(self) -> None:
        called = False

        def _runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
            nonlocal called
            called = True
            return subprocess.CompletedProcess(cmd, 0, "", "")

        self.assertFalse(apple_driver.activate_macos_window(None, cmd_runner=_runner))
        self.assertFalse(apple_driver.activate_macos_window(0, cmd_runner=_runner))
        self.assertFalse(apple_driver.activate_macos_window(-5, cmd_runner=_runner))
        self.assertFalse(called)


class IOSColdLaunchWarmupTests(unittest.TestCase):
    def test_ios_sim_pass_waits_for_cold_launch_warmup_before_first_message(self) -> None:
        sleeps: list[float] = []
        events: list[str] = []

        class _FakeProc:
            def poll(self):
                return None

            def terminate(self):
                pass

            def wait(self, timeout=None):
                return 0

        def _fake_runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
            if "launch" in cmd:
                events.append("launch")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        def _fake_sleep(sec: float) -> None:
            sleeps.append(sec)
            events.append(f"sleep:{sec}")

        def _fake_http(url: str, token: str, method: str = "GET", body=None):
            if method == "POST":
                events.append("post_message")
                return {"ok": True}
            return {"liveTurn": {"active": False, "interimText": ""}}

        with tempfile.TemporaryDirectory() as tmp:
            out_dir = Path(tmp) / "out"
            res = apple_driver.run_ios_sim_pass(
                "perf",
                "FD006E19-2762-4F7E-8A09-B1345C631024",
                None,
                Path(tmp) / "pebble",
                out_dir,
                telemetry_file=out_dir / "ios.jsonl",
                cases=["ST-01"],
                cmd_runner=_fake_runner,
                popen_fn=lambda *a, **kw: _FakeProc(),
                http_fn=_fake_http,
                wait_ready_fn=lambda *a, **kw: True,
                sleep_fn=_fake_sleep,
            )

        self.assertTrue(res["ok"])
        self.assertGreaterEqual(len(sleeps), 1)
        self.assertAlmostEqual(sleeps[0], 3.5, places=2)
        self.assertLess(events.index("launch"), events.index("sleep:3.5"))
        self.assertLess(events.index("sleep:3.5"), events.index("post_message"))


if __name__ == "__main__":
    unittest.main()
