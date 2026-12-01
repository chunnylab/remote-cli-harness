# remote-cli-harness

`remote-cli-harness` lets you monitor and control any CLI coding agent harness (Claude Code, Antigravity CLI, Codex, OpenCode, Aider, or any other terminal agent) running inside local `tmux` sessions directly from your phone. Telegram is supported today, and the architecture is kept independent of any single harness or model provider.

## Why this exists

Controlling long-running CLI coding agents from a phone has three recurring friction points:

1. **Mobile SSH is slow and fragile**: Under normal SSH security setups (keys, passphrases, 2FA, VPN), logging in and re-attaching to a session can take a minute. Worse, backgrounding the SSH app on a phone often drops the connection and forces a full re-login.
2. **Each harness requires its own remote UI**: Every coding agent ships a different web dashboard or mobile companion app, so switching harnesses means juggling separate tools.
3. **Built-in remote features break with custom models**: For example, if you run Claude Code against a custom model provider such as Z.AI's GLM, its built-in remote feature stops working.

`remote-cli-harness` removes all three by bridging local `tmux` sessions to Telegram (built on [`chunnylab/tmux-remote`](https://github.com/chunnylab/tmux-remote)). You open Telegram, check live progress (`/watch`, `/tail`), and send instructions (`/say`) immediately without SSH logins or dropped sessions.

To keep your workstation safe if your Telegram account is ever compromised or exploited, direct `/say` input is allowed only when the target pane is running an allowlisted coding harness (`SAY_PROGRAMS`). If the pane is running a plain shell (`bash`, `zsh`) or any other program, `/say` refuses input until you verify with a 6-digit MFA (TOTP) code via `/unlock`.

Optional modules for on-demand Hermes CLI turns, scheduled daily briefs, and a Gmail IMAP IDLE watcher are also included and stay disabled unless configured.

## Security model

1. **Chat ID allowlist**: Messages from any chat not listed in `TELEGRAM_ALLOWED_CHAT_IDS` are ignored and logged. When `TELEGRAM_ALLOWED_CHAT_IDS` is empty, only `/whoami` responds so you can safely discover your chat ID.
2. **Harness allowlist for `/say`**: `/say` types directly only into panes running programs listed in `SAY_PROGRAMS` (default: `claude,agy`). Any other program, including plain shells like `bash` or `zsh`, requires `/unlock`.
3. **MFA (TOTP) unlock with lockout**: `/unlock <code>` validates a 30-second RFC 6238 TOTP code from your authenticator app (with +/-1 step clock skew tolerance) and unlocks non-harness panes for `UNLOCK_MINUTES` (1 to 120 minutes). Five consecutive wrong codes lock `/unlock` for 10 minutes.
4. **Exact session matching and log hygiene**: Session names are restricted to `[A-Za-z0-9_-]+` and verified with `tmux has-session -t =<name>` so a prefix never hits the wrong session. The Telegram bot token is stripped from HTTP error logs before reaching the journal.

## Prerequisites

- **Go 1.24 or newer** ([go.dev/dl](https://go.dev/dl/))
- **tmux** installed and running under the same user account as `remote-cli-harness`
- **A Telegram bot token** created via [@BotFather](https://t.me/BotFather)
- Optional: `python3` or `openssl` + `base32` to generate a TOTP secret for `/unlock`

## Quick install

Clone the repository and run the installer:

```bash
git clone https://github.com/chunnylab/remote-cli-harness.git
cd remote-cli-harness
./install.sh
```

What `./install.sh` does:

1. Verifies Go 1.24+ and `tmux`.
2. Builds the binary (fetching `github.com/chunnylab/tmux-remote` automatically) and installs it to `~/.local/lib/remote-cli-harness/remote-cli-harness`.
3. Creates `~/.config/remote-cli-harness/.env` (`0600` permissions) and walks you through setting `TELEGRAM_BOT_TOKEN`, `TELEGRAM_ALLOWED_CHAT_IDS`, `SAY_PROGRAMS`, `TOTP_SECRET`, and `WATCH_TOPIC_ID`. If `.env` already exists, it is left untouched.
4. On Linux with an active `systemd --user` session, installs, enables, and starts `remote-cli-harness.service`.

Useful flags:

```bash
./install.sh --non-interactive   # Keep existing .env or create from template without prompts
./install.sh --no-systemd        # Build and configure without installing a systemd service
./install.sh --uninstall         # Stop service and remove binary (keeps ~/.config/remote-cli-harness)
```

## Step-by-step setup

### 1. Create a Telegram bot

1. Open [@BotFather](https://t.me/BotFather) in Telegram and send `/newbot`.
2. Choose a display name and username.
3. Copy the HTTP API token into `TELEGRAM_BOT_TOKEN` in `~/.config/remote-cli-harness/.env`.

### 2. Find your Chat ID with `/whoami`

If you do not know your numeric Telegram chat ID yet:

1. Leave `TELEGRAM_ALLOWED_CHAT_IDS=` empty in `~/.config/remote-cli-harness/.env`.
2. Start `remote-cli-harness` (or run `systemctl --user restart remote-cli-harness.service`).
3. Send `/whoami` to your bot in Telegram.
4. Copy the returned `Chat ID` into `TELEGRAM_ALLOWED_CHAT_IDS` in `~/.config/remote-cli-harness/.env`:
   ```env
   TELEGRAM_ALLOWED_CHAT_IDS=123456789
   ```
5. Restart `remote-cli-harness`:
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

You only need `/unlock` if you want `/say` to type into non-harness panes such as a plain `bash` or `zsh` shell. If you ran `./install.sh` interactively, a secret was generated for you.

To generate one manually:

```bash
python3 -c "import secrets,base64;print(base64.b32encode(secrets.token_bytes(20)).decode())"
```

Put the output in `TOTP_SECRET` in `~/.config/remote-cli-harness/.env`, then add that Base32 key to your authenticator app (Google Authenticator, 1Password, Bitwarden, or Authy) as a time-based 6-digit SHA1 key with a 30-second period.

### 5. Set up a dedicated `/watch` topic (optional)

By default, `/watch` posts and edits its live screen inside the main chat. Typing other commands pushes that message upward.

To pin `/watch` to its own topic:

1. Enable Topics on your bot (or use a Telegram group with Topics enabled and add your bot).
2. Open the topic you want to use for live screens and send `/whoami`.
3. Copy the printed `Topic ID` into `WATCH_TOPIC_ID` in `~/.config/remote-cli-harness/.env` and restart the service.

While `/watch` is active in that topic, plain messages (without a leading `/`) and `/say` without a session name are sent directly to the watched session, and the bot deletes your sent messages so the live screen stays at the bottom.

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

## Using tmux sessions from Telegram

Start a named `tmux` session on your host and launch your CLI coding agent inside it:

```bash
tmux new -s work
claude
```

Then monitor and control it from Telegram:

| Command | Description |
|---|---|
| `/ls` | List all `tmux` panes with session name, running program, and working directory |
| `/tail <session> [lines]` | Capture the last 1 to 300 lines from a session (default: 80) |
| `/watch <session>` | Stream the session screen by editing one message in place every 2 seconds when content changes |
| `/stop` | Stop the active `/watch` stream |
| `/say <session> <text>` | Type a single line into `<session>` and press Enter (exits copy mode first) |
| `/unlock <6-digit-code>` | Unlock `/say` for non-harness panes for `UNLOCK_MINUTES` using your authenticator app |
| `/lock` | Re-lock non-harness panes immediately |
| `/whoami` | Show the current Chat ID and Topic ID (when sent in a topic) |
| `/status` | Show uptime, memory usage, and enabled features |
| `/help` | Show all available commands |

How `/watch` handles Telegram rate limits:

- Edits happen only when non-animation pane output changes, plus a 30-second heartbeat for spinners and timers.
- If Telegram returns HTTP 429 (`retry_after`), `/watch` waits the requested duration and backs off its edit interval (up to 10 seconds), then gradually returns toward 2 seconds after 30 minutes without a 429.
- `/watch` stops when you send `/stop`, start another `/watch`, or hit 5 consecutive minutes of `tmux` or Telegram errors.

## Configuration reference

`remote-cli-harness` loads `~/.config/remote-cli-harness/.env` first, then `./.env` in the working directory. Environment variables already set in the shell take precedence. Paths starting with `~/` are expanded automatically.

### Required for remote tmux sessions

| Variable | Default | Description |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | (required) | Bot token from `@BotFather` |
| `TELEGRAM_ALLOWED_CHAT_IDS` | (empty) | Comma-separated numeric Telegram chat IDs allowed to use the bot |

### tmux bridge settings

| Variable | Default | Description |
|---|---|---|
| `SAY_PROGRAMS` | `claude` (`claude,agy` in `.env.example`) | Comma-separated harness program names `/say` can type into without `/unlock` |
| `UNLOCK_MINUTES` | `10` | Duration of one `/unlock` in minutes (`1` to `120`) |
| `TOTP_SECRET` | (empty) | Base32 TOTP secret (at least 16 chars) for `/unlock` MFA |
| `WATCH_TOPIC_ID` | `0` (main chat) | Telegram topic ID where `/watch` displays its live screen |

### Optional: Hermes CLI, Cron briefs, and Gmail IMAP IDLE

Leave these unset if you only want remote `tmux` session control.

| Variable | Default | Description |
|---|---|---|
| `HERMES_BIN` | `~/.local/bin/hermes` | Path to the Hermes CLI binary for non-tmux messages and `/brief` |
| `HERMES_REASONING` | `low` | Default reasoning level (`low`, `high`, `max`) |
| `HERMES_TOOLSETS` | `google-workspace,memory,todo,session_search` | Toolsets passed to Hermes CLI via `-t` |
| `HERMES_TIMEOUT_SEC` | `180` | Timeout per Hermes CLI turn in seconds (minimum `11`) |
| `LOG_DIR` | `~/.config/remote-cli-harness/logs` | Directory for Hermes decision logs (`/logs`) |
| `CRON_TIMES` | (empty) | Comma-separated local 24h `HH:MM` times to run scheduled `/brief` |
| `CRON_PROMPT` | built-in brief prompt | Custom prompt used when IMAP is not configured |
| `IMAP_HOST` | `imap.gmail.com:993` | IMAP TLS server host and port |
| `IMAP_EMAIL` | (empty) | Gmail address for read-only IMAP IDLE urgent alerts and `/brief` |
| `IMAP_APP_PASSWORD` | (empty) | Gmail App Password (16 characters, requires Google 2FA) |
| `RULES_PATH` | `~/.config/remote-cli-harness/rules.json` | JSON rules for urgent email matching (copy from `rules.example.json`) |

Optional Hermes commands (when `HERMES_BIN` is installed):

- `/brief`: Summarize unread emails and today's calendar
- `/logs [count|today|YYYY-MM-DD|search <keyword>]`: Inspect saved Hermes decision logs
- `/new`: Start a fresh Hermes conversation session
- `/reasoning <low|high|max>`: Change reasoning effort for subsequent turns

## Verification and troubleshooting

Run the test suite with the race detector:

```bash
go test -race ./...
```

Check service status and live logs on Linux:

```bash
systemctl --user status remote-cli-harness.service
journalctl --user -u remote-cli-harness.service -f
```

Common issues:

- **`tmux error: no server running`**: No `tmux` session exists yet under your user account. Start one with `tmux new -s work`.
- **Bot ignores messages**: Check `journalctl --user -u remote-cli-harness.service -n 30` for `Blocked unauthorized chat_id=...` and add that ID to `TELEGRAM_ALLOWED_CHAT_IDS`.
- **`/say` refused with unlock message**: The active pane is running a program not in `SAY_PROGRAMS` (for example `bash`). Either add the program to `SAY_PROGRAMS` or send `/unlock <6-digit-code>`.
- **Test IMAP unread detection without Telegram**: Run `remote-cli-harness -check-inbox`.
