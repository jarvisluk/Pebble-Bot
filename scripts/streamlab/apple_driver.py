#!/usr/bin/env python3
"""Execution driver for macOS Pebble.app and iOS/iPadOS Simulator in StreamLab.

Supports two isolated pass kinds:
  - "perf": zero screenshots, zero full AX dumps, pure JSONL telemetry collection
            via PEBBLE_STREAMLAB_TELEMETRY_FILE.
  - "visual_burst": 5-phase keyframe screenshots + horizontal collage PNG.

All subprocess and HTTP hooks are injectable so offline unit tests can exercise
both pass kinds without launching apps or simulators.
"""
from __future__ import annotations

import importlib.util
import json
import math
import os
from pathlib import Path
import secrets
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from typing import Any, Callable, Sequence
import urllib.request

REPO_ROOT = Path(__file__).resolve().parents[2]
STREAMLAB_DIR = Path(__file__).resolve().parent
SCRIPTS_DIR = REPO_ROOT / "scripts"
APPLE_E2E_SCRIPT = SCRIPTS_DIR / "apple-chat-roundtrip-e2e.py"
MOCK_STREAM_ACP_SCRIPT = SCRIPTS_DIR / "fixtures" / "mock_stream_acp.py"
REGRESSION_COLLAGE_SCRIPT = SCRIPTS_DIR / "regression_collage.py"

FORBIDDEN_PORTS = frozenset({3789})
BROKEN_LEGACY_UDIDS = frozenset({"00008130-000C58C236F0001C"})
VALID_PASS_KINDS = ("perf", "visual_burst")
DEFAULT_IOS_BUNDLE_ID = "com.jarvislu.pebble"
DEFAULT_BOT_ID = "roundtrip-bot"

FIVE_STAGE_PHASES: tuple[str, ...] = (
    "phase1_pre_send_idle",
    "phase2_turn1_mid_stream",
    "phase3_turn1_post_commit",
    "phase4_turn2_mid_stream",
    "phase5_turn2_post_commit",
)

CommandRunner = Callable[[list[str], float], subprocess.CompletedProcess[str]]
PopenFn = Callable[..., Any]
HttpJsonFn = Callable[..., Any]
WaitReadyFn = Callable[[str, Any, float], bool]
SleepFn = Callable[[float], None]


def _load_module(name: str, path: Path) -> Any:
    if name in sys.modules:
        return sys.modules[name]
    parent = str(path.parent)
    if parent not in sys.path:
        sys.path.insert(0, parent)
    spec = importlib.util.spec_from_file_location(name, str(path))
    if spec is None or spec.loader is None:
        raise ImportError(f"cannot load module {name} from {path}")
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


def _load_apple_e2e() -> Any:
    return _load_module("pebble_e2e_apple_chat_roundtrip", APPLE_E2E_SCRIPT)


def _load_scenarios() -> Any:
    return _load_module("streamlab_scenarios", STREAMLAB_DIR / "scenarios.py")


def _load_chaos_proxy() -> Any:
    return _load_module("streamlab_chaos_proxy", STREAMLAB_DIR / "chaos_proxy.py")


def _default_cmd_runner(cmd: list[str], timeout: float = 120.0) -> subprocess.CompletedProcess[str]:
    return subprocess.run(cmd, capture_output=True, text=True, timeout=timeout, check=False)


def _default_wait_ready(base_url: str, proc: Any, timeout_sec: float = 15.0) -> bool:
    deadline = time.monotonic() + timeout_sec
    while time.monotonic() < deadline:
        if proc is not None and proc.poll() is not None:
            return False
        try:
            with urllib.request.urlopen(f"{base_url}/healthz", timeout=1.0) as resp:
                if resp.status == 200:
                    return True
        except Exception:
            time.sleep(0.1)
    return False


def _percentile(sorted_vals: Sequence[float], pct: float) -> float:
    if not sorted_vals:
        return 0.0
    if len(sorted_vals) == 1:
        return float(sorted_vals[0])
    rank = (len(sorted_vals) - 1) * (pct / 100.0)
    low = math.floor(rank)
    high = math.ceil(rank)
    if low == high:
        return float(sorted_vals[low])
    weight = rank - low
    return float(sorted_vals[low] * (1.0 - weight) + sorted_vals[high] * weight)


def _validate_pass_kind(pass_kind: str) -> str:
    kind = pass_kind.strip().lower()
    if kind not in VALID_PASS_KINDS:
        raise ValueError(f"invalid pass_kind {pass_kind!r}; expected one of {VALID_PASS_KINDS}")
    return kind


def _validate_port(port: int) -> int:
    p = int(port)
    if p in FORBIDDEN_PORTS or not (1024 <= p <= 65535):
        raise ValueError(f"invalid loopback port {p}: must never be {sorted(FORBIDDEN_PORTS)}")
    return p


