#!/usr/bin/env python3
"""
Real operational macOS Pebble.app multi-turn chat round-trip E2E runner.

Tests the full "send message -> AI streaming -> commit/persist -> send again"
lifecycle against an isolated loopback `pebble serve` sandbox with an embedded
deterministic ACP 2.0 streaming responder (zero API keys, never touches port
3789, never touches resident /Applications/Pebble.app or UserDefaults).

Usage:
  python3 scripts/apple-chat-roundtrip-e2e.py --self-test
  python3 scripts/apple-chat-roundtrip-e2e.py --app bin/Pebble.app --bin bin/pebble --out-dir /tmp/pebble-apple-roundtrip-report
"""
from __future__ import annotations

import argparse
import json
import os
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

FORBIDDEN_PORT = 3789
DEFAULT_BOT_ID = "roundtrip-bot"
DEFAULT_HARNESS_ID = "roundtrip-acp"

ACP_RESPONDER_SOURCE = r'''#!/usr/bin/env python3
"""Deterministic ACP 2.0 streaming responder for isolated E2E tests."""
import json
import sys
import time

def emit(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
    sys.stdout.flush()

def main():
    turn = 0
    session_id = "rt-acp-session-1"
    for raw in sys.stdin:
        raw = raw.strip()
        if not raw:
            continue
        try:
            msg = json.loads(raw)
        except Exception:
            continue
        method = msg.get("method", "")
        mid = msg.get("id")
        if method == "initialize":
            emit({
                "jsonrpc": "2.0",
                "id": mid,
                "result": {
                    "protocolVersion": 1,
                    "agentCapabilities": {"loadSession": True},
                    "agentInfo": {"name": "roundtrip-acp", "version": "1.0.0"},
                },
            })
        elif method in ("session/new", "session/load", "session/resume"):
            params = msg.get("params") or {}
            sid = params.get("sessionId") or session_id
            session_id = sid
            emit({
                "jsonrpc": "2.0",
                "id": mid,
                "result": {
                    "sessionId": sid,
                    "modes": {
                        "currentModeId": "default",
                        "availableModes": [{"id": "default"}],
                    },
                },
            })
        elif method == "session/prompt":
            turn += 1
            emit({
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": session_id,
                    "update": {
                        "sessionUpdate": "agent_thought_chunk",
                        "content": {"type": "text", "text": f"Analyzing round-trip turn {turn}..."},
                    },
                },
            })
            time.sleep(0.06)
            emit({
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": session_id,
                    "update": {
                        "sessionUpdate": "tool_call",
                        "toolCallId": f"tc-{turn}",
                        "kind": "read",
                        "title": "read_file",
                        "status": "in_progress",
                    },
                },
            })
            time.sleep(0.08)
            emit({
                "jsonrpc": "2.0",
                "method": "session/update",
                "params": {
                    "sessionId": session_id,
                    "update": {
                        "sessionUpdate": "tool_call_update",
                        "toolCallId": f"tc-{turn}",
                        "title": "read_file",
                        "status": "completed",
                    },
                },
            })
            if turn == 1:
                chunks = [
                    "第一轮流式回复开始：",
                    "Round 1 streaming check ",
                    "in progress with smooth ",
                    "incremental pacing. ",
                    "正在校验布局稳定性 ",
                    "与滚动锚点锁定 ",
                    "and zero upward jump ",
                    "during live-to-persisted ",
                    "handoff! 🚀\n",
                    "Status: TURN_1_COMPLETE.",
                ]
            else:
                chunks = [
                    "第二轮流式回复开始：",
                    "Round 2 follow-up ",
                    "confirmed immediately ",
                    "after Turn 1 persisted. ",
                    "确认多轮切换顺畅 ",
                    "无重复气泡或闪烁 ",
                    "and composer stays clean.\n",
                    "Status: TURN_2_COMPLETE.",
                ]
            for ch in chunks:
                emit({
                    "jsonrpc": "2.0",
                    "method": "session/update",
                    "params": {
                        "sessionId": session_id,
                        "update": {
                            "sessionUpdate": "agent_message_chunk",
                            "messageId": f"msg-rt-{turn}",
                            "content": {"type": "text", "text": ch},
                        },
                    },
                })
                time.sleep(0.11)
            emit({
                "jsonrpc": "2.0",
                "id": mid,
                "result": {"stopReason": "end_turn"},
            })
        elif mid is not None:
            emit({"jsonrpc": "2.0", "id": mid, "result": {}})

if __name__ == "__main__":
    main()
'''


