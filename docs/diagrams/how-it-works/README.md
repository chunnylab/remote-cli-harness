# How remote-cli-harness works: Telegram as a live console

`how-it-works.drawio` is the source and `how-it-works.png` is its export at 2x.
This diagram explains the core workflow at a glance: Telegram mirrors a local Claude Code (or Antigravity CLI) console as plain text, and any reply typed in Telegram goes straight into that console as if typed locally.
This folder must never carry private bot tokens, personal Telegram Chat IDs, Topic IDs, TOTP secrets, hostnames, or LAN/VPN addresses.

## Where each figure comes from

Every figure in the drawing names the file or command it can be checked against. A number with no source does not go on the page.

| Figure in the drawing | Source |
|---|---|
| `Standalone Go binary` | `go.mod` (zero external dependencies) |
| `Outbound HTTPS poll (30s)` | `main.go` (`runTelegramLoop`, `getUpdates` timeout `30`) |
| `capture-pane (2s-10s)` | `internal/tmuxremote/watch.go` (`runWatch`, `watchEvery = 2s`, `watchSlowest = 10s`) |
| `editMessageText` | `main.go` (`Edit`), `internal/tmuxremote/watch.go` (`runWatch`) |
| `send-keys -l + Enter` | `internal/tmuxremote/tmux.go` (`send`) |
| `Enter`, `y`, `Esc`, `Ctrl+C`, `Detach`, `Close & Clear` | `internal/tmuxremote/watch.go` (`liveButtons`), `internal/tmuxremote/tmux.go` (`allowedQuickKeys`) |
| `1 Topic = 1 Session (open up to 5 tabs in parallel)` | `internal/tmuxremote/watch.go` (`maxConcurrentStreams = 5`, `attach`) |
| `6-digit TOTP /unlock` | `internal/tmuxremote/unlock.go` (`totp`, `tryUnlock`) |

## Where each shape comes from

| Shape | Source |
|---|---|
| Telegram phone mockup, bubbles, buttons, and terminal frames | draw.io `Sidebar-DFD.js` (`DFD_PROCESS` via `rig.lib`) |
| Telegram mark (`telegram.svg`) | simple-icons 16.32.0 (CC0-1.0), `#FFFFFF` on `#0284C7` |
| Go mark (`go.svg`) | simple-icons 16.32.0 (CC0-1.0), `#00ADD8` |
| Claude Code mark (`claudecode.svg`) | `@lobehub/icons-static-svg` 1.95.1 (MIT), `#D97757` |
| Google mark (`google.svg`, for Antigravity CLI) | simple-icons 16.32.0 (CC0-1.0), `#4285F4` and `#60A5FA` |
| Codex mark (`codex.svg`) | `@lobehub/icons-static-svg` 1.95.1 (MIT), `#10A37F` and `#FFFFFF` |
| Terminal mark (`terminal.svg`, for generic CLI / Shell) | Drawn in `tools/logos/terminal.svg` for `diagram-rig`, `#232F3E` |

## Checks it passed

- **Stage 1 (`validate.py --strict`, Agents365-ai/drawio-skill @ `7aa92f7`):** `0 error(s), 0 warning(s)`, `score: 0 (0 through-vertex, 0 crossings, 0 overlaps)`.
- **Stage 2 (Sunwood-ai-labs/draw-io-skill @ `131921b`, exported with draw.io desktop 32.5.5 on Linux 7.0.0-44-generic):** `0 issue(s) left`.
- **Stage 3 (visual check of `how-it-works.png` at 2x):** Verified readable monospace console mockup, clean Telegram chat bubbles and buttons, and non-overlapping bidirectional arrows.

## Why the drawing reads this way

The reader's question is: "What does using `remote-cli-harness` actually look like when controlling Claude Code from Telegram?"

Unlike the detailed trust-boundary diagram in `docs/diagrams/architecture/`, this page is a product-level visual overview comparing the Telegram chat UI on the left directly against the local dark `tmux` console on the right, bridged by `remote-cli-harness` in the center. Two color-coded arrows separate the two directions: blue (`#0284C7`, 3px) for live console text streamed from `tmux capture-pane` into a single edited Telegram message, and dark slate (`#232F3E`, 3px) for user replies sent from Telegram straight into `tmux send-keys -l + Enter`. The drawing intentionally omits internal allowlist stages and rate-limit backoff mechanics, which live in `docs/diagrams/architecture/`.

## Versions

The drawing at the top of this folder is always the current one, and it is what `tools/generate.py` writes. When it changes, the version it replaces moves into the next numbered folder, unedited.

| Folder | What it was |
|---|---|
| `v1/` | Initial overview with single Claude Code console and a text card below for parallel tabs (2026-12-01). Replaced by stacked parallel CLI consoles (`codex-ops`, `agy-web`, `claude-api`) and a supported-harnesses logo strip. |
| (current) | Stacked dark CLI consoles (`Codex`, `Antigravity`, `Claude Code`) with a supported-harnesses logo strip (2026-12-01) |

---
tools/ was scaffolded by diagram-rig @ 5c76a49, 2026-12-01.