def _validate_ios_udid(udid: str) -> str:
    clean = udid.strip()
    if not clean:
        raise ValueError("iOS simulator udid must be non-empty")
    if clean in BROKEN_LEGACY_UDIDS:
        raise ValueError(f"refusing to target broken legacy UDID {clean}")
    return clean


def summarize_apple_telemetry(
    jsonl_path: str | Path,
    *,
    jank_threshold_ms: float = 25.0,
) -> dict[str, Any]:
    """Parse pebble.streamlab.v1 JSONL telemetry and compute frame/hitch metrics."""
    path = Path(jsonl_path)
    if not path.is_file():
        return {
            "path": str(path),
            "exists": False,
            "frames": 0,
            "handoffs": 0,
            "avgFps": 0.0,
            "p50FrameMs": 0.0,
            "p95FrameMs": 0.0,
            "p99FrameMs": 0.0,
            "maxHitchMs": 0.0,
            "jankPct": 0.0,
            "hitchesGt50ms": 0,
            "duplicateFrames": 0,
            "blankAfterLiveFrames": 0,
            "longTaskCount": 0,
            "maxLongTaskMs": 0.0,
            "anchorDriftMaxPx": 0.0,
            "deltas": [],
            "handoffIndices": [],
        }

    records: list[dict[str, Any]] = []
    with path.open("r", encoding="utf-8") as fh:
        for raw in fh:
            line = raw.strip()
            if not line:
                continue
            try:
                obj = json.loads(line)
            except json.JSONDecodeError:
                continue
            if isinstance(obj, dict):
                records.append(obj)

    frame_deltas_chrono: list[float] = []
    handoff_indices: list[dict[str, Any]] = []
    handoffs = 0
    long_tasks: list[float] = []
    duplicate_frames = 0
    blank_after_live_frames = 0
    anchor_drift_max_px = 0.0

    for rec in records:
        kind = str(rec.get("kind") or "")
        delta = rec.get("frameDeltaMs")
        if kind == "frame" and isinstance(delta, (int, float)) and not isinstance(delta, bool) and float(delta) > 0.0:
            frame_deltas_chrono.append(float(delta))
        elif kind == "handoff":
            handoffs += 1
            handoff_indices.append({
                "frameIndex": max(0, len(frame_deltas_chrono) - 1),
                "label": str((rec.get("meta") or {}).get("label") or "handoff"),
            })
        lt = rec.get("longTaskMs")
        if kind == "longtask" or (isinstance(lt, (int, float)) and not isinstance(lt, bool) and float(lt) > 0.0):
            try:
                lt_val = float(lt or 0.0)
                if lt_val > 0.0:
                    long_tasks.append(lt_val)
            except (TypeError, ValueError):
                pass
        if rec.get("duplicate") is True:
            duplicate_frames += 1
        if rec.get("blankAfterLive") is True:
            blank_after_live_frames += 1
        drift = rec.get("anchorDriftPx")
        if isinstance(drift, (int, float)) and not isinstance(drift, bool):
            anchor_drift_max_px = max(anchor_drift_max_px, abs(float(drift)))

    sorted_deltas = sorted(frame_deltas_chrono)
    frames = len(sorted_deltas)
    if frames > 0:
        total_ms = sum(sorted_deltas)
        avg_fps = (frames * 1000.0) / total_ms if total_ms > 0.0 else 0.0
        p50 = _percentile(sorted_deltas, 50.0)
        p95 = _percentile(sorted_deltas, 95.0)
        p99 = _percentile(sorted_deltas, 99.0)
        max_hitch = sorted_deltas[-1]
        jank_count = sum(1 for d in sorted_deltas if d > jank_threshold_ms)
        jank_pct = (jank_count * 100.0) / frames
        hitches_gt_50 = sum(1 for d in sorted_deltas if d > 50.0)
    else:
        avg_fps = 0.0
        p50 = 0.0
        p95 = 0.0
        p99 = 0.0
        max_hitch = 0.0
        jank_pct = 0.0
        hitches_gt_50 = 0

    return {
        "path": str(path),
        "exists": True,
        "frames": frames,
        "handoffs": handoffs,
        "avgFps": round(avg_fps, 2),
        "p50FrameMs": round(p50, 2),
        "p95FrameMs": round(p95, 2),
        "p99FrameMs": round(p99, 2),
        "maxHitchMs": round(max_hitch, 2),
        "jankPct": round(jank_pct, 2),
        "hitchesGt50ms": hitches_gt_50,
        "duplicateFrames": duplicate_frames,
        "blankAfterLiveFrames": blank_after_live_frames,
        "longTaskCount": len(long_tasks),
        "maxLongTaskMs": round(max(long_tasks), 2) if long_tasks else 0.0,
        "anchorDriftMaxPx": round(anchor_drift_max_px, 2),
        "deltas": [round(d, 2) for d in frame_deltas_chrono],
        "handoffIndices": handoff_indices,
    }


