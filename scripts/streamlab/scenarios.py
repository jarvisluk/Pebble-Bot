"""Scenario registry (ST-01..ST-10) and verified Hub HTTP API driver."""

from __future__ import annotations

import json
import urllib.error
import urllib.parse
import urllib.request
from typing import Any

try:
    from .contracts import DEFAULT_FORBIDDEN_PATTERNS, ScenarioSpec
except ImportError:
    import sys as _sys
    from pathlib import Path as _Path
    _dir = str(_Path(__file__).resolve().parent)
    if _dir not in _sys.path:
        _sys.path.insert(0, _dir)
    from contracts import DEFAULT_FORBIDDEN_PATTERNS, ScenarioSpec

SCENARIO_REGISTRY: dict[str, ScenarioSpec] = {
    "ST-01": ScenarioSpec(
        id="ST-01",
        title="标准多轮流式与落库零跳变",
        description="16 spaced chunks carrying a unique marker followed immediately by end_turn to assert zero duplicate or blank handoff frames.",
        acp_scenario="HANDOFF_DOUBLE_CHECK",
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("handoff", "correctness", "smoke"),
    ),
    "ST-02": ScenarioSpec(
        id="ST-02",
        title="NO_REPLY 逐字滴流静默拦截",
        description="Character-by-character drip of NO_REPLY (and bold variant) targeting noReplyStreamFilter.",
        acp_scenario="NO_REPLY_DRIP",
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("silence", "filter", "correctness"),
    ),
    "ST-03": ScenarioSpec(
        id="ST-03",
        title="纯工具态→空块→短正文切换",
        description="Tool call (pending->completed), whitespace-only chunks, pause, then short prose to catch empty prose bubbles.",
        acp_scenario="EMPTY_PROSE_TRANSITION",
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("tool", "transition", "edge-case"),
    ),
    "ST-04": ScenarioSpec(
        id="ST-04",
        title="活跃卡片/子代理 + 中途发新消息防跳位",
        description="Inject interactive card via POST /api/bots/{id}/cards during tall overflow stream and assert scroll anchor stability.",
        acp_scenario="TALL_OVERFLOW",
        requires_hub_api=True,
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("card", "anchor", "hub-api"),
    ),
    "ST-05": ScenarioSpec(
        id="ST-05",
        title="主线程忙碌期触发任务回执唤醒",
        description="Spawn background task via POST /api/bots/{id}/tasks while primary thread is busy streaming SLOW_STREAM.",
        acp_scenario="SLOW_STREAM",
        requires_hub_api=True,
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("task", "wakeup", "hub-api"),
    ),
    "ST-06": ScenarioSpec(
        id="ST-06",
        title="中途 send_message + 工具/卡片 + 最终普通文本",
        description="Trigger POST /api/bots/{id}/outbound mid-stream alongside MULTI_SEGMENT tools and final plain text.",
        acp_scenario="MULTI_SEGMENT",
        requires_hub_api=True,
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("outbound", "multi-segment", "hub-api"),
    ),
    "ST-07": ScenarioSpec(
        id="ST-07",
        title="Bootstrap 延迟 + 在途 SSE 并发注入 + 断网重连",
        description="FaultProxy freeze/sever during SLOW_STREAM to validate SSE reconnect and in-flight buffer convergence.",
        acp_scenario="SLOW_STREAM",
        requires_fault_proxy=True,
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("sse", "reconnect", "fault-proxy"),
    ),
    "ST-08": ScenarioSpec(
        id="ST-08",
        title="40 工具爆发 + 长历史 + 高频突发流压测",
        description="High-frequency 60/120Hz frame pacing stress using HEAVY_BURST_120HZ (paired with STRESS_BURST40 for 40-tool bursts).",
        acp_scenario="HEAVY_BURST_120HZ",
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("perf", "120hz", "stress"),
        notes="Companion ACP fixture: STRESS_BURST40",
    ),
    "ST-09": ScenarioSpec(
        id="ST-09",
        title="跨端 Fan-Out 同会话并发同步一致性",
        description="Long thought (>=12 lines), 3 parallel tool calls, and closing summary verifying multi-client convergence.",
        acp_scenario="THINK_TOOL_COLLAPSE",
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("fan-out", "sync", "collapse"),
    ),
    "ST-10": ScenarioSpec(
        id="ST-10",
        title="内部协调器回执兜底与禁词扫描",
        description="Unclosed fenced code block across 8 chunks plus line-by-line Markdown table with strict forbidden-pattern scan.",
        acp_scenario="CODE_TABLE_REFLOW",
        forbidden_patterns=DEFAULT_FORBIDDEN_PATTERNS,
        tags=("markdown", "forbidden-scan", "correctness"),
    ),
}


