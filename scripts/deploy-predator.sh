#!/usr/bin/env bash
set -euo pipefail
FORCE_DEPLOY="${FORCE_DEPLOY:-0}"
POSITIONAL=()
for arg in "$@"; do
  case "$arg" in
    --force) FORCE_DEPLOY=1 ;;
    *) POSITIONAL+=("$arg") ;;
  esac
done
SSH_HOST="${POSITIONAL[0]:-predator}"; REMOTE_BIN="${POSITIONAL[1]:-/home/acer/srv/pebble/bin/pebble}"; SERVICE_NAME="${POSITIONAL[2]:-pebble.service}"; HEALTH_URL="${POSITIONAL[3]:-http://127.0.0.1:3789/healthz}"
if [ "$SSH_HOST" = "predator" ]; then
  if ! ssh -o BatchMode=yes -o ConnectTimeout=3 predator true >/dev/null 2>&1; then
    SSH_HOST="acer"
  fi
fi
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-$(python3 "$ROOT/scripts/version.py" show --field version)}"
GIT_COMMIT="${GIT_COMMIT:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)}"
BUILD_DATE="${BUILD_DATE:-$(TZ=UTC0 git -C "$ROOT" show -s --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ)}"
GO_TAGS="${GO_TAGS:-}"
if [ -z "$GO_TAGS" ] && [ -f "$ROOT/scripts/go-build-tags.txt" ]; then
  GO_TAGS="$(grep -v '^#' "$ROOT/scripts/go-build-tags.txt" | grep -v '^$' | paste -sd, - || true)"
fi
GO_TAG_ARGS=()
if [ -n "$GO_TAGS" ]; then
  GO_TAG_ARGS=(-tags="$GO_TAGS")
fi
LDFLAGS="-s -w -X bot-hub/internal/protocol.AppVersion=$VERSION -X bot-hub/internal/protocol.BuildCommit=$GIT_COMMIT -X bot-hub/internal/protocol.BuildDate=$BUILD_DATE"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT
TMP_BIN="$TMP_DIR/pebble"
(
  cd "$ROOT"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath "${GO_TAG_ARGS[@]}" -ldflags="$LDFLAGS" -o "$TMP_BIN" ./cmd/pebble
)
BIN_DIR="$(dirname "$REMOTE_BIN")"
BIN_NAME="$(basename "$REMOTE_BIN")"
REMOTE_CONFIG="${REMOTE_CONFIG:-$(dirname "$BIN_DIR")/config/bots.json}"
DEPLOY_IDLE_WAIT_SEC="${DEPLOY_IDLE_WAIT_SEC:-180}"
FORCE_RESTART="${FORCE_RESTART:-0}"
POST_DEPLOY_TIMEOUT_SEC="${POST_DEPLOY_TIMEOUT_SEC:-30}"
if [ "$FORCE_DEPLOY" = "1" ]; then
  FORCE_RESTART=1
fi
STAGING="${BIN_DIR}/.${BIN_NAME}.staging"; BACKUP="${BIN_DIR}/.${BIN_NAME}.prev"
# Pre-deploy health gates (load, disk, active pebble health / heavy tasks).
BASELINE_JSON="$(ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" "$(printf '%q' "$REMOTE_BIN") health --config $(printf '%q' "$REMOTE_CONFIG") --no-harnesses --json 2>/dev/null" || true)"
BASELINE_JSON_B64="$(printf '%s' "$BASELINE_JSON" | base64 | tr -d '\n')"
PRE_GATE_ARGS=(--target-dir "$BIN_DIR" --url "$HEALTH_URL" --config "$REMOTE_CONFIG" --pebble-bin "$REMOTE_BIN")
if [ "$FORCE_DEPLOY" = "1" ] || [ "$FORCE_RESTART" = "1" ]; then
  PRE_GATE_ARGS+=(--force)
fi
ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" \
  "FORCE_DEPLOY=$(printf '%q' "$FORCE_DEPLOY") FORCE_RESTART=$(printf '%q' "$FORCE_RESTART") python3 - pre-deploy $(printf '%q ' "${PRE_GATE_ARGS[@]}")" \
  < "$ROOT/scripts/deploy_gate.py"
ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" "mkdir -p $(printf '%q' "$BIN_DIR") && cat > $(printf '%q' "$STAGING") && chmod 755 $(printf '%q' "$STAGING")" < "$TMP_BIN"
if [ "$FORCE_RESTART" != "1" ] && [ "$DEPLOY_IDLE_WAIT_SEC" != "0" ]; then
  ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" \
    "DEPLOY_IDLE_WAIT_SEC=$(printf '%q' "$DEPLOY_IDLE_WAIT_SEC") FORCE_RESTART=$(printf '%q' "$FORCE_RESTART") python3 - --url $(printf '%q' "$HEALTH_URL") --config $(printf '%q' "$REMOTE_CONFIG")" \
    < "$ROOT/scripts/deploy-idle-check.py"
