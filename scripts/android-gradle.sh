#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd -P)"
SCRIPT_SELF="$SCRIPT_DIR/$(basename "$0")"
ROOT="$(cd "$SCRIPT_DIR/.." && pwd -P)"
ANDROID_DIR="$ROOT/apps/android"
HEAVY_SLOT_PY="$ROOT/scripts/heavy_slot.py"
HEAVY_SLOT_SH="$ROOT/scripts/heavy-slot.sh"

usage() {
  cat <<'EOF'
Usage:
  scripts/android-gradle.sh [gradlew args...]
  scripts/android-gradle.sh --run-locked -- <command> [args...]

Host-serialized wrapper around apps/android/gradlew that prevents concurrent
Android Gradle/Kotlin builds across multiple worktrees from thrashing memory or
deadlocking on shared daemons.

Lock hierarchy & priority:
  Level 1: /tmp/pebble-android-gradle.lock (strict Android serialization; waiting
           Android builds do NOT occupy host heavy slots)
  Level 2: scripts/heavy-slot.sh --priority high (host heavy build slot acquired
           right before invoking ./gradlew so the Android lock holder gets prompt
           access and avoids priority inversion / AB-BA deadlock)

Locking environment variables:
  PEBBLE_ANDROID_LOCK_FILE       Shared lock path (default: /tmp/pebble-android-gradle.lock)
  PEBBLE_ANDROID_LOCK_SLOTS      Max concurrent builds on host (default: 1)
  PEBBLE_ANDROID_LOCK_TIMEOUT    Lock wait timeout in seconds, 0 = wait forever (default: 1800)
  PEBBLE_ANDROID_LOCK_BACKEND    auto | pyflock | flock | mkdir (default: auto)
  PEBBLE_NO_GRADLE_LOCK=1        Bypass Android host lock (debugging / standalone opt-out)
  PEBBLE_ANDROID_USE_HEAVY_SLOT  1 = coordinate with host heavy-slot pool (default: 1), 0 = skip

Local standalone override environment variables (also readable from apps/android/local.properties):
  PEBBLE_GRADLE_DAEMON               1/true -> --daemon, 0/false -> --no-daemon (prop: pebble.gradle.daemon)
  PEBBLE_KOTLIN_EXECUTION_STRATEGY   in-process | daemon (prop: pebble.kotlin.execution.strategy)
  PEBBLE_GRADLE_WORKERS              Max Gradle workers (prop: pebble.gradle.workers.max)
  PEBBLE_GRADLE_JVMARGS              Override org.gradle.jvmargs (prop: pebble.gradle.jvmargs)
  PEBBLE_GRADLE_NICE                 nice increment, 0 to disable (default: 10)
EOF
}

RUN_LOCKED_CMD=0
if [ "${1:-}" = "-h" ] || [ "${1:-}" = "--help" ]; then
  usage
  exit 0
fi
if [ "${1:-}" = "--run-locked" ]; then
  RUN_LOCKED_CMD=1
  shift
  if [ "${1:-}" = "--" ]; then
    shift
  fi
  if [ "$#" -eq 0 ]; then
    echo "[android-gradle] ERROR: --run-locked requires a command" >&2
    exit 2
  fi
fi

# Read optional local.properties key (only keys prefixed with pebble.*).
read_local_prop() {
  local key="$1"
  local prop_file="$ANDROID_DIR/local.properties"
  [ -f "$prop_file" ] || return 0
  awk -v k="$key" '
    /^[[:space:]]*#/ || /^[[:space:]]*!/ || /^[[:space:]]*$/ { next }
    {
      idx = index($0, "=")
      if (idx == 0) next
      lhs = substr($0, 1, idx - 1)
      rhs = substr($0, idx + 1)
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", lhs)
      if (lhs == k) {
        gsub(/^[[:space:]]+|[[:space:]]+$/, "", rhs)
        val = rhs
      }
    }
    END { if (val != "") print val }
  ' "$prop_file"
}

LOCK_FILE="${PEBBLE_ANDROID_LOCK_FILE:-/tmp/pebble-android-gradle.lock}"
LOCK_SLOTS="${PEBBLE_ANDROID_LOCK_SLOTS:-$(read_local_prop pebble.android.lock.slots)}"
LOCK_SLOTS="${LOCK_SLOTS:-1}"
LOCK_TIMEOUT="${PEBBLE_ANDROID_LOCK_TIMEOUT:-1800}"
LOCK_BACKEND="${PEBBLE_ANDROID_LOCK_BACKEND:-auto}"

