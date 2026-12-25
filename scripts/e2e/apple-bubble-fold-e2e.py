#!/usr/bin/env python3
"""
Real operational macOS Pebble.app E2E runner for inline long-bubble collapse/expand
and composer non-occlusion verification.

Mirrors the isolated-sandbox + agent-desktop/AXUIElement + screenshot conventions of
`scripts/apple-chat-roundtrip-e2e.py`. Never touches port 3789, resident
`/Applications/Pebble.app`, or real UserDefaults.

Usage:
  python3 scripts/e2e/apple-bubble-fold-e2e.py --self-test
  python3 scripts/e2e/apple-bubble-fold-e2e.py --app-path bin/Pebble.app --bin bin/pebble --out-dir /tmp/pebble-apple-fold-report
  python3 scripts/e2e/apple-bubble-fold-e2e.py --app-path bin/Pebble.app --hub-url http://127.0.0.1:41234 --token tok_xxx --bot-id fold-e2e-bot
"""
from __future__ import annotations

import argparse
import json
import os
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path
from typing import Any

FORBIDDEN_PORT = 3789
DEFAULT_BOT_ID = "fold-e2e-bot"
SHORT_MSG_ID = "fold-short-1"
LONG_MSG_ID = "fold-long-1"
SHORT_TEXT = "Quick status: build passed in 1.2s."
TAIL_MARKER = "ECHO_ASR_REPORT_TAIL_MARKER"

COLLAPSED_BODY_MAX_HEIGHT = 240.0
COLLAPSED_BUBBLE_CHROME_BUDGET = 80.0
MIN_EXPANDED_HEIGHT_DELTA = 180.0

LONG_REPORT_TEXT = "\n".join(
    [
        "## Echo ASR Daily Benchmark Report (2026-12-25)",
        "",
        "Key findings from the sub-bot evaluation run:",
        "",
        "- Dataset: zh-CN 420 utterances, en-US 310 utterances, mixed 180 utterances.",
        "- Acoustic model: whisper-large-v3-turbo quantized int8 on Apple Silicon M4.",
        "- Streaming latency p50: 142ms, p95: 268ms, p99: 341ms (target < 300ms p95).",
        "- Final WER zh-CN: 3.12% (delta -0.18% vs yesterday baseline).",
        "- Final WER en-US: 2.84% (delta -0.05% vs yesterday baseline).",
        "- Mixed code-switch accuracy: 96.4% (+0.6% after punctuation post-filter).",
        "- VAD false-trigger rate in quiet room: 0.4 per hour (within 1.0 budget).",
        "- Peak memory footprint during 30-min session: 1.18 GB RSS with 0 thermal throttles.",
        "",
        "> Recommended action: keep int8 checkpoint as default for local capture and monitor noise suppression.",
        "",
        "```swift",
        "struct BenchSummary {",
        "    let p95LatencyMs: Int = 268",
        "    let werZh: Double = 3.12",
        "    let werEn: Double = 2.84",
        "    let droppedPackets: Int = 0",
        "}",
        "```",
        "",
        "| Metric | Baseline | Current | Budget |",
        "| --- | --- | --- | --- |",
        "| p50 Latency | 150ms | 142ms | < 200ms |",
        "| p95 Latency | 279ms | 268ms | < 300ms |",
        "| WER zh-CN | 3.30% | 3.12% | < 3.50% |",
        "| WER en-US | 2.89% | 2.84% | < 3.20% |",
        "| Loopback Drops | 0 | 0 | 0 |",
        "",
        f"Verification token: {TAIL_MARKER}",
    ]
)


def allocate_free_port(host: str = "127.0.0.1") -> int:
    for _ in range(32):
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.bind((host, 0))
            port = int(s.getsockname()[1])
        if port != FORBIDDEN_PORT and 1024 <= port <= 65535:
            return port
    raise RuntimeError("failed to allocate free non-3789 loopback port")


