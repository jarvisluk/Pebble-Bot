#!/usr/bin/env python3

from __future__ import annotations

import argparse
import datetime as dt
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import uuid
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parent.parent
DEFAULT_PACKAGES = (
    "internal/harness",
    "internal/update",
    "internal/desktop",
    "internal/desktophost",
    "internal/config",
    "internal/state",
    "internal/cli",
    "cmd/bot-hub-desktop",
)
VALID_TARGETS = ("windows", "linux")
VALID_CHECKS = ("tests", "server", "desktop", "wails")
DEFAULT_WINDOWS_VM = "Windows 11"
DEFAULT_LINUX_VM = "Pebble Linux"
DEFAULT_LINUX_USER = "pebble"
DEFAULT_LINUX_SSH_KEY = Path.home() / ".ssh" / "pebble_parallels_linux_ed25519"
FORBIDDEN_PORT = 3789


@dataclass
class VMInfo:
    uuid: str
    name: str
    status: str
    os_family: str
    arch: str = "arm64"
    ip_addr: str = ""
    mac_addr: str = ""
    guest_tools: str = ""


@dataclass
class CheckResult:
    name: str
    status: str
    detail: str = ""
    artifacts: list[tuple[str, str]] = field(default_factory=list)


@dataclass
class TargetReport:
    target: str
    vm_name: str
    vm_uuid: str
    arch: str
    initial_state: str
    final_state: str = ""
    status: str = "passed"
    checks: list[CheckResult] = field(default_factory=list)
    error: str = ""


def load_go_build_tags(repo_root: Path = REPO_ROOT) -> list[str]:
    tags_file = repo_root / "scripts" / "go-build-tags.txt"
    if not tags_file.is_file():
        return []
    tags: list[str] = []
    for raw in tags_file.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if line and not line.startswith("#"):
            tags.append(line)
    return tags


def append_tag(tags: list[str], extra: str) -> list[str]:
    if extra and extra not in tags:
        return [*tags, extra]
    return list(tags)


def host_path_to_windows_unc(host_path: Path, home_dir: Path | None = None) -> str:
    home = (home_dir or Path.home()).resolve()
    resolved = host_path.resolve()
    try:
        rel = resolved.relative_to(home)
    except ValueError as exc:
        raise ValueError(
            f"path {resolved} must be inside host home {home} to map to \\\\Mac\\Home"
        ) from exc
    return "\\\\Mac\\Home\\" + str(rel).replace("/", "\\")


def host_path_to_linux_psf(host_path: Path, home_dir: Path | None = None) -> str:
    home = (home_dir or Path.home()).resolve()
    resolved = host_path.resolve()
    try:
        rel = resolved.relative_to(home)
    except ValueError as exc:
        raise ValueError(
            f"path {resolved} must be inside host home {home} to map to /media/psf/Home"
        ) from exc
    return "/media/psf/Home/" + rel.as_posix()


def classify_os_family(os_str: str, name: str = "") -> str:
    low = (os_str or "").lower()
    nlow = (name or "").lower()
    if low.startswith("win") or "windows" in nlow:
        return "windows"
    if any(
        k in low
        for k in ("debian", "ubuntu", "linux", "fedora", "rhel", "centos", "mint", "kali", "suse")
    ) or any(k in nlow for k in ("linux", "ubuntu", "debian", "fedora")):
        return "linux"
    return "other"


def parse_prlctl_list(output: str) -> list[dict[str, str]]:
    vms: list[dict[str, str]] = []
    for line in output.splitlines():
        line = line.strip()
        if not line or line.startswith("UUID"):
            continue
        m = re.match(r"^(\{[^}]+\})\s+(\S+)\s+(\S+)\s+(.+)$", line)
        if not m:
            continue
        vms.append(
            {
                "uuid": m.group(1),
                "status": m.group(2).lower(),
                "ip_addr": "" if m.group(3) == "-" else m.group(3),
                "name": m.group(4).strip(),
            }
        )
    return vms


def parse_prlctl_info(output: str, fallback: dict[str, str] | None = None) -> VMInfo:
    fb = fallback or {}
    vm_uuid = fb.get("uuid", "")
    name = fb.get("name", "")
    status = fb.get("status", "unknown")
    os_str = ""
    arch = "arm64"
    ip_addr = fb.get("ip_addr", "")
    mac_addr = ""
    guest_tools = ""

    for raw in output.splitlines():
        line = raw.strip()
        if line.startswith("ID: "):
            vm_uuid = line.split(": ", 1)[1].strip()
        elif line.startswith("Name: "):
            name = line.split(": ", 1)[1].strip()
        elif line.startswith("State: "):
            status = line.split(": ", 1)[1].strip().lower()
        elif line.startswith("OS: "):
            os_str = line.split(": ", 1)[1].strip()
        elif line.startswith("GuestTools: "):
            guest_tools = line.split(": ", 1)[1].strip()
        elif line.startswith("cpu ") or " type=arm" in line or " type=x86" in line:
            if "type=arm" in line:
                arch = "arm64"
            elif "type=x86" in line or "type=x64" in line:
                arch = "amd64"
        elif line.startswith("BIOS type:"):
            if "arm64" in line:
                arch = "arm64"
            elif "efi64" in line or "x86" in line:
                arch = "amd64"
        elif line.startswith("net0 ") and "mac=" in line:
            m = re.search(r"mac=([0-9A-Fa-f]+)", line)
            if m:
                mac_addr = m.group(1).lower()
        elif line.startswith("IP Addresses:"):
            ips = line.split(":", 1)[1].strip()
            for tok in ips.split():
                ip_part = tok.split("/")[0]
                if re.match(r"^\d+\.\d+\.\d+\.\d+$", ip_part):
                    ip_addr = ip_part
                    break

    return VMInfo(
        uuid=vm_uuid,
        name=name,
        status=status,
        os_family=classify_os_family(os_str, name),
        arch=arch,
        ip_addr=ip_addr,
        mac_addr=mac_addr,
        guest_tools=guest_tools,
    )


def parse_dhcp_lease_ip(leases_text: str, mac_addr: str) -> str:
    if not mac_addr:
        return ""
    norm = mac_addr.replace(":", "").replace("-", "").lower()
    for line in leases_text.splitlines():
        if norm in line.lower():
            m = re.match(r"^(\d+\.\d+\.\d+\.\d+)=", line.strip())
            if m:
                return m.group(1)
    return ""


def parse_prlctl_status(output: str) -> str:
    tokens = output.strip().split()
    return tokens[-1].lower() if tokens else "unknown"


class PrlRunner:
    def run(
        self,
        cmd: list[str],
        *,
        cwd: Path | None = None,
        env: dict[str, str] | None = None,
        check: bool = True,
        timeout: int | None = None,
    ) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            cmd,
            cwd=str(cwd) if cwd else None,
            env=env,
            text=True,
            capture_output=True,
            check=check,
            timeout=timeout,
        )


def discover_vm(
    runner: PrlRunner,
    target: str,
    explicit: str = "",
) -> VMInfo | None:
    if explicit:
        res = runner.run(["prlctl", "list", "--info", explicit], check=False)
        if res.returncode != 0:
            return None
        return parse_prlctl_info(res.stdout)

    listing = runner.run(["prlctl", "list", "-a"], check=True).stdout
    entries = parse_prlctl_list(listing)
    preferred_name = DEFAULT_WINDOWS_VM if target == "windows" else DEFAULT_LINUX_VM
    candidates: list[VMInfo] = []
    for ent in entries:
        info_res = runner.run(["prlctl", "list", "--info", ent["uuid"]], check=False)
        if info_res.returncode != 0:
            continue
        info = parse_prlctl_info(info_res.stdout, fallback=ent)
        if info.os_family == target:
            candidates.append(info)
    for c in candidates:
        if c.name == preferred_name:
            return c
    return candidates[0] if candidates else None


