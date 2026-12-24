#!/usr/bin/env python3
"""Dual-pass four-platform orchestrator and pre-flight checker for Pebble StreamLab.

Pass 1 (perf):
  - Zero screenshots, zero full AX tree dumps.
  - Pure telemetry collection:
    * Web: rAF + longtask (explicitly marked soft_trend=True)
    * macOS / iOS: PEBBLE_STREAMLAB_TELEMETRY_FILE JSONL
    * Android: dumpsys gfxinfo framestats (via android_gfxinfo.py)
  - Feeds perf gate evaluation.

Pass 2 (visual_burst):
  - Burst strip + keyframe screenshots + AX geometry checks.
  - Forbidden copy / empty bubble / card Y-anchor assertions.
  - Cross-device collage via scripts/regression_collage.py.
  - timeline.html report generation via report.py.
  - FPS from Pass 2 is NEVER counted toward the perf gate.
"""
from __future__ import annotations

import dataclasses
from dataclasses import dataclass, field
import importlib.util
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import time
from typing import Any, Callable
import uuid

REPO_ROOT = Path(__file__).resolve().parents[2]
STREAMLAB_DIR = Path(__file__).resolve().parent
SCRIPTS_DIR = REPO_ROOT / "scripts"
E2E_DIR = SCRIPTS_DIR / "e2e"

FORBIDDEN_PORTS = frozenset({3789})
BROKEN_LEGACY_UDIDS = frozenset({"00008130-000C58C236F0001C"})
DEFAULT_OUT_ROOT = Path("/tmp/pebble-streamlab-report")
VALID_TARGETS = ("web", "macos", "ios", "android")
VALID_MODES = ("dual", "perf", "visual")
VALID_HUB_HOSTS = ("local", "mac-mini", "predator")
DEFAULT_CASES = tuple(f"ST-{i:02d}" for i in range(1, 11))

BROWSER_CANDIDATES = (
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/usr/bin/microsoft-edge",
)


def _load_module_from_path(module_name: str, file_path: Path) -> Any:
    """Dynamically load a Python module from an explicit file path."""
    if module_name in sys.modules:
        return sys.modules[module_name]
    parent = str(file_path.parent)
    if parent not in sys.path:
        sys.path.insert(0, parent)
    spec = importlib.util.spec_from_file_location(module_name, str(file_path))
    if spec is None or spec.loader is None:
        raise ImportError(f"unable to load spec for {module_name} from {file_path}")
    mod = importlib.util.module_from_spec(spec)
    sys.modules[module_name] = mod
    spec.loader.exec_module(mod)
    return mod


def load_reused_e2e_helpers() -> dict[str, Any]:
    """Reuse existing E2E infrastructure without re-implementing proxies or CDP clients."""
    cross_mod = _load_module_from_path(
        "pebble_e2e_chat_cross_device_lifecycle",
        E2E_DIR / "chat_cross_device_lifecycle_e2e.py",
    )
    apple_mod = _load_module_from_path(
        "pebble_e2e_apple_chat_roundtrip",
        SCRIPTS_DIR / "apple-chat-roundtrip-e2e.py",
    )
    return {
        "FaultProxy": cross_mod.FaultProxy,
        "HubAPIClient": cross_mod.HubAPIClient,
        "SSEListener": cross_mod.SSEListener,
        "WebCDPClient": cross_mod.WebCDPClient,
        "IOSSimulatorDriver": cross_mod.IOSSimulatorDriver,
        "assert_timeline_consistent": cross_mod.assert_timeline_consistent,
        "allocate_free_port": apple_mod.allocate_free_port,
        "validate_ax_geometry": apple_mod.validate_ax_geometry,
        "validate_stream_progression": apple_mod.validate_stream_progression,
    }


