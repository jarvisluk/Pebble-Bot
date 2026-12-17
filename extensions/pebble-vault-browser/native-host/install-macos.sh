#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TEMPLATE_PATH="${SCRIPT_DIR}/com.pebble.vault.json.tmpl"

PEBBLE_BIN="${PEBBLE_BIN:-}"
CHROME_EXTENSION_ID="${CHROME_EXTENSION_ID:-}"
EDGE_EXTENSION_ID="${EDGE_EXTENSION_ID:-}"

usage() {
  cat <<'EOF'
Install Pebble Vault Native Messaging host manifest for Chrome and Microsoft Edge on macOS.

Usage:
  install-macos.sh --chrome-id <id> [--edge-id <id>] [--bin <path/to/pebble>]

Options:
  --chrome-id <id>   Unpacked or store Chrome extension ID (32 lowercase letters a-p)
  --edge-id <id>     Unpacked or store Edge extension ID (defaults to --chrome-id if omitted)
  --bin <path>       Absolute path to the pebble binary (auto-detected if omitted)
  -h, --help         Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --chrome-id)
      CHROME_EXTENSION_ID="${2:-}"
      shift 2
      ;;
    --edge-id)
      EDGE_EXTENSION_ID="${2:-}"
      shift 2
      ;;
    --bin)
      PEBBLE_BIN="${2:-}"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ -z "${PEBBLE_BIN}" ]]; then
  if command -v pebble >/dev/null 2>&1; then
    PEBBLE_BIN="$(command -v pebble)"
  elif [[ -x "/Applications/Pebble.app/Contents/MacOS/pebble" ]]; then
    PEBBLE_BIN="/Applications/Pebble.app/Contents/MacOS/pebble"
  elif [[ -x "${HOME}/.local/bin/pebble" ]]; then
    PEBBLE_BIN="${HOME}/.local/bin/pebble"
  else
    echo "Error: Could not locate pebble binary. Pass --bin /path/to/pebble." >&2
    exit 1
  fi
fi

if [[ -z "${CHROME_EXTENSION_ID}" && -z "${EDGE_EXTENSION_ID}" ]]; then
  echo "Error: Provide at least --chrome-id <id> or --edge-id <id>." >&2
  usage >&2
  exit 1
fi

if [[ -z "${CHROME_EXTENSION_ID}" ]]; then
  CHROME_EXTENSION_ID="${EDGE_EXTENSION_ID}"
fi
if [[ -z "${EDGE_EXTENSION_ID}" ]]; then
  EDGE_EXTENSION_ID="${CHROME_EXTENSION_ID}"
fi

if [[ ! -f "${TEMPLATE_PATH}" ]]; then
  echo "Error: Manifest template not found at ${TEMPLATE_PATH}" >&2
  exit 1
fi

escape_sed() {
  printf '%s' "$1" | sed -e 's/[\/&]/\\&/g'
}

RENDERED="$(
  sed \
    -e "s/{{PEBBLE_BIN_PATH}}/$(escape_sed "${PEBBLE_BIN}")/g" \
    -e "s/{{CHROME_EXTENSION_ID}}/$(escape_sed "${CHROME_EXTENSION_ID}")/g" \
    -e "s/{{EDGE_EXTENSION_ID}}/$(escape_sed "${EDGE_EXTENSION_ID}")/g" \
    "${TEMPLATE_PATH}"
)"

TARGETS=(
  "${HOME}/Library/Application Support/Google/Chrome/NativeMessagingHosts"
  "${HOME}/Library/Application Support/Microsoft Edge/NativeMessagingHosts"
)

for dir in "${TARGETS[@]}"; do
  mkdir -p "${dir}"
  dest="${dir}/com.pebble.vault.json"
  printf '%s\n' "${RENDERED}" > "${dest}"
  chmod 0644 "${dest}"
  echo "Installed: ${dest}"
done

echo "Native Messaging host 'com.pebble.vault' registered for Chrome and Microsoft Edge."
echo "Binary: ${PEBBLE_BIN}"