class ParallelsVMLifecycle:
    def __init__(
        self,
        runner: PrlRunner,
        vm: VMInfo,
        *,
        suspend_on_exit: bool = False,
        dry_run: bool = False,
    ) -> None:
        self.runner = runner
        self.vm = vm
        self.suspend_on_exit = suspend_on_exit
        self.dry_run = dry_run
        self.initial_state: str = vm.status
        self.final_state: str = vm.status
        self.guest_cleanup_fn: Any = None

    def __enter__(self) -> ParallelsVMLifecycle:
        if self.dry_run:
            return self
        st_res = self.runner.run(["prlctl", "status", self.vm.uuid], check=True)
        self.initial_state = parse_prlctl_status(st_res.stdout)
        if self.initial_state in ("suspended", "paused"):
            self.runner.run(["prlctl", "resume", self.vm.uuid], check=True, timeout=120)
        elif self.initial_state == "stopped":
            self.runner.run(["prlctl", "start", self.vm.uuid], check=True, timeout=120)
        elif self.initial_state != "running":
            raise RuntimeError(f"unsupported VM state for {self.vm.name}: {self.initial_state}")
        return self

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        if self.dry_run:
            self.final_state = self.initial_state
            return
        if self.guest_cleanup_fn is not None:
            try:
                self.guest_cleanup_fn()
            except Exception as err:  # noqa: BLE001
                print(f"[warn] guest cleanup on {self.vm.name} raised: {err}", file=sys.stderr)

        try:
            if self.initial_state == "suspended" or (
                self.suspend_on_exit and self.initial_state != "running"
            ):
                self.runner.run(["prlctl", "suspend", self.vm.uuid], check=True, timeout=180)
                self.final_state = "suspended"
            elif self.initial_state == "stopped":
                self.runner.run(["prlctl", "stop", self.vm.uuid], check=True, timeout=180)
                self.final_state = "stopped"
            elif self.initial_state == "paused":
                self.runner.run(["prlctl", "pause", self.vm.uuid], check=True, timeout=120)
                self.final_state = "paused"
            else:
                self.final_state = "running"
        except Exception as err:  # noqa: BLE001
            self.final_state = f"restore-failed ({err})"
            print(
                f"[error] failed to restore VM {self.vm.name} to {self.initial_state}: {err}",
                file=sys.stderr,
            )


def cross_compile_target(
    runner: PrlRunner,
    *,
    target_os: str,
    target_arch: str,
    stage_dir: Path,
    checks: set[str],
    packages: list[str],
    repo_root: Path = REPO_ROOT,
) -> Path:
    out_dir = stage_dir / f"{target_os}-{target_arch}"
    out_dir.mkdir(parents=True, exist_ok=True)
    base_tags = load_go_build_tags(repo_root)
    ext = ".exe" if target_os == "windows" else ""

    env = dict(os.environ)
    env["CGO_ENABLED"] = "0"
    env["GOOS"] = target_os
    env["GOARCH"] = target_arch

    def tag_flag(tags: list[str]) -> list[str]:
        return [f"-tags={','.join(tags)}"] if tags else []

    if checks & {"tests", "server", "desktop"}:
        cmd = ["go", "build", "-trimpath", *tag_flag(base_tags), "-o", str(out_dir / f"pebble{ext}"), "./cmd/pebble"]
        runner.run(cmd, cwd=repo_root, env=env, check=True, timeout=300)

    if checks & {"tests", "wails"}:
        wails_tags = append_tag(base_tags, "purego") if target_os == "linux" else base_tags
        wails_ldflags = ["-ldflags=-H=windowsgui"] if target_os == "windows" else []
        cmd = [
            "go",
            "build",
            "-trimpath",
            *tag_flag(wails_tags),
            *wails_ldflags,
            "-o",
            str(out_dir / f"bot-hub-desktop{ext}"),
            "./cmd/bot-hub-desktop",
        ]
        runner.run(cmd, cwd=repo_root, env=env, check=True, timeout=300)

    if "tests" in checks:
        for pkg in packages:
            pkg_tags = append_tag(base_tags, "purego") if (target_os == "linux" and pkg == "cmd/bot-hub-desktop") else base_tags
            test_name = pkg.replace("/", "_") + f".test{ext}"
            cmd = [
                "go",
                "test",
                *tag_flag(pkg_tags),
                "-c",
                "-o",
                str(out_dir / test_name),
                f"./{pkg}",
            ]
            runner.run(cmd, cwd=repo_root, env=env, check=True, timeout=300)

    return out_dir


