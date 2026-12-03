# Installation Guide

Three ways to run `remote-cli-harness`, depending on where your `tmux` sessions live:

| Method | Platforms | Where `tmux` and agents run | Prerequisites |
|---|---|---|---|
| **Native installer** | Linux, WSL2, macOS | Your user account | `curl` or `git` |
| **Windows (WSL2)** | Windows 10/11 | Ubuntu inside WSL2 | PowerShell (`irm`) or `git` |
| **Docker** | Windows, Linux, macOS | Inside the container | Docker (`typhoon-asr` included) |
| **Manual build** | Any Unix | Your user account | Go 1.24+ and `tmux` |

On Windows, use WSL2 or Docker. Native Windows has no `tmux` server or `systemd` user session.

## Quick install (no `git clone` required)

**Windows (PowerShell, installs inside WSL2 with Thai Voice STT):**

```powershell
irm https://raw.githubusercontent.com/chunnylab/remote-cli-harness/main/install.ps1 | iex
```

**Linux, WSL2, or macOS (`curl`, add `--with-stt` for Thai Voice STT):**

```bash
curl -fsSL https://github.com/chunnylab/remote-cli-harness/archive/refs/heads/main.tar.gz | tar -xz -C /tmp && bash /tmp/remote-cli-harness-main/install.sh --with-stt
```

Omit `--with-stt` if you do not need voice transcription.

## Native installer (Linux, WSL2, macOS)

```bash
git clone https://github.com/chunnylab/remote-cli-harness.git
cd remote-cli-harness
./install.sh
```

What `./install.sh` does:

1. Installs Go 1.24+ into `~/.local/go` and `tmux` via your package manager (`apt`, `brew`, `dnf`, `pacman`, `apk`, or `zypper`) when missing.
2. Builds the binary (Go standard library only), installs it to `~/.local/lib/remote-cli-harness/remote-cli-harness`, and symlinks `~/.local/bin/remote-cli-harness`.
3. Creates `~/.config/remote-cli-harness/.env` (`0600` permissions) and prompts for `TELEGRAM_BOT_TOKEN` (existing `.env` files are preserved).
4. Installs and enables `remote-cli-harness.service` where a `systemd` user session is active, then runs `remote-cli-harness detect-chat-id`.
5. Installs [Thai Voice STT](voice-stt.md) when `--with-stt` is passed.

On macOS there is no `systemd` user session, so start the daemon manually with `remote-cli-harness run`.

### Installer flags

```bash
./install.sh --with-stt          # Include Thai Voice STT (typhoon-asr-edge)
./install.sh --non-interactive   # Keep existing .env or create from template without prompts
./install.sh --no-systemd        # Build and configure without installing a systemd service
```

Override install paths with `INSTALL_DIR` and `CONFIG_DIR` (for example `CONFIG_DIR=~/harness ./install.sh`).

## Windows with WSL2

`install.bat` (or `install.ps1`) runs `install.sh --with-stt` inside Ubuntu on WSL2 so your agents have a native Linux home directory.

1. Install WSL2 once in an Administrator PowerShell, restart if prompted, and open Ubuntu once to create your Linux user:
   ```powershell
   wsl --install -d Ubuntu
   ```
2. Run the one-line PowerShell installer above, or clone and double-click `install.bat`.
3. `install.bat` switches: `-NoStt` (skip Voice STT) and `-NonInteractive` (keep existing `.env`).

Three WSL2 behaviors to know:

- **WSL2 must be running**: The service starts automatically with WSL2. After a Windows reboot, open an Ubuntu terminal or run `wsl -d Ubuntu` once.
- **Keep projects inside WSL2** (for example `~/projects`), not `/mnt/c`, because `/mnt/c` file I/O is slow for coding agents.
- **Enable systemd if missing**: If the installer prints `systemd user session is not active`, add this to `/etc/wsl.conf`, run `wsl --shutdown` in PowerShell, and re-run `install.bat`:
  ```ini
  [boot]
  systemd=true
  ```

