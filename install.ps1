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

# wsl.exe prints UTF-16, which Windows PowerShell 5.1 reads with a NUL after every character,
# and Docker Desktop registers its own docker-desktop distros that cannot run the installer.
$rawDistros = (wsl.exe -l -q 2>$null | Out-String) -replace "`0", ""
$distros = @($rawDistros -split "`r?`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ -and $_ -notlike "docker-desktop*" })
if ($distros.Count -eq 0) {
    Write-Host "[remote-cli-harness] No WSL Linux distribution is installed yet." -ForegroundColor Yellow
    $ans = Read-Host "Install Ubuntu via 'wsl --install' now? [Y/n]"
    if ($ans -eq "" -or $ans -match "^[Yy]$") {
        wsl.exe --install -d Ubuntu
        Write-Host ""
        Write-Host "After Ubuntu finishes installing (and rebooting if prompted), open Ubuntu or double-click install.bat again." -ForegroundColor Cyan
        exit 0
    }
    exit 1
}

$targetDistro = $distros[0]

$flags = @()
if (-not $NoStt) { $flags += "--with-stt" }
if ($NonInteractive) { $flags += "--non-interactive" }
$flagStr = $flags -join " "

$hasLocalRepo = $PSScriptRoot -and (Test-Path (Join-Path $PSScriptRoot "install.sh"))

if ($hasLocalRepo) {
    $winPath = $PSScriptRoot -replace "\\", "/"
    $wslDir = (wsl.exe -d $targetDistro wslpath -a "$winPath" 2>$null).Trim()
    if (-not $wslDir) {
        throw "Failed to map '$PSScriptRoot' to a WSL path."
    }
    $escapedWslDir = $wslDir -replace "'", "'\"'\"'"
    Write-Host "[remote-cli-harness] Running installer inside WSL ($targetDistro: $wslDir)..."
    wsl.exe -d $targetDistro bash -lc "cd '$escapedWslDir' && sed -i 's/\r$//' install.sh install-stt.sh uninstall.sh 2>/dev/null || true && chmod +x install.sh install-stt.sh && ./install.sh $flagStr"
} else {
    Write-Host "[remote-cli-harness] Cloning and running installer inside WSL ($targetDistro: ~/.local/src/remote-cli-harness)..."
    $repoUrl = "https://github.com/chunnylab/remote-cli-harness.git"
    wsl.exe -d $targetDistro bash -lc "command -v git >/dev/null || (sudo apt-get update && sudo apt-get install -y git); mkdir -p ~/.local/src && if [ -d ~/.local/src/remote-cli-harness/.git ]; then git -C ~/.local/src/remote-cli-harness pull --ff-only; else git clone '$repoUrl' ~/.local/src/remote-cli-harness; fi && cd ~/.local/src/remote-cli-harness && chmod +x install.sh install-stt.sh && ./install.sh $flagStr"
}

if ($LASTEXITCODE -ne 0) {
    throw "Installer exited with code $LASTEXITCODE"
}
