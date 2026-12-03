# Telegram & Security Setup

`remote-cli-harness` runs as a Telegram **Forum Group** bot where each `tmux` session gets its own dedicated Topic thread.

## Interactive setup wizard (recommended)

Run the built-in wizard anytime to configure or update settings:

```bash
remote-cli-harness setup
```

On Docker (stop the container first if detecting a Chat ID so two pollers do not conflict):

```bash
docker compose stop && docker compose run --rm remote-cli-harness setup && docker compose up -d
```

The wizard handles:

1. **Bot token check**: Validates `TELEGRAM_BOT_TOKEN` via `getMe` and registers the `/` command menu (`setMyCommands`).
2. **Chat ID detection**: Type `auto` (or press Enter when unset) and send any message in your Telegram Group to capture the Chat ID automatically.
3. **Harness discovery**: Scans local `tmux` panes and prompts for `SAY_PROGRAMS`.
4. **TOTP MFA secret**: Generates a Base32 `TOTP_SECRET` in Go (no Python/OpenSSL needed) and prints the `otpauth://` URI for your authenticator app.
5. **Save & restart**: Writes `~/.config/remote-cli-harness/.env` atomically (`0600`) and offers to restart `remote-cli-harness.service`.

Pass `--env /path/to/.env` to target a custom file.

## Step-by-step setup

### 1. Create a Telegram bot

1. Open [@BotFather](https://t.me/BotFather) and send `/newbot`.
2. Choose a display name and username.
3. Save the HTTP API token as `TELEGRAM_BOT_TOKEN`.

### 2. Create a Telegram Group with Topics (Must Have)

`remote-cli-harness` **requires** a Telegram Group with **Topics** enabled. Commands and callbacks in private DMs or standard non-Topic groups are refused (except `/whoami`).

1. Create a Telegram Group and add your bot as an **Administrator** with:
   - **Manage Topics**
   - **Delete Messages**
2. Enable Topics: open the group -> tap `...` -> **Manage Group** -> enable **Topics**.

> Enabling Topics converts the group to a supergroup and changes its Chat ID to `-100...`. Always enable Topics before finalizing `TELEGRAM_ALLOWED_CHAT_IDS`.

### 3. Set `TELEGRAM_ALLOWED_CHAT_IDS`

Run the standalone detector (automatically pauses the user service while polling):

```bash
remote-cli-harness detect-chat-id
```

Send any message in your Telegram Group and confirm saving the detected `-100...` Chat ID.

Alternatively, when `TELEGRAM_ALLOWED_CHAT_IDS` is empty, start the service, send `/whoami` in the group, paste the printed Chat ID into `~/.config/remote-cli-harness/.env`, and restart:

```bash
systemctl --user restart remote-cli-harness.service
```

### 4. Configure allowed harnesses (`SAY_PROGRAMS`)

Direct typing, `/send`, and quick-action buttons only work when the target pane runs an allowlisted program in `SAY_PROGRAMS`. Plain shells (`bash`, `zsh`) stay locked until unlocked with MFA.

Check what `tmux` reports for your running panes:

```bash
tmux list-panes -a -F "#{session_name} | #{pane_current_command}"
```

Set `SAY_PROGRAMS` in `.env` (or `*` to allow all programs without `/unlock`):

```env
SAY_PROGRAMS=claude,agy,codex,opencode
```

### 5. Set up TOTP MFA for `/unlock` (optional)

Needed only when you want to type into non-harness panes (such as `bash` or `zsh`) from Telegram.

If you did not use `remote-cli-harness setup`, generate a Base32 secret manually:

```bash
python3 -c "import secrets,base64;print(base64.b32encode(secrets.token_bytes(20)).decode())"
```

Add the output to `TOTP_SECRET` in `.env`, then add it to your authenticator app (Google Authenticator, 1Password, Bitwarden, or Authy) as a 6-digit SHA1 TOTP key (30-second period).

- `/unlock <6-digit-code>` unlocks non-harness panes for `UNLOCK_MINUTES` (default `10`).
- 5 consecutive wrong codes lock `/unlock` for 10 minutes.
- `/lock` re-locks immediately.
