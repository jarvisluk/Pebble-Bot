#!/usr/bin/env python3
from __future__ import annotations

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from PIL import Image, ImageDraw

STREAMLAB_DIR = Path(__file__).resolve().parent
SCRIPTS_DIR = STREAMLAB_DIR.parent
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import regression_collage as rc
import report as sr


def _make_frame(path: Path, text: str, color: tuple[int, int, int] = (30, 41, 59)) -> Path:
    img = Image.new("RGB", (320, 200), color)
    draw = ImageDraw.Draw(img)
    draw.rectangle((16, 16, 304, 56), fill=(59, 130, 246))
    draw.text((28, 28), text, fill=(255, 255, 255))
    path.parent.mkdir(parents=True, exist_ok=True)
    img.save(path, format="PNG")
    return path


class StreamLabAssertionsTests(unittest.TestCase):
    def test_check_forbidden_copy_positive_and_negative(self) -> None:
        clean = sr.check_forbidden_copy(["正常回复内容", "Status: OK, value=42"])
        self.assertTrue(clean["passed"])
        self.assertEqual(clean["hitCount"], 0)

        leaked = sr.check_forbidden_copy([
            "hello NO_REPLY world",
            "[Task completed: build ok]",
            "[Coordinator action: retry]",
            "result is undefined here",
            "payload=[object Object]",
        ])
        self.assertFalse(leaked["passed"])
        self.assertEqual(leaked["hitCount"], 5)
        matched_patterns = {h["pattern"] for h in leaked["hits"]}
        self.assertIn("NO_REPLY", matched_patterns)
        self.assertIn("[Task completed:", matched_patterns)
        self.assertIn("[Coordinator action:", matched_patterns)
        self.assertIn(r"\bundefined\b", matched_patterns)
        self.assertIn("[object Object]", matched_patterns)

        custom = sr.check_forbidden_copy(["secret LEAK_XYZ token"], patterns=["LEAK_XYZ"])
        self.assertFalse(custom["passed"])
        self.assertEqual(custom["hitCount"], 1)

    def test_check_empty_bubbles_positive_and_negative(self) -> None:
        ok = sr.check_empty_bubbles(
            [{"id": "m1", "role": "assistant", "text": "有效内容"}, "非空文本"],
            blank_after_live_frames=0,
        )
        self.assertTrue(ok["passed"])
        self.assertEqual(ok["emptyCount"], 0)

        bad_empty = sr.check_empty_bubbles([
            {"id": "m1", "role": "assistant", "text": "   "},
            {"id": "m2", "role": "assistant", "text": "ok"},
        ])
        self.assertFalse(bad_empty["passed"])
        self.assertEqual(bad_empty["emptyCount"], 1)
        self.assertEqual(bad_empty["emptyBubbles"][0]["id"], "m1")

        bad_blank_frames = sr.check_empty_bubbles(["ok"], blank_after_live_frames=3)
        self.assertFalse(bad_blank_frames["passed"])
        self.assertEqual(bad_blank_frames["blankAfterLiveFrames"], 3)

    def test_check_card_y_anchor_positive_and_negative(self) -> None:
        ok = sr.check_card_y_anchor(pre_card_y=200.0, post_card_y=201.5, new_user_msg_y=360.0, max_drift_px=2.0)
        self.assertTrue(ok["passed"])
        self.assertTrue(ok["aboveNewUserMsg"])
        self.assertTrue(ok["withinDriftThreshold"])
        self.assertEqual(ok["driftPx"], 1.5)

        boundary = sr.check_card_y_anchor(pre_card_y=200.0, post_card_y=202.0, new_user_msg_y=202.1, max_drift_px=2.0)
        self.assertTrue(boundary["passed"])

        bad_drift = sr.check_card_y_anchor(pre_card_y=200.0, post_card_y=210.0, new_user_msg_y=360.0, max_drift_px=2.0)
        self.assertFalse(bad_drift["passed"])
        self.assertFalse(bad_drift["withinDriftThreshold"])
        self.assertIn("drift", bad_drift["reason"])

        bad_order = sr.check_card_y_anchor(pre_card_y=360.0, post_card_y=361.0, new_user_msg_y=300.0, max_drift_px=2.0)
        self.assertFalse(bad_order["passed"])
        self.assertFalse(bad_order["aboveNewUserMsg"])
        self.assertIn("new_user_msg_y", bad_order["reason"])