def _try_load_sibling(name: str, required_attrs: tuple[str, ...] = ()) -> tuple[Any | None, str | None]:
    """Load a sibling module under scripts/streamlab if present."""
    path = STREAMLAB_DIR / f"{name}.py"
    if not path.is_file():
        return None, f"missing sibling module: {path.name}"
    try:
        mod = _load_module_from_path(f"streamlab_{name}", path)
    except Exception as exc:  # pragma: no cover - defensive during parallel builds
        return None, f"failed importing {path.name}: {exc}"
    missing = [attr for attr in required_attrs if not hasattr(mod, attr)]
    if missing:
        return None, f"{path.name} missing attributes: {', '.join(missing)}"
    return mod, None


def load_sibling_contracts() -> tuple[Any | None, str | None]:
    return _try_load_sibling(
        "contracts",
        (
            "SCHEMA_VERSION",
            "TelemetryEvent",
            "FrameStatsSummary",
            "GateThresholds",
            "DEFAULT_FORBIDDEN_PATTERNS",
            "load_telemetry_jsonl",
            "summarize_frame_stats",
            "evaluate_perf_gate",
        ),
    )


def load_sibling_scenarios() -> tuple[Any | None, str | None]:
    return _try_load_sibling("scenarios", ("SCENARIO_REGISTRY", "HubScenarioDriver"))


def load_sibling_report() -> tuple[Any | None, str | None]:
    return _try_load_sibling(
        "report",
        ("check_forbidden_copy", "check_empty_bubbles", "check_card_y_anchor", "generate_timeline_html"),
    )


def load_sibling_android_gfxinfo() -> tuple[Any | None, str | None]:
    return _try_load_sibling("android_gfxinfo", ("AndroidGfxInfoCollector", "parse_gfxinfo_framestats"))


# ---------------------------------------------------------------------------
# Sandbox safety: port guard, temp dir guard, process-group cleanup
# ---------------------------------------------------------------------------

def validate_port(port: int) -> int:
    """Strictly forbid port 3789 and require valid unprivileged TCP port."""
    p = int(port)
    if p in FORBIDDEN_PORTS:
        raise ValueError(f"forbidden port {p}: StreamLab must never bind or touch port 3789")
    if not (1024 <= p <= 65535):
        raise ValueError(f"invalid ephemeral port {p}: must be in [1024, 65535]")
    return p


def safe_allocate_port(host: str = "127.0.0.1") -> int:
    """Allocate a free loopback port reusing apple-chat-roundtrip-e2e.allocate_free_port."""
    helpers = load_reused_e2e_helpers()
    allocator = helpers["allocate_free_port"]
    for _ in range(16):
        port = int(allocator(host))
        if port not in FORBIDDEN_PORTS and 1024 <= port <= 65535:
            return port
    raise RuntimeError("unable to allocate a free port outside FORBIDDEN_PORTS (3789)")


def resolve_run_dir(out_root: Path | str = DEFAULT_OUT_ROOT, run_id: str | None = None) -> Path:
    """Resolve an isolated output directory outside the git repository."""
    root = Path(out_root).expanduser().resolve()
    repo = REPO_ROOT.resolve()
    try:
        root.relative_to(repo)
    except ValueError:
        pass
    else:
        raise ValueError(f"refusing to write StreamLab artifacts inside repo: {root}")
    rid = (run_id or f"run-{time.strftime('%Y%m%d-%H%M%S')}-{uuid.uuid4().hex[:6]}").strip()
    return root / rid


def spawn_isolated(
    cmd: list[str],
    *,
    env: dict[str, str] | None = None,
    cwd: Path | str | None = None,
    stdout: Any = subprocess.PIPE,
    stderr: Any = subprocess.PIPE,
) -> subprocess.Popen[str]:
    """Spawn a subprocess in its own process group so cleanup never kills host daemons."""
    return subprocess.Popen(
        cmd,
        env=env,
        cwd=str(cwd) if cwd is not None else None,
        stdout=stdout,
        stderr=stderr,
        text=True,
        start_new_session=True,
    )


