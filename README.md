# remote-cli-harness

`remote-cli-harness` lets you monitor and control any CLI coding agent harness (Claude Code, Antigravity CLI, Codex, OpenCode, or any other terminal agent) running inside local `tmux` sessions directly from your phone. It is a standalone Go binary with zero external dependencies. Telegram is supported today, and the core tmux engine lives in `internal/tmuxremote` behind a small transport interface so additional chat adapters can be added later.

## How it works

![How remote-cli-harness works](docs/diagrams/how-it-works/how-it-works.png)

`remote-cli-harness` is a small, auditable Go binary that bridges your local `tmux` sessions and your own Telegram bot without exposing your machine to the internet:

1. **Live console as text**: When you attach to a session (`/attach <session>` or tap a button from `/sessions`), the daemon runs `tmux capture-pane` locally and updates a single Telegram message in place via `editMessageText` whenever output changes.
2. **Type in Telegram like a local console**: Plain messages sent in an attached chat or topic go straight into that pane via `tmux send-keys -l` + `Enter` (prefix `//` to forward slash commands such as `//compact`). Each Telegram Topic acts as an independent tab, supporting up to 5 concurrent sessions.
3. **Zero open ports and zero third-party relays**: The daemon connects outbound to the Telegram Bot API over HTTPS long-polling (30s). It opens no listening ports, calls no AI APIs, and sends nothing to any third-party backend.
4. **Zero external dependencies and strict input guards**: Compiled with Go's standard library only (`go.mod` has no third-party packages). Only chats in `TELEGRAM_ALLOWED_CHAT_IDS` can interact with the bot, and direct input is restricted to allowlisted harnesses (`SAY_PROGRAMS`); plain shells (`bash`, `zsh`) stay locked until verified with a 6-digit TOTP code via `/unlock`.

Source `.drawio` and generator: [`docs/diagrams/how-it-works/`](docs/diagrams/how-it-works/README.md).

## Architecture and trust boundaries

![remote-cli-harness architecture](docs/diagrams/architecture/architecture.png)

Source `.drawio`, deterministic Python generator, and figure/shape references: [`docs/diagrams/architecture/`](docs/diagrams/architecture/README.md).

## Why this exists

Controlling long-running CLI coding agents from a phone has three recurring friction points:

1. **Mobile SSH is slow and fragile**: Under normal SSH security setups (keys, passphrases, 2FA, VPN), logging in and re-attaching to a session can take a minute. Worse, backgrounding the SSH app on a phone often drops the connection and forces a full re-login.
2. **Each harness requires its own remote UI**: Every coding agent ships a different web dashboard or mobile companion app, so switching harnesses means juggling separate tools.
3. **Built-in remote features break with custom models**: For example, if you run Claude Code against a custom model provider such as Z.AI's GLM, its built-in remote feature stops working.

`remote-cli-harness` removes all three by bridging local `tmux` sessions to Telegram. You open Telegram, tap a session from the interactive `/sessions` card (or run `/attach <session>`), and type directly into that session without SSH logins or dropped connections.

To keep your workstation safe if your Telegram account is ever compromised or exploited, direct input (typing, `/send`, and quick-action keys) is allowed only when the target pane is running an allowlisted coding harness (`SAY_PROGRAMS`). If the pane is running a plain shell (`bash`, `zsh`) or any other program, input is refused until you verify with a 6-digit MFA (TOTP) code via `/unlock`.

## Security model

1. **Chat ID allowlist**: Messages and button callbacks from any chat not listed in `TELEGRAM_ALLOWED_CHAT_IDS` are ignored and logged. When `TELEGRAM_ALLOWED_CHAT_IDS` is empty, only `/whoami` responds so you can safely discover your chat ID.
2. **Harness allowlist for input**: Typing in an attached view, `/send`, and quick-action buttons (`Enter`, `Tab`, `Esc`, `Ctrl+C`, `↑`, `↓`, `←`, `→`) only send keys into panes running programs listed in `SAY_PROGRAMS` (default: `claude,agy`). Any other program, including plain shells like `bash` or `zsh`, requires `/unlock`.
3. **MFA (TOTP) unlock with lockout**: `/unlock <code>` validates a 30-second RFC 6238 TOTP code from your authenticator app (with +/-1 step clock skew tolerance) and unlocks non-harness panes for `UNLOCK_MINUTES` (1 to 120 minutes). Five consecutive wrong codes lock `/unlock` for 10 minutes.
4. **Exact session matching and log hygiene**: Session names are restricted to `[A-Za-z0-9_-]+` and verified with `tmux has-session -t =<name>` so a prefix never hits the wrong session. The Telegram bot token is stripped from HTTP error logs before reaching the journal.

