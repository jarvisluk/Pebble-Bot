#!/usr/bin/env python3
"""Offline unit tests for apple_driver, apple-chat-roundtrip-e2e CLI flags, and run.py integration."""
from __future__ import annotations

import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from PIL import Image

STREAMLAB_DIR = Path(__file__).resolve().parent
SCRIPTS_DIR = STREAMLAB_DIR.parent
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import apple_driver  # noqa: E402
import contracts  # noqa: E402
import run as streamlab_run  # noqa: E402


def _load_apple_e2e():
    path = SCRIPTS_DIR / "apple-chat-roundtrip-e2e.py"
    spec = importlib.util.spec_from_file_location("test_apple_e2e_mod", str(path))
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def _write_png(path: Path, color: tuple[int, int, int] = (40, 80, 140)) -> Path:
    path.parent.mkdir(parents=True, exist_ok=True)
    Image.new("RGB", (240, 160), color).save(path, format="PNG")
    return path


def _make_event(
    platform: str,
    kind: str,
    ts_ms: float,
    *,
    frame_delta_ms: float = 0.0,
    duplicate: bool = False,
    blank_after_live: bool = False,
    long_task_ms: float = 0.0,
    anchor_drift_px: float = 0.0,
    meta: dict | None = None,
) -> dict:
    return {
        "schema": contracts.SCHEMA_VERSION,
        "platform": platform,
        "scenario": "ST-01",
        "runId": "unit-run",
        "tsMonoMs": ts_ms,
        "kind": kind,
        "frameDeltaMs": frame_delta_ms,
        "liveChars": 42,
        "liveCharGain": 6,
        "liveBubbleHeightPx": 88.0,
        "anchorId": "msg-1",
        "anchorTopPx": 120.0,
        "anchorDriftPx": anchor_drift_px,
        "duplicate": duplicate,
        "blankAfterLive": blank_after_live,
        "longTaskMs": long_task_ms,
        "meta": meta or {},
    }


class _FakeProc:
    def __init__(self) -> None:
        self.terminated = False

    def poll(self):
        return 0 if self.terminated else None

    def terminate(self) -> None:
        self.terminated = True

    def wait(self, timeout: float = 5.0) -> int:
        self.terminated = True
        return 0

    def kill(self) -> None:
        self.terminated = True


class AppleE2ECliTests(unittest.TestCase):
    def test_optional_cli_flags_and_backward_compat(self) -> None:
        mod = _load_apple_e2e()
        args_default = mod.parse_args([])
        self.assertEqual(args_default.telemetry_file, "")
        self.assertFalse(args_default.perf_only)

        args_perf = mod.parse_args(["--perf-only", "--telemetry-file", "/tmp/t.jsonl"])
        self.assertTrue(args_perf.perf_only)
        self.assertEqual(args_perf.telemetry_file, "/tmp/t.jsonl")


