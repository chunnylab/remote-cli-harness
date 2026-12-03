#!/usr/bin/env bash
set -euo pipefail

# Optional Voice STT plugin installer for remote-cli-harness.
# Installs typhoon-asr (Rust + CPU) and exports a Typhoon ASR model for on-demand transcription.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_DIR="${BIN_DIR:-$HOME/.local/bin}"
BIN_PATH="$BIN_DIR/typhoon-asr"
DATA_DIR="${DATA_DIR:-$HOME/.local/share/typhoon-asr}"
MODELS_ROOT="$DATA_DIR/models"
CONFIG_DIR="${CONFIG_DIR:-$HOME/.config/remote-cli-harness}"
ENV_FILE="$CONFIG_DIR/.env"

MODEL_CHOICE="edge"
FORCE=0
UNINSTALL=0
SKIP_RESTART=0

usage() {
  cat <<'EOF'
Usage: ./install-stt.sh [options]

Optional Voice STT plugin installer for remote-cli-harness (Rust + CPU, on-demand).

Options:
  --model <edge|realtime>   Model to install: edge (33M, default) or realtime (115M)
  --force                   Rebuild binary and re-export model even if already installed
  --skip-restart            Do not restart remote-cli-harness.service after updating .env
  --uninstall               Remove typhoon-asr binary, models, and STT_* settings from .env
  -h, --help                Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --model)
      [[ $# -ge 2 ]] || { echo "Missing value for --model" >&2; exit 1; }
      MODEL_CHOICE="$2"
      shift 2
      ;;
    --force)        FORCE=1; shift ;;
    --skip-restart) SKIP_RESTART=1; shift ;;
    --uninstall)    UNINSTALL=1; shift ;;
    -h|--help)      usage; exit 0 ;;
    *)              echo "Unknown option: $1" >&2; usage >&2; exit 1 ;;
  esac
done

info() { printf '[remote-cli-harness:stt] %s\n' "$*"; }
warn() { printf '[remote-cli-harness:stt] WARNING: %s\n' "$*" >&2; }
die()  { printf '[remote-cli-harness:stt] ERROR: %s\n' "$*" >&2; exit 1; }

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

remove_env_var() {
  local file="$1" key="$2" tmp
  [[ -f "$file" ]] || return 0
  tmp="$(mktemp "$CONFIG_DIR/.env.tmp.XXXXXX")"
  chmod 600 "$tmp"
  awk -v k="$key" 'index($0, k "=") != 1 { print }' "$file" > "$tmp"
  mv "$tmp" "$file"
}

restart_service_if_active() {
  if [[ "$SKIP_RESTART" -eq 0 ]] && command -v systemctl >/dev/null 2>&1; then
    if systemctl --user is-active --quiet remote-cli-harness.service 2>/dev/null; then
      systemctl --user restart remote-cli-harness.service
      info "Restarted remote-cli-harness.service"
    fi
  fi
}

if [[ "$UNINSTALL" -eq 1 ]]; then
  rm -f "$BIN_PATH"
  rm -rf "$DATA_DIR"
  remove_env_var "$ENV_FILE" "STT_BIN"
  remove_env_var "$ENV_FILE" "STT_MODEL"
  remove_env_var "$ENV_FILE" "STT_KEYWORDS"
  remove_env_var "$ENV_FILE" "STT_CHUNK_SECONDS"
  remove_env_var "$ENV_FILE" "STT_CMD"
  restart_service_if_active
  info "Removed typhoon-asr binary, models, and STT settings."
  exit 0
fi

case "$MODEL_CHOICE" in
  edge)
    MODEL_NAME="typhoon-asr-edge"
    HF_URL="https://huggingface.co/typhoon-ai/typhoon-asr-edge/resolve/main/typhoon_asr_edge.nemo"
    NEMO_FILE="typhoon_asr_edge.nemo"
    ;;
  realtime)
    MODEL_NAME="typhoon-asr-realtime"
    HF_URL="https://huggingface.co/typhoon-ai/typhoon-asr-realtime/resolve/main/typhoon-asr-realtime.nemo"
    NEMO_FILE="typhoon-asr-realtime.nemo"
    ;;
  *)
    die "Unsupported --model '$MODEL_CHOICE' (use 'edge' or 'realtime')."
    ;;
esac