def build_windows_guest_script(run_id: str, packages: list[str]) -> str:
    test_entries = []
    for pkg in packages:
        bin_name = pkg.replace("/", "_") + ".test.exe"
        if pkg == "internal/harness":
            args = '@("-test.v", "-test.run", "TestKillProcessGroupKillsDescendantsCrossPlatform|TestTerminateProcessGroupCrossPlatform|TestBinaryCandidateNamesAndExtraDirLookup|TestProcPool")'
        elif pkg == "internal/cli":
            args = '@("-test.v", "-test.skip", "TestDocsAndToolSurfaceConsistency")'
        else:
            args = '@("-test.v")'
        test_entries.append(f'        @{{ Bin = "{bin_name}"; Args = {args} }}')
    tests_array = ",\n".join(test_entries)

    return f'''param(
    [Parameter(Mandatory=$true)][string]$SrcDir,
    [Parameter(Mandatory=$true)][string]$OutDir,
    [ValidateSet("tests","server_desktop","wails_setup","wails_local","cleanup")]
    [string]$Mode = "tests"
)

$ErrorActionPreference = "Stop"
$WorkDir = "C:\\ProgramData\\pebble-win-regress-{run_id}"
$TaskPrefix = "PebbleRegress_{run_id}"

function Get-ConsoleUser {{
    try {{
        $cs = Get-CimInstance -ClassName Win32_ComputerSystem -ErrorAction Stop
        if ($cs.UserName) {{ return $cs.UserName }}
    }} catch {{}}
    try {{
        foreach ($ln in @(quser 2>$null) | Select-Object -Skip 1) {{
            if ($ln -match '^\\s*>?(\\S+)\\s+console\\s+\\d+\\s+Active') {{ return $Matches[1] }}
        }}
    }} catch {{}}
    return ""
}}

function Get-FreeLoopbackPort {{
    for ($i = 0; $i -lt 20; $i++) {{
        $l = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, 0)
        $l.Start()
        $p = $l.LocalEndpoint.Port
        $l.Stop()
        if ($p -ne {FORBIDDEN_PORT}) {{ return $p }}
    }}
    throw "Could not allocate non-3789 loopback port"
}}

function Start-InteractiveHidden([string]$TaskName, [string]$Exe, [string]$Arguments, [string]$WorkDirectory, [hashtable]$EnvVars) {{
    $user = Get-ConsoleUser
    if (-not $user) {{ throw "No active interactive Windows console user found" }}
    $psLauncher = Join-Path $WorkDirectory "$TaskName.ps1"
    $lines = @('$ErrorActionPreference = "Stop"')
    foreach ($k in $EnvVars.Keys) {{
        $val = $EnvVars[$k].Replace("'", "''")
        $lines += "`$env:$k = '$val'"
    }}
    $outPath = Join-Path $WorkDirectory "$TaskName.out.log"
    $errPath = Join-Path $WorkDirectory "$TaskName.err.log"
    $exeEsc = $Exe.Replace("'", "''")
    $wdEsc = $WorkDirectory.Replace("'", "''")
    $outEsc = $outPath.Replace("'", "''")
    $errEsc = $errPath.Replace("'", "''")
    if ($Arguments) {{
        $argEsc = $Arguments.Replace("'", "''")
        $lines += "Start-Process -FilePath '$exeEsc' -ArgumentList '$argEsc' -WorkingDirectory '$wdEsc' -WindowStyle Hidden -RedirectStandardOutput '$outEsc' -RedirectStandardError '$errEsc'"
    }} else {{
        $lines += "Start-Process -FilePath '$exeEsc' -WorkingDirectory '$wdEsc' -RedirectStandardOutput '$outEsc' -RedirectStandardError '$errEsc'"
    }}
    [System.IO.File]::WriteAllText($psLauncher, ($lines -join "`r`n") + "`r`n", [System.Text.UTF8Encoding]::new($false))

    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    $action = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$psLauncher`"" -WorkingDirectory $WorkDirectory
    $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit (New-TimeSpan -Minutes 5)
    Register-ScheduledTask -TaskName $TaskName -Action $action -Principal $principal -Settings $settings -Force | Out-Null
    Start-ScheduledTask -TaskName $TaskName
}}

if ($Mode -eq "cleanup") {{
    foreach ($suffix in @("Server","WailsSetup","WailsLocal")) {{
        $tn = "${{TaskPrefix}}_$suffix"
        Stop-ScheduledTask -TaskName $tn -ErrorAction SilentlyContinue
        Unregister-ScheduledTask -TaskName $tn -Confirm:$false -ErrorAction SilentlyContinue
    }}
    Get-Process -Name "bot-hub-desktop","pebble" -ErrorAction SilentlyContinue | ForEach-Object {{
        try {{
            if ($_.Path -and $_.Path.StartsWith($WorkDir, [System.StringComparison]::OrdinalIgnoreCase)) {{
                Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue
            }}
        }} catch {{
            Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue
        }}
    }}
    Start-Sleep -Milliseconds 500
    if (Test-Path $WorkDir) {{ Remove-Item -Path $WorkDir -Recurse -Force -ErrorAction SilentlyContinue }}
    Write-Output "CLEANUP_OK"
    exit 0
}}

New-Item -ItemType Directory -Force -Path $WorkDir | Out-Null
& icacls $WorkDir /grant "Users:(OI)(CI)F" /T /Q | Out-Null

if ($Mode -eq "tests") {{
    Copy-Item -Path (Join-Path $SrcDir "*.exe") -Destination $WorkDir -Force
    & icacls $WorkDir /grant "Users:(OI)(CI)F" /T /Q | Out-Null

    $v1 = (& (Join-Path $WorkDir "pebble.exe") version --json 2>&1 | Out-String).Trim()
    Write-Output "PEBBLE_VERSION=$v1"
    $v2 = (& (Join-Path $WorkDir "bot-hub-desktop.exe") version --json 2>&1 | Out-String).Trim()
    Write-Output "WAILS_VERSION=$v2"

    $tests = @(
{tests_array}
    )
    $failed = 0
    foreach ($t in $tests) {{
        $exe = Join-Path $WorkDir $t.Bin
        if (-not (Test-Path $exe)) {{ continue }}
        $outF = Join-Path $WorkDir "$($t.Bin).out.txt"
        $errF = Join-Path $WorkDir "$($t.Bin).err.txt"
        $p = Start-Process -FilePath $exe -ArgumentList $t.Args -NoNewWindow -Wait -PassThru -RedirectStandardOutput $outF -RedirectStandardError $errF
        if ($p.ExitCode -eq 0) {{
            Write-Output "TEST_PASS $($t.Bin)"
        }} else {{
            $failed++
            Write-Output "TEST_FAIL $($t.Bin) exit=$($p.ExitCode)"
            $txt = Get-Content -Raw $outF -ErrorAction SilentlyContinue
            if ($txt) {{ Write-Output $txt.Substring(0, [Math]::Min(3000, $txt.Length)) }}
            $errTxt = Get-Content -Raw $errF -ErrorAction SilentlyContinue
            if ($errTxt) {{ Write-Output "STDERR: $errTxt" }}
        }}
    }}
    if ($failed -gt 0) {{ exit 1 }}
    exit 0
}}

if ($Mode -eq "server_desktop") {{
    $pebbleExe = Join-Path $WorkDir "pebble.exe"
    if (-not (Test-Path $pebbleExe)) {{ Copy-Item -Path (Join-Path $SrcDir "pebble.exe") -Destination $pebbleExe -Force }}
    $srvDir = Join-Path $WorkDir "srv-data"
    $cfgDir = Join-Path $srvDir "config"
    $wsDir = Join-Path $srvDir "workspaces\\assistant"
    New-Item -ItemType Directory -Force -Path $cfgDir,$wsDir | Out-Null

    $port = Get-FreeLoopbackPort
    $tok = "win_tok_" + [Guid]::NewGuid().ToString("N").Substring(0, 12)
    $cfg = @{{
        http = @{{ host = "127.0.0.1"; port = $port; apiToken = $tok }}
        bots = @(@{{ id = "assistant"; name = "Assistant"; harness = "opencode"; workspace = $wsDir }})
    }} | ConvertTo-Json -Depth 5
    $cfgPath = Join-Path $cfgDir "bots.json"
    [System.IO.File]::WriteAllText($cfgPath, $cfg, [System.Text.UTF8Encoding]::new($false))
    & icacls $srvDir /grant "Users:(OI)(CI)F" /T /Q | Out-Null

    $tn = "${{TaskPrefix}}_Server"
    Start-InteractiveHidden -TaskName $tn -Exe $pebbleExe -Arguments "serve -config `"$cfgPath`"" -WorkDirectory $srvDir -EnvVars @{{}}

    try {{
        $base = "http://127.0.0.1:$port"
        $headers = @{{ Authorization = "Bearer $tok" }}
        $meta = $null
        for ($i = 0; $i -lt 40; $i++) {{
            Start-Sleep -Milliseconds 250
            try {{
                $meta = Invoke-RestMethod -Uri "$base/api/meta" -Headers $headers -TimeoutSec 2
                break
            }} catch {{}}
        }}
        if (-not $meta) {{
            $errLog = Get-Content -Raw (Join-Path $srvDir "$tn.err.log") -ErrorAction SilentlyContinue
            throw "pebble.exe serve did not become ready on $base. stderr=$errLog"
        }}
        Write-Output "SERVER_OK port=$port version=$($meta.version)"
        $html = (Invoke-WebRequest -Uri "$base/" -UseBasicParsing -TimeoutSec 5).Content
        if ($html -notmatch "<html") {{ throw "Web UI missing HTML" }}
        Write-Output "WEBUI_OK bytes=$($html.Length)"

        $dState = Invoke-RestMethod -Uri "$base/api/desktop/state" -Headers $headers -TimeoutSec 10
        Write-Output "DESKTOP_STATE=$($dState | ConvertTo-Json -Compress)"

        $frame = Invoke-RestMethod -Uri "$base/api/desktop/frame?maxDim=1280&quality=75" -Headers $headers -TimeoutSec 15
        if (-not $frame.jpegBase64 -or $frame.jpegBase64.Length -lt 1000) {{
            throw "desktop frame unexpectedly small"
        }}
        $frameOut = Join-Path $OutDir "windows_desktop_frame.jpg"
        [System.IO.File]::WriteAllBytes($frameOut, [System.Convert]::FromBase64String($frame.jpegBase64))
        Write-Output "DESKTOP_FRAME_OK backend=$($frame.backend) size=$($frame.imageWidth)x$($frame.imageHeight) logical=$($frame.logicalWidth)x$($frame.logicalHeight)"
    }} finally {{
        Stop-ScheduledTask -TaskName $tn -ErrorAction SilentlyContinue
        Unregister-ScheduledTask -TaskName $tn -Confirm:$false -ErrorAction SilentlyContinue
        Get-Process -Name "pebble" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
        Start-Sleep -Milliseconds 400
    }}
    exit 0
}}

if ($Mode -eq "wails_setup" -or $Mode -eq "wails_local") {{
    $desktopExe = Join-Path $WorkDir "bot-hub-desktop.exe"
    if (-not (Test-Path $desktopExe)) {{ Copy-Item -Path (Join-Path $SrcDir "bot-hub-desktop.exe") -Destination $desktopExe -Force }}
    Get-Process -Name "bot-hub-desktop" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 400

    $dataDir = Join-Path $WorkDir ("wails-" + $Mode)
    if (Test-Path $dataDir) {{ Remove-Item -Path $dataDir -Recurse -Force -ErrorAction SilentlyContinue }}
    New-Item -ItemType Directory -Force -Path $dataDir | Out-Null

    $tn = if ($Mode -eq "wails_setup") {{ "${{TaskPrefix}}_WailsSetup" }} else {{ "${{TaskPrefix}}_WailsLocal" }}
    if ($Mode -eq "wails_local") {{
        $port = Get-FreeLoopbackPort
        $cfgDir = Join-Path $dataDir "config"
        $wsDir = Join-Path $dataDir "workspaces\\assistant"
        New-Item -ItemType Directory -Force -Path $cfgDir,$wsDir | Out-Null
        $cfg = @{{
            http = @{{ host = "127.0.0.1"; port = $port }}
            bots = @(@{{ id = "assistant"; name = "Assistant"; harness = "opencode"; workspace = $wsDir }})
        }} | ConvertTo-Json -Depth 5
        [System.IO.File]::WriteAllText((Join-Path $cfgDir "bots.json"), $cfg, [System.Text.UTF8Encoding]::new($false))
        [System.IO.File]::WriteAllText((Join-Path $dataDir "desktop.json"), '{{"mode":"local"}}', [System.Text.UTF8Encoding]::new($false))
    }}
    & icacls $dataDir /grant "Users:(OI)(CI)F" /T /Q | Out-Null

    Start-InteractiveHidden -TaskName $tn -Exe $desktopExe -Arguments "" -WorkDirectory $dataDir -EnvVars @{{
        PEBBLE_DATA_DIR = $dataDir
        BOT_HUB_DATA_DIR = $dataDir
    }}
    Start-Sleep -Seconds 7
    $proc = Get-Process -Name "bot-hub-desktop" -ErrorAction SilentlyContinue | Select-Object -First 1
    $wv2 = @(Get-Process -Name "msedgewebview2" -ErrorAction SilentlyContinue).Count
    if (-not $proc) {{
        $errTxt = Get-Content -Raw (Join-Path $dataDir "$tn.err.log") -ErrorAction SilentlyContinue
        throw "bot-hub-desktop.exe exited early in $Mode. stderr=$errTxt"
    }}
    Write-Output "WAILS_OK mode=$Mode pid=$($proc.Id) session=$($proc.SessionId) webview2=$wv2"
    exit 0
}}
'''