class AppleDriverTests(unittest.TestCase):
    def test_summarize_apple_telemetry_metrics(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-tel-") as td:
            p = Path(td) / "macos_ST-01.jsonl"
            events = [
                _make_event("macos", "frame", 10.0, frame_delta_ms=16.0),
                _make_event("macos", "frame", 26.5, frame_delta_ms=16.5),
                _make_event("macos", "frame", 43.5, frame_delta_ms=17.0),
                _make_event("macos", "frame", 105.5, frame_delta_ms=62.0, duplicate=True, anchor_drift_px=1.5),
                _make_event("macos", "handoff", 106.0, meta={"label": "live_to_persisted"}),
                _make_event("macos", "frame", 122.0, frame_delta_ms=16.5, blank_after_live=True),
                _make_event("macos", "longtask", 140.0, long_task_ms=55.0),
            ]
            p.write_text("\n".join(json.dumps(e) for e in events) + "\n", encoding="utf-8")

            s = apple_driver.summarize_apple_telemetry(p)
            self.assertTrue(s["exists"])
            self.assertEqual(s["frames"], 5)
            self.assertEqual(s["handoffs"], 1)
            self.assertEqual(s["hitchesGt50ms"], 1)
            self.assertEqual(s["maxHitchMs"], 62.0)
            self.assertEqual(s["jankPct"], 20.0)
            self.assertEqual(s["duplicateFrames"], 1)
            self.assertEqual(s["blankAfterLiveFrames"], 1)
            self.assertEqual(s["longTaskCount"], 1)
            self.assertEqual(s["maxLongTaskMs"], 55.0)
            self.assertEqual(s["anchorDriftMaxPx"], 1.5)
            self.assertGreater(s["avgFps"], 30.0)
            self.assertEqual(len(s["deltas"]), 5)
            self.assertEqual(s["handoffIndices"][0]["label"], "live_to_persisted")

    def test_summarize_missing_file_returns_zeros(self) -> None:
        s = apple_driver.summarize_apple_telemetry("/tmp/does-not-exist-streamlab-9999.jsonl")
        self.assertFalse(s["exists"])
        self.assertEqual(s["frames"], 0)
        self.assertEqual(s["handoffs"], 0)
        self.assertEqual(s["avgFps"], 0.0)

    def test_run_macos_pass_perf_and_visual_burst(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-mac-pass-") as td:
            root = Path(td)
            tel = root / "telemetry" / "macos.jsonl"
            dry_perf = apple_driver.run_macos_pass(
                "perf", root / "Pebble.app", root / "pebble", root / "out", tel, dry_run=True
            )
            self.assertTrue(dry_perf["ok"])
            self.assertIn("--perf-only", dry_perf["command"])
            self.assertIn("--telemetry-file", dry_perf["command"])
            self.assertIn(str(tel), dry_perf["command"])

            calls: list[list[str]] = []

            def fake_runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
                calls.append(cmd)
                out_idx = cmd.index("--out-dir") + 1
                phase_out = Path(cmd[out_idx])
                if "--perf-only" in cmd:
                    tel.parent.mkdir(parents=True, exist_ok=True)
                    tel.write_text(json.dumps(_make_event("macos", "frame", 1.0, frame_delta_ms=16.6)) + "\n", encoding="utf-8")
                else:
                    for i, phase in enumerate(apple_driver.FIVE_STAGE_PHASES):
                        _write_png(phase_out / f"{phase}.png", (30 + i * 25, 60, 120))
                return subprocess.CompletedProcess(cmd, 0, "ok", "")

            res_perf = apple_driver.run_macos_pass(
                "perf", root / "Pebble.app", root / "pebble", root / "perf_out", tel, cmd_runner=fake_runner
            )
            self.assertTrue(res_perf["ok"])
            self.assertEqual(res_perf["telemetrySummary"]["frames"], 1)
            self.assertEqual(res_perf["collagePath"], "")

            res_vis = apple_driver.run_macos_pass(
                "visual_burst", root / "Pebble.app", root / "pebble", root / "vis_out", cmd_runner=fake_runner
            )
            self.assertTrue(res_vis["ok"])
            self.assertEqual(len(res_vis["screenshotsCaptured"]), 5)
            self.assertTrue(Path(res_vis["collagePath"]).is_file())
            self.assertEqual(len(calls), 2)

    def test_run_ios_sim_pass_rejects_broken_legacy_udid(self) -> None:
        with self.assertRaises(ValueError):
            apple_driver.run_ios_sim_pass(
                "perf",
                "00008130-000C58C236F0001C",
                None,
                "/tmp/pebble",
                "/tmp/out",
                dry_run=True,
            )

    def test_run_ios_sim_pass_perf_and_visual_burst_mocked(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-ios-pass-") as td:
            root = Path(td)
            udid = "11B932B3-26F3-4FD2-A89E-5266415D8ABF"
            tel = root / "telemetry" / "ios.jsonl"
            recorded_cmds: list[list[str]] = []
            fake_proc = _FakeProc()

            def fake_runner(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
                recorded_cmds.append(cmd)
                if "screenshot" in cmd:
                    png = Path(cmd[-1])
                    _write_png(png, (50, 90, 150))
                return subprocess.CompletedProcess(cmd, 0, "", "")

            def fake_popen(cmd, **kwargs):
                return fake_proc

            def fake_http(url: str, token: str, method: str = "GET", body=None, timeout: float = 5.0):
                if method == "POST":
                    return {"ok": True}
                return {"liveTurn": {"active": False, "interimText": ""}}

            # Perf pass: zero screenshots, telemetry env var present, port != 3789, never shutdown simulator
            res_perf = apple_driver.run_ios_sim_pass(
                "perf",
                udid,
                None,
                root / "pebble",
                root / "ios_perf",
                tel,
                cases=["ST-01"],
                cmd_runner=fake_runner,
                popen_fn=fake_popen,
                http_fn=fake_http,
                wait_ready_fn=lambda u, p, t: True,
                sleep_fn=lambda _: None,
            )
            self.assertTrue(res_perf["ok"])
            self.assertNotEqual(res_perf["port"], 3789)
            self.assertIn("SIMCTL_CHILD_PEBBLE_STREAMLAB_TELEMETRY_FILE", res_perf["launchEnvKeys"])
            self.assertEqual(res_perf["screenshotsCaptured"], [])
            self.assertTrue(fake_proc.terminated)
            self.assertFalse(any("screenshot" in c for c in recorded_cmds))
            self.assertFalse(any("shutdown" in c for c in recorded_cmds))
            self.assertTrue(any("terminate" in c for c in recorded_cmds))

            # Visual burst pass: captures 5 screenshots via simctl io and produces horizontal collage
            recorded_cmds.clear()
            fake_proc2 = _FakeProc()
            res_vis = apple_driver.run_ios_sim_pass(
                "visual_burst",
                udid,
                None,
                root / "pebble",
                root / "ios_vis",
                cases=["ST-01", "ST-02"],
                cmd_runner=fake_runner,
                popen_fn=lambda c, **kw: fake_proc2,
                http_fn=fake_http,
                wait_ready_fn=lambda u, p, t: True,
                sleep_fn=lambda _: None,
            )
            self.assertTrue(res_vis["ok"])
            self.assertEqual(len(res_vis["screenshotsCaptured"]), 5)
            self.assertTrue(Path(res_vis["collagePath"]).is_file())
            self.assertFalse(any("shutdown" in c for c in recorded_cmds))


class StreamLabRunIntegrationTests(unittest.TestCase):
    def test_parse_args_execute_flags(self) -> None:
        args = streamlab_run.parse_args([
            "--execute",
            "--ios-udid", "11B932B3-26F3-4FD2-A89E-5266415D8ABF",
            "--ios-app", "/tmp/ios/Pebble.app",
            "--macos-app", "/tmp/mac/Pebble.app",
            "--pebble-bin", "/tmp/pebble",
        ])
        self.assertTrue(args.execute)
        self.assertEqual(args.ios_udid, "11B932B3-26F3-4FD2-A89E-5266415D8ABF")
        self.assertEqual(args.ios_app, "/tmp/ios/Pebble.app")
        self.assertEqual(args.macos_app, "/tmp/mac/Pebble.app")
        self.assertEqual(args.pebble_bin, "/tmp/pebble")

    def test_finalize_streamlab_report_writes_gate_timeline_and_summary(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-finalize-") as td:
            run_dir = Path(td) / "run-001"
            tel_dir = run_dir / "pass1_perf" / "telemetry"
            vis_dir = run_dir / "pass2_visual"
            tel_dir.mkdir(parents=True, exist_ok=True)
            vis_dir.mkdir(parents=True, exist_ok=True)

            # Good macOS telemetry (60fps, zero duplicates/blanks)
            mac_tel = tel_dir / "macos_roundtrip.jsonl"
            events = [
                _make_event("macos", "frame", i * 16.5, frame_delta_ms=16.5)
                for i in range(10)
            ]
            events.append(_make_event("macos", "handoff", 170.0, meta={"label": "t1"}))
            mac_tel.write_text("\n".join(json.dumps(e) for e in events) + "\n", encoding="utf-8")

            _write_png(vis_dir / "collage_macos.png", (35, 70, 120))

            base_result = {
                "ok": True,
                "runId": "run-001",
                "outDir": str(run_dir),
                "preflight": {
                    "macos": {"status": "READY"},
                    "ios": {"status": "SKIPPED", "reason": "NO_BOOTED_SIMULATOR"},
                },
            }
            out = streamlab_run.finalize_streamlab_report(run_dir, base_result)
            self.assertTrue(out["ok"])
            self.assertTrue(out["perfGatePassed"])
            self.assertTrue(Path(out["perfGatePath"]).is_file())
            self.assertTrue(Path(out["timelinePath"]).is_file())
            self.assertTrue(Path(out["summaryPath"]).is_file())

            gate_json = json.loads(Path(out["perfGatePath"]).read_text(encoding="utf-8"))
            self.assertTrue(gate_json["passed"])
            self.assertIn("macos_roundtrip", gate_json["platforms"])
            html_text = Path(out["timelinePath"]).read_text(encoding="utf-8")
            self.assertIn("macos_roundtrip", html_text)
            self.assertIn("collage_macos.png", html_text)


if __name__ == "__main__":
    unittest.main()
