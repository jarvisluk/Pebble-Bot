#!/usr/bin/env python3

from __future__ import annotations

import argparse
import base64
import json
import os
import random
import re
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path
from typing import Any


REPO_ROOT = Path(__file__).resolve().parents[2]
TEMP_BOT_PREFIX = "e2e-reg-"
DEFAULT_ENV_FILE = Path.home() / ".config" / "pebble" / "e2e.env"
ANDROID_ADB_CANDIDATES = [
    shutil.which("adb"),
    "/opt/homebrew/share/android-commandlinetools/platform-tools/adb",
    str(Path.home() / "Library/Android/sdk/platform-tools/adb"),
]


class RegressionError(RuntimeError):
    pass


def utc_now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def make_run_id() -> str:
    ts = datetime.now(timezone.utc).strftime("%m%d%H%M%S")
    rand = "".join(random.choices("abcdefghijklmnopqrstuvwxyz0123456789", k=4))
    return f"{ts}-{rand}"


def pick_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def load_env_file(path: Path) -> dict[str, str]:
    values: dict[str, str] = {}
    if not path.is_file():
        return values
    for raw_line in path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        k = k.strip()
        v = v.strip()
        if len(v) >= 2 and ((v[0] == v[-1] == '"') or (v[0] == v[-1] == "'")):
            v = v[1:-1]
        if k:
            values[k] = v
    return values


def split_link_and_token(raw_link: str, explicit_token: str = "") -> tuple[str, str]:
    raw = raw_link.strip()
    token = explicit_token.strip()
    if "#token=" in raw:
        clean, frag = raw.split("#token=", 1)
        frag_tok = urllib.parse.unquote(frag.split("&", 1)[0].strip())
        if not token and frag_tok:
            token = frag_tok
        return clean.rstrip("/"), token
    return raw.rstrip("/"), token


def build_pairing_link(clean_link: str, token: str) -> str:
    clean = clean_link.strip().rstrip("/")
    tok = token.strip()
    if not tok:
        return clean
    return f"{clean}#token={urllib.parse.quote(tok, safe='')}"


def build_deep_link(pairing_link: str, bot_id: str = "") -> str:
    params = [("link", pairing_link)]
    if bot_id.strip():
        params.append(("bot", bot_id.strip()))
    return "pebble://connect?" + urllib.parse.urlencode(params)


def redact_secrets(text: str, secrets: list[str]) -> str:
    out = text
    out = re.sub(r"(#token=)[^&\s\"']+", r"\1***", out)
    out = re.sub(r"(%23token%3D)[^&\s\"']+", r"\1***", out, flags=re.IGNORECASE)
    out = re.sub(r"(Authorization:\s*Bearer\s+)[^\s\"']+", r"\1***", out, flags=re.IGNORECASE)
    for sec in secrets:
        s = (sec or "").strip()
        if len(s) >= 6:
            out = out.replace(s, "***")
            out = out.replace(urllib.parse.quote(s, safe=""), "***")
    return out


def is_safe_temp_bot_id(bot_id: str) -> bool:
    return bool(re.fullmatch(r"e2e-reg-[a-z0-9-]+", bot_id.strip()))


SCREEN_BOT_INSTRUCTIONS = (
    "You are an ephemeral automated end-to-end regression test bot running on macOS. "
    "When the user sends `RUN_E2E_SCREEN <A> + <B> TAG=<TAG>`, do NOT search for skills, "
    "do NOT request takeover, and NEVER reuse a screenshot from an earlier turn; "
    "immediately run these exact steps:\n"
    "1. Run a fresh shell command to open Calculator on screen (`open -a Calculator && sleep 1.2`), "
    "capture a NEW screenshot of Calculator to `calc_proof_<TAG>.png` in your current workspace "
    "(`agent-desktop screenshot --app Calculator calc_proof_<TAG>.png || screencapture -x calc_proof_<TAG>.png`), "
    "and close Calculator (`osascript -e 'tell application \"Calculator\" to quit' || pkill -x Calculator || true`).\n"
    "2. Call the `send_message` MCP tool with `text` set to ONLY `PEBBLE_E2E_OK:<TAG>:<SUM>` "
    "(replacing `<SUM>` with the exact integer `<A> + <B>`, no extra words) and `images` set to "
    "`[\"calc_proof_<TAG>.png\"]`."
)


def make_screen_task(run_id: str) -> tuple[str, str]:
    a = random.randint(14, 48)
    b = random.randint(12, 49)
    expected = f"PEBBLE_E2E_OK:{run_id}:{a + b}"
    prompt = f"RUN_E2E_SCREEN {a} + {b} TAG={run_id}"
    return prompt, expected


DESKTOP_BOT_INSTRUCTIONS = (
    "You are an ephemeral automated end-to-end regression test bot running on macOS. "
    "When the user sends `RUN_E2E_DESKTOP <A> + <B> TAG=<TAG>`, do NOT search for skills "
    "and NEVER reuse a screenshot from an earlier turn; immediately run these exact steps:\n"
    "1. Use shell with `agent-desktop` to launch Calculator (`agent-desktop launch Calculator`), "
    "snapshot its window (`agent-desktop snapshot --app Calculator -i --compact`), "
    "and click the on-screen Calculator buttons to compute `<A> + <B> =`.\n"
    "2. Save a NEW screenshot of Calculator to `calc_proof_<TAG>.png` in your current workspace "
    "(`agent-desktop screenshot --app Calculator calc_proof_<TAG>.png`).\n"
    "3. Close Calculator cleanly (`agent-desktop close-app Calculator`).\n"
    "4. Call the `send_message` MCP tool with `text` set to ONLY `PEBBLE_E2E_OK:<TAG>:<SUM>` "
    "(replacing `<SUM>` with the exact integer `<A> + <B>`, no extra words) and `images` set to "
    "`[\"calc_proof_<TAG>.png\"]` if the file was created."
)


def make_desktop_task(run_id: str) -> tuple[str, str]:
    a = random.randint(14, 48)
    b = random.randint(12, 49)
    expected = f"PEBBLE_E2E_OK:{run_id}:{a + b}"
    prompt = f"RUN_E2E_DESKTOP {a} + {b} TAG={run_id}"
    return prompt, expected


def make_smoke_task(run_id: str) -> tuple[str, str]:
    a = random.randint(13, 47)
    b = random.randint(11, 39)
    expected = f"PEBBLE_E2E_OK:{run_id}:{a * b}"
    prompt = (
        f"Compute {a} times {b} mentally without running shell commands. "
        f"Then call the send_message tool with text set to ONLY PEBBLE_E2E_OK:{run_id}:PRODUCT "
        f"replacing PRODUCT with the integer answer."
    )
    return prompt, expected


def resolve_adb() -> str | None:
    for cand in ANDROID_ADB_CANDIDATES:
        if cand and os.path.isfile(cand) and os.access(cand, os.X_OK):
            return cand
    return None


def resolve_binary(name: str, extra_paths: list[str] | None = None) -> str | None:
    found = shutil.which(name)
    if found:
        return found
    for p in extra_paths or []:
        if p and os.path.isfile(p) and os.access(p, os.X_OK):
            return p
    return None


def run_cmd(
    cmd: list[str],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    timeout: int = 300,
    check: bool = True,
    secrets: list[str] | None = None,
) -> subprocess.CompletedProcess[str]:
    proc = subprocess.run(
        cmd,
        cwd=str(cwd) if cwd else None,
        env=env,
        capture_output=True,
        text=True,
        timeout=timeout,
    )
    if check and proc.returncode != 0:
        err_out = redact_secrets((proc.stderr or proc.stdout or "").strip(), secrets or [])
        safe_cmd = redact_secrets(" ".join(shlex.quote(x) for x in cmd), secrets or [])
        raise RegressionError(f"Command failed (exit {proc.returncode}): {safe_cmd}\n{err_out}")
    return proc


@dataclass
class TimerBook:
    timings: dict[str, float] = field(default_factory=dict)

    def record(self, key: str, seconds: float) -> None:
        self.timings[key] = round(seconds, 2)


class StageTimer:
    def __init__(self, book: TimerBook, key: str) -> None:
        self.book = book
        self.key = key
        self.start = 0.0

    def __enter__(self) -> "StageTimer":
        self.start = time.monotonic()
        return self

    def __exit__(self, *_: Any) -> None:
        self.book.record(self.key, time.monotonic() - self.start)