def terminate_process_group(proc: subprocess.Popen[Any] | None, timeout: float = 3.0) -> bool:
    """Terminate an isolated subprocess and its entire process group safely."""
    if proc is None:
        return False
    if proc.poll() is not None:
        return True
    try:
        pgid = os.getpgid(proc.pid)
    except ProcessLookupError:
        return True
    except Exception:
        pgid = None

    def _send(sig: int) -> None:
        try:
            if pgid is not None and pgid != os.getpgrp():
                os.killpg(pgid, sig)
            else:
                proc.send_signal(sig)
        except ProcessLookupError:
            pass

    _send(signal.SIGTERM)
    try:
        proc.wait(timeout=timeout)
        return True
    except subprocess.TimeoutExpired:
        _send(signal.SIGKILL)
        try:
            proc.wait(timeout=2.0)
        except subprocess.TimeoutExpired:
            return False
        return True


# ---------------------------------------------------------------------------
# Pre-flight checks (4 platforms)
# ---------------------------------------------------------------------------

CommandRunner = Callable[[list[str], float], subprocess.CompletedProcess[str]]


def _default_cmd_runner(cmd: list[str], timeout: float = 10.0) -> subprocess.CompletedProcess[str]:
    return subprocess.run(cmd, capture_output=True, text=True, timeout=timeout, check=False)


def parse_simctl_booted_json(raw_json: str) -> list[dict[str, str]]:
    """Parse `xcrun simctl list devices booted -j`, excluding broken legacy UDIDs."""
    if not raw_json or not raw_json.strip():
        return []
    try:
        payload = json.loads(raw_json)
    except json.JSONDecodeError:
        return []
    out: list[dict[str, str]] = []
    devices_by_runtime = payload.get("devices") or {}
    if not isinstance(devices_by_runtime, dict):
        return []
    for runtime, devs in devices_by_runtime.items():
        if not isinstance(devs, list):
            continue
        for dev in devs:
            if not isinstance(dev, dict):
                continue
            if dev.get("state") != "Booted":
                continue
            udid = str(dev.get("udid") or "").strip()
            if not udid or udid in BROKEN_LEGACY_UDIDS:
                continue
            out.append({
                "udid": udid,
                "name": str(dev.get("name") or ""),
                "runtime": str(runtime),
                "state": "Booted",
            })
    return out


def parse_adb_devices_output(raw_text: str) -> list[dict[str, str]]:
    """Parse `adb devices -l` output and return only online (`device`) entries."""
    online: list[dict[str, str]] = []
    for line in (raw_text or "").splitlines():
        s = line.strip()
        if not s or s.startswith("List of devices") or s.startswith("* daemon"):
            continue
        parts = s.split()
        if len(parts) < 2:
            continue
        serial, state = parts[0], parts[1]
        if state != "device":
            continue
        meta = " ".join(parts[2:])
        online.append({"serial": serial, "state": state, "meta": meta})
    return online


def find_browser_binary_for_preflight() -> str | None:
    """Locate Edge/Chrome binary without raising."""
    for cand in BROWSER_CANDIDATES:
        if os.path.isfile(cand) and os.access(cand, os.X_OK):
            return cand
    for name in ("google-chrome", "chromium", "chromium-browser", "microsoft-edge"):
        found = shutil.which(name)
        if found:
            return found
    return None


@dataclass
class PreflightResult:
    target: str
    status: str  # READY | SKIPPED | UNAVAILABLE
    host: str
    reason: str = ""
    details: dict[str, Any] = field(default_factory=dict)

    def to_dict(self) -> dict[str, Any]:
        return dataclasses.asdict(self)


def _check_web(host: str) -> PreflightResult:
    binary = find_browser_binary_for_preflight()
    if binary:
        return PreflightResult(target="web", status="READY", host=host, details={"browser": binary})
    return PreflightResult(
        target="web",
        status="UNAVAILABLE",
        host=host,
        reason="NO_BROWSER_BINARY",
        details={"checked": list(BROWSER_CANDIDATES)},
    )