def allocate_free_port(host: str = "127.0.0.1") -> int:
    for _ in range(32):
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.bind((host, 0))
            port = int(s.getsockname()[1])
        if port != FORBIDDEN_PORT and 1024 <= port <= 65535:
            return port
    raise RuntimeError("failed to allocate free non-3789 loopback port")


def build_sandbox_config(port: int, token: str, sandbox_dir: Path, acp_script: Path) -> dict[str, Any]:
    if port == FORBIDDEN_PORT or not (1 <= port <= 65535):
        raise ValueError(f"invalid port {port}: must never be {FORBIDDEN_PORT}")
    ws_dir = sandbox_dir / "workspaces" / DEFAULT_BOT_ID
    return {
        "http": {
            "enabled": True,
            "host": "127.0.0.1",
            "port": port,
            "apiToken": token,
        },
        "customHarnesses": [
            {
                "id": DEFAULT_HARNESS_ID,
                "label": "Roundtrip ACP",
                "command": sys.executable,
                "args": [str(acp_script)],
                "defaultModels": ["roundtrip-model"],
                "summary": "Deterministic local ACP 2.0 streaming harness for E2E tests",
            }
        ],
        "bots": [
            {
                "id": DEFAULT_BOT_ID,
                "name": "Roundtrip Bot",
                "description": "Isolated E2E multi-turn streaming test bot",
                "avatar": "pebble-1",
                "color": "#5b8def",
                "workspace": str(ws_dir),
                "harness": DEFAULT_HARNESS_ID,
                "model": "roundtrip-model",
                "permissionMode": "auto",
            }
        ],
    }


def validate_ax_geometry(
    bubbles: list[dict[str, float]],
    header_bottom: float,
    composer_top: float,
    tolerance: float = 2.0,
) -> dict[str, Any]:
    """Validate that visible chat bubble bounds stay inside [header_bottom, composer_top]."""
    violations: list[dict[str, Any]] = []
    for idx, b in enumerate(bubbles):
        y = float(b.get("y", 0.0))
        h = float(b.get("height", 0.0))
        bottom = y + h
        if h <= 0:
            continue
        if y < header_bottom - tolerance:
            violations.append({
                "index": idx,
                "kind": "clipped_above_header",
                "bubbleY": y,
                "headerBottom": header_bottom,
            })
        if bottom > composer_top + tolerance:
            violations.append({
                "index": idx,
                "kind": "hidden_behind_composer",
                "bubbleBottom": bottom,
                "composerTop": composer_top,
            })
    return {"ok": len(violations) == 0, "violations": violations, "checked": len(bubbles)}


def validate_stream_progression(samples: list[int]) -> dict[str, Any]:
    """Check that mid-stream text length grows monotonically without sudden drop."""
    if not samples:
        return {"ok": False, "reason": "no_samples", "maxDrop": 0, "distinctSteps": 0}
    max_drop = 0
    for i in range(1, len(samples)):
        drop = samples[i - 1] - samples[i]
        if drop > max_drop:
            max_drop = drop
    distinct = len(set(samples))
    progressive = any(0 < s < max(samples) for s in samples) if max(samples) > 0 else False
    return {
        "ok": max_drop == 0 and progressive,
        "maxDrop": max_drop,
        "distinctSteps": distinct,
        "minLen": min(samples),
        "maxLen": max(samples),
        "progressive": progressive,
    }


