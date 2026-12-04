#!/usr/bin/env bash
set -euo pipefail

CONFIG_DIR="${HOME:-/home/harness}/.config/remote-cli-harness"
ENV_FILE="$CONFIG_DIR/.env"

mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"

if [[ ! -f "$ENV_FILE" && -f /etc/remote-cli-harness/.env.example ]]; then
  cp /etc/remote-cli-harness/.env.example "$ENV_FILE"
  chmod 600 "$ENV_FILE"
  if [[ -x /usr/local/bin/typhoon-asr && -d /opt/typhoon-asr/models/typhoon-asr-edge ]]; then
    printf '\nSTT_BIN=/usr/local/bin/typhoon-asr\nSTT_MODEL=/opt/typhoon-asr/models/typhoon-asr-edge\n' >> "$ENV_FILE"
  fi
fi

# Without a token the daemon exits at once and restart: unless-stopped would loop on it,
# which also blocks `docker exec` and `docker cp`. Idling keeps the container reachable for setup.
if [[ $# -eq 0 && -z "${TELEGRAM_BOT_TOKEN:-}" ]] && ! grep -qE '^TELEGRAM_BOT_TOKEN=.+' "$ENV_FILE" 2>/dev/null; then
  echo "remote-cli-harness: TELEGRAM_BOT_TOKEN is not set, so the bot is not running."
  echo "Configure it, then restart the container:"
  echo "  docker exec -it remote-cli-harness remote-cli-harness setup"
  echo "  docker compose restart"
  exec sleep infinity
fi

exec /usr/local/bin/remote-cli-harness "$@"
