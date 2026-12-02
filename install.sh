#!/usr/bin/env bash
set -euo pipefail

# Installer for remote-cli-harness (remote control for any CLI coding agent harness in tmux).

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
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
UNINSTALL=0
PURGE=0

usage() {
  cat <<'EOF'
Usage: ./install.sh [options]

Options:
  --non-interactive   Skip interactive .env prompts (use existing .env or template)
  --no-systemd        Skip installing and starting the systemd user service
  --uninstall         Stop service and remove installed binary (keeps ~/.config/remote-cli-harness)
  --purge             With --uninstall, also remove ~/.config/remote-cli-harness for a clean state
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
    --uninstall)       UNINSTALL=1; shift ;;
    --purge)           PURGE=1; shift ;;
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
  if [[ "$PURGE" -eq 1 ]]; then
    rm -rf "$CONFIG_DIR"
    info "Removed config at $CONFIG_DIR."
  else
    info "Config kept at $CONFIG_DIR (pass --purge to remove it too)."
  fi
  exit 0
fi

# 1. Check prerequisites
command -v go >/dev/null 2>&1 || die "Go 1.24+ is required. Install from https://go.dev/dl/"
command -v tmux >/dev/null 2>&1 || die "tmux is required. Install it with your package manager (e.g. apt install tmux)."

GO_VER="$(go env GOVERSION | sed -E 's/^go([0-9]+)\.([0-9]+).*/\1 \2/')"
GO_MAJ="${GO_VER%% *}"
GO_MIN="${GO_VER##* }"
if [[ "$GO_MAJ" -lt 1 || ( "$GO_MAJ" -eq 1 && "$GO_MIN" -lt 24 ) ]]; then
  die "Go 1.24 or newer is required (found $(go version))."
fi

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

generate_totp_secret() {
  if command -v python3 >/dev/null 2>&1; then
    python3 -c "import secrets,base64;print(base64.b32encode(secrets.token_bytes(20)).decode())"
  elif command -v openssl >/dev/null 2>&1 && command -v base32 >/dev/null 2>&1; then
    openssl rand 20 | base32 | tr -d '=\n'
  else
    return 1
  fi
}

GENERATED_TOTP=""
if [[ ! -f "$ENV_FILE" ]]; then
  cp "$SCRIPT_DIR/.env.example" "$ENV_FILE"
  chmod 600 "$ENV_FILE"
  info "Created $ENV_FILE from .env.example"

  if [[ "$NON_INTERACTIVE" -eq 0 && -t 0 ]]; then
    echo ""
    echo "Configure Telegram access for your tmux CLI harnesses (press Enter to skip optional fields):"

    read -r -p "Telegram Bot Token (from @BotFather): " INPUT_TOKEN
    if [[ -n "$INPUT_TOKEN" ]]; then
      set_env_var "$ENV_FILE" "TELEGRAM_BOT_TOKEN" "$INPUT_TOKEN"
    fi

    read -r -p "Allowed Telegram Chat ID(s), comma-separated (leave empty to use /whoami): " INPUT_CHATS
    if [[ -n "$INPUT_CHATS" ]]; then
      set_env_var "$ENV_FILE" "TELEGRAM_ALLOWED_CHAT_IDS" "$INPUT_CHATS"
    fi

    read -r -p "Harness programs allowed without /unlock [claude,agy]: " INPUT_PROGS
    if [[ -n "$INPUT_PROGS" ]]; then
      set_env_var "$ENV_FILE" "SAY_PROGRAMS" "$INPUT_PROGS"
    fi

    read -r -p "Generate a TOTP secret for /unlock (MFA for plain shells)? [Y/n]: " INPUT_GEN_TOTP
    if [[ -z "$INPUT_GEN_TOTP" || "$INPUT_GEN_TOTP" =~ ^[Yy]$ ]]; then
      if GENERATED_TOTP="$(generate_totp_secret)"; then
        set_env_var "$ENV_FILE" "TOTP_SECRET" "$GENERATED_TOTP"
      else
        warn "Could not generate TOTP secret automatically (need python3 or openssl+base32)."
      fi
    fi

    read -r -p "Fallback Topic ID for /attach (optional, leave empty for auto/main chat): " INPUT_TOPIC
    if [[ -n "$INPUT_TOPIC" ]]; then
      set_env_var "$ENV_FILE" "WATCH_TOPIC_ID" "$INPUT_TOPIC"
    fi
    echo ""
  fi
else
  info "Keeping existing $ENV_FILE"
fi

# 4. Install systemd user service on Linux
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

    TOKEN_VALUE="$(grep -E '^TELEGRAM_BOT_TOKEN=' "$ENV_FILE" | head -n1 | cut -d= -f2- || true)"
    if [[ -n "$TOKEN_VALUE" ]]; then
      systemctl --user restart remote-cli-harness.service
      info "Started remote-cli-harness.service"
    else
      warn "TELEGRAM_BOT_TOKEN is empty in $ENV_FILE; service was enabled but not started."
    fi
  else
    warn "systemd user session is not active; skipping service setup."
  fi
fi

# 5. Summary and next steps
echo ""
info "Installation complete."
if [[ -n "$GENERATED_TOTP" ]]; then
  echo ""
  echo "TOTP secret saved to $ENV_FILE."
  echo "Add this key to your authenticator app (Google Authenticator, 1Password, Bitwarden, Authy):"
  echo "  Secret: $GENERATED_TOTP"
  echo "  URI:    otpauth://totp/remote-cli-harness?secret=$GENERATED_TOTP&issuer=remote-cli-harness"
fi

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
