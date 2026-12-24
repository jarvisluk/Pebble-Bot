#!/usr/bin/env python3
"""Offline unit tests for web_android_driver and four-platform run.py integration."""
from __future__ import annotations

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from PIL import Image

STREAMLAB_DIR = Path(__file__).resolve().parent
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import android_gfxinfo  # noqa: E402
import contracts  # noqa: E402
import run as streamlab_run  # noqa: E402
import web_android_driver  # noqa: E402


SAMPLE_FRAMESTATS = """\
Applications Graphics Acceleration Info:
Uptime: 12345678 Realtime: 12345678
** Graphics info for pid 4242 [ai.pebble.android] **
---PROFILEDATA---
Flags,IntendedVsync,Vsync,OldestInputEvent,NewestInputEvent,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted,DequeueBufferDuration,QueueBufferDuration,
0,1000000000,1000000000,0,0,1001000000,1002000000,1003000000,1004000000,1005000000,1006000000,1007000000,1012000000,1015000000,0,0,
0,1016000000,1016000000,0,0,1017000000,1018000000,1019000000,1020000000,1021000000,1022000000,1023000000,1029000000,1032500000,0,0,
0,1033000000,1033000000,0,0,1034000000,1035000000,1036000000,1037000000,1038000000,1039000000,1040000000,1045000000,1049000000,0,0,
1,1050000000,1050000000,0,0,1051000000,1052000000,1053000000,1054000000,1055000000,1056000000,1057000000,1065000000,1080000000,0,0,
---PROFILEDATA---
"""


def _write_png(path: Path, color: tuple[int, int, int] = (40, 80, 140)) -> Path:
    path.parent.mkdir(parents=True, exist_ok=True)
    Image.new("RGB", (240, 160), color).save(path, format="PNG")
    return path


def _png_bytes(color: tuple[int, int, int] = (50, 110, 170)) -> bytes:
    with tempfile.NamedTemporaryFile(suffix=".png", delete=False) as tf:
        p = Path(tf.name)
    try:
        Image.new("RGB", (200, 140), color).save(p, format="PNG")
        return p.read_bytes()
    finally:
        p.unlink(missing_ok=True)


def _make_event(platform: str, kind: str, ts_ms: float, *, frame_delta_ms: float = 0.0, long_task_ms: float = 0.0, meta: dict | None = None) -> dict:
    return {
        "schema": contracts.SCHEMA_VERSION,
        "platform": platform,
        "scenario": "ST-01",
        "runId": "four-plat-run",
        "tsMonoMs": ts_ms,
        "kind": kind,
        "frameDeltaMs": frame_delta_ms,
        "liveChars": 20,
        "liveCharGain": 5,
        "liveBubbleHeightPx": 60.0,
        "anchorId": "msg-1",
        "anchorTopPx": 100.0,
        "anchorDriftPx": 0.0,
        "duplicate": False,
        "blankAfterLive": False,
        "longTaskMs": long_task_ms,
        "meta": meta or {},
    }


