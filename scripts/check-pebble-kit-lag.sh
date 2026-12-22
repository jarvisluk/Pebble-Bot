#!/usr/bin/env bash
set -euo pipefail

# Lightweight warning check for pebble-kit go.mod pin lag.
# Warns (exit 0) if the pinned commit is >5 non-CI/docs commits or >7 days behind pebble-kit/main.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
KIT_DIR="${PEBBLE_KIT_DIR:-$REPO_ROOT/../pebble-kit}"

if [ ! -f "$REPO_ROOT/go.mod" ]; then
  exit 0
fi

PIN_LINE="$(grep 'github.com/jarvisluk/pebble-kit ' "$REPO_ROOT/go.mod" | head -1 || true)"
PIN_SHA="$(printf '%s\n' "$PIN_LINE" | grep -oE '[0-9a-f]{12}' | tail -1 || true)"
if [ -z "$PIN_SHA" ]; then
  echo "[pebble-kit-lag] INFO: no pseudo-version pin found in go.mod"
  exit 0
fi

if [ ! -d "$KIT_DIR/.git" ] && [ ! -f "$KIT_DIR/.git" ]; then
  echo "[pebble-kit-lag] INFO: sibling pebble-kit repo not found at $KIT_DIR (skipping)"
  exit 0
fi

if ! git -C "$KIT_DIR" cat-file -e "${PIN_SHA}^{commit}" 2>/dev/null; then
  echo "[pebble-kit-lag] WARN: pinned commit $PIN_SHA not present in local $KIT_DIR (fetch pebble-kit)"
  exit 0
fi

TARGET_REF="origin/main"
if ! git -C "$KIT_DIR" rev-parse --verify "$TARGET_REF" >/dev/null 2>&1; then
  TARGET_REF="HEAD"
fi

BEHIND_CODE="$(git -C "$KIT_DIR" rev-list --count "${PIN_SHA}..${TARGET_REF}" -- . ':!.github' ':!docs' ':!*.md' ':!xcode-cloud')"
PIN_EPOCH="$(git -C "$KIT_DIR" show -s --format='%ct' "$PIN_SHA")"
NOW_EPOCH="$(date +%s)"
AGE_DAYS="$(( (NOW_EPOCH - PIN_EPOCH) / 86400 ))"

if [ "$BEHIND_CODE" -gt 5 ] || [ "$AGE_DAYS" -gt 7 ]; then
  echo "[pebble-kit-lag] WARN: pin $PIN_SHA is $BEHIND_CODE code commits / ${AGE_DAYS}d behind $TARGET_REF"
else
  echo "[pebble-kit-lag] OK: pin $PIN_SHA ($BEHIND_CODE code commits, ${AGE_DAYS}d behind $TARGET_REF)"
fi