def run_self_test() -> int:
    # 1. Sandbox config test
    tmp = Path(tempfile.mkdtemp(prefix="pebble-rt-selftest-"))
    try:
        acp_path = tmp / "fake_acp.py"
        acp_path.write_text(ACP_RESPONDER_SOURCE, encoding="utf-8")
        acp_path.chmod(0o755)
        port = allocate_free_port()
        assert port != FORBIDDEN_PORT
        cfg = build_sandbox_config(port, "tok_test", tmp, acp_path)
        assert cfg["http"]["host"] == "127.0.0.1"
        assert cfg["http"]["port"] == port
        assert cfg["customHarnesses"][0]["id"] == DEFAULT_HARNESS_ID
        assert cfg["bots"][0]["id"] == DEFAULT_BOT_ID
        assert cfg["bots"][0]["harness"] == DEFAULT_HARNESS_ID
        try:
            build_sandbox_config(FORBIDDEN_PORT, "tok", tmp, acp_path)
            raise AssertionError("must reject port 3789")
        except ValueError:
            pass

        # 2. ACP responder protocol test over real subprocess pipes
        req_lines = [
            json.dumps({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {}}),
            json.dumps({"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": {}}),
            json.dumps({"jsonrpc": "2.0", "id": 3, "method": "session/prompt", "params": {"prompt": "hi"}}),
        ]
        cp = subprocess.run(
            [sys.executable, str(acp_path)],
            input="\n".join(req_lines) + "\n",
            capture_output=True,
            text=True,
            timeout=15,
        )
        assert cp.returncode == 0, cp.stderr
        events = [json.loads(line) for line in cp.stdout.splitlines() if line.strip()]
        chunks = [
            e["params"]["update"]["content"]["text"]
            for e in events
            if e.get("method") == "session/update"
            and (e.get("params") or {}).get("update", {}).get("sessionUpdate") == "agent_message_chunk"
        ]
        assert len(chunks) >= 8, f"expected >=8 streaming chunks, got {len(chunks)}"
        assert "TURN_1_COMPLETE" in "".join(chunks)

        # 3. AX geometry validator tests
        ok_geo = validate_ax_geometry(
            bubbles=[{"y": 100, "height": 60}, {"y": 180, "height": 80}],
            header_bottom=80,
            composer_top=400,
        )
        assert ok_geo["ok"] is True and ok_geo["checked"] == 2
        bad_geo = validate_ax_geometry(
            bubbles=[{"y": 60, "height": 40}, {"y": 350, "height": 80}],
            header_bottom=80,
            composer_top=400,
        )
        assert bad_geo["ok"] is False
        assert {v["kind"] for v in bad_geo["violations"]} == {"clipped_above_header", "hidden_behind_composer"}

        # 4. Stream progression validator tests
        prog_ok = validate_stream_progression([0, 12, 34, 60, 95])
        assert prog_ok["ok"] is True and prog_ok["distinctSteps"] == 5
        prog_bad = validate_stream_progression([0, 40, 20, 95])
        assert prog_bad["ok"] is False and prog_bad["maxDrop"] == 20

        print("apple-chat-roundtrip-e2e --self-test: PASS (config, ACP 2.0 stream, AX geometry, progression)")
        return 0
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def http_json(url: str, token: str, method: str = "GET", body: dict[str, Any] | None = None, timeout: float = 5.0) -> Any:
    data = json.dumps(body).encode("utf-8") if body is not None else None
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8")
        return json.loads(raw) if raw.strip() else {}


def list_app_pids(exec_prefix: str) -> set[int]:
    cp = subprocess.run(["ps", "-axo", "pid=,command="], capture_output=True, text=True)
    out: set[int] = set()
    for line in cp.stdout.splitlines():
        parts = line.strip().split(None, 1)
        if len(parts) == 2 and parts[1].startswith(exec_prefix):
            try:
                out.add(int(parts[0]))
            except ValueError:
                pass
    return out


def list_window_ids(desktop_bin: str) -> set[str]:
    cp = subprocess.run([desktop_bin, "list-windows", "--app", "Pebble"], capture_output=True, text=True)
    if cp.returncode != 0:
        return set()
    try:
        parsed = json.loads(cp.stdout)
    except Exception:
        return set()
    if isinstance(parsed, dict):
        items = parsed.get("data")
        if not isinstance(items, list):
            items = parsed.get("windows")
    else:
        items = parsed
    if not isinstance(items, list):
        return set()
    wids: set[str] = set()
    for w in items:
        if isinstance(w, dict) and w.get("id") is not None:
            wids.add(str(w["id"]))
    return wids


