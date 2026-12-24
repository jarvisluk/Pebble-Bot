#!/usr/bin/env python3
"""Deterministic Multi-Scenario ACP 2.0 Streaming Agent for Web Chat Round-Trip E2E.

Speaks line-delimited JSON-RPC 2.0 over stdin/stdout:
  - initialize
  - session/new
  - session/load
  - session/prompt
  - session/cancel

Recognizes scenario tags inside user prompt text:
  - [SCENARIO:NORMAL]
  - [SCENARIO:MULTI_SEGMENT]
  - [SCENARIO:BURST_STALL]
  - [SCENARIO:TALL_OVERFLOW]
  - [SCENARIO:SLOW_STREAM]
  - [SCENARIO:LONG_SLOW_STREAM]
  - [SCENARIO:STRESS_STREAM]
  - [SCENARIO:STRESS_BURST40]
  - [SCENARIO:NO_REPLY_DRIP]
  - [SCENARIO:NO_REPLY_DRIP_BOLD]
  - [SCENARIO:EMPTY_PROSE_TRANSITION]
  - [SCENARIO:THINK_TOOL_COLLAPSE]
  - [SCENARIO:CODE_TABLE_REFLOW]
  - [SCENARIO:HANDOFF_DOUBLE_CHECK]
  - [SCENARIO:CANCEL_MID_STREAM]
  - [SCENARIO:HEAVY_BURST_120HZ]
"""

from __future__ import annotations

import json
import re
import sys
import threading
import time
from typing import Any

SCENARIO_RE = re.compile(r"\[SCENARIO:([A-Z0-9_]+)\]")
SANITIZE_RE = re.compile(r"[^a-zA-Z0-9_\u4e00-\u9fff-]+")