def build_seed_messages(bot_id: str) -> list[dict[str, Any]]:
    return [
        {
            "id": "fold-u-1",
            "botId": bot_id,
            "role": "user",
            "text": "Give me a quick build status.",
            "sessionId": "fold-ses-1",
            "turn": 1,
            "createdAt": "2026-12-25T01:00:00Z",
        },
        {
            "id": SHORT_MSG_ID,
            "botId": bot_id,
            "role": "assistant",
            "text": SHORT_TEXT,
            "sessionId": "fold-ses-1",
            "turn": 1,
            "createdAt": "2026-12-25T01:00:05Z",
        },
        {
            "id": "fold-u-2",
            "botId": bot_id,
            "role": "user",
            "text": "Share the full Echo ASR benchmark report.",
            "sessionId": "fold-ses-1",
            "turn": 2,
            "createdAt": "2026-12-25T01:00:10Z",
        },
        {
            "id": LONG_MSG_ID,
            "botId": bot_id,
            "role": "assistant",
            "from": "task:fold-e2e-task",
            "text": LONG_REPORT_TEXT,
            "sessionId": "fold-ses-1",
            "turn": 2,
            "createdAt": "2026-12-25T01:00:15Z",
        },
    ]


def build_sandbox_config(port: int, token: str, sandbox_dir: Path, bot_id: str) -> dict[str, Any]:
    if port == FORBIDDEN_PORT or not (1 <= port <= 65535):
        raise ValueError(f"invalid port {port}: must never be {FORBIDDEN_PORT}")
    return {
        "schemaVersion": 1,
        "defaultHarness": "echo",
        "defaultPermissionMode": "auto",
        "onboardingCompleted": True,
        "sharedDir": "./workspaces/_shared",
        "stateFile": "./state/sessions.json",
        "messagesDir": "./state/messages",
        "http": {
            "enabled": True,
            "host": "127.0.0.1",
            "port": port,
            "apiToken": token,
        },
        "push": {"enabled": False},
        "desktop": {"mode": "auto", "autoInstall": False},
        "bots": [
            {
                "id": bot_id,
                "name": "Echo ASR Bot",
                "description": "Isolated E2E bot for long-bubble collapse/expand verification",
                "avatar": "pebble-2",
                "color": "#5b8bb5",
                "workspace": f"./workspaces/{bot_id}",
                "permissionMode": "auto",
            }
        ],
    }


def extract_node_rect(node: dict[str, Any] | None) -> dict[str, float] | None:
    if not isinstance(node, dict):
        return None
    for key in ("frame", "bounds", "rect"):
        box = node.get(key)
        if isinstance(box, dict):
            x = float(box.get("x", 0.0))
            y = float(box.get("y", 0.0))
            w = float(box.get("width", box.get("w", 0.0)))
            h = float(box.get("height", box.get("h", 0.0)))
            return {"x": x, "y": y, "width": w, "height": h, "maxY": y + h}
    if any(k in node for k in ("x", "y", "width", "height")):
        x = float(node.get("x", 0.0))
        y = float(node.get("y", 0.0))
        w = float(node.get("width", 0.0))
        h = float(node.get("height", 0.0))
        return {"x": x, "y": y, "width": w, "height": h, "maxY": y + h}
    return None


def validate_toggle_non_occlusion(
    toggle_rect: dict[str, float] | None,
    composer_rect: dict[str, float] | None,
    tolerance: float = 1.0,
) -> dict[str, Any]:
    if not toggle_rect or not composer_rect:
        return {"ok": False, "reason": "missing_rect", "toggleRect": toggle_rect, "composerRect": composer_rect}
    toggle_max_y = float(toggle_rect["maxY"])
    composer_min_y = float(composer_rect["y"])
    clearance = composer_min_y - toggle_max_y
    return {
        "ok": toggle_max_y <= composer_min_y + tolerance,
        "toggleMaxY": round(toggle_max_y, 2),
        "composerMinY": round(composer_min_y, 2),
        "clearancePx": round(clearance, 2),
    }


