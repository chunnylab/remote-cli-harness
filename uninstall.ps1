param(
    [switch]$Purge,
    [switch]$KeepConfig,
    [switch]$KeepStt,
    [switch]$NonInteractive
)

$ErrorActionPreference = "Stop"

if (-not (Get-Command wsl.exe -ErrorAction SilentlyContinue)) {
    Write-Host "[remote-cli-harness] WSL2 is not installed on this machine; nothing to uninstall." -ForegroundColor Yellow
    return
}

# wsl.exe prints UTF-16, which Windows PowerShell 5.1 reads with a NUL after every character,
# and Docker Desktop registers its own docker-desktop distros that cannot run the uninstaller.
$rawDistros = (wsl.exe -l -q 2>$null | Out-String) -replace "`0", ""
$distros = @($rawDistros -split "`r?`n" | ForEach-Object { $_.Trim() } | Where-Object { $_ -and $_ -notlike "docker-desktop*" })
if ($distros.Count -eq 0) {
    Write-Host "[remote-cli-harness] No WSL Linux distribution found; nothing to uninstall." -ForegroundColor Yellow
    return
}

$targetDistro = $distros[0]

$flags = @()
if ($Purge) { $flags += "--purge" }
if ($KeepConfig) { $flags += "--keep-config" }
if ($NonInteractive) { $flags += "--non-interactive" }
$flagStr = $flags -join " "

$hasLocalRepo = $PSScriptRoot -and (Test-Path (Join-Path $PSScriptRoot "uninstall.sh"))

if ($hasLocalRepo) {
    $winPath = $PSScriptRoot -replace "\\", "/"
    $wslDir = (wsl.exe -d $targetDistro wslpath -a "$winPath" 2>$null).Trim()
    if (-not $wslDir) {
        throw "Failed to map '$PSScriptRoot' to a WSL path."
    }
    $escapedWslDir = $wslDir -replace "'", "'\"'\"'"
    $sttCmd = if (-not $KeepStt) { "if [ -x ./install-stt.sh ]; then ./install-stt.sh --uninstall --skip-restart; fi && " } else { "" }
    Write-Host "[remote-cli-harness] Running uninstaller inside WSL ($targetDistro: $wslDir)..."
    wsl.exe -d $targetDistro bash -lc "cd '$escapedWslDir' && sed -i 's/\r$//' install.sh install-stt.sh uninstall.sh 2>/dev/null || true && chmod +x install.sh install-stt.sh uninstall.sh && ${sttCmd}./uninstall.sh $flagStr"
} else {
    $sttCmd = if (-not $KeepStt) { "if [ -x ~/.local/src/remote-cli-harness/install-stt.sh ]; then ~/.local/src/remote-cli-harness/install-stt.sh --uninstall --skip-restart; fi && " } else { "" }
    $purgeSrc = if ($Purge) { " && rm -rf ~/.local/src/remote-cli-harness" } else { "" }
    Write-Host "[remote-cli-harness] Uninstalling from WSL ($targetDistro)..."
    wsl.exe -d $targetDistro bash -lc "if [ -x ~/.local/src/remote-cli-harness/uninstall.sh ]; then ${sttCmd}~/.local/src/remote-cli-harness/uninstall.sh $flagStr${purgeSrc}; else systemctl --user disable --now remote-cli-harness.service 2>/dev/null || true; rm -f ~/.config/systemd/user/remote-cli-harness.service ~/.local/bin/remote-cli-harness ~/.local/lib/remote-cli-harness/remote-cli-harness ~/.local/bin/typhoon-asr; rm -rf ~/.local/share/typhoon-asr; fi"
}

if ($LASTEXITCODE -ne 0) {
    throw "Uninstaller exited with code $LASTEXITCODE"
}

Write-Host "[remote-cli-harness] Uninstall complete." -ForegroundColor Green
