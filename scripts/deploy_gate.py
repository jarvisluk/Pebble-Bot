#!/usr/bin/env python3
"""Pre-deploy health gates and post-deploy verification for Pebble deployments.

Self-contained (Python 3 stdlib only) so deploy scripts can stream it directly
to remote hosts over SSH via ``python3 - <subcommand> ...``.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request
from typing import Any, Callable

DEFAULT_HEALTH_URL = "http://127.0.0.1:3789/healthz"
DEFAULT_MAX_LOAD_FACTOR = 2.0
DEFAULT_MIN_FREE_GB = 5.0
DEFAULT_MAX_DISK_USED_PCT = 92.0
DEFAULT_POST_TIMEOUT_SEC = 30.0
DEFAULT_POLL_SEC = 1.0


def is_truthy(raw: str | None) -> bool:
    return str(raw or "").strip().lower() in ("1", "true", "yes", "on")


def parse_dotenv(path: str) -> dict[str, str]:
    env: dict[str, str] = {}
    if not path or not os.path.isfile(path):
        return env
    try:
        with open(path, "r", encoding="utf-8") as f:
            for raw in f:
                line = raw.strip()
                if not line or line.startswith("#"):
                    continue
                if line.startswith("export "):
                    line = line[7:].strip()
                if "=" not in line:
                    continue
                k, v = line.split("=", 1)
                k, v = k.strip(), v.strip()
                if len(v) >= 2 and v[0] == v[-1] and v[0] in ("'", '"'):
                    v = v[1:-1]
                if k:
                    env[k] = v
    except Exception:
        pass
    return env


def expand_env_value(val: Any, env_map: dict[str, str]) -> str:
    s = str(val or "").strip()
    if not s:
        return ""
    pattern = re.compile(r"\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)")

    def repl(match: re.Match[str]) -> str:
        name = match.group(1) or match.group(2)
        return env_map.get(name, os.environ.get(name, ""))

    return pattern.sub(repl, s).strip()


def normalize_base_url(health_url: str, cfg_addr: str = "") -> str:
    if health_url:
        base = health_url.strip()
        if base.endswith("/healthz"):
            base = base[: -len("/healthz")]
        return base.rstrip("/")
    addr = (cfg_addr or "").strip()
    if not addr:
        return "http://127.0.0.1:3789"
    if addr.startswith("http://") or addr.startswith("https://"):
        return addr.rstrip("/")
    if addr.startswith(":"):
        return f"http://127.0.0.1{addr}"
    if addr.startswith("0.0.0.0:"):
        return f"http://127.0.0.1:{addr.split(':', 1)[1]}"
    if addr.startswith("[::]:"):
        return f"http://127.0.0.1:{addr.split(']:', 1)[1]}"
    return f"http://{addr}".rstrip("/")


def load_config_http(config_paths: list[str]) -> tuple[str, str]:
    for raw in config_paths:
        if not raw:
            continue
        path = os.path.expanduser(raw)
        if not os.path.isfile(path):
            continue
        try:
            with open(path, "r", encoding="utf-8") as f:
                data = json.load(f)
        except Exception:
            continue
        cfg_dir = os.path.dirname(os.path.abspath(path))
        env_map: dict[str, str] = {}
        for candidate in (
            os.path.join(os.path.dirname(cfg_dir), ".env"),
            os.path.join(cfg_dir, ".env"),
        ):
            env_map.update(parse_dotenv(candidate))
        http_cfg = data.get("http") if isinstance(data, dict) else {}
        if not isinstance(http_cfg, dict):
            http_cfg = {}
        token = expand_env_value(http_cfg.get("apiToken"), env_map)
        if not token:
            token = (
                env_map.get("PEBBLE_API_TOKEN")
                or env_map.get("BOT_HUB_API_TOKEN")
                or os.environ.get("PEBBLE_API_TOKEN")
                or os.environ.get("BOT_HUB_API_TOKEN")
                or ""
            ).strip()
        addr = expand_env_value(http_cfg.get("addr"), env_map)
        if not addr:
            host = expand_env_value(http_cfg.get("host"), env_map) or "127.0.0.1"
            port = http_cfg.get("port")
            if port:
                addr = f"{host}:{int(port)}"
        return addr, token
    return "", ""


def http_get(url: str, token: str = "", timeout: float = 5.0) -> tuple[int, str]:
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, headers=headers, method="GET")
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8", errors="replace")
        return resp.status, raw


def http_get_json(url: str, token: str = "", timeout: float = 5.0) -> tuple[int, Any]:
    status, raw = http_get(url, token=token, timeout=timeout)
    return status, json.loads(raw)


def issue_signature(issue: dict[str, Any]) -> str:
    sev = str(issue.get("severity") or "").strip().lower()
    kind = str(issue.get("kind") or "").strip()
    code = str(issue.get("code") or "").strip()
    bot_id = str(issue.get("botId") or "").strip()
    target_id = str(issue.get("targetId") or "").strip()
    return f"{sev}|{kind}|{code}|{bot_id}|{target_id}"


def fatal_issues(report: Any) -> list[dict[str, Any]]:
    if not isinstance(report, dict):
        return []
    issues = report.get("issues")
    if not isinstance(issues, list):
        return []
    result: list[dict[str, Any]] = []
    for iss in issues:
        if not isinstance(iss, dict):
            continue
        sev = str(iss.get("severity") or "error").strip().lower()
        if sev in ("error", "fatal", "critical"):
            result.append(iss)
    return result


def format_issue(iss: dict[str, Any]) -> str:
    sev = str(iss.get("severity") or "error").strip()
    code = str(iss.get("code") or iss.get("kind") or "unknown").strip()
    msg = str(iss.get("message") or "").strip()
    bot = str(iss.get("botId") or "").strip()
    parts = [f"[{sev}] {code}"]
    if bot:
        parts.append(f"bot={bot}")
    if msg:
        parts.append(msg)
    return " ".join(parts)


def check_system_load(
    max_load_factor: float = DEFAULT_MAX_LOAD_FACTOR,
    getloadavg_fn: Callable[[], tuple[float, float, float]] = os.getloadavg,
    cpu_count_fn: Callable[[], int | None] = os.cpu_count,
) -> tuple[bool, str]:
    try:
        load1, _, _ = getloadavg_fn()
    except OSError as exc:
        return True, f"load check skipped (getloadavg unavailable: {exc})"
    cpus = cpu_count_fn() or 1
    if cpus < 1:
        cpus = 1
    limit = cpus * max_load_factor
    if load1 > limit:
        return (
            False,
            f"high system load: 1m load {load1:.2f} > limit {limit:.2f} ({cpus} CPUs * {max_load_factor})",
        )
    return True, f"load ok: {load1:.2f}/{limit:.2f} ({cpus} CPUs)"


def check_disk_space(
    target_dir: str = "/",
    min_free_gb: float = DEFAULT_MIN_FREE_GB,
    max_used_pct: float = DEFAULT_MAX_DISK_USED_PCT,
    disk_usage_fn: Callable[[str], Any] = shutil.disk_usage,
) -> tuple[bool, str]:
    path = os.path.expanduser(target_dir or "/")
    while path and not os.path.exists(path):
        parent = os.path.dirname(path)
        if parent == path:
            path = "/"
            break
        path = parent
    try:
        usage = disk_usage_fn(path)
    except OSError as exc:
        return False, f"disk check failed for {path}: {exc}"
    total = getattr(usage, "total", 0)
    used = getattr(usage, "used", 0)
    free = getattr(usage, "free", 0)
    free_gb = free / (1024 ** 3)
    used_pct = (used / total * 100.0) if total > 0 else 0.0
    reasons: list[str] = []
    if free_gb < min_free_gb:
        reasons.append(f"free {free_gb:.2f}GB < min {min_free_gb:.2f}GB")
    if used_pct > max_used_pct:
        reasons.append(f"used {used_pct:.1f}% > max {max_used_pct:.1f}%")
    if reasons:
        return False, f"disk space gate failed on {path}: " + ", ".join(reasons)
    return True, f"disk ok on {path}: {free_gb:.2f}GB free ({used_pct:.1f}% used)"


def run_pebble_health_cli(
    pebble_bin: str,
    timeout: float = 10.0,
    run_fn: Callable[..., Any] = subprocess.run,
) -> tuple[bool, Any, str]:
    if not pebble_bin:
        return False, None, "no pebble binary provided"
    try:
        proc = run_fn(
            [pebble_bin, "health", "--no-harnesses", "--json"],
            capture_output=True,
            text=True,
            timeout=timeout,
            check=False,
        )
    except FileNotFoundError:
        return False, None, f"pebble binary not found: {pebble_bin}"
    except subprocess.TimeoutExpired:
        return False, None, f"pebble health timed out after {timeout:.0f}s"
    except Exception as exc:
        return False, None, f"pebble health failed: {exc}"
    if proc.returncode != 0:
        err = (proc.stderr or proc.stdout or "").strip()
        return False, None, f"pebble health exited {proc.returncode}: {err}"
    try:
        data = json.loads(proc.stdout)
    except json.JSONDecodeError as exc:
        return False, None, f"invalid JSON from pebble health: {exc}"
    return True, data, "ok"


def fetch_health_report(
    base_url: str,
    token: str = "",
    pebble_bin: str = "",
    timeout: float = 5.0,
    http_get_json_fn: Callable[..., tuple[int, Any]] = http_get_json,
    cli_fn: Callable[..., tuple[bool, Any, str]] = run_pebble_health_cli,
) -> tuple[str, Any, str]:
    """Return (status, report, message) where status in {'ok', 'offline', 'error'}."""
    url = f"{base_url.rstrip('/')}/api/health?checkHarnesses=0"
    try:
        status, report = http_get_json_fn(url, token=token, timeout=timeout)
        if 200 <= status < 300 and isinstance(report, dict):
            return "ok", report, "http"
        return "error", None, f"unexpected HTTP {status} from {url}"
    except urllib.error.HTTPError as exc:
        return "error", None, f"HTTP {exc.code} from {url}"
    except urllib.error.URLError as exc:
        if pebble_bin:
            ok, data, msg = cli_fn(pebble_bin, timeout=timeout)
            if ok:
                return "ok", data, "cli"
        return "offline", None, f"service unreachable ({exc.reason})"
    except Exception as exc:
        return "error", None, f"health probe error: {exc}"


def check_pre_deploy_health(
    base_url: str,
    token: str = "",
    pebble_bin: str = "",
    allow_busy: bool = False,
    http_get_json_fn: Callable[..., tuple[int, Any]] = http_get_json,
    cli_fn: Callable[..., tuple[bool, Any, str]] = run_pebble_health_cli,
) -> tuple[bool, str]:
    state, report, source = fetch_health_report(
        base_url,
        token=token,
        pebble_bin=pebble_bin,
        http_get_json_fn=http_get_json_fn,
        cli_fn=cli_fn,
    )
    if state == "offline":
        return True, f"health check skipped ({source})"
    if state != "ok" or not isinstance(report, dict):
        return False, f"pebble health check failed: {source}"

    fatals = fatal_issues(report)
    if fatals:
        details = "; ".join(format_issue(i) for i in fatals[:5])
        return False, f"active fatal pebble health issues ({len(fatals)}): {details}"

    drain = report.get("drain")
    if isinstance(drain, dict) and not allow_busy:
        safe = drain.get("safeToRestart")
        active_tasks = int(drain.get("activeTasks") or 0)
        active_turns = int(drain.get("activeTurns") or 0)
        queued_turns = int(drain.get("queuedTurns") or 0)
        if safe is False or active_tasks > 0:
            return (
                False,
                f"active heavy work detected (tasks={active_tasks} turns={active_turns} queued={queued_turns} safeToRestart={safe})",
            )

    return True, f"health ok ({source})"


def run_pre_deploy(
    *,
    target_dir: str = "/",
    base_url: str = "http://127.0.0.1:3789",
    token: str = "",
    pebble_bin: str = "",
    max_load_factor: float = DEFAULT_MAX_LOAD_FACTOR,
    min_free_gb: float = DEFAULT_MIN_FREE_GB,
    max_disk_used_pct: float = DEFAULT_MAX_DISK_USED_PCT,
    force: bool = False,
    allow_busy: bool = False,
    log_fn: Callable[[str], None] | None = None,
    getloadavg_fn: Callable[[], tuple[float, float, float]] = os.getloadavg,
    cpu_count_fn: Callable[[], int | None] = os.cpu_count,
    disk_usage_fn: Callable[[str], Any] = shutil.disk_usage,
    http_get_json_fn: Callable[..., tuple[int, Any]] = http_get_json,
    cli_fn: Callable[..., tuple[bool, Any, str]] = run_pebble_health_cli,
) -> int:
    if log_fn is None:
        log_fn = lambda msg: print(msg, file=sys.stderr, flush=True)

    if force:
        log_fn("[deploy-gate] pre-deploy gates skipped (--force / FORCE_DEPLOY=1)")
        return 0

    failures: list[str] = []

    ok_load, msg_load = check_system_load(
        max_load_factor=max_load_factor,
        getloadavg_fn=getloadavg_fn,
        cpu_count_fn=cpu_count_fn,
    )
    log_fn(f"[deploy-gate] {msg_load}")
    if not ok_load:
        failures.append(msg_load)

    ok_disk, msg_disk = check_disk_space(
        target_dir=target_dir,
        min_free_gb=min_free_gb,
        max_used_pct=max_disk_used_pct,
        disk_usage_fn=disk_usage_fn,
    )
    log_fn(f"[deploy-gate] {msg_disk}")
    if not ok_disk:
        failures.append(msg_disk)

    ok_health, msg_health = check_pre_deploy_health(
        base_url=base_url,
        token=token,
        pebble_bin=pebble_bin,
        allow_busy=allow_busy,
        http_get_json_fn=http_get_json_fn,
        cli_fn=cli_fn,
    )
    log_fn(f"[deploy-gate] {msg_health}")
    if not ok_health:
        failures.append(msg_health)

    if failures:
        log_fn(
            "ERROR: pre-deploy gate blocked deployment ("
            + " | ".join(failures)
            + "). Re-run with --force (or FORCE_DEPLOY=1) to override."
        )
        return 1

    log_fn("[deploy-gate] pre-deploy gates passed")
    return 0


def run_post_deploy(
    *,
    health_url: str = DEFAULT_HEALTH_URL,
    base_url: str = "",
    token: str = "",
    pebble_bin: str = "",
    timeout_sec: float = DEFAULT_POST_TIMEOUT_SEC,
    poll_sec: float = DEFAULT_POLL_SEC,
    baseline_issues: set[str] | None = None,
    log_fn: Callable[[str], None] | None = None,
    now_fn: Callable[[], float] = time.monotonic,
    sleep_fn: Callable[[float], None] = time.sleep,
    http_get_fn: Callable[..., tuple[int, str]] = http_get,
    http_get_json_fn: Callable[..., tuple[int, Any]] = http_get_json,
    cli_fn: Callable[..., tuple[bool, Any, str]] = run_pebble_health_cli,
) -> int:
    if log_fn is None:
        log_fn = lambda msg: print(msg, file=sys.stderr, flush=True)

    resolved_base = base_url or normalize_base_url(health_url)
    resolved_health_url = health_url or f"{resolved_base}/healthz"
    baseline = baseline_issues or set()
    deadline = now_fn() + max(0.0, timeout_sec)
    last_reason = "no attempts completed"

    while True:
        http_ok = False
        try:
            status, _ = http_get_fn(resolved_health_url, token="", timeout=5.0)
            if 200 <= status < 300:
                http_ok = True
            else:
                last_reason = f"{resolved_health_url} returned HTTP {status}"
        except Exception as exc:
            last_reason = f"{resolved_health_url} unreachable: {exc}"

        if http_ok:
            state, report, source = fetch_health_report(
                resolved_base,
                token=token,
                pebble_bin=pebble_bin,
                timeout=5.0,
                http_get_json_fn=http_get_json_fn,
                cli_fn=cli_fn,
            )
            if state == "ok" and isinstance(report, dict):
                fatals = fatal_issues(report)
                new_fatals = [i for i in fatals if issue_signature(i) not in baseline]
                if not new_fatals:
                    log_fn(
                        f"[deploy-gate] post-deploy verification passed "
                        f"({resolved_health_url} ok, health via {source}, fatal={len(fatals)}, new_fatal=0)"
                    )
                    return 0
                last_reason = "new fatal health errors: " + "; ".join(
                    format_issue(i) for i in new_fatals[:5]
                )
            else:
                last_reason = f"health report unavailable ({state}: {source})"

        remaining = deadline - now_fn()
        if remaining <= 0:
            log_fn(
                f"ERROR: post-deploy verification failed after {timeout_sec:.0f}s: {last_reason}"
            )
            return 1
        sleep_fn(min(poll_sec, max(0.01, remaining)))


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Pebble deploy health gates")
    sub = parser.add_subparsers(dest="command", required=True)

    pre = sub.add_parser("pre-deploy", help="Run pre-deploy safety gates")
    pre.add_argument("--target-dir", default="/")
    pre.add_argument("--url", default=DEFAULT_HEALTH_URL)
    pre.add_argument("--config", action="append", default=[])
    pre.add_argument("--pebble-bin", default="")
    pre.add_argument("--max-load-factor", type=float, default=DEFAULT_MAX_LOAD_FACTOR)
    pre.add_argument("--min-free-gb", type=float, default=DEFAULT_MIN_FREE_GB)
    pre.add_argument("--max-disk-used-pct", type=float, default=DEFAULT_MAX_DISK_USED_PCT)
    pre.add_argument("--force", action="store_true")
    pre.add_argument("--allow-busy", action="store_true")

    post = sub.add_parser("post-deploy", help="Run post-deploy 30s verification")
    post.add_argument("--url", default=DEFAULT_HEALTH_URL)
    post.add_argument("--config", action="append", default=[])
    post.add_argument("--pebble-bin", default="")
    post.add_argument("--timeout-sec", type=float, default=DEFAULT_POST_TIMEOUT_SEC)
    post.add_argument("--poll-sec", type=float, default=DEFAULT_POLL_SEC)
    post.add_argument("--baseline-json", default="")

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    cfg_addr, token = load_config_http(args.config)
    base_url = normalize_base_url(args.url, cfg_addr)

    if args.command == "pre-deploy":
        force = (
            args.force
            or is_truthy(os.environ.get("FORCE_DEPLOY"))
            or is_truthy(os.environ.get("FORCE_RESTART"))
        )
        return run_pre_deploy(
            target_dir=args.target_dir,
            base_url=base_url,
            token=token,
            pebble_bin=args.pebble_bin,
            max_load_factor=args.max_load_factor,
            min_free_gb=args.min_free_gb,
            max_disk_used_pct=args.max_disk_used_pct,
            force=force,
            allow_busy=args.allow_busy,
        )

    baseline_set: set[str] = set()
    if args.baseline_json:
        try:
            raw = args.baseline_json
            if os.path.isfile(raw):
                with open(raw, "r", encoding="utf-8") as f:
                    raw = f.read()
            parsed = json.loads(raw)
            if isinstance(parsed, dict):
                baseline_set = {issue_signature(i) for i in fatal_issues(parsed)}
            elif isinstance(parsed, list):
                baseline_set = {
                    issue_signature(i) if isinstance(i, dict) else str(i) for i in parsed
                }
        except Exception:
            pass

    return run_post_deploy(
        health_url=args.url,
        base_url=base_url,
        token=token,
        pebble_bin=args.pebble_bin,
        timeout_sec=args.timeout_sec,
        poll_sec=args.poll_sec,
        baseline_issues=baseline_set,
    )


if __name__ == "__main__":
    sys.exit(main())