def _check_macos(
    repo_root: Path,
    host: str,
    macos_app: Path | str | None = None,
) -> PreflightResult:
    explicit = str(macos_app).strip() if macos_app is not None else ""
    if explicit:
        app_path = Path(explicit).expanduser().resolve()
        missing_label = "macos-app"
    else:
        app_path = repo_root / "bin" / "Pebble.app"
        missing_label = "bin/Pebble.app"
    ad_bundled = app_path / "Contents" / "Resources" / "bin" / "agent-desktop"
    ad_bin = str(ad_bundled) if (ad_bundled.is_file() and os.access(ad_bundled, os.X_OK)) else shutil.which("agent-desktop")
    details = {
        "appPath": str(app_path),
        "appExists": app_path.exists(),
        "agentDesktop": ad_bin or "",
    }
    if app_path.exists() and ad_bin:
        return PreflightResult(target="macos", status="READY", host=host, details=details)
    missing: list[str] = []
    if not app_path.exists():
        missing.append(missing_label)
    if not ad_bin:
        missing.append("agent-desktop")
    return PreflightResult(
        target="macos",
        status="UNAVAILABLE",
        host=host,
        reason="MISSING_" + "_AND_".join(m.upper().replace("/", "_").replace(".", "_").replace("-", "_") for m in missing),
        details=details,
    )


def _check_ios(ios_host: str, runner: CommandRunner) -> PreflightResult:
    attempts: list[dict[str, Any]] = []
    cmd_local = ["xcrun", "simctl", "list", "devices", "booted", "-j"]
    try:
        res = runner(cmd_local, 10.0)
        booted = parse_simctl_booted_json(res.stdout) if res.returncode == 0 else []
        attempts.append({"host": "local", "rc": res.returncode, "bootedCount": len(booted)})
        if booted:
            return PreflightResult(
                target="ios",
                status="READY",
                host="local",
                details={"booted": booted, "excludedBrokenUdids": sorted(BROKEN_LEGACY_UDIDS), "attempts": attempts},
            )
    except Exception as exc:
        attempts.append({"host": "local", "error": str(exc)})

    if ios_host and ios_host != "local":
        cmd_remote = ["ssh", "-o", "ConnectTimeout=5", ios_host, "xcrun simctl list devices booted -j"]
        try:
            res = runner(cmd_remote, 12.0)
            booted = parse_simctl_booted_json(res.stdout) if res.returncode == 0 else []
            attempts.append({"host": ios_host, "rc": res.returncode, "bootedCount": len(booted)})
            if booted:
                return PreflightResult(
                    target="ios",
                    status="READY",
                    host=ios_host,
                    details={"booted": booted, "excludedBrokenUdids": sorted(BROKEN_LEGACY_UDIDS), "attempts": attempts},
                )
        except Exception as exc:
            attempts.append({"host": ios_host, "error": str(exc)})

    return PreflightResult(
        target="ios",
        status="SKIPPED",
        host=ios_host,
        reason="NO_BOOTED_SIMULATOR",
        details={"excludedBrokenUdids": sorted(BROKEN_LEGACY_UDIDS), "attempts": attempts},
    )


def _check_android(android_host: str, runner: CommandRunner) -> PreflightResult:
    attempts: list[dict[str, Any]] = []
    cmd_local = ["adb", "devices", "-l"]
    try:
        res = runner(cmd_local, 10.0)
        online = parse_adb_devices_output(res.stdout) if res.returncode == 0 else []
        attempts.append({"host": "local", "rc": res.returncode, "onlineCount": len(online)})
        if online:
            return PreflightResult(
                target="android",
                status="READY",
                host="local",
                details={"devices": online, "attempts": attempts},
            )
    except Exception as exc:
        attempts.append({"host": "local", "error": str(exc)})

    if android_host and android_host != "local":
        cmd_remote = ["ssh", "-o", "ConnectTimeout=5", android_host, "adb devices -l"]
        try:
            res = runner(cmd_remote, 12.0)
            online = parse_adb_devices_output(res.stdout) if res.returncode == 0 else []
            attempts.append({"host": android_host, "rc": res.returncode, "onlineCount": len(online)})
            if online:
                return PreflightResult(
                    target="android",
                    status="READY",
                    host=android_host,
                    details={"devices": online, "attempts": attempts},
                )
        except Exception as exc:
            attempts.append({"host": android_host, "error": str(exc)})

    return PreflightResult(
        target="android",
        status="SKIPPED",
        host=android_host,
        reason="NO_DEVICE",
        details={"attempts": attempts},
    )


