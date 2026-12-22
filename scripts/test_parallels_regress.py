#!/usr/bin/env python3
from __future__ import annotations
import json; import subprocess; import sys; import tempfile; import unittest; from pathlib import Path; SCRIPTS_DIR = Path(__file__).resolve().parent; sys.path.insert(0, str(SCRIPTS_DIR)); import parallels_regress as pr
SAMPLE_PRL_LIST = """UUID                                    STATUS       IP_ADDR         NAME
{849db091-41e5-4c26-adac-619616a67d9f}  suspended    -               Windows 11
{11111111-2222-3333-4444-555555555555}  stopped      -               Pebble Linux
"""
SAMPLE_WIN_INFO = """INFO
ID: {849db091-41e5-4c26-adac-619616a67d9f}
Name: Windows 11
State: suspended
OS: win-11
BIOS type: efi-arm64
Hardware:
  cpu cpus=4 auto=on VT-x accl=high mode=64 type=arm
  net0 (+) type=shared mac=001C42FA9C70 card=virtio
"""
SAMPLE_LIN_INFO = """INFO
ID: {11111111-2222-3333-4444-555555555555}
Name: Pebble Linux
State: stopped
OS: debian
BIOS type: efi-arm64
Hardware:
  cpu cpus=4 auto=on mode=64 type=arm
  net0 (+) type=shared mac=001C42AABBCC card=virtio
"""
class FakeRunner(pr.PrlRunner):
    def __init__(self, responses: dict[tuple[str, ...], tuple[int, str, str]] | None = None) -> None: self.calls: list[list[str]] = []; self.responses = responses or {}
    def run(self, cmd: list[str], *, cwd: Path | None = None, env: dict[str, str] | None = None, check: bool = True, timeout: int | None = None) -> subprocess.CompletedProcess[str]:
        self.calls.append(list(cmd)); key = tuple(cmd)
        if key in self.responses: rc, out, err = self.responses[key]
        elif cmd[:3] == ["prlctl", "list", "-a"]: rc, out, err = 0, SAMPLE_PRL_LIST, ""
        elif cmd[:3] == ["prlctl", "list", "--info"]:
            if "849db091" in cmd[3] or cmd[3] == "Windows 11": rc, out, err = 0, SAMPLE_WIN_INFO, ""
            else: rc, out, err = 0, SAMPLE_LIN_INFO, ""
        elif cmd[:2] == ["prlctl", "status"]:
            if "849db091" in cmd[2]: rc, out, err = 0, f"VM {cmd[2]} exist suspended\n", ""
            else: rc, out, err = 0, f"VM {cmd[2]} exist stopped\n", ""
        elif cmd[:2] == ["git", "-C"]: rc, out, err = 0, "abc1234\n", ""
        else: rc, out, err = 0, "", ""
        if check and rc != 0: raise subprocess.CalledProcessError(rc, cmd, output=out, stderr=err)
        return subprocess.CompletedProcess(cmd, rc, out, err)
