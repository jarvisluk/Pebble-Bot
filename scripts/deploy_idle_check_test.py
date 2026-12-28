#!/usr/bin/env python3
import http.server
import importlib.util
import json
import os
import tempfile
import threading
import unittest


def load_module():
    path = os.path.join(os.path.dirname(__file__), "deploy-idle-check.py")
    spec = importlib.util.spec_from_file_location("deploy_idle_check", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


mod = load_module()


class StubServer:
    def __init__(self, handler_fn):
        outer = self
        self.handler_fn = handler_fn

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                status, payload = outer.handler_fn(self.path, self.headers)
                body = json.dumps(payload).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, format, *args):
                pass

        self.srv = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        self.base_url = f"http://127.0.0.1:{self.srv.server_port}"
        self.thread = threading.Thread(target=self.srv.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
        self.thread.start()

    def close(self):
        self.srv.shutdown()
        self.srv.server_close()
        self.thread.join(timeout=2)


class DeployIdleCheckTest(unittest.TestCase):
    def test_idle_and_detached_only_pass_immediately(self):
        def handler(path, headers):
            self.assertEqual(headers.get("Authorization"), "Bearer tok-1")
            if path.startswith("/api/health"):
                return 200, {
                    "healthy": True,
                    "drain": {
                        "activeTurns": 1,
                        "queuedTurns": 0,
                        "activeTasks": 0,
                        "detachedRunnerRuns": 1,
                        "safeToRestart": True,
                    },
                }
            return 404, {}

        srv = StubServer(handler)
        try:
            logs = []
            rc = mod.wait_until_safe(srv.base_url, "tok-1", wait_sec=5, poll_sec=0.05, log_fn=logs.append)
            self.assertEqual(rc, 0)
            self.assertEqual(logs, [])
        finally:
            srv.close()

    def test_busy_then_idle_waits_and_succeeds(self):
        calls = {"n": 0}

        def handler(path, _headers):
            calls["n"] += 1
            busy = calls["n"] < 3
            return 200, {
                "healthy": True,
                "drain": {
                    "activeTurns": 1 if busy else 0,
                    "queuedTurns": 0,
                    "activeTasks": 0,
                    "detachedRunnerRuns": 0,
                    "safeToRestart": not busy,
                },
            }

        srv = StubServer(handler)
        try:
            logs = []
            rc = mod.wait_until_safe(srv.base_url, "", wait_sec=5, poll_sec=0.01, log_fn=logs.append)
            self.assertEqual(rc, 0)
            self.assertGreaterEqual(calls["n"], 3)
            self.assertTrue(any("waiting for active work" in line for line in logs))
            self.assertTrue(any("ready to restart" in line for line in logs))
        finally:
            srv.close()

    def test_timeout_aborts_unless_forced(self):
        def handler(_path, _headers):
            return 200, {
                "healthy": True,
                "drain": {
                    "activeTurns": 0,
                    "queuedTurns": 0,
                    "activeTasks": 1,
                    "detachedRunnerRuns": 0,
                    "safeToRestart": False,
                },
            }

        srv = StubServer(handler)
        try:
            logs = []
            rc = mod.wait_until_safe(srv.base_url, "", wait_sec=0.05, poll_sec=0.01, log_fn=logs.append)
            self.assertEqual(rc, 2)
            self.assertTrue(any("FORCE_RESTART=1" in line for line in logs))

            rc_force = mod.wait_until_safe(srv.base_url, "", wait_sec=0.05, poll_sec=0.01, force=True, log_fn=logs.append)
            self.assertEqual(rc_force, 0)
        finally:
            srv.close()

    def test_legacy_server_falls_back_to_bots(self):
        calls = {"n": 0}

        def handler(path, _headers):
            if path.startswith("/api/health"):
                return 200, {"healthy": True, "summary": {"bots": 1}}
            if path == "/api/bots":
                calls["n"] += 1
                return 200, [{"id": "echo", "busy": calls["n"] < 2, "queued": 0}]
            return 404, {}

        srv = StubServer(handler)
        try:
            logs = []
            rc = mod.wait_until_safe(srv.base_url, "", wait_sec=5, poll_sec=0.01, log_fn=logs.append)
            self.assertEqual(rc, 0)
            self.assertGreaterEqual(calls["n"], 2)
        finally:
            srv.close()

    def test_offline_service_passes(self):
        srv = StubServer(lambda _p, _h: (200, {}))
        dead_url = srv.base_url
        srv.close()
        logs = []
        rc = mod.wait_until_safe(dead_url, "", wait_sec=1, poll_sec=0.05, log_fn=logs.append)
        self.assertEqual(rc, 0)

    def test_load_config_http_and_normalize_url(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg = os.path.join(tmp, "bots.json")
            with open(cfg, "w", encoding="utf-8") as f:
                json.dump({"http": {"addr": ":4567", "apiToken": "secret-val"}}, f)
            addr, token = mod.load_config_http([os.path.join(tmp, "missing.json"), cfg])
            self.assertEqual(addr, ":4567")
            self.assertEqual(token, "secret-val")
            self.assertEqual(mod.normalize_base_url("", addr), "http://127.0.0.1:4567")
            self.assertEqual(mod.normalize_base_url("http://127.0.0.1:3789/healthz", addr), "http://127.0.0.1:3789")

            cfg_dir = os.path.join(tmp, "srv", "config")
            os.makedirs(cfg_dir)
            with open(os.path.join(tmp, "srv", ".env"), "w", encoding="utf-8") as f:
                f.write('PEBBLE_API_TOKEN="from-dotenv-tok"\n')
            srv_cfg = os.path.join(cfg_dir, "bots.json")
            with open(srv_cfg, "w", encoding="utf-8") as f:
                json.dump({"http": {"host": "127.0.0.1", "port": 3790, "apiToken": "${PEBBLE_API_TOKEN}"}}, f)
            addr2, token2 = mod.load_config_http([srv_cfg])
            self.assertEqual(addr2, "127.0.0.1:3790")
            self.assertEqual(token2, "from-dotenv-tok")
            self.assertEqual(mod.normalize_base_url("", addr2), "http://127.0.0.1:3790")


if __name__ == "__main__":
    unittest.main()