class WebDriverTests(unittest.TestCase):
    def test_web_pass_skips_when_playwright_missing(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-web-skip-") as td:
            res = web_android_driver.run_web_pass(
                "perf",
                Path(td) / "out",
                Path(td) / "web.jsonl",
                has_playwright_fn=lambda: False,
            )
            self.assertTrue(res["ok"])
            self.assertEqual(res["status"], "SKIPPED")
            self.assertEqual(res["reason"], "PLAYWRIGHT_UNAVAILABLE")
            self.assertTrue(res["softTrend"])

    def test_web_pass_unavailable_when_dist_missing(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-web-nodist-") as td:
            res = web_android_driver.run_web_pass(
                "perf",
                Path(td) / "out",
                Path(td) / "web.jsonl",
                web_dir=Path(td) / "nonexistent",
                has_playwright_fn=lambda: True,
            )
            self.assertTrue(res["ok"])
            self.assertEqual(res["status"], "UNAVAILABLE")
            self.assertEqual(res["reason"], "MISSING_WEB_DIST")

    def test_resolve_web_dist_dir_supports_internal_and_legacy_layouts(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-web-dist-") as td:
            root = Path(td)
            internal_dist = root / "internal" / "web" / "dist"
            internal_dist.mkdir(parents=True, exist_ok=True)
            (internal_dist / "index.html").write_text("<html></html>", encoding="utf-8")
            self.assertEqual(web_android_driver.resolve_web_dist_dir(root), internal_dist.resolve())
            self.assertEqual(web_android_driver.resolve_web_dist_dir(internal_dist), internal_dist.resolve())

            legacy_root = root / "legacy"
            legacy_dist = legacy_root / "dist"
            legacy_dist.mkdir(parents=True, exist_ok=True)
            (legacy_dist / "index.html").write_text("<html></html>", encoding="utf-8")
            self.assertEqual(web_android_driver.resolve_web_dist_dir(legacy_root), legacy_dist.resolve())

    def test_web_pass_perf_and_visual_burst_mocked(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-web-mock-") as td:
            root = Path(td)
            tel = root / "pass1_perf" / "telemetry" / "web_streamlab.jsonl"
            vis_dir = root / "pass2_visual"

            def fake_pw_perf(ctx: dict) -> dict:
                self.assertEqual(ctx["passKind"], "perf")
                return {
                    "records": [
                        web_android_driver.make_web_telemetry_record(
                            scenario="ST-01",
                            run_id="r1",
                            ts_mono_ms=16.0,
                            kind="frame",
                            frame_delta_ms=16.5,
                        ),
                        web_android_driver.make_web_telemetry_record(
                            scenario="ST-01",
                            run_id="r1",
                            ts_mono_ms=33.0,
                            kind="frame",
                            frame_delta_ms=17.0,
                        ),
                        web_android_driver.make_web_telemetry_record(
                            scenario="ST-01",
                            run_id="r1",
                            ts_mono_ms=90.0,
                            kind="longtask",
                            long_task_ms=65.0,
                        ),
                        web_android_driver.make_web_telemetry_record(
                            scenario="ST-01",
                            run_id="r1",
                            ts_mono_ms=95.0,
                            kind="handoff",
                            meta={"label": "ST-01:handoff"},
                        ),
                    ],
                    "screenshots": [],
                }

            perf_res = web_android_driver.run_web_pass(
                "perf",
                tel.parent,
                tel,
                cases=["ST-01"],
                playwright_runner=fake_pw_perf,
            )
            self.assertTrue(perf_res["ok"])
            self.assertEqual(perf_res["status"], "PASS")
            self.assertTrue(perf_res["softTrend"])
            self.assertEqual(perf_res["screenshotsCaptured"], [])
            self.assertEqual(perf_res["telemetrySummary"]["frames"], 2)
            self.assertEqual(perf_res["telemetrySummary"]["longTaskCount"], 1)
            self.assertEqual(perf_res["telemetrySummary"]["handoffs"], 1)
            events = contracts.load_telemetry_jsonl(tel, strict=True)
            self.assertEqual(len(events), 4)

            def fake_pw_vis(ctx: dict) -> dict:
                self.assertEqual(ctx["passKind"], "visual_burst")
                shots = []
                out_d = Path(ctx["outDir"])
                for i, phase in enumerate(web_android_driver.FIVE_STAGE_PHASES):
                    shots.append(str(_write_png(out_d / f"{phase}.png", (30 + i * 30, 70, 130))))
                return {"records": [], "screenshots": shots}

            vis_res = web_android_driver.run_web_pass(
                "visual_burst",
                vis_dir,
                cases=["ST-01"],
                playwright_runner=fake_pw_vis,
            )
            self.assertTrue(vis_res["ok"])
            self.assertEqual(len(vis_res["screenshotsCaptured"]), 5)
            self.assertTrue(Path(vis_res["collagePath"]).is_file())
            self.assertEqual(Path(vis_res["collagePath"]).name, "collage_web.png")


class AndroidDriverTests(unittest.TestCase):
    def test_default_android_package_matches_gradle(self) -> None:
        self.assertEqual(web_android_driver.DEFAULT_ANDROID_PACKAGE, "ai.pebble.android")
        self.assertEqual(android_gfxinfo.DEFAULT_PACKAGE, "ai.pebble.android")

    def test_android_pass_skips_when_no_device(self) -> None:
        def no_dev_runner(cmd: list[str], binary: bool = False) -> subprocess.CompletedProcess:
            return subprocess.CompletedProcess(cmd, 0, "List of devices attached\n\n", "")

        with tempfile.TemporaryDirectory(prefix="pebble-and-skip-") as td:
            res = web_android_driver.run_android_pass(
                "perf",
                Path(td) / "out",
                Path(td) / "android.jsonl",
                android_host="predator",
                cmd_runner=no_dev_runner,
                sleep_fn=lambda _: None,
            )
            self.assertTrue(res["ok"])
            self.assertEqual(res["status"], "SKIPPED")
            self.assertEqual(res["reason"], "NO_DEVICE")

    def test_android_pass_local_device_gfxinfo_and_visual_collage(self) -> None:
        recorded_cmds: list[list[str]] = []
        sample_png = _png_bytes((40, 120, 80))

        def local_runner(cmd: list[str], binary: bool = False) -> subprocess.CompletedProcess:
            recorded_cmds.append(cmd)
            joined = " ".join(cmd)
            if "devices -l" in joined:
                return subprocess.CompletedProcess(cmd, 0, "List of devices attached\nEMU-5554 device model:Pixel_8\n", "")
            if "gfxinfo" in joined and "reset" in joined:
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if "gfxinfo" in joined and "framestats" in joined:
                return subprocess.CompletedProcess(cmd, 0, SAMPLE_FRAMESTATS, "")
            if "screencap" in joined:
                return subprocess.CompletedProcess(cmd, 0, sample_png if binary else b"", b"")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with tempfile.TemporaryDirectory(prefix="pebble-and-local-") as td:
            root = Path(td)
            tel = root / "pass1_perf" / "telemetry" / "android_streamlab.jsonl"
            vis_dir = root / "pass2_visual"

            perf_res = web_android_driver.run_android_pass(
                "perf",
                tel.parent,
                tel,
                cases=["ST-01"],
                android_host="local",
                cmd_runner=local_runner,
                sleep_fn=lambda _: None,
            )
            self.assertTrue(perf_res["ok"])
            self.assertEqual(perf_res["status"], "PASS")
            self.assertEqual(perf_res["serial"], "EMU-5554")
            self.assertEqual(perf_res["sshHost"], "")
            self.assertEqual(perf_res["telemetrySummary"]["frames"], 3)
            self.assertTrue(any("reset" in c for c in recorded_cmds))
            self.assertTrue(any("framestats" in c for c in recorded_cmds))
            self.assertFalse(any("screencap" in c for c in recorded_cmds))
            events = contracts.load_telemetry_jsonl(tel, strict=True)
            self.assertEqual(len(events), 3)
            self.assertTrue(all(ev.platform == "android" for ev in events))

            vis_res = web_android_driver.run_android_pass(
                "visual_burst",
                vis_dir,
                cases=["ST-01"],
                android_host="local",
                cmd_runner=local_runner,
                sleep_fn=lambda _: None,
            )
            self.assertTrue(vis_res["ok"])
            self.assertEqual(len(vis_res["screenshotsCaptured"]), 5)
            self.assertTrue(Path(vis_res["collagePath"]).is_file())
            self.assertEqual(Path(vis_res["collagePath"]).name, "collage_android.png")

    def test_android_pass_ssh_host_passthrough(self) -> None:
        recorded_cmds: list[list[str]] = []

        def ssh_runner(cmd: list[str], binary: bool = False) -> subprocess.CompletedProcess:
            recorded_cmds.append(cmd)
            if cmd[0] == "adb":
                return subprocess.CompletedProcess(cmd, 0, "List of devices attached\n\n", "")
            if cmd[0] == "ssh" and cmd[1] == "predator":
                remote = cmd[2]
                if "devices -l" in remote:
                    return subprocess.CompletedProcess(cmd, 0, "List of devices attached\nR5CT123456 device model:S24\n", "")
                if "gfxinfo" in remote and "reset" in remote:
                    return subprocess.CompletedProcess(cmd, 0, "", "")
                if "gfxinfo" in remote and "framestats" in remote:
                    return subprocess.CompletedProcess(cmd, 0, SAMPLE_FRAMESTATS, "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with tempfile.TemporaryDirectory(prefix="pebble-and-ssh-") as td:
            tel = Path(td) / "android_streamlab.jsonl"
            res = web_android_driver.run_android_pass(
                "perf",
                Path(td),
                tel,
                cases=["ST-01"],
                android_host="predator",
                android_serial="R5CT123456",
                cmd_runner=ssh_runner,
                sleep_fn=lambda _: None,
            )
            self.assertTrue(res["ok"])
            self.assertEqual(res["serial"], "R5CT123456")
            self.assertEqual(res["sshHost"], "predator")
            self.assertEqual(res["telemetrySummary"]["frames"], 3)
            ssh_cmds = [c for c in recorded_cmds if c[0] == "ssh"]
            self.assertTrue(len(ssh_cmds) >= 3)
            self.assertTrue(all(c[1] == "predator" for c in ssh_cmds))
            self.assertTrue(any("ai.pebble.android" in c[2] for c in ssh_cmds))

    def test_android_pass_launches_streamlab_intent_with_isolated_hub(self) -> None:
        recorded_cmds: list[list[str]] = []

        class _FakeProc:
            def poll(self):
                return None

            def terminate(self):
                pass

            def wait(self, timeout=5):
                return 0

        def local_runner(cmd: list[str], binary: bool = False) -> subprocess.CompletedProcess:
            recorded_cmds.append(cmd)
            joined = " ".join(cmd)
            if "devices -l" in joined:
                return subprocess.CompletedProcess(cmd, 0, "List of devices attached\n127.0.0.1:5555 device model:redroid\n", "")
            if "gfxinfo" in joined and "reset" in joined:
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if "gfxinfo" in joined and "framestats" in joined:
                return subprocess.CompletedProcess(cmd, 0, SAMPLE_FRAMESTATS, "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        def fake_http(url: str, token: str, method: str = "GET", body=None):
            if method == "POST":
                return {"ok": True}
            return {"liveTurn": {"active": False, "interimText": ""}}

        with tempfile.TemporaryDirectory(prefix="pebble-and-launch-") as td:
            tel = Path(td) / "android_streamlab.jsonl"
            res = web_android_driver.run_android_pass(
                "perf",
                Path(td),
                tel,
                cases=["ST-01", "ST-02"],
                android_host="local",
                android_serial="127.0.0.1:5555",
                android_pkg="ai.pebble.android.debug",
                pebble_bin=Path(td) / "fake-pebble",
                cmd_runner=local_runner,
                popen_fn=lambda *a, **kw: _FakeProc(),
                http_fn=fake_http,
                wait_ready_fn=lambda *a, **kw: True,
                sleep_fn=lambda _: None,
            )
            self.assertTrue(res["ok"])
            self.assertTrue(res["launchedApp"])
            joined_cmds = [" ".join(c) for c in recorded_cmds]
            self.assertTrue(any("reverse tcp:" in c for c in joined_cmds))
            self.assertTrue(any("am force-stop ai.pebble.android.debug" in c for c in joined_cmds))
            start_cmds = [c for c in joined_cmds if "am start -W" in c]
            self.assertEqual(len(start_cmds), 1)
            self.assertIn("ai.pebble.android.debug/ai.pebble.android.MainActivity", start_cmds[0])
            self.assertIn("streamlab_hub_url http://127.0.0.1:", start_cmds[0])
            self.assertIn("streamlab_hub_token", start_cmds[0])
            self.assertIn("streamlab_bot_id roundtrip-bot", start_cmds[0])
            self.assertIn("streamlab_reset_state true", start_cmds[0])
            # Reset before ST-01 and once between ST-01 and ST-02 = 2 resets
            reset_cmds = [c for c in joined_cmds if "gfxinfo" in c and "reset" in c]
            self.assertEqual(len(reset_cmds), 2)



class FourPlatformIntegrationTests(unittest.TestCase):
    def test_run_cli_parses_web_and_android_args(self) -> None:
        args = streamlab_run.parse_args([
            "--execute",
            "--web-dir", "/tmp/web",
            "--android-serial", "EMU-5554",
            "--android-pkg", "ai.pebble.android.debug",
        ])
        self.assertTrue(args.execute)
        self.assertEqual(args.web_dir, "/tmp/web")
        self.assertEqual(args.android_serial, "EMU-5554")
        self.assertEqual(args.android_pkg, "ai.pebble.android.debug")

        defaults = streamlab_run.parse_args([])
        self.assertEqual(defaults.android_pkg, "ai.pebble.android")

    def test_four_platform_finalize_report_end_to_end(self) -> None:
        with tempfile.TemporaryDirectory(prefix="pebble-4plat-") as td:
            run_dir = Path(td) / "run-4plat"
            tel_dir = run_dir / "pass1_perf" / "telemetry"
            vis_dir = run_dir / "pass2_visual"
            tel_dir.mkdir(parents=True, exist_ok=True)
            vis_dir.mkdir(parents=True, exist_ok=True)

            files_and_platforms = [
                ("web_streamlab.jsonl", "web", 35.0),  # soft-trend should NOT fail overall gate
                ("macos_roundtrip.jsonl", "macos", 16.5),
                ("ios_streamlab.jsonl", "ios", 16.4),
                ("android_streamlab.jsonl", "android", 16.6),
            ]
            for fname, plat, delta in files_and_platforms:
                events = [_make_event(plat, "frame", i * delta, frame_delta_ms=delta) for i in range(10)]
                (tel_dir / fname).write_text("\n".join(json.dumps(e) for e in events) + "\n", encoding="utf-8")

            for plat in ("web", "macos", "ios", "android"):
                _write_png(vis_dir / f"collage_{plat}.png", (40, 80, 120))

            base_result = {
                "ok": True,
                "runId": "run-4plat",
                "outDir": str(run_dir),
                "preflight": {
                    "web": {"status": "READY"},
                    "macos": {"status": "READY"},
                    "ios": {"status": "READY"},
                    "android": {"status": "READY"},
                },
            }
            out = streamlab_run.finalize_streamlab_report(run_dir, base_result)
            self.assertTrue(out["ok"])
            self.assertTrue(out["perfGatePassed"])

            gate = json.loads(Path(out["perfGatePath"]).read_text(encoding="utf-8"))
            self.assertTrue(gate["passed"])
            for stem in ("web_streamlab", "macos_roundtrip", "ios_streamlab", "android_streamlab"):
                self.assertIn(stem, gate["platforms"])
            self.assertEqual(gate["platforms"]["web_streamlab"]["gate"]["mode"], "soft_trend")

            html_text = Path(out["timelinePath"]).read_text(encoding="utf-8")
            for plat in ("web", "macos", "ios", "android"):
                self.assertIn(f"collage_{plat}.png", html_text)
            for stem in ("web_streamlab", "macos_roundtrip", "ios_streamlab", "android_streamlab"):
                self.assertIn(stem, html_text)


if __name__ == "__main__":
    unittest.main()