## Docker (Windows, Linux, macOS)

The Docker image bundles the daemon, `tmux`, `ffmpeg`, `typhoon-asr`, and the `typhoon-asr-edge` model (~1.06 GB). It opens no ports and connects outbound to Telegram only.

```bash
git clone https://github.com/chunnylab/remote-cli-harness.git
cd remote-cli-harness
docker compose up -d --build
docker exec -it remote-cli-harness remote-cli-harness setup
docker compose restart
docker logs -f remote-cli-harness
```

Answer `n` when `setup` asks to restart `systemd` (the container has no `systemd`).

### Docker volumes and build options

- **Config**: `.env` lives in the `remote-cli-config` volume at `/root/.config/remote-cli-harness/.env`.
- **Workspace**: Host workspace mounts to `/workspace` inside the container.
- **Extra packages & workspace path** (set before `docker compose up -d --build`):
  ```bash
  AGENT_PACKAGES="git curl nodejs npm" docker compose up -d --build
  WORKSPACE_DIR=/home/me/projects docker compose up -d
  ```
- **Run agents inside the container**:
  ```bash
  docker exec -it remote-cli-harness bash
  tmux new -s work
  claude
  ```

Note: Containers only see `tmux` sessions started inside the container, and recreating the container (`docker compose down` or changing build args) clears tools/logins installed at runtime.

### Docker day-to-day commands

```bash
docker logs -f remote-cli-harness                          # Follow logs
docker compose restart                                    # Apply .env changes
docker compose stop && docker compose start               # Stop/start keeping container state
docker compose run --rm remote-cli-harness detect-chat-id # Detect Chat ID (stop container first)
git pull && docker compose up -d --build                  # Update container
docker compose down -v                                    # Remove container and config volume (keeps workspace)
```

## Manual build

```bash
git clone https://github.com/chunnylab/remote-cli-harness.git
cd remote-cli-harness
go build -o ~/.local/lib/remote-cli-harness/remote-cli-harness .

mkdir -p ~/.config/remote-cli-harness && chmod 700 ~/.config/remote-cli-harness
cp .env.example ~/.config/remote-cli-harness/.env && chmod 600 ~/.config/remote-cli-harness/.env
# Edit ~/.config/remote-cli-harness/.env with TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_CHAT_IDS

~/.local/lib/remote-cli-harness/remote-cli-harness
```

To run under `systemd`, create `~/.config/systemd/user/remote-cli-harness.service`:

```ini
[Unit]
Description=remote-cli-harness (Remote control for CLI coding agent harnesses in tmux)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%h/.local/lib/remote-cli-harness/remote-cli-harness
Restart=on-failure
RestartSec=5
MemoryMax=512M

[Install]
WantedBy=default.target
```

Enable it and keep it running after SSH logout:

```bash
systemctl --user daemon-reload
systemctl --user enable --now remote-cli-harness.service
loginctl enable-linger "$USER"
```

## Updating

Run `/status` in Telegram to check your running commit against `origin/main`. To update a native or WSL2 install (preserves `.env` and restarts the service):

```bash
remote-cli-harness update
```

Pass `--with-stt` to also update `typhoon-asr`, or `--force` to rebuild even when already up to date. On Docker, run `git pull && docker compose up -d --build`.

## Clean uninstall

**Windows (PowerShell):**

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/chunnylab/remote-cli-harness/main/uninstall.ps1))) -Purge
```

`uninstall.bat` / `uninstall.ps1` also accept `-KeepStt`, `-KeepConfig`, `-Purge`, and `-NonInteractive`.

**Linux, WSL2, or macOS:**

```bash
remote-cli-harness uninstall --purge
```

Use `--keep-config` instead of `--purge` to keep `~/.config/remote-cli-harness`, or `--keep-stt` to keep `typhoon-asr`. If the binary is unavailable, run from the repository directory instead:

```bash
./install-stt.sh --uninstall --skip-restart && ./uninstall.sh --purge
```