case "$LOCK_SLOTS" in
  ''|*[!0-9]*|0)
    echo "[android-gradle] ERROR: PEBBLE_ANDROID_LOCK_SLOTS must be a positive integer (got '$LOCK_SLOTS')" >&2
    exit 2
    ;;
esac
case "$LOCK_TIMEOUT" in
  ''|*[!0-9]*)
    echo "[android-gradle] ERROR: PEBBLE_ANDROID_LOCK_TIMEOUT must be a non-negative integer (got '$LOCK_TIMEOUT')" >&2
    exit 2
    ;;
esac

detect_flock_bin() {
  if command -v flock >/dev/null 2>&1; then
    command -v flock
    return 0
  fi
  local cand
  for cand in /opt/homebrew/opt/util-linux/bin/flock /usr/local/opt/util-linux/bin/flock; do
    if [ -x "$cand" ]; then
      printf '%s\n' "$cand"
      return 0
    fi
  done
  return 1
}

has_pyflock() {
  command -v python3 >/dev/null 2>&1 && [ -f "$HEAVY_SLOT_PY" ]
}

FLOCK_BIN=""
RESOLVED_BACKEND=""
case "$LOCK_BACKEND" in
  auto)
    if has_pyflock; then
      RESOLVED_BACKEND="pyflock"
    else
      FLOCK_BIN="$(detect_flock_bin || true)"
      if [ -n "$FLOCK_BIN" ]; then
        RESOLVED_BACKEND="flock"
      else
        RESOLVED_BACKEND="mkdir"
      fi
    fi
    ;;
  pyflock)
    if ! has_pyflock; then
      echo "[android-gradle] ERROR: PEBBLE_ANDROID_LOCK_BACKEND=pyflock requires python3 and $HEAVY_SLOT_PY" >&2
      exit 2
    fi
    RESOLVED_BACKEND="pyflock"
    ;;
  flock)
    FLOCK_BIN="$(detect_flock_bin || true)"
    if [ -n "$FLOCK_BIN" ]; then
      RESOLVED_BACKEND="flock"
    elif has_pyflock; then
      # Kernel flock(2) via Python fcntl.flock interoperates on the same lock file
      # when external util-linux flock is absent on macOS.
      RESOLVED_BACKEND="pyflock"
    else
      echo "[android-gradle] ERROR: PEBBLE_ANDROID_LOCK_BACKEND=flock requested but neither flock nor python3 heavy_slot.py found" >&2
      exit 2
    fi
    ;;
  mkdir)
    RESOLVED_BACKEND="mkdir"
    ;;
  *)
    echo "[android-gradle] ERROR: invalid PEBBLE_ANDROID_LOCK_BACKEND '$LOCK_BACKEND' (expected: auto|pyflock|flock|mkdir)" >&2
    exit 2
    ;;
esac

# Level 1 lock via pyflock (unified macOS + Linux kernel flock(2) with O_CLOEXEC,
# FIFO queueing, crash auto-release, and clear wait diagnostics).
if [ "${PEBBLE_NO_GRADLE_LOCK:-0}" != "1" ] \
  && [ "${PEBBLE_ANDROID_LOCK_HELD_PATH:-}" != "$LOCK_FILE" ] \
  && [ "$RESOLVED_BACKEND" = "pyflock" ]; then
  if [ "$RUN_LOCKED_CMD" -eq 1 ]; then
    exec python3 "$HEAVY_SLOT_PY" \
      --lock-file "$LOCK_FILE" \
      --slots "$LOCK_SLOTS" \
      --timeout "$LOCK_TIMEOUT" \
      --label android-gradle \
      --log-prefix "[android-gradle]" \
      --held-env PEBBLE_ANDROID_LOCK_HELD_PATH \
      --held-value "$LOCK_FILE" \
      -- "$@"
  else
    exec python3 "$HEAVY_SLOT_PY" \
      --lock-file "$LOCK_FILE" \
      --slots "$LOCK_SLOTS" \
      --timeout "$LOCK_TIMEOUT" \
      --label android-gradle \
      --log-prefix "[android-gradle]" \
      --held-env PEBBLE_ANDROID_LOCK_HELD_PATH \
      --held-value "$LOCK_FILE" \
      -- "$SCRIPT_SELF" "$@"
  fi
fi

LOCK_MODE="none"
LOCK_HOLDER_FILE=""
LOCK_MKDIR_PATH=""

