#!/usr/bin/env bash
# Host-wide heavy build/test concurrency slot wrapper (macOS + Linux).
#
# Limits concurrent heavy commands (go test/build, xcodebuild, npm build/test,
# Android Gradle) across parallel worktrees using kernel flock(2) via Python's
# stdlib fcntl.flock (no dependency on external flock binary on macOS).
#
# Environment variables:
#   PEBBLE_HEAVY_SLOT_DIR       Shared lock dir (default: /tmp/pebble-heavy-build-slots)
#   PEBBLE_HEAVY_SLOTS          Override concurrent slot count (default: auto by CPU & RAM)
#   PEBBLE_HEAVY_SLOT_TIMEOUT   Wait timeout in seconds, 0 = forever (default: 1800)
#   PEBBLE_HEAVY_SLOT_PRIORITY  Wait priority: normal | high (default: normal)
#   PEBBLE_HEAVY_SLOT_VERBOSE   Set 1 to log uncontended acquisitions
#   PEBBLE_NO_HEAVY_SLOT=1      Bypass heavy-slot limiting
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"

# Fast zero-overhead bypass when explicitly disabled and invoking a command (slot-dir mode only).
if [ "${PEBBLE_NO_HEAVY_SLOT:-0}" = "1" ] && [ "$#" -gt 0 ]; then
  args=("$@")
  idx=0
  is_query=0
  is_file_lock=0
  while [ "$idx" -lt "${#args[@]}" ]; do
    case "${args[$idx]}" in
      --status|--print-slots|-h|--help)
        is_query=1
        break
        ;;
      --lock-file)
        is_file_lock=1
        idx=$((idx + 2))
        ;;
      --lock-file=*)
        is_file_lock=1
        idx=$((idx + 1))
        ;;
      --)
        idx=$((idx + 1))
        break
        ;;
      --label|--slots|--dir|--priority|--timeout|--nice|--held-env|--held-value|--log-prefix)
        idx=$((idx + 2))
        ;;
      -*)
        idx=$((idx + 1))
        ;;
      *)
        break
        ;;
    esac
  done
  if [ "$is_query" -eq 0 ] && [ "$is_file_lock" -eq 0 ] && [ "$idx" -lt "${#args[@]}" ]; then
    exec "${args[@]:$idx}"
  fi
fi

# Lock-ordering guardrail: Android Gradle scripts enforce Level 1 (android-gradle.lock)
# BEFORE Level 2 (heavy-slot with high priority). If a caller wraps android-gradle.sh or
# build-android-apk.sh in heavy-slot.sh externally, delegate directly to avoid AB-BA deadlock
# and avoid wasting a heavy slot while queued on the Android lock.
if [ -z "${PEBBLE_HEAVY_SLOT_HELD:-}" ] && [ "$#" -gt 0 ]; then
  _args=("$@")
  _i=0
  _is_file_lock=0
  while [ "$_i" -lt "${#_args[@]}" ]; do
    case "${_args[$_i]}" in
      --status|--print-slots|-h|--help)
        _i="${#_args[@]}"
        break
        ;;
      --lock-file)
        _is_file_lock=1
        _i=$((_i + 2))
        ;;
      --)
        _i=$((_i + 1))
        break
        ;;
      --label|--slots|--dir|--priority|--timeout|--nice|--held-env|--held-value|--log-prefix)
        _i=$((_i + 2))
        ;;
      -*)
        _i=$((_i + 1))
        ;;
      *)
        break
        ;;
    esac
  done
  if [ "$_is_file_lock" -eq 0 ] && [ "$_i" -lt "${#_args[@]}" ]; then
    _target_base="$(basename "${_args[$_i]}")"
    if [ "$_target_base" = "android-gradle.sh" ] || [ "$_target_base" = "build-android-apk.sh" ]; then
      exec "${_args[@]:$_i}"
    fi
  fi
fi

exec python3 "$SCRIPT_DIR/heavy_slot.py" "$@"