def build_linux_guest_script(run_id: str, packages: list[str], vm_user: str) -> str:
    pkg_lines = []
    for pkg in packages:
        bin_name = pkg.replace("/", "_") + ".test"
        if pkg == "internal/cli":
            extra = "-test.skip TestDocsAndToolSurfaceConsistency"
        elif pkg == "internal/harness":
            extra = "-test.parallel 1"
        else:
            extra = ""
        pkg_lines.append(f'  run_one_test "{bin_name}" {extra}')
    tests_block = "\n".join(pkg_lines)

    template = r'''#!/usr/bin/env bash
set -euo pipefail
umask 022
export PATH="/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:${PATH:-}"

MODE="${1:-tests}"
SRC_DIR="${2:-}"
OUT_DIR="${3:-}"
WORK_DIR="/tmp/pebble-linux-regress-__RUN_ID__"
VM_USER="__VM_USER__"

pick_free_port() {
  python3 - <<'PY'
import socket
for _ in range(30):
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    if p != __FORBIDDEN_PORT__:
        print(p)
        raise SystemExit(0)
raise SystemExit("no free port")
PY
}

stop_test_procs() {
  pkill -f "$WORK_DIR/" 2>/dev/null || true
  sleep 0.3
  pkill -9 -f "$WORK_DIR/" 2>/dev/null || true
}

if [ "$MODE" = "cleanup" ]; then
  stop_test_procs
  rm -rf "$WORK_DIR"
  echo "CLEANUP_OK"
  exit 0
fi

mkdir -p "$WORK_DIR"
chmod 0777 "$WORK_DIR"

if [ "$MODE" = "tests" ]; then
  cp -f "$SRC_DIR"/* "$WORK_DIR/"
  chmod 0755 "$WORK_DIR"/*

  echo "PEBBLE_VERSION=$("$WORK_DIR/pebble" version --json)"
  echo "WAILS_VERSION=$("$WORK_DIR/bot-hub-desktop" version --json)"

  FAILED=0
  run_one_test() {
    local bin="$1"; shift
    [ -x "$WORK_DIR/$bin" ] || return 0
    if "$WORK_DIR/$bin" -test.v "$@" >"$WORK_DIR/${bin}.log" 2>&1; then
      echo "TEST_PASS $bin"
    else
      FAILED=$((FAILED + 1))
      echo "TEST_FAIL $bin"
      tail -n 60 "$WORK_DIR/${bin}.log" || true
    fi
  }
__TESTS_BLOCK__
  [ "$FAILED" -eq 0 ]
  exit 0
fi

if [ "$MODE" = "server_desktop" ]; then
  [ -x "$WORK_DIR/pebble" ] || { cp -f "$SRC_DIR/pebble" "$WORK_DIR/pebble"; chmod 0755 "$WORK_DIR/pebble"; }

  # 1. Native X11 desktop capture (DISPLAY=:0) + fallback_linux.go + agent-desktop
  NATIVE_DIR="$WORK_DIR/srv-native"
  mkdir -p "$NATIVE_DIR/config" "$NATIVE_DIR/workspaces/assistant"
  PORT_NATIVE="$(pick_free_port)"
  TOK_NATIVE="lin_nat_$(date +%s)"
  cat >"$NATIVE_DIR/config/bots.json" <<JSON
{
  "http": { "host": "127.0.0.1", "port": $PORT_NATIVE, "apiToken": "$TOK_NATIVE" },
  "bots": [{ "id": "assistant", "name": "Assistant", "harness": "opencode", "workspace": "$NATIVE_DIR/workspaces/assistant" }]
}
JSON
  XAUTH_FILE="/home/$VM_USER/.Xauthority"
  if [ ! -f "$XAUTH_FILE" ]; then
    XAUTH_FILE="$(find /var/run/lightdm /run/lightdm -maxdepth 3 -name 'authority' 2>/dev/null | head -n 1 || true)"
  fi

  DISPLAY=:0 XAUTHORITY="$XAUTH_FILE" "$WORK_DIR/pebble" serve -config "$NATIVE_DIR/config/bots.json" >"$NATIVE_DIR/server.log" 2>&1 &
  PID_N=$!
  trap 'kill "$PID_N" 2>/dev/null || true; wait "$PID_N" 2>/dev/null || true' EXIT

  python3 - "$PORT_NATIVE" "$TOK_NATIVE" "$OUT_DIR/linux_native_desktop_frame.jpg" <<'PY'
import base64, json, sys, time, urllib.request
port, tok, frame_out = sys.argv[1], sys.argv[2], sys.argv[3]
base = f"http://127.0.0.1:{port}"
hdrs = {"Authorization": f"Bearer {tok}"}

def get_json(path, timeout=15):
    req = urllib.request.Request(base + path, headers=hdrs)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read().decode("utf-8"))

meta = None
for _ in range(40):
    time.sleep(0.25)
    try:
        meta = get_json("/api/meta", timeout=2)
        break
    except Exception:
        pass
if not meta:
    raise SystemExit("native pebble serve failed to become ready")
print(f"SERVER_OK port={port} version={meta.get('version')}")

with urllib.request.urlopen(base + "/", timeout=5) as r:
    html = r.read().decode("utf-8", errors="ignore")
    assert "<html" in html.lower(), "embedded web UI missing HTML"
    print(f"WEBUI_OK bytes={len(html)}")

state = get_json("/api/desktop/state", timeout=10)
print("NATIVE_DESKTOP_STATE=" + json.dumps(state, separators=(",", ":")))
frame = get_json("/api/desktop/frame?maxDim=1280&quality=75", timeout=20)
b64 = frame.get("jpegBase64", "")
assert len(b64) > 500, f"native desktop frame unexpectedly small ({len(b64)})"
with open(frame_out, "wb") as f:
    f.write(base64.b64decode(b64))
print(f"NATIVE_FRAME_OK backend={frame.get('backend')} size={frame.get('imageWidth')}x{frame.get('imageHeight')}")
PY
  kill "$PID_N" 2>/dev/null || true
  wait "$PID_N" 2>/dev/null || true
  trap - EXIT

  # 2. Virtual headless Xvfb desktop capture (virtual_linux.go + fallback_linux.go)
  VIRT_DIR="$WORK_DIR/srv-virtual"
  mkdir -p "$VIRT_DIR/config" "$VIRT_DIR/workspaces/assistant"
  PORT_VIRT="$(pick_free_port)"
  TOK_VIRT="lin_vrt_$(date +%s)"
  cat >"$VIRT_DIR/config/bots.json" <<JSON
{
  "http": { "host": "127.0.0.1", "port": $PORT_VIRT, "apiToken": "$TOK_VIRT" },
  "desktop": { "mode": "virtual", "resolution": "1280x800" },
  "bots": [{ "id": "assistant", "name": "Assistant", "harness": "opencode", "workspace": "$VIRT_DIR/workspaces/assistant" }]
}
JSON
  env -u DISPLAY -u WAYLAND_DISPLAY -u XAUTHORITY "$WORK_DIR/pebble" serve -config "$VIRT_DIR/config/bots.json" >"$VIRT_DIR/server.log" 2>&1 &
  PID_V=$!
  trap 'kill "$PID_V" 2>/dev/null || true; wait "$PID_V" 2>/dev/null || true' EXIT

  python3 - "$PORT_VIRT" "$TOK_VIRT" "$OUT_DIR/linux_virtual_desktop_frame.jpg" <<'PY'
import base64, json, sys, time, urllib.request
port, tok, frame_out = sys.argv[1], sys.argv[2], sys.argv[3]
base = f"http://127.0.0.1:{port}"
hdrs = {"Authorization": f"Bearer {tok}"}

def req_json(method, path, body=None, timeout=20):
    data = json.dumps(body).encode("utf-8") if body is not None else None
    h = dict(hdrs)
    if data is not None:
        h["Content-Type"] = "application/json"
    req = urllib.request.Request(base + path, data=data, headers=h, method=method)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read().decode("utf-8"))

for _ in range(40):
    time.sleep(0.25)
    try:
        req_json("GET", "/api/meta", timeout=2)
        break
    except Exception:
        pass
else:
    raise SystemExit("virtual pebble serve failed to become ready")

state = req_json("GET", "/api/desktop/state", timeout=10)
print("VIRTUAL_DESKTOP_STATE=" + json.dumps(state, separators=(",", ":")))
st = state.get("status", {})
assert st.get("virtual") is True, f"expected virtual=true, got {st}"

frame = req_json("GET", "/api/desktop/frame?maxDim=1280&quality=75", timeout=25)
b64 = frame.get("jpegBase64", "")
assert len(b64) > 500, f"virtual desktop frame unexpectedly small ({len(b64)})"
with open(frame_out, "wb") as f:
    f.write(base64.b64decode(b64))
print(f"VIRTUAL_FRAME_OK backend={frame.get('backend')} size={frame.get('imageWidth')}x{frame.get('imageHeight')} logical={frame.get('logicalWidth')}x{frame.get('logicalHeight')}")
PY
  kill "$PID_V" 2>/dev/null || true
  wait "$PID_V" 2>/dev/null || true
  trap - EXIT
  chmod 0644 "$OUT_DIR"/*.jpg 2>/dev/null || true
  exit 0
fi

if [ "$MODE" = "wails_setup" ] || [ "$MODE" = "wails_local" ]; then
  [ -x "$WORK_DIR/bot-hub-desktop" ] || cp -f "$SRC_DIR/bot-hub-desktop" "$WORK_DIR/bot-hub-desktop"
  chmod 0755 "$WORK_DIR/bot-hub-desktop"
  pkill -f "$WORK_DIR/bot-hub-desktop" 2>/dev/null || true
  sleep 0.4

  DATA_DIR="$WORK_DIR/wails-$MODE"
  rm -rf "$DATA_DIR"
  mkdir -p "$DATA_DIR"
  if [ "$MODE" = "wails_local" ]; then
    PORT_W="$(pick_free_port)"
    mkdir -p "$DATA_DIR/config" "$DATA_DIR/workspaces/assistant"
    cat >"$DATA_DIR/config/bots.json" <<JSON
{
  "http": { "host": "127.0.0.1", "port": $PORT_W },
  "bots": [{ "id": "assistant", "name": "Assistant", "harness": "opencode", "workspace": "$DATA_DIR/workspaces/assistant" }]
}
JSON
    printf '{"mode":"local"}\n' >"$DATA_DIR/desktop.json"
  fi
  chown -R "$VM_USER:$VM_USER" "$DATA_DIR" 2>/dev/null || true

  UID_NUM="$(id -u "$VM_USER")"
  XAUTH_FILE="/home/$VM_USER/.Xauthority"
  if [ ! -f "$XAUTH_FILE" ]; then
    XAUTH_FILE="$(find /var/run/lightdm /run/lightdm -maxdepth 3 -name 'authority' 2>/dev/null | head -n 1 || true)"
  fi
  DBUS_SOCK="/run/user/$UID_NUM/bus"
  DBUS_ADDR=""
  [ -S "$DBUS_SOCK" ] && DBUS_ADDR="unix:path=$DBUS_SOCK"

  LAUNCH_CMD="export DISPLAY=:0 XAUTHORITY='$XAUTH_FILE' PEBBLE_DATA_DIR='$DATA_DIR' BOT_HUB_DATA_DIR='$DATA_DIR' WEBKIT_DISABLE_DMABUF_RENDERER=1;"
  [ -n "$DBUS_ADDR" ] && LAUNCH_CMD="$LAUNCH_CMD export DBUS_SESSION_BUS_ADDRESS='$DBUS_ADDR';"
  LAUNCH_CMD="$LAUNCH_CMD nohup '$WORK_DIR/bot-hub-desktop' >'$DATA_DIR/wails.log' 2>&1 </dev/null &"

  if [ "$(id -u)" -eq 0 ]; then
    su - "$VM_USER" -c "$LAUNCH_CMD"
  else
    bash -c "$LAUNCH_CMD"
  fi

  sleep 6
  PID_W="$(pgrep -f "$WORK_DIR/bot-hub-desktop" | head -n 1 || true)"
  if [ -z "$PID_W" ]; then
    echo "WAILS_LOG_BEGIN"
    cat "$DATA_DIR/wails.log" || true
    echo "WAILS_LOG_END"
    exit 1
  fi
  WIN_IDS="$(DISPLAY=:0 XAUTHORITY="$XAUTH_FILE" xdotool search --pid "$PID_W" 2>/dev/null | tr '\n' ',' || true)"
  SCROT_TMP="$WORK_DIR/linux_${MODE}_x11.png"
  SCROT_OUT="$OUT_DIR/linux_${MODE}_x11.png"
  DISPLAY=:0 XAUTHORITY="$XAUTH_FILE" scrot -o "$SCROT_TMP" 2>/dev/null || true
  if [ -f "$SCROT_TMP" ]; then
    cp -f "$SCROT_TMP" "$SCROT_OUT" 2>/dev/null || true
    chmod 0644 "$SCROT_OUT" 2>/dev/null || true
  fi
  echo "WAILS_OK mode=$MODE pid=$PID_W windows=$WIN_IDS"
  exit 0
fi
'''
    return (
        template.replace("__RUN_ID__", run_id)
        .replace("__VM_USER__", vm_user)
        .replace("__FORBIDDEN_PORT__", str(FORBIDDEN_PORT))
        .replace("__TESTS_BLOCK__", tests_block)
    )


