#!/usr/bin/env bash
set -euo pipefail

# Optional Voice STT plugin installer for remote-cli-harness.
# Installs typhoon-asr (Rust + CPU) and exports a Typhoon ASR model for on-demand transcription.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ORIG_ARGS=("$@")
BIN_DIR="${BIN_DIR:-$HOME/.local/bin}"
BIN_PATH="$BIN_DIR/typhoon-asr"
DATA_DIR="${DATA_DIR:-$HOME/.local/share/typhoon-asr}"
MODELS_ROOT="$DATA_DIR/models"
CONFIG_DIR="${CONFIG_DIR:-$HOME/.config/remote-cli-harness}"
ENV_FILE="$CONFIG_DIR/.env"

MODEL_CHOICE="edge"
TYPHOON_ASR_COMMIT="${TYPHOON_ASR_COMMIT:-0974c697eea4070981d3eb13adced1e06113a1d3}"
FORCE=0
UNINSTALL=0
SKIP_RESTART=0
AUTO_YES=0

usage() {
  cat <<'EOF'
Usage: ./install-stt.sh [options]

Optional Voice STT plugin installer for remote-cli-harness (Rust + CPU, on-demand).

Options:
  --model <edge|realtime>   Model to install: edge (33M, default) or realtime (115M)
  --force                   Rebuild binary and re-export model even if already installed
  --yes, --non-interactive  Install missing dependencies automatically without prompting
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
    --force)                 FORCE=1; shift ;;
    --yes|--non-interactive) AUTO_YES=1; shift ;;
    --skip-restart)          SKIP_RESTART=1; shift ;;
    --uninstall)             UNINSTALL=1; shift ;;
    -h|--help)               usage; exit 0 ;;
    *)                       echo "Unknown option: $1" >&2; usage >&2; exit 1 ;;
  esac
done

info() { printf '[remote-cli-harness:stt] %s\n' "$*"; }
warn() { printf '[remote-cli-harness:stt] WARNING: %s\n' "$*" >&2; }
die()  { printf '[remote-cli-harness:stt] ERROR: %s\n' "$*" >&2; exit 1; }

detect_env() {
  local uname_s
  uname_s="$(uname -s 2>/dev/null || echo unknown)"
  case "$uname_s" in
    MINGW*|MSYS*|CYGWIN*) echo "windows-bash" ;;
    Darwin)               echo "macos" ;;
    Linux)
      if grep -qiE '(microsoft|wsl)' /proc/version 2>/dev/null; then
        echo "wsl"
      else
        echo "linux"
      fi
      ;;
    *) echo "unknown" ;;
  esac
}

confirm_install() {
  local prompt="$1"
  if [[ "$AUTO_YES" -eq 1 ]]; then
    return 0
  fi
  if [[ -t 0 ]]; then
    local ans
    read -r -p "$prompt [Y/n]: " ans
    [[ -z "$ans" || "$ans" =~ ^[Yy]$ ]]
    return $?
  fi
  return 1
}

