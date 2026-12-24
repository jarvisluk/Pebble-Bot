#!/usr/bin/env python3
"""Execution drivers for Web (Playwright) and Android (adb/gfxinfo) in StreamLab.

Supports two isolated pass kinds matching apple_driver.py:
  - "perf": zero screenshots, pure telemetry collection into pebble.streamlab.v1 JSONL.
  - "visual_burst": 5-phase keyframe screenshots + horizontal collage PNG.

All subprocess, Playwright, and HTTP hooks are injectable so offline unit tests
can exercise both platforms without real devices, browsers, or live hubs.
"""
from __future__ import annotations

import importlib.util
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
from typing import Any, Callable, Sequence

STREAMLAB_DIR = Path(__file__).resolve().parent
REPO_ROOT = STREAMLAB_DIR.parents[1]
SCRIPTS_DIR = REPO_ROOT / "scripts"
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import android_gfxinfo  # noqa: E402
import apple_driver  # noqa: E402
import contracts  # noqa: E402

FORBIDDEN_PORTS = frozenset({3789})
VALID_PASS_KINDS = ("perf", "visual_burst")
DEFAULT_ANDROID_PACKAGE = android_gfxinfo.DEFAULT_PACKAGE  # "ai.pebble.android"
DEFAULT_BOT_ID = apple_driver.DEFAULT_BOT_ID
FIVE_STAGE_PHASES = apple_driver.FIVE_STAGE_PHASES
MOCK_STREAM_ACP_SCRIPT = SCRIPTS_DIR / "fixtures" / "mock_stream_acp.py"
APPLE_E2E_SCRIPT = SCRIPTS_DIR / "apple-chat-roundtrip-e2e.py"

AndroidCmdRunner = Callable[[list[str], bool], subprocess.CompletedProcess[Any]]
WebPlaywrightRunner = Callable[[dict[str, Any]], dict[str, Any]]
PopenFn = Callable[..., Any]
HttpJsonFn = Callable[..., Any]
WaitReadyFn = Callable[[str, Any, float], bool]
SleepFn = Callable[[float], None]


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


def has_playwright() -> bool:
    """Return True if Python Playwright package is importable."""
    try:
        return importlib.util.find_spec("playwright") is not None
    except Exception:
        return False


def resolve_web_dist_dir(web_dir: str | Path | None = None) -> Path | None:
    """Resolve an existing built Web dist directory containing index.html."""
    candidates: list[Path] = []
    if web_dir:
        base = Path(web_dir)
        candidates.extend([base / "dist", base / "internal" / "web" / "dist", base])
    else:
        candidates.extend([
            REPO_ROOT / "internal" / "web" / "dist",
            REPO_ROOT / "web" / "dist",
        ])

    for cand in candidates:
        if cand.is_dir() and (cand / "index.html").is_file():
            return cand.resolve()
    return None


