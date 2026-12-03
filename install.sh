#!/usr/bin/env bash
set -euo pipefail

# Installer for remote-cli-harness (remote control for any CLI coding agent harness in tmux).

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ORIG_ARGS=("$@")
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/lib/remote-cli-harness}"
BIN_PATH="$INSTALL_DIR/remote-cli-harness"
LINK_DIR="${LINK_DIR:-$HOME/.local/bin}"
LINK_PATH="$LINK_DIR/remote-cli-harness"
CONFIG_DIR="${CONFIG_DIR:-$HOME/.config/remote-cli-harness}"
ENV_FILE="$CONFIG_DIR/.env"
SERVICE_DIR="$HOME/.config/systemd/user"
SERVICE_FILE="$SERVICE_DIR/remote-cli-harness.service"

NON_INTERACTIVE=0
NO_SYSTEMD=0
WITH_STT=0
UNINSTALL=0
PURGE=0
KEEP_CONFIG=0

usage() {
  cat <<'EOF'
Usage: ./install.sh [options]

Options:
  --non-interactive   Skip interactive .env prompts (use existing .env or template)
  --no-systemd        Skip installing and starting the systemd user service
  --with-stt          Also install optional on-demand Voice STT plugin (typhoon-asr)
  --uninstall         Stop service and remove installed binary (prompts to remove config)
  --purge             With --uninstall, remove ~/.config/remote-cli-harness without prompting
  --keep-config       With --uninstall, keep ~/.config/remote-cli-harness without prompting
  -h, --help          Show this help message

Environment overrides:
  INSTALL_DIR         Binary install directory (default: ~/.local/lib/remote-cli-harness)
  CONFIG_DIR          Config directory (default: ~/.config/remote-cli-harness)
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --non-interactive) NON_INTERACTIVE=1; shift ;;
    --no-systemd)      NO_SYSTEMD=1; shift ;;
    --with-stt)        WITH_STT=1; shift ;;
    --uninstall)       UNINSTALL=1; shift ;;
    --purge)           PURGE=1; shift ;;
    --keep-config)     KEEP_CONFIG=1; shift ;;
    -h|--help)         usage; exit 0 ;;
    *)                 echo "Unknown option: $1" >&2; usage >&2; exit 1 ;;
  esac
done

info()  { printf '[remote-cli-harness] %s\n' "$*"; }
warn()  { printf '[remote-cli-harness] WARNING: %s\n' "$*" >&2; }
die()   { printf '[remote-cli-harness] ERROR: %s\n' "$*" >&2; exit 1; }

if [[ "$UNINSTALL" -eq 1 ]]; then
  if command -v systemctl >/dev/null 2>&1 && systemctl --user status >/dev/null 2>&1; then
    systemctl --user disable --now remote-cli-harness.service 2>/dev/null || true
    rm -f "$SERVICE_FILE"
    systemctl --user daemon-reload || true
    info "Removed systemd user service."
  fi
  rm -f "$LINK_PATH"
  rm -f "$BIN_PATH"
  rmdir "$INSTALL_DIR" 2>/dev/null || true
  info "Removed binary at $BIN_PATH."
  if [[ -d "$CONFIG_DIR" ]]; then
    if [[ "$PURGE" -eq 1 ]]; then
      rm -rf "$CONFIG_DIR"
      info "Removed config at $CONFIG_DIR."
    elif [[ "$KEEP_CONFIG" -eq 0 && "$NON_INTERACTIVE" -eq 0 && -t 0 ]]; then
      read -r -p "Remove config at $CONFIG_DIR too? [Y/n]: " REMOVE_CFG
      if [[ -z "$REMOVE_CFG" || "$REMOVE_CFG" =~ ^[Yy]$ ]]; then
        rm -rf "$CONFIG_DIR"
        info "Removed config at $CONFIG_DIR."
      else
        info "Config kept at $CONFIG_DIR."
      fi
    else
      info "Config kept at $CONFIG_DIR (pass --purge to remove it too)."
    fi
  fi
  exit 0
fi

# 1. Check OS & prerequisites
case "$(uname -s 2>/dev/null || echo unknown)" in
  MINGW*|MSYS*|CYGWIN*)
    if command -v wsl.exe >/dev/null 2>&1; then
      info "Detected Windows shell; forwarding to WSL..."
      WSL_SCRIPT="$(wsl.exe wslpath -a "$SCRIPT_DIR/install.sh" 2>/dev/null | tr -d '\r' || true)"
      if [[ -n "$WSL_SCRIPT" ]]; then
        exec wsl.exe bash "$WSL_SCRIPT" "${ORIG_ARGS[@]}"
      fi
    fi
    die "Windows requires WSL2 (Ubuntu). Run install.ps1 from PowerShell or run this script inside WSL2."
    ;;
esac

export PATH="$HOME/.local/bin:$HOME/.local/go/bin:$PATH"

