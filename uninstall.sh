#!/usr/bin/env bash
set -euo pipefail

# Uninstaller wrapper for remote-cli-harness. Passes all flags (such as --purge) to install.sh --uninstall.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec "$SCRIPT_DIR/install.sh" --uninstall "$@"
