# remote-cli-harness

Control CLI coding agents (Claude Code, Antigravity CLI, Codex, OpenCode) inside local `tmux` sessions from Telegram. Single Go binary with zero external dependencies, no open ports, and optional local Thai Voice STT.

[Quick Start](#quick-start) · [Commands](#commands) · [Install Guide](docs/install.md) · [Telegram & Topics Setup](docs/telegram-setup.md) · [Voice STT](docs/voice-stt.md) · [Config & Troubleshooting](docs/configuration.md)

![How remote-cli-harness works](docs/diagrams/how-it-works/how-it-works.png)

## Why use it

- **No mobile SSH friction**: No SSH logins, VPN toggles, or dropped background connections. Open Telegram, tap a session, and prompt your agent.
- **Works with any harness or custom model**: Bridges `tmux` directly, so custom model providers (such as Z.AI GLM on Claude Code) work without vendor-specific remote UIs.
- **Zero open ports and zero external Go dependencies**: Connects outbound to Telegram over HTTPS long-polling (`go.mod` uses the Go standard library only).

## Example Video

[![Watch the example video](https://img.youtube.com/vi/guGeeRzMu8U/maxresdefault.jpg)](https://youtu.be/guGeeRzMu8U)

## Quick Start

### 1. Install

**Windows (PowerShell, installs inside WSL2 with Thai Voice STT):**

```powershell
irm https://raw.githubusercontent.com/chunnylab/remote-cli-harness/main/install.ps1 | iex
```

**Linux, WSL2, or macOS (`curl`, omit `--with-stt` to skip Voice STT):**

```bash
curl -fsSL https://github.com/chunnylab/remote-cli-harness/archive/refs/heads/main.tar.gz | tar -xz -C /tmp && bash /tmp/remote-cli-harness-main/install.sh --with-stt
```

For Docker, manual builds, updating (`remote-cli-harness update`), and clean uninstall, see the [Install Guide](docs/install.md).

### 2. Enable Telegram Topics (Must Have)

`remote-cli-harness` requires a Telegram Group with **Topics** enabled so each `tmux` session gets its own dedicated thread. Private DMs and non-Topic groups are rejected (except `/whoami`).

1. Create a Telegram Group and add your [@BotFather](https://t.me/BotFather) bot as **Administrator** with **Manage Topics** and **Delete Messages**.
2. Enable Topics: open the group -> tap `...` -> **Manage Group** -> enable **Topics**.
3. Finish setup or update your Group ID (`-100...`) anytime with `remote-cli-harness setup` (see [Telegram & Topics Setup](docs/telegram-setup.md)).

### 3. Attach and prompt

Start a `tmux` session on your machine:

```bash
tmux new -s work
claude
```

Send `/sessions` in your Telegram Group and tap a session. The bot creates a Topic for that session and streams the live screen in place (up to 5 concurrent sessions).

While inside an attached Topic:

- **Type directly** to send prompts to `tmux` (your message is deleted to keep the live screen pinned at the bottom).
- **Prefix with `//`** to pass slash commands to the agent (for example, `//compact` sends `/compact`).
- **Send a voice note** (with STT enabled) to transcribe locally on CPU and send straight to `tmux`.
- **Tap quick-action buttons** (`Enter`, `Tab`, `Esc`, `Ctrl+C`, `↑`, `↓`, `←`, `→`, `Close & Clear`).

> Best for prompting CLI coding agents and monitoring output, not interactive full-screen editors like `vim`.

## Commands

| Command | Action |
|---|---|
| `/sessions` | Show all `tmux` sessions with one-tap attach buttons (alias: `/ls`) |
| `/attach <session>` | Open a dedicated Topic and stream `<session>` live |
| `/close [session\|all]` | Stop streaming, clear the live screen, and delete the Topic (`tmux` keeps running) |
| `/active` | List currently attached streams with Close buttons |
| `/peek <session> [lines]` | Snapshot the last 1 to 300 lines without attaching (default: `80`) |
| `/send <session> <text>` | Send a single line + Enter to `<session>` |
| `/unlock <6-digit-code>` | Unlock non-harness panes (`bash`, `zsh`) with TOTP MFA |
| `/lock` | Re-lock non-harness panes immediately |
| `/whoami` | Print current Chat ID and Topic ID |
| `/clear` | Delete recent bot/chat messages in the current Topic |
| `/status` | Show uptime, memory, active streams, update status, and Voice STT status |
| `/help` | Show command summary |

## Security

- **Chat ID allowlist**: Only chats in `TELEGRAM_ALLOWED_CHAT_IDS` can interact.
- **Harness allowlist (`SAY_PROGRAMS`)**: Direct input and quick-action buttons only work on allowlisted harnesses (default: `claude,agy`). Plain shells (`bash`, `zsh`) stay locked until `/unlock <code>`.
- **TOTP MFA lockout**: 5 consecutive wrong `/unlock` codes lock `/unlock` for 10 minutes.
- **Log hygiene**: Bot tokens are stripped from HTTP error logs; session names are validated against `[A-Za-z0-9_-]+`.

See [Architecture & Trust Boundaries](docs/diagrams/architecture/README.md) for the full diagram.

## Documentation

| Guide | What it covers |
|---|---|
| [Install Guide](docs/install.md) | Quick install, WSL2, Docker, manual build, `remote-cli-harness update`, uninstall |
| [Telegram & Topics Setup](docs/telegram-setup.md) | BotFather, Topics setup, `setup` wizard, `detect-chat-id`, `SAY_PROGRAMS`, TOTP MFA |
| [Voice STT Plugin](docs/voice-stt.md) | Local Thai speech-to-text (`typhoon-asr-edge`), keyword boosting, benchmarks, SHA-256 check |
| [Config & Troubleshooting](docs/configuration.md) | `.env` variables, config precedence, service logs, `go test -race ./...`, common fixes |
| [Diagrams](docs/diagrams/architecture/README.md) | Architecture and how-it-works `.drawio` sources |

## Feedback & Related

- **Feedback**: [Feedback form](https://script.google.com/macros/s/AKfycbxBYVSK8k6ia-IIxLrtlwMfz8ajjchtNa9fY1WnZ42DgF5B7C6xk0DtvBTNshyHQwK8/exec) ([source](feedback/README.md)) or GitHub Issues.
- **Library**: [`chunnylab/tmux-remote`](https://github.com/chunnylab/tmux-remote) (embeddable Go package for the `tmux` remote engine).