def validate_bubble_fold_height(
    collapsed_rect: dict[str, float] | None,
    expanded_rect: dict[str, float] | None,
    *,
    max_collapsed_height: float = COLLAPSED_BODY_MAX_HEIGHT + COLLAPSED_BUBBLE_CHROME_BUDGET,
    min_expand_delta: float = MIN_EXPANDED_HEIGHT_DELTA,
) -> dict[str, Any]:
    if not collapsed_rect or not expanded_rect:
        return {
            "ok": False,
            "reason": "missing_bubble_rect",
            "collapsedRect": collapsed_rect,
            "expandedRect": expanded_rect,
        }
    collapsed_h = float(collapsed_rect["height"])
    expanded_h = float(expanded_rect["height"])
    delta = expanded_h - collapsed_h
    collapsed_ok = 0 < collapsed_h <= max_collapsed_height
    expanded_ok = delta >= min_expand_delta
    return {
        "ok": collapsed_ok and expanded_ok,
        "collapsedHeight": round(collapsed_h, 2),
        "expandedHeight": round(expanded_h, 2),
        "heightDelta": round(delta, 2),
        "maxCollapsedBudget": round(max_collapsed_height, 2),
        "minExpandDelta": round(min_expand_delta, 2),
        "collapsedWithinBudget": collapsed_ok,
        "expandedGrewSignificantly": expanded_ok,
    }


def find_assistant_bubble_nodes(nodes: list[dict[str, Any]]) -> list[dict[str, Any]]:
    out: list[dict[str, Any]] = []
    for n in nodes:
        nid = str(n.get("identifier") or n.get("id") or n.get("ax_identifier") or "")
        if "chat.message.assistant" in nid and extract_node_rect(n) is not None:
            out.append(n)
    return out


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


def find_node(
    nodes: list[dict[str, Any]],
    *,
    identifier: str = "",
    roles: tuple[str, ...] = (),
) -> dict[str, Any] | None:
    if identifier:
        for n in nodes:
            nid = str(n.get("identifier") or n.get("id") or "")
            if identifier in nid:
                return n
    if roles:
        for n in nodes:
            role = str(n.get("role") or "").lower()
            if any(r in role for r in roles):
                return n
    return None


def find_toggle_nodes(nodes: list[dict[str, Any]]) -> list[dict[str, Any]]:
    out: list[dict[str, Any]] = []
    for n in nodes:
        nid = str(n.get("identifier") or n.get("id") or n.get("ax_identifier") or "")
        if "chat.bubble.expandToggle" in nid:
            out.append(n)
            continue
        role = str(n.get("role") or "").lower()
        name = str(n.get("name") or "").strip().lower()
        val = str(n.get("value") or "").strip().lower()
        if role == "button" and (val in ("collapsed", "expanded") or name in ("expand", "collapse", "展开", "收起")):
            out.append(n)
    return out


def find_composer_node(nodes: list[dict[str, Any]]) -> dict[str, Any] | None:
    for n in nodes:
        nid = str(n.get("identifier") or n.get("id") or n.get("ax_identifier") or "")
        if "chat.composer" in nid:
            return n
    send_candidates = [
        n for n in nodes
        if str(n.get("role") or "").lower() == "button"
        and str(n.get("name") or "").strip().lower() in ("send", "发送")
        and extract_node_rect(n) is not None
    ]
    if send_candidates:
        return max(send_candidates, key=lambda n: extract_node_rect(n)["y"])  # type: ignore[index]
    return None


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


def list_window_ids(desktop_bin: str, *, min_width: float = 0.0, min_height: float = 0.0, pid: int | None = None) -> set[str]:
    cp = subprocess.run([desktop_bin, "list-windows", "--app", "Pebble"], capture_output=True, text=True)
    if cp.returncode != 0:
        return set()
    try:
        parsed = json.loads(cp.stdout)
    except Exception:
        return set()
    items = parsed.get("data") if isinstance(parsed, dict) else parsed
    if isinstance(parsed, dict) and not isinstance(items, list):
        items = parsed.get("windows")
    if not isinstance(items, list):
        return set()
    out: set[str] = set()
    for w in items:
        if not isinstance(w, dict) or w.get("id") is None:
            continue
        if pid is not None and w.get("pid") is not None and int(w["pid"]) != pid:
            continue
        bounds = w.get("bounds") if isinstance(w.get("bounds"), dict) else {}
        bw = float(bounds.get("width", 0.0) or 0.0)
        bh = float(bounds.get("height", 0.0) or 0.0)
        if bw < min_width or bh < min_height:
            continue
        out.add(str(w["id"]))
    return out


