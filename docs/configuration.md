# Configuration & Troubleshooting

## Config loading order

`remote-cli-harness` loads environment variables in this order (existing shell environment variables take precedence):

1. `~/.config/remote-cli-harness/.env` (in Docker: `/root/.config/remote-cli-harness/.env` on volume `remote-cli-config`)
2. `./.env` in the current working directory (in Docker: `/workspace/.env`)

## Environment variables

| Variable | Default | Description |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | (required) | Bot token from `@BotFather` |
| `TELEGRAM_ALLOWED_CHAT_IDS` | (empty) | Comma-separated Telegram chat IDs allowed to use the bot |
| `SAY_PROGRAMS` | `claude` (`*` in `.env.example`) | Comma-separated program names allowed to receive input without `/unlock`, or `*` for all |
| `UNLOCK_MINUTES` | `10` | Duration of `/unlock` in minutes (`1` to `120`) |
| `TOTP_SECRET` | (empty) | Base32 TOTP secret (at least 16 chars) for `/unlock` MFA |
| `WATCH_TOPIC_ID` | `0` | Optional fallback topic ID when dynamic topic creation is unavailable |
| `STT_BIN` | `typhoon-asr` | Path to the `typhoon-asr` binary |
| `STT_MODEL` | (empty) | Path to the `typhoon-asr` model directory (enables voice STT) |
| `STT_KEYWORDS` | (empty) | Comma-separated keywords or phonetic mappings (e.g. `tmux,Linux = ลินุกซ์`) |
| `STT_CHUNK_SECONDS` | `25` | Chunk length in seconds for splitting long voice notes |
| `STT_CMD` | (empty) | Custom shell command receiving a 16 kHz mono WAV path (`{wav}` placeholder); overrides `STT_BIN`/`STT_MODEL` |

## Logs & service status

**Linux and WSL2:**

```bash
remote-cli-harness doctor
remote-cli-harness status
remote-cli-harness logs -f
remote-cli-harness restart
```

**Docker:**

```bash
docker compose ps
docker logs -f remote-cli-harness
```

In Telegram, `/status` reports uptime, memory, active streams, commit status, and Voice STT status.

## Running tests

```bash
go test -race ./...
```

## Common issues

- **`Topics Required (Must Have)`**: Enable **Topics** in your Telegram Group (`...` -> **Manage Group** -> **Topics**) and make the bot an Administrator with **Manage Topics** and **Delete Messages**. Re-check `/whoami` afterward because enabling Topics changes the Group ID to `-100...`.
- **`tmux error: no server running`**: No `tmux` session is running under the daemon's user. Start one with `tmux new -s work` (or `docker exec -it remote-cli-harness tmux new -s work`).
- **Bot ignores messages**: Check logs for `Blocked unauthorized chat_id=...` and add that ID to `TELEGRAM_ALLOWED_CHAT_IDS`.
- **Input refused with unlock message**: The pane is running a program not in `SAY_PROGRAMS` (such as `bash`). Add it to `SAY_PROGRAMS` or run `/unlock <6-digit-code>`.
- **`/sessions` on Docker lists nothing**: The container only sees `tmux` sessions started inside the container, not on the host.
- **Docker log shows `TELEGRAM_BOT_TOKEN is not set`**: Run `docker exec -it remote-cli-harness remote-cli-harness setup`, then `docker compose restart`.
- **WSL2 bot stops answering after reboot**: Windows shut down WSL2. Run `wsl -d Ubuntu` to bring it back up.