fi
REMOTE_OUT="$TMP_DIR/remote.out"
ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" bash -s -- "$REMOTE_BIN" "$STAGING" "$BACKUP" "$SERVICE_NAME" "$HEALTH_URL" "$VERSION" "$GIT_COMMIT" <<'EOF' > "$REMOTE_OUT"
set -euo pipefail
REMOTE_BIN="$1"
STAGING="$2"
BACKUP="$3"
SERVICE_NAME="$4"
HEALTH_URL="$5"
EXP_VER="$6"
EXP_COMMIT="$7"

export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
BIN_DIR="$(dirname "$REMOTE_BIN")"
BIN_NAME="$(basename "$REMOTE_BIN")"

STAGING_JSON="$("$STAGING" version --json)"
if ! printf '%s\n' "$STAGING_JSON" | grep -Fq "\"version\":\"$EXP_VER\""; then
  echo "ERROR: staging version mismatch: $STAGING_JSON" >&2
  rm -f "$STAGING"
  exit 1
fi
if ! printf '%s\n' "$STAGING_JSON" | grep -Fq "\"commit\":\"$EXP_COMMIT\""; then
  echo "ERROR: staging commit mismatch: $STAGING_JSON" >&2
  rm -f "$STAGING"
  exit 1
fi

HAD_BACKUP=0
if [ -f "$REMOTE_BIN" ]; then
  cp -p "$REMOTE_BIN" "$BACKUP"
  HAD_BACKUP=1
fi

restore_backup() {
  if [ "$HAD_BACKUP" -eq 1 ] && [ -f "$BACKUP" ]; then
    mv -f "$BACKUP" "$REMOTE_BIN" >/dev/null 2>&1 || true
    systemctl --user restart "$SERVICE_NAME" >/dev/null 2>&1 || true
  fi
}

if ! mv -f "$STAGING" "$REMOTE_BIN"; then
  restore_backup
  exit 1
fi

if [ "$BIN_NAME" = "pebble" ]; then
  ln -sf pebble "${BIN_DIR}/bot-hub"
fi

if ! systemctl --user restart "$SERVICE_NAME"; then
  restore_backup
  exit 1
fi

READY=0
for _ in $(seq 1 60); do
  if systemctl --user is-active --quiet "$SERVICE_NAME" && curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
    READY=1
    break
  fi
  sleep 0.5
done

if [ "$READY" -ne 1 ]; then
  restore_backup
  echo "ERROR: remote $SERVICE_NAME failed health check" >&2
  exit 1
fi

"$REMOTE_BIN" version --json
EOF
cat "$REMOTE_OUT"
# Post-deploy 30s verification (HTTP :3789 + pebble health --no-harnesses); rollback .pebble.prev on failure.
if ! ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" \
  "BASE_FILE=\$(mktemp); trap 'rm -f \"\$BASE_FILE\"' EXIT; if [ -n $(printf '%q' "$BASELINE_JSON_B64") ]; then printf '%s' $(printf '%q' "$BASELINE_JSON_B64") | base64 -d > \"\$BASE_FILE\" 2>/dev/null || : > \"\$BASE_FILE\"; fi; python3 - post-deploy --url $(printf '%q' "$HEALTH_URL") --timeout-sec $(printf '%q' "$POST_DEPLOY_TIMEOUT_SEC") --config $(printf '%q' "$REMOTE_CONFIG") --pebble-bin $(printf '%q' "$REMOTE_BIN") --baseline-json \"\$BASE_FILE\"" \
  < "$ROOT/scripts/deploy_gate.py"; then
  echo "ERROR: post-deploy verification failed on $SSH_HOST; rolling back to $BACKUP" >&2
  ssh -o BatchMode=yes -o ConnectTimeout=10 "$SSH_HOST" bash -s -- "$REMOTE_BIN" "$BACKUP" "$SERVICE_NAME" <<'EOF' || true
set -euo pipefail
REMOTE_BIN="$1"; BACKUP="$2"; SERVICE_NAME="$3"
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
if [ -f "$BACKUP" ]; then
  mv -f "$BACKUP" "$REMOTE_BIN"
  systemctl --user restart "$SERVICE_NAME"
fi
EOF
  exit 1
fi
REMOTE_JSON="$(awk '/^\{/{line=$0} END{print line}' "$REMOTE_OUT")"
python3 -c '
import json, sys
exp_v, exp_c, host, raw = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
if not raw:
    raise SystemExit("ERROR: missing version json from remote host")
got = json.loads(raw)
got_v, got_c = got.get("version", ""), got.get("commit", "")
if got_v != exp_v or got_c != exp_c:
    raise SystemExit(f"ERROR: remote mismatch on {host}: got version={got_v} commit={got_c}, expected version={exp_v} commit={exp_c}")
print(f"Deployed {got_v} ({got_c}) to {host} successfully")
' "$VERSION" "$GIT_COMMIT" "$SSH_HOST" "$REMOTE_JSON"