## Prerequisites

- **A Telegram bot token** created via [@BotFather](https://t.me/BotFather)
- **A Linux userland**: Linux itself, WSL2 on Windows, or Docker. macOS works without the systemd service.
- **`git`** to clone the repository
- The installer installs the rest by itself when missing: Go 1.24 or newer into `~/.local/go`, `tmux` through your package manager, and for the Voice STT plugin `ffmpeg`, Rust, and `uv`.
- Optional: `python3` to generate a TOTP secret for `/unlock` by hand. The setup wizard generates one without Python.

## Installation

### Quick install (no `git clone` required)

**Windows (PowerShell, installs inside WSL2 with Voice STT):**
```powershell
irm https://raw.githubusercontent.com/chunnylab/remote-cli-harness/main/install.ps1 | iex
```

**Linux, WSL2, or macOS (`curl`, no `git` required):**
```bash
curl -fsSL https://github.com/chunnylab/remote-cli-harness/archive/refs/heads/main.tar.gz | tar -xz -C /tmp && bash /tmp/remote-cli-harness-main/install.sh --with-stt
```
*(Omit `--with-stt` if you do not need Thai Voice STT.)*

**Clean uninstall (removes binary, service, `.env` config, and Voice STT):**
- Windows PowerShell:
  ```powershell
  & ([scriptblock]::Create((irm https://raw.githubusercontent.com/chunnylab/remote-cli-harness/main/uninstall.ps1))) -Purge
  ```
- Linux, WSL2, or macOS (inside the repository directory):
  ```bash
  ./install-stt.sh --uninstall --skip-restart && ./uninstall.sh --purge
  ```

### Choose your install method

Three ways to install, by what runs the daemon:

| Way | Platforms | Where `tmux` and your agents run | What you need first |
|---|---|---|---|
| [Native installer](#native-installer-linux-wsl2-macos) | Linux, WSL2 on Windows, macOS | Your own user account | `git`. The installer adds the rest |
| [Docker](#docker-windows-linux-macos) | Windows, Linux, macOS | Inside the container | Docker only. The Voice STT plugin is included |
| [Manual build](#manual-installation) | Any | Your own user account | Go 1.24+ and `tmux` |

On Windows, use WSL2 or Docker. Native Windows cannot run it, because the daemon drives a local `tmux` server and ships as a systemd user service.

### Native installer (Linux, WSL2, macOS)

```bash
git clone https://github.com/chunnylab/remote-cli-harness.git
cd remote-cli-harness
./install.sh
```

What `./install.sh` does:

1. Installs Go 1.24+ into `~/.local/go` and `tmux` through `apt`, `brew`, `dnf`, `pacman`, `apk`, or `zypper` when either is missing.
2. Builds the binary (Go standard library only, no external dependencies), installs it to `~/.local/lib/remote-cli-harness/remote-cli-harness`, and links `~/.local/bin/remote-cli-harness`.
3. Creates `~/.config/remote-cli-harness/.env` (`0600` permissions, with `SAY_PROGRAMS=*` by default) and asks for `TELEGRAM_BOT_TOKEN`. If `.env` already exists, it is left untouched.
4. Installs and enables `remote-cli-harness.service` where a systemd user session is active, then runs automatic Chat ID detection (`remote-cli-harness detect-chat-id`): add your bot to your Telegram Group as Admin, send any message there, and confirm saving the detected Group Chat ID before the service starts.
5. Runs the installer of the [Voice STT plugin](#voice-stt-plugin-recommended-for-thai) when you pass `--with-stt`.

On macOS there is no systemd user service, so the installer skips step 4. Start the daemon with `remote-cli-harness run` in a terminal, a `tmux` session, or your own launchd agent. `install.sh` also installs Go for Apple Silicon and Intel Macs, and `tmux` through Homebrew.

#### Windows with WSL2

`install.bat` wraps `install.sh` and runs it inside WSL2, so your agents get a normal Ubuntu home directory of their own. I recommend this for daily use on Windows.

1. Install WSL2 once, in an Administrator PowerShell, then restart Windows when asked and open Ubuntu once to create your Linux user:
   ```powershell
   wsl --install -d Ubuntu
   ```
2. Get the repository. Either download and extract the ZIP, or clone it with Git for Windows:
   ```powershell
   git clone https://github.com/chunnylab/remote-cli-harness.git
   ```
3. Double-click `install.bat` in the repository folder. Without a download, the same script runs from PowerShell and clones into `~/.local/src/remote-cli-harness` inside WSL2 by itself:
   ```powershell
   irm https://raw.githubusercontent.com/chunnylab/remote-cli-harness/main/install.ps1 | iex
   ```
4. The script checks for WSL2 and offers `wsl --install -d Ubuntu` when no Linux distribution exists, then runs `install.sh --with-stt` inside WSL2. The rest is the native installer above, with the Voice STT plugin included.

`install.bat` accepts two switches: `-NoStt` skips the Voice STT plugin and `-NonInteractive` keeps an existing `.env` without prompts.

```powershell
.\install.bat -NoStt
.\install.bat -NonInteractive
```

Three things differ from Linux:

- **The bot answers only while WSL2 runs.** The service is enabled, so it starts whenever WSL2 starts. After a Windows restart, open an Ubuntu terminal or run `wsl -d Ubuntu` once to bring it up.
- **Keep your projects inside WSL2**, for example `~/projects`, not under `/mnt/c`. File access through `/mnt/c` is much slower, and the agents you control read and write a lot of files.
- **Your agents live in WSL2 too.** Install each CLI inside Ubuntu and start it in a `tmux` session there:
  ```bash
  wsl -d Ubuntu
  tmux new -s work
  claude
  ```

If the installer prints `systemd user session is not active; skipping service setup`, your distribution has systemd turned off. Turn it on with these lines in `/etc/wsl.conf`, run `wsl --shutdown` in PowerShell, and run `install.bat` again:

```ini
[boot]
systemd=true
```

To remove it, run `uninstall.bat`. It accepts `-KeepStt` (keep the Voice STT plugin), `-KeepConfig`, `-Purge`, and `-NonInteractive`.

#### Windows with Docker

Install [Docker Desktop](https://docs.docker.com/desktop/setup/install/windows-install/) with the WSL2 backend and follow the [Docker](#docker-windows-linux-macos) section. No Linux distribution, Go, or Rust is needed on your side. The trade-off is that your agents run inside the container, so read [Run agents inside the container](#run-agents-inside-the-container) first.

### Installer options

```bash
./install.sh --with-stt          # Also install the Voice STT plugin for Thai (see below)
./install.sh --non-interactive   # Keep existing .env or create from template without prompts
./install.sh --no-systemd        # Build and configure without installing a systemd service
./uninstall.sh                   # Stop service, remove binary, and prompt to remove config
./uninstall.sh --purge           # Remove everything including ~/.config/remote-cli-harness without prompting
./uninstall.sh --keep-config     # Remove binary and service while keeping ~/.config/remote-cli-harness
```

`INSTALL_DIR` and `CONFIG_DIR` move the binary and the config directory, for example `CONFIG_DIR=~/harness ./install.sh`. `./uninstall.sh` does not remove the Voice STT plugin. Run `./install-stt.sh --uninstall` for that.

### Updating

Run `/status` in Telegram to see your running commit and whether a newer commit is available on `main`. To update a native or WSL2 installation (keeps your `.env` and restarts the service):

```bash
remote-cli-harness update
```

Pass `--with-stt` to also update `typhoon-asr`, or `--force` to rebuild even if already up to date. On Docker, run `docker compose pull && docker compose up -d --build` from the host.

## Docker (Windows, Linux, macOS)

The image carries the whole stack: the daemon, `tmux`, `ffmpeg`, `typhoon-asr`, and the exported `typhoon-asr-edge` model. You need nothing but Docker, and the [Voice STT plugin](#voice-stt-plugin-recommended-for-thai) is part of every Docker install. It still opens no port and still connects to Telegram outbound only. The daemon sees the `tmux` sessions of its container, never those of your host.

The image takes 1.06 GB. From scratch the build took 5 minutes 24 seconds on an Intel Core i3-4150 (2 cores, 4 threads), with the Rust engine as the longest step. Later builds reuse the cached layers.

Three places hold state:

- **Config**: The `.env` file lives in the Docker volume `remote-cli-config`, at `/root/.config/remote-cli-harness/.env` inside the container. It is created from `.env.example` on first start, with `STT_BIN` and `STT_MODEL` already set for the container paths.
- **Workspace**: `/workspace` inside the container is a folder of yours on the host, the repository folder by default. `tmux` sessions start there.
- **Everything else** you add to the running container, such as an agent CLI and its login, stays in the container. It survives `docker compose restart` and a Docker Desktop restart, and is gone when the container is recreated.

### Start the container

```bash
git clone https://github.com/chunnylab/remote-cli-harness.git
cd remote-cli-harness
docker compose up -d --build
docker exec -it remote-cli-harness remote-cli-harness setup
docker compose restart
docker logs -f remote-cli-harness
```

1. `docker compose up -d --build` builds the image and starts the container `remote-cli-harness`. With no bot token yet, the container stays up without the bot and prints the next two commands in its log.
2. The setup wizard asks for the bot token, detects your Chat ID, sets the allowed harnesses, and generates the MFA secret. Each step is described under [Interactive setup CLI](#interactive-setup-cli). Answer `n` when it asks to restart the systemd service, since a container has none.
3. `docker compose restart` starts the bot with the saved config.

Two settings change what gets built and mounted. Set them in the shell before `docker compose up -d --build`:

```bash
AGENT_PACKAGES="git curl nodejs npm" docker compose up -d --build   # extra Debian packages for your agents
WORKSPACE_DIR=/home/me/projects docker compose up -d               # agents work in this host folder
```

```powershell
$env:AGENT_PACKAGES = "git curl nodejs npm"; docker compose up -d --build   # PowerShell
$env:WORKSPACE_DIR = "C:/dev/my-project"; docker compose up -d
```

`AGENT_PACKAGES` is the way to give your agents their base tools, because the default image has only `tmux`, `ffmpeg`, `nano`, and the bot. Debian 12 supplies Node.js 18 and npm 9.

### Run agents inside the container

Open a shell in the container and start a `tmux` session there, as on any Linux machine:

```bash
docker exec -it remote-cli-harness bash
tmux new -s work
claude
```

The session keeps running after you close the shell, because the container does. Send `/sessions` in Telegram and attach to `work`.

This is the trade-off of Docker: the agents run inside the container, so their CLI and login have to be installed there, and `tmux` sessions end whenever the container restarts or is recreated. A container is recreated by `docker compose down`, by `docker compose up` after the image changed, and by a change to `WORKSPACE_DIR` or `AGENT_PACKAGES`. For daily agent work on Windows, [WSL2](#windows-with-wsl2) saves that reinstall.

### Change the configuration later

The wizard again, in three commands:

```bash
docker compose stop
docker compose run --rm remote-cli-harness setup
docker compose up -d
```

Stop the container first: while the wizard detects a Chat ID it polls Telegram, and the running bot polls the same updates.

Or edit the file by hand in `nano`, then restart:

```bash
docker exec -it remote-cli-harness nano /root/.config/remote-cli-harness/.env
docker compose restart
```

### Day-to-day commands

```bash
docker logs -f remote-cli-harness                          # follow the bot's log
docker compose restart                                    # apply a config change
docker compose stop && docker compose start               # stop and start, config and workspace kept
docker compose run --rm remote-cli-harness detect-chat-id # find a Chat ID (stop the bot first)
git pull && docker compose up -d --build                  # update to the latest version
docker compose down -v                                    # remove the container and its config volume
```

`docker compose down -v` keeps your workspace folder, since that is a bind mount.

## Interactive setup CLI

Run the built-in setup wizard anytime to configure or update your bot settings:

```bash
remote-cli-harness setup
```

What `remote-cli-harness setup` handles interactively:

1. **Bot token verification**: Validates `TELEGRAM_BOT_TOKEN` live against Telegram `getMe` and registers the bot's `/` command menu (`setMyCommands`).
2. **Automatic Chat ID detection**: Type `auto` (or press Enter when unset) and send any message to your bot in Telegram; the CLI captures your Chat ID automatically without manual restarts.
3. **Harness discovery**: Detects programs currently running inside local `tmux` panes and prompts for `SAY_PROGRAMS`.
4. **TOTP MFA generation**: Generates a Base32 `TOTP_SECRET` directly in Go (no Python or OpenSSL required) and prints the `otpauth://` URI for your authenticator app.
5. **Safe save and service restart**: Writes `~/.config/remote-cli-harness/.env` atomically with `0600` permissions and offers to restart `remote-cli-harness.service`.

Pass `--env /path/to/.env` to target a custom config file. The wizard needs an interactive terminal and exits when its input is closed.

On WSL2 run it inside Ubuntu. On Docker the bot itself runs in the container, so:

```bash
docker exec -it remote-cli-harness remote-cli-harness setup        # token, harnesses, MFA
docker compose stop && docker compose run --rm remote-cli-harness setup   # also to detect a Chat ID, see Docker above
```

## Step-by-step setup

The commands below are the native ones. Run them inside Ubuntu on WSL2. On Docker, run the CLI as `docker exec -it remote-cli-harness remote-cli-harness <command>`, restart with `docker compose restart`, and find the config file at `/root/.config/remote-cli-harness/.env` inside the container. The [setup wizard](#interactive-setup-cli) covers steps 1 to 4 in one pass.

### 1. Create a Telegram bot

1. Open [@BotFather](https://t.me/BotFather) in Telegram and send `/newbot`.
2. Choose a display name and username.
3. Copy the HTTP API token into `TELEGRAM_BOT_TOKEN` in `~/.config/remote-cli-harness/.env`.

On startup, `remote-cli-harness` registers its command menu via `setMyCommands` so Telegram displays an interactive `/` command list automatically.

### 2. Find your Group or DM Chat ID (`detect-chat-id` or `/whoami`)

To find a Telegram Group or DM Chat ID anytime (even after another Chat ID is already configured), run the standalone detector:

```bash
remote-cli-harness detect-chat-id
```

Add the bot to your Telegram Group, send any message there, and `detect-chat-id` prints the Chat ID and offers to save it to `~/.config/remote-cli-harness/.env` (automatically pausing the service while polling so there is no conflict).

On Docker it has to run without the bot polling at the same time:

```bash
docker compose stop
docker compose run --rm remote-cli-harness detect-chat-id
docker compose up -d
```

Alternatively, if `TELEGRAM_ALLOWED_CHAT_IDS=` is empty in `~/.config/remote-cli-harness/.env`:

1. Start `remote-cli-harness` (or run `systemctl --user restart remote-cli-harness.service`).
2. Send `/whoami` to your bot in Telegram (in the Group or DM).
3. Copy the returned `Chat ID` into `TELEGRAM_ALLOWED_CHAT_IDS` in `~/.config/remote-cli-harness/.env`:
   ```env
   TELEGRAM_ALLOWED_CHAT_IDS=-1001234567890
   ```
4. Restart `remote-cli-harness`:
   ```bash
   systemctl --user restart remote-cli-harness.service
   ```

### 3. Configure allowed harnesses (`SAY_PROGRAMS`)

List the executable names of the CLI coding agents you run inside `tmux`, separated by commas. Check what `tmux` reports for a running pane with:

```bash
tmux list-panes -a -F "#{session_name} | #{pane_current_command}"
```

Add those program names to `SAY_PROGRAMS` in `~/.config/remote-cli-harness/.env`:

```env
SAY_PROGRAMS=claude,agy,codex,opencode
```

### 4. Set up MFA (TOTP) for `/unlock` (optional, recommended)

You only need `/unlock` if you want to send input to non-harness panes such as a plain `bash` or `zsh` shell. If you ran `./install.sh` interactively, a secret was generated for you.

To generate one manually:

```bash
python3 -c "import secrets,base64;print(base64.b32encode(secrets.token_bytes(20)).decode())"
```

Put the output in `TOTP_SECRET` in `~/.config/remote-cli-harness/.env`, then add that Base32 key to your authenticator app (Google Authenticator, 1Password, Bitwarden, or Authy) as a time-based 6-digit SHA1 key with a 30-second period.

### 5. Multi-session mode with Telegram Forum Topics (recommended)

`remote-cli-harness` supports up to 5 concurrent attached sessions:

1. Create a Telegram supergroup, enable **Topics**, add your bot as an administrator with **Manage Topics** and **Delete Messages** permissions, and add the group's Chat ID (via `/whoami`) to `TELEGRAM_ALLOWED_CHAT_IDS`.
2. Send `/sessions` (or `/attach <session>`) in the main chat. The bot automatically creates a dedicated topic named after the session and streams its live screen there.
3. Open that topic and type directly to send input to that `tmux` session. Prefix with `//` to forward a slash command (for example, `//compact` sends `/compact`).
4. Tap **Close & Clear** (`/close`) to stop streaming, clear the live screen message, and delete the topic completely (without killing the `tmux` session).

If you use a private DM chat instead of a Forum group, `/attach <session>` streams directly in the main chat (or in `WATCH_TOPIC_ID` if set) and lets you type directly until you `/close`.

## Manual installation

If you prefer not to use `./install.sh`:

```bash
# 1. Clone the repository and build the binary
git clone https://github.com/chunnylab/remote-cli-harness.git
cd remote-cli-harness
go build -o ~/.local/lib/remote-cli-harness/remote-cli-harness .

# 2. Create config
mkdir -p ~/.config/remote-cli-harness
chmod 700 ~/.config/remote-cli-harness
cp .env.example ~/.config/remote-cli-harness/.env
chmod 600 ~/.config/remote-cli-harness/.env
# Edit ~/.config/remote-cli-harness/.env and fill in TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_CHAT_IDS

# 3. Run in the foreground
~/.local/lib/remote-cli-harness/remote-cli-harness
```

To run as a background `systemd` user service on Linux, create `~/.config/systemd/user/remote-cli-harness.service`:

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

Then enable and start it:

```bash
systemctl --user daemon-reload
systemctl --user enable --now remote-cli-harness.service
```

If you want the user service to keep running after you log out of SSH, enable linger once:

```bash
loginctl enable-linger "$USER"
```

## Voice STT plugin (recommended for Thai)

Send a voice note or an audio file to your bot in Telegram and `remote-cli-harness` transcribes it on your own machine, then types the text into the attached `tmux` session. With no session attached, it replies with the transcript instead. The audio never leaves your machine.

### Why Typhoon ASR

The plugin uses [`typhoon-asr`](https://github.com/pongib/typhoon-asr-inference), a Rust inference engine for the Thai [Typhoon ASR](https://huggingface.co/typhoon-ai/typhoon-asr-edge) models by [typhoon-ai](https://huggingface.co/typhoon-ai). It runs on CPU with no GPU and no Python at run time, and I recommend it to Thai users for four reasons:

1. **Accuracy**: The engine decodes the same checkpoint NeMo does. Upstream reports a character error rate of 6.29 %, 8.08 %, and 9.36 % for `typhoon-asr-edge` on three public Thai test sets (gs2_bench, TVSpeech, thai-contextasr-bench), within 0.1 of NeMo's own result.
2. **Speed**: A 29 second clip transcribes in about 2.1 seconds on a 4-thread desktop CPU, roughly 14 times faster than real time.
3. **Low resources**: The model directory is 128 MB and one transcription peaks at 315 MB of memory. A loaded model needs 0.27 seconds.
4. **On demand**: `typhoon-asr` starts when a voice note arrives and exits when the transcript is ready. Between voice notes it holds no memory and uses no CPU, so the plugin adds nothing to the idle footprint of the daemon.

These are my measurements from December 3, 2026 on an Intel Core i3-4150 (2 cores, 4 threads) using the portable f32 kernels, since this CPU has no AMX:

| Measurement | Result |
|---|---|
| 6 clips from the public TVSpeech test set (173 s of speech) | 7.1 % character error rate, 12.3 s total transcription time |
| Peak memory of one transcription (`/usr/bin/time -v`) | 315 MB |
| Three voice notes sent through Telegram | 5 s note in 0.66 s, 14 s note in 1.00 s, 23 s note in 1.92 s (download, conversion, and model load included) |

One limit to know: English words inside Thai speech come out in Thai spelling, and rare ones come out wrong. One test clip with `disrupt` and `oligopoly` scored 15.3 %, while the other five scored between 4.5 % and 7.4 %. Keyword boosting fixes the words you list: with `STT_KEYWORDS=disrupt = ดิสรับ | ดิสรัปต์,think tank = ติงแตง`, both came out as `disrupt` and `think tank`, at about 18 ms per clip.

The installer picks the `typhoon-asr-edge` model (33M parameters) by default. `--model realtime` (115M) is available but not better for this plugin: it has a higher error rate on 2 of the 3 test sets (8.34 % and 10.36 %), its checkpoint is 462 MB instead of 133 MB, and it has no CTC head, so `STT_KEYWORDS` has no effect on it.

### Setup

The plugin comes three ways:

- **Docker**: Already inside the image and enabled in the config on first start. Nothing to install.
- **Windows with WSL2**: `install.bat` installs it by default. Pass `-NoStt` to skip it.
- **Linux and macOS**:

```bash
./install.sh --with-stt   # during a new install
./install-stt.sh          # add the plugin to an existing install
```

`install-stt.sh` needs `ffmpeg`, `curl`, and `git`, and does the following:

1. Fetches the engine source at one pinned commit (`0974c69` of `typhoon-asr-inference`, the one I measured) and builds `typhoon-asr` with Rust (`cargo`), or inside the `rust:1.90-bookworm` Docker image when Rust is not installed. It offers to install Rust when neither is present. The native build took 1 minute 21 seconds on a 12-thread machine.
2. Downloads the `typhoon-asr-edge` checkpoint (133 MB) from Hugging Face, checks its SHA-256, and stops with an error if Hugging Face serves a different file. It then exports it to `~/.local/share/typhoon-asr/models/typhoon-asr-edge`. This is the only step that uses Python, through `uv` or a `python3` that already has `torch`, `numpy`, `safetensors`, `sentencepiece`, and `pyyaml`.
3. Writes `STT_BIN` and `STT_MODEL` to `~/.config/remote-cli-harness/.env` and restarts `remote-cli-harness.service`.

Other flags: `--force` rebuilds the binary and re-exports the model, `--yes` installs missing dependencies without prompting, `--skip-restart` leaves the service alone, and `--uninstall` removes the binary, the models, and every `STT_*` setting from `.env`.

### How a voice note is processed

1. The daemon downloads the file from Telegram into a temporary directory, which it deletes afterwards.
2. `ffmpeg` converts it to 16 kHz mono WAV and splits it into 25 second chunks (`STT_CHUNK_SECONDS`). The model attends over the whole input, so its cost grows faster than the audio length, and chunking keeps each pass short.
3. One `typhoon-asr transcribe --model <STT_MODEL>` call takes every chunk, so the model loads once per message. Each chunk returns one JSON line.
4. The daemon joins the lines into one text and sends it through the same path as a typed message, including the `SAY_PROGRAMS` guard. The whole step has a 2 minute timeout.

To test, send `/status` in Telegram and look for `Voice STT: on-demand (typhoon-asr: typhoon-asr-edge)`, then send a voice note while a session is attached.

### Check that your install matches the one measured above

On December 3, 2026 I ran every install path from a clean state and compared the model directory with the install these numbers come from: `install-stt.sh` on Linux, `install-stt.sh` inside WSL2 on Windows, and the Docker build. All six model files were byte for byte the same in each, and the binaries returned the same transcript for every test clip. The checkpoint is the one upstream records for `typhoon-asr-edge`, with SHA-256 `5a66e44bf6467c91ca01898cd166c7c57dc1482f5da66026fc87102fd78aa3b9`. `install-stt.sh` now checks that hash and the Docker build checks it too, so a newer checkpoint on Hugging Face stops the install instead of producing a model nobody measured.

Your install matches when this command prints the same hash:

```bash
# Linux, WSL2, macOS
sha256sum ~/.local/share/typhoon-asr/models/typhoon-asr-edge/model.safetensors
# Docker
docker exec remote-cli-harness sha256sum /opt/typhoon-asr/models/typhoon-asr-edge/model.safetensors
# both print:
# b8c0092a3bc1a9f900614ca077f8dcd625c1649949f48cfe739498ee91c13306
```

On macOS, use `shasum -a 256`. A different hash means the model was exported from a checkpoint other than the one these numbers were measured on. Transcription still works, but the error rate above may no longer hold.

## Using tmux sessions from Telegram

### Recommended use and limitations

Use `remote-cli-harness` primarily for sending text prompts to CLI coding harnesses such as Claude Code or Antigravity CLI and monitoring their output.

From the developer's testing, trying to write code in `vim` over this bridge hits many bugs, and it is not suitable for manual debugging or interactive terminal editing. Stick to prompting agent harnesses as the main workflow.

Start a named `tmux` session on your host and launch your CLI coding agent inside it:

```bash
tmux new -s work
claude
```

Then open Telegram and send `/start` or `/sessions` for interactive quick-action cards, or use any command directly:

| Command | Description |
|---|---|
| `/sessions` | Show an interactive card of all `tmux` sessions with one-tap attach buttons (alias: `/ls`) |
| `/attach <session>` | Attach live screen view to `<session>` (creates a dedicated topic in Forum groups) |
| `/close [session\|all]` | Stop streaming, clear the live screen, and delete the session topic (keeps `tmux` running) |
| `/active` | Show all currently attached live sessions with Close buttons |
| `/peek <session> [lines]` | Capture the last 1 to 300 lines from a session without attaching (default: 80) |
| `/send <session> <text>` | Type a single line into `<session>` and press Enter (exits copy mode first) |
| `/unlock <6-digit-code>` | Unlock input for non-harness panes for `UNLOCK_MINUTES` using your authenticator app |
| `/lock` | Re-lock non-harness panes immediately |
| `/whoami` | Show the current Chat ID and Topic ID |
| `/clear` | Delete recent messages in the current chat or topic (use `//clear` to send `/clear` to the agent) |
| `/status` | Show uptime, memory usage, active streams, and configured harnesses |
| `/help` | Show the interactive command card |

While attached to a session:

- **Direct typing**: Plain messages in that chat or topic go straight to the attached `tmux` session, and the bot deletes your message so the live screen stays pinned at the bottom.
- **Slash commands**: Prefix with `//` to send a slash command to the agent inside `tmux` (for example, `//clear` sends `/clear`).
- **Quick-action buttons**: Each live screen includes `Enter`, `Tab`, `Esc`, `Ctrl+C`, arrow keys (`↑`, `↓`, `←`, `→`), and `Close & Clear` buttons.
- **Formatting**: Every message is sent as Telegram HTML. `/peek` and the live screen sit in a monospaced block so columns stay aligned, and the bot's own cards use bold titles and inline code. Telegram applies its 4096-character limit after parsing, so escaping `<`, `>`, and `&` in a capture costs nothing.
- **Rate-limit handling**: Edits occur only when non-animation output changes (plus a 30-second heartbeat for spinners and timers), scale with the number of concurrent streams, and automatically honor Telegram HTTP 429 `retry_after` responses.

## Configuration reference

`remote-cli-harness` loads `~/.config/remote-cli-harness/.env` first, then `./.env` in the working directory. Environment variables already set in the shell take precedence. On Docker the first file is the one in the config volume, and the second is `/workspace/.env`, so a `.env` in your workspace folder can fill in values the config volume leaves unset.

| Variable | Default | Description |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | (required) | Bot token from `@BotFather` |
| `TELEGRAM_ALLOWED_CHAT_IDS` | (empty) | Comma-separated numeric Telegram chat IDs allowed to use the bot |
| `SAY_PROGRAMS` | `claude` (`*` in `.env.example`) | Comma-separated harness program names allowed to receive input without `/unlock`, or `*` for all |
| `UNLOCK_MINUTES` | `10` | Duration of one `/unlock` in minutes (`1` to `120`) |
| `TOTP_SECRET` | (empty) | Base32 TOTP secret (at least 16 chars) for `/unlock` MFA |
| `WATCH_TOPIC_ID` | `0` (auto/main chat) | Optional fallback topic ID when dynamic topic creation is unavailable |
| `STT_BIN` | `typhoon-asr` on `PATH` | Path to the `typhoon-asr` binary (set by `install-stt.sh` and by the Docker image) |
| `STT_MODEL` | (empty) | Model directory for `typhoon-asr`. Voice transcription is off until this is set or `STT_CMD` is used |
| `STT_KEYWORDS` | (empty) | Comma-separated names for Typhoon keyword boosting, for example `tmux,claude,docker` or `Linux = ลินุกซ์` for a word said differently from how it is written. Needs a model with a CTC head, such as `typhoon-asr-edge` |
| `STT_CHUNK_SECONDS` | `25` | Length of the WAV chunks a long voice note is split into |
| `STT_CMD` | (empty) | Custom shell command that receives a 16 kHz mono WAV path (or `{wav}` placeholder) and prints the transcript. Overrides `STT_BIN` and `STT_MODEL` |

## Verification and troubleshooting

Run the full test suite (including `internal/tmuxremote`) with the race detector:

```bash
go test -race ./...
```

Check service status and live logs. On Linux and in WSL2:

```bash
systemctl --user status remote-cli-harness.service
journalctl --user -u remote-cli-harness.service -f
```

On Docker, where there is no systemd:

```bash
docker compose ps
docker logs -f remote-cli-harness
```

In both cases `/status` in Telegram shows uptime, memory, attached streams, and whether voice transcription is on.

Common issues:

- **`tmux error: no server running`**: No `tmux` session exists yet under your user account. Start one with `tmux new -s work`. On Docker, start it inside the container with `docker exec -it remote-cli-harness tmux new -s work`.
- **Bot ignores messages**: Check the log for `Blocked unauthorized chat_id=...` and add that ID to `TELEGRAM_ALLOWED_CHAT_IDS`.
- **Input refused with unlock message**: The active pane is running a program not in `SAY_PROGRAMS` (for example `bash`). Either add the program to `SAY_PROGRAMS` or send `/unlock <6-digit-code>`.
- **`/sessions` on Docker lists nothing**: The daemon sees the container's `tmux` sessions only. Start the session inside the container, not on your host.
- **Docker log ends with `TELEGRAM_BOT_TOKEN is not set`**: The container is up and waiting for its config. Run `docker exec -it remote-cli-harness remote-cli-harness setup`, then `docker compose restart`.
- **WSL2: the bot stops answering**: WSL2 was shut down, which happens after a Windows restart. Run `wsl -d Ubuntu` to start it again.

## Feedback

Report a bug or share an idea with the [feedback form](https://script.google.com/macros/s/AKfycbxBYVSK8k6ia-IIxLrtlwMfz8ajjchtNa9fY1WnZ42DgF5B7C6xk0DtvBTNshyHQwK8/exec). It is an Apps Script web app that writes each submission to a Google Sheet. The source and deploy steps are in [`feedback/`](feedback/README.md) if you want to run your own. GitHub Issues work too.

## Related

- [`chunnylab/tmux-remote`](https://github.com/chunnylab/tmux-remote): Standalone Go library version of the tmux remote engine if you want to embed it in your own bot.
