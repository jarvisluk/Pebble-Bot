#!/usr/bin/env python3
"""Unit tests for StreamLab telemetry contracts and gate evaluation."""
from __future__ import annotations

from pathlib import Path
import sys
import unittest

STREAMLAB_DIR = Path(__file__).resolve().parent
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import contracts  # noqa: E402


class ContractsPerfGateTests(unittest.TestCase):
    def test_zero_frames_fails_strict_gate(self) -> None:
        empty_summary = contracts.summarize_frame_stats([])
        self.assertEqual(empty_summary.frameCount, 0)

        strict_gate = contracts.evaluate_perf_gate(
            empty_summary,
            contracts.GateThresholds(),
            soft_trend=False,
        )
        self.assertFalse(strict_gate["passed"])
        self.assertEqual(strict_gate["mode"], "strict")
        self.assertTrue(
            any("frames=0" in v for v in strict_gate["violations"]),
            f"expected frames=0 violation, got {strict_gate['violations']}",
        )

    def test_zero_frames_warns_in_soft_trend_gate(self) -> None:
        empty_summary = contracts.summarize_frame_stats([])
        soft_gate = contracts.evaluate_perf_gate(
            empty_summary,
            contracts.GateThresholds(),
            soft_trend=True,
        )
        self.assertTrue(soft_gate["passed"])
        self.assertEqual(soft_gate["mode"], "soft_trend")
        self.assertTrue(any("frames=0" in w for w in soft_gate["warnings"]))

    def test_healthy_frames_pass_strict_gate(self) -> None:
        events = [
            contracts.TelemetryEvent(
                schema=contracts.SCHEMA_VERSION,
                platform="android",
                scenario="ST-01",
                runId="r1",
                tsMonoMs=float(i * 16.0),
                kind="frame",
                frameDeltaMs=16.0,
            )
            for i in range(10)
        ]
        summary = contracts.summarize_frame_stats(events)
        gate = contracts.evaluate_perf_gate(
            summary,
            contracts.GateThresholds(),
            soft_trend=False,
        )
        self.assertTrue(gate["passed"])
        self.assertEqual(gate["violations"], [])


if __name__ == "__main__":
    unittest.main()