command -v ffmpeg >/dev/null 2>&1 || die "ffmpeg is required for audio conversion (e.g. apt install ffmpeg)."
command -v curl >/dev/null 2>&1 || die "curl is required."
command -v git >/dev/null 2>&1 || die "git is required."

MODEL_DIR="$MODELS_ROOT/$MODEL_NAME"
NEED_BUILD=0
NEED_EXPORT=0
if [[ "$FORCE" -eq 1 || ! -x "$BIN_PATH" ]]; then
  NEED_BUILD=1
fi
if [[ "$FORCE" -eq 1 || ! -f "$MODEL_DIR/model.safetensors" ]]; then
  NEED_EXPORT=1
fi

if [[ "$NEED_BUILD" -eq 1 || "$NEED_EXPORT" -eq 1 ]]; then
  WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/typhoon-stt-install.XXXXXX")"
  trap 'rm -rf "$WORK_DIR"' EXIT
  info "Cloning typhoon-asr-inference..."
  git clone --depth 1 https://github.com/pongib/typhoon-asr-inference "$WORK_DIR/repo" >/dev/null 2>&1
fi

if [[ "$NEED_BUILD" -eq 1 ]]; then
  mkdir -p "$BIN_DIR"
  if command -v cargo >/dev/null 2>&1; then
    info "Building typhoon-asr natively with cargo..."
    (cd "$WORK_DIR/repo/engine" && cargo build --release --bin typhoon-asr)
  elif command -v docker >/dev/null 2>&1; then
    info "cargo not found on host; building typhoon-asr in Docker (rust:1.90-bookworm)..."
    mkdir -p "$WORK_DIR/cargo"
    docker run --rm -u "$(id -u):$(id -g)" \
      -v "$WORK_DIR/repo:/src" -w /src/engine \
      -e CARGO_HOME="$WORK_DIR/cargo" \
      rust:1.90-bookworm \
      cargo build --release --bin typhoon-asr
  else
    die "Either Rust (cargo) or Docker is required to build typhoon-asr."
  fi
  cp "$WORK_DIR/repo/engine/target/release/typhoon-asr" "$BIN_PATH.new"
  chmod 755 "$BIN_PATH.new"
  mv "$BIN_PATH.new" "$BIN_PATH"
  info "Installed binary to $BIN_PATH"
else
  info "Using existing binary at $BIN_PATH (pass --force to rebuild)"
fi

if [[ "$NEED_EXPORT" -eq 1 ]]; then
  mkdir -p "$MODELS_ROOT"
  rm -rf "$MODEL_DIR"
  cp -r "$WORK_DIR/repo/models/$MODEL_NAME" "$MODEL_DIR"

  info "Downloading $NEMO_FILE from Hugging Face..."
  curl -fsSL -o "$WORK_DIR/$NEMO_FILE" "$HF_URL"

  EXPORT_SCRIPT="$WORK_DIR/repo/engine/tools/export_weights.py"
  info "Exporting weights to $MODEL_DIR..."
  if command -v uv >/dev/null 2>&1; then
    uv run --with torch --with numpy --with safetensors --with sentencepiece --with pyyaml \
      python3 "$EXPORT_SCRIPT" "$WORK_DIR/$NEMO_FILE" "$MODEL_DIR"
  elif command -v python3 >/dev/null 2>&1; then
    python3 "$EXPORT_SCRIPT" "$WORK_DIR/$NEMO_FILE" "$MODEL_DIR"
  else
    die "uv or python3 (with torch, numpy, safetensors, sentencepiece, pyyaml) is required to export weights."
  fi
  info "Exported model to $MODEL_DIR"
else
  info "Using existing model at $MODEL_DIR (pass --force to re-export)"
fi

mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"
if [[ ! -f "$ENV_FILE" && -f "$SCRIPT_DIR/.env.example" ]]; then
  cp "$SCRIPT_DIR/.env.example" "$ENV_FILE"
  chmod 600 "$ENV_FILE"
fi
if [[ -f "$ENV_FILE" ]]; then
  set_env_var "$ENV_FILE" "STT_BIN" "$BIN_PATH"
  set_env_var "$ENV_FILE" "STT_MODEL" "$MODEL_DIR"
  info "Configured STT_BIN and STT_MODEL in $ENV_FILE"
else
  warn "$ENV_FILE not found; set STT_BIN=$BIN_PATH and STT_MODEL=$MODEL_DIR manually."
fi

restart_service_if_active
info "STT plugin setup complete. Send a voice note in Telegram to test."