class HubClient:
    def __init__(self, base_url: str, token: str, secrets: list[str]) -> None:
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.secrets = secrets

    def request(
        self,
        method: str,
        path: str,
        payload: dict[str, Any] | None = None,
        timeout: int = 30,
    ) -> Any:
        url = self.base_url + path
        data = None
        headers = {"Accept": "application/json"}
        if self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                raw = resp.read().decode("utf-8", errors="replace")
                return json.loads(raw) if raw.strip() else {}
        except urllib.error.HTTPError as e:
            body = e.read().decode("utf-8", errors="replace") if e.fp else ""
            raise RegressionError(
                f"HTTP {e.code} {method} {path}: {redact_secrets(body, self.secrets)}"
            ) from e
        except urllib.error.URLError as e:
            raise RegressionError(
                f"Network error {method} {path}: {redact_secrets(str(e), self.secrets)}"
            ) from e

    def healthz(self) -> bool:
        try:
            res = self.request("GET", "/healthz", timeout=5)
            return bool(res.get("ok"))
        except Exception:
            return False

    def meta(self) -> dict[str, Any]:
        return self.request("GET", "/api/meta", timeout=10)

    def settings(self) -> dict[str, Any]:
        return self.request("GET", "/api/settings", timeout=15)

    def models(self, harness: str) -> list[str]:
        q = urllib.parse.urlencode({"harness": harness})
        res = self.request("GET", f"/api/models?{q}", timeout=30)
        return list(res.get("models") or [])

    def bots(self) -> dict[str, Any]:
        return self.request("GET", "/api/bots", timeout=15)

    def bot_detail(self, bot_id: str) -> dict[str, Any]:
        return self.request("GET", f"/api/bots/{urllib.parse.quote(bot_id, safe='')}", timeout=15)

    def create_bot(self, payload: dict[str, Any], validate: bool = True) -> dict[str, Any]:
        path = "/api/bots?validate=1" if validate else "/api/bots"
        return self.request("POST", path, payload=payload, timeout=40)

    def delete_bot(self, bot_id: str) -> dict[str, Any]:
        if not is_safe_temp_bot_id(bot_id):
            raise RegressionError(f"Refusing to delete non-temporary bot id: {bot_id!r}")
        return self.request("DELETE", f"/api/bots/{urllib.parse.quote(bot_id, safe='')}", timeout=20)

    def messages(self, bot_id: str, limit: int = 50) -> list[dict[str, Any]]:
        res = self.request(
            "GET",
            f"/api/bots/{urllib.parse.quote(bot_id, safe='')}/messages?limit={limit}",
            timeout=15,
        )
        return list(res.get("messages") or [])

    def takeovers(self) -> list[dict[str, Any]]:
        res = self.request("GET", "/api/desktop/takeovers", timeout=10)
        return list(res.get("items") or [])

    def write_workspace_file(self, bot_id: str, rel_path: str, content: str) -> None:
        q = urllib.parse.urlencode({"path": rel_path})
        self.request(
            "PUT",
            f"/api/bots/{urllib.parse.quote(bot_id, safe='')}/files?{q}",
            payload={"content": content},
            timeout=15,
        )


def fetch_remote_connection_via_ssh(ssh_host: str) -> dict[str, Any]:
    remote_py = r'''
import json, os, urllib.request
for d in ["~/Library/Application Support/pebble", "~/Library/Application Support/bot-hub"]:
    p = os.path.expanduser(d)
    if os.path.exists(os.path.join(p, "config", "bots.json")):
        data_dir = p
        break
else:
    raise SystemExit("Pebble config/bots.json not found on remote host")
env_map = dict(os.environ)
env_path = os.path.join(data_dir, ".env")
if os.path.exists(env_path):
    for line in open(env_path):
        line = line.strip()
        if line and not line.startswith("#") and "=" in line:
            k, v = line.split("=", 1)
            env_map[k.strip()] = v.strip().strip("\"'")
cfg = json.load(open(os.path.join(data_dir, "config", "bots.json")))
tok = cfg.get("http", {}).get("apiToken", "")
if tok.startswith("${") and tok.endswith("}"):
    tok = env_map.get(tok[2:-1], "")
port = int(cfg.get("http", {}).get("port", 3789))
base = f"http://127.0.0.1:{port}"
def get(path):
    req = urllib.request.Request(base + path, headers={"Authorization": f"Bearer {tok}"} if tok else {})
    with urllib.request.urlopen(req, timeout=10) as r:
        return json.loads(r.read())
meta = get("/api/meta")
tc = get("/api/tailcat")
ts = get("/api/tailscale")
print(json.dumps({
    "port": port,
    "token": tok,
    "tailcatLink": tc.get("link") or "",
    "tailscaleLink": ts.get("link") or "",
    "version": meta.get("version") or "",
    "protocolVersion": meta.get("protocolVersion") or 0,
}))
'''
    proc = subprocess.run(
        ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", ssh_host, "python3", "-"],
        input=remote_py,
        capture_output=True,
        text=True,
        timeout=30,
    )
    if proc.returncode != 0:
        raise RegressionError(f"SSH remote discovery failed on {ssh_host}: {proc.stderr.strip()}")
    return json.loads(proc.stdout.strip())


def update_local_macos_app(src_app: Path, dst_app: Path) -> None:
    if not src_app.is_dir():
        raise RegressionError(f"Built local macOS app not found: {src_app}")
    run_cmd(["codesign", "--verify", "--deep", "--strict", str(src_app)], timeout=60)
    src_real = src_app.resolve()
    dst_real = dst_app.resolve()
    dst_str = str(dst_real)

    run_cmd(
        [
            "osascript",
            "-e",
            "on run argv",
            "-e",
            "tell application (item 1 of argv) to quit",
            "-e",
            "end run",
            "--",
            dst_str,
        ],
        check=False,
        timeout=15,
    )
    exe_pattern = str(dst_real / "Contents/MacOS/Pebble")
    sidecar_pattern = str(dst_real / "Contents/Resources/bin/pebble")
    deadline = time.monotonic() + 8.0
    while time.monotonic() < deadline:
        c1 = run_cmd(["pgrep", "-f", exe_pattern], check=False, timeout=5)
        c2 = run_cmd(["pgrep", "-f", sidecar_pattern], check=False, timeout=5)
        if c1.returncode != 0 and c2.returncode != 0:
            break
        time.sleep(0.25)
    run_cmd(["pkill", "-TERM", "-f", exe_pattern], check=False, timeout=5)
    run_cmd(["pkill", "-TERM", "-f", sidecar_pattern], check=False, timeout=5)
    deadline2 = time.monotonic() + 8.0
    while time.monotonic() < deadline2:
        c1 = run_cmd(["pgrep", "-f", exe_pattern], check=False, timeout=5)
        c2 = run_cmd(["pgrep", "-f", sidecar_pattern], check=False, timeout=5)
        if c1.returncode != 0 and c2.returncode != 0:
            break
        time.sleep(0.25)
    run_cmd(["pkill", "-KILL", "-f", exe_pattern], check=False, timeout=5)
    run_cmd(["pkill", "-KILL", "-f", sidecar_pattern], check=False, timeout=5)
    time.sleep(0.3)

    if src_real != dst_real:
        dst_real.parent.mkdir(parents=True, exist_ok=True)
        staging = dst_real.parent / f".{dst_real.name}.staging"
        backup = dst_real.parent / f".{dst_real.name}.prev"
        shutil.rmtree(staging, ignore_errors=True)
        shutil.rmtree(backup, ignore_errors=True)
        run_cmd(["ditto", str(src_real), str(staging)], timeout=120)
        run_cmd(["codesign", "--verify", "--deep", "--strict", str(staging)], timeout=60)
        backed_up = False
        if dst_real.exists():
            dst_real.rename(backup)
            backed_up = True
        try:
            staging.rename(dst_real)
        except Exception:
            if backed_up and backup.exists() and not dst_real.exists():
                backup.rename(dst_real)
            raise
        shutil.rmtree(backup, ignore_errors=True)

    run_cmd(["open", "-g", "-a", str(dst_real)], timeout=15)


def build_remote_swap_script(remote_app_path: str, staging: str, backup: str) -> str:
    return f"""
set -euo pipefail
APP_PATH={shlex.quote(remote_app_path)}
STAGING={shlex.quote(staging)}
BACKUP={shlex.quote(backup)}
codesign --verify --deep --strict "$STAGING"
APP_EXE={shlex.quote(remote_app_path + "/Contents/MacOS/Pebble")}
SIDECAR_EXE={shlex.quote(remote_app_path + "/Contents/Resources/bin/pebble")}
osascript -e 'on run argv' -e 'tell application (item 1 of argv) to quit' -e 'end run' -- "$APP_PATH" >/dev/null 2>&1 || true
for _ in $(seq 1 32); do
  if ! pgrep -f "$APP_EXE" >/dev/null 2>&1 && ! pgrep -f "$SIDECAR_EXE" >/dev/null 2>&1; then
    break
  fi
  sleep 0.25
done
pkill -TERM -f "$APP_EXE" >/dev/null 2>&1 || true
pkill -TERM -f "$SIDECAR_EXE" >/dev/null 2>&1 || true
for _ in $(seq 1 32); do
  if ! pgrep -f "$APP_EXE" >/dev/null 2>&1 && ! pgrep -f "$SIDECAR_EXE" >/dev/null 2>&1; then
    break
  fi
  sleep 0.25
done
pkill -KILL -f "$APP_EXE" >/dev/null 2>&1 || true
pkill -KILL -f "$SIDECAR_EXE" >/dev/null 2>&1 || true
sleep 0.3
rm -rf "$BACKUP"
HAD_BACKUP=0
if [ -d "$APP_PATH" ]; then
  mv "$APP_PATH" "$BACKUP"
  HAD_BACKUP=1
fi
restore_backup() {{
  if [ "$HAD_BACKUP" -eq 1 ] && [ -d "$BACKUP" ]; then
    rm -rf "$APP_PATH"
    mv "$BACKUP" "$APP_PATH"
    open -g -a "$APP_PATH" >/dev/null 2>&1 || true
  fi
}}
if ! mv "$STAGING" "$APP_PATH"; then
  restore_backup
  exit 1
fi
if ! open -g -a "$APP_PATH"; then
  restore_backup
  exit 1
fi
rm -rf "$BACKUP"
"$SIDECAR_EXE" version --json
"""


