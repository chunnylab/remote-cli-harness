# hermes-agent

`hermes-agent` is a Go daemon that connects a Telegram bot to local `tmux` sessions on your Linux or macOS machine. It lets you inspect running sessions (`/ls`, `/tail`), watch a pane update live (`/watch`), and send prompts into terminal agents such as Claude Code or Antigravity CLI (`/say`) directly from your phone without opening SSH.

It also includes optional modules for on-demand Hermes CLI turns, scheduled daily briefs, and a Gmail IMAP IDLE watcher. All optional modules stay off unless you configure them.

## Security model

Controlling local `tmux` sessions over Telegram means your Telegram account can type on your machine. `hermes-agent` enforces four safeguards:

1. **Chat ID allowlist**: Messages from any chat not listed in `TELEGRAM_ALLOWED_CHAT_IDS` are ignored and logged. When `TELEGRAM_ALLOWED_CHAT_IDS` is empty, only `/whoami` responds so you can discover your chat ID safely.
2. **Program allowlist for `/say`**: `/say` can type directly into panes running programs listed in `SAY_PROGRAMS` (default: `claude,agy`). Typing into any other program, including plain shells like `bash` or `zsh`, is refused until you unlock with a 6-digit TOTP code.
3. **TOTP unlock with lockout**: `/unlock <code>` validates a 30-second RFC 6238 TOTP code from your authenticator app (with +/-1 step clock skew tolerance) and unlocks non-agent panes for `UNLOCK_MINUTES` (1 to 120 minutes). Five consecutive wrong codes lock `/unlock` for 10 minutes.
4. **Exact session matching and log hygiene**: Session names are restricted to `[A-Za-z0-9_-]+` and verified with `tmux has-session -t =<name>` so a prefix never hits the wrong session. The Telegram bot token is stripped from HTTP error logs before reaching the journal.

## Prerequisites