def _build_horizontal_collage(
    images: Sequence[Path],
    out_path: Path,
    *,
    title: str,
    subtitle: str = "",
) -> dict[str, Any]:
    existing = [p for p in images if p.is_file() and p.stat().st_size > 0]
    if not existing:
        return {"ok": False, "reason": "no_images", "path": "", "count": 0}
    try:
        collage_mod = _load_module("pebble_regression_collage", REGRESSION_COLLAGE_SCRIPT)
        meta = collage_mod.render_burst_strip(
            existing,
            out_path,
            title=title,
            interval_ms=0,
        )
        return {"ok": True, "path": str(out_path), "count": int(meta.get("count", len(existing))), "meta": meta}
    except Exception as exc:
        return {"ok": False, "reason": str(exc), "path": "", "count": len(existing)}


def activate_macos_window(
    pid: int | None,
    *,
    cmd_runner: CommandRunner | None = None,
    timeout: float = 5.0,
) -> bool:
    """Best-effort frontmost activation helper delegating to apple-chat-roundtrip-e2e."""
    if pid is None or int(pid) <= 0:
        return False
    apple_mod = _load_apple_e2e()
    if cmd_runner is None:
        return bool(apple_mod.activate_app_window(pid, timeout=timeout))

    def _adapter(
        cmd: list[str],
        capture_output: bool = True,
        text: bool = True,
        timeout: float = timeout,
        check: bool = False,
    ) -> subprocess.CompletedProcess[str]:
        return cmd_runner(cmd, timeout)

    return bool(apple_mod.activate_app_window(pid, runner=_adapter, timeout=timeout))


def wait_for_proxy_sse_drain(
    proxy: Any,
    *,
    min_events: int = 0,
    quiet_sec: float = 0.8,
    timeout_sec: float = 35.0,
    poll_sec: float = 0.1,
    sleep_fn: SleepFn = time.sleep,
) -> dict[str, Any]:
    """Wait until ChaosProxy finishes forwarding in-flight SSE lines/chunks."""
    deadline = time.monotonic() + timeout_sec
    last_stats: dict[str, Any] = {}
    while True:
        last_stats = proxy.stats()
        now = time.monotonic()
        events = int(last_stats.get("sse_events_forwarded", 0))
        forwarding = bool(last_stats.get("sse_forwarding", False))
        last_write = float(last_stats.get("last_sse_write_mono", 0.0))
        quiet_elapsed = (now - last_write) if last_write > 0.0 else 0.0
        if events > min_events and not forwarding and quiet_elapsed >= quiet_sec:
            return last_stats
        if now >= deadline:
            return last_stats
        sleep_fn(poll_sec)


