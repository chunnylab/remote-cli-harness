# remote-cli-harness: Telegram to local tmux CLI harnesses

`architecture.drawio` is the source and `architecture.png` is its export at 2x.
This diagram shows how `remote-cli-harness` bridges Telegram topics and inline cards to local `tmux` sessions running Claude Code, Antigravity CLI, or MFA-gated shells.
This folder must never carry private bot tokens, personal Telegram Chat IDs, Topic IDs, TOTP secrets, hostnames, or LAN/VPN addresses.

## Where each figure comes from

Every figure in the drawing names the file or command it can be checked against. A number with no source does not go on the page.

| Figure in the drawing | Source |
|---|---|
| `Go stdlib` (zero external dependencies) | `go.mod` |
| `outbound 30s poll` | `main.go` (`runTelegramLoop`, `getUpdates` timeout `30`) |
| `TELEGRAM_ALLOWED_CHAT_IDS` | `main.go` (`loadConfig`, `isAllowed`) |
| `1 Topic = 1 Session`, `Up to 5 concurrent streams` | `internal/tmuxremote/watch.go` (`maxConcurrentStreams = 5`, `attach`) |
| `2s-10s edit pace, 429 backoff` | `internal/tmuxremote/watch.go` (`watchEvery = 2s`, `watchSlowest = 10s`, `pace`, `call`) |
| `SAY_PROGRAMS: claude, agy` | `.env.example` (`SAY_PROGRAMS=claude,agy`), `main.go` (`loadConfig`) |
| `TOTP /unlock (10m)`, `6-digit TOTP` | `internal/tmuxremote/service.go` (`New`, default `UnlockMinutes = 10`), `internal/tmuxremote/unlock.go` (`totp`, `tryUnlock`) |
| `exact match: has-session -t =<name>` | `internal/tmuxremote/tmux.go` (`tmuxSessionRe`, `authorizePane`, `peek`) |
| `capture-pane & send-keys -l` | `internal/tmuxremote/tmux.go` (`send`), `internal/tmuxremote/watch.go` (`runWatch`) |
| `Quick keys: Enter, y, Esc, C-c` | `internal/tmuxremote/tmux.go` (`allowedQuickKeys`), `internal/tmuxremote/watch.go` (`liveButtons`) |

## Where each shape comes from

| Shape | Source |
|---|---|
| Operator icon (`user`) | draw.io `Sidebar-AWS4.js` (`shape=mxgraph.aws4.user`, rendered in `#232F3E` via `rig.part`) |
| Process cards and container frames | draw.io `Sidebar-DFD.js` (`DFD_PROCESS` via `rig.lib` with rounded corners and slate fills) |
| Host trust boundary | draw.io `Sidebar-ThreatModeling.js` (`TM_BOUNDARY`, dashed `#FF3333`; label darkened to `#C7362B` for 5.3:1 contrast on white) |
| Telegram mark (`telegram.svg`) | simple-icons 16.32.0 (CC0-1.0), `#26A5E4` |
| Go mark (`go.svg`) | simple-icons 16.32.0 (CC0-1.0), `#00ADD8` |
| Google mark (`google.svg`, for Antigravity CLI) | simple-icons 16.32.0 (CC0-1.0), `#4285F4` |
| Claude Code mark (`claudecode.svg`) | `@lobehub/icons-static-svg` 1.95.1 (MIT), `#D97757` |
| Terminal mark (`terminal.svg`, for tmux and shell) | Drawn in `tools/logos/terminal.svg` for `diagram-rig`, `#232F3E` and `#B45309` |

## Checks it passed

- **Stage 1 (`validate.py --strict`, Agents365-ai/drawio-skill @ `7aa92f7`):** `0 error(s), 0 warning(s)`, `score: 0 (0 through-vertex, 0 crossings, 0 overlaps)`.
- **Stage 2 (Sunwood-ai-labs/draw-io-skill @ `131921b`, exported with draw.io desktop 32.5.5 on Linux 7.0.0-44-generic):** `0 issue(s) left` (triage dropped 1 finding for the title rule shape and 3 findings for labels outside icon boxes).
- **Stage 3 (visual check of `architecture.png` at 2x):** Verified crisp spacing, zero line-over-text collisions, single-line container titles, and readable labels across all trust zones.

## Why the drawing reads this way

The reader's question is: "How does a message or button tap in Telegram route safely through `remote-cli-harness` to multiple local `tmux` sessions running Claude Code, Antigravity CLI, or a locked shell?"

This is the first diagram in this repository, so it uses a container and trust-boundary data-flow form (OWASP DFD + C4 Container zoom) laid out left to right by depth of trust: from the operator's Telegram client outside, through the Telegram Bot API cloud relay, across the local host trust boundary into `remote-cli-harness`, and finally into isolated local `tmux` sessions.

The arrow between `remote-cli-harness` and the Telegram Bot API points outbound from the host because the Go daemon initiates the 30-second HTTPS long-polling connection and exposes zero inbound ports. Three line styles distinguish traffic classes: solid dark (`#232F3E`, 3px) for authorized control and live streaming to allowlisted harnesses, dashed amber (`#B45309`, 2px) for MFA-gated shell input requiring `/unlock`, and thin gray (`#8C959F`, 1.5px) for read-only session cards and `/peek` snapshots. The drawing does not show host systemd supervision, local `.env` storage, or internal Go goroutine synchronization.

## Versions

The drawing at the top of this folder is always the current one, and it is what `tools/generate.py` writes. When it changes, the version it replaces moves into the next numbered folder, unedited.

| Folder | What it was |
|---|---|
| (current) | Initial container and trust-boundary data-flow architecture (2026-12-01) |

---
tools/ was scaffolded by diagram-rig @ 5c76a49, 2026-12-01.
