#!/usr/bin/env python3
"""Unit tests for FaultProxy, interaction matrix coverage, and timeline consistency assertions."""

from __future__ import annotations

import http.server
import socket
import sys
import threading
import time
import unittest
import urllib.request
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import chat_cross_device_lifecycle_e2e as e2e  # noqa: E402


class _EchoHandler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):  # noqa: N802
        body = b"hello-from-upstream"
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, format, *args):  # noqa: A002
        return


class TestFaultProxyAndHelpers(unittest.TestCase):
    def test_fault_proxy_forward_freeze_and_sever(self):
        srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _EchoHandler)
        port = srv.server_address[1]
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        proxy = e2e.FaultProxy("unit-client", "127.0.0.1", port)
        proxy.start()
        try:
            with urllib.request.urlopen(proxy.url, timeout=3.0) as resp:
                self.assertEqual(resp.read(), b"hello-from-upstream")
            st = proxy.stats()
            self.assertGreaterEqual(st["connections"], 1)
            self.assertGreater(st["bytesDown"], 0)

            proxy.freeze(0.35)
            self.assertTrue(proxy.is_frozen())
            t0 = time.monotonic()
            with urllib.request.urlopen(proxy.url, timeout=3.0) as resp:
                self.assertEqual(resp.read(), b"hello-from-upstream")
            self.assertGreaterEqual(time.monotonic() - t0, 0.25)
            self.assertFalse(proxy.is_frozen())

            # Open an idle socket and sever it
            idle = socket.create_connection(("127.0.0.1", proxy.listen_port), timeout=2.0)
            time.sleep(0.05)
            closed = proxy.sever()
            self.assertGreaterEqual(closed, 1)
            self.assertGreaterEqual(proxy.stats()["severCount"], 1)
            idle.close()
        finally:
            proxy.stop()
            srv.shutdown()
            srv.server_close()

    def test_extract_durable_and_timeline_consistency(self):
        m_user = {"id": "m1", "role": "user", "text": "hi"}
        m_asst = {"id": "m2", "role": "assistant", "text": "hello"}
        m_local = {"id": "local-123", "role": "user", "text": "hi"}
        m_err = {"id": "error_1", "role": "system", "from": "error", "text": "boom"}
        m_cmd = {"id": "cmd_1", "role": "system", "from": "command", "text": "/help"}

        ok, msg = e2e.assert_timeline_consistent(
            [m_user, m_local, m_asst, m_err],
            [m_user, m_cmd, m_asst],
        )
        self.assertTrue(ok, msg)

        ok_dup, dup_msg = e2e.assert_timeline_consistent(
            [m_user, m_user, m_asst],
            [m_user, m_asst],
        )
        self.assertFalse(ok_dup)
        self.assertIn("duplicate", dup_msg)

        ok_diff, _ = e2e.assert_timeline_consistent(
            [m_user, m_asst],
            [m_user, {"id": "m2", "role": "assistant", "text": "different"}],
        )
        self.assertFalse(ok_diff)

    def test_interaction_matrix_completeness(self):
        md_path = Path(__file__).resolve().parents[2] / "docs" / "testing" / "chat-interaction-matrix.md"
        self.assertTrue(md_path.exists(), f"missing matrix doc: {md_path}")
        report = e2e.validate_interaction_matrix(md_path)
        self.assertTrue(report["ok"], f"incomplete matrix: {report}")
        self.assertEqual(report["counts"]["CMB"], 24)
        self.assertEqual(report["counts"]["XTC"], 8)

    def test_percentile_ms_and_sse_listener(self):
        self.assertEqual(e2e.percentile_ms([], 95), 0.0)
        self.assertEqual(e2e.percentile_ms([10.0, 20.0, 30.0, 40.0, 50.0], 50), 30.0)
        self.assertEqual(e2e.percentile_ms([10.0, 20.0, 30.0, 40.0, 50.0], 95), 50.0)

        class _SSEHandler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):  # noqa: N802
                payload = (
                    b"event: ready\ndata: {}\n\n"
                    b"id: ep1:1\nevent: turn_chunk\ndata: {\"chunk\":\"a\"}\n\n"
                    b"id: ep1:2\nevent: turn_chunk\ndata: {\"chunk\":\"b\"}\n\n"
                )
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def log_message(self, format, *args):  # noqa: A002
                return

        srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _SSEHandler)
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        ln = e2e.SSEListener(f"http://127.0.0.1:{srv.server_address[1]}", "tok", name="unit-sse")
        try:
            ln.start(auto_reconnect=False)
            self.assertTrue(ln.ready.wait(timeout=3.0))
            time.sleep(0.1)
            st = ln.stats()
            self.assertEqual(st["chunkEvents"], 2)
            self.assertEqual(st["lastSeq"], 2)
            self.assertEqual(st["seqViolations"], 0)
        finally:
            ln.stop()
            srv.shutdown()
            srv.server_close()

    def test_headless_shell_args_omit_headless_new(self):
        chs = "/Users/test/.t3/tools/chrome-headless-shell/mac-arm64/158.0.8127.88/chrome-headless-shell"
        self.assertTrue(e2e.is_headless_shell_binary(chs))
        chs_args = e2e.build_headless_browser_args(chs, 1280, 860, "/tmp/prof", 9222)
        self.assertNotIn("--headless=new", chs_args)
        self.assertIn("--disable-gpu", chs_args)

        chrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
        self.assertFalse(e2e.is_headless_shell_binary(chrome))
        chrome_args = e2e.build_headless_browser_args(chrome, 1280, 860, "/tmp/prof", 9222)
        self.assertIn("--headless=new", chrome_args)
        self.assertIn("--disable-gpu", chrome_args)


if __name__ == "__main__":
    unittest.main()