def preflight_check(
    targets: list[str] | tuple[str, ...],
    *,
    ios_host: str = "mac-mini",
    android_host: str = "predator",
    repo_root: Path = REPO_ROOT,
    macos_app: Path | str | None = None,
    runner: CommandRunner | None = None,
) -> dict[str, dict[str, Any]]:
    """Run four-platform device/toolchain pre-flight checks without disrupting running simulators."""
    cmd_runner = runner or _default_cmd_runner
    results: dict[str, dict[str, Any]] = {}
    for target in targets:
        t = target.strip().lower()
        if t == "web":
            res = _check_web("local")
        elif t == "macos":
            res = _check_macos(repo_root, "local", macos_app=macos_app)
        elif t == "ios":
            res = _check_ios(ios_host, cmd_runner)
        elif t == "android":
            res = _check_android(android_host, cmd_runner)
        else:
            res = PreflightResult(target=t, status="UNAVAILABLE", host="unknown", reason=f"UNKNOWN_TARGET:{t}")
        results[t] = res.to_dict()
    return results


# ---------------------------------------------------------------------------
# Dual-Pass Configuration & State Machine
# ---------------------------------------------------------------------------

@dataclass
class PassSpec:
    name: str  # "perf" | "visual_burst"
    allow_screenshots: bool
    allow_ax_full_dump: bool
    gate_fps: bool
    collectors: dict[str, dict[str, Any]]
    artifacts: list[str]

    def to_dict(self) -> dict[str, Any]:
        return dataclasses.asdict(self)


@dataclass
class DualPassConfig:
    run_id: str
    out_dir: Path
    hub_host: str
    hub_port: int
    proxy_port: int
    targets: tuple[str, ...]
    cases: tuple[str, ...]
    mode: str  # dual | perf | visual
    ios_host: str = "mac-mini"
    android_host: str = "predator"

    def validate(self) -> None:
        validate_port(self.hub_port)
        validate_port(self.proxy_port)
        if self.hub_port == self.proxy_port:
            raise ValueError(f"hub_port and proxy_port must differ (both {self.hub_port})")
        if self.mode not in VALID_MODES:
            raise ValueError(f"invalid mode {self.mode!r}; expected one of {VALID_MODES}")
        if self.hub_host not in VALID_HUB_HOSTS:
            raise ValueError(f"invalid hub_host {self.hub_host!r}; expected one of {VALID_HUB_HOSTS}")
        if not self.targets:
            raise ValueError("at least one target must be specified")
        for t in self.targets:
            if t not in VALID_TARGETS:
                raise ValueError(f"invalid target {t!r}; expected one of {VALID_TARGETS}")
        if not self.cases:
            raise ValueError("at least one scenario case must be specified")

    def telemetry_file_for(self, target: str, case_id: str) -> Path:
        return self.out_dir / "pass1_perf" / "telemetry" / f"{target}_{case_id}.jsonl"

    def to_dict(self) -> dict[str, Any]:
        d = dataclasses.asdict(self)
        d["out_dir"] = str(self.out_dir)
        d["targets"] = list(self.targets)
        d["cases"] = list(self.cases)
        return d