def wait_prlctl_exec(runner: PrlRunner, vm: VMInfo, timeout_s: int = 60) -> bool:
    probe_cmd = ["prlctl", "exec", vm.uuid, "cmd", "/c", "echo READY"] if vm.os_family == "windows" else ["prlctl", "exec", vm.uuid, "true"]
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline:
        res = runner.run(probe_cmd, check=False, timeout=15)
        if res.returncode == 0:
            return True
        time.sleep(1.5)
    return False


def resolve_vm_ip(runner: PrlRunner, vm: VMInfo) -> str:
    if vm.ip_addr:
        return vm.ip_addr
    info_res = runner.run(["prlctl", "list", "--info", vm.uuid], check=False)
    if info_res.returncode == 0:
        parsed = parse_prlctl_info(info_res.stdout)
        if parsed.ip_addr:
            return parsed.ip_addr
        mac = parsed.mac_addr or vm.mac_addr
    else:
        mac = vm.mac_addr
    leases = Path("/Library/Preferences/Parallels/parallels_dhcp_leases")
    if mac and leases.is_file():
        return parse_dhcp_lease_ip(leases.read_text(encoding="utf-8", errors="ignore"), mac)
    return ""


def run_windows_target(
    runner: PrlRunner,
    vm: VMInfo,
    *,
    stage_dir: Path,
    out_dir: Path,
    checks: set[str],
    packages: list[str],
    run_id: str,
    skip_build: bool,
    suspend_on_exit: bool,
    dry_run: bool,
) -> TargetReport:
    report = TargetReport(
        target="windows",
        vm_name=vm.name,
        vm_uuid=vm.uuid,
        arch=vm.arch,
        initial_state=vm.status,
    )

    if dry_run:
        report.final_state = vm.status
        report.checks.append(CheckResult("dry-run", "skipped", f"Would run {sorted(checks)} on {vm.name} ({vm.arch})"))
        return report

    if not skip_build:
        bin_dir = cross_compile_target(
            runner,
            target_os="windows",
            target_arch=vm.arch,
            stage_dir=stage_dir,
            checks=checks,
            packages=packages,
        )
    else:
        bin_dir = stage_dir / f"windows-{vm.arch}"

    script_host = bin_dir / "pebble_win_regress.ps1"
    script_host.write_text(build_windows_guest_script(run_id, packages), encoding="utf-8")
    stage_out = stage_dir / "win-out"
    stage_out.mkdir(parents=True, exist_ok=True)

    src_unc = host_path_to_windows_unc(bin_dir)
    out_unc = host_path_to_windows_unc(stage_out)
    script_unc = host_path_to_windows_unc(script_host)

    def ps_exec(mode: str, timeout: int = 180) -> subprocess.CompletedProcess[str]:
        return runner.run(
            [
                "prlctl",
                "exec",
                vm.uuid,
                "powershell",
                "-NoProfile",
                "-ExecutionPolicy",
                "Bypass",
                "-File",
                script_unc,
                "-SrcDir",
                src_unc,
                "-OutDir",
                out_unc,
                "-Mode",
                mode,
            ],
            check=False,
            timeout=timeout,
        )

    lifecycle = ParallelsVMLifecycle(runner, vm, suspend_on_exit=suspend_on_exit)
    lifecycle.guest_cleanup_fn = lambda: ps_exec("cleanup", timeout=60)

    try:
        with lifecycle:
            report.initial_state = lifecycle.initial_state
            if not wait_prlctl_exec(runner, vm, timeout_s=60):
                raise RuntimeError(f"prlctl exec did not become ready on {vm.name}")

            if "tests" in checks:
                res = ps_exec("tests", timeout=240)
                if res.returncode == 0:
                    report.checks.append(CheckResult("tests", "passed", res.stdout.strip()))
                else:
                    report.checks.append(CheckResult("tests", "failed", (res.stdout + "\n" + res.stderr).strip()))
                    report.status = "failed"

            if checks & {"server", "desktop"}:
                res = ps_exec("server_desktop", timeout=120)
                artifacts: list[tuple[str, str]] = []
                frame_src = stage_out / "windows_desktop_frame.jpg"
                if frame_src.is_file():
                    dst = out_dir / "windows_desktop_frame.jpg"
                    shutil.copy2(frame_src, dst)
                    artifacts.append(("Windows 11 `/api/desktop/frame` (`fallback-win32`)", str(dst)))
                if res.returncode == 0:
                    report.checks.append(CheckResult("server+desktop", "passed", res.stdout.strip(), artifacts))
                else:
                    report.checks.append(
                        CheckResult("server+desktop", "failed", (res.stdout + "\n" + res.stderr).strip(), artifacts)
                    )
                    report.status = "failed"

            if "wails" in checks:
                wails_artifacts: list[tuple[str, str]] = []
                wails_details: list[str] = []
                wails_ok = True
                for mode, fname, label in (
                    ("wails_setup", "windows_wails_setup.png", "Windows 11 Wails WebView2 `/desktop-setup`"),
                    ("wails_local", "windows_wails_local.png", "Windows 11 Wails WebView2 Local Mode"),
                ):
                    res = ps_exec(mode, timeout=120)
                    wails_details.append(f"[{mode}] rc={res.returncode} {res.stdout.strip()} {res.stderr.strip()}".strip())
                    if res.returncode != 0:
                        wails_ok = False
                        continue
                    cap_path = out_dir / fname
                    runner.run(["prlctl", "capture", vm.uuid, "--file", str(cap_path)], check=True, timeout=30)
                    wails_artifacts.append((label, str(cap_path)))
                report.checks.append(
                    CheckResult(
                        "wails",
                        "passed" if wails_ok else "failed",
                        "\n".join(wails_details),
                        wails_artifacts,
                    )
                )
                if not wails_ok:
                    report.status = "failed"
    except Exception as err:  # noqa: BLE001
        report.status = "failed"
        report.error = str(err)
    finally:
        report.final_state = lifecycle.final_state

    return report