def make_web_telemetry_record(
    *,
    scenario: str,
    run_id: str,
    ts_mono_ms: float,
    kind: str = "frame",
    frame_delta_ms: float = 0.0,
    live_chars: int = 0,
    live_char_gain: int = 0,
    live_bubble_height_px: float = 0.0,
    anchor_id: str = "",
    anchor_top_px: float = 0.0,
    anchor_drift_px: float = 0.0,
    duplicate: bool = False,
    blank_after_live: bool = False,
    long_task_ms: float = 0.0,
    meta: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """Build a schema-valid pebble.streamlab.v1 telemetry record for Web."""
    return {
        "schema": contracts.SCHEMA_VERSION,
        "platform": "web",
        "scenario": str(scenario or "ST-01"),
        "runId": str(run_id or "streamlab-web"),
        "tsMonoMs": round(float(ts_mono_ms), 3),
        "kind": str(kind),
        "frameDeltaMs": round(float(frame_delta_ms), 3),
        "liveChars": int(live_chars),
        "liveCharGain": int(live_char_gain),
        "liveBubbleHeightPx": round(float(live_bubble_height_px), 2),
        "anchorId": str(anchor_id),
        "anchorTopPx": round(float(anchor_top_px), 2),
        "anchorDriftPx": round(float(anchor_drift_px), 2),
        "duplicate": bool(duplicate),
        "blankAfterLive": bool(blank_after_live),
        "longTaskMs": round(float(long_task_ms), 3),
        "meta": dict(meta or {}),
    }


def write_web_telemetry_jsonl(records: Sequence[dict[str, Any]], path: str | Path) -> Path:
    """Write Web telemetry records to UTF-8 JSONL."""
    out_path = Path(path)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    with out_path.open("w", encoding="utf-8") as fh:
        for rec in records:
            fh.write(json.dumps(rec, ensure_ascii=False, separators=(",", ":")) + "\n")
    return out_path


def _default_playwright_probe(ctx: dict[str, Any]) -> dict[str, Any]:
    """Run headless Chromium via Playwright against an isolated Hub + Web dist."""
    from playwright.sync_api import sync_playwright  # type: ignore[import-not-found]

    pass_kind: str = ctx["passKind"]
    base_url: str = ctx["baseUrl"]
    token: str = ctx["token"]
    out_dir = Path(ctx["outDir"])
    cases: list[str] = list(ctx["cases"])
    run_id: str = ctx["runId"]
    records: list[dict[str, Any]] = []
    screenshots: list[str] = []

    url = f"{base_url}/?token={token}"
    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        try:
            page = browser.new_page(viewport={"width": 1280, "height": 800})
            page.add_init_script(
                """
                window.__pebbleStreamlab = { frames: [], longTasks: [], handoffs: [], t0: performance.now() };
                try {
                  const obs = new PerformanceObserver((list) => {
                    for (const entry of list.getEntries()) {
                      window.__pebbleStreamlab.longTasks.push({
                        tsMonoMs: Math.max(0, entry.startTime - window.__pebbleStreamlab.t0),
                        longTaskMs: entry.duration || 0,
                      });
                    }
                  });
                  obs.observe({ entryTypes: ['longtask'] });
                } catch (_) {}
                let lastTs = performance.now();
                function tick(now) {
                  const delta = now - lastTs;
                  lastTs = now;
                  if (delta > 0 && window.__pebbleStreamlab.frames.length < 1800) {
                    window.__pebbleStreamlab.frames.push({
                      tsMonoMs: Math.max(0, now - window.__pebbleStreamlab.t0),
                      frameDeltaMs: delta,
                    });
                  }
                  requestAnimationFrame(tick);
                }
                requestAnimationFrame(tick);
                """
            )
            page.goto(url, wait_until="networkidle", timeout=20_000)
            # Authenticate via Access Token form when Web UI does not consume ?token=.
            try:
                sign_in_btn = page.get_by_role("button", name="Sign In").first
                sign_in_btn.wait_for(state="visible", timeout=4000)
                token_inp = page.locator("input[type='password'], input[type='text']").first
                token_inp.wait_for(state="visible", timeout=2000)
                token_inp.fill(token)
                sign_in_btn.click()
                page.wait_for_timeout(1500)
            except Exception:
                pass
            # Dismiss first-run onboarding modal ("Choose Your Default AI Tool") if present.
            try:
                skip_btn = page.get_by_role("button", name="Skip").first
                skip_btn.wait_for(state="visible", timeout=4000)
                skip_btn.click()
                page.wait_for_timeout(1000)
            except Exception:
                pass
            # Click roundtrip-bot in sidebar if present so live SSE stream renders in chat view.
            try:
                bot_btn = page.locator("text=Roundtrip Bot").first
                bot_btn.wait_for(state="visible", timeout=4000)
                bot_btn.click()
                page.wait_for_timeout(800)
            except Exception:
                pass

            http_call = ctx.get("httpFn") or apple_driver._load_apple_e2e().http_json
            phase_idx = 0
            if pass_kind == "visual_burst":
                shot = out_dir / f"{FIVE_STAGE_PHASES[phase_idx]}.png"
                page.screenshot(path=str(shot), full_page=False)
                screenshots.append(str(shot))
                phase_idx += 1

            for case_id in cases:
                prompt = apple_driver._scenario_prompt_for_case(case_id)
                try:
                    http_call(
                        f"{base_url}/api/bots/{DEFAULT_BOT_ID}/message",
                        token,
                        method="POST",
                        body={"message": prompt, "source": "web", "async": True},
                    )
                except Exception:
                    pass
                page.wait_for_timeout(450)
                if pass_kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
                    shot = out_dir / f"{FIVE_STAGE_PHASES[phase_idx]}.png"
                    page.screenshot(path=str(shot), full_page=False)
                    screenshots.append(str(shot))
                    phase_idx += 1
                # Poll briefly until liveTurn finishes so Web renders full stream + handoff.
                for _ in range(30):
                    try:
                        bot_resp = http_call(f"{base_url}/api/bots/{DEFAULT_BOT_ID}", token)
                        live = (bot_resp.get("liveTurn") or {}) if isinstance(bot_resp, dict) else {}
                        if not live.get("active") and not live.get("interimText"):
                            break
                    except Exception:
                        break
                    page.wait_for_timeout(200)
                page.evaluate(
                    """(label) => {
                      const st = window.__pebbleStreamlab;
                      if (st) st.handoffs.push({ tsMonoMs: Math.max(0, performance.now() - st.t0), label });
                    }""",
                    f"{case_id}:handoff",
                )
                if pass_kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
                    shot = out_dir / f"{FIVE_STAGE_PHASES[phase_idx]}.png"
                    page.screenshot(path=str(shot), full_page=False)
                    screenshots.append(str(shot))
                    phase_idx += 1

            while pass_kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
                shot = out_dir / f"{FIVE_STAGE_PHASES[phase_idx]}.png"
                page.screenshot(path=str(shot), full_page=False)
                screenshots.append(str(shot))
                phase_idx += 1

            if pass_kind == "perf":
                raw = page.evaluate("() => window.__pebbleStreamlab || { frames: [], longTasks: [], handoffs: [] }")
                scenario = cases[0] if cases else "ST-01"
                for fr in raw.get("frames") or []:
                    delta = float(fr.get("frameDeltaMs") or 0.0)
                    if delta > 0.0:
                        records.append(
                            make_web_telemetry_record(
                                scenario=scenario,
                                run_id=run_id,
                                ts_mono_ms=float(fr.get("tsMonoMs") or 0.0),
                                kind="frame",
                                frame_delta_ms=delta,
                            )
                        )
                for lt in raw.get("longTasks") or []:
                    lt_ms = float(lt.get("longTaskMs") or 0.0)
                    if lt_ms > 0.0:
                        records.append(
                            make_web_telemetry_record(
                                scenario=scenario,
                                run_id=run_id,
                                ts_mono_ms=float(lt.get("tsMonoMs") or 0.0),
                                kind="longtask",
                                long_task_ms=lt_ms,
                            )
                        )
                for ho in raw.get("handoffs") or []:
                    records.append(
                        make_web_telemetry_record(
                            scenario=scenario,
                            run_id=run_id,
                            ts_mono_ms=float(ho.get("tsMonoMs") or 0.0),
                            kind="handoff",
                            meta={"label": str(ho.get("label") or "handoff")},
                        )
                    )
                kind_order = {"frame": 0, "longtask": 1, "handoff": 2}
                records.sort(key=lambda r: (float(r.get("tsMonoMs") or 0.0), kind_order.get(str(r.get("kind")), 9)))
        finally:
            browser.close()

    return {"records": records, "screenshots": screenshots}


def _start_isolated_hub(
    pebble_bin: Path,
    *,
    web_dist: Path | None,
    popen_fn: PopenFn | None,
    wait_ready_fn: WaitReadyFn | None,
) -> tuple[Any, Path, int, str, str]:
    """Start an isolated loopback `pebble serve` process never touching port 3789."""
    apple_mod = apple_driver._load_apple_e2e()
    port = _validate_port(int(apple_mod.allocate_free_port("127.0.0.1")))
    token = "sl_" + secrets.token_hex(12)
    base_url = f"http://127.0.0.1:{port}"
    sandbox_dir = Path(tempfile.mkdtemp(prefix="pebble-streamlab-hub-"))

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
    if web_dist is not None:
        hub_env["PEBBLE_WEB_DIST_DIR"] = str(web_dist)

    spawner = popen_fn or subprocess.Popen
    wait_ready = wait_ready_fn or apple_driver._default_wait_ready

    log_fp = (sandbox_dir / "pebble.log").open("wb")
    try:
        hub_proc = spawner(
            [str(pebble_bin.resolve()), "serve", "-config", str(cfg_path)],
            cwd=str(sandbox_dir),
            env=hub_env,
            stdin=subprocess.DEVNULL,
            stdout=log_fp,
            stderr=subprocess.STDOUT,
        )
    finally:
        log_fp.close()

    if not wait_ready(base_url, hub_proc, 15.0):
        _stop_isolated_hub(hub_proc, sandbox_dir)
        raise RuntimeError(f"isolated pebble serve failed to become ready at {base_url}/healthz")

    return hub_proc, sandbox_dir, port, token, base_url


def _stop_isolated_hub(hub_proc: Any, sandbox_dir: Path | None) -> None:
    if hub_proc is not None and getattr(hub_proc, "poll", lambda: 0)() is None:
        try:
            hub_proc.terminate()
            hub_proc.wait(timeout=5)
        except Exception:
            try:
                hub_proc.kill()
            except Exception:
                pass
    if sandbox_dir is not None:
        shutil.rmtree(sandbox_dir, ignore_errors=True)


def run_web_pass(
    pass_kind: str,
    out_dir: str | Path,
    telemetry_file: str | Path | None = None,
    cases: Sequence[str] | None = None,
    *,
    web_dir: str | Path | None = None,
    pebble_bin: str | Path | None = None,
    playwright_runner: WebPlaywrightRunner | None = None,
    has_playwright_fn: Callable[[], bool] | None = None,
    popen_fn: PopenFn | None = None,
    wait_ready_fn: WaitReadyFn | None = None,
    run_id: str = "streamlab-web",
    dry_run: bool = False,
) -> dict[str, Any]:
    """Run one StreamLab pass for Web (soft-trend baseline via Playwright Chromium)."""
    kind = _validate_pass_kind(pass_kind)
    out_p = Path(out_dir)
    tel_p = Path(telemetry_file) if telemetry_file else None
    case_list = [c.strip().upper() for c in (cases or ("ST-01",)) if c.strip()]
    collage_path = out_p / "collage_web.png"
    web_dist = resolve_web_dist_dir(web_dir)

    result: dict[str, Any] = {
        "platform": "web",
        "passKind": kind,
        "softTrend": True,
        "cases": case_list,
        "webDistDir": str(web_dist) if web_dist is not None else "",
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

    pw_check = has_playwright_fn or has_playwright
    if playwright_runner is None:
        if not pw_check():
            result["ok"] = True
            result["status"] = "SKIPPED"
            result["reason"] = "PLAYWRIGHT_UNAVAILABLE"
            return result
        if web_dist is None:
            result["ok"] = True
            result["status"] = "UNAVAILABLE"
            result["reason"] = "MISSING_WEB_DIST"
            return result

    out_p.mkdir(parents=True, exist_ok=True)
    if tel_p is not None:
        tel_p.parent.mkdir(parents=True, exist_ok=True)

    hub_proc: Any = None
    sandbox_dir: Path | None = None
    port = 0
    token = "mock_web_token"
    base_url = "http://127.0.0.1:0"

    try:
        bin_p = Path(pebble_bin) if pebble_bin else None
        if bin_p is not None and (bin_p.is_file() or popen_fn is not None):
            hub_proc, sandbox_dir, port, token, base_url = _start_isolated_hub(
                bin_p,
                web_dist=web_dist,
                popen_fn=popen_fn,
                wait_ready_fn=wait_ready_fn,
            )
            result["port"] = port
            result["baseUrl"] = base_url

        runner_fn = playwright_runner or _default_playwright_probe
        probe_res = runner_fn({
            "passKind": kind,
            "baseUrl": base_url,
            "token": token,
            "outDir": str(out_p),
            "telemetryFile": str(tel_p) if tel_p is not None else "",
            "cases": case_list,
            "runId": run_id,
            "webDistDir": str(web_dist) if web_dist is not None else "",
        })

        records = list(probe_res.get("records") or [])
        if kind == "perf" and tel_p is not None:
            if records:
                write_web_telemetry_jsonl(records, tel_p)
            if tel_p.is_file():
                result["telemetrySummary"] = apple_driver.summarize_apple_telemetry(tel_p)

        if kind == "visual_burst":
            shot_paths = [Path(s) for s in (probe_res.get("screenshots") or []) if Path(s).is_file()]
            result["screenshotsCaptured"] = [str(p) for p in shot_paths]
            if shot_paths:
                col = apple_driver._build_horizontal_collage(
                    shot_paths,
                    collage_path,
                    title="Web (Playwright Chromium) 5-Stage StreamLab",
                    subtitle="visual_burst (soft-trend)",
                )
                result["collage"] = col
                if col.get("ok"):
                    result["collagePath"] = col["path"]

        result["ok"] = True
        result["status"] = "PASS"
        return result
    except Exception as exc:
        result["ok"] = False
        result["status"] = "FAIL"
        result["error"] = str(exc)
        return result
    finally:
        _stop_isolated_hub(hub_proc, sandbox_dir)


def _default_android_runner(cmd: list[str], binary: bool = False) -> subprocess.CompletedProcess[Any]:
    return subprocess.run(cmd, capture_output=True, text=not binary, check=False, timeout=30)


def detect_android_device(
    *,
    android_host: str = "predator",
    android_serial: str = "",
    adb_bin: str = "adb",
    runner: AndroidCmdRunner | None = None,
) -> tuple[str | None, str | None, list[dict[str, str]], list[dict[str, Any]]]:
    """Probe local adb first, then optional SSH host, returning (serial, ssh_host, online_devices, attempts)."""
    adb_runner = runner or _default_android_runner
    attempts: list[dict[str, Any]] = []
    hosts_to_try: list[str | None] = [None]
    clean_host = (android_host or "").strip()
    if clean_host and clean_host.lower() != "local":
        hosts_to_try.append(clean_host)

    wanted_serial = (android_serial or "").strip()

    for ssh_host in hosts_to_try:
        label = ssh_host or "local"
        probe_collector = android_gfxinfo.AndroidGfxInfoCollector(
            serial=None,
            ssh_host=ssh_host,
            adb_bin=adb_bin,
            runner=adb_runner,
        )
        try:
            devices = probe_collector.list_devices()
            online = [d for d in devices if d.get("state") == "device"]
            attempts.append({"host": label, "onlineCount": len(online)})
            if wanted_serial:
                matched = [d for d in online if d.get("serial") == wanted_serial]
                if matched:
                    return wanted_serial, ssh_host, online, attempts
            elif online:
                return online[0]["serial"], ssh_host, online, attempts
        except Exception as exc:
            attempts.append({"host": label, "error": str(exc)})

    return None, None, [], attempts


def run_android_pass(
    pass_kind: str,
    out_dir: str | Path,
    telemetry_file: str | Path | None = None,
    cases: Sequence[str] | None = None,
    *,
    android_host: str = "predator",
    android_serial: str = "",
    android_pkg: str = DEFAULT_ANDROID_PACKAGE,
    pebble_bin: str | Path | None = None,
    adb_bin: str = "adb",
    cmd_runner: AndroidCmdRunner | None = None,
    popen_fn: PopenFn | None = None,
    http_fn: HttpJsonFn | None = None,
    wait_ready_fn: WaitReadyFn | None = None,
    sleep_fn: SleepFn = time.sleep,
    run_id: str = "streamlab-android",
    dry_run: bool = False,
) -> dict[str, Any]:
    """Run one StreamLab pass on a local or SSH-attached Android device via adb/gfxinfo."""
    kind = _validate_pass_kind(pass_kind)
    out_p = Path(out_dir)
    tel_p = Path(telemetry_file) if telemetry_file else None
    case_list = [c.strip().upper() for c in (cases or ("ST-01",)) if c.strip()]
    pkg = (android_pkg or DEFAULT_ANDROID_PACKAGE).strip()
    collage_path = out_p / "collage_android.png"

    result: dict[str, Any] = {
        "platform": "android",
        "passKind": kind,
        "package": pkg,
        "androidHost": android_host,
        "serial": android_serial,
        "sshHost": "",
        "cases": case_list,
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

    adb_runner = cmd_runner or _default_android_runner
    resolved_serial, resolved_ssh_host, online_devices, attempts = detect_android_device(
        android_host=android_host,
        android_serial=android_serial,
        adb_bin=adb_bin,
        runner=adb_runner,
    )
    result["attempts"] = attempts
    result["onlineDevices"] = online_devices

    if not resolved_serial:
        result["ok"] = True
        result["status"] = "SKIPPED"
        result["reason"] = "NO_DEVICE"
        return result

    result["serial"] = resolved_serial
    result["sshHost"] = resolved_ssh_host or ""

    collector = android_gfxinfo.AndroidGfxInfoCollector(
        package=pkg,
        serial=resolved_serial,
        ssh_host=resolved_ssh_host,
        adb_bin=adb_bin,
        runner=adb_runner,
    )

    out_p.mkdir(parents=True, exist_ok=True)
    if tel_p is not None:
        tel_p.parent.mkdir(parents=True, exist_ok=True)

    hub_proc: Any = None
    sandbox_dir: Path | None = None
    captured_paths: list[Path] = []
    phase_idx = 0

    def _capture_stage(stage_name: str) -> None:
        if kind != "visual_burst":
            return
        png_path = out_p / f"{stage_name}.png"
        saved = collector.screencap(png_path)
        if saved.is_file() and saved.stat().st_size > 0:
            captured_paths.append(saved)

    try:
        bin_p = Path(pebble_bin) if pebble_bin else None
        http_call = http_fn
        base_url = ""
        token = ""
        if bin_p is not None and (bin_p.is_file() or popen_fn is not None):
            hub_proc, sandbox_dir, port, token, base_url = _start_isolated_hub(
                bin_p,
                web_dist=None,
                popen_fn=popen_fn,
                wait_ready_fn=wait_ready_fn,
            )
            result["port"] = port
            result["baseUrl"] = base_url
            if http_call is None:
                apple_mod = apple_driver._load_apple_e2e()
                http_call = apple_mod.http_json
            try:
                collector.reverse_port(port, port)
            except Exception as rev_exc:
                result["reverseWarning"] = str(rev_exc)

            # Force-stop and cold-launch MainActivity with DEBUG StreamLab auto-connect Intent.
            try:
                collector._run_text("shell", "am", "force-stop", pkg)
                collector._run_text(
                    "shell", "am", "start", "-W",
                    "-n", f"{pkg}/ai.pebble.android.MainActivity",
                    "--es", "streamlab_hub_url", f"http://127.0.0.1:{port}",
                    "--es", "streamlab_hub_token", token,
                    "--es", "streamlab_bot_id", DEFAULT_BOT_ID,
                    "--ez", "streamlab_reset_state", "true",
                )
                result["launchedApp"] = True
                sleep_fn(3.5)
            except Exception as launch_exc:
                result["launchedApp"] = False
                result["launchWarning"] = str(launch_exc)

        if kind == "perf":
            collector.reset()
        else:
            sleep_fn(0.5)
            _capture_stage(FIVE_STAGE_PHASES[phase_idx])
            phase_idx += 1

        all_records: list[dict[str, Any]] = []
        case_results: list[dict[str, Any]] = []
        for case_idx, case_id in enumerate(case_list):
            prompt = apple_driver._scenario_prompt_for_case(case_id)
            completed = True
            if http_call is not None and base_url:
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
            else:
                sleep_fn(0.5)

            if kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
                _capture_stage(FIVE_STAGE_PHASES[phase_idx])
                phase_idx += 1

            if kind == "perf":
                recs, _summary = collector.collect(
                    scenario=case_id,
                    run_id=run_id,
                    meta={"package": pkg, "serial": resolved_serial, "sshHost": resolved_ssh_host or "local"},
                )
                all_records.extend(recs)
                if case_idx < len(case_list) - 1:
                    collector.reset()
            case_results.append({"caseId": case_id, "prompt": prompt, "completed": completed})

        while kind == "visual_burst" and phase_idx < len(FIVE_STAGE_PHASES):
            _capture_stage(FIVE_STAGE_PHASES[phase_idx])
            phase_idx += 1

        result["caseResults"] = case_results
        if kind == "perf" and tel_p is not None:
            android_gfxinfo.write_jsonl(all_records, tel_p)
            result["telemetrySummary"] = apple_driver.summarize_apple_telemetry(tel_p)

        result["screenshotsCaptured"] = [str(p) for p in captured_paths]
        if kind == "visual_burst" and captured_paths:
            col = apple_driver._build_horizontal_collage(
                captured_paths,
                collage_path,
                title=f"Android ({resolved_serial}) 5-Stage StreamLab",
                subtitle="visual_burst",
            )
            result["collage"] = col
            if col.get("ok"):
                result["collagePath"] = col["path"]

        result["ok"] = True
        result["status"] = "PASS"
        return result
    except Exception as exc:
        result["ok"] = False
        result["status"] = "FAIL"
        result["error"] = str(exc)
        return result
    finally:
        _stop_isolated_hub(hub_proc, sandbox_dir)
