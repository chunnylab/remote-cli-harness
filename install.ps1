param(
    [switch]$NoStt,
    [switch]$NonInteractive
)

$ErrorActionPreference = "Stop"

Write-Host "[remote-cli-harness] Checking Windows Subsystem for Linux (WSL2)..."

if (-not (Get-Command wsl.exe -ErrorAction SilentlyContinue)) {
    Write-Host "[remote-cli-harness] WSL2 is not available on this Windows system." -ForegroundColor Yellow
    Write-Host "Install WSL2 by running this in an Administrator PowerShell:"
    Write-Host "  wsl --install"
    exit 1
}

$distros = @(wsl.exe -l -q 2>$null | Where-Object { $_ -and $_.Trim() -ne "" })
if ($distros.Count -eq 0) {
    Write-Host "[remote-cli-harness] No WSL Linux distribution is installed yet." -ForegroundColor Yellow
    $ans = Read-Host "Install Ubuntu via 'wsl --install' now? [Y/n]"
    if ($ans -eq "" -or $ans -match "^[Yy]$") {
        wsl.exe --install -d Ubuntu
        Write-Host ""
        Write-Host "After Ubuntu finishes installing (and rebooting if prompted), open Ubuntu and re-run install.ps1 or ./install.sh --with-stt." -ForegroundColor Cyan
        exit 0
    }
    exit 1
}

$winPath = $PSScriptRoot -replace "\\", "/"
$wslDir = (wsl.exe wslpath -a "$winPath" 2>$null).Trim()
if (-not $wslDir) {
    throw "Failed to map '$PSScriptRoot' to a WSL path."
}

$flags = @()
if (-not $NoStt) { $flags += "--with-stt" }
if ($NonInteractive) { $flags += "--non-interactive" }
$flagStr = $flags -join " "

Write-Host "[remote-cli-harness] Running installer inside WSL ($wslDir)..."
wsl.exe bash -lc "cd '$wslDir' && sed -i 's/\r$//' install.sh install-stt.sh uninstall.sh 2>/dev/null || true && chmod +x install.sh install-stt.sh && ./install.sh $flagStr"
exit $LASTEXITCODE
