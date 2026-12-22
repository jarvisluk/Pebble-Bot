#!/usr/bin/env python3
from __future__ import annotations
import os; import subprocess; import tempfile; import unittest; from pathlib import Path; from scripts.e2e import remote_regression as rr
class RemoteRegressionTests(unittest.TestCase):
    def test_split_and_build_pairing_link(self) -> None:
        clean, tok = rr.split_link_and_token("tailcat://connect/tc123?port=3789#token=abc%2B123"); self.assertEqual(clean, "tailcat://connect/tc123?port=3789"); self.assertEqual(tok, "abc+123"); rebuilt = rr.build_pairing_link(clean, tok)
        self.assertEqual(rebuilt, "tailcat://connect/tc123?port=3789#token=abc%2B123")
    def test_build_deep_link_combines_link_and_bot(self) -> None: url = rr.build_deep_link("tailcat://connect/tc123?port=3789#token=s3cr3t", "e2e-reg-01"); self.assertTrue(url.startswith("pebble://connect?")); self.assertIn("bot=e2e-reg-01", url); self.assertIn("link=tailcat%3A%2F%2Fconnect%2Ftc123", url)
    def test_redact_secrets_masks_tokens(self) -> None:
        raw = ("pebble://connect?link=tailcat%3A%2F%2Fconnect%2Ftc1%23token%3Dsupersecret123&bot=b1 " "Authorization: Bearer supersecret123 tailcat://connect/tc1#token=supersecret123"); redacted = rr.redact_secrets(raw, ["supersecret123"])
        self.assertNotIn("supersecret123", redacted)
    def test_safe_temp_bot_id_guard(self) -> None: self.assertTrue(rr.is_safe_temp_bot_id("e2e-reg-1130220000-ab12")); self.assertFalse(rr.is_safe_temp_bot_id("assistant")); self.assertFalse(rr.is_safe_temp_bot_id("e2e-reg-../other"))
    def test_make_smoke_task_is_deterministic(self) -> None: prompt, expected = rr.make_smoke_task("run42"); self.assertNotIn(expected, prompt); self.assertIn("PEBBLE_E2E_OK:run42:PRODUCT", prompt); self.assertTrue(expected.startswith("PEBBLE_E2E_OK:run42:")); self.assertIn("send_message", prompt)
    def test_make_screen_task_is_deterministic_and_short(self) -> None:
        prompt, expected = rr.make_screen_task("run88"); self.assertNotIn(expected, prompt); self.assertLess(len(prompt), 80); self.assertIn("RUN_E2E_SCREEN", prompt); self.assertIn("Calculator", rr.SCREEN_BOT_INSTRUCTIONS)
        self.assertIn("calc_proof_<TAG>.png", rr.SCREEN_BOT_INSTRUCTIONS); self.assertTrue(expected.startswith("PEBBLE_E2E_OK:run88:"))
    def test_make_desktop_task_is_deterministic_and_uses_screen(self) -> None:
        prompt, expected = rr.make_desktop_task("run99"); self.assertNotIn(expected, prompt); self.assertLess(len(prompt), 80); self.assertIn("RUN_E2E_DESKTOP", prompt); self.assertIn("Calculator", rr.DESKTOP_BOT_INSTRUCTIONS)
        self.assertIn("calc_proof_<TAG>.png", rr.DESKTOP_BOT_INSTRUCTIONS); self.assertIn("agent-desktop", rr.DESKTOP_BOT_INSTRUCTIONS); self.assertIn("send_message", rr.DESKTOP_BOT_INSTRUCTIONS); self.assertTrue(expected.startswith("PEBBLE_E2E_OK:run99:"))
    def test_require_tools_rejects_empty_tools(self) -> None:
        with self.assertRaises(rr.RegressionError):
            rr.verify_bot_binding_and_reply(bot={"harness": "opencode", "model": "m1"}, reply={"tools": []}, role="assistant", expected_harness="opencode", expected_model="m1", require_tools=True)
    def test_agent_desktop_node_helpers(self) -> None:
        node = {"ref_id": "@s123:e9", "role": "button", "native_id": {"kind": "ax_identifier", "value": "chat.composer.send"}}; refs: list[dict] = []; rr.extract_refs_from_agent_desktop({"tree": [node]}, refs); self.assertEqual(len(refs), 1)
        self.assertEqual(rr.node_ref(refs[0]), "@s123:e9"); self.assertEqual(rr.node_identifier(refs[0]), "chat.composer.send")
    def test_load_env_file(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "e2e.env"; p.write_text('# comment\nPEBBLE_E2E_HARNESS="codex"\nPEBBLE_E2E_MODEL=gpt-5.4\n', encoding="utf-8"); got = rr.load_env_file(p); self.assertEqual(got["PEBBLE_E2E_HARNESS"], "codex")
            self.assertEqual(got["PEBBLE_E2E_MODEL"], "gpt-5.4")
    def test_parse_android_bounds(self) -> None: self.assertEqual(rr._parse_android_bounds("[100,200][300,400]"), (200, 300)); self.assertIsNone(rr._parse_android_bounds("bad"))
    def test_verify_bot_binding_checks_harness_and_model(self) -> None:
        res = rr.verify_bot_binding_and_reply(bot={"harness": "opencode", "model": "m1", "session": {"sessionId": "s1", "turnCount": 1}}, reply={"durationMs": 1234, "costUsd": 0.001, "tools": ["send_message"]}, role="assistant", expected_harness="opencode", expected_model="m1"); self.assertEqual(res["durationMs"], 1234)
        with self.assertRaises(rr.RegressionError):
            rr.verify_bot_binding_and_reply(bot={"harness": "codex", "model": "m1"}, reply={}, role="assistant", expected_harness="opencode", expected_model="m1")
    def test_build_remote_swap_script_quoting_and_rollback(self) -> None:
        hostile_app = '/Applications/Pebble "Test" \'v1\' $(touch /tmp/nope).app'; staging = '/Applications/.Pebble "Test" \'v1\' $(touch /tmp/nope).app.staging'; backup = '/Applications/.Pebble "Test" \'v1\' $(touch /tmp/nope).app.prev'
        script = rr.build_remote_swap_script(hostile_app, staging, backup); syntax = subprocess.run(["bash", "-n"], input=script, capture_output=True, text=True, check=False); self.assertEqual(syntax.returncode, 0, msg=syntax.stderr)
        self.assertIn("osascript -e 'on run argv' -e 'tell application (item 1 of argv) to quit' -e 'end run' -- \"$APP_PATH\"", script)
        with tempfile.TemporaryDirectory(prefix="pebble-swap-rollback-") as td:
            root = Path(td); fake_bin = root / "bin"; fake_bin.mkdir()
            for name in ("codesign", "osascript", "pgrep", "pkill", "open"):
                stub = fake_bin / name
                if name == "pgrep": stub.write_text("#!/usr/bin/env bash\nexit 1\n", encoding="utf-8")
                else: stub.write_text("#!/usr/bin/env bash\nexit 0\n", encoding="utf-8")
                os.chmod(stub, 0o755)
            app_dir = root / 'Pebble "Test" App.app'; app_dir.mkdir(); (app_dir / "marker.txt").write_text("original-app", encoding="utf-8"); missing_staging = root / ".Pebble.missing.staging"; backup_dir = root / ".Pebble.prev"
            rollback_script = rr.build_remote_swap_script(str(app_dir), str(missing_staging), str(backup_dir)); env = dict(os.environ); env["PATH"] = f"{fake_bin}:{env.get('PATH', '')}"
            proc = subprocess.run(["bash", "-s"], input=rollback_script, env=env, capture_output=True, text=True, check=False); self.assertNotEqual(proc.returncode, 0); self.assertTrue(app_dir.is_dir(), "original app must be restored after staging mv failure")
            self.assertEqual((app_dir / "marker.txt").read_text(encoding="utf-8"), "original-app"); self.assertFalse(backup_dir.exists(), "backup must be moved back into app_dir")
    def test_transport_path_classification_and_non_tailscale_status(self) -> None:
        self.assertTrue(rr.is_tailscale_addr("https://mac-mini.tailnet.ts.net"))
        self.assertTrue(rr.is_tailscale_addr("http://100.119.227.117:3789"))
        self.assertFalse(rr.is_tailscale_addr("http://192.168.31.86:3789"))
        self.assertEqual(rr.classify_transport_path("tailcat://connect/tc123?port=3789"), "pebble_mesh")
        self.assertEqual(rr.classify_transport_path("http://100.64.1.2:3789"), "tailscale")
        self.assertEqual(rr.classify_transport_path("http://192.168.31.86:3789"), "lan_direct")
        self.assertEqual(rr.classify_transport_path("http://127.0.0.1:3789"), "loopback")
        self.assertTrue(rr.evaluate_non_tailscale_status("tailscale", reason="only tailscale active").startswith("unavailable ("))
        self.assertEqual(rr.evaluate_non_tailscale_status("tailscale", non_tailscale_link="tailcat://connect/tc1"), "available (pebble_mesh)")
        self.assertEqual(rr.evaluate_non_tailscale_status("pebble_mesh"), "not_applicable")
        md = rr.render_markdown_report({"runId": "r1", "timestamp": "t", "remoteLabel": "h", "transportPath": "tailscale", "nonTailscale": "unavailable (only tailscale active)", "serverVersion": "1", "protocolVersion": 1, "harness": "opencode", "model": "m", "botId": "e2e-reg-1", "botCleanedUp": True, "grandTotalSec": 1.0, "passed": True, "globalTimings": {}, "platforms": []})
        self.assertIn("non_tailscale: unavailable (only tailscale active)", md)
if __name__ == "__main__": unittest.main()