cleanup_lock() {
  if [ -n "$LOCK_HOLDER_FILE" ] && [ -f "$LOCK_HOLDER_FILE" ]; then
    if grep -q "^pid=$$\$" "$LOCK_HOLDER_FILE" 2>/dev/null; then
      rm -f "$LOCK_HOLDER_FILE" 2>/dev/null || true
    fi
  fi
  if [ -n "$LOCK_MKDIR_PATH" ] && [ -d "$LOCK_MKDIR_PATH" ]; then
    if [ -f "$LOCK_MKDIR_PATH/pid" ] && [ "$(cat "$LOCK_MKDIR_PATH/pid" 2>/dev/null || true)" = "$$" ]; then
      local release_tmp="${LOCK_MKDIR_PATH}.releasing.$$"
      if mv "$LOCK_MKDIR_PATH" "$release_tmp" 2>/dev/null; then
        rm -rf "$release_tmp" 2>/dev/null || true
      fi
    fi
  fi
  if [ "$LOCK_MODE" = "flock" ]; then
    exec 9>&- 2>/dev/null || true
  fi
}
trap cleanup_lock EXIT INT TERM

write_holder_info() {
  local target="$1"
  shift
  local args_preview="$*"
  {
    printf 'pid=%s\n' "$$"
    printf 'repo=%s\n' "$ROOT"
    printf 'started=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf 'args=%s\n' "${args_preview:0:200}"
  } >"$target" 2>/dev/null || true
}

format_holder_info() {
  local target="$1"
  if [ -f "$target" ]; then
    tr '\n' ' ' <"$target" 2>/dev/null | sed 's/[[:space:]]*$//'
  else
    printf 'unknown'
  fi
}

slot_lock_file() {
  local slot="$1"
  if [ "$LOCK_SLOTS" -eq 1 ]; then
    printf '%s' "$LOCK_FILE"
  else
    printf '%s.slot-%s' "$LOCK_FILE" "$slot"
  fi
}

acquire_flock_lock() {
  mkdir -p "$(dirname "$LOCK_FILE")"
  if [ "$LOCK_SLOTS" -eq 1 ]; then
    local lf="$LOCK_FILE"
    local wait_start=0
    exec 9>>"$lf"
    if ! "$FLOCK_BIN" -n 9; then
      wait_start="$(date +%s)"
      echo "[android-gradle] waiting for host lock $lf (held by: $(format_holder_info "${lf}.holder"))" >&2
      if [ "$LOCK_TIMEOUT" -eq 0 ]; then
        "$FLOCK_BIN" 9
      elif ! "$FLOCK_BIN" -w "$LOCK_TIMEOUT" 9; then
        echo "[android-gradle] ERROR: timed out after ${LOCK_TIMEOUT}s waiting for $lf (held by: $(format_holder_info "${lf}.holder"))" >&2
        exit 124
      fi
      echo "[android-gradle] acquired host lock $lf after $(( $(date +%s) - wait_start ))s" >&2
    fi
    LOCK_MODE="flock"
    LOCK_HOLDER_FILE="${lf}.holder"
    write_holder_info "$LOCK_HOLDER_FILE" "$@"
    return 0
  fi

  local start_ts now_ts last_hb logged=0 slot lf poll_sleep=0.05
  start_ts="$(date +%s)"
  last_hb="$start_ts"
  while true; do
    for slot in $(seq 1 "$LOCK_SLOTS"); do
      lf="$(slot_lock_file "$slot")"
      exec 9>>"$lf"
      if "$FLOCK_BIN" -n 9; then
        if [ "$logged" -eq 1 ]; then
          echo "[android-gradle] acquired slot ${slot}/${LOCK_SLOTS} after $(( $(date +%s) - start_ts ))s" >&2
        fi
        LOCK_MODE="flock"
        LOCK_HOLDER_FILE="${lf}.holder"
        write_holder_info "$LOCK_HOLDER_FILE" "$@"
        return 0
      fi
      exec 9>&-
    done
    now_ts="$(date +%s)"
    if [ "$logged" -eq 0 ]; then
      echo "[android-gradle] all ${LOCK_SLOTS} host lock slots busy under $LOCK_FILE; waiting..." >&2
      logged=1
      last_hb="$now_ts"
    elif [ $((now_ts - last_hb)) -ge 30 ]; then
      echo "[android-gradle] still waiting for host lock slot after $((now_ts - start_ts))s..." >&2
      last_hb="$now_ts"
    fi
    if [ "$LOCK_TIMEOUT" -gt 0 ]; then
      if [ $((now_ts - start_ts)) -ge "$LOCK_TIMEOUT" ]; then
        echo "[android-gradle] ERROR: timed out after ${LOCK_TIMEOUT}s waiting for a lock slot under $LOCK_FILE" >&2
        exit 124
      fi
    fi
    sleep "$poll_sleep"
    case "$poll_sleep" in
      0.05) poll_sleep=0.1 ;;
      0.1) poll_sleep=0.2 ;;
      0.2) poll_sleep=0.5 ;;
    esac
  done
}

