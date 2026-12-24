#!/usr/bin/env python3
"""Unit tests for ChaosProxy WAN fault injection profiles."""
from __future__ import annotations

import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import sys
import threading
import time
import unittest
from unittest import mock

STREAMLAB_DIR = Path(__file__).resolve().parent
if str(STREAMLAB_DIR) not in sys.path:
    sys.path.insert(0, str(STREAMLAB_DIR))

import apple_driver  # noqa: E402
import chaos_proxy  # noqa: E402
import run as streamlab_run  # noqa: E402


class _UpstreamHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, format: str, *args) -> None:  # noqa: A002
        return

    def _read_body(self) -> bytes:
        te = (self.headers.get("Transfer-Encoding") or "").lower()
        if "chunked" in te:
            return chaos_proxy._read_chunked_body(self.rfile)
        length = int(self.headers.get("Content-Length") or "0")
        return self.rfile.read(length) if length > 0 else b""

    def _send_json(self, code: int, payload: dict) -> None:
        raw = json.dumps(payload).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(raw)
        self.wfile.flush()

    def do_GET(self) -> None:  # noqa: N802
        if self.path == "/healthz":
            self._send_json(200, {"ok": True})
            return
        if self.path.startswith("/sse"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream; charset=utf-8")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "close")
            self.end_headers()
            self.wfile.flush()
            events = [
                f"data: {json.dumps({'seq': i, 'text': 'streaming-payload-' + str(i) * 20})}\n\n"
                for i in range(6)
            ]
            for ev in events:
                try:
                    self.wfile.write(ev.encode("utf-8"))
                    self.wfile.flush()
                    time.sleep(0.01)
                except OSError:
                    return
            return
        self._send_json(404, {"error": "not_found"})

    def do_POST(self) -> None:  # noqa: N802
        body = self._read_body()
        self._send_json(200, {"method": "POST", "path": self.path, "body": body.decode("utf-8", errors="replace")})

    def do_PUT(self) -> None:  # noqa: N802
        body = self._read_body()
        self._send_json(200, {"method": "PUT", "path": self.path, "body": body.decode("utf-8", errors="replace")})

    def do_DELETE(self) -> None:  # noqa: N802
        self._send_json(200, {"method": "DELETE", "path": self.path})


class _UpstreamServer:
    def __init__(self) -> None:
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), _UpstreamHandler)
        self.server.daemon_threads = True
        self.port = int(self.server.server_address[1])
        self.url = f"http://127.0.0.1:{self.port}"
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)

    def start(self) -> None:
        self.thread.start()

    def stop(self) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=2.0)


def _read_sse_raw(proxy_port: int, path: str = "/sse") -> tuple[bytes, list[int]]:
    conn = http.client.HTTPConnection("127.0.0.1", proxy_port, timeout=15.0)
    conn.request("GET", path)
    resp = conn.getresponse()
    assert resp.status == 200
    chunk_sizes: list[int] = []
    parts: list[bytes] = []
    while True:
        data = resp.read1(4096)
        if not data:
            break
        chunk_sizes.append(len(data))
        parts.append(data)
    conn.close()
    return b"".join(parts), chunk_sizes


class ChaosProxyTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.upstream = _UpstreamServer()
        cls.upstream.start()

    @classmethod
    def tearDownClass(cls) -> None:
        cls.upstream.stop()

    def test_validation_rejects_bad_profile_and_port_3789(self) -> None:
        with self.assertRaises(ValueError):
            chaos_proxy.ChaosProxy(self.upstream.url, profile="bogus")
        with self.assertRaises(ValueError):
            chaos_proxy.ChaosProxy(self.upstream.url, profile="none", port=3789)

    def test_none_profile_rest_methods_and_chunked_body(self) -> None:
        with chaos_proxy.ChaosProxy(self.upstream.url, profile="none") as proxy:
            conn = http.client.HTTPConnection("127.0.0.1", proxy.port, timeout=5.0)
            conn.request("GET", "/healthz")
            r = conn.getresponse()
            self.assertEqual(r.status, 200)
            self.assertEqual(json.loads(r.read()), {"ok": True})
            conn.close()

            conn = http.client.HTTPConnection("127.0.0.1", proxy.port, timeout=5.0)
            payload = b'{"hello":"world"}'
            conn.request("POST", "/echo", body=payload, headers={"Content-Type": "application/json"})
            r = conn.getresponse()
            self.assertEqual(json.loads(r.read())["body"], payload.decode("utf-8"))
            conn.close()

            # Chunked POST body
            conn = http.client.HTTPConnection("127.0.0.1", proxy.port, timeout=5.0)
            conn.putrequest("POST", "/chunked")
            conn.putheader("Transfer-Encoding", "chunked")
            conn.endheaders()
            conn.send(b"5\r\nhello\r\n6\r\n world\r\n0\r\n\r\n")
            r = conn.getresponse()
            self.assertEqual(json.loads(r.read())["body"], "hello world")
            conn.close()

            conn = http.client.HTTPConnection("127.0.0.1", proxy.port, timeout=5.0)
            conn.request("PUT", "/item", body=b"updated")
            self.assertEqual(json.loads(conn.getresponse().read())["method"], "PUT")
            conn.close()

            conn = http.client.HTTPConnection("127.0.0.1", proxy.port, timeout=5.0)
            conn.request("DELETE", "/item")
            self.assertEqual(json.loads(conn.getresponse().read())["method"], "DELETE")
            conn.close()

            stats = proxy.stats()
            self.assertEqual(stats["requests"], 5)
            self.assertEqual(stats["sse_streams"], 0)
            self.assertEqual(stats["injected_drops"], 0)
            self.assertEqual(stats["stalls"], 0)
            self.assertEqual(stats["total_delay_ms"], 0.0)

    def test_wan_relay_adds_rtt_jitter_and_fragments_sse(self) -> None:
        with chaos_proxy.ChaosProxy(self.upstream.url, profile="wan-relay", seed=42) as proxy:
            t0 = time.monotonic()
            raw, _ = _read_sse_raw(proxy.port)
            elapsed_ms = (time.monotonic() - t0) * 1000.0
            self.assertGreaterEqual(elapsed_ms, 130.0)
            self.assertIn(b'"seq": 0', raw)
            self.assertIn(b'"seq": 5', raw)

            stats = proxy.stats()
            self.assertEqual(stats["profile"], "wan-relay")
            self.assertEqual(stats["sse_streams"], 1)
            self.assertGreater(stats["fragmented_chunks"], 6)
            self.assertGreaterEqual(stats["total_delay_ms"], 140.0)
            self.assertEqual(stats["injected_drops"], 0)
            self.assertEqual(stats["sse_events_forwarded"], 6)
            self.assertGreater(stats["sse_bytes_forwarded"], 120)
            self.assertFalse(stats["sse_forwarding"])
            self.assertGreater(stats["last_sse_write_mono"], 0.0)

    def test_mobile_4g_stall_injects_periodic_600ms_stalls(self) -> None:
        with chaos_proxy.ChaosProxy(self.upstream.url, profile="mobile-4g-stall", seed=7) as proxy:
            t0 = time.monotonic()
            raw, _ = _read_sse_raw(proxy.port)
            elapsed_ms = (time.monotonic() - t0) * 1000.0
            self.assertIn(b'"seq": 0', raw)
            self.assertIn(b'"seq": 5', raw)
            self.assertGreaterEqual(elapsed_ms, 650.0)

            stats = proxy.stats()
            self.assertEqual(stats["profile"], "mobile-4g-stall")
            self.assertEqual(stats["sse_streams"], 1)
            self.assertGreaterEqual(stats["stalls"], 1)
            self.assertGreaterEqual(stats["total_delay_ms"], 680.0)
            self.assertEqual(stats["injected_drops"], 0)

    def test_midstream_drop_closes_once_per_turn_and_allows_recovery(self) -> None:
        with chaos_proxy.ChaosProxy(self.upstream.url, profile="midstream-drop") as proxy:
            # First stream should be truncated mid-flight.
            raw1, _ = _read_sse_raw(proxy.port)
            self.assertIn(b'"seq": 0', raw1)
            self.assertNotIn(b'"seq": 5', raw1)

            # Reconnect without a new turn must succeed completely.
            raw2, _ = _read_sse_raw(proxy.port)
            self.assertIn(b'"seq": 0', raw2)
            self.assertIn(b'"seq": 5', raw2)

            # Starting a new chat turn re-arms midstream-drop for one more drop.
            conn = http.client.HTTPConnection("127.0.0.1", proxy.port, timeout=5.0)
            conn.request("POST", "/api/bots/roundtrip-bot/message", body=b'{"message":"turn2"}')
            r = conn.getresponse()
            self.assertEqual(r.status, 200)
            r.read()
            conn.close()

            raw3, _ = _read_sse_raw(proxy.port)
            self.assertIn(b'"seq": 0', raw3)
            self.assertNotIn(b'"seq": 5', raw3)

            stats = proxy.stats()
            self.assertEqual(stats["profile"], "midstream-drop")
            self.assertEqual(stats["sse_streams"], 3)
            self.assertEqual(stats["injected_drops"], 2)