class BurstStripAndTimelineTests(unittest.TestCase):
    def test_render_burst_strip_and_red_highlight(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            frames = [
                _make_frame(root / f"f{i}.png", f"Frame {i}", (25 + i * 8, 35, 50))
                for i in range(5)
            ]
            out_png = root / "strip.png"
            res = rc.render_burst_strip(
                frames,
                out_png,
                title="ST-01 Streaming Burst",
                interval_ms=150,
                highlight_indices=[2, 4],
            )
            self.assertTrue(out_png.is_file())
            self.assertEqual(res["count"], 5)
            self.assertEqual(res["highlightedIndices"], [2, 4])
            self.assertEqual(res["labels"][1], "#1 · +150ms")
            self.assertEqual(res["labels"][4], "#4 · +600ms")

            with Image.open(out_png) as img:
                self.assertEqual(img.size, (res["width"], res["height"]))
                self.assertGreater(img.width, img.height)
                rgb_pixels = list(img.getdata())
                red_hits = sum(1 for r, g, b in rgb_pixels if r >= 230 and g <= 80 and b <= 80)
                self.assertGreater(red_hits, 200)

            cli_out = root / "strip_cli.png"
            proc = subprocess.run(
                [
                    sys.executable,
                    str(SCRIPTS_DIR / "regression_collage.py"),
                    "burst",
                    "--images",
                    *[str(p) for p in frames[:3]],
                    "--out",
                    str(cli_out),
                    "--title",
                    "CLI Burst",
                    "--interval-ms",
                    "100",
                    "--highlight-frames",
                    "1",
                    "--json",
                ],
                capture_output=True,
                text=True,
                check=True,
            )
            payload = json.loads(proc.stdout)
            self.assertTrue(cli_out.is_file())
            self.assertEqual(payload["count"], 3)
            self.assertEqual(payload["highlightedIndices"], [1])

    def test_generate_timeline_html(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            strip_path = _make_frame(root / "burst_st01.png", "burst")
            collage_path = _make_frame(root / "cross_st01.png", "collage")
            html_path = root / "timeline.html"

            data = {
                "commit": "abc1234",
                "generatedAt": "2026-12-24T07:50:00Z",
                "runId": "run-001",
                "platforms": [
                    {
                        "platform": "web",
                        "status": "PASS",
                        "effectiveFps": 56.2,
                        "p95FrameMs": 19.4,
                        "p99FrameMs": 28.1,
                        "jankPercent": 2.1,
                        "maxHitchMs": 42.0,
                        "longTaskCount": 1,
                        "maxLongTaskMs": 62.5,
                    },
                    {
                        "platform": "macos",
                        "status": "FAIL",
                        "effectiveFps": 44.0,
                        "p95FrameMs": 36.2,
                        "p99FrameMs": 55.0,
                        "jankPercent": 8.4,
                        "maxHitchMs": 95.0,
                        "longTaskCount": 0,
                        "maxLongTaskMs": 0,
                    },
                    {"platform": "ios", "status": "SKIPPED"},
                ],
                "frameSeries": [
                    {"platform": "web", "deltas": [16.5, 16.9, 17.2, 42.0, 16.7, 16.4]},
                    {"platform": "macos", "deltas": [16.6, 22.0, 38.5, 55.0, 20.1, 16.8]},
                ],
                "handoffs": [{"frameIndex": 3, "label": "handoff"}],
                "burstStrips": [{"title": "ST-01 连拍", "path": str(strip_path)}],
                "collages": [{"title": "跨端同刻", "path": str(collage_path)}],
                "scenarios": [
                    {
                        "id": "ST-01",
                        "name": "标准多轮流式落库",
                        "status": "PASS",
                        "assertions": {
                            "forbiddenCopy": sr.check_forbidden_copy(["clean"]),
                            "emptyBubbles": sr.check_empty_bubbles(["ok"]),
                        },
                    },
                    {
                        "id": "ST-04",
                        "name": "卡片 Y 锚点锁定",
                        "status": "FAIL",
                        "assertions": {
                            "cardYAnchor": sr.check_card_y_anchor(200, 212, 350, 2.0),
                        },
                        "failures": ["Card drifted 12px > 2px"],
                    },
                ],
            }

            out_file = sr.generate_timeline_html(data, html_path)
            self.assertTrue(Path(out_file).is_file())
            content = html_path.read_text(encoding="utf-8")
            self.assertIn("<!doctype html>", content.lower())
            self.assertIn("abc1234", content)
            self.assertIn("soft-trend", content)
            self.assertIn("16.67ms (60fps)", content)
            self.assertIn("33.3ms (30fps)", content)
            self.assertIn("handoff", content)
            self.assertIn('src="burst_st01.png"', content)
            self.assertIn('src="cross_st01.png"', content)
            self.assertIn('class="scenario scenario-fail" open', content)
            self.assertIn("Card drifted 12px &gt; 2px", content)


if __name__ == "__main__":
    unittest.main()