- **Go 1.24 or newer** ([go.dev/dl](https://go.dev/dl/))
- **tmux** installed and running on the same user account as `hermes-agent`
- **A Telegram bot token** created via [@BotFather](https://t.me/BotFather)
- Optional: `python3` or `openssl` + `base32` to generate a TOTP secret for `/unlock`

## Quick install

Clone the repository and run the installer:

```bash
git clone https://github.com/chunnylab/hermes-agent.git
cd hermes-agent
./install.sh
```

What `./install.sh` does:

1. Verifies Go 1.24+ and `tmux`.
2. Builds the binary (fetching `github.com/chunnylab/tmux-remote` automatically) and installs it to `~/.local/lib/hermes-agent/hermes-agent`.
3. Creates `~/.config/hermes-agent/.env` (`0600` permissions) and walks you through setting `TELEGRAM_BOT_TOKEN`, `TELEGRAM_ALLOWED_CHAT_IDS`, `SAY_PROGRAMS`, `TOTP_SECRET`, and `WATCH_TOPIC_ID`. If `.env` already exists, it is left untouched.
4. On Linux with an active `systemd --user` session, installs, enables, and starts `hermes-agent.service`.

Useful flags:

```bash
./install.sh --non-interactive   # Keep existing .env or create from template without prompts
./install.sh --no-systemd        # Build and configure without installing a systemd service
./install.sh --uninstall         # Stop service and remove binary (keeps ~/.config/hermes-agent)
```

## Step-by-step setup

### 1. Create a Telegram bot

1. Open [@BotFather](https://t.me/BotFather) in Telegram and send `/newbot`.
2. Choose a display name and username.
3. Copy the HTTP API token into `TELEGRAM_BOT_TOKEN` in `~/.config/hermes-agent/.env`.

### 2. Find your Chat ID with `/whoami`

If you do not know your numeric Telegram chat ID yet:

1. Leave `TELEGRAM_ALLOWED_CHAT_IDS=` empty in `~/.config/hermes-agent/.env`.
2. Start `hermes-agent` (or run `systemctl --user restart hermes-agent.service`).
3. Send `/whoami` to your bot in Telegram.
4. Copy the returned `Chat ID` into `TELEGRAM_ALLOWED_CHAT_IDS` in `~/.config/hermes-agent/.env`:
   ```env
   TELEGRAM_ALLOWED_CHAT_IDS=123456789
   ```
5. Restart `hermes-agent`:
   ```bash
   systemctl --user restart hermes-agent.service
   ```

### 3. Set up TOTP for `/unlock` (optional, recommended)

You only need `/unlock` if you want `/say` to type into non-agent panes (such as a plain `bash` or `zsh` shell). If you used `./install.sh` interactively, a secret was generated for you.

To generate one manually:

```bash
python3 -c "import secrets,base64;print(base64.b32encode(secrets.token_bytes(20)).decode())"
```

Put the output in `TOTP_SECRET` in `~/.config/hermes-agent/.env`, then add that Base32 key to your authenticator app (Google Authenticator, 1Password, Bitwarden, or Authy) as a time-based 6-digit SHA1 key with a 30-second period.

### 4. Set up a dedicated `/watch` topic (optional)

By default, `/watch` posts and edits its live screen inside the main chat. Typing other commands pushes that message upward.

To pin `/watch` to its own topic:

1. Enable Topics on your bot (or use a Telegram group with Topics enabled and add your bot).
2. Open the topic you want to use for live screens and send `/whoami`.
3. Copy the printed `Topic ID` into `WATCH_TOPIC_ID` in `~/.config/hermes-agent/.env` and restart the service.

While `/watch` is active in that topic, plain messages (without a leading `/`) and `/say` without a session name are sent directly to the watched session, and the bot deletes your sent messages so the live screen stays at the bottom.

## Manual installation

If you prefer not to use `./install.sh`:

```bash
# 1. Clone the repository and build the binary
git clone https://github.com/chunnylab/hermes-agent.git
cd hermes-agent
go build -o ~/.local/lib/hermes-agent/hermes-agent .

# 2. Create config
mkdir -p ~/.config/hermes-agent
chmod 700 ~/.config/hermes-agent
cp .env.example ~/.config/hermes-agent/.env
chmod 600 ~/.config/hermes-agent/.env
# Edit ~/.config/hermes-agent/.env and fill in TELEGRAM_BOT_TOKEN and TELEGRAM_ALLOWED_CHAT_IDS

# 3. Run in the foreground
~/.local/lib/hermes-agent/hermes-agent
```

To run as a background `systemd` user service on Linux, create `~/.config/systemd/user/hermes-agent.service`:

```ini
[Unit]
Description=hermes-agent (Telegram tmux session bridge and optional Hermes CLI wrapper)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%h/.local/lib/hermes-agent/hermes-agent
Restart=on-failure
RestartSec=5
MemoryMax=512M

[Install]
WantedBy=default.target
```

Then enable and start it:

```bash
systemctl --user daemon-reload
systemctl --user enable --now hermes-agent.service
```

If you want the user service to keep running after you log out of SSH, enable linger once:

```bash
loginctl enable-linger "$USER"
```

## Using tmux sessions from Telegram

Start a named `tmux` session on your host:

```bash
tmux new -s work
```

Then control it from your Telegram chat:

| Command | Description |
|---|---|
| `/ls` | List all `tmux` panes with session name, running program, and working directory |
| `/tail <session> [lines]` | Capture the last 1 to 300 lines from a session (default: 80) |
| `/watch <session>` | Stream the session screen by editing one message in place every 2 seconds when content changes |
| `/stop` | Stop the active `/watch` stream |
| `/say <session> <text>` | Type a single line into `<session>` and press Enter (exits copy mode first) |
| `/unlock <6-digit-code>` | Unlock `/say` for non-agent panes for `UNLOCK_MINUTES` |
| `/lock` | Re-lock non-agent panes immediately |
| `/whoami` | Show the current Chat ID and Topic ID (when sent in a topic) |
| `/status` | Show uptime, memory usage, and enabled features |
| `/help` | Show all available commands |

How `/watch` handles Telegram rate limits:

- Edits happen only when non-animation pane output changes, plus a 30-second heartbeat for spinners and timers.
- If Telegram returns HTTP 429 (`retry_after`), `/watch` waits the requested duration and backs off its edit interval (up to 10 seconds), then gradually returns toward 2 seconds after 30 minutes without a 429.
- `/watch` stops when you send `/stop`, start another `/watch`, or hit 5 consecutive minutes of `tmux` or Telegram errors.

## Configuration reference

`hermes-agent` loads `~/.config/hermes-agent/.env` first, then `./.env` in the working directory. Environment variables already set in the shell take precedence. Paths starting with `~/` are expanded automatically.

### Required for Telegram tmux sessions

| Variable | Default | Description |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | (required) | Bot token from `@BotFather` |
| `TELEGRAM_ALLOWED_CHAT_IDS` | (empty) | Comma-separated numeric Telegram chat IDs allowed to use the bot |

### tmux bridge settings

| Variable | Default | Description |
|---|---|---|
| `SAY_PROGRAMS` | `claude` (`claude,agy` in `.env.example`) | Comma-separated program names `/say` can type into without `/unlock` |
| `UNLOCK_MINUTES` | `10` | Duration of one `/unlock` in minutes (`1` to `120`) |
| `TOTP_SECRET` | (empty) | Base32 TOTP secret (at least 16 chars) for `/unlock` |
| `WATCH_TOPIC_ID` | `0` (main chat) | Telegram topic ID where `/watch` displays its live screen |

### Optional: Hermes CLI, Cron briefs, and Gmail IMAP IDLE

Leave these unset if you only want Telegram `tmux` session control.

| Variable | Default | Description |
|---|---|---|
| `HERMES_BIN` | `~/.local/bin/hermes` | Path to the Hermes CLI binary for non-tmux messages and `/brief` |
| `HERMES_REASONING` | `low` | Default reasoning level (`low`, `high`, `max`) |
| `HERMES_TOOLSETS` | `google-workspace,memory,todo,session_search` | Toolsets passed to Hermes CLI via `-t` |
| `HERMES_TIMEOUT_SEC` | `180` | Timeout per Hermes CLI turn in seconds (minimum `11`) |
| `LOG_DIR` | `~/.config/hermes-agent/logs` | Directory for Hermes decision logs (`/logs`) |
| `CRON_TIMES` | (empty) | Comma-separated local 24h `HH:MM` times to run scheduled `/brief` |
| `CRON_PROMPT` | built-in brief prompt | Custom prompt used when IMAP is not configured |
| `IMAP_HOST` | `imap.gmail.com:993` | IMAP TLS server host and port |
| `IMAP_EMAIL` | (empty) | Gmail address for read-only IMAP IDLE urgent alerts and `/brief` |
| `IMAP_APP_PASSWORD` | (empty) | Gmail App Password (16 characters, requires Google 2FA) |
| `RULES_PATH` | `~/.config/hermes-agent/rules.json` | JSON rules for urgent email matching (copy from `rules.example.json`) |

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
systemctl --user status hermes-agent.service
journalctl --user -u hermes-agent.service -f
```

Common issues:

- **`tmux error: no server running`**: No `tmux` session exists yet under your user account. Start one with `tmux new -s work`.
- **Bot ignores messages**: Check `journalctl --user -u hermes-agent.service -n 30` for `Blocked unauthorized chat_id=...` and add that ID to `TELEGRAM_ALLOWED_CHAT_IDS`.
- **`/say` refused with unlock message**: The active pane is running a program not in `SAY_PROGRAMS` (for example `bash`). Either add the program to `SAY_PROGRAMS` or send `/unlock <6-digit-code>`.
- **Test IMAP unread detection without Telegram**: Run `hermes-agent -check-inbox`.
