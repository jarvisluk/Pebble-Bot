#!/usr/bin/env python3
"""Zero-dependency stdlib HTTP/SSE reverse proxy with WAN chaos profiles.

Profiles:
  - none: pass-through (no added RTT, fragmentation, stalls, or drops).
  - wan-relay: 220ms +/-80ms RTT jitter + SSE chunk fragmentation with pacing.
  - mobile-4g-stall: 120ms +/-40ms RTT + periodic 600ms stalls during streaming.
  - midstream-drop: forcibly closes the client TCP socket once per turn after
    forwarding a threshold of SSE bytes/events so clients reconnect and recover.
"""
from __future__ import annotations

from dataclasses import dataclass
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import random
import socket
import threading
import time
from typing import Any
from urllib.parse import urlparse

FORBIDDEN_PORTS = frozenset({3789})
VALID_NETWORK_PROFILES = ("none", "wan-relay", "mobile-4g-stall", "midstream-drop")

_HOP_BY_HOP_HEADERS = frozenset({
    "connection",
    "keep-alive",
    "proxy-authenticate",
    "proxy-authorization",
    "te",
    "trailers",
    "transfer-encoding",
    "upgrade",
})


@dataclass(frozen=True)
class ProfileConfig:
    name: str
    rtt_base_ms: float = 0.0
    rtt_jitter_ms: float = 0.0
    fragment_size: int = 0
    fragment_delay_ms: float = 0.0
    stall_ms: float = 0.0
    stall_every_events: int = 0
    stall_every_bytes: int = 0
    drop_after_bytes: int = 0
    drop_after_events: int = 0


PROFILE_CONFIGS: dict[str, ProfileConfig] = {
    "none": ProfileConfig(name="none"),
    "wan-relay": ProfileConfig(
        name="wan-relay",
        rtt_base_ms=220.0,
        rtt_jitter_ms=80.0,
        fragment_size=32,
        fragment_delay_ms=10.0,
    ),
    "mobile-4g-stall": ProfileConfig(
        name="mobile-4g-stall",
        rtt_base_ms=120.0,
        rtt_jitter_ms=40.0,
        stall_ms=600.0,
        stall_every_events=3,
        stall_every_bytes=256,
    ),
    "midstream-drop": ProfileConfig(
        name="midstream-drop",
        rtt_base_ms=0.0,
        rtt_jitter_ms=0.0,
        drop_after_bytes=120,
        drop_after_events=2,
    ),
}


def validate_network_profile(profile: str) -> str:
    clean = (profile or "none").strip().lower()
    if clean not in VALID_NETWORK_PROFILES:
        raise ValueError(
            f"invalid network profile {profile!r}; expected one of {VALID_NETWORK_PROFILES}"
        )
    return clean


def _read_chunked_body(rfile: Any) -> bytes:
    chunks: list[bytes] = []
    while True:
        size_line = rfile.readline()
        if not size_line:
            break
        size_str = size_line.split(b";", 1)[0].strip()
        if not size_str:
            break
        chunk_size = int(size_str, 16)
        if chunk_size == 0:
            # Consume trailing headers until blank line.
            while True:
                trailer = rfile.readline()
                if not trailer or trailer in (b"\r\n", b"\n"):
                    break
            break
        data = rfile.read(chunk_size)
        if data:
            chunks.append(data)
        # Consume CRLF after chunk payload.
        crlf = rfile.read(2)
        if not crlf:
            break
    return b"".join(chunks)


def _is_turn_trigger_request(method: str, path: str) -> bool:
    if method.upper() != "POST":
        return False
    clean_path = path.split("?", 1)[0].rstrip("/")
    return clean_path.startswith("/api/bots/") and clean_path.endswith("/message")