def deploy_macos_app_to_remote(
    local_app: Path,
    ssh_host: str,
    remote_app_path: str,
    expected_commit: str = "",
) -> dict[str, Any]:
    if not local_app.is_dir():
        raise RegressionError(f"Local macOS app not found: {local_app}")
    run_cmd(["codesign", "--verify", "--deep", "--strict", str(local_app)], timeout=60)

    parent_dir = str(Path(remote_app_path).parent)
    app_name = Path(remote_app_path).name
    staging = f"{parent_dir}/.{app_name}.staging"
    backup = f"{parent_dir}/.{app_name}.prev"

    run_cmd(
        [
            "rsync",
            "-a",
            "--delete",
            f"{local_app}/",
            f"{ssh_host}:{staging}/",
        ],
        timeout=180,
    )

    swap_script = build_remote_swap_script(remote_app_path, staging, backup)
    proc = subprocess.run(
        ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", ssh_host, "bash", "-s"],
        input=swap_script,
        capture_output=True,
        text=True,
        timeout=90,
    )
    if proc.returncode != 0:
        raise RegressionError(f"Remote swap/restart failed on {ssh_host}: {proc.stderr.strip()}")

    version_info = {}
    for line in reversed(proc.stdout.strip().splitlines()):
        line = line.strip()
        if line.startswith("{"):
            version_info = json.loads(line)
            break

    if expected_commit and version_info.get("commit") and version_info["commit"] != expected_commit:
        raise RegressionError(
            f"Remote commit mismatch after deploy: got {version_info['commit']}, expected {expected_commit}"
        )

    deadline = time.monotonic() + 60
    last_err = ""
    while time.monotonic() < deadline:
        try:
            info = fetch_remote_connection_via_ssh(ssh_host)
            if info.get("tailcatLink"):
                return {"version": version_info, "tailcatReady": True}
            last_err = "tailcat link not ready yet"
        except Exception as e:
            last_err = str(e)
        time.sleep(1.0)
    raise RegressionError(f"Remote Pebble on {ssh_host} did not come back healthy: {last_err}")


class BackgroundProcess:
    def __init__(self, proc: subprocess.Popen[Any], name: str) -> None:
        self.proc = proc
        self.name = name

    def stop(self) -> None:
        if self.proc.poll() is not None:
            return
        try:
            self.proc.terminate()
            self.proc.wait(timeout=5)
        except Exception:
            try:
                self.proc.kill()
                self.proc.wait(timeout=3)
            except Exception:
                pass


def start_ssh_port_forward(ssh_host: str, remote_port: int) -> tuple[int, BackgroundProcess]:
    local_port = pick_free_port()
    proc = subprocess.Popen(
        [
            "ssh",
            "-N",
            "-o",
            "BatchMode=yes",
            "-o",
            "ExitOnForwardFailure=yes",
            "-o",
            "ConnectTimeout=10",
            "-L",
            f"127.0.0.1:{local_port}:127.0.0.1:{remote_port}",
            ssh_host,
        ],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.PIPE,
        text=True,
    )
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            err = proc.stderr.read() if proc.stderr else ""
            raise RegressionError(f"SSH port forward failed: {err.strip()}")
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            if s.connect_ex(("127.0.0.1", local_port)) == 0:
                return local_port, BackgroundProcess(proc, f"ssh-forward:{local_port}")
        time.sleep(0.15)
    BackgroundProcess(proc, "ssh-forward").stop()
    raise RegressionError("Timed out waiting for SSH local port forward")


def start_tailcat_proxy(pebble_bin: Path, tailcat_link: str, secrets: list[str]) -> tuple[int, BackgroundProcess]:
    local_port = pick_free_port()
    proc = subprocess.Popen(
        [str(pebble_bin), "connect", "-listen", f"127.0.0.1:{local_port}", tailcat_link],
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    )
    deadline = time.monotonic() + 35
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            out = proc.stdout.read() if proc.stdout else ""
            raise RegressionError(f"pebble connect exited early: {redact_secrets(out, secrets)}")
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            if s.connect_ex(("127.0.0.1", local_port)) == 0:
                return local_port, BackgroundProcess(proc, f"tailcat-proxy:{local_port}")
        time.sleep(0.25)
    BackgroundProcess(proc, "tailcat-proxy").stop()
    raise RegressionError("Timed out waiting for pebble connect Tailcat tunnel")


def wait_for_model_reply(
    client: HubClient,
    bot_id: str,
    expected_token: str,
    expected_harness: str,
    expected_model: str,
    min_msg_count: int,
    timeout_sec: int,
    require_tools: bool = False,
) -> dict[str, Any]:
    deadline = time.monotonic() + timeout_sec
    saw_user_msg = False
    mismatch_since: float | None = None
    tools_missing_since: float | None = None
    while time.monotonic() < deadline:
        msgs = client.messages(bot_id, limit=50)
        bot = client.bot_detail(bot_id)
        if len(msgs) > min_msg_count:
            saw_user_msg = True
        new_msgs = msgs[min_msg_count:]
        errors = [m for m in new_msgs if (m.get("from") == "error")]
        if errors:
            raise RegressionError(f"Bot returned error message: {errors[-1].get('text') or errors[-1].get('body')}")
        stopped = [
            m for m in new_msgs
            if m.get("role") == "system" and (m.get("text") or m.get("body") or "").strip().lower() == "stopped"
        ]
        if stopped and not bool(bot.get("busy") or bot.get("isBusy")):
            raise RegressionError("Bot turn ended with system 'Stopped' message before producing reply")

        try:
            active_takeovers = [t for t in client.takeovers() if t.get("botId") == bot_id]
        except Exception:
            active_takeovers = []
        if active_takeovers:
            reason = active_takeovers[-1].get("reason") or "human takeover requested"
            raise RegressionError(f"Blocked by human takeover request on remote host: {reason}")

        assistant_hits = [
            m for m in new_msgs
            if m.get("role") == "assistant" and expected_token in (m.get("text") or m.get("body") or "")
        ]
        agent_reply_hits = [
            m for m in new_msgs
            if m.get("role") == "agent_reply" and expected_token in (m.get("text") or m.get("body") or "")
        ]
        is_busy = bool(bot.get("busy") or bot.get("isBusy"))

        if assistant_hits and not is_busy:
            hit = assistant_hits[-1]
            all_tools: list[str] = []
            for m in new_msgs:
                for t in (m.get("tools") or []):
                    if t not in all_tools:
                        all_tools.append(str(t))
            if require_tools and not all_tools:
                if tools_missing_since is None:
                    tools_missing_since = time.monotonic()
                if time.monotonic() - tools_missing_since < 3.0:
                    time.sleep(0.5)
                    continue
            return verify_bot_binding_and_reply(
                bot=bot,
                reply=hit,
                role="assistant",
                expected_harness=expected_harness,
                expected_model=expected_model,
                tools_override=all_tools,
                require_tools=require_tools,
            )

        if saw_user_msg and not is_busy and agent_reply_hits:
            hit = agent_reply_hits[-1]
            all_tools = []
            for m in new_msgs:
                for t in (m.get("tools") or []):
                    if t not in all_tools:
                        all_tools.append(str(t))
            if require_tools and not all_tools:
                if tools_missing_since is None:
                    tools_missing_since = time.monotonic()
                if time.monotonic() - tools_missing_since < 3.0:
                    time.sleep(0.5)
                    continue
            return verify_bot_binding_and_reply(
                bot=bot,
                reply=hit,
                role="agent_reply",
                expected_harness=expected_harness,
                expected_model=expected_model,
                tools_override=all_tools,
                require_tools=require_tools,
                warning="Model replied via collapsed agent_reply instead of MCP send_message",
            )
        tools_missing_since = None

        non_matching_replies = [
            m for m in new_msgs if m.get("role") in ("assistant", "agent_reply")
        ]
        if saw_user_msg and not is_busy and non_matching_replies:
            if mismatch_since is None:
                mismatch_since = time.monotonic()
            elif time.monotonic() - mismatch_since >= 2.5:
                snippet = (non_matching_replies[-1].get("text") or non_matching_replies[-1].get("body") or "").strip()[:240]
                raise RegressionError(
                    f"Turn finished without expected token {expected_token!r}; bot replied: {snippet}"
                )
        else:
            mismatch_since = None

        time.sleep(0.6)

    raise RegressionError(
        f"Timed out after {timeout_sec}s waiting for model reply containing {expected_token!r} on bot {bot_id}"
    )


def verify_bot_binding_and_reply(
    *,
    bot: dict[str, Any],
    reply: dict[str, Any],
    role: str,
    expected_harness: str,
    expected_model: str,
    tools_override: list[str] | None = None,
    require_tools: bool = False,
    warning: str = "",
) -> dict[str, Any]:
    actual_harness = (bot.get("harness") or "").strip()
    actual_model = (bot.get("model") or "").strip()
    if expected_harness and actual_harness != expected_harness:
        raise RegressionError(
            f"Harness mismatch on bot: got {actual_harness!r}, expected {expected_harness!r}"
        )
    if expected_model and actual_model != expected_model:
        raise RegressionError(
            f"Model mismatch on bot: got {actual_model!r}, expected {expected_model!r}"
        )
    tools = tools_override if tools_override is not None else list(reply.get("tools") or [])
    if require_tools and not tools:
        raise RegressionError("Task required tool execution, but no tool calls were recorded in the turn")
    media = reply.get("media") or []
    return {
        "replyRole": role,
        "harness": actual_harness,
        "model": actual_model,
        "durationMs": reply.get("durationMs") or 0,
        "costUsd": reply.get("costUsd") or 0.0,
        "tools": tools,
        "mediaCount": len(media),
        "sessionId": (bot.get("session") or {}).get("sessionId") or "",
        "turnCount": (bot.get("session") or {}).get("turnCount") or 0,
        "warning": warning,
    }


