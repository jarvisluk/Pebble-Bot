param(
    [string]$SourceDir = $PSScriptRoot,
    [string]$InstallDir = "",
    [switch]$SkipFirewall
)
$ErrorActionPreference = "Stop"

$principal = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
$isAdmin = $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)

if (-not $InstallDir) {
    if ($isAdmin) {
        $InstallDir = Join-Path $env:ProgramFiles "Pebble"
    } else {
        $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\Pebble"
    }
}

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

$targets = @(
    @{ File = "Pebble.exe"; Rule = "Pebble Desktop"; Description = "Allow Pebble Desktop inbound LAN and mesh traffic on Private and Domain networks." },
    @{ File = "pebble.exe"; Rule = "Pebble CLI"; Description = "Allow Pebble CLI inbound LAN and mesh traffic on Private and Domain networks." }
)

$installed = @()
foreach ($t in $targets) {
    $src = Join-Path $SourceDir $t.File
    if (Test-Path $src) {
        $dst = Join-Path $InstallDir $t.File
        Copy-Item -Path $src -Destination $dst -Force
        Write-Output "Installed $($t.File) -> $dst"
        $installed += @{ Rule = $t.Rule; Description = $t.Description; Path = $dst }
    }
}

if ($installed.Count -eq 0) {
    throw "No Pebble executables (Pebble.exe or pebble.exe) found in $SourceDir"
}

if ($SkipFirewall) {
    Write-Output "Skipped firewall registration (-SkipFirewall)."
    exit 0
}

if (-not $isAdmin) {
    Write-Warning "Not running elevated; skipping netsh firewall registration. Re-run in an elevated PowerShell to add Private,Domain allow rules."
    exit 0
}

foreach ($item in $installed) {
    $ruleName = $item.Rule
    $existing = & netsh advfirewall firewall show rule name="$ruleName" 2>$null
    if ($LASTEXITCODE -eq 0) {
        & netsh advfirewall firewall delete rule name="$ruleName" | Out-Null
    }
    & netsh advfirewall firewall add rule name="$ruleName" dir=in action=allow program="$($item.Path)" profile=private,domain enable=yes description="$($item.Description)" | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "Failed to register firewall rule '$ruleName' for $($item.Path)"
    }
    Write-Output "Registered firewall rule '$ruleName' (Private,Domain) -> $($item.Path)"
}
