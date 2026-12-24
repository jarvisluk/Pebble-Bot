import json
import subprocess
import tempfile
import unittest
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))

import android_gfxinfo as gfx


SAMPLE_ANDROID_14_DUMP = """\
Applications Graphics Acceleration Info:
Uptime: 12345678 Realtime: 12345678

** Graphics info for pid 9999 [ai.pebble.android] **
---PROFILEDATA---
Flags,IntendedVsync,Vsync,OldestInputEvent,NewestInputEvent,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted,DequeueBufferDuration,QueueBufferDuration,GpuCompleted,SwapBuffersCompleted,DisplayPresentTime,CommandSubmissionCompleted,
0,1000000000000,1000000000000,0,0,1000001000000,1000002000000,1000003000000,1000004000000,1000005000000,1000006000000,1000007000000,1000008000000,1000010000000,100,200,1000010000000,1000009000000,0,1000008500000,
0,1000016666666,1000016666666,0,0,0,0,0,0,0,0,0,0,1000031666666,100,200,1000031666666,1000030666666,0,1000030000000,
1,1000033333332,1000033333332,0,0,0,0,0,0,0,0,0,0,1000055000000,100,200,1000055000000,1000054000000,0,1000053000000,
0,1000050000000,1000050000000,0,0,0,0,0,0,0,0,0,0,1000050000000,0,0,0,0,0,0,
0,1000066666666,1000066666666,0,0,0,0,0,0,0,0,0,0,1000091666666,100,200,1000091666666,1000090666666,0,1000090000000,
0,1000083333332,1000083333332,0,0,0,0,0,0,0,0,0,0,1000103333332,100,200,1000103333332,1000102333332,0,1000102000000,
bad,row,ignored
---PROFILEDATA---
"""

SAMPLE_ANDROID_11_DUMP = """\
---PROFILEDATA---
Flags,IntendedVsync,Vsync,OldestInputEvent,NewestInputEvent,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted,DequeueBufferDuration,QueueBufferDuration,
0,2000000000000,2000000000000,0,0,0,0,0,0,0,0,0,0,2000012000000,10,20,
0,2000016666666,2000016666666,0,0,0,0,0,0,0,0,0,0,2000024666666,10,20,
---PROFILEDATA---
"""

EXPECTED_SCHEMA_KEYS = {
    "schema",
    "platform",
    "scenario",
    "runId",
    "tsMonoMs",
    "kind",
    "frameDeltaMs",
    "liveChars",
    "liveCharGain",
    "liveBubbleHeightPx",
    "anchorId",
    "anchorTopPx",
    "anchorDriftPx",
    "duplicate",
    "blankAfterLive",
    "longTaskMs",
    "meta",
}