dir_age_seconds() {
  local d="$1"
  local now mtime
  now="$(date +%s)"
  if [ "$(uname -s)" = "Darwin" ]; then
    mtime="$(stat -f '%m' "$d" 2>/dev/null || true)"
  else
    mtime="$(stat -c '%Y' "$d" 2>/dev/null || true)"
  fi
  case "$mtime" in
    ''|*[!0-9]*) echo 0; return 0 ;;
  esac
  if [ "$now" -le "$mtime" ]; then
    echo 0
  else
    echo $((now - mtime))
  fi
}

pid_is_alive() {
  local p="$1"
  case "$p" in
    ''|*[!0-9]*) return 1 ;;
  esac
  if kill -0 "$p" 2>/dev/null; then
    return 0
  fi
  # kill -0 fails with EPERM for live processes owned by another user; verify with ps.
  if ps -p "$p" >/dev/null 2>&1; then
    return 0
  fi
  return 1
}

try_reclaim_stale_mkdir() {
  local ld="$1"
  local reclaim_guard="${ld}.reclaim"
  if ! mkdir "$reclaim_guard" 2>/dev/null; then
    # Clean orphaned reclaim guard older than 10s.
    if [ -d "$reclaim_guard" ] && [ "$(dir_age_seconds "$reclaim_guard")" -ge 10 ]; then
      rmdir "$reclaim_guard" 2>/dev/null || true
    fi
    return 1
  fi
  local reclaimed=1
  if [ -d "$ld" ]; then
    if [ -f "$ld/pid" ]; then
      local cur_holder
      cur_holder="$(cat "$ld/pid" 2>/dev/null || true)"
      if [ -n "$cur_holder" ] && ! pid_is_alive "$cur_holder"; then
        # Re-verify pid file still belongs to the confirmed-dead holder to avoid
        # ABA/TOCTOU deletion of a freshly acquired lock after a clean release.
        if [ -f "$ld/pid" ] && [ "$(cat "$ld/pid" 2>/dev/null || true)" = "$cur_holder" ]; then
          local stale_tmp="${ld}.stale.$$"
          if mv "$ld" "$stale_tmp" 2>/dev/null; then
            rm -rf "$stale_tmp" 2>/dev/null || true
            reclaimed=0
          fi
        fi
      fi
    else
      local age
      age="$(dir_age_seconds "$ld")"
      if [ "$age" -ge 5 ] && [ ! -f "$ld/pid" ]; then
        # Only reclaim pid-less lock directories via atomic rmdir so a live
        # holder writing pid/holder concurrently can never be rm -rf'd.
        if rmdir "$ld" 2>/dev/null; then
          reclaimed=0
        elif [ "$age" -ge 10 ] && [ ! -f "$ld/pid" ]; then
          local tmp_pid_file tmp_pid
          for tmp_pid_file in "$ld"/.pid.*; do
            [ -f "$tmp_pid_file" ] || continue
            tmp_pid="${tmp_pid_file##*.pid.}"
            if [ -n "$tmp_pid" ] && ! pid_is_alive "$tmp_pid"; then
              rm -f "$tmp_pid_file" 2>/dev/null || true
            fi
          done
          if [ ! -f "$ld/pid" ] && rmdir "$ld" 2>/dev/null; then
            reclaimed=0
          fi
        fi
      fi
    fi
  fi
  rmdir "$reclaim_guard" 2>/dev/null || true
  return "$reclaimed"
}