class ParallelsRegressTests(unittest.TestCase):
    def test_parse_prlctl_list_and_info(self) -> None:
        rows = pr.parse_prlctl_list(SAMPLE_PRL_LIST); self.assertEqual(len(rows), 2); self.assertEqual(rows[0]["name"], "Windows 11"); self.assertEqual(rows[0]["status"], "suspended"); self.assertEqual(rows[1]["name"], "Pebble Linux")
        win = pr.parse_prlctl_info(SAMPLE_WIN_INFO); self.assertEqual(win.os_family, "windows"); self.assertEqual(win.arch, "arm64"); self.assertEqual(win.status, "suspended"); self.assertEqual(win.mac_addr, "001c42fa9c70")
        lin = pr.parse_prlctl_info(SAMPLE_LIN_INFO); self.assertEqual(lin.os_family, "linux"); self.assertEqual(lin.arch, "arm64"); self.assertEqual(lin.status, "stopped")
    def test_parse_dhcp_lease_ip(self) -> None: leases = '10.211.55.7="1796200000,1800,001c42aabbcc,01001c42aabbcc"\n'; self.assertEqual(pr.parse_dhcp_lease_ip(leases, "00:1C:42:AA:BB:CC"), "10.211.55.7"); self.assertEqual(pr.parse_dhcp_lease_ip(leases, "deadbeef"), "")
    def test_host_path_mappings(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            home = Path(td).resolve(); sub = home / "Library" / "Caches" / "Pebble" / "stage"; sub.mkdir(parents=True); self.assertEqual(pr.host_path_to_windows_unc(sub, home_dir=home), r"\\Mac\Home\Library\Caches\Pebble\stage")
            self.assertEqual(pr.host_path_to_linux_psf(sub, home_dir=home), "/media/psf/Home/Library/Caches/Pebble/stage")
            with self.assertRaises(ValueError):
                pr.host_path_to_windows_unc(Path("/tmp"), home_dir=home)
    def test_vm_lifecycle_restores_suspended_even_on_exception(self) -> None:
        runner = FakeRunner(); vm = pr.parse_prlctl_info(SAMPLE_WIN_INFO); cleaned = []; lifecycle = pr.ParallelsVMLifecycle(runner, vm); lifecycle.guest_cleanup_fn = lambda: cleaned.append("ok")
        with self.assertRaises(RuntimeError):
            with lifecycle:
                raise RuntimeError("simulated test failure")
        self.assertEqual(cleaned, ["ok"]); self.assertEqual(lifecycle.initial_state, "suspended"); self.assertEqual(lifecycle.final_state, "suspended"); self.assertIn(["prlctl", "resume", vm.uuid], runner.calls)
        self.assertIn(["prlctl", "suspend", vm.uuid], runner.calls)
    def test_vm_lifecycle_respects_running_and_suspend_on_exit(self) -> None:
        vm = pr.VMInfo(uuid="{run}", name="Active Win", status="running", os_family="windows"); runner = FakeRunner({("prlctl", "status", "{run}"): (0, "VM {run} exist running\n", "")})
        with pr.ParallelsVMLifecycle(runner, vm, suspend_on_exit=True) as lc:
            pass
        self.assertEqual(lc.initial_state, "running"); self.assertEqual(lc.final_state, "running"); self.assertNotIn(["prlctl", "suspend", "{run}"], runner.calls); self.assertNotIn(["prlctl", "stop", "{run}"], runner.calls)
        stopped_vm = pr.parse_prlctl_info(SAMPLE_LIN_INFO); runner2 = FakeRunner()
        with pr.ParallelsVMLifecycle(runner2, stopped_vm, suspend_on_exit=True) as lc2:
            pass
        self.assertEqual(lc2.initial_state, "stopped"); self.assertEqual(lc2.final_state, "suspended"); self.assertIn(["prlctl", "start", stopped_vm.uuid], runner2.calls); self.assertIn(["prlctl", "suspend", stopped_vm.uuid], runner2.calls)
    def test_generated_guest_scripts_forbid_port_3789(self) -> None:
        win_ps1 = pr.build_windows_guest_script("deadbeef", list(pr.DEFAULT_PACKAGES)); self.assertIn("3789", win_ps1); self.assertIn("pebble-win-regress-deadbeef", win_ps1); self.assertIn("Start-InteractiveHidden", win_ps1)
        self.assertIn("[int]$CdpPort = 0", win_ps1)
        lin_sh = pr.build_linux_guest_script("deadbeef", list(pr.DEFAULT_PACKAGES), "pebble"); self.assertIn("3789", lin_sh); self.assertIn("pebble-linux-regress-deadbeef", lin_sh); self.assertIn('"mode": "virtual"', lin_sh)
    def test_windows_guest_script_webview2_cdp_and_sse_probe(self) -> None:
        win_ps1 = pr.build_windows_guest_script("cafebabe", list(pr.DEFAULT_PACKAGES), webview2_cdp_port=9222)
        self.assertIn("[int]$CdpPort = 9222", win_ps1)
        self.assertIn("PEBBLE_WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", win_ps1)
        self.assertIn("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", win_ps1)
        self.assertIn("PEBBLE_WEBVIEW2_USER_DATA_FOLDER", win_ps1)
        self.assertIn("WEBVIEW2_USER_DATA_FOLDER", win_ps1)
        self.assertIn("--remote-debugging-port=$CdpPort", win_ps1)
        self.assertIn("/json/version", win_ps1)
        self.assertIn("/api/events", win_ps1)
        self.assertIn("text/event-stream", win_ps1)
        self.assertIn("-LogonType Interactive", win_ps1)
        self.assertIn("No active interactive Windows console user found", win_ps1)
        self.assertIn("session=$($proc.SessionId)", win_ps1)
        self.assertIn("stderr=$errTxt", win_ps1)
        self.assertEqual(win_ps1.count("-WindowStyle Hidden -RedirectStandardOutput"), 2)
    def test_windows_guest_script_fixed_bin_firewall_and_mesh_disabled(self) -> None:
        win_ps1 = pr.build_windows_guest_script("0123abcd", list(pr.DEFAULT_PACKAGES))
        self.assertIn(r'$BinDir = "C:\ProgramData\pebble-win-regress\bin"', win_ps1)
        self.assertIn("Pebble-Win-Regress-Bin", win_ps1)
        self.assertIn("netsh advfirewall firewall add rule", win_ps1)
        self.assertIn("profile=private", win_ps1)
        self.assertIn("Ensure-RegressFirewallRule", win_ps1)
        self.assertGreaterEqual(win_ps1.count("mesh = @{ enabled = $false }"), 2)
    def test_dry_run_and_gallery_generation(self) -> None:
        runner = FakeRunner()
        with tempfile.TemporaryDirectory() as td:
            out_dir = Path(td) / "out"; gallery = Path(td) / "gallery.md"; rc = pr.main(["--targets", "windows,linux", "--dry-run", "--out", str(out_dir), "--gallery", str(gallery)], runner=runner); self.assertEqual(rc, 0)
            data = json.loads((out_dir / "parallels_regression_results.json").read_text(encoding="utf-8")); self.assertEqual([t["target"] for t in data["targets"]], ["windows", "linux"]); md = gallery.read_text(encoding="utf-8")
            self.assertIn("Windows 11", md); self.assertIn("Pebble Linux", md)
            for c in runner.calls: self.assertNotIn(c[1] if len(c) > 1 else "", ("resume", "start", "suspend", "stop"))
if __name__ == "__main__": unittest.main()
