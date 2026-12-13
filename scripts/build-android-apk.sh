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

(cd "$ROOT/apps/android" && PEBBLE_GIT_COMMIT="$GIT_COMMIT" ./gradlew "${GRADLE_ARGS[@]}")

KEY="$(cat "$KEY_FILE" 2>/dev/null || true)"
python3 "$ROOT/scripts/build-cache.py" store "${CACHE_ARGS[@]}" \
  ${KEY:+--key "$KEY"} --output "$APK_REL" --stamp "$STAMP_FILE"