go_ok() {
  command -v go >/dev/null 2>&1 || return 1
  local gv maj min
  gv="$(go env GOVERSION 2>/dev/null | sed -E 's/^go([0-9]+)\.([0-9]+).*/\1 \2/')"
  maj="${gv%% *}"
  min="${gv##* }"
  [[ -n "$maj" && -n "$min" ]] || return 1
  [[ "$maj" -gt 1 || ( "$maj" -eq 1 && "$min" -ge 24 ) ]]
}

if ! go_ok; then
  INSTALL_GO=0
  if [[ "$NON_INTERACTIVE" -eq 1 ]]; then
    INSTALL_GO=1
  elif [[ -t 0 ]]; then
    read -r -p "Go 1.24+ is not installed. Download and install latest Go into ~/.local/go now? [Y/n]: " ANS_GO
    [[ -z "$ANS_GO" || "$ANS_GO" =~ ^[Yy]$ ]] && INSTALL_GO=1
  fi
  if [[ "$INSTALL_GO" -eq 1 ]]; then
    if ! command -v curl >/dev/null 2>&1; then
      if command -v apt-get >/dev/null 2>&1; then
        if [[ "$(id -u)" -eq 0 ]]; then apt-get update && apt-get install -y curl tar; else sudo apt-get update && sudo apt-get install -y curl tar; fi
      fi
    fi
    GO_OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
    case "$(uname -m)" in
      x86_64|amd64)  GO_ARCH="amd64" ;;
      aarch64|arm64) GO_ARCH="arm64" ;;
      *) die "Unsupported CPU architecture for auto-installing Go: $(uname -m). Install Go 1.24+ from https://go.dev/dl/" ;;
    esac
    GO_LATEST="$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -n1 | tr -d '\r\n')"
    [[ "$GO_LATEST" == go* ]] || die "Could not determine latest Go version from go.dev."
    GO_TMP="$(mktemp -d "${TMPDIR:-/tmp}/go-install.XXXXXX")"
    info "Downloading $GO_LATEST ($GO_OS-$GO_ARCH)..."
    curl -fsSL -o "$GO_TMP/go.tar.gz" "https://go.dev/dl/${GO_LATEST}.${GO_OS}-${GO_ARCH}.tar.gz"
    mkdir -p "$HOME/.local" "$LINK_DIR"
    rm -rf "$HOME/.local/go"
    tar -C "$HOME/.local" -xzf "$GO_TMP/go.tar.gz"
    rm -rf "$GO_TMP"
    ln -sf "$HOME/.local/go/bin/go" "$LINK_DIR/go"
    ln -sf "$HOME/.local/go/bin/gofmt" "$LINK_DIR/gofmt"
    export PATH="$HOME/.local/go/bin:$LINK_DIR:$PATH"
    info "Installed $(go version) to $HOME/.local/go"
  fi
fi

command -v go >/dev/null 2>&1 || die "Go 1.24+ is required. Install from https://go.dev/dl/"
if ! go_ok; then
  die "Go 1.24 or newer is required (found $(go version))."
fi

if ! command -v tmux >/dev/null 2>&1; then
  INSTALL_TMUX=0
  if [[ "$NON_INTERACTIVE" -eq 1 ]]; then
    INSTALL_TMUX=1
  elif [[ -t 0 ]]; then
    read -r -p "tmux is not installed. Install tmux now? [Y/n]: " ANS_TMUX
    [[ -z "$ANS_TMUX" || "$ANS_TMUX" =~ ^[Yy]$ ]] && INSTALL_TMUX=1
  fi
  if [[ "$INSTALL_TMUX" -eq 1 ]]; then
    if command -v apt-get >/dev/null 2>&1; then
      if [[ "$(id -u)" -eq 0 ]]; then apt-get update && apt-get install -y tmux; else sudo apt-get update && sudo apt-get install -y tmux; fi
    elif command -v brew >/dev/null 2>&1; then
      brew install tmux
    elif command -v dnf >/dev/null 2>&1; then
      sudo dnf install -y tmux
    elif command -v pacman >/dev/null 2>&1; then
      sudo pacman -Sy --noconfirm tmux
    fi
  fi
fi
command -v tmux >/dev/null 2>&1 || die "tmux is required. Install it with your package manager (e.g. apt install tmux)."

# 2. Build and install binary
mkdir -p "$INSTALL_DIR"
info "Building remote-cli-harness..."
(cd "$SCRIPT_DIR" && go build -o "$BIN_PATH.new" .)
mv "$BIN_PATH.new" "$BIN_PATH"
chmod 755 "$BIN_PATH"
mkdir -p "$LINK_DIR"
ln -sf "$BIN_PATH" "$LINK_PATH"
info "Installed binary to $BIN_PATH (linked at $LINK_PATH)"

# 3. Prepare config directory and .env
mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"

set_env_var() {
  local file="$1" key="$2" val="$3" tmp
  tmp="$(mktemp "$CONFIG_DIR/.env.tmp.XXXXXX")"
  chmod 600 "$tmp"
  awk -v k="$key" -v v="$val" '
    BEGIN { updated = 0 }
    index($0, k "=") == 1 {
      print k "=" v
      updated = 1
      next
    }
    { print }
    END {
      if (!updated) print k "=" v
    }
  ' "$file" > "$tmp"
  mv "$tmp" "$file"
}

