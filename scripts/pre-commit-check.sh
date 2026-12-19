#!/usr/bin/env bash
# Lightweight pre-commit guard for Pebble-Bot.
# Only inspects staged generated files; skips cleanly if ../pebble-kit is absent.
set -euo pipefail

if [[ "${SKIP_PRE_COMMIT:-0}" == "1" ]]; then
  exit 0
fi

ROOT="$(git rev-parse --show-toplevel)"
if [[ -x "$ROOT/scripts/check-generated-sync.sh" ]]; then
  "$ROOT/scripts/check-generated-sync.sh" --staged
fi
