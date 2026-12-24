#!/usr/bin/env python3
"""Unit tests for Pebble StreamLab orchestrator and CLI."""
from __future__ import annotations

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

STREAMLAB_DIR = Path(__file__).resolve().parent
REPO_ROOT = STREAMLAB_DIR.parents[1]
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import orchestrator  # noqa: E402


class StreamLabOrchestratorTests(unittest.TestCase):
    def test_reuse_e2e_helpers_import(self) -> None:
        helpers = orchestrator.load_reused_e2e_helpers()
        for key in (
            "FaultProxy",
            "HubAPIClient",
            "SSEListener",
            "WebCDPClient",
            "IOSSimulatorDriver",
            "assert_timeline_consistent",
            "allocate_free_port",
            "validate_ax_geometry",
            "validate_stream_progression",
        ):
            self.assertIn(key, helpers)
            self.assertIsNotNone(helpers[key])

    def test_port_guard_forbids_3789(self) -> None:
        with self.assertRaises(ValueError):
            orchestrator.validate_port(3789)
        for _ in range(10):
            port = orchestrator.safe_allocate_port()
            self.assertNotEqual(port, 3789)
            self.assertGreaterEqual(port, 1024)
            self.assertLessEqual(port, 65535)

    def test_output_dir_rejects_repo_path(self) -> None:
        with self.assertRaises(ValueError):
            orchestrator.resolve_run_dir(REPO_ROOT / "tmp-streamlab-bad")
        with tempfile.TemporaryDirectory(prefix="pebble-streamlab-test-") as td:
            run_dir = orchestrator.resolve_run_dir(Path(td), run_id="unit-run")
            self.assertEqual(run_dir, Path(td).resolve() / "unit-run")

    def test_parse_simctl_excludes_broken_legacy_udid(self) -> None:
        raw = json.dumps({
            "devices": {
                "com.apple.CoreSimulator.SimRuntime.iOS-18-0": [
                    {"udid": "00008130-000C58C236F0001C", "name": "Broken iPhone", "state": "Booted"},
                    {"udid": "FD006E19-2762-4F7E-8A09-B1345C631024", "name": "iPhone 16", "state": "Booted"},
                    {"udid": "AAAA-BBBB-CCCC", "name": "Shutdown Sim", "state": "Shutdown"},
                ]
            }
        })
        booted = orchestrator.parse_simctl_booted_json(raw)
        self.assertEqual(len(booted), 1)
        self.assertEqual(booted[0]["udid"], "FD006E19-2762-4F7E-8A09-B1345C631024")

    def test_parse_adb_devices_and_no_device_skip(self) -> None:
        empty_adb = "List of devices attached\n\nemulator-5554\toffline\n1234\tunauthorized\n"
        self.assertEqual(orchestrator.parse_adb_devices_output(empty_adb), [])

        online_adb = (
            "List of devices attached\n"
            "R5CW123456\tdevice usb:1-1 product:dm3q model:SM_S918B\n"
            "emulator-5554\toffline\n"
        )
        parsed = orchestrator.parse_adb_devices_output(online_adb)
        self.assertEqual(len(parsed), 1)
        self.assertEqual(parsed[0]["serial"], "R5CW123456")

        def mock_runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
            return subprocess.CompletedProcess(cmd, 0, empty_adb, "")

        pf = orchestrator.preflight_check(["android"], android_host="predator", runner=mock_runner)
        self.assertEqual(pf["android"]["status"], "SKIPPED")
        self.assertEqual(pf["android"]["reason"], "NO_DEVICE")

    def test_dual_pass_strict_isolation(self) -> None:
        cfg = orchestrator.DualPassConfig(
            run_id="t-dual",
            out_dir=Path("/tmp/pebble-streamlab-report/t-dual"),
            hub_host="local",
            hub_port=18111,
            proxy_port=18112,
            targets=("web", "macos", "ios", "android"),
            cases=("ST-01", "ST-02"),
            mode="dual",
        )
        passes = orchestrator.build_pass_plan(cfg)
        self.assertEqual([p.name for p in passes], ["perf", "visual_burst"])
        p1, p2 = passes
        self.assertFalse(p1.allow_screenshots)
        self.assertFalse(p1.allow_ax_full_dump)
        self.assertTrue(p1.gate_fps)
        self.assertTrue(p1.collectors["web"]["soft_trend"])
        self.assertEqual(p1.collectors["macos"]["telemetryEnv"], "PEBBLE_STREAMLAB_TELEMETRY_FILE")
        self.assertEqual(p1.collectors["ios"]["telemetryEnv"], "PEBBLE_STREAMLAB_TELEMETRY_FILE")
        self.assertEqual(p1.collectors["android"]["kind"], "dumpsys_gfxinfo_framestats")

        self.assertTrue(p2.allow_screenshots)
        self.assertTrue(p2.allow_ax_full_dump)
        self.assertFalse(p2.gate_fps)

        bad_cfg = orchestrator.DualPassConfig(
            run_id="t-bad",
            out_dir=Path("/tmp/pebble-streamlab-report/t-bad"),
            hub_host="local",
            hub_port=3789,
            proxy_port=18112,
            targets=("web",),
            cases=("ST-01",),
            mode="perf",
        )
        with self.assertRaises(ValueError):
            bad_cfg.validate()

    def test_process_group_cleanup(self) -> None:
        proc = orchestrator.spawn_isolated([sys.executable, "-c", "import time; time.sleep(30)"])
        self.assertIsNone(proc.poll())
        cleaned = orchestrator.terminate_process_group(proc, timeout=2.0)
        self.assertTrue(cleaned)
        self.assertIsNotNone(proc.poll())

    def test_cli_self_test_json(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-streamlab-selftest-") as td:
            res = subprocess.run(
                [sys.executable, str(STREAMLAB_DIR / "run.py"), "--self-test", "--out-dir", td, "--json"],
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(res.returncode, 0, msg=res.stderr or res.stdout)
            payload = json.loads(res.stdout)
            self.assertTrue(payload["ok"])
            self.assertEqual(payload["mode"], "self-test")
            self.assertTrue(Path(payload["summaryPath"]).is_file())


if __name__ == "__main__":
    unittest.main()