def run_linux_target(
    runner: PrlRunner,
    vm: VMInfo,
    *,
    stage_dir: Path,
    out_dir: Path,
    checks: set[str],
    packages: list[str],
    run_id: str,
    skip_build: bool,
    suspend_on_exit: bool,
    dry_run: bool,
    linux_user: str = DEFAULT_LINUX_USER,
    ssh_key: Path = DEFAULT_LINUX_SSH_KEY,
) -> TargetReport:
    report = TargetReport(
        target="linux",
        vm_name=vm.name,
        vm_uuid=vm.uuid,
        arch=vm.arch,
        initial_state=vm.status,
    )

    if dry_run:
        report.final_state = vm.status
        report.checks.append(CheckResult("dry-run", "skipped", f"Would run {sorted(checks)} on {vm.name} ({vm.arch})"))
        return report

    if not skip_build:
        bin_dir = cross_compile_target(
            runner,
            target_os="linux",
            target_arch=vm.arch,
            stage_dir=stage_dir,
            checks=checks,
            packages=packages,
        )
    else:
        bin_dir = stage_dir / f"linux-{vm.arch}"

    script_host = bin_dir / "pebble_linux_regress.sh"
    script_host.write_text(build_linux_guest_script(run_id, packages, linux_user), encoding="utf-8")
    script_host.chmod(0o755)
    stage_out = stage_dir / "linux-out"
    stage_out.mkdir(parents=True, exist_ok=True)

    use_prlctl = False
    use_psf = False
    vm_ip = ""
    ssh_opts = [
        "-i",
        str(ssh_key),
        "-o",
        "StrictHostKeyChecking=no",
        "-o",
        "UserKnownHostsFile=/dev/null",
        "-o",
        "ConnectTimeout=5",
        "-o",
        "BatchMode=yes",
    ]
    remote_stage = f"/tmp/pebble-linux-stage-{run_id}"
    remote_out = f"/tmp/pebble-linux-out-{run_id}"

    def guest_exec(mode: str, timeout: int = 240) -> subprocess.CompletedProcess[str]:
        if use_prlctl and use_psf:
            return runner.run(
                [
                    "prlctl",
                    "exec",
                    vm.uuid,
                    "bash",
                    host_path_to_linux_psf(script_host),
                    mode,
                    host_path_to_linux_psf(bin_dir),
                    host_path_to_linux_psf(stage_out),
                ],
                check=False,
                timeout=timeout,
            )
        if use_prlctl:
            return runner.run(
                [
                    "prlctl",
                    "exec",
                    vm.uuid,
                    "bash",
                    f"{remote_stage}/pebble_linux_regress.sh",
                    mode,
                    remote_stage,
                    remote_out,
                ],
                check=False,
                timeout=timeout,
            )
        return runner.run(
            [
                "ssh",
                *ssh_opts,
                f"{linux_user}@{vm_ip}",
                f"sudo bash '{remote_stage}/pebble_linux_regress.sh' '{mode}' '{remote_stage}' '{remote_out}'",
            ],
            check=False,
            timeout=timeout,
        )

    def pull_guest_file(name: str, dest: Path) -> bool:
        if use_psf:
            src = stage_out / name
            if src.is_file():
                try:
                    os.chmod(src, 0o644)
                except OSError:
                    pass
                shutil.copyfile(src, dest)
                return True
            return False
        if vm_ip:
            res = runner.run(
                ["scp", *ssh_opts, f"{linux_user}@{vm_ip}:{remote_out}/{name}", str(dest)],
                check=False,
                timeout=60,
            )
            return res.returncode == 0 and dest.is_file()
        return False

    def guest_cleanup() -> None:
        guest_exec("cleanup", timeout=60)
        if not use_psf and vm_ip:
            runner.run(
                ["ssh", *ssh_opts, f"{linux_user}@{vm_ip}", f"sudo rm -rf '{remote_stage}' '{remote_out}'"],
                check=False,
                timeout=30,
            )

    lifecycle = ParallelsVMLifecycle(runner, vm, suspend_on_exit=suspend_on_exit)
    lifecycle.guest_cleanup_fn = guest_cleanup

    try:
        with lifecycle:
            report.initial_state = lifecycle.initial_state
            use_prlctl = wait_prlctl_exec(runner, vm, timeout_s=45)
            vm_ip = resolve_vm_ip(runner, vm)

            if use_prlctl:
                psf_test = runner.run(
                    ["prlctl", "exec", vm.uuid, "test", "-f", host_path_to_linux_psf(script_host)],
                    check=False,
                    timeout=10,
                )
                use_psf = psf_test.returncode == 0

            if not use_prlctl and not vm_ip:
                raise RuntimeError(f"Neither prlctl exec nor SSH IP reachable for {vm.name}")

            if not use_psf:
                if not vm_ip:
                    raise RuntimeError(f"Shared folder /media/psf/Home unavailable and no SSH IP found for {vm.name}")
                runner.run(
                    ["ssh", *ssh_opts, f"{linux_user}@{vm_ip}", f"mkdir -p '{remote_stage}' '{remote_out}'"],
                    check=True,
                    timeout=30,
                )
                files = [str(p) for p in sorted(bin_dir.iterdir()) if p.is_file()]
                runner.run(
                    ["scp", *ssh_opts, *files, f"{linux_user}@{vm_ip}:{remote_stage}/"],
                    check=True,
                    timeout=180,
                )

            if "tests" in checks:
                res = guest_exec("tests", timeout=240)
                if res.returncode == 0:
                    report.checks.append(CheckResult("tests", "passed", res.stdout.strip()))
                else:
                    report.checks.append(CheckResult("tests", "failed", (res.stdout + "\n" + res.stderr).strip()))
                    report.status = "failed"

            if checks & {"server", "desktop"}:
                res = guest_exec("server_desktop", timeout=180)
                artifacts: list[tuple[str, str]] = []
                for fname, label in (
                    ("linux_native_desktop_frame.jpg", "Linux Native X11 `/api/desktop/frame` (`fallback_linux.go`)"),
                    ("linux_virtual_desktop_frame.jpg", "Linux Virtual Xvfb `/api/desktop/frame` (`virtual_linux.go`)"),
                ):
                    dst = out_dir / fname
                    if pull_guest_file(fname, dst):
                        artifacts.append((label, str(dst)))
                if res.returncode == 0:
                    report.checks.append(CheckResult("server+desktop", "passed", res.stdout.strip(), artifacts))
                else:
                    report.checks.append(
                        CheckResult("server+desktop", "failed", (res.stdout + "\n" + res.stderr).strip(), artifacts)
                    )
                    report.status = "failed"

            if "wails" in checks:
                wails_artifacts: list[tuple[str, str]] = []
                wails_details: list[str] = []
                wails_ok = True
                for mode, fname, x11_name, label in (
                    (
                        "wails_setup",
                        "linux_wails_setup.png",
                        "linux_wails_setup_x11.png",
                        "Linux Wails GTK4/WebKitGTK `/desktop-setup`",
                    ),
                    (
                        "wails_local",
                        "linux_wails_local.png",
                        "linux_wails_local_x11.png",
                        "Linux Wails GTK4/WebKitGTK Local Mode",
                    ),
                ):
                    res = guest_exec(mode, timeout=120)
                    wails_details.append(f"[{mode}] rc={res.returncode} {res.stdout.strip()} {res.stderr.strip()}".strip())
                    if res.returncode != 0:
                        wails_ok = False
                        continue
                    cap_path = out_dir / fname
                    cap_res = runner.run(["prlctl", "capture", vm.uuid, "--file", str(cap_path)], check=False, timeout=30)
                    x11_dst = out_dir / x11_name
                    got_x11 = pull_guest_file(x11_name, x11_dst)
                    if cap_res.returncode == 0 and cap_path.is_file() and cap_path.stat().st_size > 1024:
                        wails_artifacts.append((label, str(cap_path)))
                    if got_x11:
                        wails_artifacts.append((f"{label} (X11 scrot)", str(x11_dst)))
                report.checks.append(
                    CheckResult(
                        "wails",
                        "passed" if wails_ok else "failed",
                        "\n".join(wails_details),
                        wails_artifacts,
                    )
                )
                if not wails_ok:
                    report.status = "failed"
    except Exception as err:  # noqa: BLE001
        report.status = "failed"
        report.error = str(err)
    finally:
        report.final_state = lifecycle.final_state

    return report


