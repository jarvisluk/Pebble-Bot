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


def run_macos_pass(
    pass_kind: str,
    app_path: str | Path,
    pebble_bin: str | Path,
    out_dir: str | Path,
    telemetry_file: str | Path | None = None,
    *,
    cmd_runner: CommandRunner | None = None,
    dry_run: bool = False,
    timeout: float = 180.0,
) -> dict[str, Any]:
    """Run one StreamLab pass for macOS Pebble.app via scripts/apple-chat-roundtrip-e2e.py."""
    kind = _validate_pass_kind(pass_kind)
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
