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
2. **Harness allowlist for input**: Typing in an attached view, `/send`, and quick-action buttons (`Enter`, `y`, `Esc`, `Ctrl+C`) only send keys into panes running programs listed in `SAY_PROGRAMS` (default: `claude,agy`). Any other program, including plain shells like `bash` or `zsh`, requires `/unlock`.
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
2. Builds the binary (Go standard library only, no external dependencies), installs it to `~/.local/lib/remote-cli-harness/remote-cli-harness`, and links `~/.local/bin/remote-cli-harness`.
3. Creates `~/.config/remote-cli-harness/.env` (`0600` permissions, with `SAY_PROGRAMS=*` by default) and asks for `TELEGRAM_BOT_TOKEN`. If `.env` already exists, it is left untouched.
4. Installs and enables `remote-cli-harness.service` on Linux, then runs automatic Chat ID detection (`remote-cli-harness detect-chat-id`): add your bot to your Telegram Group as Admin, send any message there, and confirm saving the detected Group Chat ID before the service starts.

Useful flags:

```bash
./install.sh --non-interactive   # Keep existing .env or create from template without prompts
./install.sh --no-systemd        # Build and configure without installing a systemd service
./uninstall.sh                   # Stop service, remove binary, and prompt to remove config
./uninstall.sh --purge           # Remove everything including ~/.config/remote-cli-harness without prompting
./uninstall.sh --keep-config     # Remove binary and service while keeping ~/.config/remote-cli-harness
```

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

Pass `--env /path/to/.env` to target a custom config file.

## Step-by-step setup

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
4. Tap **Detach** (`/detach`) to stop streaming and clear the live screen message, or tap **Close & Clear** (`/close`) to detach and delete the topic completely.

If you use a private DM chat instead of a Forum group, `/attach <session>` streams directly in the main chat (or in `WATCH_TOPIC_ID` if set) and lets you type directly until you `/detach`.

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

Then open Telegram and send `/start` or `/sessions` for interactive quick-action cards, or use any command directly:

| Command | Description |
|---|---|
| `/sessions` | Show an interactive card of all `tmux` sessions with one-tap attach buttons (alias: `/ls`) |
| `/attach <session>` | Attach live screen view to `<session>` (creates a dedicated topic in Forum groups) |
| `/detach [session\|all]` | Detach and clear the live screen message without killing the `tmux` session |
| `/close [session\|all]` | Detach, clear the live screen, and delete the session topic |
| `/active` | Show all currently attached live sessions with Detach and Close buttons |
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
- **Quick-action buttons**: Each live screen includes `Enter`, `y`, `Esc`, `Ctrl+C`, `Detach`, and `Close & Clear` buttons.
- **Formatting**: Every message is sent as Telegram HTML. `/peek` and the live screen sit in a monospaced block so columns stay aligned, and the bot's own cards use bold titles and inline code. Telegram applies its 4096-character limit after parsing, so escaping `<`, `>`, and `&` in a capture costs nothing.
- **Rate-limit handling**: Edits occur only when non-animation output changes (plus a 30-second heartbeat for spinners and timers), scale with the number of concurrent streams, and automatically honor Telegram HTTP 429 `retry_after` responses.

## Configuration reference

`remote-cli-harness` loads `~/.config/remote-cli-harness/.env` first, then `./.env` in the working directory. Environment variables already set in the shell take precedence.

| Variable | Default | Description |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | (required) | Bot token from `@BotFather` |
| `TELEGRAM_ALLOWED_CHAT_IDS` | (empty) | Comma-separated numeric Telegram chat IDs allowed to use the bot |
| `SAY_PROGRAMS` | `claude` (`*` in `.env.example`) | Comma-separated harness program names allowed to receive input without `/unlock`, or `*` for all |
| `UNLOCK_MINUTES` | `10` | Duration of one `/unlock` in minutes (`1` to `120`) |
| `TOTP_SECRET` | (empty) | Base32 TOTP secret (at least 16 chars) for `/unlock` MFA |
| `WATCH_TOPIC_ID` | `0` (auto/main chat) | Optional fallback topic ID when dynamic topic creation is unavailable |

## Verification and troubleshooting

Run the full test suite (including `internal/tmuxremote`) with the race detector:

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
- **Input refused with unlock message**: The active pane is running a program not in `SAY_PROGRAMS` (for example `bash`). Either add the program to `SAY_PROGRAMS` or send `/unlock <6-digit-code>`.

## Feedback

Report a bug or share an idea with the [feedback form](https://script.google.com/macros/s/AKfycbxBYVSK8k6ia-IIxLrtlwMfz8ajjchtNa9fY1WnZ42DgF5B7C6xk0DtvBTNshyHQwK8/exec). It is an Apps Script web app that writes each submission to a Google Sheet. The source and deploy steps are in [`feedback/`](feedback/README.md) if you want to run your own. GitHub Issues work too.

## Related

- [`chunnylab/tmux-remote`](https://github.com/chunnylab/tmux-remote): Standalone Go library version of the tmux remote engine if you want to embed it in your own bot.