def _try_build_parallels_collage(
    rep: TargetReport,
    artifacts: list[tuple[str, str]],
    collage_dir: Path,
    commit: str,
) -> str | None:
    valid_paths = [(lbl, Path(pth)) for lbl, pth in artifacts if Path(pth).is_file()]
    if len(valid_paths) < 2:
        return None
    try:
        scripts_dir = str(Path(__file__).resolve().parent)
        if scripts_dir not in sys.path:
            sys.path.insert(0, scripts_dir)
        import regression_collage as rc

        items = [rc.GridItem(label=lbl, path=p) for lbl, p in valid_paths]
        out_png = collage_dir / f"sheet_parallels_{rc.sanitize_slug(rep.target)}.png"
        res = rc.render_grid_collage(
            items,
            out_png,
            title=f"{rep.target.title()} ({rep.vm_name})",
            subtitle=f"{rep.arch} · commit {commit}" if commit else rep.arch,
        )
        return str(res["path"])
    except Exception:
        return None


def render_gallery_markdown(
    reports: list[TargetReport],
    *,
    commit: str,
    generated_at: str,
    collage_dir: Path | None = None,
) -> str:
    lines = [
        "# Parallels Desktop Cross-Platform Regression Report (Windows & Linux)",
        "",
        f"- **Generated At**: `{generated_at}`",
        f"- **Git Commit**: `{commit}`",
        "- **Isolation**: Isolated temporary guest directories + random loopback ports (host port `3789` and host `config/`/`state/`/`workspaces/` untouched)",
        "",
        "## Summary",
        "",
        "| Target | VM | Arch | Initial -> Final State | Result |",
        "|---|---|---|---|---|",
    ]
    for rep in reports:
        lines.append(
            f"| `{rep.target}` | `{rep.vm_name}` | `{rep.arch}` | `{rep.initial_state}` -> `{rep.final_state}` | `{rep.status}` |"
        )
    lines.append("")

    raw_index: list[tuple[str, str]] = []
    for rep in reports:
        lines.append(f"## {rep.target.title()} (`{rep.vm_name}` / `{rep.arch}`)")
        lines.append("")
        if rep.error:
            lines.append(f"> [!WARNING]\n> Target error: `{rep.error}`")
            lines.append("")

        target_artifacts = [
            (label, img_path)
            for chk in rep.checks
            for label, img_path in chk.artifacts
        ]
        collage_path = (
            _try_build_parallels_collage(rep, target_artifacts, collage_dir, commit)
            if collage_dir is not None
            else None
        )
        if collage_path:
            lines.append(f"![{rep.target.title()} ({rep.vm_name}) 拼图]({collage_path})")
            lines.append("")
            raw_index.extend(target_artifacts)

        for chk in rep.checks:
            lines.append(f"### Check: `{chk.name}` (`{chk.status}`)")
            lines.append("")
            if chk.detail:
                snippet = chk.detail.strip()
                if len(snippet) > 3000:
                    snippet = snippet[:3000] + "\n... (truncated)"
                lines.append("```text")
                lines.append(snippet)
                lines.append("```")
                lines.append("")
            if not collage_path:
                for label, img_path in chk.artifacts:
                    lines.append(f"![{label}]({img_path})")
                    lines.append("")

    if raw_index:
        lines.append("<details>")
        lines.append(f"<summary>原始单图索引（共 {len(raw_index)} 张）</summary>")
        lines.append("")
        for lbl, pth in raw_index:
            lines.append(f"- **{lbl}**：`{pth}`")
        lines.append("")
        lines.append("</details>")
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


