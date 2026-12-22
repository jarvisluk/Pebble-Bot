param(
    [string]$InstallDir = "",
    [switch]$RemoveFiles
)
$ErrorActionPreference = "Stop"

$ruleNames = @("Pebble Desktop", "Pebble CLI")

foreach ($ruleName in $ruleNames) {
    $null = & netsh advfirewall firewall show rule name="$ruleName" 2>$null
    if ($LASTEXITCODE -eq 0) {
        & netsh advfirewall firewall delete rule name="$ruleName" | Out-Null
        if ($LASTEXITCODE -ne 0) {
            Write-Warning "Could not remove firewall rule '$ruleName' (try running elevated)."
        } else {
            Write-Output "Removed firewall rule '$ruleName'"
        }
    } else {
        Write-Output "Firewall rule '$ruleName' not present (skipping)."
    }
}

if ($RemoveFiles -and $InstallDir -and (Test-Path $InstallDir)) {
    foreach ($fn in @("Pebble.exe", "pebble.exe")) {
        $p = Join-Path $InstallDir $fn
        if (Test-Path $p) {
            Remove-Item -Path $p -Force
            Write-Output "Removed $p"
        }
    }
}