acquire_mkdir_lock() {
  mkdir -p "$(dirname "$LOCK_FILE")"
  local start_ts now_ts last_hb logged=0 slot ld holder age poll_sleep=0.05
  start_ts="$(date +%s)"
  last_hb="$start_ts"
  while true; do
    for slot in $(seq 1 "$LOCK_SLOTS"); do
      ld="$(slot_lock_file "$slot").d"
      if mkdir "$ld" 2>/dev/null; then
        local pid_tmp="$ld/.pid.$$"
        if printf '%s\n' "$$" >"$pid_tmp" 2>/dev/null; then
          mv -f "$pid_tmp" "$ld/pid" 2>/dev/null || true
        fi
        if [ "$logged" -eq 1 ]; then
          echo "[android-gradle] acquired mkdir lock $ld after $(( $(date +%s) - start_ts ))s" >&2
        fi
        LOCK_MODE="mkdir"
        LOCK_MKDIR_PATH="$ld"
        LOCK_HOLDER_FILE="$ld/holder"
        write_holder_info "$LOCK_HOLDER_FILE" "$@"
        return 0
      fi
      # Reclaim stale lock directory atomically if holder PID is no longer alive.
      if [ -f "$ld/pid" ]; then
        holder="$(cat "$ld/pid" 2>/dev/null || true)"
        if [ -n "$holder" ] && ! pid_is_alive "$holder"; then
          try_reclaim_stale_mkdir "$ld" && continue
        fi
      else
        age="$(dir_age_seconds "$ld")"
        if [ "$age" -ge 5 ]; then
          try_reclaim_stale_mkdir "$ld" && continue
        fi
      fi
    done
    now_ts="$(date +%s)"
    if [ "$logged" -eq 0 ]; then
      local first_ld
      first_ld="$(slot_lock_file 1).d"
      echo "[android-gradle] waiting for mkdir lock $first_ld (held by: $(format_holder_info "$first_ld/holder"))" >&2
      logged=1
      last_hb="$now_ts"
    elif [ $((now_ts - last_hb)) -ge 30 ]; then
      local first_ld
      first_ld="$(slot_lock_file 1).d"
      echo "[android-gradle] still waiting for mkdir lock $first_ld after $((now_ts - start_ts))s (held by: $(format_holder_info "$first_ld/holder"))" >&2
      last_hb="$now_ts"
    fi
    if [ "$LOCK_TIMEOUT" -gt 0 ]; then
      if [ $((now_ts - start_ts)) -ge "$LOCK_TIMEOUT" ]; then
        echo "[android-gradle] ERROR: timed out after ${LOCK_TIMEOUT}s waiting for mkdir lock under $LOCK_FILE" >&2
        exit 124
      fi
    fi
    sleep "$poll_sleep"
    case "$poll_sleep" in
      0.05) poll_sleep=0.1 ;;
      0.1) poll_sleep=0.2 ;;
      0.2) poll_sleep=0.5 ;;
    esac
  done
}

if [ "${PEBBLE_NO_GRADLE_LOCK:-0}" != "1" ] && [ "${PEBBLE_ANDROID_LOCK_HELD_PATH:-}" != "$LOCK_FILE" ]; then
  if [ "$RESOLVED_BACKEND" = "flock" ]; then
    acquire_flock_lock "$@"
  else
    acquire_mkdir_lock "$@"
  fi
  export PEBBLE_ANDROID_LOCK_HELD_PATH="$LOCK_FILE"
fi

if [ "$RUN_LOCKED_CMD" -eq 1 ]; then
  if [ "$LOCK_MODE" = "flock" ]; then
    "$@" 9>&-
  else
    "$@"
  fi
  exit $?
fi