install_system_packages() {
  local pkgs=("$@")
  [[ ${#pkgs[@]} -gt 0 ]] || return 0

  if command -v apt-get >/dev/null 2>&1; then
    confirm_install "Install missing packages (${pkgs[*]}) via apt?" || die "Missing required packages: ${pkgs[*]}"
    if [[ "$(id -u)" -eq 0 ]]; then
      apt-get update && apt-get install -y "${pkgs[@]}"
    else
      sudo apt-get update && sudo apt-get install -y "${pkgs[@]}"
    fi
  elif command -v brew >/dev/null 2>&1; then
    confirm_install "Install missing packages (${pkgs[*]}) via Homebrew?" || die "Missing required packages: ${pkgs[*]}"
    brew install "${pkgs[@]}"
  elif command -v dnf >/dev/null 2>&1; then
    confirm_install "Install missing packages (${pkgs[*]}) via dnf?" || die "Missing required packages: ${pkgs[*]}"
    sudo dnf install -y "${pkgs[@]}"
  elif command -v pacman >/dev/null 2>&1; then
    confirm_install "Install missing packages (${pkgs[*]}) via pacman?" || die "Missing required packages: ${pkgs[*]}"
    sudo pacman -Sy --noconfirm "${pkgs[@]}"
  else
    die "Missing required tools (${pkgs[*]}) and no supported package manager (apt/brew/dnf/pacman) was found."
  fi
}

ensure_rust_or_docker() {
  if [[ -f "$HOME/.cargo/env" ]]; then
    # shellcheck disable=SC1091
    source "$HOME/.cargo/env"
  fi
  if command -v cargo >/dev/null 2>&1 || command -v docker >/dev/null 2>&1; then
    return 0
  fi
  confirm_install "Neither Rust (cargo) nor Docker is installed. Install Rust toolchain (rustup) to build typhoon-asr?" || \
    die "Rust (cargo) or Docker is required to build typhoon-asr."
  info "Installing Rust toolchain via rustup..."
  curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs | sh -s -- -y --profile minimal
  # shellcheck disable=SC1091
  source "$HOME/.cargo/env"
  command -v cargo >/dev/null 2>&1 || die "Rust installation finished but cargo is still not on PATH."
}

ensure_uv_or_python_deps() {
  export PATH="$HOME/.local/bin:$PATH"
  if command -v uv >/dev/null 2>&1; then
    return 0
  fi
  if command -v python3 >/dev/null 2>&1 && python3 -c "import torch, numpy, safetensors, sentencepiece, yaml" >/dev/null 2>&1; then
    return 0
  fi
  confirm_install "uv (Python runner) is needed to export the model weights once. Install uv?" || \
    die "uv or python3 (with torch, numpy, safetensors, sentencepiece, pyyaml) is required."
  info "Installing uv..."
  curl -LsSf https://astral.sh/uv/install.sh | sh
  export PATH="$HOME/.local/bin:$PATH"
  command -v uv >/dev/null 2>&1 || die "uv installation finished but uv is not on PATH."
}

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

ENV_KIND="$(detect_env)"
if [[ "$ENV_KIND" == "windows-bash" ]]; then
  if command -v wsl.exe >/dev/null 2>&1; then
    info "Detected Windows shell; forwarding to WSL..."
    WSL_SCRIPT="$(wsl.exe wslpath -a "$SCRIPT_DIR/install-stt.sh" 2>/dev/null | tr -d '\r' || true)"
    if [[ -n "$WSL_SCRIPT" ]]; then
      exec wsl.exe bash "$WSL_SCRIPT" "${ORIG_ARGS[@]}"
    fi
  fi
  die "Detected Windows shell. Run this installer inside WSL2 (Ubuntu) or run install.ps1 from PowerShell."
fi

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
    # Upstream fits its keyword verifiers to this exact checkpoint.
    NEMO_SHA256="5a66e44bf6467c91ca01898cd166c7c57dc1482f5da66026fc87102fd78aa3b9"
    ;;
  realtime)
    MODEL_NAME="typhoon-asr-realtime"
    HF_URL="https://huggingface.co/typhoon-ai/typhoon-asr-realtime/resolve/main/typhoon-asr-realtime.nemo"
    NEMO_FILE="typhoon-asr-realtime.nemo"
    NEMO_SHA256="d3b731545a0a5cc9841e6b0fcb54cc87a38feae30cb987bb279a57b6734cbce2"
    ;;
  *)
    die "Unsupported --model '$MODEL_CHOICE' (use 'edge' or 'realtime')."
    ;;
esac

MISSING_PKGS=()
command -v ffmpeg >/dev/null 2>&1 || MISSING_PKGS+=(ffmpeg)
command -v curl >/dev/null 2>&1   || MISSING_PKGS+=(curl)
command -v git >/dev/null 2>&1    || MISSING_PKGS+=(git)
if [[ ${#MISSING_PKGS[@]} -gt 0 ]]; then
  install_system_packages "${MISSING_PKGS[@]}"
fi

MODEL_DIR="$MODELS_ROOT/$MODEL_NAME"
NEED_BUILD=0
NEED_EXPORT=0
if [[ "$FORCE" -eq 1 || ! -x "$BIN_PATH" ]]; then
  NEED_BUILD=1
fi
if [[ "$FORCE" -eq 1 || ! -f "$MODEL_DIR/model.safetensors" ]]; then
  NEED_EXPORT=1
fi

if [[ "$NEED_BUILD" -eq 1 ]]; then
  ensure_rust_or_docker
fi
if [[ "$NEED_EXPORT" -eq 1 ]]; then
  ensure_uv_or_python_deps
fi

if [[ "$NEED_BUILD" -eq 1 || "$NEED_EXPORT" -eq 1 ]]; then
  WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/typhoon-stt-install.XXXXXX")"
  trap 'rm -rf "$WORK_DIR"' EXIT
  info "Fetching typhoon-asr-inference at $TYPHOON_ASR_COMMIT..."
  # Pinned so the engine matches the one measured in README.md; override TYPHOON_ASR_COMMIT to move.
  git init -q "$WORK_DIR/repo"
  git -C "$WORK_DIR/repo" fetch -q --depth 1 https://github.com/pongib/typhoon-asr-inference "$TYPHOON_ASR_COMMIT"
  git -C "$WORK_DIR/repo" checkout -q --detach FETCH_HEAD
fi

if [[ "$NEED_BUILD" -eq 1 ]]; then
  mkdir -p "$BIN_DIR"
  if command -v cargo >/dev/null 2>&1; then
    info "Building typhoon-asr natively with cargo..."
    (cd "$WORK_DIR/repo/engine" && cargo build --release --bin typhoon-asr)
  elif command -v docker >/dev/null 2>&1; then
    info "Building typhoon-asr in Docker (rust:1.90-bookworm)..."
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
  ACTUAL_SHA="$(sha256sum "$WORK_DIR/$NEMO_FILE" 2>/dev/null | cut -d' ' -f1 || shasum -a 256 "$WORK_DIR/$NEMO_FILE" | cut -d' ' -f1)"
  [[ "$ACTUAL_SHA" == "$NEMO_SHA256" ]] || \
    die "$NEMO_FILE has sha256 $ACTUAL_SHA, expected $NEMO_SHA256. Hugging Face serves a different checkpoint than the one this plugin was tested with."

  EXPORT_SCRIPT="$WORK_DIR/repo/engine/tools/export_weights.py"
  info "Exporting weights to $MODEL_DIR..."
  if command -v uv >/dev/null 2>&1; then
    uv run --with torch --with numpy --with safetensors --with sentencepiece --with pyyaml \
      python3 "$EXPORT_SCRIPT" "$WORK_DIR/$NEMO_FILE" "$MODEL_DIR"
  else
    python3 "$EXPORT_SCRIPT" "$WORK_DIR/$NEMO_FILE" "$MODEL_DIR"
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
