#!/usr/bin/env bash
set -euo pipefail
LOCAL_APP="${1:-bin/Pebble.app}"; SSH_HOST="${2:-mac-mini}"; REMOTE_APP="${3:-/Applications/Pebble.app}"
if [ ! -d "$LOCAL_APP" ]; then
  echo "ERROR: local macOS app not found: $LOCAL_APP" >&2
  exit 1
fi
codesign --verify --deep --strict "$LOCAL_APP"
EXPECTED_JSON="$("${LOCAL_APP%/}/Contents/Resources/bin/pebble" version --json)"
read -r EXPECTED_VERSION EXPECTED_COMMIT < <(python3 -c 'import json,sys; d=json.loads(sys.argv[1]); print(d.get("version",""), d.get("commit",""))' "$EXPECTED_JSON")
if [ -z "$EXPECTED_VERSION" ] || [ -z "$EXPECTED_COMMIT" ]; then
  echo "ERROR: failed to read local version info from $LOCAL_APP" >&2
  exit 1
fi
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEPLOY_IDLE_WAIT_SEC="${DEPLOY_IDLE_WAIT_SEC:-180}"
FORCE_RESTART="${FORCE_RESTART:-0}"
PARENT_DIR="$(dirname "$REMOTE_APP")"
APP_NAME="$(basename "$REMOTE_APP")"
STAGING="${PARENT_DIR}/.${APP_NAME}.staging"; BACKUP="${PARENT_DIR}/.${APP_NAME}.prev"
rsync -a --delete -e "ssh -o BatchMode=yes -o ConnectTimeout=10" "${LOCAL_APP%/}/" "${SSH_HOST}:${STAGING}/"
if [ "$FORCE_RESTART" != "1" ] && [ "$DEPLOY_IDLE_WAIT_SEC" != "0" ]; then
  ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" \
    "DEPLOY_IDLE_WAIT_SEC=$(printf '%q' "$DEPLOY_IDLE_WAIT_SEC") FORCE_RESTART=$(printf '%q' "$FORCE_RESTART") python3 - --config '~/Library/Application Support/bot-hub/config/bots.json' --config '~/Library/Application Support/Pebble/config/bots.json'" \
    < "$ROOT/scripts/deploy-idle-check.py"
fi
HEALTH_URL="${HEALTH_URL:-http://127.0.0.1:3789/healthz}"
REMOTE_OUTPUT="$(ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" bash -s -- "$REMOTE_APP" "$STAGING" "$BACKUP" "$HEALTH_URL" <<'EOF'
set -euo pipefail
APP_PATH="$1"
STAGING="$2"
BACKUP="$3"
HEALTH_URL="$4"

codesign --verify --deep --strict "$STAGING"
APP_EXE="${APP_PATH}/Contents/MacOS/Pebble"
SIDECAR_EXE="${APP_PATH}/Contents/Resources/bin/pebble"
HOST_DAEMON_PAT="${SIDECAR_EXE} host-daemon"
SERVE_PAT="${SIDECAR_EXE} serve"

is_hub_running() {
  pgrep -f "$APP_EXE" >/dev/null 2>&1 || pgrep -f "$HOST_DAEMON_PAT" >/dev/null 2>&1 || pgrep -f "$SERVE_PAT" >/dev/null 2>&1
}

osascript -e 'on run argv' -e 'tell application (item 1 of argv) to quit' -e 'end run' -- "$APP_PATH" >/dev/null 2>&1 || true
for _ in $(seq 1 32); do
  if ! is_hub_running; then
    break
  fi
  sleep 0.25
done
pkill -TERM -f "$APP_EXE" >/dev/null 2>&1 || true
pkill -TERM -f "$HOST_DAEMON_PAT" >/dev/null 2>&1 || true
pkill -TERM -f "$SERVE_PAT" >/dev/null 2>&1 || true
for i in $(seq 1 32); do
  if ! is_hub_running; then
    break
  fi
  if [ "$i" -eq 8 ]; then
    # Second SIGTERM aborts the 30s graceful drain cleanly before falling back to SIGKILL.
    pkill -TERM -f "$HOST_DAEMON_PAT" >/dev/null 2>&1 || true
    pkill -TERM -f "$SERVE_PAT" >/dev/null 2>&1 || true
  fi
  sleep 0.25
done
pkill -KILL -f "$APP_EXE" >/dev/null 2>&1 || true
pkill -KILL -f "$HOST_DAEMON_PAT" >/dev/null 2>&1 || true
pkill -KILL -f "$SERVE_PAT" >/dev/null 2>&1 || true
sleep 0.3

rm -rf "$BACKUP"
HAD_BACKUP=0
if [ -d "$APP_PATH" ]; then
  mv "$APP_PATH" "$BACKUP"
  HAD_BACKUP=1
fi

restore_backup() {
  if [ "$HAD_BACKUP" -eq 1 ] && [ -d "$BACKUP" ]; then
    rm -rf "$APP_PATH"
    mv "$BACKUP" "$APP_PATH"
    open -g -a "$APP_PATH" >/dev/null 2>&1 || true
  fi
}

if ! mv "$STAGING" "$APP_PATH"; then
  restore_backup
  exit 1
fi

if ! open -g -a "$APP_PATH"; then
  restore_backup
  exit 1
fi

rm -rf "$BACKUP"

READY=0
for _ in $(seq 1 40); do
  if pgrep -f "$APP_EXE" >/dev/null 2>&1 && pgrep -f "$SIDECAR_EXE" >/dev/null 2>&1 && curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
    READY=1
    break
  fi
  sleep 0.5
done
if [ "$READY" -ne 1 ]; then
  echo "ERROR: remote Pebble failed health check ($HEALTH_URL) after restart" >&2
  exit 1
fi

"$SIDECAR_EXE" version --json
EOF
)"
echo "$REMOTE_OUTPUT"
REMOTE_JSON="$(printf '%s\n' "$REMOTE_OUTPUT" | awk '/^\{/{line=$0} END{print line}')"
python3 -c '
import json, sys
exp_v, exp_c, raw = sys.argv[1], sys.argv[2], sys.argv[3]
if not raw:
    raise SystemExit("ERROR: missing version json from remote host")
got = json.loads(raw)
got_v, got_c = got.get("version", ""), got.get("commit", "")
if got_v != exp_v or got_c != exp_c:
    raise SystemExit(f"ERROR: remote mismatch: got version={got_v} commit={got_c}, expected version={exp_v} commit={exp_c}")
print(f"Deployed {got_v} ({got_c}) to remote successfully")
' "$EXPECTED_VERSION" "$EXPECTED_COMMIT" "$REMOTE_JSON"