class NetworkProfileCLITests(unittest.TestCase):
    def test_run_py_parses_and_validates_network_profile(self) -> None:
        args = streamlab_run.parse_args(["--targets", "macos", "--network-profile", "wan-relay"])
        self.assertEqual(args.network_profile, "wan-relay")

        default_args = streamlab_run.parse_args(["--targets", "macos"])
        self.assertEqual(default_args.network_profile, "none")

        with self.assertRaises(SystemExit):
            streamlab_run.parse_args(["--targets", "macos", "--network-profile", "invalid"])

    def test_run_macos_pass_dry_run_records_network_profile(self) -> None:
        res = apple_driver.run_macos_pass(
            "perf",
            "/tmp/fake/Pebble.app",
            "/tmp/fake/pebble",
            "/tmp/fake-out",
            network_profile="midstream-drop",
            dry_run=True,
        )
        self.assertTrue(res["ok"])
        self.assertEqual(res["networkProfile"], "midstream-drop")
        self.assertEqual(res["status"], "DRY_RUN")

    def test_wait_for_proxy_sse_drain_waits_until_quiet_and_not_forwarding(self) -> None:
        now = time.monotonic()
        seq = [
            {"sse_events_forwarded": 1, "sse_forwarding": True, "last_sse_write_mono": now},
            {"sse_events_forwarded": 3, "sse_forwarding": True, "last_sse_write_mono": now},
            {"sse_events_forwarded": 5, "sse_forwarding": False, "last_sse_write_mono": now - 0.1},
            {"sse_events_forwarded": 5, "sse_forwarding": False, "last_sse_write_mono": now - 2.0},
        ]

        class _FakeProxy:
            def __init__(self) -> None:
                self.calls = 0

            def stats(self) -> dict:
                idx = min(self.calls, len(seq) - 1)
                self.calls += 1
                return seq[idx]

        proxy = _FakeProxy()
        sleeps: list[float] = []
        final = apple_driver.wait_for_proxy_sse_drain(
            proxy,
            min_events=1,
            quiet_sec=0.8,
            timeout_sec=10.0,
            poll_sec=0.05,
            sleep_fn=sleeps.append,
        )
        self.assertEqual(final["sse_events_forwarded"], 5)
        self.assertFalse(final["sse_forwarding"])
        self.assertEqual(proxy.calls, 4)
        self.assertEqual(len(sleeps), 3)


if __name__ == "__main__":
    unittest.main()