class MockStreamAgent:
    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._sessions: dict[str, dict[str, Any]] = {}
        self._next_session_num = 1

    def _send(self, payload: dict[str, Any]) -> None:
        line = json.dumps(payload, ensure_ascii=False)
        with self._lock:
            sys.stdout.write(line + "\n")
            sys.stdout.flush()

    def _emit_thought(self, session_id: str, text: str) -> None:
        self._send(
            {
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": session_id,
                    "update": {
                        "sessionUpdate": "agent_thought_chunk",
                        "content": {"type": "text", "text": text},
                    },
                },
            }
        )

    def _emit_message(self, session_id: str, text: str) -> None:
        self._send(
            {
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": session_id,
                    "update": {
                        "sessionUpdate": "agent_message_chunk",
                        "content": {"type": "text", "text": text},
                    },
                },
            }
        )

    def _emit_tool(
        self,
        session_id: str,
        tool_call_id: str,
        title: str,
        status: str,
        kind: str = "read",
        force_create: bool = False,
    ) -> None:
        update_kind = "tool_call" if (force_create or status == "in_progress") else "tool_call_update"
        self._send(
            {
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": session_id,
                    "update": {
                        "sessionUpdate": update_kind,
                        "toolCallId": tool_call_id,
                        "title": title,
                        "kind": kind,
                        "status": status,
                    },
                },
            }
        )

    def _extract_prompt_text(self, params: dict[str, Any]) -> str:
        prompt = params.get("prompt")
        if isinstance(prompt, str):
            return prompt
        if isinstance(prompt, list):
            parts: list[str] = []
            for block in prompt:
                if isinstance(block, dict):
                    if block.get("type") == "text" and isinstance(block.get("text"), str):
                        parts.append(block["text"])
                elif isinstance(block, str):
                    parts.append(block)
            return "\n".join(parts)
        return ""

    def _sanitize_prefix(self, text: str, max_len: int = 24) -> str:
        stripped = SCENARIO_RE.sub("", text).strip()
        cleaned = SANITIZE_RE.sub("_", stripped).strip("_")
        if not cleaned:
            return "empty"
        return cleaned[:max_len]

    def _sleep_cancelable(self, session_state: dict[str, Any], duration_sec: float) -> bool:
        end = time.monotonic() + max(0.0, duration_sec)
        while time.monotonic() < end:
            if session_state.get("cancelled"):
                return True
            remaining = end - time.monotonic()
            time.sleep(min(0.015, max(0.0, remaining)))
        return bool(session_state.get("cancelled"))

    def _run_normal(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        thoughts = [
            "分析用户请求并确认当前上下文。",
            "检查消息列表与流式渲染路径。",
            "验证 LiveTurnCard 到落库消息的切换边界。",
            "准备输出双语 Markdown 测试结果。",
        ]
        for th in thoughts:
            self._emit_thought(session_id, th + "\n")
            if self._sleep_cancelable(session_state, 0.035):
                return

        tc_id = f"tc-{turn}-normal-1"
        self._emit_tool(session_id, tc_id, "read_file", "in_progress", "read")
        if self._sleep_cancelable(session_state, 0.05):
            return
        self._emit_tool(session_id, tc_id, "read_file", "completed", "read")

        chunks = [
            (f"[TURN_{turn}_ECHO:{echo}] ", 0.022),
            ("已完成第 ", 0.020),
            (f"{turn} 轮", 0.024),
            ("端到端检查，", 0.030),
            ("关键结论如下：\n\n", 0.038),
            ("- `LiveTurnCard` ", 0.024),
            ("与落库消息", 0.020),
            ("交接期间保持", 0.028),
            ("零重复渲染；\n", 0.035),
            ("- Scroll anchor ", 0.022),
            ("stays stable ", 0.018),
            ("when new chunks arrive;\n", 0.032),
            ("- Composer height ", 0.020),
            ("resets cleanly ", 0.025),
            ("after pressing Enter.\n\n", 0.042),
            ("```ts\n", 0.026),
            ("export function verifyTurn(", 0.020),
            (f"turn = {turn}", 0.018),
            (") {\n", 0.024),
            ("  return { ok: true, ", 0.022),
            ("turn, ", 0.020),
            ("smooth: true };\n", 0.030),
            ("}\n```\n\n", 0.045),
            ("Status: ready for the next round-trip turn.", 0.035),
        ]
        for text, delay in chunks:
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, delay):
                return

    def _run_multi_segment(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        self._emit_thought(session_id, "规划多段流式输出与工具调用交错场景。\n")
        if self._sleep_cancelable(session_state, 0.04):
            return

        seg1 = [
            f"[TURN_{turn}_ECHO:{echo}] ",
            "第一段说明：",
            "正在核对多段 `segmentSeq` ",
            "在工具调用前后的切分表现。\n",
        ]
        for part in seg1:
            self._emit_message(session_id, part)
            if self._sleep_cancelable(session_state, 0.03):
                return

        tc1 = f"tc-{turn}-seg-1"
        self._emit_tool(session_id, tc1, "read_file", "in_progress", "read")
        if self._sleep_cancelable(session_state, 0.055):
            return
        self._emit_tool(session_id, tc1, "read_file", "completed", "read")

        seg2 = [
            "\n\n| 指标 | 目标阈值 | 状态 |\n",
            "|---|---|---|\n",
            "| Header Clipping | 0px | Pass |\n",
            "| Composer Occlusion | <=6px | Pass |\n",
            "| Horizontal Overflow | 0px | Pass |\n",
        ]
        for part in seg2:
            self._emit_message(session_id, part)
            if self._sleep_cancelable(session_state, 0.032):
                return

        tc2 = f"tc-{turn}-seg-2"
        self._emit_tool(session_id, tc2, "search_files", "in_progress", "search")
        if self._sleep_cancelable(session_state, 0.055):
            return
        self._emit_tool(session_id, tc2, "search_files", "completed", "search")

        seg3 = [
            "\n\n第三段结论：",
            "所有分段已完成合并检查。\n\n",
            "```json\n",
            f'{{"turn": {turn}, "segments": 3, "tools": 2, "status": "ok"}}\n',
            "```\n",
        ]
        for part in seg3:
            self._emit_message(session_id, part)
            if self._sleep_cancelable(session_state, 0.028):
                return

    def _run_burst_stall(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        self._emit_thought(session_id, "模拟突发网络抖动与大块文本瞬时回吐。\n")
        if self._sleep_cancelable(session_state, 0.03):
            return

        for text in (f"[TURN_{turn}_ECHO:{echo}] ", "突发流量测试启动：", "准备注入 stall...\n\n"):
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.02):
                return

        if self._sleep_cancelable(session_state, 0.24):
            return

        micro_chunks = [
            "Micro-1 ", "micro-2 ", "micro-3 ", "micro-4 ",
            "微块五 ", "微块六 ", "微块七 ", "微块八 ",
            "burst-A ", "burst-B ", "burst-C ", "burst-D ",
            "burst-E ", "burst-F.\n\n",
        ]
        for text in micro_chunks:
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.003):
                return

        big_burst = (
            "### Adaptive Drip Stress Payload\n\n"
            "When a backend or proxy flushes a large buffer at once, `useStreamDrip` must smooth "
            "the reveal across multiple `requestAnimationFrame` ticks rather than snapping the "
            "entire wall of text onto the screen in a single frame. "
            "当服务端一次性返回较长段落时，前端自适应节流器需要按帧平稳吐出文字，避免高度突变和主线程掉帧。"
            "Checking code block formatting: `const smoothed = advanceDripText(cur, target, dt, carry, opts);` "
            "and confirming **monotonic length** with zero regressions.\n\n"
        )
        self._emit_message(session_id, big_burst)

        if self._sleep_cancelable(session_state, 0.18):
            return

        tail_chunks = [
            "尾部收束 1：",
            "已渡过二次停顿。\n",
            "Tail check 2: ",
            "frame pacing verified.\n",
            "Tail check 3: ",
            "drip catch-up complete.",
        ]
        for text in tail_chunks:
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.03):
                return

    def _run_tall_overflow(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        self._emit_thought(session_id, "生成超视口长回复以测试滚动跟随与底部留白。\n")
        if self._sleep_cancelable(session_state, 0.03):
            return

        self._emit_message(session_id, f"[TURN_{turn}_ECHO:{echo}] \n\n### Tall Overflow Viewport Check\n\n")
        if self._sleep_cancelable(session_state, 0.03):
            return

        for i in range(1, 29):
            line = (
                f"{i}. 第 {i:02d} 行结构化内容：验证长消息流式回吐期间顶部不裁切、"
                f"底部不被输入框遮挡，且行间距稳定 (row-{i:02d}).\n"
            )
            self._emit_message(session_id, line)
            if self._sleep_cancelable(session_state, 0.032):
                return

        self._emit_message(session_id, "\n```bash\n")
        for i in range(1, 11):
            self._emit_message(session_id, f"echo 'overflow-check-line-{i:02d} ok'\n")
            if self._sleep_cancelable(session_state, 0.03):
                return
        self._emit_message(session_id, "```\n\nFinal tall overflow marker: COMPLETE.\n")

    def _run_slow_stream(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        self._emit_thought(session_id, "开始慢速稳定流式输出，便于并发打字与上滑锚点测试。\n")
        if self._sleep_cancelable(session_state, 0.04):
            return

        self._emit_message(session_id, f"[TURN_{turn}_ECHO:{echo}] ")
        if self._sleep_cancelable(session_state, 0.04):
            return

        for i in range(1, 41):
            chunk = f"第 {i:02d} 段慢速流式文字 (chunk-{i:02d}) — 持续渲染中，检查草稿保护与滚动锚点。\n"
            self._emit_message(session_id, chunk)
            if self._sleep_cancelable(session_state, 0.045):
                return

    def _run_long_slow_stream(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        self._emit_thought(session_id, "开始长周期稳定流式输出，覆盖 300 条长历史虚拟列表滚动与并发打字窗口。\n")
        if self._sleep_cancelable(session_state, 0.04):
            return

        self._emit_message(session_id, f"[TURN_{turn}_ECHO:{echo}] ### Long History Concurrent Stream\n\n")
        if self._sleep_cancelable(session_state, 0.04):
            return

        for i in range(1, 76):
            chunk = f"- 第 {i:02d} 段长历史并发流式输出 (`hist-chunk-{i:02d}`) — 验证虚拟窗口锚点锁定与输入框零掉字。\n"
            self._emit_message(session_id, chunk)
            if self._sleep_cancelable(session_state, 0.05):
                return

    def _run_stress_stream(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        self._emit_thought(session_id, f"执行高频压力回合 {turn}：富文本、代码、表格与工具交错。\n")
        if self._sleep_cancelable(session_state, 0.015):
            return

        tc_id = f"tc-{turn}-stress-1"
        self._emit_tool(session_id, tc_id, "read_file", "in_progress", "read")
        if self._sleep_cancelable(session_state, 0.015):
            return
        self._emit_tool(session_id, tc_id, "read_file", "completed", "read")

        chunks = [
            f"[TURN_{turn}_ECHO:{echo}] **Turn {turn} Stress Report**\n\n",
            "| 指标 | 数值 | 状态 |\n|---|---:|---|\n",
            f"| Turn | #{turn} | OK |\n| Tools | 2 | OK |\n\n",
            f"中文混排与行内公式 $\\alpha_{turn} + \\beta = {turn * 2}$ 测试 ✨\n\n",
            f"```ts\nexport const turn{turn} = {{ ok: true, seq: {turn} }};\n```\n",
        ]
        for text in chunks:
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.015):
                return

    def _run_stress_burst40(self, session_id: str, session_state: dict[str, Any], turn: int, echo: str) -> None:
        self._emit_thought(session_id, "开始 40 工具爆发 + 多块富 Markdown 流式压测。\n")
        if self._sleep_cancelable(session_state, 0.02):
            return

        self._emit_message(session_id, f"[TURN_{turn}_ECHO:{echo}] ### 40-Tool Burst Stress Start\n\n")
        for i in range(1, 41):
            tc_id = f"tc-{turn}-burst-{i}"
            tool_name = "read_file" if i % 3 == 0 else ("search_files" if i % 3 == 1 else "bash")
            kind = "read" if i % 3 == 0 else ("search" if i % 3 == 1 else "execute")
            self._emit_tool(session_id, tc_id, f"{tool_name} step-{i}", "in_progress", kind)
            self._emit_tool(session_id, tc_id, f"{tool_name} step-{i}", "completed", kind)
            if i % 10 == 0:
                self._emit_message(
                    session_id,
                    f"- Batch {i // 10}/4 completed: **10 tools** verified (`status: ok`) 中文进度同步。\n",
                )
            if self._sleep_cancelable(session_state, 0.008):
                return

        md_tail = [
            "\n| Stage | Tools | Result | Notes |\n|---|---:|:---:|---|\n",
            "| Burst-1 | 10 | Pass | Coalesced cleanly |\n",
            "| Burst-2 | 10 | Pass | Timeline monotonic |\n",
            "| Burst-3 | 10 | Pass | Chips aggregated |\n",
            "| Burst-4 | 10 | Pass | Handoff ready |\n\n",
            "```go\nfunc verifyBurst(n int) bool {\n    return n == 40\n}\n```\n\n",
            "```json\n{\"burstTools\": 40, \"richMarkdown\": true, \"status\": \"pass\"}\n```\n\n",
            "结论：40 个工具调用与多段 Markdown/表格/代码块已完成流式输出 🚀。\n",
        ]
        for text in md_tail:
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.02):
                return

    def _run_no_reply_drip(
        self,
        session_id: str,
        session_state: dict[str, Any],
        prompt_text: str,
        force_bold: bool = False,
    ) -> None:
        use_bold = force_bold or ("VARIANT:BOLD" in prompt_text) or ("VARIANT:2" in prompt_text)
        payload = "**NO_REPLY**\n" if use_bold else "NO_REPLY"
        for ch in payload:
            self._emit_message(session_id, ch)
            if self._sleep_cancelable(session_state, 0.018):
                return

    def _run_empty_prose_transition(
        self, session_id: str, session_state: dict[str, Any], turn: int, echo: str
    ) -> None:
        tc_id = f"tc-{turn}-empty-prose-1"
        self._emit_tool(session_id, tc_id, "read_file", "pending", "read", force_create=True)
        if self._sleep_cancelable(session_state, 0.045):
            return
        self._emit_tool(session_id, tc_id, "read_file", "completed", "read")
        if self._sleep_cancelable(session_state, 0.025):
            return

        for ws_chunk in (" ", "\n", "  "):
            self._emit_message(session_id, ws_chunk)
            if self._sleep_cancelable(session_state, 0.02):
                return

        if self._sleep_cancelable(session_state, 0.12):
            return

        for text in (f"[TURN_{turn}_ECHO:{echo}] ", "工具已完成，", "短正文恢复。"):
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.025):
                return

    def _run_think_tool_collapse(
        self, session_id: str, session_state: dict[str, Any], turn: int, echo: str
    ) -> None:
        for i in range(1, 13):
            self._emit_thought(
                session_id,
                f"思考步骤 {i:02d}/12：梳理跨端流式状态机与工具折叠边界条件。\n",
            )
            if self._sleep_cancelable(session_state, 0.015):
                return

        parallel_tools = [
            (f"tc-{turn}-par-1", "read_file", "read"),
            (f"tc-{turn}-par-2", "search_files", "search"),
            (f"tc-{turn}-par-3", "bash", "execute"),
        ]
        for tc_id, title, kind in parallel_tools:
            self._emit_tool(session_id, tc_id, title, "in_progress", kind)
        if self._sleep_cancelable(session_state, 0.06):
            return
        for tc_id, title, kind in parallel_tools:
            self._emit_tool(session_id, tc_id, title, "completed", kind)
            if self._sleep_cancelable(session_state, 0.015):
                return

        body_chunks = [
            f"[TURN_{turn}_ECHO:{echo}] ",
            "### 并行工具执行汇总\n\n",
            "3 个并行工具已全部完成，",
            "思考过程与工具时间线应平稳收尾折叠。\n\n",
            "- `read_file`: ok\n",
            "- `search_files`: ok\n",
            "- `bash`: ok\n\n",
            "收尾完成。",
        ]
        for text in body_chunks:
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.022):
                return

    def _run_code_table_reflow(
        self, session_id: str, session_state: dict[str, Any], turn: int, echo: str
    ) -> None:
        code_chunks = [
            f"[TURN_{turn}_ECHO:{echo}] ",
            "### 代码块与表格重排测试\n\n```ts\n",
            "export interface StreamSample {\n",
            "  scenario: string;\n",
            "  frameDeltaMs: number;\n",
            "  liveChars: number;\n",
            "}\n",
            "export function isSmooth(ms: number): boolean {\n",
            "  return ms <= 16.67;\n",
            "}\n```\n\n",
        ]
        for text in code_chunks:
            self._emit_message(session_id, text)
            if self._sleep_cancelable(session_state, 0.025):
                return

        table_rows = [
            "| Scenario | Metric | Target | Status |\n",
            "|---|---|---:|:---:|\n",
            "| CODE_TABLE_REFLOW | Open Fence Chunks | 8 | Pass |\n",
            "| CODE_TABLE_REFLOW | Table Rows | 4 | Pass |\n",
            "| CODE_TABLE_REFLOW | Horizontal Overflow | 0px | Pass |\n",
            "| CODE_TABLE_REFLOW | Forbidden Leakage | 0 | Pass |\n\n",
            "代码围栏与表格均已闭合。",
        ]
        for row in table_rows:
            self._emit_message(session_id, row)
            if self._sleep_cancelable(session_state, 0.025):
                return

    def _run_handoff_double_check(
        self, session_id: str, session_state: dict[str, Any], turn: int, echo: str
    ) -> None:
        marker = f"HANDOFF_MARKER_T{turn}_{echo}"
        for i in range(1, 17):
            chunk = f"[{marker}#{i:02d}] chunk-{i:02d} "
            if i == 1:
                chunk = f"[TURN_{turn}_ECHO:{echo}] {chunk}"
            if i % 4 == 0:
                chunk += "\n"
            self._emit_message(session_id, chunk)
            if self._sleep_cancelable(session_state, 0.02):
                return

    def _run_cancel_mid_stream(
        self, session_id: str, session_state: dict[str, Any], turn: int, echo: str
    ) -> None:
        self._emit_message(session_id, f"[TURN_{turn}_ECHO:{echo}] ")
        for i in range(1, 61):
            if session_state.get("cancelled"):
                return
            self._emit_message(session_id, f"cancel-chunk-{i:02d} ")
            if i % 6 == 0:
                self._emit_message(session_id, "\n")
            if self._sleep_cancelable(session_state, 0.04):
                return

    def _run_heavy_burst_120hz(
        self, session_id: str, session_state: dict[str, Any], turn: int, echo: str
    ) -> None:
        self._emit_message(session_id, f"[TURN_{turn}_ECHO:{echo}] ")
        micro_template = "hz120-m{:03d} "
        for i in range(1, 61):
            self._emit_message(session_id, micro_template.format(i))
            if self._sleep_cancelable(session_state, 0.004):
                return

        big_block_1 = ("BIG1-" + "streaming_frame_pacing_check_120hz_" * 20)[:600] + "\n\n"
        self._emit_message(session_id, big_block_1)

        if self._sleep_cancelable(session_state, 0.25):
            return

        for i in range(61, 121):
            self._emit_message(session_id, micro_template.format(i))
            if self._sleep_cancelable(session_state, 0.004):
                return

        big_block_2 = ("BIG2-" + "adaptive_drip_catchup_and_handoff_" * 20)[:600] + "\n"
        self._emit_message(session_id, big_block_2)

    def _handle_prompt(self, req_id: Any, params: dict[str, Any]) -> None:
        session_id = str(params.get("sessionId") or "")
        with self._lock:
            state = self._sessions.setdefault(session_id, {"turn": 0, "cancelled": False})
            state["turn"] = int(state.get("turn", 0)) + 1
            state["cancelled"] = False
            turn_num = state["turn"]

        prompt_text = self._extract_prompt_text(params)
        match = SCENARIO_RE.search(prompt_text)
        scenario = match.group(1) if match else "NORMAL"
        echo = self._sanitize_prefix(prompt_text)

        if scenario == "MULTI_SEGMENT":
            self._run_multi_segment(session_id, state, turn_num, echo)
        elif scenario == "BURST_STALL":
            self._run_burst_stall(session_id, state, turn_num, echo)
        elif scenario == "TALL_OVERFLOW":
            self._run_tall_overflow(session_id, state, turn_num, echo)
        elif scenario == "SLOW_STREAM":
            self._run_slow_stream(session_id, state, turn_num, echo)
        elif scenario == "LONG_SLOW_STREAM":
            self._run_long_slow_stream(session_id, state, turn_num, echo)
        elif scenario == "STRESS_STREAM":
            self._run_stress_stream(session_id, state, turn_num, echo)
        elif scenario == "STRESS_BURST40":
            self._run_stress_burst40(session_id, state, turn_num, echo)
        elif scenario == "NO_REPLY_DRIP":
            self._run_no_reply_drip(session_id, state, prompt_text, force_bold=False)
        elif scenario == "NO_REPLY_DRIP_BOLD":
            self._run_no_reply_drip(session_id, state, prompt_text, force_bold=True)
        elif scenario == "EMPTY_PROSE_TRANSITION":
            self._run_empty_prose_transition(session_id, state, turn_num, echo)
        elif scenario == "THINK_TOOL_COLLAPSE":
            self._run_think_tool_collapse(session_id, state, turn_num, echo)
        elif scenario == "CODE_TABLE_REFLOW":
            self._run_code_table_reflow(session_id, state, turn_num, echo)
        elif scenario == "HANDOFF_DOUBLE_CHECK":
            self._run_handoff_double_check(session_id, state, turn_num, echo)
        elif scenario == "CANCEL_MID_STREAM":
            self._run_cancel_mid_stream(session_id, state, turn_num, echo)
        elif scenario == "HEAVY_BURST_120HZ":
            self._run_heavy_burst_120hz(session_id, state, turn_num, echo)
        else:
            self._run_normal(session_id, state, turn_num, echo)

        stop_reason = "cancelled" if state.get("cancelled") else "end_turn"
        self._send(
            {
                "jsonrpc": "2.0",
                "id": req_id,
                "result": {"stopReason": stop_reason},
            }
        )

    def serve(self) -> None:
        for raw_line in sys.stdin:
            line = raw_line.strip()
            if not line:
                continue
            try:
                msg = json.loads(line)
            except json.JSONDecodeError:
                continue
            if not isinstance(msg, dict):
                continue

            method = msg.get("method")
            req_id = msg.get("id")
            params = msg.get("params") if isinstance(msg.get("params"), dict) else {}

            if method == "initialize":
                self._send(
                    {
                        "jsonrpc": "2.0",
                        "id": req_id,
                        "result": {"protocolVersion": 1},
                    }
                )
            elif method == "session/new":
                with self._lock:
                    session_id = f"mock-ses-{self._next_session_num}"
                    self._next_session_num += 1
                    self._sessions[session_id] = {"turn": 0, "cancelled": False}
                self._send(
                    {
                        "jsonrpc": "2.0",
                        "id": req_id,
                        "result": {"sessionId": session_id},
                    }
                )
            elif method == "session/load":
                session_id = str(params.get("sessionId") or f"mock-ses-{self._next_session_num}")
                with self._lock:
                    if session_id not in self._sessions:
                        self._sessions[session_id] = {"turn": 0, "cancelled": False}
                self._send(
                    {
                        "jsonrpc": "2.0",
                        "id": req_id,
                        "result": {"sessionId": session_id},
                    }
                )
            elif method == "session/cancel":
                session_id = str(params.get("sessionId") or "")
                with self._lock:
                    if session_id in self._sessions:
                        self._sessions[session_id]["cancelled"] = True
                if req_id is not None:
                    self._send({"jsonrpc": "2.0", "id": req_id, "result": {}})
            elif method == "session/prompt":
                t = threading.Thread(
                    target=self._handle_prompt,
                    args=(req_id, params),
                    daemon=True,
                )
                t.start()
            elif req_id is not None:
                self._send({"jsonrpc": "2.0", "id": req_id, "result": {}})


if __name__ == "__main__":
    MockStreamAgent().serve()
