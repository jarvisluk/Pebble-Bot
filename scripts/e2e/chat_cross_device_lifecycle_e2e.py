#!/usr/bin/env python3
"""Cross-Host / Cross-Device / Cold & Warm Lifecycle E2E Suite for Pebble Chat.

Runs a real isolated Pebble Hub on a remote host via SSH (default: `mac-mini`,
e.g. 192.168.31.86) and connects multiple real clients from the local host
(MacBook Pro, e.g. 192.168.31.6) through per-client fault-injecting TCP proxies:
  - Web Client (headless Chrome/Edge via raw stdlib CDP WebSocket)
  - Native iOS / iPadOS Simulator (`com.jarvislu.pebble` via SIMCTL_CHILD_PEBBLE_REGRESSION_*)
  - Optional physical iOS device probe (`--physical-ios auto|<udid>`, ephemeral=1 only)

Never touches port 3789, resident Pebble.app, or real user pairing/defaults,
and never shuts down pre-booted simulators.
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import platform
import re
import secrets
import shlex
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Callable

FORBIDDEN_PORTS = {3789}
DEFAULT_IPAD_UDID = "11B932B3-26F3-4FD2-A89E-5266415D8ABF"
DEFAULT_IPHONE_UDID = "FD006E19-2762-4F7E-8A09-B1345C631024"
DEFAULT_IOS_BUNDLE_ID = "com.jarvislu.pebble"
BROKEN_LEGACY_UDIDS = {"00008130-000C58C236F0001C"}

MOCK_ACP_SCRIPT = r'''#!/usr/bin/env python3
import json
import os
import signal
import sys
import threading
import time

cancelled = threading.Event()


def send(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def extract_prompt_text(params):
    parts = []
    for key in ("prompt", "content", "messages"):
        val = params.get(key)
        if isinstance(val, str):
            parts.append(val)
        elif isinstance(val, list):
            for item in val:
                if isinstance(item, dict):
                    t = item.get("text")
                    if isinstance(t, str):
                        parts.append(t)
                    c = item.get("content")
                    if isinstance(c, str):
                        parts.append(c)
                    elif isinstance(c, dict) and isinstance(c.get("text"), str):
                        parts.append(c["text"])
                elif isinstance(item, str):
                    parts.append(item)
    return "\n".join(parts).strip()


def run_prompt(req_id, prompt_text):
    cancelled.clear()
    marker = "E2E"
    for token in prompt_text.split():
        if token.startswith("[") and token.endswith("]"):
            marker = token
            break

    def chunk(text):
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {"update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": text}}},
        })

    def tool(name):
        send({
            "jsonrpc": "2.0",
            "method": "session/update",
            "params": {"update": {"sessionUpdate": "tool_call", "title": name}},
        })

    if "SLOW_STREAM" in prompt_text:
        steps = 20
        for i in range(1, steps + 1):
            if cancelled.is_set():
                chunk(f"\n[CANCELLED_AT_{i}]")
                send({"jsonrpc": "2.0", "id": req_id, "result": {"stopReason": "cancelled"}})
                return
            chunk(f"{marker} slow-chunk-{i:02d} ")
            time.sleep(0.22)
        chunk(f"{marker} slow-done.")
    elif "MULTI_SEGMENT" in prompt_text:
        chunk(f"{marker} Phase 1: inspecting cross-device timeline.\n\n")
        time.sleep(0.15)
        tool("read_file")
        time.sleep(0.2)
        chunk("```python\ndef reconcile_messages(cached, remote):\n")
        for i in range(1, 5):
            if cancelled.is_set():
                send({"jsonrpc": "2.0", "id": req_id, "result": {"stopReason": "cancelled"}})
                return
            chunk(f"    # verify invariant step {i}\n")
            time.sleep(0.08)
        chunk("    return sorted({m['id']: m for m in cached + remote}.values(), key=lambda x: (x['createdAt'], x['id']))\n```\n\n")
        time.sleep(0.15)
        tool("grep_search")
        time.sleep(0.15)
        chunk("| Client | Host | Transport | State |\n| --- | --- | --- | --- |\n| Web CDP | 192.168.31.6 | FaultProxy->LAN | Reconciled |\n| iOS Sim | 192.168.31.6 | FaultProxy->LAN | Reconciled |\n\n")
        chunk(f"{marker} multi-segment-complete.")
    elif "BURST_STALL" in prompt_text:
        chunk(f"{marker} burst-start ")
        time.sleep(0.6)
        for i in range(1, 25):
            if cancelled.is_set():
                send({"jsonrpc": "2.0", "id": req_id, "result": {"stopReason": "cancelled"}})
                return
            chunk(f"b{i:02d} ")
        chunk(f"{marker} burst-complete.")
    else:
        chunk(f"{marker} ")
        time.sleep(0.08)
        chunk("ack-from-mac-mini: ")
        time.sleep(0.08)
        chunk("roundtrip-ok.")

    send({"jsonrpc": "2.0", "id": req_id, "result": {"stopReason": "end_turn"}})


def main():
    signal.signal(signal.SIGTERM, lambda *_: cancelled.set())
    worker = None
    for raw in sys.stdin:
        line = raw.strip()
        if not line:
            continue
        try:
            msg = json.loads(line)
        except Exception:
            continue
        method = msg.get("method", "")
        req_id = msg.get("id")
        if method == "initialize":
            send({"jsonrpc": "2.0", "id": req_id, "result": {"protocolVersion": 1}})
        elif method == "session/new":
            send({"jsonrpc": "2.0", "id": req_id, "result": {"sessionId": "cross-acp-session-1"}})
        elif method == "session/load":
            sid = (msg.get("params") or {}).get("sessionId") or "cross-acp-session-1"
            send({"jsonrpc": "2.0", "id": req_id, "result": {"sessionId": sid}})
        elif method == "session/cancel":
            cancelled.set()
        elif method == "session/prompt":
            prompt_text = extract_prompt_text(msg.get("params") or {})
            if worker and worker.is_alive():
                worker.join(timeout=1.0)
            worker = threading.Thread(target=run_prompt, args=(req_id, prompt_text), daemon=True)
            worker.start()


if __name__ == "__main__":
    main()
'''


def pick_free_port(host: str = "127.0.0.1") -> int:
    for _ in range(32):
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.bind((host, 0))
            port = int(s.getsockname()[1])
        if port not in FORBIDDEN_PORTS:
            return port
    raise RuntimeError("unable to allocate a free non-3789 port")


def extract_durable_messages(messages: list[dict[str, Any]]) -> list[dict[str, Any]]:
    out = []
    for m in messages:
        if not isinstance(m, dict):
            continue
        mid = str(m.get("id") or "")
        role = str(m.get("role") or "")
        from_val = str(m.get("from") or "")
        if not mid:
            continue
        if role == "system" and from_val in ("command", "error"):
            continue
        if mid.startswith(("local-", "local_", "cmd_", "command_", "error_")):
            continue
        out.append(m)
    return out


def find_duplicate_ids(messages: list[dict[str, Any]]) -> list[str]:
    seen: set[str] = set()
    dups: list[str] = []
    for m in messages:
        mid = str(m.get("id") or "")
        if not mid:
            continue
        if mid in seen:
            dups.append(mid)
        seen.add(mid)
    return dups


def assert_timeline_consistent(ref_msgs: list[dict[str, Any]], other_msgs: list[dict[str, Any]]) -> tuple[bool, str]:
    ref = extract_durable_messages(ref_msgs)
    other = extract_durable_messages(other_msgs)
    ref_dups = find_duplicate_ids(ref)
    if ref_dups:
        return False, f"reference timeline has duplicate ids: {ref_dups}"
    other_dups = find_duplicate_ids(other)
    if other_dups:
        return False, f"target timeline has duplicate ids: {other_dups}"
    if len(ref) != len(other):
        return False, f"durable message count mismatch: ref={len(ref)} other={len(other)}"
    for idx, (a, b) in enumerate(zip(ref, other)):
        if a.get("id") != b.get("id"):
            return False, f"id mismatch at index {idx}: ref={a.get('id')} other={b.get('id')}"
        if a.get("role") != b.get("role"):
            return False, f"role mismatch at index {idx} ({a.get('id')}): ref={a.get('role')} other={b.get('role')}"
        if (a.get("text") or "").strip() != (b.get("text") or "").strip():
            return False, f"text mismatch at index {idx} ({a.get('id')})"
    return True, f"consistent ({len(ref)} durable messages)"


def validate_interaction_matrix(md_path: Path) -> dict[str, Any]:
    text = md_path.read_text(encoding="utf-8")
    prefixes = {
        "CMP": set(),
        "STR": set(),
        "SCR": set(),
        "LCF": set(),
        "NET": set(),
        "XDV": set(),
        "CMB": set(),
        "XTC": set(),
    }
    for prefix in prefixes:
        for m in re.finditer(rf"`({prefix}-\d{{2}})`", text):
            prefixes[prefix].add(m.group(1))
    counts = {k: len(v) for k, v in prefixes.items()}
    missing = []
    mins = {"CMP": 14, "STR": 16, "SCR": 12, "LCF": 10, "NET": 10, "XDV": 10, "CMB": 24, "XTC": 8}
    for k, floor in mins.items():
        if counts[k] < floor:
            missing.append(f"{k}: {counts[k]} < {floor}")
    return {"counts": counts, "ok": not missing, "missing": missing}


class FaultProxy:
    """Per-client TCP proxy supporting surgical freeze (blackhole) and sever (RST/FIN)."""

    def __init__(self, client_id: str, upstream_host: str, upstream_port: int, listen_host: str = "127.0.0.1", listen_port: int = 0):
        self.client_id = client_id
        self.upstream_host = upstream_host
        self.upstream_port = int(upstream_port)
        self.listen_host = listen_host
        self.listen_port = int(listen_port) if listen_port else pick_free_port(listen_host)
        if self.listen_port in FORBIDDEN_PORTS:
            raise ValueError(f"forbidden proxy port: {self.listen_port}")
        self._sock: socket.socket | None = None
        self._stop = threading.Event()
        self._accept_thread: threading.Thread | None = None
        self._lock = threading.Lock()
        self._active_pairs: list[tuple[socket.socket, socket.socket]] = []
        self._freeze_until = 0.0
        self.connections = 0
        self.bytes_up = 0
        self.bytes_down = 0
        self.sever_count = 0
        self.freeze_count = 0
        self.connect_times: list[float] = []

    @property
    def url(self) -> str:
        return f"http://{self.listen_host}:{self.listen_port}"

    def start(self) -> None:
        srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        srv.bind((self.listen_host, self.listen_port))
        srv.listen(64)
        srv.settimeout(0.25)
        self._sock = srv
        self._accept_thread = threading.Thread(target=self._accept_loop, name=f"proxy-{self.client_id}", daemon=True)
        self._accept_thread.start()

    def stop(self) -> None:
        self._stop.set()
        self.sever()
        if self._sock:
            try:
                self._sock.close()
            except OSError:
                pass
        if self._accept_thread:
            self._accept_thread.join(timeout=2.0)

    def freeze(self, duration_sec: float) -> None:
        with self._lock:
            self._freeze_until = max(self._freeze_until, time.monotonic() + max(0.0, duration_sec))
            self.freeze_count += 1

    def unfreeze(self) -> None:
        with self._lock:
            self._freeze_until = 0.0

    def is_frozen(self) -> bool:
        with self._lock:
            return time.monotonic() < self._freeze_until

    def sever(self) -> int:
        with self._lock:
            pairs = list(self._active_pairs)
            self._active_pairs.clear()
            if pairs:
                self.sever_count += 1
        closed = 0
        for client_s, up_s in pairs:
            for s in (client_s, up_s):
                try:
                    s.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass
                try:
                    s.close()
                    closed += 1
                except OSError:
                    pass
        return len(pairs)

    def stats(self) -> dict[str, Any]:
        with self._lock:
            return {
                "clientId": self.client_id,
                "listen": f"{self.listen_host}:{self.listen_port}",
                "upstream": f"{self.upstream_host}:{self.upstream_port}",
                "connections": self.connections,
                "activeConnections": len(self._active_pairs),
                "bytesUp": self.bytes_up,
                "bytesDown": self.bytes_down,
                "severCount": self.sever_count,
                "freezeCount": self.freeze_count,
                "frozen": time.monotonic() < self._freeze_until,
            }

    def _accept_loop(self) -> None:
        assert self._sock is not None
        while not self._stop.is_set():
            try:
                client_s, _ = self._sock.accept()
            except socket.timeout:
                continue
            except OSError:
                break
            try:
                up_s = socket.create_connection((self.upstream_host, self.upstream_port), timeout=5.0)
                up_s.settimeout(None)
                client_s.settimeout(None)
            except OSError:
                try:
                    client_s.close()
                except OSError:
                    pass
                continue
            pair = (client_s, up_s)
            with self._lock:
                self._active_pairs.append(pair)
                self.connections += 1
                self.connect_times.append(time.monotonic())
            t1 = threading.Thread(target=self._pipe, args=(client_s, up_s, True, pair), daemon=True)
            t2 = threading.Thread(target=self._pipe, args=(up_s, client_s, False, pair), daemon=True)
            t1.start()
            t2.start()

    def _pipe(self, src: socket.socket, dst: socket.socket, is_up: bool, pair: tuple[socket.socket, socket.socket]) -> None:
        try:
            src.settimeout(0.25)
            while not self._stop.is_set():
                while self.is_frozen() and not self._stop.is_set():
                    time.sleep(0.05)
                try:
                    data = src.recv(16384)
                except socket.timeout:
                    continue
                if not data:
                    break
                while self.is_frozen() and not self._stop.is_set():
                    time.sleep(0.05)
                with self._lock:
                    if is_up:
                        self.bytes_up += len(data)
                    else:
                        self.bytes_down += len(data)
                dst.sendall(data)
        except OSError:
            pass
        finally:
            with self._lock:
                if pair in self._active_pairs:
                    self._active_pairs.remove(pair)
            for s in (src, dst):
                try:
                    s.close()
                except OSError:
                    pass


class HubAPIClient:
    def __init__(self, base_url: str, token: str):
        self.base_url = base_url.rstrip("/")
        self.token = token

    def request(self, method: str, path: str, body: dict[str, Any] | None = None, timeout: float = 10.0) -> Any:
        url = f"{self.base_url}{path}"
        headers = {"Authorization": f"Bearer {self.token}"}
        data = None
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=data, headers=headers, method=method)
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            if not raw.strip():
                return {}
            return json.loads(raw)

    def healthz(self, timeout: float = 3.0) -> bool:
        try:
            with urllib.request.urlopen(f"{self.base_url}/healthz", timeout=timeout) as resp:
                return resp.status == 200
        except Exception:
            return False

    def get_bots(self) -> list[dict[str, Any]]:
        data = self.request("GET", "/api/bots")
        if isinstance(data, list):
            return data
        return list(data.get("bots") or [])

    def get_bot(self, bot_id: str) -> dict[str, Any] | None:
        for b in self.get_bots():
            if b.get("id") == bot_id:
                return b
        return None

    def get_messages(self, bot_id: str, limit: int = 200) -> list[dict[str, Any]]:
        data = self.request("GET", f"/api/bots/{urllib.parse.quote(bot_id)}/messages?limit={limit}")
        if isinstance(data, list):
            return data
        return list(data.get("messages") or [])

    def send_chat(self, bot_id: str, text: str, async_mode: bool = True) -> dict[str, Any]:
        return self.request(
            "POST",
            f"/api/bots/{urllib.parse.quote(bot_id)}/message",
            {"message": text, "async": async_mode},
            timeout=15.0,
        )

    def interrupt(self, bot_id: str) -> dict[str, Any]:
        return self.request("POST", f"/api/bots/{urllib.parse.quote(bot_id)}/interrupt", {}, timeout=10.0)


def percentile_ms(samples: list[float], pct: float) -> float:
    if not samples:
        return 0.0
    ordered = sorted(samples)
    idx = int(round((pct / 100.0) * (len(ordered) - 1)))
    idx = max(0, min(len(ordered) - 1, idx))
    return round(ordered[idx], 2)


class SSEListener:
    """Lightweight stdlib SSE subscriber that tracks frames, chunk events, and monotonic seq."""

    def __init__(self, base_url: str, token: str, name: str = "sse"):
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.name = name
        self.ready = threading.Event()
        self._stop = threading.Event()
        self._lock = threading.Lock()
        self._resp: Any = None
        self._thread: threading.Thread | None = None
        self.frames = 0
        self.chunk_events = 0
        self.seq_violations = 0
        self.last_seq = 0
        self.last_event_id = ""
        self.reconnects = 0
        self.errors: list[str] = []

    def start(self, auto_reconnect: bool = True) -> None:
        self._stop.clear()
        self._thread = threading.Thread(target=self._run, args=(auto_reconnect,), name=f"sse-{self.name}", daemon=True)
        self._thread.start()

    @staticmethod
    def _shutdown_response(resp: Any) -> None:
        if resp is None:
            return
        # Unblock any thread currently reading from HTTPResponse.fp.readline()
        # by shutting down the underlying TCP socket before closing.
        sock = None
        try:
            fp = getattr(resp, "fp", None)
            raw = getattr(fp, "raw", None) if fp is not None else None
            sock = getattr(raw, "_sock", None) if raw is not None else None
        except Exception:
            sock = None
        if sock is not None:
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except Exception:
                pass
            try:
                sock.close()
            except Exception:
                pass
        try:
            resp.close()
        except Exception:
            pass

    def request_stop(self) -> None:
        self._stop.set()
        with self._lock:
            resp = self._resp
            self._resp = None
        self._shutdown_response(resp)

    def join(self, timeout: float = 2.0) -> None:
        if self._thread is not None:
            self._thread.join(timeout=timeout)

    def stop(self) -> None:
        self.request_stop()
        self.join(timeout=2.0)

    def _run(self, auto_reconnect: bool) -> None:
        attempt = 0
        while not self._stop.is_set():
            url = f"{self.base_url}/api/events"
            headers = {"Authorization": f"Bearer {self.token}", "Accept": "text/event-stream"}
            with self._lock:
                lid = self.last_event_id
            if lid:
                headers["Last-Event-ID"] = lid
            if attempt > 0:
                with self._lock:
                    self.reconnects += 1
            attempt += 1
            resp = None
            try:
                req = urllib.request.Request(url, headers=headers, method="GET")
                resp = urllib.request.urlopen(req, timeout=15.0)
                with self._lock:
                    if self._stop.is_set():
                        self._resp = None
                        stop_now = True
                    else:
                        self._resp = resp
                        stop_now = False
                if stop_now:
                    self._shutdown_response(resp)
                    resp = None
                    break
                cur_event = ""
                for raw in resp:
                    if self._stop.is_set():
                        break
                    line = raw.decode("utf-8", errors="replace").rstrip("\r\n")
                    if line.startswith("event:"):
                        cur_event = line[6:].strip()
                        if cur_event == "ready":
                            self.ready.set()
                    elif line.startswith("id:"):
                        val = line[3:].strip()
                        seq_str = val.split(":", 1)[1] if ":" in val else val
                        try:
                            seq = int(seq_str)
                        except ValueError:
                            seq = 0
                        with self._lock:
                            if seq > 0 and self.last_seq > 0 and seq < self.last_seq:
                                if cur_event != "resync_required":
                                    self.seq_violations += 1
                            if seq > self.last_seq:
                                self.last_seq = seq
                            if val:
                                self.last_event_id = val
                    elif line.startswith("data:"):
                        with self._lock:
                            self.frames += 1
                            if cur_event == "turn_chunk":
                                self.chunk_events += 1
                    elif line == "":
                        cur_event = ""
                resp.close()
            except Exception as exc:
                if not self._stop.is_set():
                    with self._lock:
                        if len(self.errors) < 10:
                            self.errors.append(str(exc))
            finally:
                with self._lock:
                    self._resp = None
            if not auto_reconnect or self._stop.is_set():
                break
            time.sleep(0.1)

    def stats(self) -> dict[str, Any]:
        with self._lock:
            return {
                "name": self.name,
                "frames": self.frames,
                "chunkEvents": self.chunk_events,
                "seqViolations": self.seq_violations,
                "lastSeq": self.last_seq,
                "reconnects": self.reconnects,
                "errorCount": len(self.errors),
            }


class HubProvisioner:
    """Starts an isolated Pebble Hub either remotely over SSH (mac-mini) or locally."""

    def __init__(self, remote_ssh: str | None, run_id: str, token: str, bot_id: str = "cross-bot"):
        self.remote_ssh = remote_ssh
        self.run_id = run_id
        self.token = token
        self.bot_id = bot_id
        self.host = "127.0.0.1"
        self.port = 0
        self.sandbox_dir = ""
        self.pid: int | None = None
        self.bin_path = "/Applications/Pebble.app/Contents/Resources/bin/pebble"
        self._local_proc: subprocess.Popen | None = None

    def _ssh(self, cmd: str, check: bool = True, input_text: str | None = None) -> subprocess.CompletedProcess:
        assert self.remote_ssh is not None
        return subprocess.run(
            ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8", self.remote_ssh, cmd],
            input=input_text,
            text=True,
            capture_output=True,
            check=check,
        )

    def _build_config_json(self, bind_host: str, port: int, mock_script_path: str) -> str:
        cfg = {
            "defaultHarness": "mock-cross",
            "defaultPermissionMode": "auto",
            "defaultModel": "mock/cross-e2e-v1",
            "onboardingCompleted": True,
            "sharedDir": "./workspaces/_shared",
            "stateFile": "./state/sessions.json",
            "messagesDir": "./state/messages",
            "http": {"enabled": True, "host": bind_host, "port": port, "apiToken": self.token},
            "desktop": {"mode": "off", "autoInstall": False},
            "push": {"enabled": False},
            "memory": {"enabled": False},
            "customHarnesses": [
                {
                    "id": "mock-cross",
                    "label": "Mock Cross ACP",
                    "command": "/usr/bin/python3",
                    "args": [mock_script_path],
                    "defaultModels": ["mock/cross-e2e-v1"],
                    "summary": "Deterministic ACP 2.0 streaming harness for cross-device E2E",
                }
            ],
            "bots": [
                {
                    "id": self.bot_id,
                    "name": "Cross E2E Bot",
                    "description": "Isolated bot for cross-host lifecycle testing",
                    "avatar": "pebble-1",
                    "color": "#7aaa98",
                    "workspace": f"./workspaces/{self.bot_id}",
                    "harness": "mock-cross",
                    "model": "mock/cross-e2e-v1",
                    "permissionMode": "auto",
                    "schedules": [],
                }
            ],
        }
        return json.dumps(cfg, indent=2) + "\n"

    def start(self) -> tuple[str, int]:
        if self.remote_ssh:
            ip_res = self._ssh("ipconfig getifaddr en0 || ipconfig getifaddr en1")
            self.host = ip_res.stdout.strip().splitlines()[-1].strip()
            port_res = self._ssh(
                "python3 -c 'import socket; s=socket.socket(); s.bind((\"0.0.0.0\",0)); p=s.getsockname()[1]; s.close(); assert p!=3789; print(p)'"
            )
            self.port = int(port_res.stdout.strip())
            self.sandbox_dir = f"/tmp/pebble-cross-e2e-{self.run_id}"
            mock_path = f"{self.sandbox_dir}/mock_acp.py"
            cfg_json = self._build_config_json("0.0.0.0", self.port, mock_path)
            self._ssh(f"mkdir -p {shlex.quote(self.sandbox_dir)}/config {shlex.quote(self.sandbox_dir)}/state {shlex.quote(self.sandbox_dir)}/workspaces/{self.bot_id} {shlex.quote(self.sandbox_dir)}/workspaces/_shared")
            self._ssh(f"cat > {shlex.quote(mock_path)} && chmod +x {shlex.quote(mock_path)}", input_text=MOCK_ACP_SCRIPT)
            self._ssh(f"cat > {shlex.quote(self.sandbox_dir)}/config/bots.json", input_text=cfg_json)
            local_web_dist = Path(__file__).resolve().parents[2] / "internal" / "web" / "dist"
            if (local_web_dist / "index.html").is_file():
                sdir_q = shlex.quote(self.sandbox_dir)
                subprocess.run(
                    f"tar czf - -C {shlex.quote(str(local_web_dist))} . | ssh -o BatchMode=yes -o ConnectTimeout=8 {shlex.quote(self.remote_ssh)} 'mkdir -p {sdir_q}/web_dist && tar xzf - -C {sdir_q}/web_dist'",
                    shell=True,
                    check=True,
                )
            self._launch_remote()
        else:
            self.host = "127.0.0.1"
            self.port = pick_free_port("127.0.0.1")
            self.sandbox_dir = tempfile.mkdtemp(prefix=f"pebble-cross-e2e-{self.run_id}-")
            root = Path(self.sandbox_dir)
            (root / "config").mkdir(parents=True, exist_ok=True)
            (root / "state").mkdir(parents=True, exist_ok=True)
            (root / "workspaces" / self.bot_id).mkdir(parents=True, exist_ok=True)
            (root / "workspaces" / "_shared").mkdir(parents=True, exist_ok=True)
            mock_path = root / "mock_acp.py"
            mock_path.write_text(MOCK_ACP_SCRIPT, encoding="utf-8")
            os.chmod(mock_path, 0o755)
            (root / "config" / "bots.json").write_text(
                self._build_config_json("127.0.0.1", self.port, str(mock_path)), encoding="utf-8"
            )
            self._launch_local()

        self._wait_healthz(timeout=20.0)
        return self.host, self.port

    def _launch_remote(self) -> None:
        sdir = shlex.quote(self.sandbox_dir)
        cmd = (
            f"cd {sdir} && "
            f"unset PEBBLE_API_TOKEN BOT_HUB_API_TOKEN PEBBLE_HUB_URL BOT_HUB_URL PEBBLE_CONFIG BOT_HUB_CONFIG PEBBLE_WEB_DIST_DIR && "
            f"if [ -f {sdir}/web_dist/index.html ]; then export PEBBLE_WEB_DIST_DIR={sdir}/web_dist; fi && "
            f"nohup {shlex.quote(self.bin_path)} serve -config {sdir}/config/bots.json "
            f">{sdir}/hub.log 2>&1 </dev/null & echo $! > {sdir}/hub.pid && cat {sdir}/hub.pid"
        )
        res = self._ssh(cmd)
        self.pid = int(res.stdout.strip().splitlines()[-1])

    def _launch_local(self) -> None:
        env = dict(os.environ)
        for k in ("PEBBLE_API_TOKEN", "BOT_HUB_API_TOKEN", "PEBBLE_HUB_URL", "BOT_HUB_URL", "PEBBLE_CONFIG", "BOT_HUB_CONFIG"):
            env.pop(k, None)
        repo_root = Path(__file__).resolve().parents[2]
        local_bin = repo_root / "bin" / "pebble"
        bin_to_use = str(local_bin) if local_bin.is_file() and os.access(local_bin, os.X_OK) else self.bin_path
        local_web_dist = repo_root / "internal" / "web" / "dist"
        if (local_web_dist / "index.html").is_file():
            env["PEBBLE_WEB_DIST_DIR"] = str(local_web_dist)
        log_fp = open(Path(self.sandbox_dir) / "hub.log", "ab")
        self._local_proc = subprocess.Popen(
            [bin_to_use, "serve", "-config", str(Path(self.sandbox_dir) / "config" / "bots.json")],
            cwd=self.sandbox_dir,
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=log_fp,
            stderr=subprocess.STDOUT,
        )
        self.pid = self._local_proc.pid

    def _wait_healthz(self, timeout: float = 20.0) -> None:
        client = HubAPIClient(f"http://{self.host}:{self.port}", self.token)
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if client.healthz(timeout=1.5):
                return
            time.sleep(0.2)
        log_tail = ""
        if self.remote_ssh:
            r = self._ssh(f"tail -n 40 {shlex.quote(self.sandbox_dir)}/hub.log 2>/dev/null || true", check=False)
            log_tail = r.stdout
        elif self.sandbox_dir:
            lp = Path(self.sandbox_dir) / "hub.log"
            if lp.exists():
                log_tail = lp.read_text(encoding="utf-8", errors="replace")[-2000:]
        raise RuntimeError(f"hub did not become healthy at {self.host}:{self.port}\n{log_tail}")

    def restart(self) -> None:
        if self.remote_ssh:
            sdir = shlex.quote(self.sandbox_dir)
            if self.pid:
                self._ssh(f"kill -TERM {self.pid} 2>/dev/null || true", check=False)
            time.sleep(0.6)
            if self.pid:
                self._ssh(f"kill -KILL {self.pid} 2>/dev/null || true", check=False)
            self._ssh(f"rm -f {sdir}/hub.pid", check=False)
            time.sleep(0.4)
            self._launch_remote()
        else:
            if self._local_proc and self._local_proc.poll() is None:
                self._local_proc.terminate()
                try:
                    self._local_proc.wait(timeout=5.0)
                except subprocess.TimeoutExpired:
                    self._local_proc.kill()
            time.sleep(0.4)
            self._launch_local()
        self._wait_healthz(timeout=20.0)

    def stop(self) -> None:
        if self.remote_ssh and self.sandbox_dir:
            sdir = shlex.quote(self.sandbox_dir)
            self._ssh(
                f"if [ -f {sdir}/hub.pid ]; then PID=$(cat {sdir}/hub.pid); kill -TERM $PID 2>/dev/null || true; sleep 0.3; kill -KILL $PID 2>/dev/null || true; fi; "
                f"pkill -TERM -f {sdir} 2>/dev/null || true; sleep 0.3; pkill -KILL -f {sdir} 2>/dev/null || true; rm -rf {sdir}",
                check=False,
            )
        elif self.sandbox_dir:
            if self._local_proc and self._local_proc.poll() is None:
                self._local_proc.terminate()
                try:
                    self._local_proc.wait(timeout=5.0)
                except subprocess.TimeoutExpired:
                    self._local_proc.kill()
            shutil.rmtree(self.sandbox_dir, ignore_errors=True)


class SimpleWSClient:
    """Minimal zero-dependency RFC 6455 WebSocket client for Chrome DevTools Protocol."""

    def __init__(self, ws_url: str, timeout: float = 15.0):
        parsed = urllib.parse.urlparse(ws_url)
        host = parsed.hostname or "127.0.0.1"
        port = parsed.port or 80
        path = parsed.path or "/"
        if parsed.query:
            path += f"?{parsed.query}"
        self.sock = socket.create_connection((host, port), timeout=timeout)
        self.sock.settimeout(timeout)
        key = base64.b64encode(os.urandom(16)).decode("ascii")
        handshake = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host}:{port}\r\n"
            "Upgrade: websocket\r\n"
            "Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n\r\n"
        )
        self.sock.sendall(handshake.encode("ascii"))
        buf = b""
        while b"\r\n\r\n" not in buf:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise RuntimeError("WebSocket handshake closed prematurely")
            buf += chunk
        header, rest = buf.split(b"\r\n\r\n", 1)
        if b"101" not in header.splitlines()[0]:
            raise RuntimeError(f"WebSocket handshake rejected: {header!r}")
        self._buf = rest
        self._next_id = 1
        self._lock = threading.Lock()

    def _read_exact(self, n: int) -> bytes:
        while len(self._buf) < n:
            chunk = self.sock.recv(65536)
            if not chunk:
                raise RuntimeError("WebSocket closed")
            self._buf += chunk
        out = self._buf[:n]
        self._buf = self._buf[n:]
        return out

    def _send_frame(self, opcode: int, payload: bytes) -> None:
        mask = os.urandom(4)
        header = bytearray([0x80 | opcode])
        ln = len(payload)
        if ln < 126:
            header.append(0x80 | ln)
        elif ln < 65536:
            header.append(0x80 | 126)
            header.extend(struct.pack("!H", ln))
        else:
            header.append(0x80 | 127)
            header.extend(struct.pack("!Q", ln))
        header.extend(mask)
        masked = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        self.sock.sendall(bytes(header) + masked)

    def _recv_frame(self) -> tuple[int, bytes]:
        while True:
            b1, b2 = self._read_exact(2)
            opcode = b1 & 0x0F
            masked = (b2 & 0x80) != 0
            ln = b2 & 0x7F
            if ln == 126:
                ln = struct.unpack("!H", self._read_exact(2))[0]
            elif ln == 127:
                ln = struct.unpack("!Q", self._read_exact(8))[0]
            mask = self._read_exact(4) if masked else b""
            payload = self._read_exact(ln) if ln else b""
            if masked:
                payload = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
            if opcode == 9:  # ping -> pong
                self._send_frame(10, payload)
                continue
            if opcode == 8:
                raise RuntimeError("WebSocket close frame received")
            return opcode, payload

    def call(self, method: str, params: dict[str, Any] | None = None) -> dict[str, Any]:
        with self._lock:
            cid = self._next_id
            self._next_id += 1
            msg = {"id": cid, "method": method}
            if params:
                msg["params"] = params
            self._send_frame(1, json.dumps(msg).encode("utf-8"))
            while True:
                opcode, payload = self._recv_frame()
                if opcode != 1:
                    continue
                obj = json.loads(payload.decode("utf-8", errors="replace"))
                if obj.get("id") == cid:
                    if "error" in obj:
                        raise RuntimeError(f"CDP {method} error: {obj['error']}")
                    return obj.get("result") or {}

    def close(self) -> None:
        try:
            self.sock.close()
        except OSError:
            pass


def is_headless_shell_binary(path: str) -> bool:
    return os.path.basename(path.replace("\\", "/")).lower() in (
        "chrome-headless-shell",
        "chrome-headless-shell.exe",
        "headless_shell",
        "headless_shell.exe",
    )


def _natural_ver_key(name: str) -> list[tuple[int, int | str]]:
    parts = re.split(r"(\d+)", name)
    return [(1, int(p)) if p.isdigit() else (0, p) for p in parts if p]


def _find_darwin_headless_shell() -> str:
    in_path = shutil.which("chrome-headless-shell")
    if in_path and os.path.isfile(in_path) and os.access(in_path, os.X_OK):
        return in_path
    for direct in ("/opt/homebrew/bin/chrome-headless-shell", "/usr/local/bin/chrome-headless-shell"):
        if os.path.isfile(direct) and os.access(direct, os.X_OK):
            return direct
    home = os.path.expanduser("~")
    arch = "arm64" if platform.machine().lower() in ("arm64", "aarch64") else "x64"
    arch_subdirs = (
        ["chrome-headless-shell-mac-arm64", "chrome-headless-shell-mac", "chrome-headless-shell-mac-x64"]
        if arch == "arm64"
        else ["chrome-headless-shell-mac-x64", "chrome-headless-shell-mac", "chrome-headless-shell-mac-arm64"]
    )
    t3_arches = ["mac-arm64", "mac", "mac-x64"] if arch == "arm64" else ["mac-x64", "mac", "mac-arm64"]

    def scan_dir(root: str) -> str:
        if not os.path.isdir(root):
            return ""
        for rel in ("chrome-headless-shell", *(os.path.join(sub, "chrome-headless-shell") for sub in arch_subdirs)):
            p = os.path.join(root, rel)
            if os.path.isfile(p) and os.access(p, os.X_OK):
                return p
        try:
            entries = sorted(
                (e.name for e in os.scandir(root) if e.is_dir()),
                key=_natural_ver_key,
                reverse=True,
            )
        except OSError:
            return ""
        for d in entries:
            base = os.path.join(root, d)
            for rel in ("chrome-headless-shell", *(os.path.join(sub, "chrome-headless-shell") for sub in arch_subdirs), os.path.join("chrome-mac", "headless_shell")):
                p = os.path.join(base, rel)
                if os.path.isfile(p) and os.access(p, os.X_OK):
                    return p
        return ""

    search_roots = [
        os.path.join(home, "Library", "Caches", "pebble", "chrome-headless-shell"),
        os.path.join(home, ".cache", "pebble", "chrome-headless-shell"),
    ]
    pw_env = os.environ.get("PLAYWRIGHT_BROWSERS_PATH", "").strip()
    if pw_env and pw_env != "0":
        search_roots.append(pw_env)
    search_roots.extend([
        os.path.join(home, "Library", "Caches", "ms-playwright"),
        os.path.join(home, ".cache", "ms-playwright"),
        os.path.join(home, ".cache", "puppeteer", "chrome-headless-shell"),
        os.path.join(home, "Library", "Caches", "puppeteer", "chrome-headless-shell"),
        *(os.path.join(home, ".t3", "tools", "chrome-headless-shell", a) for a in t3_arches),
        os.path.join(home, ".agent-browser", "browsers"),
    ])
    for root in search_roots:
        found = scan_dir(root)
        if found:
            return found
    return ""


def find_browser_binary() -> str:
    if sys.platform == "darwin":
        shell = _find_darwin_headless_shell()
        if shell:
            return shell
    for cand in (
        "/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing",
        "/Applications/Chromium.app/Contents/MacOS/Chromium",
        "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
        "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
    ):
        if os.path.isfile(cand) and os.access(cand, os.X_OK):
            return cand
    for name in ("chrome-headless-shell", "google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"):
        resolved = shutil.which(name)
        if resolved and os.path.isfile(resolved) and os.access(resolved, os.X_OK):
            return resolved
    raise RuntimeError("neither chrome-headless-shell, Google Chrome, Chromium, nor Microsoft Edge found")


def build_headless_browser_args(browser: str, width: int, height: int, profile_dir: str, cdp_port: int) -> list[str]:
    mode_args = ["--disable-gpu"] if is_headless_shell_binary(browser) else ["--headless=new", "--disable-gpu"]
    return [
        browser,
        *mode_args,
        "--disable-gpu-sandbox",
        "--no-first-run",
        "--no-default-browser-check",
        f"--window-size={width},{height}",
        f"--user-data-dir={profile_dir}",
        f"--remote-debugging-port={cdp_port}",
        "about:blank",
    ]


class WebCDPClient:
    """Headless Chromium CDP client with tab-kill cold start & draft/scroll/FPS inspection."""

    def __init__(self, proxy_url: str, token: str, bot_id: str, width: int = 1280, height: int = 860):
        self.proxy_url = proxy_url.rstrip("/")
        self.token = token
        self.bot_id = bot_id
        self.width = width
        self.height = height
        self.cdp_port = pick_free_port("127.0.0.1")
        self.profile_dir = tempfile.mkdtemp(prefix="pebble-cdp-profile-")
        self.proc: subprocess.Popen | None = None
        self.ws: SimpleWSClient | None = None
        self.target_id: str = ""

    def start(self) -> None:
        browser = find_browser_binary()
        args = build_headless_browser_args(browser, self.width, self.height, self.profile_dir, self.cdp_port)
        self.proc = subprocess.Popen(args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        deadline = time.monotonic() + 12.0
        while time.monotonic() < deadline:
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{self.cdp_port}/json/version", timeout=1.0) as resp:
                    if resp.status == 200:
                        break
            except Exception:
                time.sleep(0.15)
        else:
            raise RuntimeError("headless browser CDP did not start")
        self.open_tab(login=True)

    def _cdp_http(self, path: str, method: str = "GET") -> Any:
        req = urllib.request.Request(f"http://127.0.0.1:{self.cdp_port}{path}", method=method)
        with urllib.request.urlopen(req, timeout=8.0) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            try:
                return json.loads(raw)
            except json.JSONDecodeError:
                return raw

    def open_tab(self, login: bool = False) -> None:
        target_url = f"{self.proxy_url}/#/bot/{self.bot_id}"
        info = self._cdp_http(f"/json/new?{urllib.parse.quote('about:blank', safe='')}", method="PUT")
        self.target_id = info["id"]
        self.ws = SimpleWSClient(info["webSocketDebuggerUrl"], timeout=15.0)
        self.ws.call("Page.enable")
        self.ws.call("Runtime.enable")
        self.ws.call("Emulation.setDeviceMetricsOverride", {
            "width": self.width,
            "height": self.height,
            "deviceScaleFactor": 1,
            "mobile": False,
        })
        if login:
            self.ws.call("Page.navigate", {"url": f"{self.proxy_url}/healthz"})
            self._wait_ready()
            self.eval_js(
                f"""(async () => {{
                    await fetch('/api/login', {{
                        method: 'POST',
                        headers: {{'Content-Type': 'application/json'}},
                        body: JSON.stringify({{token: {json.dumps(self.token)}}})
                    }});
                    return true;
                }})()""",
                await_promise=True,
            )
        self.ws.call("Page.navigate", {"url": target_url})
        self._wait_ready()

    def close_tab(self) -> None:
        if self.ws:
            self.ws.close()
            self.ws = None
        if self.target_id:
            try:
                self._cdp_http(f"/json/close/{self.target_id}", method="GET")
            except Exception:
                pass
            self.target_id = ""

    def cold_evict_and_reopen(self) -> None:
        """Simulates OS background tab eviction while keeping localStorage/IndexedDB profile."""
        self.close_tab()
        time.sleep(0.2)
        self.open_tab(login=False)

    def _wait_ready(self, timeout: float = 10.0) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                state = self.eval_js("document.readyState")
                if state in ("interactive", "complete"):
                    return
            except Exception:
                pass
            time.sleep(0.1)

    def eval_js(self, expression: str, await_promise: bool = False) -> Any:
        assert self.ws is not None
        res = self.ws.call("Runtime.evaluate", {
            "expression": expression,
            "returnByValue": True,
            "awaitPromise": await_promise,
        })
        if "exceptionDetails" in res:
            raise RuntimeError(f"JS error: {res['exceptionDetails']}")
        return (res.get("result") or {}).get("value")

    def wait_for_text(self, substring: str, timeout: float = 15.0) -> bool:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                txt = self.eval_js("document.body ? document.body.innerText : ''") or ""
                if substring in txt:
                    return True
            except Exception:
                pass
            time.sleep(0.2)
        return False

    def send_via_ui(self, text: str) -> bool:
        focused = self.eval_js("""(() => {
            const ta = document.querySelector('textarea');
            if (!ta) return false;
            ta.focus();
            ta.value = '';
            ta.dispatchEvent(new Event('input', {bubbles: true}));
            return true;
        })()""")
        if not focused:
            return False
        assert self.ws is not None
        self.ws.call("Input.insertText", {"text": text})
        time.sleep(0.1)
        self.ws.call("Input.dispatchKeyEvent", {"type": "keyDown", "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13})
        self.ws.call("Input.dispatchKeyEvent", {"type": "keyUp", "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13})
        return True

    def set_draft(self, text: str) -> bool:
        focused = self.eval_js("""(() => {
            const ta = document.querySelector('textarea');
            if (!ta) return false;
            ta.focus();
            return true;
        })()""")
        if not focused:
            return False
        assert self.ws is not None
        self.eval_js("""(() => {
            const ta = document.querySelector('textarea');
            const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value').set;
            setter.call(ta, '');
            ta.dispatchEvent(new Event('input', {bubbles: true}));
        })()""")
        self.ws.call("Input.insertText", {"text": text})
        return True

    def get_draft(self) -> str:
        return str(self.eval_js("(() => { const ta = document.querySelector('textarea'); return ta ? ta.value : ''; })()") or "")

    def get_scroll_state(self) -> dict[str, Any]:
        return self.eval_js("""(() => {
            const scrollers = Array.from(document.querySelectorAll('div, main, section')).filter(el => {
                const st = getComputedStyle(el);
                return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 20;
            });
            scrollers.sort((a, b) => b.clientHeight - a.clientHeight);
            const el = scrollers[0];
            if (!el) return {found: false, scrollTop: 0, scrollHeight: 0, clientHeight: 0};
            return {found: true, scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, clientHeight: el.clientHeight};
        })()""") or {"found": False}

    def scroll_up_by(self, px: int = 240) -> dict[str, Any]:
        return self.eval_js(f"""(() => {{
            const scrollers = Array.from(document.querySelectorAll('div, main, section')).filter(el => {{
                const st = getComputedStyle(el);
                return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 20;
            }});
            scrollers.sort((a, b) => b.clientHeight - a.clientHeight);
            const el = scrollers[0];
            if (!el) return {{found: false}};
            el.scrollTop = Math.max(0, el.scrollTop - {px});
            el.dispatchEvent(new Event('scroll', {{bubbles: true}}));
            return {{found: true, scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, clientHeight: el.clientHeight}};
        }})()""") or {"found": False}

    def audit_geometry(self) -> dict[str, Any]:
        return self.eval_js("""(() => {
            const vw = window.innerWidth;
            const vh = window.innerHeight;
            const horizOverflow = document.documentElement.scrollWidth > vw + 1;
            const ta = document.querySelector('textarea');
            const taRect = ta ? ta.getBoundingClientRect() : null;
            const composerVisible = taRect ? (taRect.bottom <= vh + 2 && taRect.top >= 0) : false;
            return {
                vw, vh,
                scrollWidth: document.documentElement.scrollWidth,
                horizOverflow,
                composerVisible,
                hasText: (document.body ? document.body.innerText.length : 0) > 20,
            };
        })()""") or {}

    def start_raf_monitor(self) -> None:
        self.eval_js("""(() => {
            window.__xceRaf = {frames: 0, start: performance.now(), running: true};
            function tick() {
                if (!window.__xceRaf || !window.__xceRaf.running) return;
                window.__xceRaf.frames += 1;
                requestAnimationFrame(tick);
            }
            requestAnimationFrame(tick);
        })()""")

    def stop_raf_monitor(self) -> dict[str, Any]:
        return self.eval_js("""(() => {
            const m = window.__xceRaf || {frames: 0, start: performance.now()};
            m.running = false;
            const elapsedSec = Math.max(0.001, (performance.now() - m.start) / 1000);
            return {frames: m.frames, elapsedSec: Number(elapsedSec.toFixed(2)), fps: Number((m.frames / elapsedSec).toFixed(1))};
        })()""") or {"frames": 0, "fps": 0}

    def screenshot(self, path: Path) -> bool:
        if not self.ws:
            return False
        if sys.platform == "darwin":
            tmp_dir = tempfile.mkdtemp(prefix="pebble-cdp-shot-")
            tmp_pdf = Path(tmp_dir) / "page.pdf"
            try:
                self.ws.call("Emulation.setEmulatedMedia", {"media": "screen"})
                res = self.ws.call("Page.printToPDF", {
                    "printBackground": True,
                    "preferCSSPageSize": False,
                    "paperWidth": self.width / 96.0,
                    "paperHeight": self.height / 96.0,
                    "marginTop": 0,
                    "marginBottom": 0,
                    "marginLeft": 0,
                    "marginRight": 0,
                    "pageRanges": "1",
                })
                data = res.get("data")
                if not data:
                    return False
                tmp_pdf.write_bytes(base64.b64decode(data))
                path.parent.mkdir(parents=True, exist_ok=True)
                subprocess.run(
                    ["/usr/bin/sips", "-s", "format", "png", "-z", str(self.height), str(self.width), str(tmp_pdf), "--out", str(path)],
                    check=True,
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                )
                return path.is_file()
            finally:
                try:
                    self.ws.call("Emulation.setEmulatedMedia", {"media": ""})
                except Exception:
                    pass
                shutil.rmtree(tmp_dir, ignore_errors=True)
        res = self.ws.call("Page.captureScreenshot", {"format": "png"})
        data = res.get("data")
        if not data:
            return False
        path.write_bytes(base64.b64decode(data))
        return True

    def stop(self) -> None:
        self.close_tab()
        if self.proc and self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(timeout=4.0)
            except subprocess.TimeoutExpired:
                self.proc.kill()
        shutil.rmtree(self.profile_dir, ignore_errors=True)


class IOSSimulatorDriver:
    """Controls a pre-booted iOS/iPadOS simulator without shutting it down or touching user defaults."""

    def __init__(self, udid: str, proxy_url: str, token: str, bot_id: str, bundle_id: str = DEFAULT_IOS_BUNDLE_ID):
        self.udid = udid
        self.proxy_url = proxy_url
        self.token = token
        self.bot_id = bot_id
        self.bundle_id = bundle_id

    def launch(self, terminate_existing: bool = True) -> None:
        if terminate_existing:
            self.terminate()
            time.sleep(0.3)
        env = dict(os.environ)
        env["SIMCTL_CHILD_PEBBLE_REGRESSION_URL"] = self.proxy_url
        env["SIMCTL_CHILD_PEBBLE_REGRESSION_TOKEN"] = self.token
        env["SIMCTL_CHILD_PEBBLE_REGRESSION_ROUTE"] = f"pebble://bot/{self.bot_id}"
        subprocess.run(
            ["xcrun", "simctl", "launch", self.udid, self.bundle_id],
            env=env,
            check=True,
            capture_output=True,
            text=True,
        )

    def terminate(self) -> None:
        subprocess.run(
            ["xcrun", "simctl", "terminate", self.udid, self.bundle_id],
            check=False,
            capture_output=True,
            text=True,
        )

    def screenshot(self, path: Path) -> bool:
        res = subprocess.run(
            ["xcrun", "simctl", "io", self.udid, "screenshot", str(path)],
            check=False,
            capture_output=True,
            text=True,
        )
        return res.returncode == 0 and path.exists() and path.stat().st_size > 4096


def probe_physical_ios(selector: str, hub_host: str, hub_port: int, token: str, bot_id: str) -> dict[str, Any]:
    if not selector:
        return {"status": "DISABLED"}
    res = subprocess.run(["xcrun", "devicectl", "list", "devices", "--json-output", "-"], capture_output=True, text=True, check=False)
    if res.returncode != 0:
        return {"status": "SKIPPED_UNAVAILABLE", "reason": res.stderr.strip()[:200]}
    try:
        data = json.loads(res.stdout)
        devices = (data.get("result") or {}).get("devices") or []
    except Exception as exc:
        return {"status": "SKIPPED_UNAVAILABLE", "reason": str(exc)}
    target = None
    for d in devices:
        udid = str(d.get("hardwareProperties", {}).get("udid") or d.get("identifier") or "")
        if udid in BROKEN_LEGACY_UDIDS:
            continue
        if selector == "auto" or udid == selector:
            conn_state = str(d.get("connectionProperties", {}).get("tunnelState") or "")
            if conn_state in ("connected", "available"):
                target = (udid, d.get("deviceProperties", {}).get("name") or udid)
                break
    if not target:
        return {"status": "SKIPPED_UNAVAILABLE", "reason": f"no matching physical iOS device for {selector}"}
    udid, name = target
    link = urllib.parse.quote(f"http://{hub_host}:{hub_port}#token={token}", safe="")
    url = f"pebble://connect?link={link}&bot={bot_id}&ephemeral=1"
    launch = subprocess.run(
        ["xcrun", "devicectl", "device", "process", "launch", "--device", udid, "--terminate-existing", DEFAULT_IOS_BUNDLE_ID, "--payload-url", url],
        capture_output=True,
        text=True,
        check=False,
    )
    if launch.returncode != 0:
        err = (launch.stderr + "\n" + launch.stdout).lower()
        if "locked" in err or "passcode" in err:
            return {"status": "SKIPPED_DEVICE_LOCKED", "device": name, "udid": udid}
        if "not installed" in err or "could not find" in err:
            return {"status": "SKIPPED_APP_NOT_INSTALLED", "device": name, "udid": udid}
        return {"status": "SKIPPED_UNAVAILABLE", "device": name, "udid": udid, "reason": err[:240]}
    return {"status": "LAUNCHED_EPHEMERAL", "device": name, "udid": udid}


def wait_bot_idle(api: HubAPIClient, bot_id: str, timeout: float = 15.0) -> dict[str, Any] | None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        b = api.get_bot(bot_id)
        if b and not b.get("busy"):
            return b
        time.sleep(0.2)
    return api.get_bot(bot_id)


def wait_bot_busy(api: HubAPIClient, bot_id: str, timeout: float = 8.0) -> dict[str, Any] | None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        b = api.get_bot(bot_id)
        if b and b.get("busy"):
            return b
        time.sleep(0.1)
    return None


def wait_message_contains(api: HubAPIClient, bot_id: str, needle: str, timeout: float = 18.0) -> list[dict[str, Any]]:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        msgs = api.get_messages(bot_id)
        if any(needle in (m.get("text") or "") for m in msgs):
            return msgs
        time.sleep(0.2)
    return api.get_messages(bot_id)


@dataclass
class CaseResult:
    case_id: str
    title: str
    passed: bool
    duration_sec: float
    details: str
    metrics: dict[str, Any] = field(default_factory=dict)
    screenshots: list[str] = field(default_factory=list)


def detect_booted_sim(preferred_udid: str | None = None) -> str | None:
    res = subprocess.run(["xcrun", "simctl", "list", "devices", "booted", "-j"], capture_output=True, text=True, check=False)
    if res.returncode != 0:
        return None
    try:
        data = json.loads(res.stdout)
    except Exception:
        return None
    booted: list[str] = []
    for devs in (data.get("devices") or {}).values():
        for d in devs:
            if d.get("state") == "Booted":
                booted.append(str(d.get("udid") or ""))
    if preferred_udid and preferred_udid in booted:
        return preferred_udid
    for cand in (DEFAULT_IPAD_UDID, DEFAULT_IPHONE_UDID):
        if cand in booted:
            return cand
    return booted[0] if booted else None


def run_suite(args: argparse.Namespace) -> int:
    out_dir = Path(args.out_dir).resolve()
    out_dir.mkdir(parents=True, exist_ok=True)
    run_id = secrets.token_hex(4)
    token = f"cross_e2e_{secrets.token_hex(12)}"
    bot_id = "cross-bot"

    remote_ssh = None if args.local_hub else args.remote_ssh
    hub = HubProvisioner(remote_ssh=remote_ssh, run_id=run_id, token=token, bot_id=bot_id)
    web_proxy: FaultProxy | None = None
    ios_proxy: FaultProxy | None = None
    web_client: WebCDPClient | None = None
    ios_driver: IOSSimulatorDriver | None = None
    results: list[CaseResult] = []
    physical_result: dict[str, Any] = {"status": "DISABLED"}

    try:
        hub_host, hub_port = hub.start()
        print(f"[setup] Hub ready at {hub_host}:{hub_port} (remote_ssh={remote_ssh or 'local'})")

        web_proxy = FaultProxy("web", hub_host, hub_port)
        ios_proxy = FaultProxy("ios", hub_host, hub_port)
        web_proxy.start()
        ios_proxy.start()
        print(f"[setup] FaultProxy web={web_proxy.url} ios={ios_proxy.url} -> {hub_host}:{hub_port}")

        web_api = HubAPIClient(web_proxy.url, token)
        ios_api = HubAPIClient(ios_proxy.url, token)

        sim_udid = None if args.no_sim else detect_booted_sim(args.sim_udid)
        if sim_udid:
            ios_driver = IOSSimulatorDriver(sim_udid, ios_proxy.url, token, bot_id)
            ios_driver.launch(terminate_existing=True)
            print(f"[setup] Launched native iOS/iPadOS sim {sim_udid} via {ios_proxy.url}")
        else:
            print("[setup] No booted simulator selected; running Web+API dual-proxy cross-client mode")

        if args.physical_ios:
            physical_result = probe_physical_ios(args.physical_ios, hub_host, hub_port, token, bot_id)
            print(f"[setup] Physical iOS probe: {physical_result}")

        web_client = WebCDPClient(web_proxy.url, token, bot_id)
        web_client.start()
        web_client.wait_for_text("Cross E2E Bot", timeout=10.0)
        time.sleep(0.6)

        def record(cid: str, title: str, fn: Callable[[], tuple[bool, str, dict[str, Any], list[str]]]) -> None:
            t0 = time.monotonic()
            try:
                ok, details, metrics, shots = fn()
            except Exception as exc:
                ok, details, metrics, shots = False, f"exception: {exc}", {}, []
            dt = round(time.monotonic() - t0, 2)
            r = CaseResult(cid, title, ok, dt, details, metrics, shots)
            results.append(r)
            status = "PASS" if ok else "FAIL"
            print(f"[{status}] {cid} ({dt}s): {details}")

        # XTC-01: Cross-host dual-client relay
        def xtc_01():
            shots = []
            m1 = "[XTC01-T1]"
            m2 = "[XTC01-T2]"
            web_sent = web_client.send_via_ui(f"{m1} hello from web")
            if not web_sent:
                web_api.send_chat(bot_id, f"{m1} hello from web")
            # Wait briefly to verify UI Enter actually dispatched Turn 1
            msgs_t1 = wait_message_contains(ios_api, bot_id, f"{m1} ack-from-mac-mini", timeout=8.0)
            if not any(f"{m1} ack-from-mac-mini" in (m.get("text") or "") for m in msgs_t1):
                web_api.send_chat(bot_id, f"{m1} hello from web")
                wait_message_contains(ios_api, bot_id, f"{m1} ack-from-mac-mini", timeout=15.0)
            wait_bot_idle(ios_api, bot_id, timeout=10.0)
            ios_api.send_chat(bot_id, f"{m2} relay from client-b")
            msgs_web = wait_message_contains(web_api, bot_id, f"{m2} ack-from-mac-mini", timeout=15.0)
            wait_bot_idle(web_api, bot_id, timeout=10.0)
            msgs_ios = ios_api.get_messages(bot_id)
            ok_sync, msg_sync = assert_timeline_consistent(msgs_web, msgs_ios)
            web_has = web_client.wait_for_text(m2, timeout=12.0)
            geom = web_client.audit_geometry()
            p_web = out_dir / "xtc01_web.png"
            if web_client.screenshot(p_web):
                shots.append(str(p_web))
            if ios_driver:
                p_ios = out_dir / "xtc01_ios.png"
                if ios_driver.screenshot(p_ios):
                    shots.append(str(p_ios))
            ok = ok_sync and web_has and not geom.get("horizOverflow", False)
            return ok, f"{msg_sync}; web_has_t2={web_has}; geom={geom}", {"webSentUi": web_sent, "geometry": geom}, shots

        # XTC-02: Mid-stream background kill -> cold start re-attach live stream
        def xtc_02():
            shots = []
            marker = "[XTC02-COLD-LIVE]"
            web_api.send_chat(bot_id, f"{marker} SLOW_STREAM")
            busy = wait_bot_busy(web_api, bot_id, timeout=8.0)
            time.sleep(0.9)
            web_client.cold_evict_and_reopen()
            if ios_driver:
                ios_driver.terminate()
                time.sleep(0.3)
                ios_driver.launch(terminate_existing=False)
            msgs = wait_message_contains(web_api, bot_id, f"{marker} slow-done.", timeout=20.0)
            wait_bot_idle(web_api, bot_id, timeout=10.0)
            web_seen = web_client.wait_for_text("slow-done.", timeout=10.0)
            ok_sync, sync_msg = assert_timeline_consistent(msgs, ios_api.get_messages(bot_id))
            p_web = out_dir / "xtc02_web_after_cold.png"
            if web_client.screenshot(p_web):
                shots.append(str(p_web))
            if ios_driver:
                p_ios = out_dir / "xtc02_ios_after_cold.png"
                if ios_driver.screenshot(p_ios):
                    shots.append(str(p_ios))
            ok = bool(busy) and web_seen and ok_sync
            return ok, f"busy_observed={bool(busy)}; web_seen_done={web_seen}; {sync_msg}", {}, shots

        # XTC-03: Killed mid-stream -> stream finishes & peer adds turn offline -> cold-start reconciliation
        def xtc_03():
            shots = []
            m1 = "[XTC03-OFFLINE-1]"
            m2 = "[XTC03-OFFLINE-2]"
            web_api.send_chat(bot_id, f"{m1} SLOW_STREAM")
            wait_bot_busy(web_api, bot_id, timeout=8.0)
            web_client.close_tab()
            if ios_driver:
                ios_driver.terminate()
            wait_message_contains(ios_api, bot_id, f"{m1} slow-done.", timeout=20.0)
            wait_bot_idle(ios_api, bot_id, timeout=10.0)
            ios_api.send_chat(bot_id, f"{m2} added while clients dead")
            wait_message_contains(ios_api, bot_id, f"{m2} ack-from-mac-mini", timeout=15.0)
            wait_bot_idle(ios_api, bot_id, timeout=10.0)
            web_client.open_tab(login=False)
            if ios_driver:
                ios_driver.launch(terminate_existing=False)
            time.sleep(0.8)
            web_seen = web_client.wait_for_text(m2, timeout=10.0)
            ok_sync, sync_msg = assert_timeline_consistent(web_api.get_messages(bot_id), ios_api.get_messages(bot_id))
            p_web = out_dir / "xtc03_web_reconciled.png"
            if web_client.screenshot(p_web):
                shots.append(str(p_web))
            ok = web_seen and ok_sync
            return ok, f"web_reconciled_t2={web_seen}; {sync_msg}", {}, shots

        # XTC-04: Warm socket freeze + abrupt sever while draft typed & scrolled up
        def xtc_04():
            shots = []
            draft = "DRAFT-KEEP-XTC04-半截草稿"
            web_client.set_draft(draft)
            scroll_before = web_client.scroll_up_by(220)
            conns_before = web_proxy.connections
            web_proxy.freeze(1.0)
            ios_proxy.freeze(1.0)
            m = "[XTC04-WARM-SEVER]"
            ios_api.send_chat(bot_id, f"{m} during warm freeze")
            time.sleep(1.1)
            web_proxy.sever()
            ios_proxy.sever()
            time.sleep(0.6)
            web_proxy.unfreeze()
            ios_proxy.unfreeze()
            wait_message_contains(web_api, bot_id, f"{m} ack-from-mac-mini", timeout=18.0)
            draft_after = web_client.get_draft()
            scroll_after = web_client.get_scroll_state()
            conns_after = web_proxy.connections
            web_client.wait_for_text(m, timeout=12.0)
            p_web = out_dir / "xtc04_web_warm_recover.png"
            if web_client.screenshot(p_web):
                shots.append(str(p_web))
            sb_top = float(scroll_before.get("scrollTop") or 0)
            sa_top = float(scroll_after.get("scrollTop") or 0)
            scroll_locked = (not scroll_before.get("found")) or (abs(sa_top - sb_top) <= 24.0)
            ok = (draft_after == draft) and (conns_after >= conns_before) and scroll_locked
            return ok, f"draft_preserved={draft_after == draft}; scroll_locked={scroll_locked}; conns={conns_before}->{conns_after}; scroll={scroll_before.get('scrollTop')}->{scroll_after.get('scrollTop')}", {"proxyWeb": web_proxy.stats()}, shots

        # XTC-05: Concurrent busy follow-up / queue broadcast ordering
        def xtc_05():
            m1 = "[XTC05-A-SLOW]"
            m2 = "[XTC05-B-QUEUED]"
            web_api.send_chat(bot_id, f"{m1} SLOW_STREAM")
            wait_bot_busy(web_api, bot_id, timeout=8.0)
            time.sleep(0.3)
            ios_api.send_chat(bot_id, f"{m2} queued follow-up")
            msgs_a = wait_message_contains(web_api, bot_id, f"{m2} ack-from-mac-mini", timeout=25.0)
            wait_bot_idle(web_api, bot_id, timeout=12.0)
            msgs_b = ios_api.get_messages(bot_id)
            ok_sync, sync_msg = assert_timeline_consistent(msgs_a, msgs_b)
            idx1 = next((i for i, x in enumerate(msgs_a) if m1 in (x.get("text") or "")), -1)
            idx2 = next((i for i, x in enumerate(msgs_a) if m2 in (x.get("text") or "")), -1)
            ordered = 0 <= idx1 < idx2
            return ok_sync and ordered, f"ordered={ordered} (idx1={idx1}, idx2={idx2}); {sync_msg}", {}, []

        # XTC-06: Cross-client interrupt mid-stream + clean next turn
        def xtc_06():
            m1 = "[XTC06-INT]"
            m2 = "[XTC06-AFTER-INT]"
            web_api.send_chat(bot_id, f"{m1} SLOW_STREAM")
            wait_bot_busy(web_api, bot_id, timeout=8.0)
            time.sleep(0.6)
            ios_api.interrupt(bot_id)
            bot_after = wait_bot_idle(web_api, bot_id, timeout=10.0)
            not_busy = bool(bot_after and not bot_after.get("busy"))
            web_api.send_chat(bot_id, f"{m2} post interrupt")
            msgs = wait_message_contains(ios_api, bot_id, f"{m2} ack-from-mac-mini", timeout=15.0)
            wait_bot_idle(web_api, bot_id, timeout=10.0)
            ok_sync, sync_msg = assert_timeline_consistent(web_api.get_messages(bot_id), msgs)
            return not_busy and ok_sync, f"idle_after_interrupt={not_busy}; {sync_msg}", {}, []

        # XTC-07: Remote Mac Mini Hub restart while clients stay warm
        def xtc_07():
            shots = []
            hub.restart()
            time.sleep(1.0)
            m = "[XTC07-AFTER-RESTART]"
            web_api.send_chat(bot_id, f"{m} post hub restart")
            msgs = wait_message_contains(ios_api, bot_id, f"{m} ack-from-mac-mini", timeout=18.0)
            wait_bot_idle(ios_api, bot_id, timeout=10.0)
            web_seen = web_client.wait_for_text(m, timeout=12.0)
            ok_sync, sync_msg = assert_timeline_consistent(web_api.get_messages(bot_id), msgs)
            p_web = out_dir / "xtc07_web_post_restart.png"
            if web_client.screenshot(p_web):
                shots.append(str(p_web))
            return web_seen and ok_sync, f"web_seen={web_seen}; {sync_msg}", {"proxyWeb": web_proxy.stats()}, shots

        # XTC-08: 4-way stress (MULTI_SEGMENT + warm TCP blackhole + peer cold kill + rapid follow-up)
        def xtc_08():
            shots = []
            m1 = "[XTC08-MULTI]"
            m2 = "[XTC08-BURST]"
            web_client.start_raf_monitor()
            web_api.send_chat(bot_id, f"{m1} MULTI_SEGMENT")
            time.sleep(0.3)
            web_proxy.freeze(0.6)
            if ios_driver:
                ios_driver.terminate()
            time.sleep(0.65)
            web_proxy.unfreeze()
            web_proxy.sever()
            if ios_driver:
                ios_driver.launch(terminate_existing=False)
            wait_message_contains(web_api, bot_id, f"{m1} multi-segment-complete.", timeout=20.0)
            wait_bot_idle(web_api, bot_id, timeout=10.0)
            web_api.send_chat(bot_id, f"{m2} BURST_STALL")
            wait_message_contains(ios_api, bot_id, f"{m2} burst-complete.", timeout=20.0)
            wait_bot_idle(ios_api, bot_id, timeout=10.0)
            raf = web_client.stop_raf_monitor()
            geom = web_client.audit_geometry()
            ok_sync, sync_msg = assert_timeline_consistent(web_api.get_messages(bot_id), ios_api.get_messages(bot_id))
            p_web = out_dir / "xtc08_web_stress.png"
            if web_client.screenshot(p_web):
                shots.append(str(p_web))
            if ios_driver:
                p_ios = out_dir / "xtc08_ios_stress.png"
                if ios_driver.screenshot(p_ios):
                    shots.append(str(p_ios))
            ok = ok_sync and not geom.get("horizOverflow", False) and geom.get("composerVisible", True)
            return ok, f"{sync_msg}; fps={raf.get('fps')}; geom={geom}", {"raf": raf, "geometry": geom}, shots

        # XTC-09: Cross-Host 10-Turn Rapid Relay + 6 Concurrent Multi-Device SSE Subscribers
        def xtc_09():
            listeners = [
                SSEListener(web_proxy.url if i < 3 else ios_proxy.url, token, name=f"xtc09-{i+1}")
                for i in range(6)
            ]
            for ln in listeners:
                ln.start(auto_reconnect=True)
            try:
                all_ready = all(ln.ready.wait(timeout=8.0) for ln in listeners)
                if not all_ready:
                    return False, "not all 6 SSE listeners became ready", {"listeners": [l.stats() for l in listeners]}, []
                rtt_samples_ms: list[float] = []
                t_start = time.monotonic()
                for turn in range(1, 11):
                    marker = f"[XTC09-T{turn:02d}]"
                    sender = web_api if turn % 2 == 1 else ios_api
                    observer = ios_api if turn % 2 == 1 else web_api
                    t0 = time.monotonic()
                    sender.send_chat(bot_id, f"{marker} rapid relay turn {turn}")
                    wait_message_contains(observer, bot_id, f"{marker} ack-from-mac-mini", timeout=18.0)
                    rtt_samples_ms.append((time.monotonic() - t0) * 1000.0)
                wait_bot_idle(web_api, bot_id, timeout=10.0)
                total_sec = max(0.001, time.monotonic() - t_start)
                lstats = [ln.stats() for ln in listeners]
                total_frames = sum(s["frames"] for s in lstats)
                total_chunks = sum(s["chunkEvents"] for s in lstats)
                seq_violations = sum(s["seqViolations"] for s in lstats)
                p50 = percentile_ms(rtt_samples_ms, 50)
                p95 = percentile_ms(rtt_samples_ms, 95)
                mx = percentile_ms(rtt_samples_ms, 100)
                chunk_tput = round(total_chunks / total_sec, 2)
                frame_tput = round(total_frames / total_sec, 2)
                web_msgs = web_api.get_messages(bot_id, limit=400)
                ios_msgs = ios_api.get_messages(bot_id, limit=400)
                ok_sync, sync_msg = assert_timeline_consistent(web_msgs, ios_msgs)
                all_got_chunks = all(s["frames"] > 0 for s in lstats)
                ok = ok_sync and seq_violations == 0 and all_got_chunks
                metrics = {
                    "turns": 10,
                    "subscribers": 6,
                    "p50Ms": p50,
                    "p95Ms": p95,
                    "maxMs": mx,
                    "totalFrames": total_frames,
                    "totalChunkEvents": total_chunks,
                    "chunkThroughputPerSec": chunk_tput,
                    "frameThroughputPerSec": frame_tput,
                    "seqViolations": seq_violations,
                    "listeners": lstats,
                }
                details = f"p50={p50}ms p95={p95}ms max={mx}ms chunks={total_chunks} ({chunk_tput}/s) seqViol={seq_violations}; {sync_msg}"
                return ok, details, metrics, []
            finally:
                for ln in listeners:
                    ln.request_stop()
                for ln in listeners:
                    ln.join(timeout=2.0)

        # XTC-10: Multi-Wave TCP Blackhole/Sever Chaos Storm + Interleaved Cold & Warm Reconnect
        def xtc_10():
            shots = []
            draft = "DRAFT-KEEP-XTC10-storm"
            web_client.set_draft(draft)
            scroll_before = web_client.scroll_up_by(180)
            storm_sse = SSEListener(web_proxy.url, token, name="xtc10-storm")
            storm_sse.start(auto_reconnect=True)
            wave_recover_ms: list[float] = []
            markers = ["[XTC10-W1]", "[XTC10-W2]", "[XTC10-W3]"]
            try:
                storm_sse.ready.wait(timeout=8.0)

                # Wave 1: Web freeze + iOS cold kill mid MULTI_SEGMENT
                web_api.send_chat(bot_id, f"{markers[0]} MULTI_SEGMENT")
                time.sleep(0.25)
                t_w1 = time.monotonic()
                web_proxy.freeze(0.45)
                if ios_driver:
                    ios_driver.terminate()
                time.sleep(0.5)
                web_proxy.unfreeze()
                web_proxy.sever()
                if ios_driver:
                    ios_driver.launch(terminate_existing=False)
                wait_message_contains(web_api, bot_id, f"{markers[0]} multi-segment-complete.", timeout=22.0)
                wave_recover_ms.append((time.monotonic() - t_w1) * 1000.0)
                wait_bot_idle(web_api, bot_id, timeout=10.0)

                # Wave 2: iOS freeze + Web sever mid MULTI_SEGMENT
                ios_api.send_chat(bot_id, f"{markers[1]} MULTI_SEGMENT")
                time.sleep(0.25)
                t_w2 = time.monotonic()
                ios_proxy.freeze(0.4)
                web_proxy.sever()
                time.sleep(0.45)
                ios_proxy.unfreeze()
                ios_proxy.sever()
                wait_message_contains(ios_api, bot_id, f"{markers[1]} multi-segment-complete.", timeout=22.0)
                wave_recover_ms.append((time.monotonic() - t_w2) * 1000.0)
                wait_bot_idle(ios_api, bot_id, timeout=10.0)

                # Wave 3: Simultaneous dual-proxy freeze + sever mid BURST_STALL
                web_api.send_chat(bot_id, f"{markers[2]} BURST_STALL")
                time.sleep(0.25)
                t_w3 = time.monotonic()
                web_proxy.freeze(0.35)
                ios_proxy.freeze(0.35)
                time.sleep(0.4)
                web_proxy.unfreeze()
                ios_proxy.unfreeze()
                web_proxy.sever()
                ios_proxy.sever()
                wait_message_contains(web_api, bot_id, f"{markers[2]} burst-complete.", timeout=22.0)
                wave_recover_ms.append((time.monotonic() - t_w3) * 1000.0)
                wait_bot_idle(web_api, bot_id, timeout=10.0)

                web_msgs = web_api.get_messages(bot_id, limit=400)
                ios_msgs = ios_api.get_messages(bot_id, limit=400)
                ok_sync, sync_msg = assert_timeline_consistent(web_msgs, ios_msgs)
                dups = find_duplicate_ids(extract_durable_messages(web_msgs))
                missing = [m for m in markers if not any(m in (x.get("text") or "") for x in web_msgs)]
                draft_after = web_client.get_draft()
                scroll_after = web_client.get_scroll_state()
                sb_top = float(scroll_before.get("scrollTop") or 0)
                sa_top = float(scroll_after.get("scrollTop") or 0)
                scroll_locked = (not scroll_before.get("found")) or (abs(sa_top - sb_top) <= 32.0)
                sse_stats = storm_sse.stats()
                p_web = out_dir / "xtc10_web_chaos_storm.png"
                if web_client.screenshot(p_web):
                    shots.append(str(p_web))
                ok = ok_sync and not dups and not missing and (draft_after == draft) and scroll_locked
                metrics = {
                    "waves": 3,
                    "waveRecoverMs": [round(x, 1) for x in wave_recover_ms],
                    "p95RecoverMs": percentile_ms(wave_recover_ms, 95),
                    "duplicates": len(dups),
                    "missingMarkers": missing,
                    "draftPreserved": draft_after == draft,
                    "scrollLocked": scroll_locked,
                    "sse": sse_stats,
                }
                details = f"waves=3 recoverMs={metrics['waveRecoverMs']} dups={len(dups)} missing={len(missing)} draft={draft_after == draft} scroll={scroll_locked}; {sync_msg}"
                return ok, details, metrics, shots
            finally:
                storm_sse.stop()

        record("XTC-01", "跨机跨端双端实时接力", xtc_01)
        record("XTC-02", "流式回吐中途杀进程+冷启动重连追流", xtc_02)
        record("XTC-03", "离线结束且他端追发+冷启动缓存对账", xtc_03)
        record("XTC-04", "热启动冻结断流+草稿与上滑锚点保护", xtc_04)
        record("XTC-05", "跨端忙碌期并发追发与排队顺序对齐", xtc_05)
        record("XTC-06", "跨端中途紧急停止与下一轮恢复", xtc_06)
        record("XTC-07", "远端Hub重启后的长连接自愈", xtc_07)
        record("XTC-08", "四元高危组合压测(MULTI_SEGMENT+黑洞+冷杀+突发帧)", xtc_08)
        record("XTC-09", "跨机10轮急速接力+6并发SSE吞吐与P95延迟", xtc_09)
        record("XTC-10", "三波TCP黑洞断流风暴+冷热交替零丢失追流", xtc_10)

        report = {
            "runId": run_id,
            "hub": {"host": hub_host, "port": hub_port, "remoteSsh": remote_ssh or "local"},
            "simUdid": sim_udid,
            "physicalIos": physical_result,
            "proxies": {"web": web_proxy.stats(), "ios": ios_proxy.stats()},
            "passed": sum(1 for r in results if r.passed),
            "total": len(results),
            "results": [r.__dict__ for r in results],
        }
        report_path = out_dir / "report.json"
        report_path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        print(f"[summary] {report['passed']}/{report['total']} passed -> {report_path}")
        return 0 if report["passed"] == report["total"] else 1
    finally:
        if web_client:
            web_client.stop()
        if web_proxy:
            web_proxy.stop()
        if ios_proxy:
            ios_proxy.stop()
        hub.stop()
        print("[cleanup] Stopped web CDP, FaultProxies, and remote/local Hub sandbox.")


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Pebble cross-host / cross-device chat lifecycle E2E runner")
    p.add_argument("--remote-ssh", default="mac-mini", help="SSH host alias for remote Hub (default: mac-mini)")
    p.add_argument("--local-hub", action="store_true", help="Fallback to running isolated Hub locally instead of remote SSH")
    p.add_argument("--out-dir", default="/tmp/pebble-cross-device-report", help="Output directory for report & screenshots")
    p.add_argument("--sim-udid", default=None, help="Explicit booted iOS/iPadOS simulator UDID")
    p.add_argument("--no-sim", action="store_true", help="Skip native simulator driver")
    p.add_argument("--physical-ios", default="", help="Opt-in physical iOS device probe: 'auto' or UDID (uses ephemeral=1)")
    return p.parse_args(argv)


if __name__ == "__main__":
    sys.exit(run_suite(parse_args()))