def ad_snapshot(desktop_bin: str, win_id: str) -> tuple[dict[str, Any] | None, float]:
    t0 = time.monotonic()
    cp = subprocess.run(
        [desktop_bin, "snapshot", "--window-id", win_id, "-i"],
        capture_output=True,
        text=True,
        timeout=5,
    )
    latency_ms = (time.monotonic() - t0) * 1000.0
    if cp.returncode != 0:
        return None, latency_ms
    try:
        return json.loads(cp.stdout), latency_ms
    except Exception:
        return None, latency_ms


def walk_ax_nodes(node: Any) -> list[dict[str, Any]]:
    found: list[dict[str, Any]] = []
    if isinstance(node, dict):
        found.append(node)
        for key in ("children", "elements", "nodes"):
            ch = node.get(key)
            if isinstance(ch, list):
                for c in ch:
                    found.extend(walk_ax_nodes(c))
        for key in ("data", "tree", "root"):
            sub = node.get(key)
            if isinstance(sub, (dict, list)):
                found.extend(walk_ax_nodes(sub))
    elif isinstance(node, list):
        for item in node:
            found.extend(walk_ax_nodes(item))
    return found


def find_node(nodes: list[dict[str, Any]], *, identifier: str = "", roles: tuple[str, ...] = ()) -> dict[str, Any] | None:
    for n in nodes:
        nid = str(n.get("identifier") or n.get("id") or "")
        if identifier and identifier in nid:
            return n
    if roles:
        for n in nodes:
            role = str(n.get("role") or "").lower()
            if any(r in role for r in roles):
                return n
    return None


def capture_screenshot(desktop_bin: str, win_id: str, out_path: Path) -> bool:
    cp = subprocess.run(
        [desktop_bin, "screenshot", "--window-id", win_id, str(out_path)],
        capture_output=True,
        text=True,
        timeout=10,
    )
    return cp.returncode == 0 and out_path.is_file() and out_path.stat().st_size > 100


def activate_app_window(
    pid: int | None,
    *,
    runner: Any = None,
    timeout: float = 5.0,
) -> bool:
    """Best-effort, non-fatal frontmost activation for a spawned macOS app PID.

    Stabilizes CVDisplayLink cadence during Pass 1 perf-only telemetry capture
    where Pebble.app is launched in background (`open -g`).
    """
    if pid is None or int(pid) <= 0:
        return False
    script = f'tell application "System Events" to set frontmost of (first process whose unix id is {int(pid)}) to true'
    cmd = ["osascript", "-e", script]
    run_fn = runner or subprocess.run
    try:
        cp = run_fn(cmd, capture_output=True, text=True, timeout=timeout, check=False)
        return getattr(cp, "returncode", 1) == 0
    except Exception:
        return False