# Auto-detect JAVA_HOME if unset or invalid.
if [ -z "${JAVA_HOME:-}" ] || [ ! -x "${JAVA_HOME}/bin/java" ]; then
  java_cand=""
  for cand in \
    "$HOME"/Applications/temurin-21*.jdk/Contents/Home \
    /Volumes/WD_BLACK/Applications/temurin-21*.jdk/Contents/Home \
    /opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home \
    /usr/lib/jvm/java-21-openjdk* \
    /usr/lib/jvm/temurin-21-jdk* \
    "$HOME"/Applications/temurin-*.jdk/Contents/Home \
    /Volumes/WD_BLACK/Applications/temurin-*.jdk/Contents/Home \
    "/Applications/Android Studio.app/Contents/jbr/Contents/Home" \
    /opt/homebrew/opt/openjdk*/libexec/openjdk.jdk/Contents/Home \
    /Library/Java/JavaVirtualMachines/*/Contents/Home \
    /usr/lib/jvm/default-java; do
    if [ -x "$cand/bin/java" ]; then
      java_cand="$cand"
      break
    fi
  done
  if [ -z "$java_cand" ] && [ -x /usr/libexec/java_home ]; then
    java_cand="$(/usr/libexec/java_home 2>/dev/null || true)"
  fi
  if [ -n "$java_cand" ] && [ -x "$java_cand/bin/java" ]; then
    export JAVA_HOME="$java_cand"
  fi
fi
if [ -n "${JAVA_HOME:-}" ] && [ -d "${JAVA_HOME}/bin" ]; then
  case ":${PATH}:" in
    *":${JAVA_HOME}/bin:"*) ;;
    *) export PATH="${JAVA_HOME}/bin:${PATH}" ;;
  esac
fi

# Auto-detect ANDROID_HOME / ANDROID_SDK_ROOT if unset or invalid.
ANDROID_SDK="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
if [ -z "$ANDROID_SDK" ] || [ ! -d "$ANDROID_SDK" ]; then
  for cand in \
    "/Volumes/WD_BLACK/dev/android-sdk" \
    "$HOME/Library/Android/sdk" \
    "/opt/homebrew/share/android-commandlinetools" \
    "$HOME/Android/Sdk" \
    "/usr/local/lib/android/sdk" \
    "/opt/android-sdk"; do
    if [ -d "$cand" ]; then
      ANDROID_SDK="$cand"
      break
    fi
  done
fi
if [ -n "$ANDROID_SDK" ] && [ -d "$ANDROID_SDK" ]; then
  export ANDROID_HOME="$ANDROID_SDK"
  export ANDROID_SDK_ROOT="$ANDROID_SDK"
fi

# Optional standalone dev overrides (env vars take precedence over apps/android/local.properties).
OVERRIDE_ARGS=()
OPT_DAEMON="${PEBBLE_GRADLE_DAEMON:-$(read_local_prop pebble.gradle.daemon)}"
case "$OPT_DAEMON" in
  1|true|TRUE|yes) OVERRIDE_ARGS+=(--daemon) ;;
  0|false|FALSE|no) OVERRIDE_ARGS+=(--no-daemon) ;;
  "") ;;
  *)
    echo "[android-gradle] ERROR: invalid PEBBLE_GRADLE_DAEMON value '$OPT_DAEMON'" >&2
    exit 2
    ;;
esac

OPT_KOTLIN_STRATEGY="${PEBBLE_KOTLIN_EXECUTION_STRATEGY:-$(read_local_prop pebble.kotlin.execution.strategy)}"
if [ -n "$OPT_KOTLIN_STRATEGY" ]; then
  OVERRIDE_ARGS+=("-Pkotlin.compiler.execution.strategy=$OPT_KOTLIN_STRATEGY")
fi

OPT_WORKERS="${PEBBLE_GRADLE_WORKERS:-$(read_local_prop pebble.gradle.workers.max)}"
if [ -n "$OPT_WORKERS" ]; then
  OVERRIDE_ARGS+=("--max-workers=$OPT_WORKERS")
fi

OPT_JVMARGS="${PEBBLE_GRADLE_JVMARGS:-$(read_local_prop pebble.gradle.jvmargs)}"
if [ -n "$OPT_JVMARGS" ]; then
  OVERRIDE_ARGS+=("-Dorg.gradle.jvmargs=$OPT_JVMARGS")
fi

GRADLE_NICE="${PEBBLE_GRADLE_NICE:-10}"
GRADLE_CMD=()
if [ "$GRADLE_NICE" != "0" ] && command -v nice >/dev/null 2>&1; then
  GRADLE_CMD+=(nice -n "$GRADLE_NICE")
fi
GRADLE_CMD+=(./gradlew ${OVERRIDE_ARGS[@]+"${OVERRIDE_ARGS[@]}"} "$@")

# Level 2 lock: coordinate with the host heavy-slot pool at high priority so the
# Android lock holder does not starve behind normal-priority jobs and waiting
# Android builds never hold heavy slots.
RUN_PREFIX=()
if [ "${PEBBLE_ANDROID_USE_HEAVY_SLOT:-1}" != "0" ] \
  && [ "${PEBBLE_NO_HEAVY_SLOT:-0}" != "1" ] \
  && [ -x "$HEAVY_SLOT_SH" ]; then
  RUN_PREFIX=("$HEAVY_SLOT_SH" --priority high --label android-gradle --)
fi

cd "$ANDROID_DIR"
if [ "$LOCK_MODE" = "flock" ]; then
  ${RUN_PREFIX[@]+"${RUN_PREFIX[@]}"} "${GRADLE_CMD[@]}" 9>&-
else
  ${RUN_PREFIX[@]+"${RUN_PREFIX[@]}"} "${GRADLE_CMD[@]}"
fi