def ad_snapshot(desktop_bin: str, win_id: str, *, include_bounds: bool = True) -> dict[str, Any] | None:
    cmd = [desktop_bin, "snapshot", "--window-id", win_id, "-i", "--compact", "--max-depth", "22"]
    if include_bounds:
        cmd.append("--include-bounds")
    cp = subprocess.run(
        cmd,
        capture_output=True,
        text=True,
        timeout=8,
    )
    if cp.returncode != 0:
        return None
    try:
        return json.loads(cp.stdout)
    except Exception:
        return None


def wait_for_toggle_value(
    desktop_bin: str,
    win_id: str,
    expected: str,
    *,
    timeout: float = 3.0,
    poll_sec: float = 0.05,
) -> tuple[dict[str, Any] | None, str]:
    deadline = time.monotonic() + timeout
    last_toggle: dict[str, Any] | None = None
    last_val = ""
    while time.monotonic() < deadline:
        snap = ad_snapshot(desktop_bin, win_id, include_bounds=False)
        nodes = walk_ax_nodes(snap)
        toggle = (find_toggle_nodes(nodes) or [None])[-1]
        val = str(toggle.get("value") or "") if toggle else ""
        last_toggle = toggle
        last_val = val
        if val.lower() == expected.lower():
            return toggle, val
        time.sleep(poll_sec)
    return last_toggle, last_val


def ad_press_ref(desktop_bin: str, ref: str) -> bool:
    cp = subprocess.run([desktop_bin, "click", ref], capture_output=True, text=True, timeout=5)
    return cp.returncode == 0


def activate_app_window(pid: int | None, *, timeout: float = 5.0) -> bool:
    """Bring the spawned Pebble.app out of Stage Manager strip / background."""
    if pid is None or int(pid) <= 0:
        return False
    script = f'tell application "System Events" to set frontmost of (first process whose unix id is {int(pid)}) to true'
    try:
        cp = subprocess.run(["osascript", "-e", script], capture_output=True, text=True, timeout=timeout, check=False)
        return cp.returncode == 0
    except Exception:
        return False


def capture_screenshot(desktop_bin: str, win_id: str, out_path: Path) -> bool:
    cp = subprocess.run(
        [desktop_bin, "screenshot", "--window-id", win_id, str(out_path)],
        capture_output=True,
        text=True,
        timeout=10,
    )
    return cp.returncode == 0 and out_path.is_file() and out_path.stat().st_size > 100


