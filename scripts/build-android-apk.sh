#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
cd "$ROOT"

# Auto-detect JAVA_HOME if unset or invalid (supports non-interactive shells, CI, and macOS JBR/Homebrew).
if [ -z "${JAVA_HOME:-}" ] || [ ! -x "${JAVA_HOME}/bin/java" ]; then
  java_cand=""
  for cand in \
    "$HOME"/Applications/temurin-*.jdk/Contents/Home \
    /Volumes/WD_BLACK/Applications/temurin-*.jdk/Contents/Home \
    "/Applications/Android Studio.app/Contents/jbr/Contents/Home" \
    /opt/homebrew/opt/openjdk*/libexec/openjdk.jdk/Contents/Home \
    /Library/Java/JavaVirtualMachines/*/Contents/Home; do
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
    "$HOME/Android/Sdk"; do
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

VARIANT="${1:-fastRelease}"; ABIS="${PEBBLE_ABIS:-}"; FORCE_REBUILD="${FORCE_REBUILD:-0}"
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
    ABIS="${ABIS:-arm64-v8a}"
    ;;
  *)
    echo "ERROR: unsupported Android variant: $VARIANT" >&2
    exit 1
    ;;
esac

EFFECTIVE_ABIS="$ABIS"
if [ -z "$EFFECTIVE_ABIS" ]; then
  EFFECTIVE_ABIS="arm64-v8a,x86_64"
fi
ABIS_NORM="$(printf '%s' "$EFFECTIVE_ABIS" | tr ',' '\n' | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' | grep -v '^$' | sort -u | paste -sd, -)"
ABIS_SLUG="$(printf '%s' "$ABIS_NORM" | tr ',' '_')"
IFS=',' read -r -a ABI_ARR <<< "$ABIS_NORM"
GIT_COMMIT="${PEBBLE_GIT_COMMIT:-$(git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)}"
SIGN_SALT="debug"
if [ -n "${PEBBLE_KEYSTORE_PATH:-}" ] && [ -f "${PEBBLE_KEYSTORE_PATH}" ]; then
  ks_hash="$(shasum -a 256 "$PEBBLE_KEYSTORE_PATH" 2>/dev/null | awk '{print $1}' || sha256sum "$PEBBLE_KEYSTORE_PATH" | awk '{print $1}')"
  alias_hash="$(printf '%s' "${PEBBLE_KEY_ALIAS:-}" | shasum -a 256 2>/dev/null | awk '{print $1}' || printf '%s' "${PEBBLE_KEY_ALIAS:-}" | sha256sum | awk '{print $1}')"
  SIGN_SALT="ks:${ks_hash}:${alias_hash}"
fi

STAMP_DIR="build/.stamps"
mkdir -p "$STAMP_DIR"
STAMP_FILE="$STAMP_DIR/android-${VARIANT}-${ABIS_SLUG}.stamp"
KEY_FILE="$STAMP_DIR/android-${VARIANT}-${ABIS_SLUG}.key"
FAST_STAMP="$STAMP_DIR/android-${VARIANT}-${ABIS_SLUG}.fast-stat"

if command -v shasum >/dev/null 2>&1; then
  SHA256_CMD=(shasum -a 256)
else
  SHA256_CMD=(sha256sum)
fi
if [ "$(uname -s)" = "Darwin" ]; then
  STAT_FMT=(-f '%m:%z:%N')
else
  STAT_FMT=(-c '%Y:%s:%n')
fi

apk_stat_fingerprint() {
  (
    printf '%s\n%s\n%s\n%s\n%s\n' "$VARIANT" "$ABIS_NORM" "$GIT_COMMIT" "$SIGN_SALT" "${GO_TAGS:-}"
    find apps/android \
      \( -name build -o -name .gradle -o -name .cxx \) -prune -o \
      -type f -print0 \
      | LC_ALL=C sort -z \
      | xargs -0 stat "${STAT_FMT[@]}" 2>/dev/null
    local -a go_dirs=()
    local d abi
    for d in cmd/libbothub internal/tunnel ../pebble-kit/mesh; do
      [ -d "$d" ] && go_dirs+=("$d")
    done
    if [ "${#go_dirs[@]}" -gt 0 ]; then
      find "${go_dirs[@]}" -type f -name '*.go' -print0 \
        | LC_ALL=C sort -z \
        | xargs -0 stat "${STAT_FMT[@]}" 2>/dev/null
    fi
    local -a fixed=(go.mod go.sum scripts/build-tunnel-android.sh scripts/build-android-apk.sh "$APK_REL")
    [ -f scripts/go-build-tags.txt ] && fixed+=(scripts/go-build-tags.txt)
    for abi in "${ABI_ARR[@]}"; do
      fixed+=("build/mobile/android/jniLibs/$abi/libbothub.so" "apps/android/app/src/main/jniLibs/$abi/libbothub.so")
    done
    stat "${STAT_FMT[@]}" "${fixed[@]}" 2>/dev/null || return 1
  ) | "${SHA256_CMD[@]}" | awk '{print $1}'
}

write_apk_fast_stamp() {
  local fp
  if [ -f "$APK_REL" ] && fp="$(apk_stat_fingerprint)"; then
    printf '%s\n' "$fp" > "$FAST_STAMP"
  fi
}

# Warm no-op fastpath: skip Go tunnel script and Python build-cache when stat fingerprint is unchanged.
if [ "$FORCE_REBUILD" != "1" ] && [ "${FORCE_TUNNEL_REBUILD:-0}" != "1" ] && [ -f "$APK_REL" ] && [ -f "$FAST_STAMP" ]; then
  CUR_FAST_FP="$(apk_stat_fingerprint || true)"
  if [ -n "$CUR_FAST_FP" ] && [ "$(cat "$FAST_STAMP" 2>/dev/null)" = "$CUR_FAST_FP" ]; then
    echo "Android APK ($VARIANT, abis $ABIS_NORM) up-to-date (fast-stat), skipped rebuild."
    exit 0
  fi
fi

ANDROID_ABIS="$ABIS" "$ROOT/scripts/build-tunnel-android.sh"

EXTRA_PATHS=("apps/android/local.properties" "build/mobile/android/jniLibs/.build-hash")
for abi in "${ABI_ARR[@]}"; do
  EXTRA_PATHS+=("build/mobile/android/jniLibs/$abi/.build-hash")
done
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
  write_apk_fast_stamp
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
LOCK_DIR="$CACHE_BASE/.gradle.lock"; LOCK_HELD=0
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
  write_apk_fast_stamp
  exit 0
fi
(cd "$ROOT/apps/android" && PEBBLE_GIT_COMMIT="$GIT_COMMIT" nice -n 10 ./gradlew "${GRADLE_ARGS[@]}")
release_gradle_lock
KEY="$(cat "$KEY_FILE" 2>/dev/null || true)"
python3 "$ROOT/scripts/build-cache.py" store "${CACHE_ARGS[@]}" \
  ${KEY:+--key "$KEY"} --output "$APK_REL" --stamp "$STAMP_FILE" --max-entries 2
write_apk_fast_stamp
# Preserve Gradle/Kotlin intermediates for iterative dev variants (fastRelease/debug)
# so incremental compilation stays warm; only prune in worktrees on release or when requested.
if [ -f "$ROOT/.git" ] && [ "${PEBBLE_KEEP_ANDROID_INTERMEDIATES:-0}" != "1" ]; then
  if [ "$VARIANT" = "release" ] || [ "${PEBBLE_PRUNE_ANDROID_INTERMEDIATES:-0}" = "1" ]; then
    rm -rf "$ROOT/apps/android/app/build/intermediates" "$ROOT/apps/android/app/build/tmp" "$ROOT/apps/android/app/build/kotlin"
  fi
fi
