#!/usr/bin/env python3
"""Unit tests for scripts/deploy_gate.py and rollback behavior."""

from __future__ import annotations

import http.server
import importlib.util
import json
import os
import stat
import subprocess
import tempfile
import threading
import unittest
from collections import namedtuple

DiskUsage = namedtuple("DiskUsage", ["total", "used", "free"])


def load_module():
    path = os.path.join(os.path.dirname(__file__), "deploy_gate.py")
    spec = importlib.util.spec_from_file_location("deploy_gate", path)
    mod = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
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
                if isinstance(payload, (dict, list)):
                    body = json.dumps(payload).encode("utf-8")
                    ctype = "application/json"
                else:
                    body = str(payload).encode("utf-8")
                    ctype = "text/plain"
                self.send_response(status)
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, format, *args):
                pass

        self.srv = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        self.base_url = f"http://127.0.0.1:{self.srv.server_port}"
        self.thread = threading.Thread(
            target=self.srv.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True
        )
        self.thread.start()

    def close(self):
        self.srv.shutdown()
        self.srv.server_close()
        self.thread.join(timeout=2)


class DeployGatePreDeployTest(unittest.TestCase):
    def _ok_disk(self, _path):
        gb = 1024 ** 3
        return DiskUsage(total=100 * gb, used=50 * gb, free=50 * gb)

    def _ok_http(self, _url, token="", timeout=5.0):
        return 200, {
            "healthy": True,
            "issues": [],
            "drain": {
                "activeTurns": 0,
                "queuedTurns": 0,
                "activeTasks": 0,
                "safeToRestart": True,
            },
        }

    def test_pre_deploy_passes_when_all_healthy(self):
        logs = []
        rc = mod.run_pre_deploy(
            getloadavg_fn=lambda: (2.0, 1.5, 1.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=self._ok_disk,
            http_get_json_fn=self._ok_http,
            log_fn=logs.append,
        )
        self.assertEqual(rc, 0)
        self.assertTrue(any("passed" in line for line in logs))

    def test_pre_deploy_blocks_on_high_load(self):
        logs = []
        rc = mod.run_pre_deploy(
            getloadavg_fn=lambda: (9.5, 8.0, 7.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=self._ok_disk,
            http_get_json_fn=self._ok_http,
            log_fn=logs.append,
        )
        self.assertEqual(rc, 1)
        self.assertTrue(any("high system load" in line for line in logs))

    def test_pre_deploy_blocks_on_low_free_disk(self):
        gb = 1024 ** 3
        logs = []
        rc = mod.run_pre_deploy(
            getloadavg_fn=lambda: (1.0, 1.0, 1.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=lambda _p: DiskUsage(total=20 * gb, used=17 * gb, free=3 * gb),
            http_get_json_fn=self._ok_http,
            log_fn=logs.append,
        )
        self.assertEqual(rc, 1)
        self.assertTrue(any("free 3.00GB < min 5.00GB" in line for line in logs))

    def test_pre_deploy_blocks_on_high_disk_used_pct(self):
        gb = 1024 ** 3
        logs = []
        rc = mod.run_pre_deploy(
            getloadavg_fn=lambda: (1.0, 1.0, 1.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=lambda _p: DiskUsage(total=200 * gb, used=190 * gb, free=10 * gb),
            http_get_json_fn=self._ok_http,
            log_fn=logs.append,
        )
        self.assertEqual(rc, 1)
        self.assertTrue(any("used 95.0% > max 92.0%" in line for line in logs))

    def test_pre_deploy_blocks_on_fatal_health_issues(self):
        logs = []
        rc = mod.run_pre_deploy(
            getloadavg_fn=lambda: (1.0, 1.0, 1.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=self._ok_disk,
            http_get_json_fn=lambda _u, token="", timeout=5.0: (
                200,
                {
                    "healthy": False,
                    "issues": [
                        {
                            "severity": "error",
                            "kind": "task",
                            "code": "stuck_task",
                            "botId": "bot-1",
                            "message": "stuck for 1200s",
                        }
                    ],
                },
            ),
            log_fn=logs.append,
        )
        self.assertEqual(rc, 1)
        self.assertTrue(any("stuck_task" in line for line in logs))

    def test_pre_deploy_blocks_on_active_heavy_tasks(self):
        logs = []
        rc = mod.run_pre_deploy(
            getloadavg_fn=lambda: (1.0, 1.0, 1.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=self._ok_disk,
            http_get_json_fn=lambda _u, token="", timeout=5.0: (
                200,
                {
                    "healthy": True,
                    "issues": [],
                    "drain": {
                        "activeTurns": 1,
                        "queuedTurns": 2,
                        "activeTasks": 1,
                        "safeToRestart": False,
                    },
                },
            ),
            log_fn=logs.append,
        )
        self.assertEqual(rc, 1)
        self.assertTrue(any("active heavy work" in line for line in logs))

    def test_pre_deploy_allows_warnings_only(self):
        logs = []
        rc = mod.run_pre_deploy(
            getloadavg_fn=lambda: (1.0, 1.0, 1.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=self._ok_disk,
            http_get_json_fn=lambda _u, token="", timeout=5.0: (
                200,
                {
                    "healthy": True,
                    "issues": [
                        {
                            "severity": "warn",
                            "kind": "routine",
                            "code": "slow_tick",
                            "message": "took 5s",
                        }
                    ],
                },
            ),
            log_fn=logs.append,
        )
        self.assertEqual(rc, 0)

    def test_pre_deploy_force_bypasses_all_gates(self):
        gb = 1024 ** 3
        logs = []
        rc = mod.run_pre_deploy(
            force=True,
            getloadavg_fn=lambda: (99.0, 99.0, 99.0),
            cpu_count_fn=lambda: 2,
            disk_usage_fn=lambda _p: DiskUsage(total=10 * gb, used=9.9 * gb, free=0.1 * gb),
            http_get_json_fn=lambda _u, token="", timeout=5.0: (500, {}),
            log_fn=logs.append,
        )
        self.assertEqual(rc, 0)
        self.assertTrue(any("skipped" in line for line in logs))

    def test_pre_deploy_offline_service_passes(self):
        srv = StubServer(lambda _p, _h: (200, {}))
        dead_url = srv.base_url
        srv.close()
        logs = []
        rc = mod.run_pre_deploy(
            base_url=dead_url,
            getloadavg_fn=lambda: (1.0, 1.0, 1.0),
            cpu_count_fn=lambda: 4,
            disk_usage_fn=self._ok_disk,
            log_fn=logs.append,
        )
        self.assertEqual(rc, 0)
        self.assertTrue(any("skipped" in line for line in logs))


class DeployGatePostDeployTest(unittest.TestCase):
    def test_post_deploy_retries_and_succeeds(self):
        attempts = {"n": 0}

        def handler(path, _headers):
            attempts["n"] += 1
            if attempts["n"] < 3:
                return 503, {"error": "starting"}
            if path == "/healthz":
                return 200, "ok"
            if path.startswith("/api/health"):
                return 200, {"healthy": True, "issues": []}
            return 404, {}

        srv = StubServer(handler)
        try:
            logs = []
            rc = mod.run_post_deploy(
                health_url=f"{srv.base_url}/healthz",
                base_url=srv.base_url,
                timeout_sec=5.0,
                poll_sec=0.02,
                log_fn=logs.append,
            )
            self.assertEqual(rc, 0)
            self.assertGreaterEqual(attempts["n"], 3)
            self.assertTrue(any("passed" in line for line in logs))
        finally:
            srv.close()

    def test_post_deploy_fails_on_timeout(self):
        srv = StubServer(lambda _p, _h: (503, "down"))
        try:
            logs = []
            rc = mod.run_post_deploy(
                health_url=f"{srv.base_url}/healthz",
                base_url=srv.base_url,
                timeout_sec=0.1,
                poll_sec=0.02,
                log_fn=logs.append,
            )
            self.assertEqual(rc, 1)
            self.assertTrue(any("failed" in line for line in logs))
        finally:
            srv.close()

    def test_post_deploy_fails_on_new_fatal_error(self):
        def handler(path, _headers):
            if path == "/healthz":
                return 200, "ok"
            return 200, {
                "healthy": False,
                "issues": [
                    {
                        "severity": "error",
                        "kind": "daemon",
                        "code": "crash_loop",
                        "message": "fatal startup error",
                    }
                ],
            }

        srv = StubServer(handler)
        try:
            logs = []
            rc = mod.run_post_deploy(
                health_url=f"{srv.base_url}/healthz",
                base_url=srv.base_url,
                timeout_sec=0.1,
                poll_sec=0.02,
                log_fn=logs.append,
            )
            self.assertEqual(rc, 1)
            self.assertTrue(any("crash_loop" in line for line in logs))
        finally:
            srv.close()

    def test_post_deploy_ignores_baseline_fatal_errors(self):
        issue = {
            "severity": "error",
            "kind": "watch",
            "code": "known_flaky",
            "botId": "bot-a",
            "message": "pre-existing",
        }

        def handler(path, _headers):
            if path == "/healthz":
                return 200, "ok"
            return 200, {"healthy": False, "issues": [issue]}

        srv = StubServer(handler)
        try:
            logs = []
            rc = mod.run_post_deploy(
                health_url=f"{srv.base_url}/healthz",
                base_url=srv.base_url,
                timeout_sec=1.0,
                poll_sec=0.02,
                baseline_issues={mod.issue_signature(issue)},
                log_fn=logs.append,
            )
            self.assertEqual(rc, 0)
        finally:
            srv.close()

    def test_predator_rollback_restores_prev_binary_on_post_deploy_failure(self):
        with tempfile.TemporaryDirectory() as tmp:
            bin_path = os.path.join(tmp, "pebble")
            backup_path = os.path.join(tmp, ".pebble.prev")
            staging_path = os.path.join(tmp, ".pebble.staging")
            restarted_log = os.path.join(tmp, "restarted.log")

            with open(bin_path, "w", encoding="utf-8") as f:
                f.write("OLD_VERSION\n")
            with open(staging_path, "w", encoding="utf-8") as f:
                f.write("NEW_BROKEN_VERSION\n")

            fake_systemctl = os.path.join(tmp, "systemctl")
            with open(fake_systemctl, "w", encoding="utf-8") as f:
                f.write(f"#!/usr/bin/env bash\necho \"$@\" >> {restarted_log}\nexit 0\n")
            os.chmod(fake_systemctl, os.stat(fake_systemctl).st_mode | stat.S_IEXEC)

            # Mirror the backup/replace/rollback sequence from scripts/deploy-predator.sh
            script = f"""
set -euo pipefail
export PATH="{tmp}:$PATH"
REMOTE_BIN="{bin_path}"
BACKUP="{backup_path}"
STAGING="{staging_path}"
SERVICE_NAME="pebble.service"

cp -p "$REMOTE_BIN" "$BACKUP"
mv -f "$STAGING" "$REMOTE_BIN"
systemctl --user restart "$SERVICE_NAME"

# Simulate failed post-deploy gate
if ! python3 "{os.path.join(os.path.dirname(__file__), 'deploy_gate.py')}" post-deploy --url http://127.0.0.1:1/healthz --timeout-sec 0.05 --poll-sec 0.02; then
  if [ -f "$BACKUP" ]; then
    mv -f "$BACKUP" "$REMOTE_BIN"
    systemctl --user restart "$SERVICE_NAME"
  fi
  exit 1
fi
"""
            proc = subprocess.run(["bash", "-c", script], capture_output=True, text=True)
            self.assertEqual(proc.returncode, 1)
            with open(bin_path, "r", encoding="utf-8") as f:
                self.assertEqual(f.read(), "OLD_VERSION\n")
            with open(restarted_log, "r", encoding="utf-8") as f:
                restarts = f.read().strip().splitlines()
            self.assertEqual(len(restarts), 2)
            self.assertEqual(restarts[1], "--user restart pebble.service")


if __name__ == "__main__":
    unittest.main()