def build_pass_plan(config: DualPassConfig) -> list[PassSpec]:
    """Construct the strict dual-pass execution plan enforcing P1-1 / P1-2 isolation."""
    config.validate()
    passes: list[PassSpec] = []

    if config.mode in ("dual", "perf"):
        collectors: dict[str, dict[str, Any]] = {}
        for t in config.targets:
            if t == "web":
                collectors[t] = {
                    "kind": "raf_and_longtask",
                    "soft_trend": True,
                    "telemetryEnv": "",
                }
            elif t in ("macos", "ios"):
                collectors[t] = {
                    "kind": "apple_telemetry_jsonl",
                    "soft_trend": False,
                    "telemetryEnv": "PEBBLE_STREAMLAB_TELEMETRY_FILE",
                    "samplePath": str(config.telemetry_file_for(t, config.cases[0])),
                }
            elif t == "android":
                collectors[t] = {
                    "kind": "dumpsys_gfxinfo_framestats",
                    "soft_trend": False,
                    "telemetryEnv": "",
                }
        passes.append(
            PassSpec(
                name="perf",
                allow_screenshots=False,
                allow_ax_full_dump=False,
                gate_fps=True,
                collectors=collectors,
                artifacts=["pass1_perf/telemetry/*.jsonl", "pass1_perf/perf_gate.json"],
            )
        )

    if config.mode in ("dual", "visual"):
        passes.append(
            PassSpec(
                name="visual_burst",
                allow_screenshots=True,
                allow_ax_full_dump=True,
                gate_fps=False,  # Pass 2 FPS must NEVER feed the perf gate
                collectors={
                    t: {"kind": "burst_strip_and_keyframes", "soft_trend": False}
                    for t in config.targets
                },
                artifacts=[
                    "pass2_visual/burst_strips/",
                    "pass2_visual/keyframes/",
                    "pass2_visual/collage_cross_device.png",
                    "pass2_visual/visual_checks.json",
                    "timeline.html",
                ],
            )
        )

    return passes


def build_cross_device_collage(
    images: list[tuple[str, Path]],
    out_path: Path,
    *,
    title: str = "StreamLab Cross-Device Comparison",
    subtitle: str = "",
) -> dict[str, Any]:
    """Invoke scripts/regression_collage.py to assemble a cross-device PNG collage."""
    valid_items = [(label, p) for label, p in images if p.is_file()]
    if not valid_items:
        return {"ok": False, "reason": "no_images", "path": ""}
    collage_mod = _load_module_from_path(
        "pebble_regression_collage",
        SCRIPTS_DIR / "regression_collage.py",
    )
    items = [collage_mod.GridItem(label=label, path=p) for label, p in valid_items]
    meta = collage_mod.render_grid_collage(items, out_path, title=title, subtitle=subtitle)
    return {"ok": True, **meta}


def write_summary_report(run_dir: Path, payload: dict[str, Any]) -> Path:
    run_dir.mkdir(parents=True, exist_ok=True)
    summary_path = run_dir / "summary.json"
    summary_path.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return summary_path