def list_scenarios() -> list[ScenarioSpec]:
    return [SCENARIO_REGISTRY[k] for k in sorted(SCENARIO_REGISTRY.keys())]


def get_scenario(scenario_id: str) -> ScenarioSpec:
    key = scenario_id.strip().upper()
    if key not in SCENARIO_REGISTRY:
        raise KeyError(f"unknown scenario id: {scenario_id!r}")
    return SCENARIO_REGISTRY[key]


class HubScenarioDriver:
    """Thin stdlib HTTP client for verified Pebble Hub scenario-injection APIs."""

    def __init__(self, base_url: str, token: str = "", timeout_sec: float = 10.0) -> None:
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.timeout_sec = timeout_sec

    def _request_json(
        self,
        method: str,
        path: str,
        payload: dict[str, Any] | None = None,
    ) -> tuple[int, Any]:
        url = f"{self.base_url}{path}"
        data = None
        headers = {"Accept": "application/json"}
        if self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        if payload is not None:
            data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"

        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout_sec) as resp:
                raw = resp.read().decode("utf-8", errors="replace")
                return resp.status, json.loads(raw) if raw else {}
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", errors="replace")
            try:
                body = json.loads(raw) if raw else {}
            except json.JSONDecodeError:
                body = {"raw": raw}
            return exc.code, body

    def post_outbound(
        self,
        bot_id: str,
        text: str,
        images: list[dict[str, Any]] | None = None,
        files: list[dict[str, Any]] | None = None,
    ) -> tuple[int, Any]:
        escaped = urllib.parse.quote(bot_id, safe="")
        payload: dict[str, Any] = {"text": text}
        if images:
            payload["images"] = images
        if files:
            payload["files"] = files
        return self._request_json("POST", f"/api/bots/{escaped}/outbound", payload)

    def create_card(
        self,
        bot_id: str,
        title: str,
        kind: str = "confirm",
        extra: dict[str, Any] | None = None,
    ) -> tuple[int, Any]:
        escaped = urllib.parse.quote(bot_id, safe="")
        payload: dict[str, Any] = {"kind": kind, "title": title}
        if extra:
            payload.update(extra)
        return self._request_json("POST", f"/api/bots/{escaped}/cards", payload)

    def respond_card(
        self,
        card_id: str,
        action_id: str = "",
        payload_extra: dict[str, Any] | None = None,
    ) -> tuple[int, Any]:
        escaped = urllib.parse.quote(card_id, safe="")
        payload: dict[str, Any] = {}
        if action_id:
            payload["actionId"] = action_id
        if payload_extra:
            payload.update(payload_extra)
        return self._request_json("POST", f"/api/cards/{escaped}/respond", payload)

    def spawn_task(
        self,
        bot_id: str,
        prompt: str,
        title: str = "",
        delivery: str = "silent",
        extra: dict[str, Any] | None = None,
    ) -> tuple[int, Any]:
        escaped = urllib.parse.quote(bot_id, safe="")
        payload: dict[str, Any] = {"prompt": prompt, "delivery": delivery}
        if title:
            payload["title"] = title
        if extra:
            payload.update(extra)
        return self._request_json("POST", f"/api/bots/{escaped}/tasks", payload)

    def interrupt_bot(self, bot_id: str) -> tuple[int, Any]:
        escaped = urllib.parse.quote(bot_id, safe="")
        return self._request_json("POST", f"/api/bots/{escaped}/interrupt", None)

    def fire_wakeup(self, wakeup_id: str) -> tuple[int, Any]:
        escaped = urllib.parse.quote(wakeup_id, safe="")
        return self._request_json("POST", f"/api/wakeups/{escaped}/fire", None)