class _ChaosHTTPServer(ThreadingHTTPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(
        self,
        server_address: tuple[str, int],
        handler_cls: type[BaseHTTPRequestHandler],
        proxy: ChaosProxy,
    ) -> None:
        self.proxy = proxy
        super().__init__(server_address, handler_cls)


class _ChaosRequestHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
        return

    def _proxy(self) -> ChaosProxy:
        return self.server.proxy  # type: ignore[attr-defined]

    def _handle(self) -> None:
        proxy = self._proxy()
        proxy._record_request()

        cfg = proxy.config
        if cfg.rtt_base_ms > 0.0:
            delay_ms = proxy._sample_rtt_ms()
            if delay_ms > 0.0:
                proxy._sleep_with_stats(delay_ms)

        if cfg.name == "midstream-drop" and _is_turn_trigger_request(self.command, self.path):
            proxy.reset_turn()

        body = self._read_request_body()
        req_headers = self._build_upstream_headers(body)

        upstream_conn: http.client.HTTPConnection | None = None
        try:
            upstream_conn = http.client.HTTPConnection(
                proxy._upstream_host,
                proxy._upstream_port,
                timeout=30.0,
            )
            upstream_conn.request(self.command, self.path, body=body, headers=req_headers)
            resp = upstream_conn.getresponse()

            content_type = (resp.getheader("Content-Type") or "").lower()
            is_sse = "text/event-stream" in content_type

            if is_sse:
                self._forward_sse(proxy, upstream_conn, resp)
            else:
                self._forward_standard(resp)
        except (BrokenPipeError, ConnectionResetError, TimeoutError, OSError):
            return
        except Exception as exc:
            if not self.wfile.closed:
                payload = f"chaos_proxy upstream error: {exc}\n".encode("utf-8", errors="replace")
                try:
                    self.send_response(502, "Bad Gateway")
                    self.send_header("Content-Type", "text/plain; charset=utf-8")
                    self.send_header("Content-Length", str(len(payload)))
                    self.send_header("Connection", "close")
                    self.end_headers()
                    self.wfile.write(payload)
                    self.wfile.flush()
                except OSError:
                    pass
        finally:
            self.close_connection = True
            if upstream_conn is not None:
                proxy._unregister_conn(upstream_conn)
                try:
                    upstream_conn.close()
                except OSError:
                    pass

    def _read_request_body(self) -> bytes | None:
        te = (self.headers.get("Transfer-Encoding") or "").lower()
        if "chunked" in te:
            return _read_chunked_body(self.rfile)
        cl = self.headers.get("Content-Length")
        if cl is not None:
            try:
                length = int(cl.strip())
            except ValueError:
                length = 0
            if length > 0:
                return self.rfile.read(length)
            return b""
        return None

    def _build_upstream_headers(self, body: bytes | None) -> dict[str, str]:
        proxy = self._proxy()
        headers: dict[str, str] = {}
        for k, v in self.headers.items():
            lk = k.lower()
            if lk in _HOP_BY_HOP_HEADERS or lk == "host" or lk == "accept-encoding" or lk == "content-length":
                continue
            headers[k] = v
        headers["Host"] = f"{proxy._upstream_host}:{proxy._upstream_port}"
        headers["Accept-Encoding"] = "identity"
        headers["Connection"] = "close"
        if body is not None:
            headers["Content-Length"] = str(len(body))
        return headers

    def _forward_standard(self, resp: http.client.HTTPResponse) -> None:
        data = b"" if self.command == "HEAD" else resp.read()
        self.send_response(resp.status, resp.reason)
        for k, v in resp.getheaders():
            lk = k.lower()
            if lk in _HOP_BY_HOP_HEADERS or lk == "content-length":
                continue
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Connection", "close")
        self.end_headers()
        if self.command != "HEAD" and data:
            self.wfile.write(data)
            self.wfile.flush()

    def _forward_sse(
        self,
        proxy: ChaosProxy,
        upstream_conn: http.client.HTTPConnection,
        resp: http.client.HTTPResponse,
    ) -> None:
        proxy._record_sse_stream()
        proxy._register_conn(upstream_conn)
        cfg = proxy.config

        # Allow long-lived SSE reads without hitting the initial request timeout.
        sock = getattr(upstream_conn, "sock", None)
        if sock is not None:
            try:
                sock.settimeout(None)
            except OSError:
                pass

        self.send_response(resp.status, resp.reason)
        for k, v in resp.getheaders():
            lk = k.lower()
            if lk in _HOP_BY_HOP_HEADERS or lk == "content-length":
                continue
            self.send_header(k, v)
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.flush()

        forwarded_bytes = 0
        forwarded_events = 0
        events_since_stall = 0
        bytes_since_stall = 0

        while not proxy._stop_event.is_set():
            line = resp.readline()
            if not line:
                break

            is_data_line = line.startswith(b"data:")
            is_event_boundary = line in (b"\n", b"\r\n")

            proxy._begin_sse_line()
            try:
                if cfg.fragment_size > 0 and len(line) > cfg.fragment_size:
                    for offset in range(0, len(line), cfg.fragment_size):
                        if proxy._stop_event.is_set():
                            return
                        piece = line[offset : offset + cfg.fragment_size]
                        self.wfile.write(piece)
                        self.wfile.flush()
                        proxy._record_fragmented_chunk()
                        proxy._record_sse_bytes(len(piece))
                        forwarded_bytes += len(piece)
                        bytes_since_stall += len(piece)
                        if cfg.fragment_delay_ms > 0.0 and offset + cfg.fragment_size < len(line):
                            proxy._sleep_with_stats(cfg.fragment_delay_ms)
                else:
                    self.wfile.write(line)
                    self.wfile.flush()
                    proxy._record_sse_bytes(len(line))
                    forwarded_bytes += len(line)
                    bytes_since_stall += len(line)
                    if cfg.fragment_size > 0:
                        proxy._record_fragmented_chunk()

                if is_data_line or is_event_boundary:
                    if is_data_line:
                        forwarded_events += 1
                        events_since_stall += 1
                    if is_event_boundary:
                        proxy._record_sse_event_forwarded()

                # mobile-4g-stall: inject periodic 600ms stall during active streaming.
                if cfg.stall_ms > 0.0 and (
                    (cfg.stall_every_events > 0 and events_since_stall >= cfg.stall_every_events)
                    or (cfg.stall_every_bytes > 0 and bytes_since_stall >= cfg.stall_every_bytes)
                ):
                    events_since_stall = 0
                    bytes_since_stall = 0
                    proxy._record_stall()
                    proxy._sleep_with_stats(cfg.stall_ms)
            finally:
                proxy._end_sse_line()

            # midstream-drop: forcibly close the client TCP socket once per turn.
            if cfg.name == "midstream-drop" and (
                (cfg.drop_after_bytes > 0 and forwarded_bytes >= cfg.drop_after_bytes)
                or (cfg.drop_after_events > 0 and forwarded_events >= cfg.drop_after_events)
            ):
                if proxy._claim_drop():
                    self._force_close_client_socket()
                    return

    def _force_close_client_socket(self) -> None:
        try:
            self.wfile.flush()
        except OSError:
            pass
        try:
            self.connection.shutdown(socket.SHUT_RDWR)
        except OSError:
            pass
        try:
            self.connection.close()
        except OSError:
            pass

    def do_GET(self) -> None:  # noqa: N802
        self._handle()

    def do_POST(self) -> None:  # noqa: N802
        self._handle()

    def do_PUT(self) -> None:  # noqa: N802
        self._handle()

    def do_DELETE(self) -> None:  # noqa: N802
        self._handle()

    def do_PATCH(self) -> None:  # noqa: N802
        self._handle()

    def do_HEAD(self) -> None:  # noqa: N802
        self._handle()

    def do_OPTIONS(self) -> None:  # noqa: N802
        self._handle()


class ChaosProxy:
    """Thread-safe ephemeral loopback HTTP/SSE reverse proxy with WAN chaos injection."""

    def __init__(
        self,
        upstream_url: str,
        profile: str = "none",
        *,
        host: str = "127.0.0.1",
        port: int = 0,
        seed: int | None = None,
        override_config: ProfileConfig | None = None,
    ) -> None:
        validated_profile = validate_network_profile(profile)
        parsed = urlparse(upstream_url)
        if not parsed.hostname or not parsed.port:
            raise ValueError(f"upstream_url must include hostname and port: {upstream_url!r}")
        if port in FORBIDDEN_PORTS:
            raise ValueError(f"refusing to bind forbidden port {port}")

        self.upstream_url = f"{parsed.scheme or 'http'}://{parsed.hostname}:{parsed.port}"
        self._upstream_host = parsed.hostname
        self._upstream_port = int(parsed.port)
        self.profile = validated_profile
        self.config = override_config or PROFILE_CONFIGS[validated_profile]
        self._bind_host = host
        self._bind_port = int(port)
        self._rng = random.Random(seed)

        self._lock = threading.Lock()
        self._stop_event = threading.Event()
        self._server: _ChaosHTTPServer | None = None
        self._thread: threading.Thread | None = None
        self._active_conns: set[http.client.HTTPConnection] = set()

        self._requests = 0
        self._sse_streams = 0
        self._injected_drops = 0
        self._total_delay_ms = 0.0
        self._stalls = 0
        self._fragmented_chunks = 0
        self._sse_events_forwarded = 0
        self._sse_bytes_forwarded = 0
        self._sse_in_flight = 0
        self._last_sse_write_mono = 0.0
        self._drop_armed = self.config.name == "midstream-drop"

    @property
    def port(self) -> int:
        if self._server is None:
            return 0
        return int(self._server.server_address[1])

    @property
    def url(self) -> str:
        if self._server is None:
            return ""
        return f"http://{self._bind_host}:{self.port}"

    def start(self) -> ChaosProxy:
        if self._server is not None:
            return self
        self._stop_event.clear()
        server = _ChaosHTTPServer((self._bind_host, self._bind_port), _ChaosRequestHandler, self)
        bound_port = int(server.server_address[1])
        if bound_port in FORBIDDEN_PORTS:
            server.server_close()
            raise RuntimeError(f"ephemeral bind accidentally hit forbidden port {bound_port}")
        self._server = server
        self._thread = threading.Thread(
            target=server.serve_forever,
            kwargs={"poll_interval": 0.1},
            name=f"streamlab-chaos-proxy-{self.profile}",
            daemon=True,
        )
        self._thread.start()
        return self

    def stop(self) -> None:
        self._stop_event.set()
        with self._lock:
            conns = list(self._active_conns)
            self._active_conns.clear()
        for conn in conns:
            sock = getattr(conn, "sock", None)
            if sock is not None:
                try:
                    sock.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass
            try:
                conn.close()
            except OSError:
                pass
        if self._server is not None:
            try:
                self._server.shutdown()
            except Exception:
                pass
            try:
                self._server.server_close()
            except Exception:
                pass
            self._server = None
        if self._thread is not None:
            self._thread.join(timeout=3.0)
            self._thread = None

    def __enter__(self) -> ChaosProxy:
        return self.start()

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        self.stop()

    def reset_turn(self) -> None:
        """Re-arm midstream-drop for the next streaming turn."""
        if self.config.name != "midstream-drop":
            return
        with self._lock:
            self._drop_armed = True

    def stats(self) -> dict[str, Any]:
        with self._lock:
            return {
                "profile": self.profile,
                "url": self.url,
                "upstream_url": self.upstream_url,
                "requests": self._requests,
                "sse_streams": self._sse_streams,
                "injected_drops": self._injected_drops,
                "total_delay_ms": round(self._total_delay_ms, 2),
                "stalls": self._stalls,
                "fragmented_chunks": self._fragmented_chunks,
                "sse_events_forwarded": self._sse_events_forwarded,
                "sse_bytes_forwarded": self._sse_bytes_forwarded,
                "sse_forwarding": self._sse_in_flight > 0,
                "last_sse_write_mono": self._last_sse_write_mono,
            }

    def _sample_rtt_ms(self) -> float:
        base = self.config.rtt_base_ms
        jitter = self.config.rtt_jitter_ms
        with self._lock:
            if jitter > 0.0:
                return max(0.0, self._rng.uniform(base - jitter, base + jitter))
            return max(0.0, base)

    def _sleep_with_stats(self, delay_ms: float) -> None:
        if delay_ms <= 0.0:
            return
        with self._lock:
            self._total_delay_ms += delay_ms
        self._stop_event.wait(delay_ms / 1000.0)

    def _record_request(self) -> None:
        with self._lock:
            self._requests += 1

    def _record_sse_stream(self) -> None:
        with self._lock:
            self._sse_streams += 1

    def _record_stall(self) -> None:
        with self._lock:
            self._stalls += 1

    def _record_fragmented_chunk(self) -> None:
        with self._lock:
            self._fragmented_chunks += 1

    def _begin_sse_line(self) -> None:
        with self._lock:
            self._sse_in_flight += 1

    def _end_sse_line(self) -> None:
        with self._lock:
            self._sse_in_flight = max(0, self._sse_in_flight - 1)

    def _record_sse_bytes(self, count: int) -> None:
        with self._lock:
            self._sse_bytes_forwarded += count
            self._last_sse_write_mono = time.monotonic()

    def _record_sse_event_forwarded(self) -> None:
        with self._lock:
            self._sse_events_forwarded += 1

    def _claim_drop(self) -> bool:
        with self._lock:
            if not self._drop_armed:
                return False
            self._drop_armed = False
            self._injected_drops += 1
            return True

    def _register_conn(self, conn: http.client.HTTPConnection) -> None:
        with self._lock:
            self._active_conns.add(conn)

    def _unregister_conn(self, conn: http.client.HTTPConnection) -> None:
        with self._lock:
            self._active_conns.discard(conn)