def run_streamlab(
    *,
    targets: list[str],
    cases: list[str],
    out_dir: Path | str = DEFAULT_OUT_ROOT,
    mode: str = "dual",
    hub_host: str = "local",
    ios_host: str = "mac-mini",
    android_host: str = "predator",
    macos_app: Path | str | None = None,
    dry_run: bool = False,
    run_id: str | None = None,
    runner: CommandRunner | None = None,
) -> dict[str, Any]:
    """Orchestrate pre-flight checks, Pass 1 (perf), Pass 2 (visual_burst), and report output."""
    run_dir = resolve_run_dir(out_dir, run_id=run_id)
    hub_port = safe_allocate_port("127.0.0.1")
    proxy_port = safe_allocate_port("127.0.0.1")
    while proxy_port == hub_port:
        proxy_port = safe_allocate_port("127.0.0.1")

    config = DualPassConfig(
        run_id=run_dir.name,
        out_dir=run_dir,
        hub_host=hub_host,
        hub_port=hub_port,
        proxy_port=proxy_port,
        targets=tuple(t.strip().lower() for t in targets if t.strip()),
        cases=tuple(c.strip().upper() for c in cases if c.strip()),
        mode=mode,
        ios_host=ios_host,
        android_host=android_host,
    )
    config.validate()
    pass_plan = build_pass_plan(config)
    preflight = preflight_check(
        list(config.targets),
        ios_host=ios_host,
        android_host=android_host,
        macos_app=macos_app,
        runner=runner,
    )

    contracts_mod, contracts_err = load_sibling_contracts()
    scenarios_mod, scenarios_err = load_sibling_scenarios()
    report_mod, report_err = load_sibling_report()
    android_mod, android_err = load_sibling_android_gfxinfo()

    sibling_status = {
        "contracts": {"available": contracts_mod is not None, "note": contracts_err or "ok"},
        "scenarios": {"available": scenarios_mod is not None, "note": scenarios_err or "ok"},
        "report": {"available": report_mod is not None, "note": report_err or "ok"},
        "android_gfxinfo": {"available": android_mod is not None, "note": android_err or "ok"},
    }

    active_targets = [t for t, info in preflight.items() if info.get("status") == "READY"]
    skipped_targets = [t for t, info in preflight.items() if info.get("status") == "SKIPPED"]

    report_payload: dict[str, Any] = {
        "ok": True,
        "dryRun": dry_run,
        "runId": config.run_id,
        "outDir": str(run_dir),
        "config": config.to_dict(),
        "passPlan": [p.to_dict() for p in pass_plan],
        "preflight": preflight,
        "activeTargets": active_targets,
        "skippedTargets": skipped_targets,
        "siblingModules": sibling_status,
        "passResults": {},
    }

    if dry_run:
        for p in pass_plan:
            report_payload["passResults"][p.name] = {
                "status": "DRY_RUN",
                "allowScreenshots": p.allow_screenshots,
                "allowAxFullDump": p.allow_ax_full_dump,
                "gateFps": p.gate_fps,
            }
        summary_path = write_summary_report(run_dir, report_payload)
        report_payload["summaryPath"] = str(summary_path)
        return report_payload

    run_dir.mkdir(parents=True, exist_ok=True)
    for p in pass_plan:
        if p.name == "perf":
            perf_dir = run_dir / "pass1_perf" / "telemetry"
            perf_dir.mkdir(parents=True, exist_ok=True)
            report_payload["passResults"]["perf"] = {
                "status": "PENDING_DEVICES" if not active_targets else "READY_TO_RUN",
                "allowScreenshots": False,
                "allowAxFullDump": False,
                "gateFps": True,
                "telemetryDir": str(perf_dir),
                "activeTargets": active_targets,
                "skippedTargets": skipped_targets,
            }
        elif p.name == "visual_burst":
            vis_dir = run_dir / "pass2_visual"
            (vis_dir / "burst_strips").mkdir(parents=True, exist_ok=True)
            (vis_dir / "keyframes").mkdir(parents=True, exist_ok=True)
            report_payload["passResults"]["visual_burst"] = {
                "status": "PENDING_DEVICES" if not active_targets else "READY_TO_RUN",
                "allowScreenshots": True,
                "allowAxFullDump": True,
                "gateFps": False,
                "visualDir": str(vis_dir),
                "activeTargets": active_targets,
                "skippedTargets": skipped_targets,
            }

    summary_path = write_summary_report(run_dir, report_payload)
    report_payload["summaryPath"] = str(summary_path)
    return report_payload