def _run_macos_pass_with_chaos_proxy(
    kind: str,
    app_p: Path,
    bin_p: Path,
    phase_out: Path,
    collage_path: Path,
    tel_p: Path | None,
    profile: str,
    *,
    result: dict[str, Any],
) -> dict[str, Any]:
    """Run live macOS Pebble.app E2E fronted by an ephemeral ChaosProxy."""
    if sys.platform != "darwin":
        result["ok"] = False
        result["status"] = "FAIL"
        result["error"] = "live macOS E2E requires Darwin host"
        return result
    if not app_p.is_dir():
        result["ok"] = False
        result["status"] = "FAIL"
        result["error"] = f"Pebble.app not found at {app_p}"
        return result
    if not bin_p.is_file():
        result["ok"] = False
        result["status"] = "FAIL"
        result["error"] = f"pebble binary not found at {bin_p}"
        return result

    apple_mod = _load_apple_e2e()
    chaos_mod = _load_chaos_proxy()
    perf_only = kind == "perf"
    desktop_bin = shutil.which("agent-desktop")

    phase_out.mkdir(parents=True, exist_ok=True)
    if tel_p is not None:
        tel_p.parent.mkdir(parents=True, exist_ok=True)

    sandbox_dir = Path(tempfile.mkdtemp(prefix=f"pebble-apple-chaos-{profile}-"))
    hub_port = _validate_port(int(apple_mod.allocate_free_port("127.0.0.1")))
    token = "rt_" + secrets.token_hex(12)
    hub_url = f"http://127.0.0.1:{hub_port}"
    pebble_proc: subprocess.Popen[bytes] | None = None
    proxy: Any = None
    spawned_pid: int | None = None

    report: dict[str, Any] = {
        "baseUrl": "",
        "hubUrl": hub_url,
        "port": hub_port,
        "botId": DEFAULT_BOT_ID,
        "perfOnly": perf_only,
        "networkProfile": profile,
        "telemetryFile": str(tel_p) if tel_p is not None else "",
        "phases": {},
        "axLatenciesMs": [],
        "streamProgression": {},
        "proxyStats": {},
        "errors": [],
        "ok": False,
    }

    try:
        (sandbox_dir / "config").mkdir(parents=True, exist_ok=True)
        (sandbox_dir / "state" / "messages").mkdir(parents=True, exist_ok=True)
        (sandbox_dir / "workspaces" / DEFAULT_BOT_ID).mkdir(parents=True, exist_ok=True)
        acp_script = sandbox_dir / "fake_acp.py"
        acp_script.write_text(apple_mod.ACP_RESPONDER_SOURCE, encoding="utf-8")
        acp_script.chmod(0o755)
        cfg_path = sandbox_dir / "config" / "bots.json"
        cfg_path.write_text(
            json.dumps(apple_mod.build_sandbox_config(hub_port, token, sandbox_dir, acp_script), indent=2) + "\n",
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
        try:
            pebble_proc = subprocess.Popen(
                [str(bin_p.resolve()), "serve", "-config", str(cfg_path)],
                cwd=str(sandbox_dir),
                env=env,
                stdin=subprocess.DEVNULL,
                stdout=log_fp,
                stderr=subprocess.STDOUT,
            )
        finally:
            log_fp.close()

        if not _default_wait_ready(hub_url, pebble_proc, 15.0):
            raise RuntimeError(f"isolated pebble serve failed to become ready at {hub_url}/healthz")

        proxy = chaos_mod.ChaosProxy(hub_url, profile=profile).start()
        proxy_url = proxy.url
        report["baseUrl"] = proxy_url
        report["proxyPort"] = proxy.port
        result["proxyUrl"] = proxy_url
        result["proxyPort"] = proxy.port

        app_abs = str(app_p.resolve())
        exec_prefix = f"{app_abs}/Contents/MacOS/"
        before_pids = apple_mod.list_app_pids(exec_prefix)
        before_wids = apple_mod.list_window_ids(desktop_bin) if (desktop_bin and not perf_only) else set()
        cmd_file = sandbox_dir / "macos_cmd.json"
        ack_file = sandbox_dir / "macos_ack.json"
        cmd_file.write_text('{"seq":0,"url":""}\n', encoding="utf-8")
        ack_file.write_text('{"seq":0,"ok":true,"url":""}\n', encoding="utf-8")

        open_cmd = [
            "open", "-g", "-n", "-F", app_abs,
            "--env", f"PEBBLE_REGRESSION_URL={proxy_url}",
            "--env", f"PEBBLE_REGRESSION_TOKEN={token}",
            "--env", "PEBBLE_REGRESSION_THEME=dark",
            "--env", "PEBBLE_REGRESSION_LANG=en",
            "--env", f"PEBBLE_REGRESSION_ROUTE=pebble://bot/{DEFAULT_BOT_ID}",
            "--env", f"PEBBLE_REGRESSION_CMD_FILE={cmd_file}",
            "--env", f"PEBBLE_REGRESSION_ACK_FILE={ack_file}",
        ]
        if tel_p is not None:
            open_cmd.extend(["--env", f"PEBBLE_STREAMLAB_TELEMETRY_FILE={tel_p}"])
        subprocess.run(open_cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        win_id = ""
        wait_deadline = time.monotonic() + 20.0
        while time.monotonic() < wait_deadline:
            if spawned_pid is None:
                new_pids = apple_mod.list_app_pids(exec_prefix) - before_pids
                if new_pids:
                    spawned_pid = sorted(new_pids)[0]
            if desktop_bin and not perf_only:
                new_wids = apple_mod.list_window_ids(desktop_bin) - before_wids
                if new_wids:
                    win_id = sorted(new_wids)[0]
                    break
            elif spawned_pid is not None:
                break
            time.sleep(0.25)
        if not win_id and not perf_only:
            raise RuntimeError("timed out locating spawned regression Pebble.app window")

        time.sleep(2.0)
        # Wait for Pebble.app to establish its initial SSE stream through ChaosProxy
        # so Turn 1 telemetry and fault injection always capture the active chat view.
        sse_deadline = time.monotonic() + 10.0
        while time.monotonic() < sse_deadline:
            st = proxy.stats()
            if int(st.get("sse_streams", 0)) >= 1 and int(st.get("requests", 0)) >= 4:
                break
            time.sleep(0.15)
        time.sleep(1.5)
        if spawned_pid is not None:
            activated = activate_macos_window(spawned_pid)
            report["frontmostActivated"] = activated
            if activated and perf_only:
                time.sleep(0.25)

        if perf_only:
            report["phases"]["pre_send_idle"] = {"captured": False, "skippedForPerfOnly": True, "axLatencyMs": 0.0}
        else:
            assert desktop_bin is not None
            _, lat1 = apple_mod.ad_snapshot(desktop_bin, win_id)
            report["axLatenciesMs"].append({"phase": "pre_send_idle", "ms": round(lat1, 1)})
            apple_mod.capture_screenshot(desktop_bin, win_id, phase_out / "phase1_pre_send_idle.png")
            report["phases"]["pre_send_idle"] = {
                "captured": (phase_out / "phase1_pre_send_idle.png").is_file(),
                "axLatencyMs": round(lat1, 1),
            }

        def send_turn(prompt_text: str) -> str:
            apple_mod.http_json(
                f"{proxy_url}/api/bots/{DEFAULT_BOT_ID}/message",
                token,
                method="POST",
                body={"message": prompt_text, "source": "mobile", "async": True},
                timeout=10.0,
            )
            return "api-via-chaos-proxy"

        def poll_turn(turn_key: str, marker: str, mid_png: str, post_png: str) -> dict[str, Any]:
            samples: list[int] = []
            latencies: list[float] = []
            mid_captured = False
            deadline_t = time.monotonic() + 30.0
            final_text = ""
            while time.monotonic() < deadline_t:
                msgs_resp = apple_mod.http_json(f"{hub_url}/api/bots/{DEFAULT_BOT_ID}/messages", token, timeout=5.0)
                msgs = msgs_resp.get("messages") if isinstance(msgs_resp, dict) else msgs_resp
                msgs = msgs if isinstance(msgs, list) else []
                bot_resp = apple_mod.http_json(f"{hub_url}/api/bots/{DEFAULT_BOT_ID}", token, timeout=5.0)
                live = (bot_resp.get("liveTurn") or {}) if isinstance(bot_resp, dict) else {}
                live_text = str(live.get("interimText") or live.get("text") or "")
                if live_text:
                    samples.append(len(live_text))
                    if not perf_only and desktop_bin and win_id:
                        _, lat = apple_mod.ad_snapshot(desktop_bin, win_id)
                        latencies.append(round(lat, 1))
                        report["axLatenciesMs"].append({"phase": f"{turn_key}_mid_stream", "ms": round(lat, 1)})
                        if not mid_captured:
                            apple_mod.capture_screenshot(desktop_bin, win_id, phase_out / mid_png)
                            mid_captured = True
                for m in msgs:
                    if isinstance(m, dict) and m.get("role") == "assistant" and marker in str(m.get("text") or ""):
                        final_text = str(m.get("text") or "")
                        break
                if final_text:
                    samples.append(len(final_text))
                    break
                time.sleep(0.18)
            time.sleep(0.5)
            if not perf_only and desktop_bin and win_id:
                apple_mod.capture_screenshot(desktop_bin, win_id, phase_out / post_png)
            return {
                "completed": bool(final_text),
                "finalLen": len(final_text),
                "midCaptured": mid_captured,
                "samples": samples,
                "progression": apple_mod.validate_stream_progression(samples),
                "maxAxLatencyMs": max(latencies) if latencies else 0.0,
            }

        sse_quiet_sec = max(0.8, (proxy.config.stall_ms / 1000.0) + 0.5) if proxy.config.stall_ms > 0.0 else 0.8
        t1_events_before = int(proxy.stats().get("sse_events_forwarded", 0))
        t1_driver = send_turn("Round-trip Turn 1: stream response smoothly")
        t1 = poll_turn("turn1", "TURN_1_COMPLETE", "phase2_turn1_mid_stream.png", "phase3_turn1_post_commit.png")
        t1_drain = wait_for_proxy_sse_drain(proxy, min_events=t1_events_before, quiet_sec=sse_quiet_sec, timeout_sec=35.0)
        t1["driver"] = t1_driver
        t1["sseEventsAfterDrain"] = int(t1_drain.get("sse_events_forwarded", 0))
        report["phases"]["turn1"] = t1

        t2_events_before = int(t1_drain.get("sse_events_forwarded", 0))
        t2_driver = send_turn("Round-trip Turn 2: confirm clean transition")
        t2 = poll_turn("turn2", "TURN_2_COMPLETE", "phase4_turn2_mid_stream.png", "phase5_turn2_post_commit.png")
        t2_drain = wait_for_proxy_sse_drain(proxy, min_events=t2_events_before, quiet_sec=sse_quiet_sec, timeout_sec=35.0)
        t2["driver"] = t2_driver
        t2["sseEventsAfterDrain"] = int(t2_drain.get("sse_events_forwarded", 0))
        report["phases"]["turn2"] = t2

        time.sleep(0.5)
        proxy_stats = proxy.stats()
        report["proxyStats"] = proxy_stats
        report["ok"] = bool(t1["completed"] and t2["completed"])
        (phase_out / "report.json").write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

        result["proxyStats"] = proxy_stats
        result["reportPath"] = str(phase_out / "report.json")
        result["ok"] = report["ok"]
        result["status"] = "PASS" if report["ok"] else "FAIL"
        result["returnCode"] = 0 if report["ok"] else 1

        if kind == "visual_burst":
            stage_pngs = [phase_out / f"{phase}.png" for phase in FIVE_STAGE_PHASES]
            captured = [str(p) for p in stage_pngs if p.is_file() and p.stat().st_size > 0]
            result["screenshotsCaptured"] = captured
            if captured:
                col = _build_horizontal_collage(
                    [Path(p) for p in captured],
                    collage_path,
                    title=f"macOS Pebble.app 5-Stage StreamLab ({profile})",
                    subtitle="visual_burst",
                )
                result["collage"] = col
                if col.get("ok"):
                    result["collagePath"] = col["path"]

        if tel_p is not None and tel_p.is_file():
            result["telemetrySummary"] = summarize_apple_telemetry(tel_p)

        return result
    except Exception as exc:
        report["errors"].append(str(exc))
        if proxy is not None:
            report["proxyStats"] = proxy.stats()
            result["proxyStats"] = report["proxyStats"]
        try:
            (phase_out / "report.json").write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        except OSError:
            pass
        result["ok"] = False
        result["status"] = "FAIL"
        result["error"] = str(exc)
        return result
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
        if proxy is not None:
            try:
                proxy.stop()
            except Exception:
                pass
        if pebble_proc is not None and pebble_proc.poll() is None:
            pebble_proc.terminate()
            try:
                pebble_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                pebble_proc.kill()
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


def run_macos_pass(
    pass_kind: str,
    app_path: str | Path,
    pebble_bin: str | Path,
    out_dir: str | Path,
    telemetry_file: str | Path | None = None,
    *,
    network_profile: str = "none",
    cmd_runner: CommandRunner | None = None,
    dry_run: bool = False,
    timeout: float = 180.0,
) -> dict[str, Any]:
    """Run one StreamLab pass for macOS Pebble.app via scripts/apple-chat-roundtrip-e2e.py (or ChaosProxy)."""
    kind = _validate_pass_kind(pass_kind)
    chaos_mod = _load_chaos_proxy()
    profile = chaos_mod.validate_network_profile(network_profile)
    app_p = Path(app_path)
    bin_p = Path(pebble_bin)
    out_p = Path(out_dir)
    tel_p = Path(telemetry_file) if telemetry_file else None
    phase_out = out_p / "macos_roundtrip" if kind == "visual_burst" else out_p / "macos_perf"

    cmd = [
        sys.executable,
        str(APPLE_E2E_SCRIPT),
        "--app",
        str(app_p),
        "--bin",
        str(bin_p),
        "--out-dir",
        str(phase_out),
    ]
    if kind == "perf":
        cmd.append("--perf-only")
    if tel_p is not None:
        cmd.extend(["--telemetry-file", str(tel_p)])

    collage_path = out_p / "collage_macos.png"
    result: dict[str, Any] = {
        "platform": "macos",
        "passKind": kind,
        "networkProfile": profile,
        "command": cmd,
        "outDir": str(phase_out),
        "telemetryFile": str(tel_p) if tel_p is not None else "",
        "screenshotsCaptured": [],
        "collagePath": "",
        "ok": False,
        "dryRun": dry_run,
    }

    if dry_run:
        result["ok"] = True
        result["status"] = "DRY_RUN"
        return result

    if profile != "none" and cmd_runner is None:
        return _run_macos_pass_with_chaos_proxy(
            kind,
            app_p,
            bin_p,
            phase_out,
            collage_path,
            tel_p,
            profile,
            result=result,
        )

    phase_out.mkdir(parents=True, exist_ok=True)
    if tel_p is not None:
        tel_p.parent.mkdir(parents=True, exist_ok=True)

    runner = cmd_runner or _default_cmd_runner
    proc_res = runner(cmd, timeout)
    result["returnCode"] = proc_res.returncode
    result["stdoutTail"] = (proc_res.stdout or "")[-1200:]
    result["stderrTail"] = (proc_res.stderr or "")[-1200:]
    result["ok"] = proc_res.returncode == 0
    result["status"] = "PASS" if proc_res.returncode == 0 else "FAIL"

    if kind == "visual_burst":
        stage_pngs = [phase_out / f"{phase}.png" for phase in FIVE_STAGE_PHASES]
        captured = [str(p) for p in stage_pngs if p.is_file() and p.stat().st_size > 0]
        result["screenshotsCaptured"] = captured
        if captured:
            col = _build_horizontal_collage(
                [Path(p) for p in captured],
                collage_path,
                title="macOS Pebble.app 5-Stage StreamLab",
                subtitle="visual_burst",
            )
            result["collage"] = col
            if col.get("ok"):
                result["collagePath"] = col["path"]

    if tel_p is not None and tel_p.is_file():
        result["telemetrySummary"] = summarize_apple_telemetry(tel_p)

    return result


def _scenario_prompt_for_case(case_id: str) -> str:
    try:
        scenarios_mod = _load_scenarios()
        spec = scenarios_mod.get_scenario(case_id)
        return f"[SCENARIO:{spec.acp_scenario}] StreamLab {spec.id}: {spec.title}"
    except Exception:
        clean = case_id.strip().upper()
        return f"[SCENARIO:HANDOFF_DOUBLE_CHECK] StreamLab {clean}"


def run_ios_sim_pass(
    pass_kind: str,
    udid: str,
    app_path: str | Path | None,
    pebble_bin: str | Path,
    out_dir: str | Path,
    telemetry_file: str | Path | None = None,
    cases: Sequence[str] | None = None,
    *,
    bundle_id: str = DEFAULT_IOS_BUNDLE_ID,
    cmd_runner: CommandRunner | None = None,
    popen_fn: PopenFn | None = None,
    http_fn: HttpJsonFn | None = None,
    wait_ready_fn: WaitReadyFn | None = None,
    sleep_fn: SleepFn = time.sleep,
    cold_launch_warmup_s: float = 3.5,
    dry_run: bool = False,
) -> dict[str, Any]:
    """Run one StreamLab pass on a booted iOS/iPadOS simulator without shutting it down."""
    kind = _validate_pass_kind(pass_kind)
    target_udid = _validate_ios_udid(udid)
    app_p = Path(app_path) if app_path else None
    bin_p = Path(pebble_bin)
    out_p = Path(out_dir)
    tel_p = Path(telemetry_file) if telemetry_file else None
    case_list = tuple(c.strip().upper() for c in (cases or ("ST-01",)) if c.strip())

    apple_mod = _load_apple_e2e()
    port = _validate_port(int(apple_mod.allocate_free_port("127.0.0.1")))
    token = "ios_" + secrets.token_hex(12)
    base_url = f"http://127.0.0.1:{port}"

    launch_env_map = {
        "SIMCTL_CHILD_PEBBLE_REGRESSION_URL": base_url,
        "SIMCTL_CHILD_PEBBLE_REGRESSION_TOKEN": token,
        "SIMCTL_CHILD_PEBBLE_REGRESSION_THEME": "dark",
        "SIMCTL_CHILD_PEBBLE_REGRESSION_LANG": "en",
        "SIMCTL_CHILD_PEBBLE_REGRESSION_ROUTE": f"pebble://bot/{DEFAULT_BOT_ID}",
    }
    if tel_p is not None:
        launch_env_map["SIMCTL_CHILD_PEBBLE_STREAMLAB_TELEMETRY_FILE"] = str(tel_p)

    install_cmd = (
        ["xcrun", "simctl", "install", target_udid, str(app_p)]
        if app_p is not None
        else []
    )
    terminate_cmd = ["xcrun", "simctl", "terminate", target_udid, bundle_id]
    launch_cmd = ["xcrun", "simctl", "launch", target_udid, bundle_id]
    collage_path = out_p / "collage_ios.png"

    result: dict[str, Any] = {
        "platform": "ios",
        "passKind": kind,
        "udid": target_udid,
        "bundleId": bundle_id,
        "port": port,
        "baseUrl": base_url,
        "cases": list(case_list),
        "installCommand": install_cmd,
        "launchCommand": launch_cmd,
        "launchEnvKeys": sorted(launch_env_map.keys()),
        "telemetryFile": str(tel_p) if tel_p is not None else "",
        "screenshotsCaptured": [],
        "collagePath": "",
        "ok": False,
        "dryRun": dry_run,
    }

    if dry_run:
        result["ok"] = True
        result["status"] = "DRY_RUN"
        return result

    runner = cmd_runner or _default_cmd_runner
    spawner = popen_fn or subprocess.Popen
    http_call = http_fn or apple_mod.http_json
    wait_ready = wait_ready_fn or _default_wait_ready

    out_p.mkdir(parents=True, exist_ok=True)
    if tel_p is not None:
        tel_p.parent.mkdir(parents=True, exist_ok=True)

    sandbox_dir = Path(tempfile.mkdtemp(prefix="pebble-streamlab-ios-"))
    hub_proc: Any = None
    captured_paths: list[Path] = []
    phase_idx = 0

    def _capture_stage(stage_name: str) -> None:
        if kind != "visual_burst":
            return
        png_path = out_p / f"{stage_name}.png"
        shot_cmd = ["xcrun", "simctl", "io", target_udid, "screenshot", str(png_path)]
        res = runner(shot_cmd, 30.0)
        if res.returncode == 0 and png_path.is_file() and png_path.stat().st_size > 0:
            captured_paths.append(png_path)

    try:
        (sandbox_dir / "config").mkdir(parents=True, exist_ok=True)
        (sandbox_dir / "state" / "messages").mkdir(parents=True, exist_ok=True)
        (sandbox_dir / "workspaces" / DEFAULT_BOT_ID).mkdir(parents=True, exist_ok=True)

        acp_script = MOCK_STREAM_ACP_SCRIPT if MOCK_STREAM_ACP_SCRIPT.is_file() else (sandbox_dir / "fake_acp.py")
        if not acp_script.is_file():
            acp_script.write_text(apple_mod.ACP_RESPONDER_SOURCE, encoding="utf-8")
            acp_script.chmod(0o755)

        cfg = apple_mod.build_sandbox_config(port, token, sandbox_dir, acp_script)
        cfg_path = sandbox_dir / "config" / "bots.json"
        cfg_path.write_text(json.dumps(cfg, indent=2) + "\n", encoding="utf-8")

        hub_env = dict(os.environ)
        for k in (
            "PEBBLE_API_TOKEN",
            "BOT_HUB_API_TOKEN",
            "PEBBLE_HUB_URL",
            "BOT_HUB_URL",
            "PEBBLE_CONFIG",
            "BOT_HUB_CONFIG",
            "PEBBLE_WEB_DIST_DIR",
        ):
            hub_env.pop(k, None)

        log_fp = (sandbox_dir / "pebble.log").open("wb")
        try:
            hub_proc = spawner(
                [str(bin_p.resolve()), "serve", "-config", str(cfg_path)],
                cwd=str(sandbox_dir),
                env=hub_env,
                stdin=subprocess.DEVNULL,
                stdout=log_fp,
                stderr=subprocess.STDOUT,
            )
        finally:
            log_fp.close()

        if not wait_ready(base_url, hub_proc, 15.0):
            raise RuntimeError(f"isolated pebble serve failed to become ready at {base_url}/healthz")

        if app_p is not None and app_p.exists():
            inst_res = runner(install_cmd, 60.0)
            if inst_res.returncode != 0:
                raise RuntimeError(f"simctl install failed: {inst_res.stderr or inst_res.stdout}")

        # Best-effort terminate any prior running instance (never shuts down simulator)
        runner(terminate_cmd, 15.0)

        env_prefix_cmd = ["env"] + [f"{k}={v}" for k, v in launch_env_map.items()] + launch_cmd
        launch_res = runner(env_prefix_cmd, 30.0)
        if launch_res.returncode != 0:
            raise RuntimeError(f"simctl launch failed: {launch_res.stderr or launch_res.stdout}")

        # Allow freshly launched iOS Simulator app to finish SwiftUI/Metal cold boot
        # and initial Hub/SSE handshake before ST-01 streaming begins.
        if cold_launch_warmup_s > 0:
            sleep_fn(float(cold_launch_warmup_s))
        if kind == "visual_burst":
            _capture_stage(FIVE_STAGE_PHASES[0])
            phase_idx = 1

        case_results: list[dict[str, Any]] = []
        for case_id in case_list:
            prompt = _scenario_prompt_for_case(case_id)
            http_call(
                f"{base_url}/api/bots/{DEFAULT_BOT_ID}/message",
                token,
                method="POST",
                body={"message": prompt, "source": "mobile", "async": True},
            )
            sleep_fn(0.4)
            if kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
                _capture_stage(FIVE_STAGE_PHASES[phase_idx])
                phase_idx += 1

            # Poll briefly until liveTurn ends or timeout
            completed = False
            for _ in range(40):
                try:
                    bot_resp = http_call(f"{base_url}/api/bots/{DEFAULT_BOT_ID}", token)
                    live = (bot_resp.get("liveTurn") or {}) if isinstance(bot_resp, dict) else {}
                    if not live.get("active") and not live.get("interimText"):
                        completed = True
                        break
                except Exception:
                    pass
                sleep_fn(0.25)

            if kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
                _capture_stage(FIVE_STAGE_PHASES[phase_idx])
                phase_idx += 1

            case_results.append({"caseId": case_id, "prompt": prompt, "completed": completed})

        # Ensure remaining visual stages are captured up to 5
        while kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
            _capture_stage(FIVE_STAGE_PHASES[phase_idx])
            phase_idx += 1

        result["caseResults"] = case_results
        result["screenshotsCaptured"] = [str(p) for p in captured_paths]
        if kind == "visual_burst" and captured_paths:
            col = _build_horizontal_collage(
                captured_paths,
                collage_path,
                title=f"iOS Simulator ({target_udid[:8]}) 5-Stage StreamLab",
                subtitle="visual_burst",
            )
            result["collage"] = col
            if col.get("ok"):
                result["collagePath"] = col["path"]

        if tel_p is not None and tel_p.is_file():
            result["telemetrySummary"] = summarize_apple_telemetry(tel_p)

        result["ok"] = True
        result["status"] = "PASS"
        return result
    except Exception as exc:
        result["ok"] = False
        result["status"] = "FAIL"
        result["error"] = str(exc)
        return result
    finally:
        # Always terminate the app and hub, NEVER shut down the simulator.
        try:
            runner(terminate_cmd, 15.0)
        except Exception:
            pass
        if hub_proc is not None and getattr(hub_proc, "poll", lambda: 0)() is None:
            try:
                hub_proc.terminate()
                hub_proc.wait(timeout=5)
            except Exception:
                try:
                    hub_proc.kill()
                except Exception:
                    pass
        shutil.rmtree(sandbox_dir, ignore_errors=True)