def extract_refs_from_agent_desktop(node: Any, out: list[dict[str, Any]]) -> None:
    if isinstance(node, dict):
        if "ref_id" in node or "ref" in node:
            out.append(node)
        for v in node.values():
            extract_refs_from_agent_desktop(v, out)
    elif isinstance(node, list):
        for item in node:
            extract_refs_from_agent_desktop(item, out)


def node_ref(node: dict[str, Any]) -> str:
    val = node.get("ref_id") or node.get("ref") or ""
    return str(val)


def node_identifier(node: dict[str, Any]) -> str:
    for key in ("native_id", "identifier", "ax_identifier", "id"):
        val = node.get(key)
        if isinstance(val, dict):
            inner = val.get("value")
            if isinstance(inner, str) and inner:
                return inner
        elif isinstance(val, str) and val:
            return val
    return ""


def agent_desktop_env() -> dict[str, str]:
    env = dict(os.environ)
    cur_tmp = env.get("TMPDIR", "")
    if sys.platform == "darwin" and len(cur_tmp) > 55:
        try:
            proc = subprocess.run(["getconf", "DARWIN_USER_TEMP_DIR"], capture_output=True, text=True, timeout=5)
            short_tmp = proc.stdout.strip()
            if proc.returncode == 0 and short_tmp and os.path.isdir(short_tmp):
                env["TMPDIR"] = short_tmp
        except Exception:
            pass
    return env


