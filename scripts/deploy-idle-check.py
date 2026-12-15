#!/usr/bin/env python3
import argparse
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request


def parse_dotenv(path):
    env = {}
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


def expand_env_value(val, env_map):
    s = str(val or "").strip()
    if not s:
        return ""
    pattern = re.compile(r"\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)")

    def repl(match):
        name = match.group(1) or match.group(2)
        return env_map.get(name, os.environ.get(name, ""))

    return pattern.sub(repl, s).strip()


def normalize_base_url(health_url, cfg_addr):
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


def load_config_http(config_paths):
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
        env_map = {}
        for candidate in (os.path.join(os.path.dirname(cfg_dir), ".env"), os.path.join(cfg_dir, ".env")):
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


def http_get_json(url, token, timeout=5.0):
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, headers=headers, method="GET")
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8", errors="replace")
        return resp.status, json.loads(raw)


def probe_activity(base_url, token, timeout=5.0):
    try:
        _, health = http_get_json(f"{base_url}/api/health?checkHarnesses=0", token, timeout=timeout)
    except urllib.error.HTTPError as e:
        return {"reachable": True, "safe": False, "error": f"HTTP {e.code} on /api/health"}
    except urllib.error.URLError:
        return {"reachable": False, "safe": True, "summary": "service unreachable (offline)"}
    except Exception as e:
        return {"reachable": True, "safe": False, "error": str(e)}

    if isinstance(health, dict) and isinstance(health.get("drain"), dict):
        d = health["drain"]
        turns = int(d.get("activeTurns") or 0)
        queued = int(d.get("queuedTurns") or 0)
        tasks = int(d.get("activeTasks") or 0)
        detached = int(d.get("detachedRunnerRuns") or 0)
        safe = bool(d.get("safeToRestart"))
        summary = f"turns={turns} queued={queued} tasks={tasks} detached={detached}"
        return {"reachable": True, "safe": safe, "summary": summary}

    try:
        _, bots_payload = http_get_json(f"{base_url}/api/bots", token, timeout=timeout)
    except Exception as e:
        return {"reachable": True, "safe": False, "error": f"legacy probe failed: {e}"}

    bots = bots_payload if isinstance(bots_payload, list) else bots_payload.get("bots", []) if isinstance(bots_payload, dict) else []
    busy_turns = sum(1 for b in bots if isinstance(b, dict) and b.get("busy"))
    queued = sum(int(b.get("queued") or 0) for b in bots if isinstance(b, dict))
    safe = busy_turns == 0 and queued == 0
    return {"reachable": True, "safe": safe, "summary": f"legacy turns={busy_turns} queued={queued}"}


def is_truthy(raw):
    return str(raw or "").strip().lower() in ("1", "true", "yes", "on")


def wait_until_safe(base_url, token, wait_sec, poll_sec=2.0, force=False, now_fn=time.monotonic, sleep_fn=time.sleep, log_fn=None):
    if log_fn is None:
        log_fn = lambda msg: print(msg, file=sys.stderr, flush=True)
    if force or wait_sec <= 0:
        return 0
    deadline = now_fn() + wait_sec
    last_summary = None
    while True:
        res = probe_activity(base_url, token)
        if res.get("error"):
            log_fn(f"[deploy] warning: idle probe error ({res['error']}); proceeding")
            return 0
        if res["safe"]:
            if last_summary is not None:
                log_fn(f"[deploy] remote host ready to restart ({res['summary']})")
            return 0
        summary = res["summary"]
        remaining = max(0, int(deadline - now_fn()))
        if summary != last_summary or remaining == 0:
            log_fn(f"[deploy] waiting for active work before restart ({summary}, timeout remaining {remaining}s)...")
            last_summary = summary
        if now_fn() >= deadline:
            log_fn(
                f"ERROR: remote host still has active in-process work after {int(wait_sec)}s ({summary}); "
                "aborting restart to avoid interrupting live turns/tasks (set FORCE_RESTART=1 to override)"
            )
            return 2
        sleep_fn(min(poll_sec, max(0.05, deadline - now_fn())))


def main(argv=None):
    parser = argparse.ArgumentParser()
    parser.add_argument("--url", default="")
    parser.add_argument("--config", action="append", default=[])
    parser.add_argument("--wait-sec", type=float, default=float(os.environ.get("DEPLOY_IDLE_WAIT_SEC", "180")))
    parser.add_argument("--poll-sec", type=float, default=2.0)
    parser.add_argument("--force", action="store_true")
    args = parser.parse_args(argv)

    force = args.force or is_truthy(os.environ.get("FORCE_RESTART", ""))
    cfg_addr, token = load_config_http(args.config)
    base_url = normalize_base_url(args.url, cfg_addr)
    return wait_until_safe(base_url, token, args.wait_sec, poll_sec=args.poll_sec, force=force)


if __name__ == "__main__":
    sys.exit(main())