def parse_csv(raw: str, valid: tuple[str, ...], flag_name: str) -> list[str]:
    out: list[str] = []
    for item in (raw or "").split(","):
        tok = item.strip().lower()
        if not tok:
            continue
        if tok not in valid:
            raise ValueError(f"invalid value {tok!r} for {flag_name} (allowed: {', '.join(valid)})")
        if tok not in out:
            out.append(tok)
    if not out:
        raise ValueError(f"{flag_name} must specify at least one item")
    return out


def build_arg_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(
        description="On-demand Parallels Desktop Windows/Linux regression runner (auto-restores VM state)."
    )
    p.add_argument("--targets", default="windows,linux", help="Comma-separated targets: windows,linux")
    p.add_argument("--checks", default="tests,server,desktop,wails", help="Comma-separated checks: tests,server,desktop,wails")
    p.add_argument("--packages", default=",".join(DEFAULT_PACKAGES), help="Comma-separated Go packages to test")
    p.add_argument("--windows-vm", default=os.environ.get("PEBBLE_WINDOWS_VM", ""), help="Explicit Windows VM name or UUID")
    p.add_argument("--linux-vm", default=os.environ.get("PEBBLE_LINUX_VM", ""), help="Explicit Linux VM name or UUID")
    p.add_argument("--linux-user", default=os.environ.get("PEBBLE_LINUX_VM_USER", DEFAULT_LINUX_USER), help="Linux guest username")
    p.add_argument("--linux-ssh-key", default=os.environ.get("PEBBLE_LINUX_SSH_KEY", str(DEFAULT_LINUX_SSH_KEY)), help="Linux guest SSH private key")
    p.add_argument("--out", default="", help="Output directory for captured screenshots & JSON report")
    p.add_argument("--gallery", default="", help="Optional Markdown gallery report output path")
    p.add_argument("--build-dir", default="", help="Optional staging dir under $HOME for cross-compiled binaries")
    p.add_argument("--skip-build", action="store_true", help="Reuse prebuilt binaries in --build-dir")
    p.add_argument("--suspend-after", action="store_true", help="Suspend non-running VMs after test even if initially stopped")
    p.add_argument("--dry-run", action="store_true", help="Print plan without modifying VM power state")
    return p


def main(argv: list[str] | None = None, runner: PrlRunner | None = None) -> int:
    parser = build_arg_parser()
    args = parser.parse_args(argv)
    r = runner or PrlRunner()

    targets = parse_csv(args.targets, VALID_TARGETS, "--targets")
    checks = set(parse_csv(args.checks, VALID_CHECKS, "--checks"))
    packages = [p.strip() for p in args.packages.split(",") if p.strip()]

    run_id = uuid.uuid4().hex[:8]
    if args.out:
        out_dir = Path(args.out).resolve()
        out_dir.mkdir(parents=True, exist_ok=True)
    else:
        out_dir = Path(tempfile.mkdtemp(prefix=f"pebble-parallels-out-{run_id}-"))

    owns_stage = not bool(args.build_dir)
    if args.build_dir:
        stage_dir = Path(args.build_dir).resolve()
        stage_dir.mkdir(parents=True, exist_ok=True)
    else:
        stage_base = Path.home() / "Library" / "Caches" / "Pebble" / "parallels-stage"
        stage_dir = stage_base / run_id
        stage_dir.mkdir(parents=True, exist_ok=True)

    prev_term = signal.getsignal(signal.SIGTERM)

    def _on_term(_signum: int, _frame: Any) -> None:
        raise KeyboardInterrupt("terminated by SIGTERM")

    signal.signal(signal.SIGTERM, _on_term)

    reports: list[TargetReport] = []
    try:
        for target in targets:
            explicit = args.windows_vm if target == "windows" else args.linux_vm
            vm = discover_vm(r, target, explicit=explicit)
            if vm is None:
                rep = TargetReport(
                    target=target,
                    vm_name=explicit or "(not found)",
                    vm_uuid="",
                    arch="",
                    initial_state="missing",
                    final_state="missing",
                    status="failed",
                    error=f"No Parallels {target} VM found (hint: run scripts/parallels-provision-linux.sh for Linux)",
                )
                reports.append(rep)
                continue

            if target == "windows":
                rep = run_windows_target(
                    r,
                    vm,
                    stage_dir=stage_dir,
                    out_dir=out_dir,
                    checks=checks,
                    packages=packages,
                    run_id=run_id,
                    skip_build=args.skip_build,
                    suspend_on_exit=args.suspend_after,
                    dry_run=args.dry_run,
                )
            else:
                rep = run_linux_target(
                    r,
                    vm,
                    stage_dir=stage_dir,
                    out_dir=out_dir,
                    checks=checks,
                    packages=packages,
                    run_id=run_id,
                    skip_build=args.skip_build,
                    suspend_on_exit=args.suspend_after,
                    dry_run=args.dry_run,
                    linux_user=args.linux_user,
                    ssh_key=Path(args.linux_ssh_key),
                )
            reports.append(rep)
    finally:
        signal.signal(signal.SIGTERM, prev_term)
        if owns_stage and stage_dir.exists():
            shutil.rmtree(stage_dir, ignore_errors=True)

    commit_res = r.run(["git", "-C", str(REPO_ROOT), "rev-parse", "--short", "HEAD"], check=False)
    commit = commit_res.stdout.strip() if commit_res.returncode == 0 else "unknown"
    generated_at = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")

    summary = {
        "generatedAt": generated_at,
        "gitCommit": commit,
        "outDir": str(out_dir),
        "targets": [
            {
                "target": rep.target,
                "vmName": rep.vm_name,
                "vmUuid": rep.vm_uuid,
                "arch": rep.arch,
                "initialState": rep.initial_state,
                "finalState": rep.final_state,
                "status": rep.status,
                "error": rep.error,
                "checks": [
                    {
                        "name": c.name,
                        "status": c.status,
                        "detail": c.detail,
                        "artifacts": [{"label": lbl, "path": pth} for lbl, pth in c.artifacts],
                    }
                    for c in rep.checks
                ],
            }
            for rep in reports
        ],
    }
    json_path = out_dir / "parallels_regression_results.json"
    json_path.write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    if args.gallery:
        gallery_path = Path(args.gallery).resolve()
        gallery_path.parent.mkdir(parents=True, exist_ok=True)
        gallery_path.write_text(
            render_gallery_markdown(
                reports,
                commit=commit,
                generated_at=generated_at,
                collage_dir=out_dir / "collages",
            ),
            encoding="utf-8",
        )
        print(f"Gallery report: {gallery_path}")

    print(f"JSON results: {json_path}")
    for rep in reports:
        print(
            f"[{rep.target}] vm={rep.vm_name} arch={rep.arch} state={rep.initial_state}->{rep.final_state} status={rep.status}"
        )
        if rep.error:
            print(f"  error: {rep.error}", file=sys.stderr)
        for chk in rep.checks:
            print(f"  - {chk.name}: {chk.status} (artifacts={len(chk.artifacts)})")

    return 0 if all(rep.status == "passed" for rep in reports) else 1


if __name__ == "__main__":
    raise SystemExit(main())