if [[ ! -f "$ENV_FILE" ]]; then
  cp "$SCRIPT_DIR/.env.example" "$ENV_FILE"
  chmod 600 "$ENV_FILE"
  info "Created $ENV_FILE from .env.example (SAY_PROGRAMS=* by default)"

  if [[ "$NON_INTERACTIVE" -eq 0 && -t 0 ]]; then
    echo ""
    read -r -p "Telegram Bot Token (from @BotFather, or Enter to configure later): " INPUT_TOKEN
    if [[ -n "$INPUT_TOKEN" ]]; then
      set_env_var "$ENV_FILE" "TELEGRAM_BOT_TOKEN" "$INPUT_TOKEN"
    fi
    echo ""
  fi
else
  info "Keeping existing $ENV_FILE"
fi

# 4. Install systemd user service on Linux (do not start yet if auto-detecting Chat ID)
SYSTEMD_INSTALLED=0
if [[ "$NO_SYSTEMD" -eq 0 ]] && command -v systemctl >/dev/null 2>&1; then
  if systemctl --user show-environment >/dev/null 2>&1; then
    mkdir -p "$SERVICE_DIR"
    cat > "$SERVICE_FILE" <<EOF
[Unit]
Description=remote-cli-harness (Remote control for CLI coding agent harnesses in tmux)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=$BIN_PATH
Restart=on-failure
RestartSec=5
MemoryMax=512M

[Install]
WantedBy=default.target
EOF
    systemctl --user daemon-reload
    systemctl --user enable remote-cli-harness.service >/dev/null
    SYSTEMD_INSTALLED=1
    info "Installed and enabled $SERVICE_FILE"
  else
    warn "systemd user session is not active; skipping service setup."
  fi
fi

# 5. Auto-detect Group/DM Chat ID before starting the daemon (avoids getUpdates conflict)
if [[ "$NON_INTERACTIVE" -eq 0 && -t 0 ]]; then
  CURRENT_CHATS="$(grep -E '^TELEGRAM_ALLOWED_CHAT_IDS=' "$ENV_FILE" | head -n1 | cut -d= -f2- || true)"
  TOKEN_VALUE="$(grep -E '^TELEGRAM_BOT_TOKEN=' "$ENV_FILE" | head -n1 | cut -d= -f2- || true)"
  if [[ -n "$TOKEN_VALUE" && -z "$CURRENT_CHATS" ]]; then
    echo ""
    echo "Next: add your bot to your Telegram Group as Admin (Manage Topics + Delete Messages)."
    echo "Automatic Chat ID detection will start right after you send any message in that group."
    "$BIN_PATH" detect-chat-id --env "$ENV_FILE" || true
  fi
fi

# 6. Start systemd service if token is configured
if [[ "$SYSTEMD_INSTALLED" -eq 1 ]]; then
  TOKEN_VALUE="$(grep -E '^TELEGRAM_BOT_TOKEN=' "$ENV_FILE" | head -n1 | cut -d= -f2- || true)"
  if [[ -n "$TOKEN_VALUE" ]]; then
    systemctl --user restart remote-cli-harness.service
    info "Started remote-cli-harness.service"
  else
    warn "TELEGRAM_BOT_TOKEN is empty in $ENV_FILE; service was enabled but not started."
  fi
fi

# 6b. Optional Voice STT plugin
if [[ "$WITH_STT" -eq 1 ]]; then
  echo ""
  STT_ARGS=()
  if [[ "$NON_INTERACTIVE" -eq 1 ]]; then
    STT_ARGS+=(--yes)
  fi
  "$SCRIPT_DIR/install-stt.sh" "${STT_ARGS[@]}"
fi

# 7. Summary and next steps
echo ""
info "Installation complete."

echo ""
echo "Next steps:"
STEP=1
echo "  $STEP. Run the interactive setup wizard anytime to configure or update settings:"
echo "       remote-cli-harness setup"
STEP=$((STEP + 1))
if [[ "$SYSTEMD_INSTALLED" -eq 1 ]]; then
  echo "  $STEP. Restart the service after any .env change:"
  echo "       systemctl --user restart remote-cli-harness.service"
  STEP=$((STEP + 1))
  echo "  $STEP. Follow logs:"
  echo "       journalctl --user -u remote-cli-harness.service -f"
else
  echo "  $STEP. Run the daemon directly:"
  echo "       $BIN_PATH"
fi
STEP=$((STEP + 1))
echo "  $STEP. If TELEGRAM_ALLOWED_CHAT_IDS is empty, message /whoami to your bot on Telegram,"
echo "     add the printed Chat ID to $ENV_FILE, and restart."
STEP=$((STEP + 1))
echo "  $STEP. Start a tmux session (for example: tmux new -s dev) and send /sessions in Telegram."
