#!/usr/bin/env bash
set -euo pipefail

CONFIG_DIR="/root/.config/remote-cli-harness"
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

exec /usr/local/bin/remote-cli-harness "$@"