def run_live_e2e(
    app_path: Path,
    pebble_bin: Path,
    out_dir: Path,
    *,
    telemetry_file: Path | None = None,
    perf_only: bool = False,
) -> int:
    if sys.platform != "darwin":
        print("ERROR: live macOS E2E requires Darwin host", file=sys.stderr)
        return 2
    desktop_bin = shutil.which("agent-desktop")
    if not desktop_bin and not perf_only:
        print("ERROR: agent-desktop not found in PATH", file=sys.stderr)
        return 2
    if not app_path.is_dir():
        print(f"ERROR: Pebble.app not found at {app_path}", file=sys.stderr)
        return 2
    if not pebble_bin.is_file():
        print(f"ERROR: pebble binary not found at {pebble_bin}", file=sys.stderr)
        return 2

    out_dir.mkdir(parents=True, exist_ok=True)
    if telemetry_file is not None:
        telemetry_file.parent.mkdir(parents=True, exist_ok=True)
    sandbox_dir = Path(tempfile.mkdtemp(prefix="pebble-apple-roundtrip-"))
    port = allocate_free_port()
    token = "rt_" + secrets.token_hex(12)
    base_url = f"http://127.0.0.1:{port}"
    pebble_proc: subprocess.Popen[bytes] | None = None
    spawned_pid: int | None = None
    report: dict[str, Any] = {
        "baseUrl": base_url,
        "port": port,
        "botId": DEFAULT_BOT_ID,
        "perfOnly": perf_only,
        "telemetryFile": str(telemetry_file) if telemetry_file is not None else "",
        "phases": {},
        "axLatenciesMs": [],
        "streamProgression": {},
        "errors": [],
        "ok": False,
    }

    try:
        (sandbox_dir / "config").mkdir(parents=True, exist_ok=True)
        (sandbox_dir / "state" / "messages").mkdir(parents=True, exist_ok=True)
        (sandbox_dir / "workspaces" / DEFAULT_BOT_ID).mkdir(parents=True, exist_ok=True)
        acp_script = sandbox_dir / "fake_acp.py"
        acp_script.write_text(ACP_RESPONDER_SOURCE, encoding="utf-8")
        acp_script.chmod(0o755)
        cfg_path = sandbox_dir / "config" / "bots.json"
        cfg_path.write_text(json.dumps(build_sandbox_config(port, token, sandbox_dir, acp_script), indent=2) + "\n", encoding="utf-8")

        env = dict(os.environ)
        for k in ("PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_HUB_URL", "BOT_HUB_URL", "PEBBLE_CONFIG", "BOT_HUB_CONFIG", "PEBBLE_WEB_DIST_DIR"):
            env.pop(k, None)
        log_fp = (sandbox_dir / "pebble.log").open("wb")
        pebble_proc = subprocess.Popen(
            [str(pebble_bin.resolve()), "serve", "-config", str(cfg_path)],
            cwd=str(sandbox_dir),
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=log_fp,
            stderr=subprocess.STDOUT,
        )

        # Wait for healthz
        deadline = time.monotonic() + 15.0
        ready = False
        while time.monotonic() < deadline:
            if pebble_proc.poll() is not None:
                log_tail = ""
                try:
                    log_tail = (sandbox_dir / "pebble.log").read_text(encoding="utf-8", errors="replace")[-1000:]
                except Exception:
                    pass
                raise RuntimeError(f"isolated pebble serve exited prematurely: {log_tail}")
            try:
                with urllib.request.urlopen(f"{base_url}/healthz", timeout=1.0) as resp:
                    if resp.status == 200:
                        ready = True
                        break
            except Exception:
                time.sleep(0.1)
        if not ready:
            raise RuntimeError(f"timed out waiting for {base_url}/healthz")

        # Launch isolated Pebble.app in background (no focus steal, no UserDefaults mutation)
        app_abs = str(app_path.resolve())
        exec_prefix = f"{app_abs}/Contents/MacOS/"
        before_pids = list_app_pids(exec_prefix)
        before_wids = list_window_ids(desktop_bin) if desktop_bin else set()
        cmd_file = sandbox_dir / "macos_cmd.json"
        ack_file = sandbox_dir / "macos_ack.json"
        cmd_file.write_text('{"seq":0,"url":""}\n', encoding="utf-8")
        ack_file.write_text('{"seq":0,"ok":true,"url":""}\n', encoding="utf-8")

        open_cmd = [
            "open", "-g", "-n", "-F", app_abs,
            "--env", f"PEBBLE_REGRESSION_URL={base_url}",
            "--env", f"PEBBLE_REGRESSION_TOKEN={token}",
            "--env", "PEBBLE_REGRESSION_THEME=dark",
            "--env", "PEBBLE_REGRESSION_LANG=en",
            "--env", f"PEBBLE_REGRESSION_ROUTE=pebble://bot/{DEFAULT_BOT_ID}",
            "--env", f"PEBBLE_REGRESSION_CMD_FILE={cmd_file}",
            "--env", f"PEBBLE_REGRESSION_ACK_FILE={ack_file}",
        ]
        if telemetry_file is not None:
            open_cmd.extend(["--env", f"PEBBLE_STREAMLAB_TELEMETRY_FILE={telemetry_file}"])
        subprocess.run(open_cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        win_id = ""
        wait_deadline = time.monotonic() + 20.0
        while time.monotonic() < wait_deadline:
            if spawned_pid is None:
                new_pids = list_app_pids(exec_prefix) - before_pids
                if new_pids:
                    spawned_pid = sorted(new_pids)[0]
            if desktop_bin:
                new_wids = list_window_ids(desktop_bin) - before_wids
                if new_wids:
                    win_id = sorted(new_wids)[0]
                    break
            elif spawned_pid is not None:
                break
            time.sleep(0.25)
        if not win_id and not perf_only:
            raise RuntimeError("timed out locating spawned regression Pebble.app window")

        time.sleep(1.5)
        if spawned_pid is not None:
            activated = activate_app_window(spawned_pid)
            report["frontmostActivated"] = activated
            if activated and perf_only:
                time.sleep(0.25)
        # Phase 1: pre-send idle
        if perf_only:
            report["phases"]["pre_send_idle"] = {"captured": False, "skippedForPerfOnly": True, "axLatencyMs": 0.0}
        else:
            assert desktop_bin is not None
            snap1, lat1 = ad_snapshot(desktop_bin, win_id)
            report["axLatenciesMs"].append({"phase": "pre_send_idle", "ms": round(lat1, 1)})
            capture_screenshot(desktop_bin, win_id, out_dir / "phase1_pre_send_idle.png")
            report["phases"]["pre_send_idle"] = {"captured": (out_dir / "phase1_pre_send_idle.png").is_file(), "axLatencyMs": round(lat1, 1)}

        def send_turn_via_ax_or_api(turn_idx: int, prompt_text: str) -> str:
            if not perf_only and desktop_bin and win_id:
                snap, _ = ad_snapshot(desktop_bin, win_id)
                nodes = walk_ax_nodes(snap) if snap else []
                input_node = find_node(nodes, identifier="chat.composer.input", roles=("textarea", "textfield"))
                send_node = find_node(nodes, identifier="chat.composer.send", roles=())
                if input_node and send_node and input_node.get("ref") and send_node.get("ref"):
                    subprocess.run([desktop_bin, "set-value", str(input_node["ref"]), prompt_text], capture_output=True, text=True, timeout=5)
                    time.sleep(0.15)
                    subprocess.run([desktop_bin, "click", str(send_node["ref"])], capture_output=True, text=True, timeout=5)
                    return "agent-desktop-ax"
            http_json(
                f"{base_url}/api/bots/{DEFAULT_BOT_ID}/message",
                token,
                method="POST",
                body={"message": prompt_text, "source": "mobile", "async": True},
            )
            return "api-fallback" if not perf_only else "api-perf-only"

        def poll_turn(turn_key: str, marker: str, mid_png: str, post_png: str) -> dict[str, Any]:
            samples: list[int] = []
            latencies: list[float] = []
            mid_captured = False
            deadline_t = time.monotonic() + 20.0
            final_text = ""
            while time.monotonic() < deadline_t:
                msgs_resp = http_json(f"{base_url}/api/bots/{DEFAULT_BOT_ID}/messages", token)
                msgs = msgs_resp.get("messages") if isinstance(msgs_resp, dict) else msgs_resp
                msgs = msgs if isinstance(msgs, list) else []
                bot_resp = http_json(f"{base_url}/api/bots/{DEFAULT_BOT_ID}", token)
                live = (bot_resp.get("liveTurn") or {}) if isinstance(bot_resp, dict) else {}
                live_text = str(live.get("interimText") or live.get("text") or "")
                if live_text:
                    samples.append(len(live_text))
                    if not perf_only and desktop_bin and win_id:
                        _, lat = ad_snapshot(desktop_bin, win_id)
                        latencies.append(round(lat, 1))
                        report["axLatenciesMs"].append({"phase": f"{turn_key}_mid_stream", "ms": round(lat, 1)})
                        if not mid_captured:
                            capture_screenshot(desktop_bin, win_id, out_dir / mid_png)
                            mid_captured = True
                for m in msgs:
                    if isinstance(m, dict) and m.get("role") == "assistant" and marker in str(m.get("text") or ""):
                        final_text = str(m.get("text") or "")
                        break
                if final_text:
                    samples.append(len(final_text))
                    break
                time.sleep(0.18)
            time.sleep(0.4)
            if not perf_only and desktop_bin and win_id:
                capture_screenshot(desktop_bin, win_id, out_dir / post_png)
            return {
                "completed": bool(final_text),
                "finalLen": len(final_text),
                "midCaptured": mid_captured,
                "samples": samples,
                "progression": validate_stream_progression(samples),
                "maxAxLatencyMs": max(latencies) if latencies else 0.0,
            }

        t1_driver = send_turn_via_ax_or_api(1, "Round-trip Turn 1: stream response smoothly")
        t1 = poll_turn("turn1", "TURN_1_COMPLETE", "phase2_turn1_mid_stream.png", "phase3_turn1_post_commit.png")
        t1["driver"] = t1_driver
        report["phases"]["turn1"] = t1

        t2_driver = send_turn_via_ax_or_api(2, "Round-trip Turn 2: confirm clean transition")
        t2 = poll_turn("turn2", "TURN_2_COMPLETE", "phase4_turn2_mid_stream.png", "phase5_turn2_post_commit.png")
        t2["driver"] = t2_driver
        report["phases"]["turn2"] = t2

        report["ok"] = bool(t1["completed"] and t2["completed"])
        (out_dir / "report.json").write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        print(json.dumps(report, indent=2, ensure_ascii=False))
        return 0 if report["ok"] else 1
    except Exception as exc:
        report["errors"].append(str(exc))
        (out_dir / "report.json").write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    finally:
        if spawned_pid is not None:
            try:
                os.kill(spawned_pid, signal.SIGTERM)
                for _ in range(30):
                    try:
                        os.kill(spawned_pid, 0)
                        time.sleep(0.1)
                    except OSError:
                        break
            except OSError:
                pass
        if pebble_proc is not None and pebble_proc.poll() is None:
            pebble_proc.terminate()
            try:
                pebble_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                pebble_proc.kill()
        # Reap any detached runner-daemon / fake_acp.py children scoped to this sandbox_dir
        try:
            cp = subprocess.run(["ps", "-axo", "pid=,command="], capture_output=True, text=True)
            needle = str(sandbox_dir)
            for line in cp.stdout.splitlines():
                parts = line.strip().split(None, 1)
                if len(parts) == 2 and needle in parts[1]:
                    try:
                        os.kill(int(parts[0]), signal.SIGTERM)
                    except OSError:
                        pass
        except Exception:
            pass
        shutil.rmtree(sandbox_dir, ignore_errors=True)


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="macOS Pebble.app multi-turn chat round-trip E2E runner")
    parser.add_argument("--self-test", action="store_true", help="Run offline unit tests for config, ACP responder, and validators")
    parser.add_argument("--app", default="bin/Pebble.app", help="Path to Pebble.app bundle")
    parser.add_argument("--bin", default="bin/pebble", help="Path to pebble binary")
    parser.add_argument("--out-dir", default="/tmp/pebble-apple-roundtrip-report", help="Output directory for screenshots and report.json")
    parser.add_argument("--telemetry-file", default="", help="Optional JSONL telemetry path passed via PEBBLE_STREAMLAB_TELEMETRY_FILE")
    parser.add_argument("--perf-only", action="store_true", help="Skip screenshots and full AX dumps for pure performance telemetry")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    if args.self_test:
        return run_self_test()
    telemetry_path = Path(args.telemetry_file) if args.telemetry_file else None
    return run_live_e2e(
        Path(args.app),
        Path(args.bin),
        Path(args.out_dir),
        telemetry_file=telemetry_path,
        perf_only=bool(args.perf_only),
    )


if __name__ == "__main__":
    raise SystemExit(main())
