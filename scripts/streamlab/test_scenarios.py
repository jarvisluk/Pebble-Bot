"""Unit tests for mock_stream_acp.py, contracts.py, and scenarios.py."""

from __future__ import annotations

import http.server
import json
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[2]
MOCK_ACP_SCRIPT = REPO_ROOT / "scripts" / "fixtures" / "mock_stream_acp.py"
if str(REPO_ROOT) not in sys.path:
    sys.path.insert(0, str(REPO_ROOT))

from scripts.streamlab import (  # noqa: E402
    DEFAULT_FORBIDDEN_PATTERNS,
    SCHEMA_VERSION,
    SCENARIO_REGISTRY,
    GateThresholds,
    HubScenarioDriver,
    TelemetryEvent,
    evaluate_perf_gate,
    load_telemetry_jsonl,
    summarize_frame_stats,
    validate_telemetry_record,
)


def _run_acp_prompt(
    prompt: str,
    cancel_after_chunks: int | None = None,
) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    proc = subprocess.Popen(
        [sys.executable, str(MOCK_ACP_SCRIPT)],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    assert proc.stdin is not None and proc.stdout is not None

    def send(obj: dict[str, Any]) -> None:
        proc.stdin.write(json.dumps(obj, ensure_ascii=False) + "\n")
        proc.stdin.flush()

    def recv_json() -> dict[str, Any]:
        line = proc.stdout.readline()
        if not line:
            raise AssertionError("mock_stream_acp.py closed stdout unexpectedly")
        return json.loads(line)

    try:
        send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {}})
        init_resp = recv_json()
        assert init_resp["id"] == 1

        send({"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {}})
        new_resp = recv_json()
        session_id = new_resp["result"]["sessionId"]

        send(
            {
                "jsonrpc": "2.0",
                "id": 3,
                "method": "session/prompt",
                "params": {
                    "sessionId": session_id,
                    "prompt": [{"type": "text", "text": prompt}],
                },
            }
        )

        updates: list[dict[str, Any]] = []
        cancel_sent = False
        prompt_result: dict[str, Any] = {}
        while True:
            msg = recv_json()
            if msg.get("method") == "session/update":
                updates.append(msg["params"]["update"])
                if (
                    cancel_after_chunks is not None
                    and not cancel_sent
                    and len(updates) >= cancel_after_chunks
                ):
                    send(
                        {
                            "jsonrpc": "2.0",
                            "id": 4,
                            "method": "session/cancel",
                            "params": {"sessionId": session_id},
                        }
                    )
                    cancel_sent = True
            elif msg.get("id") == 3:
                prompt_result = msg["result"]
                break
        return updates, prompt_result
    finally:
        if proc.stdin:
            proc.stdin.close()
        try:
            proc.wait(timeout=3.0)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=2.0)
        if proc.stdout:
            proc.stdout.close()
        if proc.stderr:
            proc.stderr.close()


def _collect_text(updates: list[dict[str, Any]], kind: str) -> list[str]:
    return [
        u["content"]["text"]
        for u in updates
        if u.get("sessionUpdate") == kind and isinstance(u.get("content"), dict)
    ]


class MockStreamAcpTests(unittest.TestCase):
    def test_existing_8_scenarios_backward_compatible(self) -> None:
        scenarios = (
            "NORMAL",
            "MULTI_SEGMENT",
            "BURST_STALL",
            "TALL_OVERFLOW",
            "SLOW_STREAM",
            "LONG_SLOW_STREAM",
            "STRESS_STREAM",
            "STRESS_BURST40",
        )
        for name in scenarios:
            with self.subTest(scenario=name):
                updates, result = _run_acp_prompt(f"[SCENARIO:{name}] smoke-{name}")
                self.assertEqual(result.get("stopReason"), "end_turn")
                msg_text = "".join(_collect_text(updates, "agent_message_chunk"))
                self.assertIn("[TURN_1_ECHO:", msg_text)
                if name == "STRESS_BURST40":
                    tool_starts = [u for u in updates if u.get("sessionUpdate") == "tool_call"]
                    self.assertEqual(len(tool_starts), 40)

    def test_no_reply_drip_both_variants(self) -> None:
        updates_plain, res_plain = _run_acp_prompt("[SCENARIO:NO_REPLY_DRIP] check")
        self.assertEqual(res_plain.get("stopReason"), "end_turn")
        chunks_plain = _collect_text(updates_plain, "agent_message_chunk")
        self.assertEqual(chunks_plain, list("NO_REPLY"))

        updates_bold, res_bold = _run_acp_prompt("[SCENARIO:NO_REPLY_DRIP] VARIANT:BOLD")
        self.assertEqual(res_bold.get("stopReason"), "end_turn")
        chunks_bold = _collect_text(updates_bold, "agent_message_chunk")
        self.assertEqual(chunks_bold, list("**NO_REPLY**\n"))

    def test_empty_prose_transition(self) -> None:
        updates, result = _run_acp_prompt("[SCENARIO:EMPTY_PROSE_TRANSITION] edge")
        self.assertEqual(result.get("stopReason"), "end_turn")
        tool_events = [u for u in updates if u.get("sessionUpdate") in ("tool_call", "tool_call_update")]
        self.assertGreaterEqual(len(tool_events), 2)
        self.assertEqual(tool_events[0].get("status"), "pending")
        self.assertEqual(tool_events[1].get("status"), "completed")
        chunks = _collect_text(updates, "agent_message_chunk")
        self.assertTrue(any(c.strip() == "" for c in chunks))
        self.assertIn("[TURN_1_ECHO:", "".join(chunks))

    def test_think_tool_collapse(self) -> None:
        updates, result = _run_acp_prompt("[SCENARIO:THINK_TOOL_COLLAPSE] sync")
        self.assertEqual(result.get("stopReason"), "end_turn")
        thought_lines = [l for l in "".join(_collect_text(updates, "agent_thought_chunk")).splitlines() if l.strip()]
        self.assertGreaterEqual(len(thought_lines), 12)
        tool_starts = [u for u in updates if u.get("sessionUpdate") == "tool_call"]
        tool_done = [u for u in updates if u.get("sessionUpdate") == "tool_call_update" and u.get("status") == "completed"]
        self.assertEqual(len(tool_starts), 3)
        self.assertEqual(len(tool_done), 3)

    def test_code_table_reflow(self) -> None:
        updates, result = _run_acp_prompt("[SCENARIO:CODE_TABLE_REFLOW] md")
        self.assertEqual(result.get("stopReason"), "end_turn")
        text = "".join(_collect_text(updates, "agent_message_chunk"))
        self.assertEqual(text.count("```"), 2)
        self.assertIn("| Scenario | Metric | Target | Status |", text)
        for bad in DEFAULT_FORBIDDEN_PATTERNS:
            self.assertNotIn(bad, text)

    def test_handoff_double_check(self) -> None:
        updates, result = _run_acp_prompt("[SCENARIO:HANDOFF_DOUBLE_CHECK] marker42")
        self.assertEqual(result.get("stopReason"), "end_turn")
        chunks = _collect_text(updates, "agent_message_chunk")
        self.assertEqual(len(chunks), 16)
        combined = "".join(chunks)
        self.assertIn("HANDOFF_MARKER_T1_marker42#01", combined)
        self.assertIn("HANDOFF_MARKER_T1_marker42#16", combined)

    def test_cancel_mid_stream(self) -> None:
        updates, result = _run_acp_prompt("[SCENARIO:CANCEL_MID_STREAM] abort", cancel_after_chunks=5)
        self.assertEqual(result.get("stopReason"), "cancelled")
        chunks = _collect_text(updates, "agent_message_chunk")
        self.assertGreaterEqual(len(chunks), 4)
        self.assertLess(len(chunks), 60)

    def test_heavy_burst_120hz(self) -> None:
        t0 = time.monotonic()
        updates, result = _run_acp_prompt("[SCENARIO:HEAVY_BURST_120HZ] perf")
        elapsed = time.monotonic() - t0
        self.assertEqual(result.get("stopReason"), "end_turn")
        chunks = _collect_text(updates, "agent_message_chunk")
        big_chunks = [c for c in chunks if len(c.encode("utf-8")) >= 600]
        self.assertEqual(len(big_chunks), 2)
        self.assertGreaterEqual(len(chunks), 123)
        self.assertGreaterEqual(elapsed, 0.24)


class ContractsAndGateTests(unittest.TestCase):
    def _sample_record(self, **overrides: Any) -> dict[str, Any]:
        base: dict[str, Any] = {
            "schema": SCHEMA_VERSION,
            "platform": "web",
            "scenario": "ST-01",
            "runId": "sl-test-1",
            "tsMonoMs": 100.0,
            "kind": "frame",
            "frameDeltaMs": 16.67,
            "liveChars": 120,
            "liveCharGain": 6,
            "liveBubbleHeightPx": 180.0,
            "anchorId": "msg-1",
            "anchorTopPx": 200.0,
            "anchorDriftPx": 0.0,
            "duplicate": False,
            "blankAfterLive": False,
            "longTaskMs": 0.0,
            "meta": {},
        }
        base.update(overrides)
        return base

    def test_validate_and_load_jsonl(self) -> None:
        ok, errs = validate_telemetry_record(self._sample_record())
        self.assertTrue(ok, errs)

        bad_ok, bad_errs = validate_telemetry_record(self._sample_record(schema="wrong", platform="tv"))
        self.assertFalse(bad_ok)
        self.assertGreaterEqual(len(bad_errs), 2)

        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "telemetry.jsonl"
            records = [
                self._sample_record(frameDeltaMs=16.0, tsMonoMs=16.0),
                self._sample_record(frameDeltaMs=16.0, tsMonoMs=32.0),
                self._sample_record(frameDeltaMs=30.0, tsMonoMs=62.0),
                self._sample_record(kind="longtask", frameDeltaMs=0.0, longTaskMs=65.0, tsMonoMs=80.0),
            ]
            path.write_text("\n".join(json.dumps(r) for r in records) + "\n", encoding="utf-8")
            loaded = load_telemetry_jsonl(path)
            self.assertEqual(len(loaded), 4)
            summary = summarize_frame_stats(loaded)
            self.assertEqual(summary.frameCount, 3)
            self.assertEqual(summary.longTaskCount, 1)
            self.assertEqual(summary.maxLongTaskMs, 65.0)
            self.assertEqual(summary.maxHitchMs, 30.0)
            self.assertAlmostEqual(summary.jankPct, 33.33, places=2)

    def test_evaluate_perf_gate_strict_and_soft_trend(self) -> None:
        events = [
            TelemetryEvent.from_dict(self._sample_record(frameDeltaMs=16.0)),
            TelemetryEvent.from_dict(self._sample_record(frameDeltaMs=40.0, anchorDriftPx=1.0)),
        ]
        summary = summarize_frame_stats(events)
        strict_res = evaluate_perf_gate(summary, GateThresholds(), soft_trend=False)
        self.assertFalse(strict_res["passed"])
        self.assertEqual(strict_res["mode"], "strict")
        self.assertTrue(len(strict_res["violations"]) > 0)

        soft_res = evaluate_perf_gate(summary, GateThresholds(), soft_trend=True)
        self.assertTrue(soft_res["passed"])
        self.assertEqual(soft_res["mode"], "soft_trend")
        self.assertTrue(len(soft_res["warnings"]) > 0)

        dup_events = [TelemetryEvent.from_dict(self._sample_record(duplicate=True))]
        dup_summary = summarize_frame_stats(dup_events)
        dup_soft = evaluate_perf_gate(dup_summary, GateThresholds(), soft_trend=True)
        self.assertFalse(dup_soft["passed"])


class ScenarioRegistryAndDriverTests(unittest.TestCase):
    def test_registry_contains_st01_to_st10(self) -> None:
        expected = {f"ST-{i:02d}" for i in range(1, 11)}
        self.assertEqual(set(SCENARIO_REGISTRY.keys()), expected)
        for sid, spec in SCENARIO_REGISTRY.items():
            self.assertEqual(spec.id, sid)
            self.assertTrue(spec.title)
            self.assertTrue(spec.acp_scenario)
            self.assertEqual(spec.forbidden_patterns, DEFAULT_FORBIDDEN_PATTERNS)

    def test_hub_scenario_driver_routes(self) -> None:
        received: list[tuple[str, str, str, dict[str, Any]]] = []

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802
                length = int(self.headers.get("Content-Length", "0"))
                raw = self.rfile.read(length).decode("utf-8") if length else ""
                body = json.loads(raw) if raw else {}
                received.append(("POST", self.path, self.headers.get("Authorization", ""), body))
                resp = json.dumps({"ok": True, "path": self.path}).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(resp)))
                self.end_headers()
                self.wfile.write(resp)

            def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
                return

        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        port = server.server_address[1]
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            driver = HubScenarioDriver(f"http://127.0.0.1:{port}", token="tok-1")
            self.assertEqual(driver.post_outbound("ops", "hi")[0], 200)
            self.assertEqual(driver.create_card("ops", "Approve")[0], 200)
            self.assertEqual(driver.respond_card("card_1", "yes")[0], 200)
            self.assertEqual(driver.spawn_task("ops", "check")[0], 200)
            self.assertEqual(driver.interrupt_bot("ops")[0], 200)
            self.assertEqual(driver.fire_wakeup("wake_1")[0], 200)

            paths = [r[1] for r in received]
            self.assertEqual(
                paths,
                [
                    "/api/bots/ops/outbound",
                    "/api/bots/ops/cards",
                    "/api/cards/card_1/respond",
                    "/api/bots/ops/tasks",
                    "/api/bots/ops/interrupt",
                    "/api/wakeups/wake_1/fire",
                ],
            )
            self.assertTrue(all(r[2] == "Bearer tok-1" for r in received))
        finally:
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    unittest.main()
