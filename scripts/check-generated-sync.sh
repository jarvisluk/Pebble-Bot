#!/usr/bin/env bash
# Anti-drift gate: prevent direct manual edits to files generated from pebble-kit.
#
# Usage:
#   scripts/check-generated-sync.sh --staged   # lightweight pre-commit check on staged files only
#   scripts/check-generated-sync.sh --push     # pre-push check (runs when KIT_DIR exists)
#   scripts/check-generated-sync.sh --all      # full check of all sync-*.sh mirrors for this repo
set -euo pipefail

MODE="${1:---all}"
ROOT="$(git rev-parse --show-toplevel)"
REPO_NAME="bot-hub"
cd "$ROOT"

resolve_pebble_kit_dir() {
  if [[ -n "${PEBBLE_KIT_DIR:-}" ]]; then
    if [[ -d "${PEBBLE_KIT_DIR}/scripts" ]]; then
      printf '%s\n' "$PEBBLE_KIT_DIR"
      return 0
    fi
    return 1
  fi
  if [[ -d "$ROOT/../pebble-kit/scripts" ]]; then
    printf '%s\n' "$ROOT/../pebble-kit"
    return 0
  fi
  local common_dir parent_dir
  common_dir="$(git rev-parse --git-common-dir 2>/dev/null || true)"
  if [[ -n "$common_dir" ]]; then
    parent_dir="$(cd "$common_dir/../.." 2>/dev/null && pwd || true)"
    if [[ -n "$parent_dir" && -d "$parent_dir/pebble-kit/scripts" ]]; then
      printf '%s\n' "$parent_dir/pebble-kit"
      return 0
    fi
  fi
  return 1
}

KIT_DIR="$(resolve_pebble_kit_dir || true)"

SYNC_SCRIPTS=(
  sync-desktop.sh
  sync-vault.sh
  sync-theme.sh
  sync-avatar.sh
  sync-diaglog.sh
  sync-stage-chrome.sh
  sync-android-net.sh
  sync-android-desktop.sh
  sync-apple-mesh.sh
  sync-web-desktop.sh
  sync-tooling.sh
)

if [[ "$MODE" == "--staged" ]]; then
  staged_files="$(git diff --cached --name-only --diff-filter=ACMR 2>/dev/null || true)"
  [[ -z "$staged_files" ]] && exit 0
  generated_staged=()
  while IFS= read -r f; do
    [[ -z "$f" ]] && continue
    if git show ":$f" 2>/dev/null | head -n 5 | grep -q 'GENERATED FROM pebble-kit/'; then
      generated_staged+=("$f")
    fi
  done <<< "$staged_files"

  [[ "${#generated_staged[@]}" -eq 0 ]] && exit 0

  if [[ -z "$KIT_DIR" ]]; then
    echo "[generated-sync] NOTE: staged file(s) are generated from pebble-kit, but sibling ../pebble-kit was not found; skipping drift check:" >&2
    for f in "${generated_staged[@]}"; do
      echo "  $f" >&2
    done
    exit 0
  fi
fi

if [[ -z "$KIT_DIR" ]]; then
  echo "[generated-sync] NOTE: sibling ../pebble-kit not found; skipping generated mirror sync check."
  exit 0
fi

# Scope checks strictly to THIS repo (never fail due to drift in sibling pebble-remote-desktop).
# Run independent read-only mirror checks in parallel while preserving deterministic order.
SKIP_PRD="/nonexistent-pebble-skip-prd"
drifted=()
pids=()
names=()
for sc in "${SYNC_SCRIPTS[@]}"; do
  script_path="${KIT_DIR}/scripts/${sc}"
  [[ -x "$script_path" ]] || continue
  BOTHUB_ROOT="$ROOT" BOTHUB_DIR="$ROOT" PRD_ROOT="$SKIP_PRD" PRD_DIR="$SKIP_PRD" bash "$script_path" --check >/dev/null 2>&1 &
  pids+=("$!")
  names+=("$sc")
done
for i in "${!pids[@]}"; do
  if ! wait "${pids[$i]}"; then
    drifted+=("${names[$i]}")
  fi
done

if [[ "${#drifted[@]}" -gt 0 ]]; then
  echo "[generated-sync] ERROR: ${REPO_NAME} has generated file(s) that drift from ${KIT_DIR}!" >&2
  echo "[generated-sync] Do not edit GENERATED FROM pebble-kit files directly. Edit pebble-kit first, then run:" >&2
  for sc in "${drifted[@]}"; do
    echo "  BOTHUB_ROOT=\"$ROOT\" bash \"$KIT_DIR/scripts/$sc\"" >&2
  done
  exit 1
fi

echo "[generated-sync] OK: ${REPO_NAME} generated mirrors match pebble-kit."
