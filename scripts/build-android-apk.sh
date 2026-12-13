#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
cd "$ROOT"

VARIANT="${1:-fastRelease}"
ABIS="${PEBBLE_ABIS:-}"
FORCE_REBUILD="${FORCE_REBUILD:-0}"

case "$VARIANT" in
  fastRelease)
    GRADLE_TASK=":app:assembleFastRelease"
    APK_REL="apps/android/app/build/outputs/apk/fastRelease/app-fastRelease.apk"
    ABIS="${ABIS:-arm64-v8a}"
    ;;
  release)
    GRADLE_TASK=":app:assembleRelease"
    APK_REL="apps/android/app/build/outputs/apk/release/app-release.apk"
    ;;
  debug)
    GRADLE_TASK=":app:assembleDebug"
    APK_REL="apps/android/app/build/outputs/apk/debug/app-debug.apk"
    ;;
  *)
    echo "ERROR: unsupported Android variant: $VARIANT" >&2
    exit 1
    ;;
esac

ANDROID_ABIS="$ABIS" "$ROOT/scripts/build-tunnel-android.sh"

EFFECTIVE_ABIS="$ABIS"
if [ -z "$EFFECTIVE_ABIS" ]; then
  EFFECTIVE_ABIS="arm64-v8a,x86_64"
fi
ABIS_NORM="$(printf '%s' "$EFFECTIVE_ABIS" | tr ',' '\n' | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' | grep -v '^$' | sort -u | paste -sd, -)"

GIT_COMMIT="${PEBBLE_GIT_COMMIT:-$(git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)}"
SIGN_SALT="debug"
EXTRA_PATHS=("apps/android/local.properties" "build/mobile/android/jniLibs/.build-hash")
IFS=',' read -r -a ABI_ARR <<< "$ABIS_NORM"
for abi in "${ABI_ARR[@]}"; do
  EXTRA_PATHS+=("build/mobile/android/jniLibs/$abi/.build-hash")
done

if [ -n "${PEBBLE_KEYSTORE_PATH:-}" ] && [ -f "${PEBBLE_KEYSTORE_PATH}" ]; then
  ks_hash="$(shasum -a 256 "$PEBBLE_KEYSTORE_PATH" 2>/dev/null | awk '{print $1}' || sha256sum "$PEBBLE_KEYSTORE_PATH" | awk '{print $1}')"
  alias_hash="$(printf '%s' "${PEBBLE_KEY_ALIAS:-}" | shasum -a 256 2>/dev/null | awk '{print $1}' || printf '%s' "${PEBBLE_KEY_ALIAS:-}" | sha256sum | awk '{print $1}')"
  SIGN_SALT="ks:${ks_hash}:${alias_hash}"
fi

STAMP_DIR="build/.stamps"
mkdir -p "$STAMP_DIR"
STAMP_FILE="$STAMP_DIR/android-${VARIANT}-$(printf '%s' "$ABIS_NORM" | tr ',' '_').stamp"
KEY_FILE="$STAMP_DIR/android-${VARIANT}-$(printf '%s' "$ABIS_NORM" | tr ',' '_').key"

CACHE_ARGS=(
  --root "$ROOT"
  --namespace "android-apk-${VARIANT}"
  --git-path "apps/android"
  --salt "variant=$VARIANT"
  --salt "abis=$ABIS_NORM"
  --salt "commit=$GIT_COMMIT"
  --salt "sign=$SIGN_SALT"
)
for ep in "${EXTRA_PATHS[@]}"; do
  CACHE_ARGS+=(--extra-path "$ep")
done

if python3 "$ROOT/scripts/build-cache.py" fetch "${CACHE_ARGS[@]}" \
  --output "$APK_REL" --stamp "$STAMP_FILE" --key-out "$KEY_FILE"; then
  exit 0
fi

GRADLE_ARGS=("$GRADLE_TASK")
if [ -n "$ABIS" ]; then
  GRADLE_ARGS+=("-Ppebble.abis=$ABIS")
fi

CACHE_BASE="${PEBBLE_BUILD_CACHE_DIR:-$HOME/Library/Caches/Pebble/build-cache}"
if [ "$(uname -s)" != "Darwin" ]; then
  CACHE_BASE="${PEBBLE_BUILD_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/pebble-build}"
fi
mkdir -p "$CACHE_BASE"
LOCK_DIR="$CACHE_BASE/.gradle.lock"
LOCK_HELD=0
release_gradle_lock() {
  if [ "$LOCK_HELD" = "1" ]; then
    rm -rf "$LOCK_DIR" 2>/dev/null || true
    LOCK_HELD=0
  fi
}
trap release_gradle_lock EXIT INT TERM

if [ "${PEBBLE_NO_GRADLE_LOCK:-0}" != "1" ]; then
  waited=0
  while ! mkdir "$LOCK_DIR" 2>/dev/null; do
    if [ -f "$LOCK_DIR/pid" ]; then
      holder="$(cat "$LOCK_DIR/pid" 2>/dev/null || true)"
      if [ -n "$holder" ] && ! kill -0 "$holder" 2>/dev/null; then
        rm -rf "$LOCK_DIR" 2>/dev/null || true
        continue
      fi
    fi
    if [ "$waited" -ge 1800 ]; then
      break
    fi
    sleep 0.5
    waited=$((waited + 1))
  done
  if [ -d "$LOCK_DIR" ] && [ ! -f "$LOCK_DIR/pid" ]; then
    LOCK_HELD=1
    printf '%s\n' "$$" > "$LOCK_DIR/pid" 2>/dev/null || true
  fi
fi

if python3 "$ROOT/scripts/build-cache.py" fetch "${CACHE_ARGS[@]}" \
  --output "$APK_REL" --stamp "$STAMP_FILE" --key-out "$KEY_FILE"; then
  release_gradle_lock
  exit 0
fi

(cd "$ROOT/apps/android" && PEBBLE_GIT_COMMIT="$GIT_COMMIT" nice -n 10 ./gradlew "${GRADLE_ARGS[@]}")
release_gradle_lock

KEY="$(cat "$KEY_FILE" 2>/dev/null || true)"
python3 "$ROOT/scripts/build-cache.py" store "${CACHE_ARGS[@]}" \
  ${KEY:+--key "$KEY"} --output "$APK_REL" --stamp "$STAMP_FILE" --max-entries 2

if [ -f "$ROOT/.git" ] && [ "${PEBBLE_KEEP_ANDROID_INTERMEDIATES:-0}" != "1" ]; then
  rm -rf "$ROOT/apps/android/app/build/intermediates" "$ROOT/apps/android/app/build/tmp" "$ROOT/apps/android/app/build/kotlin"
fi