def run_self_test(out_dir: Path | str = DEFAULT_OUT_ROOT) -> dict[str, Any]:
    """Zero-GUI offline self-test verifying safety guards, dual-pass plan, preflight, and reuse."""
    checks: list[dict[str, Any]] = []

    helpers = load_reused_e2e_helpers()
    checks.append({
        "name": "reuse_e2e_helpers",
        "ok": all(k in helpers for k in ("FaultProxy", "HubAPIClient", "SSEListener", "WebCDPClient", "IOSSimulatorDriver", "assert_timeline_consistent", "allocate_free_port", "validate_ax_geometry", "validate_stream_progression")),
    })

    allocated = safe_allocate_port()
    port_3789_rejected = False
    try:
        validate_port(3789)
    except ValueError:
        port_3789_rejected = True
    checks.append({
        "name": "port_guard_no_3789",
        "ok": allocated != 3789 and port_3789_rejected,
        "allocatedPort": allocated,
    })

    repo_write_rejected = False
    try:
        resolve_run_dir(REPO_ROOT / "tmp-bad")
    except ValueError:
        repo_write_rejected = True
    checks.append({"name": "output_dir_outside_repo", "ok": repo_write_rejected})

    fake_simctl = json.dumps({
        "devices": {
            "com.apple.CoreSimulator.SimRuntime.iOS-18-0": [
                {"udid": "00008130-000C58C236F0001C", "name": "Legacy Broken", "state": "Booted"},
                {"udid": "11B932B3-26F3-4FD2-A89E-5266415D8ABF", "name": "iPad Pro", "state": "Booted"},
            ]
        }
    })
    parsed_ios = parse_simctl_booted_json(fake_simctl)
    ios_ok = len(parsed_ios) == 1 and parsed_ios[0]["udid"] == "11B932B3-26F3-4FD2-A89E-5266415D8ABF"

    def _mock_no_android(cmd: list[str], timeout: float) -> subprocess.CompletedProcess[str]:
        if "adb" in cmd[0] or ("ssh" == cmd[0] and "adb" in cmd[-1]):
            return subprocess.CompletedProcess(cmd, 0, "List of devices attached\n\n", "")
        if "xcrun" in cmd[0] or ("ssh" == cmd[0] and "simctl" in cmd[-1]):
            return subprocess.CompletedProcess(cmd, 0, fake_simctl, "")
        return subprocess.CompletedProcess(cmd, 1, "", "unsupported")

    mock_pf = preflight_check(
        ["web", "macos", "ios", "android"],
        ios_host="mac-mini",
        android_host="predator",
        runner=_mock_no_android,
    )
    android_skip_ok = mock_pf["android"]["status"] == "SKIPPED" and mock_pf["android"]["reason"] == "NO_DEVICE"
    checks.append({
        "name": "preflight_parsers",
        "ok": ios_ok and android_skip_ok and mock_pf["ios"]["status"] == "READY",
        "iosBooted": parsed_ios,
        "androidStatus": mock_pf["android"]["status"],
        "androidReason": mock_pf["android"]["reason"],
    })

    dry_report = run_streamlab(
        targets=list(VALID_TARGETS),
        cases=["ST-01", "ST-02"],
        out_dir=out_dir,
        mode="dual",
        hub_host="local",
        dry_run=True,
        run_id="self-test",
        runner=_mock_no_android,
    )
    passes = {p["name"]: p for p in dry_report["passPlan"]}
    dual_ok = (
        "perf" in passes
        and "visual_burst" in passes
        and passes["perf"]["allow_screenshots"] is False
        and passes["perf"]["allow_ax_full_dump"] is False
        and passes["perf"]["gate_fps"] is True
        and passes["perf"]["collectors"]["web"]["soft_trend"] is True
        and passes["visual_burst"]["allow_screenshots"] is True
        and passes["visual_burst"]["gate_fps"] is False
    )
    checks.append({
        "name": "dual_pass_isolation",
        "ok": dual_ok,
        "summaryPath": dry_report.get("summaryPath", ""),
    })

    all_ok = all(c["ok"] for c in checks)
    return {
        "ok": all_ok,
        "mode": "self-test",
        "checks": checks,
        "summaryPath": dry_report.get("summaryPath", ""),
        "siblingModules": dry_report.get("siblingModules", {}),
    }