class AndroidGfxInfoTest(unittest.TestCase):
    def test_parse_android_14_filters_invalid_and_flagged_frames(self):
        frames = gfx.parse_framestats(SAMPLE_ANDROID_14_DUMP)
        self.assertEqual(len(frames), 4)
        deltas = [round(f["frameDeltaMs"], 2) for f in frames]
        self.assertEqual(deltas, [10.0, 15.0, 25.0, 20.0])

    def test_parse_android_11_layout(self):
        frames = gfx.parse_framestats(SAMPLE_ANDROID_11_DUMP)
        self.assertEqual(len(frames), 2)
        self.assertAlmostEqual(frames[0]["frameDeltaMs"], 12.0, places=3)
        self.assertAlmostEqual(frames[1]["frameDeltaMs"], 8.0, places=3)

    def test_summarize_frames_stats(self):
        frames = gfx.parse_framestats(SAMPLE_ANDROID_14_DUMP)
        summary = gfx.summarize_frames(frames)
        self.assertEqual(summary["frameCount"], 4)
        # avg frame = (10 + 15 + 20 + 25) / 4 = 17.5ms -> 57.14 fps
        self.assertAlmostEqual(summary["avgFps"], 57.14, places=2)
        self.assertAlmostEqual(summary["p50FrameMs"], 17.5, places=3)
        self.assertAlmostEqual(summary["p95FrameMs"], 24.25, places=3)
        self.assertAlmostEqual(summary["p99FrameMs"], 24.85, places=3)
        # 2 of 4 frames > 16.67ms (20ms, 25ms) -> 50.0%
        self.assertAlmostEqual(summary["jankPct"], 50.0, places=2)
        self.assertAlmostEqual(summary["maxHitchMs"], 25.0, places=3)

    def test_parse_filters_sentinel_and_over_10s_frames(self):
        int64_max = (1 << 63) - 1
        base_ns = 1_000_000_000_000
        # Normal frames: 10.0 ms, 20.0 ms, and exact boundary 10_000.0 ms.
        # Sentinel / invalid frames:
        # - 10_000.001 ms (just over MAX_VALID_FRAME_DELTA_MS)
        # - 268454395679.34 ms (redroid uninitialized software clock sentinel)
        # - 1325690535114.55 ms (redroid uninitialized software clock sentinel)
        # - INT64_MAX FrameCompleted
        # - FrameCompleted <= 0
        # - FrameCompleted == IntendedVsync (delta == 0)
        # - INT64_MAX IntendedVsync (negative delta)
        dump = "\n".join(
            [
                "---PROFILEDATA---",
                "Flags,IntendedVsync,Vsync,OldestInputEvent,NewestInputEvent,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted,DequeueBufferDuration,QueueBufferDuration,",
                f"0,{base_ns},{base_ns},0,0,0,0,0,0,0,0,0,0,{base_ns + 10_000_000},0,0,",
                f"0,{base_ns + 16_000_000},{base_ns + 16_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 16_000_000 + 268_454_395_679_340_000},0,0,",
                f"0,{base_ns + 32_000_000},{base_ns + 32_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 32_000_000 + 1_325_690_535_114_550_000},0,0,",
                f"0,{base_ns + 48_000_000},{base_ns + 48_000_000},0,0,0,0,0,0,0,0,0,0,{int64_max},0,0,",
                f"0,{base_ns + 64_000_000},{base_ns + 64_000_000},0,0,0,0,0,0,0,0,0,0,0,0,0,",
                f"0,{base_ns + 80_000_000},{base_ns + 80_000_000},0,0,0,0,0,0,0,0,0,0,-1,0,0,",
                f"0,{base_ns + 96_000_000},{base_ns + 96_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 96_000_000},0,0,",
                f"0,{int64_max},{int64_max},0,0,0,0,0,0,0,0,0,0,{base_ns + 112_000_000},0,0,",
                f"0,{base_ns + 128_000_000},{base_ns + 128_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 128_000_000 + 10_000_001_000},0,0,",
                f"0,{base_ns + 144_000_000},{base_ns + 144_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 144_000_000 + 10_000_000_000},0,0,",
                f"0,{base_ns + 160_000_000},{base_ns + 160_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 180_000_000},0,0,",
                "---PROFILEDATA---",
            ]
        )
        self.assertEqual(gfx.MAX_VALID_FRAME_DELTA_MS, 10_000.0)
        frames = gfx.parse_framestats(dump)
        self.assertEqual(len(frames), 3)
        deltas = [f["frameDeltaMs"] for f in frames]
        self.assertEqual(deltas, [10.0, 10_000.0, 20.0])

        summary = gfx.summarize_frames(frames)
        self.assertEqual(summary["frameCount"], 3)
        self.assertAlmostEqual(summary["maxHitchMs"], 10_000.0, places=3)
        self.assertGreater(summary["avgFps"], 0.0)
        self.assertLessEqual(summary["p95FrameMs"], 10_000.0)
        self.assertLessEqual(summary["p99FrameMs"], 10_000.0)

    def test_sentinel_rows_do_not_corrupt_summary_metrics(self):
        base_ns = 2_000_000_000_000
        dump = "\n".join(
            [
                "---PROFILEDATA---",
                "Flags,IntendedVsync,Vsync,OldestInputEvent,NewestInputEvent,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted,DequeueBufferDuration,QueueBufferDuration,",
                f"0,{base_ns},{base_ns},0,0,0,0,0,0,0,0,0,0,{base_ns + 10_000_000},0,0,",
                f"0,{base_ns + 16_000_000},{base_ns + 16_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 16_000_000 + 268_454_395_679_340_000},0,0,",
                f"0,{base_ns + 32_000_000},{base_ns + 32_000_000},0,0,0,0,0,0,0,0,0,0,{base_ns + 52_000_000},0,0,",
                "---PROFILEDATA---",
            ]
        )
        frames = gfx.parse_framestats(dump)
        self.assertEqual([f["frameDeltaMs"] for f in frames], [10.0, 20.0])
        summary = gfx.summarize_frames(frames)
        self.assertEqual(summary["frameCount"], 2)
        # avg = 15.0 ms -> 66.67 fps
        self.assertAlmostEqual(summary["avgFps"], 66.67, places=2)
        self.assertAlmostEqual(summary["p50FrameMs"], 15.0, places=3)
        self.assertAlmostEqual(summary["p95FrameMs"], 19.5, places=3)
        self.assertAlmostEqual(summary["p99FrameMs"], 19.9, places=3)
        self.assertAlmostEqual(summary["maxHitchMs"], 20.0, places=3)

    def test_empty_dump_returns_zeroed_summary(self):
        frames = gfx.parse_framestats("no profile data here")
        self.assertEqual(frames, [])
        summary = gfx.summarize_frames(frames)
        self.assertEqual(
            summary,
            {
                "frameCount": 0,
                "avgFps": 0.0,
                "p50FrameMs": 0.0,
                "p95FrameMs": 0.0,
                "p99FrameMs": 0.0,
                "jankPct": 0.0,
                "maxHitchMs": 0.0,
            },
        )

    def test_multiple_profiledata_sections(self):
        combined = SAMPLE_ANDROID_11_DUMP + "\n" + SAMPLE_ANDROID_14_DUMP
        frames = gfx.parse_framestats(combined)
        self.assertEqual(len(frames), 6)

    def test_frames_to_jsonl_records_schema(self):
        frames = gfx.parse_framestats(SAMPLE_ANDROID_14_DUMP)
        records = gfx.frames_to_jsonl_records(
            frames,
            scenario="stream-long",
            run_id="r-1",
            meta={"device": "pixel"},
        )
        self.assertEqual(len(records), 4)
        for rec in records:
            self.assertEqual(set(rec.keys()), EXPECTED_SCHEMA_KEYS)
            self.assertEqual(rec["schema"], "pebble.streamlab.v1")
            self.assertEqual(rec["platform"], "android")
            self.assertEqual(rec["scenario"], "stream-long")
            self.assertEqual(rec["runId"], "r-1")
            self.assertEqual(rec["kind"], "frame")
            self.assertEqual(rec["meta"], {"device": "pixel"})
        self.assertEqual(records[0]["tsMonoMs"], 0.0)
        self.assertEqual(records[0]["longTaskMs"], 0)
        self.assertAlmostEqual(records[2]["longTaskMs"], 25.0, places=3)

        with tempfile.TemporaryDirectory() as tmp:
            out_path = Path(tmp) / "out.jsonl"
            gfx.write_jsonl(records, out_path)
            lines = out_path.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(lines), 4)
            parsed = json.loads(lines[0])
            self.assertEqual(parsed["schema"], "pebble.streamlab.v1")

    def test_collector_commands_local_and_ssh(self):
        seen: list[tuple[list[str], bool]] = []

        def fake_runner(cmd: list[str], binary: bool = False):
            seen.append((cmd, binary))
            if binary:
                return subprocess.CompletedProcess(cmd, 0, stdout=b"\x89PNG\r\n\x1a\n")
            if "devices" in " ".join(cmd):
                return subprocess.CompletedProcess(
                    cmd,
                    0,
                    stdout="List of devices attached\nemulator-5554 device product:sdk model:Pixel_8\n",
                )
            if "framestats" in " ".join(cmd):
                return subprocess.CompletedProcess(cmd, 0, stdout=SAMPLE_ANDROID_11_DUMP)
            return subprocess.CompletedProcess(cmd, 0, stdout="")

        collector = gfx.AndroidGfxInfoCollector(
            package="ai.pebble.android",
            serial="emulator-5554",
            ssh_host="predator",
            runner=fake_runner,
        )

        devices = collector.list_devices()
        self.assertEqual(devices[0]["serial"], "emulator-5554")
        self.assertEqual(devices[0]["state"], "device")
        self.assertEqual(devices[0]["model"], "Pixel_8")

        collector.reset()
        collector.reverse_port(18999, 18999)
        records, summary = collector.collect(scenario="s1", run_id="run1")
        self.assertEqual(len(records), 2)
        self.assertEqual(summary["frameCount"], 2)

        with tempfile.TemporaryDirectory() as tmp:
            png_path = collector.screencap(Path(tmp) / "cap.png")
            self.assertEqual(png_path.read_bytes(), b"\x89PNG\r\n\x1a\n")

        self.assertEqual(seen[0][0][:2], ["ssh", "predator"])
        self.assertIn("adb -s emulator-5554 devices -l", seen[0][0][2])
        self.assertIn("dumpsys gfxinfo ai.pebble.android reset", seen[1][0][2])
        self.assertIn("reverse tcp:18999 tcp:18999", seen[2][0][2])
        self.assertIn("dumpsys gfxinfo ai.pebble.android framestats", seen[3][0][2])
        self.assertTrue(seen[4][1])
        self.assertIn("exec-out screencap -p", seen[4][0][2])


if __name__ == "__main__":
    unittest.main()