def run_macos_platform(
    *,
    app_path: Path,
    pairing_link: str,
    bot_id: str,
    prompt: str,
    expected_token: str,
    client: HubClient,
    harness: str,
    model: str,
    ui_switch_model: bool,
    timeout_sec: int,
    report_dir: Path,
    secrets: list[str],
    require_tools: bool = False,
) -> dict[str, Any]:
    agent_desktop = resolve_binary(
        "agent-desktop",
        [str(app_path / "Contents/Resources/bin/agent-desktop")],
    )
    if not agent_desktop:
        raise RegressionError("agent-desktop binary not found")

    timers = TimerBook()
    clean_link, tok = split_link_and_token(pairing_link)
    tmp_dir = Path(tempfile.mkdtemp(prefix="pebble-e2e-mac-"))
    (tmp_dir / "desktop.json").write_text(
        json.dumps({"mode": "remote", "link": clean_link, "remoteToken": tok}, indent=2),
        encoding="utf-8",
    )
    os.chmod(tmp_dir / "desktop.json", 0o600)

    exe_path = app_path / "Contents/MacOS/Pebble"
    if not exe_path.is_file():
        raise RegressionError(f"macOS executable missing: {exe_path}")

    env = dict(os.environ)
    env["PEBBLE_DATA_DIR"] = str(tmp_dir)
    env["PEBBLE_E2E_SKIP_UNBOX"] = "1"
    env["PEBBLE_E2E_BOT_ID"] = bot_id
    ad_env = agent_desktop_env()
    ad_session = f"pebble-e2e-{bot_id}"

    app_proc: BackgroundProcess | None = None
    screenshots: dict[str, str] = {}
    try:
        with StageTimer(timers, "launch_and_connect"):
            p = subprocess.Popen(
                [str(exe_path)],
                env=env,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            app_proc = BackgroundProcess(p, f"macos-app:{p.pid}")

            wid = ""
            deadline = time.monotonic() + 45
            while time.monotonic() < deadline:
                if p.poll() is not None:
                    raise RegressionError(f"Isolated macOS Pebble exited early (code {p.returncode})")
                res = run_cmd([agent_desktop, "list-windows", "--app", "Pebble"], env=ad_env, check=False, timeout=15)
                if res.returncode == 0 and res.stdout.strip():
                    try:
                        payload = json.loads(res.stdout)
                        windows = payload.get("data", payload) if isinstance(payload, dict) else payload
                        if isinstance(windows, dict):
                            windows = windows.get("windows") or []
                        for w in windows:
                            if int(w.get("pid") or 0) == p.pid and int((w.get("bounds") or {}).get("width", 0)) >= 500:
                                wid = str(w.get("id") or w.get("window_id") or "")
                                break
                    except Exception:
                        pass
                if wid:
                    break
                time.sleep(0.5)
            if not wid:
                raise RegressionError("Could not locate isolated macOS Pebble window via agent-desktop")

            composer_ref = ""
            send_ref = ""
            model_trigger_ref = ""
            deadline = time.monotonic() + 60
            while time.monotonic() < deadline:
                snap = run_cmd(
                    [agent_desktop, "snapshot", "--session", ad_session, "--window-id", wid, "--max-depth", "25", "-i", "--compact"],
                    env=ad_env,
                    check=False,
                    timeout=15,
                )
                if snap.returncode == 0 and snap.stdout.strip():
                    try:
                        tree = json.loads(snap.stdout)
                        refs: list[dict[str, Any]] = []
                        extract_refs_from_agent_desktop(tree, refs)
                        for node in refs:
                            ident = node_identifier(node)
                            role = str(node.get("role") or "")
                            name = str(node.get("name") or "")
                            ref = node_ref(node)
                            if ident == "chat.composer.input" or (
                                not composer_ref and role in ("textfield", "textarea", "text_field", "text_area")
                                and ("Message" in name or "给" in name or "发送" in name or bot_id in name)
                            ):
                                composer_ref = ref
                            if ident == "chat.composer.send":
                                send_ref = ref
                            if ident == "chat.composer.modelTrigger":
                                model_trigger_ref = ref
                        if composer_ref:
                            break
                    except Exception:
                        pass
                time.sleep(0.75)

            if not composer_ref:
                fail_shot = report_dir / "macos_connect_timeout.png"
                run_cmd([agent_desktop, "screenshot", "--window-id", wid, str(fail_shot)], env=ad_env, check=False)
                raise RegressionError(f"macOS app did not reach chat composer for bot {bot_id} (screenshot: {fail_shot})")

            ready_shot = report_dir / "macos_ready.png"
            run_cmd([agent_desktop, "screenshot", "--window-id", wid, str(ready_shot)], env=ad_env, check=False)
            screenshots["ready"] = str(ready_shot)

        if ui_switch_model and model_trigger_ref:
            with StageTimer(timers, "ui_switch_model"):
                _macos_switch_model_ui(agent_desktop, ad_env, ad_session, wid, model_trigger_ref, model)
                deadline = time.monotonic() + 15
                while time.monotonic() < deadline:
                    if (client.bot_detail(bot_id).get("model") or "").strip() == model:
                        break
                    time.sleep(0.5)

        min_count = len(client.messages(bot_id, limit=50))
        with StageTimer(timers, "send_and_model_turn"):
            sv = run_cmd([agent_desktop, "set-value", "--session", ad_session, composer_ref, prompt], env=ad_env, check=False, timeout=20, secrets=secrets)
            print(f"[e2e] macos set-value rc={sv.returncode} ref={composer_ref}", file=sys.stderr, flush=True)
            time.sleep(0.4)

            def _find_send_node() -> tuple[str, bool, str]:
                sn = run_cmd(
                    [agent_desktop, "snapshot", "--session", ad_session, "--window-id", wid, "--max-depth", "25", "-i", "--compact"],
                    env=ad_env,
                    check=False,
                    timeout=15,
                )
                if sn.returncode != 0 or not sn.stdout.strip():
                    return "", False, ""
                rlist: list[dict[str, Any]] = []
                extract_refs_from_agent_desktop(json.loads(sn.stdout), rlist)
                for nd in rlist:
                    ident = node_identifier(nd)
                    nm = str(nd.get("name") or "")
                    if ident == "chat.composer.send" or nm in ("Send", "发送", "Send message", "发送消息"):
                        states = nd.get("states") or []
                        disabled = ("disabled" in states) or (nd.get("enabled") is False)
                        return node_ref(nd), (not disabled), f"ident={ident} name={nm} states={states}"
                return "", False, f"not_found_among_{len(rlist)}_refs"

            fresh_send, send_enabled, dbg = _find_send_node()
            print(f"[e2e] macos send_node ref={fresh_send} enabled={send_enabled} ({dbg})", file=sys.stderr, flush=True)
            if not send_enabled:
                tp = run_cmd(
                    [agent_desktop, "--headed", "type", "--session", ad_session, composer_ref, prompt],
                    env=ad_env,
                    check=False,
                    timeout=25,
                    secrets=secrets,
                )
                print(f"[e2e] macos headed type fallback rc={tp.returncode}", file=sys.stderr, flush=True)
                time.sleep(0.4)
                fresh_send, send_enabled, dbg = _find_send_node()
                print(f"[e2e] macos send_node after type ref={fresh_send} enabled={send_enabled} ({dbg})", file=sys.stderr, flush=True)

            if fresh_send and send_enabled:
                run_cmd([agent_desktop, "click", "--session", ad_session, fresh_send], env=ad_env, timeout=15)
            elif fresh_send:
                run_cmd([agent_desktop, "--headed", "press", "return", "--window-id", wid], env=ad_env, timeout=15)
            else:
                raise RegressionError(f"Could not find chat.composer.send on macOS ({dbg})")

            server_result = wait_for_model_reply(
                client=client,
                bot_id=bot_id,
                expected_token=expected_token,
                expected_harness=harness,
                expected_model=model,
                min_msg_count=min_count,
                timeout_sec=timeout_sec,
                require_tools=require_tools,
            )

        with StageTimer(timers, "ui_assert_and_screenshot"):
            ui_seen = False
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                snap = run_cmd([agent_desktop, "snapshot", "--session", ad_session, "--window-id", wid, "--max-depth", "25"], env=ad_env, check=False, timeout=15)
                if snap.returncode == 0 and expected_token in snap.stdout:
                    ui_seen = True
                    break
                time.sleep(0.5)
            if ui_seen and server_result.get("mediaCount", 0) > 0:
                time.sleep(3.0)
            done_shot = report_dir / "macos_done.png"
            run_cmd([agent_desktop, "screenshot", "--window-id", wid, str(done_shot)], env=ad_env, check=False)
            screenshots["done"] = str(done_shot)
            if not ui_seen and server_result.get("replyRole") == "assistant":
                raise RegressionError(
                    f"Server persisted assistant reply with {expected_token!r}, but macOS UI did not render it live"
                )

        return {
            "platform": "macos",
            "status": "passed",
            "uiRendered": ui_seen,
            "server": server_result,
            "timings": timers.timings,
            "screenshots": screenshots,
        }
    finally:
        if app_proc:
            app_proc.stop()
        shutil.rmtree(tmp_dir, ignore_errors=True)


def _macos_switch_model_ui(agent_desktop: str, ad_env: dict[str, str], ad_session: str, wid: str, trigger_ref: str, target_model: str) -> None:
    run_cmd([agent_desktop, "click", "--session", ad_session, trigger_ref], env=ad_env, timeout=15)
    time.sleep(0.8)
    refs: list[dict[str, Any]] = []
    for extra in (["--surface", "popover"], []):
        snap = run_cmd([agent_desktop, "snapshot", "--session", ad_session, "--window-id", wid, *extra, "-i", "--compact"], env=ad_env, check=False, timeout=15)
        if snap.returncode == 0 and snap.stdout.strip():
            extract_refs_from_agent_desktop(json.loads(snap.stdout), refs)
            if any(node_identifier(n) == "chatSettings.search" for n in refs):
                break
    search_ref = next((node_ref(n) for n in refs if node_identifier(n) == "chatSettings.search"), "")
    if not search_ref:
        raise RegressionError("Could not find chatSettings.search in macOS ChatSettingsSheet")
    run_cmd([agent_desktop, "set-value", "--session", ad_session, search_ref, target_model], env=ad_env, timeout=15)
    time.sleep(0.6)
    refs2: list[dict[str, Any]] = []
    for extra in (["--surface", "popover"], []):
        snap2 = run_cmd([agent_desktop, "snapshot", "--session", ad_session, "--window-id", wid, *extra, "--max-depth", "25", "-i", "--compact"], env=ad_env, check=False, timeout=15)
        if snap2.returncode == 0 and snap2.stdout.strip():
            extract_refs_from_agent_desktop(json.loads(snap2.stdout), refs2)
            if any(target_model in str(n.get("name") or "") for n in refs2):
                break
    model_ref = next(
        (node_ref(n) for n in refs2 if target_model in str(n.get("name") or "") and str(n.get("role") or "") == "button"),
        "",
    )
    if not model_ref:
        raise RegressionError(f"Model option {target_model!r} not visible in macOS ChatSettingsSheet")
    run_cmd([agent_desktop, "click", "--session", ad_session, model_ref], env=ad_env, timeout=15)
    time.sleep(0.3)
    done_ref = next((node_ref(n) for n in refs2 if node_identifier(n) == "chatSettings.done"), "")
    if not done_ref:
        raise RegressionError("Could not find chatSettings.done in macOS ChatSettingsSheet")
    run_cmd([agent_desktop, "click", "--session", ad_session, done_ref], env=ad_env, timeout=15)
    time.sleep(0.6)


def run_web_platform(
    *,
    web_url: str,
    token: str,
    bot_id: str,
    prompt: str,
    expected_token: str,
    client: HubClient,
    harness: str,
    model: str,
    timeout_sec: int,
    report_dir: Path,
    secrets: list[str],
    require_tools: bool = False,
) -> dict[str, Any]:
    agent_browser = resolve_binary("agent-browser")
    if not agent_browser:
        raise RegressionError("agent-browser binary not found")

    timers = TimerBook()
    env = dict(os.environ)
    env["AGENT_BROWSER_SESSION"] = f"pebble-e2e-{bot_id}"
    target_url = f"{web_url.rstrip('/')}/?bot={urllib.parse.quote(bot_id, safe='')}"
    screenshots: dict[str, str] = {}

    try:
        with StageTimer(timers, "launch_and_connect"):
            run_cmd([agent_browser, "open", target_url], env=env, timeout=30, secrets=secrets)
            time.sleep(1.0)
            if token:
                login_js = (
                    f"(async () => {{"
                    f"const r = await fetch('/api/login', {{"
                    f"method: 'POST', headers: {{'Content-Type': 'application/json'}}, "
                    f"body: JSON.stringify({{token: {json.dumps(token)}}})"
                    f"}});"
                    f"return r.status;"
                    f"}})()"
                )
                run_cmd([agent_browser, "eval", login_js], env=env, timeout=20, secrets=secrets)
                run_cmd([agent_browser, "open", target_url], env=env, timeout=30, secrets=secrets)

            deadline = time.monotonic() + 30
            ready = False
            while time.monotonic() < deadline:
                ev = run_cmd(
                    [agent_browser, "eval", "Boolean(document.querySelector('[data-testid=\"chat.composer.input\"], #input'))"],
                    env=env,
                    check=False,
                    timeout=15,
                )
                if ev.returncode == 0 and "true" in ev.stdout.lower():
                    ready = True
                    break
                time.sleep(0.5)
            if not ready:
                raise RegressionError("Web UI did not render chat composer after login")

            ready_shot = report_dir / "web_ready.png"
            run_cmd([agent_browser, "screenshot", str(ready_shot)], env=env, check=False, timeout=20)
            screenshots["ready"] = str(ready_shot)

        min_count = len(client.messages(bot_id, limit=50))
        with StageTimer(timers, "send_and_model_turn"):
            run_cmd(
                [agent_browser, "fill", "#input", prompt],
                env=env,
                timeout=20,
                secrets=secrets,
            )
            time.sleep(0.25)
            run_cmd([agent_browser, "click", "#sendBtn"], env=env, timeout=20)
            server_result = wait_for_model_reply(
                client=client,
                bot_id=bot_id,
                expected_token=expected_token,
                expected_harness=harness,
                expected_model=model,
                min_msg_count=min_count,
                timeout_sec=timeout_sec,
                require_tools=require_tools,
            )

        with StageTimer(timers, "ui_assert_and_screenshot"):
            ui_seen = False
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                ev = run_cmd(
                    [agent_browser, "eval", f"(document.body.innerText || '').includes({json.dumps(expected_token)})"],
                    env=env,
                    check=False,
                    timeout=15,
                )
                if ev.returncode == 0 and "true" in ev.stdout.lower():
                    ui_seen = True
                    break
                time.sleep(0.5)
            if ui_seen and server_result.get("mediaCount", 0) > 0:
                img_deadline = time.monotonic() + 8
                while time.monotonic() < img_deadline:
                    ev_img = run_cmd(
                        [
                            agent_browser,
                            "eval",
                            "(() => { const imgs = Array.from(document.querySelectorAll('img')); return imgs.length > 0 && imgs.every(i => i.complete && i.naturalWidth > 0); })()",
                        ],
                        env=env,
                        check=False,
                        timeout=10,
                    )
                    if ev_img.returncode == 0 and "true" in ev_img.stdout.lower():
                        break
                    time.sleep(0.4)
            done_shot = report_dir / "web_done.png"
            run_cmd([agent_browser, "screenshot", str(done_shot)], env=env, check=False, timeout=20)
            screenshots["done"] = str(done_shot)
            if not ui_seen and server_result.get("replyRole") == "assistant":
                raise RegressionError("Web UI did not render the live assistant reply")

        return {
            "platform": "web",
            "status": "passed",
            "uiRendered": ui_seen,
            "server": server_result,
            "timings": timers.timings,
            "screenshots": screenshots,
        }
    finally:
        run_cmd([agent_browser, "close"], env=env, check=False, timeout=15)


def run_ios_platform(
    *,
    platform_label: str,
    agent_device_cmd: str,
    app_bundle_id: str,
    pairing_link: str,
    bot_id: str,
    prompt: str,
    expected_token: str,
    client: HubClient,
    harness: str,
    model: str,
    timeout_sec: int,
    report_dir: Path,
    secrets: list[str],
    require_tools: bool = False,
) -> dict[str, Any]:
    if not agent_device_cmd.strip():
        raise RegressionError(
            f"{platform_label} requires --{platform_label}-agent-device-cmd (obtained from device_open or agent-device)"
        )
    base_cmd = shlex.split(agent_device_cmd)
    timers = TimerBook()
    deep_link = build_deep_link(pairing_link, bot_id)
    screenshots: dict[str, str] = {}

    with StageTimer(timers, "launch_and_connect"):
        run_cmd(base_cmd + ["open", app_bundle_id, "--relaunch"], timeout=240, secrets=secrets)
        time.sleep(1.0)
        run_cmd(base_cmd + ["open", app_bundle_id, deep_link], timeout=60, secrets=secrets)

        input_ref = ""
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            snap = run_cmd(base_cmd + ["snapshot", "-i"], check=False, timeout=30)
            if snap.returncode == 0 and snap.stdout:
                input_ref = _find_agent_device_ref(snap.stdout, ["chat.composer.input", "Message ", "给 "], ["TextField", "TextView", "textField", "textView"])
                if input_ref:
                    break
            time.sleep(1.0)
        if not input_ref:
            fail_shot = report_dir / f"{platform_label}_connect_timeout.png"
            run_cmd(base_cmd + ["screenshot", str(fail_shot)], check=False, timeout=30)
            raise RegressionError(f"{platform_label} did not reach composer for bot {bot_id}")

        ready_shot = report_dir / f"{platform_label}_ready.png"
        run_cmd(base_cmd + ["screenshot", str(ready_shot)], check=False, timeout=30)
        screenshots["ready"] = str(ready_shot)

    min_count = len(client.messages(bot_id, limit=50))
    with StageTimer(timers, "send_and_model_turn"):
        run_cmd(base_cmd + ["fill", input_ref, prompt, "--delay-ms", "40", "--settle"], timeout=60, secrets=secrets)
        time.sleep(0.4)
        snap = run_cmd(base_cmd + ["snapshot", "-i"], check=False, timeout=30)
        send_ref = _find_agent_device_ref(
            snap.stdout if snap.returncode == 0 else "",
            ["chat.composer.send", "Send", "发送"],
            ["Button", "button"],
        )
        if send_ref:
            run_cmd(base_cmd + ["press", send_ref, "--settle"], timeout=20)
        else:
            run_cmd(base_cmd + ["type", "\n"], check=False, timeout=20)

        server_result = wait_for_model_reply(
            client=client,
            bot_id=bot_id,
            expected_token=expected_token,
            expected_harness=harness,
            expected_model=model,
            min_msg_count=min_count,
            timeout_sec=timeout_sec,
            require_tools=require_tools,
        )

    with StageTimer(timers, "ui_assert_and_screenshot"):
        ui_seen = False
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            snap = run_cmd(base_cmd + ["snapshot"], check=False, timeout=20)
            if snap.returncode == 0 and expected_token in snap.stdout:
                ui_seen = True
                break
            time.sleep(0.75)
        if ui_seen and server_result.get("mediaCount", 0) > 0:
            time.sleep(3.0)
        done_shot = report_dir / f"{platform_label}_done.png"
        run_cmd(base_cmd + ["screenshot", str(done_shot)], check=False, timeout=20)
        screenshots["done"] = str(done_shot)
        if not ui_seen and server_result.get("replyRole") == "assistant":
            raise RegressionError(f"{platform_label} UI did not render live reply {expected_token!r}")

    return {
        "platform": platform_label,
        "status": "passed",
        "uiRendered": ui_seen,
        "server": server_result,
        "timings": timers.timings,
        "screenshots": screenshots,
    }


def _find_agent_device_ref(snapshot_text: str, needles: list[str], preferred_types: list[str]) -> str:
    lines = snapshot_text.splitlines()
    for needle in needles:
        for line in lines:
            if needle in line:
                m = re.search(r"(@[a-zA-Z0-9:_-]+)", line)
                if m:
                    return m.group(1)
    for ptype in preferred_types:
        for line in lines:
            if ptype in line:
                m = re.search(r"(@[a-zA-Z0-9:_-]+)", line)
                if m:
                    return m.group(1)
    return ""


def _parse_android_bounds(bounds: str) -> tuple[int, int] | None:
    m = re.fullmatch(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", bounds.strip())
    if not m:
        return None
    x1, y1, x2, y2 = (int(m.group(i)) for i in range(1, 5))
    return (x1 + x2) // 2, (y1 + y2) // 2


def _adb_dump_ui_xml(adb: str, serial: str) -> str:
    run_cmd([adb, "-s", serial, "shell", "uiautomator", "dump", "/sdcard/pebble_e2e_ui.xml"], timeout=20)
    proc = run_cmd([adb, "-s", serial, "shell", "cat", "/sdcard/pebble_e2e_ui.xml"], timeout=15)
    return proc.stdout


def _find_android_node_center(xml_text: str, *, resource_id: str = "", content_desc: str = "") -> tuple[int, int] | None:
    try:
        root = ET.fromstring(xml_text)
    except ET.ParseError:
        return None
    for node in root.iter("node"):
        rid = node.attrib.get("resource-id", "")
        cdesc = node.attrib.get("content-desc", "")
        if resource_id and (rid == resource_id or rid.endswith("/" + resource_id)):
            return _parse_android_bounds(node.attrib.get("bounds", ""))
        if content_desc and content_desc in cdesc:
            return _parse_android_bounds(node.attrib.get("bounds", ""))
    return None


def _adb_screencap(adb: str, serial: str, out_path: Path) -> None:
    proc = subprocess.run(
        [adb, "-s", serial, "exec-out", "screencap", "-p"],
        capture_output=True,
        timeout=20,
    )
    if proc.returncode == 0 and proc.stdout:
        out_path.write_bytes(proc.stdout)


def run_android_platform(
    *,
    serial: str,
    apk_path: Path | None,
    pairing_link: str,
    bot_id: str,
    prompt: str,
    expected_token: str,
    client: HubClient,
    harness: str,
    model: str,
    timeout_sec: int,
    report_dir: Path,
    secrets: list[str],
    require_tools: bool = False,
) -> dict[str, Any]:
    adb = resolve_adb()
    if not adb:
        raise RegressionError("adb not found")

    timers = TimerBook()
    screenshots: dict[str, str] = {}

    if apk_path and apk_path.is_file():
        with StageTimer(timers, "install"):
            run_cmd([adb, "-s", serial, "install", "-r", str(apk_path)], timeout=120)

    deep_link = build_deep_link(pairing_link, bot_id)
    with StageTimer(timers, "launch_and_connect"):
        am_cmd = (
            f"am start -W -a android.intent.action.VIEW "
            f"-d {shlex.quote(deep_link)} ai.pebble.android"
        )
        run_cmd(
            [adb, "-s", serial, "shell", am_cmd],
            timeout=30,
            secrets=secrets,
        )
        input_pt = None
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            xml = _adb_dump_ui_xml(adb, serial)
            input_pt = _find_android_node_center(xml, resource_id="chat.composer.input")
            if input_pt:
                break
            time.sleep(1.0)
        if not input_pt:
            fail_shot = report_dir / "android_connect_timeout.png"
            _adb_screencap(adb, serial, fail_shot)
            raise RegressionError(f"Android did not reach chat composer for bot {bot_id}")

        ready_shot = report_dir / "android_ready.png"
        _adb_screencap(adb, serial, ready_shot)
        screenshots["ready"] = str(ready_shot)

    min_count = len(client.messages(bot_id, limit=50))
    with StageTimer(timers, "send_and_model_turn"):
        run_cmd([adb, "-s", serial, "shell", "input", "tap", str(input_pt[0]), str(input_pt[1])], timeout=10)
        time.sleep(0.3)
        escaped = prompt.replace(" ", "%s")
        run_cmd([adb, "-s", serial, "shell", f"input text {shlex.quote(escaped)}"], timeout=20, secrets=secrets)
        time.sleep(0.4)
        xml = _adb_dump_ui_xml(adb, serial)
        send_pt = _find_android_node_center(xml, resource_id="chat.composer.send")
        if not send_pt:
            send_pt = _find_android_node_center(xml, content_desc="Send") or _find_android_node_center(xml, content_desc="发送")
        if not send_pt:
            raise RegressionError("Could not locate chat.composer.send button on Android")
        run_cmd([adb, "-s", serial, "shell", "input", "tap", str(send_pt[0]), str(send_pt[1])], timeout=10)

        server_result = wait_for_model_reply(
            client=client,
            bot_id=bot_id,
            expected_token=expected_token,
            expected_harness=harness,
            expected_model=model,
            min_msg_count=min_count,
            timeout_sec=timeout_sec,
            require_tools=require_tools,
        )

    with StageTimer(timers, "ui_assert_and_screenshot"):
        ui_seen = False
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            xml = _adb_dump_ui_xml(adb, serial)
            if expected_token in xml:
                ui_seen = True
                break
            time.sleep(0.75)
        if ui_seen and server_result.get("mediaCount", 0) > 0:
            time.sleep(2.5)
        done_shot = report_dir / "android_done.png"
        _adb_screencap(adb, serial, done_shot)
        screenshots["done"] = str(done_shot)
        if not ui_seen and server_result.get("replyRole") == "assistant":
            raise RegressionError(f"Android UI did not render live reply {expected_token!r}")

    return {
        "platform": "android",
        "status": "passed",
        "uiRendered": ui_seen,
        "server": server_result,
        "timings": timers.timings,
        "screenshots": screenshots,
    }


def render_markdown_report(report: dict[str, Any]) -> str:
    lines = [
        "# Pebble Real Remote Regression Report",
        "",
        f"- **Run ID**: `{report['runId']}`",
        f"- **Timestamp (UTC)**: `{report['timestamp']}`",
        f"- **Remote Target**: `{report['remoteLabel']}` (server `{report['serverVersion']}`, proto `{report['protocolVersion']}`)",
        f"- **Harness / Model**: `{report['harness']}` / `{report['model']}`",
        f"- **Temporary Bot**: `{report['botId']}` (cleaned up: `{report['botCleanedUp']}`)",
        f"- **Grand Total Wall Time**: `{report['grandTotalSec']}s`",
        f"- **Overall Status**: `{'PASSED' if report['passed'] else 'FAILED'}`",
        "",
        "## Global Stage Timings",
        "",
        "| Stage | Duration (s) |",
        "|---|---:|",
    ]
    for k, v in (report.get("globalTimings") or {}).items():
        lines.append(f"| `{k}` | {v:.2f} |")
    lines.append(f"| **`grand_total`** | **{report['grandTotalSec']:.2f}** |")
    lines.append("")
    lines.append("## Per-Platform Results")
    lines.append("")
    lines.append("| Platform | Status | UI Rendered | Reply Role | Tools | Media | Model Turn (ms) | Platform Timings (s) |")
    lines.append("|---|---|---|---|---|---:|---:|---|")
    for res in report.get("platforms") or []:
        srv = res.get("server") or {}
        tmap = res.get("timings") or {}
        t_str = ", ".join(f"{k}={v:.2f}s" for k, v in tmap.items())
        tools_str = ", ".join(srv.get("tools") or []) or "-"
        status = res.get("status", "unknown")
        if res.get("error"):
            status = f"{status}: {res['error'][:80]}"
        lines.append(
            f"| `{res.get('platform')}` | {status} | {res.get('uiRendered', False)} | "
            f"`{srv.get('replyRole', '-')}` | `{tools_str}` | {srv.get('mediaCount', 0)} | {srv.get('durationMs', 0)} | {t_str} |"
        )
    lines.append("")
    lines.append("## Screenshots")
    lines.append("")
    for res in report.get("platforms") or []:
        shots = res.get("screenshots") or {}
        if not shots:
            continue
        lines.append(f"### {res['platform']}")
        for label, path in shots.items():
            lines.append(f"![{res['platform']} {label}]({path})")
        lines.append("")
    return "\n".join(lines)


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    env_file_vals = load_env_file(DEFAULT_ENV_FILE)

    def env_default(name: str, fallback: str = "") -> str:
        return os.environ.get(name) or env_file_vals.get(name) or fallback

    p = argparse.ArgumentParser(description="Run real remote model regression across Pebble clients.")
    p.add_argument(
        "--platforms",
        default=env_default("PEBBLE_E2E_PLATFORMS", "macos,web"),
        help="Comma-separated platforms: macos,ios,ipad,android,web (or 'all')",
    )
    p.add_argument(
        "--remote-link",
        default=env_default("PEBBLE_E2E_REMOTE_LINK", ""),
        help="Remote pairing link (tailcat://...#token=... or http(s)://...#token=...)",
    )
    p.add_argument(
        "--remote-token",
        default=env_default("PEBBLE_E2E_REMOTE_TOKEN", ""),
        help="Optional separate API token (if not embedded as #token= in --remote-link)",
    )
    p.add_argument(
        "--remote-ssh",
        default=env_default("PEBBLE_E2E_REMOTE_SSH", ""),
        help="Optional SSH host alias for remote Mac mini (e.g. mac-mini) to auto-discover live Tailcat link & deploy updates",
    )
    p.add_argument(
        "--update-local-macos",
        default=env_default("PEBBLE_E2E_UPDATE_LOCAL_MACOS", ""),
        help="Optional local installed macOS Pebble.app path to update & relaunch smoothly (e.g. /Users/.../codespace/bot-hub/bin/Pebble.app)",
    )
    p.add_argument(
        "--update-remote",
        action="store_true",
        help="Deploy locally built & signed bin/Pebble.app to --remote-ssh and restart it before testing",
    )
    p.add_argument(
        "--remote-app-path",
        default=env_default("PEBBLE_E2E_REMOTE_APP_PATH", "/Applications/Pebble.app"),
        help="Remote macOS Pebble.app install path when --update-remote is set",
    )
    p.add_argument(
        "--build",
        action="store_true",
        help="Build selected platforms before running regression",
    )
    p.add_argument(
        "--macos-app",
        default=env_default("PEBBLE_E2E_MACOS_APP", str(REPO_ROOT / "bin/Pebble.app")),
        help="Path to local macOS Pebble.app under test",
    )
    p.add_argument(
        "--ios-agent-device-cmd",
        default=env_default("PEBBLE_E2E_IOS_AGENT_DEVICE_CMD", ""),
        help="Bound agent-device command for iOS Simulator (e.g. from T3 device_open)",
    )
    p.add_argument(
        "--ipad-agent-device-cmd",
        default=env_default("PEBBLE_E2E_IPAD_AGENT_DEVICE_CMD", ""),
        help="Bound agent-device command for iPadOS Simulator",
    )
    p.add_argument(
        "--ios-bundle-id",
        default=env_default("PEBBLE_E2E_IOS_BUNDLE_ID", "local.pebble.mobile"),
        help="iOS/iPadOS bundle identifier",
    )
    p.add_argument(
        "--android-serial",
        default=env_default("PEBBLE_E2E_ANDROID_SERIAL", ""),
        help="Android adb device serial (e.g. 127.0.0.1:6610 for BlueStacks)",
    )
    p.add_argument(
        "--android-apk",
        default=env_default(
            "PEBBLE_E2E_ANDROID_APK",
            str(REPO_ROOT / "apps/android/app/build/outputs/apk/release/app-release.apk"),
        ),
        help="Path to Android Release APK to install",
    )
    p.add_argument(
        "--harness",
        required=False,
        default=env_default("PEBBLE_E2E_HARNESS", "opencode"),
        help="Target harness on remote Hub (e.g. opencode, codex, dsh, claude)",
    )
    p.add_argument(
        "--model",
        required=False,
        default=env_default("PEBBLE_E2E_MODEL", ""),
        help="Explicit target model ID on remote Hub",
    )
    p.add_argument(
        "--allow-unlisted-model",
        action="store_true",
        help="Allow using a model ID not listed by /api/models",
    )
    p.add_argument(
        "--ui-switch-model",
        action="store_true",
        help="Also test switching the model through in-app ChatSettingsSheet UI",
    )
    p.add_argument(
        "--task",
        choices=["smoke", "tool", "screen", "desktop"],
        default="desktop",
        help="Deterministic regression task preset: desktop (AX click + screenshot), screen (launch app + screenshot), tool (workspace file), smoke",
    )
    p.add_argument(
        "--timeout",
        type=int,
        default=120,
        help="Timeout in seconds waiting for each model turn",
    )
    p.add_argument(
        "--keep-bot",
        action="store_true",
        help="Keep temporary remote bot after run (for debugging)",
    )
    p.add_argument(
        "--report-dir",
        default="",
        help="Directory for report.json, report.md, and screenshots (defaults to temp dir outside repo)",
    )
    return p.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    grand_start = time.monotonic()
    run_id = make_run_id()
    bot_id = f"{TEMP_BOT_PREFIX}{run_id}"
    global_timers = TimerBook()
    secrets: list[str] = []
    bg_procs: list[BackgroundProcess] = []

    raw_platforms = [x.strip().lower() for x in args.platforms.split(",") if x.strip()]
    if "all" in raw_platforms:
        platforms = ["macos", "ios", "ipad", "android", "web"]
    else:
        platforms = raw_platforms

    report_dir = Path(args.report_dir) if args.report_dir else Path(tempfile.mkdtemp(prefix=f"pebble-e2e-report-{run_id}-"))
    report_dir.mkdir(parents=True, exist_ok=True)

    if args.build:
        if "web" in platforms or args.update_remote:
            with StageTimer(global_timers, "build_web"):
                run_cmd(["make", "web"], cwd=REPO_ROOT, timeout=300)
        if "macos" in platforms or args.update_remote:
            with StageTimer(global_timers, "build_macos"):
                run_cmd(["make", "app"], cwd=REPO_ROOT, timeout=600)
        if "android" in platforms:
            with StageTimer(global_timers, "build_android"):
                run_cmd(["make", "android-native"], cwd=REPO_ROOT, timeout=600)

    if args.update_local_macos:
        with StageTimer(global_timers, "update_local_macos"):
            update_local_macos_app(Path(args.macos_app), Path(args.update_local_macos))

    if args.update_remote:
        if not args.remote_ssh:
            raise RegressionError("--update-remote requires --remote-ssh <host>")
        expected_commit = run_cmd(["git", "rev-parse", "--short", "HEAD"], cwd=REPO_ROOT).stdout.strip()
        with StageTimer(global_timers, "deploy_remote"):
            deploy_macos_app_to_remote(
                local_app=Path(args.macos_app),
                ssh_host=args.remote_ssh,
                remote_app_path=args.remote_app_path,
                expected_commit=expected_commit,
            )

    remote_label = args.remote_ssh or "remote-link"
    pairing_link = ""
    token = args.remote_token.strip()
    control_base_url = ""
    web_proxy_url = ""

    bot_created = False
    bot_cleaned_up = False
    client: HubClient | None = None
    platform_results: list[dict[str, Any]] = []
    server_version = ""
    protocol_version = 0

    try:
        with StageTimer(global_timers, "preflight"):
            if args.remote_ssh and not args.remote_link:
                rinfo = fetch_remote_connection_via_ssh(args.remote_ssh)
                token = token or str(rinfo.get("token") or "")
                tc_link = str(rinfo.get("tailcatLink") or "").strip()
                ts_link = str(rinfo.get("tailscaleLink") or "").strip()
                chosen_link = tc_link or ts_link
                if not chosen_link:
                    raise RegressionError(f"Remote host {args.remote_ssh} has neither tailcat nor tailscale link active")
                pairing_link = build_pairing_link(chosen_link, token)
                secrets.extend([token, pairing_link])
                fwd_port, fwd_proc = start_ssh_port_forward(args.remote_ssh, int(rinfo.get("port") or 3789))
                bg_procs.append(fwd_proc)
                control_base_url = f"http://127.0.0.1:{fwd_port}"
            else:
                if not args.remote_link:
                    raise RegressionError("Provide --remote-link or --remote-ssh (or configure ~/.config/pebble/e2e.env)")
                clean, extracted = split_link_and_token(args.remote_link, token)
                token = extracted
                pairing_link = build_pairing_link(clean, token)
                secrets.extend([token, pairing_link])
                if clean.startswith("tailcat://"):
                    pebble_bin = Path(args.macos_app) / "Contents/Resources/bin/pebble"
                    if not pebble_bin.is_file():
                        pebble_bin = REPO_ROOT / "bin/pebble"
                    px_port, px_proc = start_tailcat_proxy(pebble_bin, clean, secrets)
                    bg_procs.append(px_proc)
                    control_base_url = f"http://127.0.0.1:{px_port}"
                    web_proxy_url = control_base_url
                else:
                    control_base_url = clean
                    web_proxy_url = clean

            client = HubClient(control_base_url, token, secrets)
            if not client.healthz():
                raise RegressionError("Remote Hub /healthz check failed")
            meta = client.meta()
            server_version = str(meta.get("version") or "unknown")
            protocol_version = int(meta.get("protocolVersion") or 0)
            settings = client.settings()
            installed_ids = {
                h.get("id") for h in (settings.get("harnesses") or []) if h.get("installed")
            }
            if args.harness not in installed_ids:
                raise RegressionError(
                    f"Harness {args.harness!r} is not installed on remote Hub (installed: {sorted(installed_ids)})"
                )
            if args.model and not args.allow_unlisted_model:
                avail = client.models(args.harness)
                if avail and args.model not in avail:
                    raise RegressionError(
                        f"Model {args.model!r} not in remote /api/models?harness={args.harness} "
                        f"(sample: {avail[:8]}; pass --allow-unlisted-model to override)"
                    )

        with StageTimer(global_timers, "create_temp_bot"):
            if args.task == "desktop":
                bot_instructions = DESKTOP_BOT_INSTRUCTIONS
            elif args.task == "screen":
                bot_instructions = SCREEN_BOT_INSTRUCTIONS
            else:
                bot_instructions = (
                    "You are an ephemeral automated regression test bot. "
                    "Follow the user's request verbatim and always invoke send_message "
                    "with ONLY the exact requested output string."
                )
            create_payload: dict[str, Any] = {
                "id": bot_id,
                "name": f"E2E Reg {run_id}",
                "description": "Ephemeral automated remote regression test bot",
                "harness": args.harness,
                "permissionMode": "auto",
                "privateSessions": True,
                "instructions": bot_instructions,
            }
            if args.model and not args.ui_switch_model:
                create_payload["model"] = args.model
            client.create_bot(create_payload, validate=not args.allow_unlisted_model)
            bot_created = True

        if "web" in platforms and not web_proxy_url:
            clean_link, _ = split_link_and_token(pairing_link)
            if clean_link.startswith("tailcat://"):
                pebble_bin = Path(args.macos_app) / "Contents/Resources/bin/pebble"
                if not pebble_bin.is_file():
                    pebble_bin = REPO_ROOT / "bin/pebble"
                with StageTimer(global_timers, "web_tailcat_proxy"):
                    px_port, px_proc = start_tailcat_proxy(pebble_bin, clean_link, secrets)
                    bg_procs.append(px_proc)
                    web_proxy_url = f"http://127.0.0.1:{px_port}"
            else:
                web_proxy_url = control_base_url

        require_tools = args.task in ("tool", "screen", "desktop")
        for idx, plat in enumerate(platforms):
            print(f"[e2e] starting platform={plat} bot={bot_id} model={args.harness}/{args.model} task={args.task}", file=sys.stderr, flush=True)
            plat_run_id = f"{run_id}-{plat}"
            if args.task == "desktop":
                prompt, expected_token = make_desktop_task(plat_run_id)
            elif args.task == "screen":
                prompt, expected_token = make_screen_task(plat_run_id)
            elif args.task == "tool":
                probe_code = f"PROBE_{plat_run_id}"
                client.write_workspace_file(bot_id, ".e2e-probe.txt", probe_code + "\n")
                expected_token = f"PEBBLE_E2E_OK:{plat_run_id}:{probe_code}"
                prompt = (
                    f"Read the file .e2e-probe.txt in your workspace and call send_message "
                    f"with ONLY this exact string: {expected_token}"
                )
            else:
                prompt, expected_token = make_smoke_task(plat_run_id)

            try:
                if plat == "macos":
                    res = run_macos_platform(
                        app_path=Path(args.macos_app),
                        pairing_link=pairing_link,
                        bot_id=bot_id,
                        prompt=prompt,
                        expected_token=expected_token,
                        client=client,
                        harness=args.harness,
                        model=args.model,
                        ui_switch_model=(args.ui_switch_model and idx == 0),
                        timeout_sec=args.timeout,
                        report_dir=report_dir,
                        secrets=secrets,
                        require_tools=require_tools,
                    )
                elif plat == "web":
                    res = run_web_platform(
                        web_url=web_proxy_url,
                        token=token,
                        bot_id=bot_id,
                        prompt=prompt,
                        expected_token=expected_token,
                        client=client,
                        harness=args.harness,
                        model=args.model,
                        timeout_sec=args.timeout,
                        report_dir=report_dir,
                        secrets=secrets,
                        require_tools=require_tools,
                    )
                elif plat in ("ios", "ipad"):
                    cmd_str = args.ios_agent_device_cmd if plat == "ios" else args.ipad_agent_device_cmd
                    res = run_ios_platform(
                        platform_label=plat,
                        agent_device_cmd=cmd_str,
                        app_bundle_id=args.ios_bundle_id,
                        pairing_link=pairing_link,
                        bot_id=bot_id,
                        prompt=prompt,
                        expected_token=expected_token,
                        client=client,
                        harness=args.harness,
                        model=args.model,
                        timeout_sec=args.timeout,
                        report_dir=report_dir,
                        secrets=secrets,
                        require_tools=require_tools,
                    )
                elif plat == "android":
                    if not args.android_serial:
                        raise RegressionError("android platform requires --android-serial (e.g. 127.0.0.1:6610)")
                    res = run_android_platform(
                        serial=args.android_serial,
                        apk_path=Path(args.android_apk) if args.android_apk else None,
                        pairing_link=pairing_link,
                        bot_id=bot_id,
                        prompt=prompt,
                        expected_token=expected_token,
                        client=client,
                        harness=args.harness,
                        model=args.model,
                        timeout_sec=args.timeout,
                        report_dir=report_dir,
                        secrets=secrets,
                        require_tools=require_tools,
                    )
                else:
                    raise RegressionError(f"Unsupported platform: {plat!r}")
                platform_results.append(res)
                print(
                    f"[e2e] finished platform={plat} status={res.get('status')} timings={res.get('timings')}",
                    file=sys.stderr,
                    flush=True,
                )
            except Exception as e:
                err_msg = redact_secrets(str(e), secrets)
                print(f"[e2e] FAILED platform={plat}: {err_msg}", file=sys.stderr, flush=True)
                platform_results.append(
                    {
                        "platform": plat,
                        "status": "failed",
                        "uiRendered": False,
                        "error": err_msg,
                    }
                )
    finally:
        with StageTimer(global_timers, "cleanup"):
            if bot_created and client and not args.keep_bot:
                try:
                    client.delete_bot(bot_id)
                    bot_cleaned_up = True
                except Exception as e:
                    print(f"[warn] failed to delete temp bot {bot_id}: {redact_secrets(str(e), secrets)}", file=sys.stderr)
            for bp in reversed(bg_procs):
                bp.stop()

    passed = bool(platform_results) and all(r.get("status") == "passed" for r in platform_results)
    report = {
        "runId": run_id,
        "timestamp": utc_now_iso(),
        "remoteLabel": remote_label,
        "serverVersion": server_version,
        "protocolVersion": protocol_version,
        "harness": args.harness,
        "model": args.model,
        "botId": bot_id,
        "botCleanedUp": bot_cleaned_up,
        "passed": passed,
        "grandTotalSec": round(time.monotonic() - grand_start, 2),
        "globalTimings": global_timers.timings,
        "platforms": platform_results,
        "reportDir": str(report_dir),
    }

    report_json_path = report_dir / "report.json"
    report_md_path = report_dir / "report.md"
    report_json_path.write_text(
        redact_secrets(json.dumps(report, indent=2, ensure_ascii=False), secrets),
        encoding="utf-8",
    )
    report_md_path.write_text(
        redact_secrets(render_markdown_report(report), secrets),
        encoding="utf-8",
    )

    print(redact_secrets(json.dumps(report, indent=2, ensure_ascii=False), secrets))
    print(f"\nReport written to: {report_md_path}", file=sys.stderr)
    return 0 if passed else 1


if __name__ == "__main__":
    try:
        sys.exit(main())
    except RegressionError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        sys.exit(2)
