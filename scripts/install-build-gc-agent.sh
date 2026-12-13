#!/usr/bin/env bash
set -euo pipefail

if [ "$(uname -s)" != "Darwin" ]; then
  echo "install-build-gc-agent: macOS launchd only (current OS: $(uname -s))" >&2
  exit 1
fi

ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
MAIN_RAW="$(git -C "$ROOT" worktree list --porcelain 2>/dev/null | awk '/^worktree / { sub(/^worktree /, ""); print; exit }')"
if [ -n "$MAIN_RAW" ] && [ -d "$MAIN_RAW" ]; then
  MAIN_ROOT="$(cd "$MAIN_RAW" && pwd -P)"
else
  MAIN_ROOT="$ROOT"
fi

LABEL="local.pebble.build-gc"
PLIST="$HOME/Library/LaunchAgents/${LABEL}.plist"
LOG_PATH="$HOME/Library/Caches/Pebble/build-gc.log"
PYTHON_BIN="$(command -v python3)"
ACTION="install"
HOUR=4
MINUTE=15

while [ $# -gt 0 ]; do
  case "$1" in
    --install)
      ACTION="install"
      shift
      ;;
    --uninstall)
      ACTION="uninstall"
      shift
      ;;
    --status)
      ACTION="status"
      shift
      ;;
    --hour)
      HOUR="$2"
      shift 2
      ;;
    --minute)
      MINUTE="$2"
      shift 2
      ;;
    -h|--help)
      echo "Usage: scripts/install-build-gc-agent.sh [--install | --uninstall | --status] [--hour H] [--minute M]"
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

UID_NUM="$(id -u)"

case "$ACTION" in
  status)
    if [ -f "$PLIST" ]; then
      echo "plist: $PLIST"
      launchctl print "gui/${UID_NUM}/${LABEL}" 2>/dev/null | head -n 20 || echo "not loaded"
    else
      echo "not installed ($PLIST missing)"
    fi
    ;;
  uninstall)
    launchctl bootout "gui/${UID_NUM}" "$PLIST" 2>/dev/null || true
    rm -f "$PLIST"
    echo "Uninstalled $LABEL"
    ;;
  install)
    mkdir -p "$(dirname "$PLIST")" "$(dirname "$LOG_PATH")"
    cat > "$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>${LABEL}</string>
  <key>ProgramArguments</key>
  <array>
    <string>${PYTHON_BIN}</string>
    <string>${MAIN_ROOT}/scripts/build-gc.py</string>
    <string>--root</string>
    <string>${MAIN_ROOT}</string>
  </array>
  <key>StartCalendarInterval</key>
  <dict>
    <key>Hour</key>
    <integer>${HOUR}</integer>
    <key>Minute</key>
    <integer>${MINUTE}</integer>
  </dict>
  <key>Nice</key>
  <integer>15</integer>
  <key>LowPriorityIO</key>
  <true/>
  <key>ProcessType</key>
  <string>Background</string>
  <key>StandardOutPath</key>
  <string>${LOG_PATH}</string>
  <key>StandardErrorPath</key>
  <string>${LOG_PATH}</string>
</dict>
</plist>
EOF
    plutil -lint "$PLIST" >/dev/null
    launchctl bootout "gui/${UID_NUM}" "$PLIST" 2>/dev/null || true
    launchctl bootstrap "gui/${UID_NUM}" "$PLIST"
    echo "Installed and loaded $LABEL (daily at $(printf '%02d:%02d' "$HOUR" "$MINUTE"), script: ${MAIN_ROOT}/scripts/build-gc.py)"
    ;;
esac