def run_self_test() -> int:
    port = allocate_free_port()
    assert port != FORBIDDEN_PORT
    tmp = Path(tempfile.mkdtemp(prefix="pebble-apple-fold-selftest-"))
    try:
        cfg = build_sandbox_config(port, "tok_test", tmp, DEFAULT_BOT_ID)
        assert cfg["http"]["port"] == port
        assert cfg["bots"][0]["id"] == DEFAULT_BOT_ID
        msgs = build_seed_messages(DEFAULT_BOT_ID)
        assert len(msgs) == 4
        assert len(msgs[1]["text"]) < 100
        assert msgs[3].get("from") == "task:fold-e2e-task"
        assert len(msgs[3]["text"]) > 600 and msgs[3]["text"].count("\n") >= 12
        assert "```swift" in msgs[3]["text"] and "| Metric |" in msgs[3]["text"] and "\n- " in msgs[3]["text"]
        assert TAIL_MARKER in msgs[3]["text"]

        try:
            build_sandbox_config(FORBIDDEN_PORT, "tok", tmp, DEFAULT_BOT_ID)
            raise AssertionError("must reject port 3789")
        except ValueError:
            pass

        ok_geo = validate_toggle_non_occlusion(
            {"x": 100, "y": 420, "width": 80, "height": 24, "maxY": 444},
            {"x": 80, "y": 470, "width": 600, "height": 88, "maxY": 558},
        )
        assert ok_geo["ok"] is True and ok_geo["clearancePx"] == 26.0

        bad_geo = validate_toggle_non_occlusion(
            {"x": 100, "y": 460, "width": 80, "height": 24, "maxY": 484},
            {"x": 80, "y": 470, "width": 600, "height": 88, "maxY": 558},
        )
        assert bad_geo["ok"] is False and bad_geo["clearancePx"] == -14.0

        ok_height = validate_bubble_fold_height(
            {"x": 40, "y": 160, "width": 540, "height": 276, "maxY": 436},
            {"x": 40, "y": 160, "width": 540, "height": 740, "maxY": 900},
        )
        assert ok_height["ok"] is True and ok_height["heightDelta"] == 464.0

        bad_height = validate_bubble_fold_height(
            {"x": 40, "y": 160, "width": 540, "height": 720, "maxY": 880},
            {"x": 40, "y": 160, "width": 540, "height": 740, "maxY": 900},
        )
        assert bad_height["ok"] is False and bad_height["collapsedWithinBudget"] is False

        print("apple-bubble-fold-e2e --self-test: PASS (config, seeded rich markdown task message, non-occlusion & height validators)")
        return 0
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def run_live_e2e(
    app_path: Path,
    pebble_bin: Path,
    out_dir: Path,
    *,
    hub_url: str = "",
    token: str = "",
    bot_id: str = DEFAULT_BOT_ID,
    keep_screenshots: bool = False,
) -> int:
    if sys.platform != "darwin":
        print("ERROR: live macOS E2E requires Darwin host", file=sys.stderr)
        return 2
    desktop_bin = shutil.which("agent-desktop")
    if not desktop_bin:
        print("ERROR: agent-desktop not found in PATH", file=sys.stderr)
        return 2
    if not app_path.is_dir():
        print(f"ERROR: Pebble.app not found at {app_path}", file=sys.stderr)
        return 2

    out_dir.mkdir(parents=True, exist_ok=True)
    sandbox_dir: Path | None = None
    pebble_proc: subprocess.Popen[bytes] | None = None
    spawned_pid: int | None = None
    checks: list[dict[str, Any]] = []
    timings_ms: dict[str, float] = {}
    t_total_start = time.monotonic()

    def record(name: str, ok: bool, details: dict[str, Any]) -> None:
        checks.append({"name": name, "ok": bool(ok), "details": details})

    report: dict[str, Any] = {
        "suite": "apple-bubble-fold-e2e",
        "botId": bot_id,
        "checks": checks,
        "ok": False,
    }

    try:
        base_url = hub_url.rstrip("/")
        api_token = token
        if not base_url:
            if not pebble_bin.is_file():
                raise RuntimeError(f"pebble binary not found at {pebble_bin}")
            sandbox_dir = Path(tempfile.mkdtemp(prefix="pebble-apple-fold-"))
            (sandbox_dir / "config").mkdir(parents=True, exist_ok=True)
            (sandbox_dir / "state" / "messages").mkdir(parents=True, exist_ok=True)
            (sandbox_dir / "workspaces" / bot_id).mkdir(parents=True, exist_ok=True)
            port = allocate_free_port()
            api_token = "fold_" + secrets.token_hex(12)
            base_url = f"http://127.0.0.1:{port}"
            seed_lines = [json.dumps(m, ensure_ascii=False) for m in build_seed_messages(bot_id)]
            (sandbox_dir / "state" / "messages" / f"{bot_id}.jsonl").write_text(
                "\n".join(seed_lines) + "\n", encoding="utf-8"
            )
            cfg_path = sandbox_dir / "config" / "bots.json"
            cfg_path.write_text(
                json.dumps(build_sandbox_config(port, api_token, sandbox_dir, bot_id), indent=2) + "\n",
                encoding="utf-8",
            )
            env = dict(os.environ)
            for k in (
                "PEBBLE_API_TOKEN",
                "BOT_HUB_API_TOKEN",
                "PEBBLE_HUB_URL",
                "BOT_HUB_URL",
                "PEBBLE_CONFIG",
                "BOT_HUB_CONFIG",
                "PEBBLE_WEB_DIST_DIR",
            ):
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
            t_hub = time.monotonic()
            deadline = time.monotonic() + 15.0
            ready = False
            while time.monotonic() < deadline:
                if pebble_proc.poll() is not None:
                    tail = (sandbox_dir / "pebble.log").read_text(encoding="utf-8", errors="replace")[-1000:]
                    raise RuntimeError(f"isolated pebble serve exited prematurely: {tail}")
                try:
                    with urllib.request.urlopen(f"{base_url}/healthz", timeout=0.5) as resp:
                        if resp.status == 200:
                            ready = True
                            break
                except Exception:
                    time.sleep(0.03)
            if not ready:
                raise RuntimeError(f"timed out waiting for {base_url}/healthz")
            timings_ms["hubReady"] = round((time.monotonic() - t_hub) * 1000, 1)

        report["baseUrl"] = base_url
        t_app = time.monotonic()
        app_abs = str(app_path.resolve())
        exec_prefix = f"{app_abs}/Contents/MacOS/"
        before_pids = list_app_pids(exec_prefix)

        cmd_file = (sandbox_dir or out_dir) / "macos_cmd.json"
        ack_file = (sandbox_dir or out_dir) / "macos_ack.json"
        cmd_file.write_text('{"seq":0,"url":""}\n', encoding="utf-8")
        ack_file.write_text('{"seq":0,"ok":true,"url":""}\n', encoding="utf-8")

        open_cmd = [
            "open", "-n", "-F", app_abs,
            "--env", f"PEBBLE_REGRESSION_URL={base_url}",
            "--env", f"PEBBLE_REGRESSION_TOKEN={api_token}",
            "--env", "PEBBLE_REGRESSION_THEME=dark",
            "--env", "PEBBLE_REGRESSION_LANG=en",
            "--env", f"PEBBLE_REGRESSION_ROUTE=pebble://bot/{bot_id}",
            "--env", f"PEBBLE_REGRESSION_CMD_FILE={cmd_file}",
            "--env", f"PEBBLE_REGRESSION_ACK_FILE={ack_file}",
        ]
        subprocess.run(open_cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        win_id = ""
        activated = False
        wait_deadline = time.monotonic() + 20.0
        while time.monotonic() < wait_deadline:
            if spawned_pid is None:
                new_pids = list_app_pids(exec_prefix) - before_pids
                if new_pids:
                    spawned_pid = sorted(new_pids)[0]
            if spawned_pid is not None:
                new_wids = list_window_ids(desktop_bin, pid=spawned_pid)
                if new_wids:
                    win_id = sorted(new_wids)[0]
                    break
                if not activated and (time.monotonic() - t_app) > 1.2:
                    activated = activate_app_window(spawned_pid)
            time.sleep(0.06)
        if not win_id:
            raise RuntimeError("timed out locating spawned main Pebble.app window")
        timings_ms["appWindow"] = round((time.monotonic() - t_app) * 1000, 1)

        report["windowId"] = win_id
        t_ax = time.monotonic()
        snap1 = None
        nodes1: list[dict[str, Any]] = []
        toggles1: list[dict[str, Any]] = []
        composer1 = None
        ax_deadline = time.monotonic() + 12.0
        while time.monotonic() < ax_deadline:
            snap1 = ad_snapshot(desktop_bin, win_id)
            nodes1 = walk_ax_nodes(snap1)
            toggles1 = find_toggle_nodes(nodes1)
            composer1 = find_composer_node(nodes1)
            if toggles1 and composer1:
                break
            time.sleep(0.1)
        toggle1 = toggles1[-1] if toggles1 else None
        timings_ms["axReady"] = round((time.monotonic() - t_ax) * 1000, 1)

        if keep_screenshots:
            capture_screenshot(desktop_bin, win_id, out_dir / "apple_1_collapsed.png")
        record(
            "only_long_bubble_has_toggle",
            len(toggles1) == 1,
            {"toggleCount": len(toggles1)},
        )
        initial_val = str(toggle1.get("value") or "") if toggle1 else ""
        record(
            "initial_ax_value_collapsed",
            initial_val.lower() == "collapsed",
            {"axValue": initial_val},
        )
        non_occ = validate_toggle_non_occlusion(
            extract_node_rect(toggle1),
            extract_node_rect(composer1),
        )
        record("composer_non_occlusion_toggle", bool(non_occ["ok"]), non_occ)

        t_expand = time.monotonic()
        collapsed_bubbles = find_assistant_bubble_nodes(nodes1)
        collapsed_bubble_rect = extract_node_rect(collapsed_bubbles[-1]) if collapsed_bubbles else None
        toggle1_rect = extract_node_rect(toggle1)
        initial_y = toggle1_rect["y"] if toggle1_rect else 0.0
        ref1 = str((toggle1 or {}).get("ref_id") or (toggle1 or {}).get("ref") or (toggle1 or {}).get("id") or "")
        pressed_expand = bool(ref1 and ad_press_ref(desktop_bin, ref1))
        toggle2, expanded_val = wait_for_toggle_value(desktop_bin, win_id, "expanded") if pressed_expand else (None, "")
        snap2 = ad_snapshot(desktop_bin, win_id, include_bounds=True) if pressed_expand else None
        nodes2 = walk_ax_nodes(snap2)
        expanded_bubbles = find_assistant_bubble_nodes(nodes2)
        expanded_bubble_rect = extract_node_rect(expanded_bubbles[-1]) if expanded_bubbles else None
        timings_ms["expand"] = round((time.monotonic() - t_expand) * 1000, 1)
        if keep_screenshots:
            capture_screenshot(desktop_bin, win_id, out_dir / "apple_2_expanded.png")
        record(
            "expand_ax_value_expanded",
            pressed_expand and expanded_val.lower() == "expanded",
            {"pressed": pressed_expand, "axValue": expanded_val, "initialY": initial_y},
        )
        if collapsed_bubble_rect and expanded_bubble_rect:
            height_check = validate_bubble_fold_height(collapsed_bubble_rect, expanded_bubble_rect)
            record("collapsed_vs_expanded_bubble_height", bool(height_check["ok"]), height_check)

        t_collapse = time.monotonic()
        ref2 = str((toggle2 or {}).get("ref_id") or (toggle2 or {}).get("ref") or (toggle2 or {}).get("id") or "")
        pressed_collapse = bool(ref2 and ad_press_ref(desktop_bin, ref2))
        _, recollapsed_val = wait_for_toggle_value(desktop_bin, win_id, "collapsed") if pressed_collapse else (None, "")
        timings_ms["collapse"] = round((time.monotonic() - t_collapse) * 1000, 1)
        if keep_screenshots:
            capture_screenshot(desktop_bin, win_id, out_dir / "apple_3_recollapsed.png")
        record(
            "recollapse_ax_value_collapsed",
            pressed_collapse and recollapsed_val.lower() == "collapsed",
            {"pressed": pressed_collapse, "axValue": recollapsed_val},
        )

        timings_ms["total"] = round((time.monotonic() - t_total_start) * 1000, 1)
        report["timingsMs"] = timings_ms
        report["ok"] = all(c["ok"] for c in checks)
    except Exception as exc:
        report["error"] = str(exc)
        report["ok"] = False
    finally:
        if spawned_pid is not None:
            try:
                os.kill(spawned_pid, 15)
            except OSError:
                pass
        if pebble_proc is not None:
            try:
                pebble_proc.terminate()
                pebble_proc.wait(timeout=5)
            except Exception:
                try:
                    pebble_proc.kill()
                except Exception:
                    pass
        if sandbox_dir is not None:
            shutil.rmtree(sandbox_dir, ignore_errors=True)

    report_path = out_dir / "report.json"
    report_path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(json.dumps(report, indent=2, ensure_ascii=False))
    return 0 if report["ok"] else 1


def main() -> int:
    parser = argparse.ArgumentParser(description="macOS Pebble.app long-bubble fold E2E runner")
    parser.add_argument("--self-test", action="store_true", help="Run offline unit/self-tests only")
    parser.add_argument("--app-path", type=Path, default=Path("bin/Pebble.app"), help="Path to Pebble.app")
    parser.add_argument("--bin", dest="pebble_bin", type=Path, default=Path("bin/pebble"), help="Path to pebble binary")
    parser.add_argument("--hub-url", default="", help="Optional running sandbox hub URL")
    parser.add_argument("--token", default="", help="API token for --hub-url")
    parser.add_argument("--bot-id", default=DEFAULT_BOT_ID, help="Seeded bot ID")
    parser.add_argument("--out-dir", type=Path, default=Path("/tmp/pebble-apple-fold-report"), help="Output directory")
    parser.add_argument("--keep-screenshots", action="store_true", help="Capture PNG screenshots for each state")
    args = parser.parse_args()

    if args.self_test:
        return run_self_test()
    return run_live_e2e(
        args.app_path,
        args.pebble_bin,
        args.out_dir,
        hub_url=args.hub_url,
        token=args.token,
        bot_id=args.bot_id,
        keep_screenshots=args.keep_screenshots,
    )


if __name__ == "__main__":
    raise SystemExit(main())
