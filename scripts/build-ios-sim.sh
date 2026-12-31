#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
cd "$ROOT"
XCODE_CAS_PATH="${XCODE_CAS_PATH:-}"
GIT_COMMIT="${GIT_COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
FORCE_REBUILD="${FORCE_REBUILD:-0}"
ARCH="$(uname -m)"
PRODUCT_APP="build/apple-ios-sim/Build/Products/Debug-iphonesimulator/Pebble.app"
STAMP_DIR="build/.stamps"
mkdir -p "$STAMP_DIR"
FAST_STAMP="$STAMP_DIR/ios-sim-fast-${ARCH}.stamp"
STAMP_FILE="$STAMP_DIR/ios-sim-${ARCH}.stamp"
KEY_FILE="$STAMP_DIR/ios-sim-${ARCH}.key"

# Ultra-fast stat-fingerprint warm no-op fastpath (<100ms, skips build-tunnel-ios.sh + build-cache.py).
compute_fast_fp() {
  {
    printf 'v1|%s|%s|%s|%s\n' "$ARCH" "$GIT_COMMIT" "$XCODE_CAS_PATH" "${IOS_UNIVERSAL_SIM:-0}"
    stat -f '%m:%z:%N' scripts/build-ios-sim.sh scripts/build-tunnel-ios.sh \
      go.mod go.sum scripts/go-build-tags.txt \
      build/mobile/ios/.build-hash build/mobile/ios/PebbleTunnel.xcframework/Info.plist \
      "$PRODUCT_APP/Pebble" 2>/dev/null || true
    local -a sim_dirs=(apps/apple cmd/libbothub internal/tunnel)
    [ -d "../pebble-kit/mesh" ] && sim_dirs+=("../pebble-kit/mesh")
    find "${sim_dirs[@]}" -type f ! -name '.DS_Store' \
      -exec stat -f '%m:%z:%N' {} + 2>/dev/null | LC_ALL=C sort
  } | if [ -x /sbin/md5 ]; then /sbin/md5 -q; else shasum -a 256 | awk '{print $1}'; fi
}

if [ "$FORCE_REBUILD" != "1" ] && [ "${PEBBLE_NO_BUILD_CACHE:-0}" != "1" ] \
  && [ -f "$FAST_STAMP" ] && [ -x "$PRODUCT_APP/Pebble" ] \
  && [ -f "build/mobile/ios/PebbleTunnel.xcframework/Info.plist" ]; then
  FAST_FP="$(compute_fast_fp)"
  if [ "$(cat "$FAST_STAMP" 2>/dev/null || true)" = "$FAST_FP" ]; then
    echo "apple-ios-sim: up-to-date (fast ${FAST_FP:0:12})"
    exit 0
  fi
fi

# Simulator builds only need the local simulator architecture unless caller overrides IOS_UNIVERSAL_SIM.
IOS_UNIVERSAL_SIM="${IOS_UNIVERSAL_SIM:-0}" "$ROOT/scripts/build-tunnel-ios.sh"

XCODE_SHARED_CACHE="${XCODE_SHARED_CACHE_DIR:-$HOME/Library/Caches/Pebble}"
SPM_CACHE_PATH="${XCODE_SPM_CACHE_DIR:-$XCODE_SHARED_CACHE/SourcePackages}"
CAS_PATH="$XCODE_CAS_PATH"
if [ -z "$CAS_PATH" ]; then
  dd="$(defaults read com.apple.dt.Xcode IDECustomDerivedDataLocation 2>/dev/null || true)"
  case "$dd" in
    /*) CAS_PATH="$dd/CompilationCache.noindex" ;;
    *) CAS_PATH="$XCODE_SHARED_CACHE/CompilationCache.noindex" ;;
  esac
fi
DEV_DIR="$(xcode-select -p 2>/dev/null || echo /Applications/Xcode.app/Contents/Developer)"
XCODE_VER="$(/usr/libexec/PlistBuddy -c 'Print :ProductBuildVersion' "$DEV_DIR/../version.plist" 2>/dev/null || xcodebuild -version 2>/dev/null | tr '\n' ' ' | sed 's/ *$//' || echo unknown)"
CACHE_ARGS=(
  --root "$ROOT"
  --namespace "apple-ios-sim"
  --git-path "apps/apple"
  --extra-path "apps/apple/Config/Signing.local.xcconfig"
  --extra-path "build/mobile/ios/.build-hash"
  --salt "arch=$ARCH"
  --salt "xcode=$XCODE_VER"
)
if python3 "$ROOT/scripts/build-cache.py" fetch "${CACHE_ARGS[@]}" \
  --output "$PRODUCT_APP" --stamp "$STAMP_FILE" --sentinel "Pebble" --key-out "$KEY_FILE"; then
  CUR_COMMIT="$(/usr/libexec/PlistBuddy -c 'Print :PebbleGitCommit' "$PRODUCT_APP/Info.plist" 2>/dev/null || true)"
  if [ "$CUR_COMMIT" != "$GIT_COMMIT" ] && [ -f "$PRODUCT_APP/Info.plist" ]; then
    plutil -replace PebbleGitCommit -string "$GIT_COMMIT" "$PRODUCT_APP/Info.plist"
    codesign --force --sign - "$PRODUCT_APP" >/dev/null 2>&1 || true
    python3 "$ROOT/scripts/build-cache.py" store "${CACHE_ARGS[@]}" \
      --output "$PRODUCT_APP" --stamp "$STAMP_FILE" --sentinel "Pebble" >/dev/null 2>&1 || true
  fi
  compute_fast_fp > "$FAST_STAMP"
  exit 0
fi
xcode_jobs_args=()
if [ -n "${PEBBLE_XCODE_JOBS:-}" ]; then
  xcode_jobs_args=(-jobs "$PEBBLE_XCODE_JOBS")
fi
CAS_LIMIT_MB="${PEBBLE_CAS_LIMIT_MB:-2048}"; CAS_LIMIT_BYTES=$(( CAS_LIMIT_MB * 1024 * 1024 ))
mkdir -p "$XCODE_SHARED_CACHE" "$XCODE_SHARED_CACHE/ModuleCache.noindex" "$SPM_CACHE_PATH"
"$ROOT/scripts/heavy-slot.sh" --label ios-sim -- nice -n 10 xcodebuild ${xcode_jobs_args[@]+"${xcode_jobs_args[@]}"} -project apps/apple/Pebble.xcodeproj -scheme Pebble -configuration Debug \
  -derivedDataPath build/apple-ios-sim \
  -clonedSourcePackagesDirPath "$SPM_CACHE_PATH" \
  -destination "generic/platform=iOS Simulator" \
  ARCHS="$ARCH" \
  ONLY_ACTIVE_ARCH=YES \
  PEBBLE_GIT_COMMIT="$GIT_COMMIT" \
  ENABLE_PREVIEWS=NO \
  DEBUG_INFORMATION_FORMAT=dwarf \
  COMPILER_INDEX_STORE_ENABLE=NO \
  SWIFT_COMPILATION_MODE=incremental \
  SWIFT_EMIT_LOC_STRINGS=NO \
  SWIFT_ENABLE_BATCH_MODE=NO \
  COMPILATION_CACHE_ENABLE_CACHING=YES \
  COMPILATION_CACHE_CAS_PATH="$CAS_PATH" \
  COMPILATION_CACHE_LIMIT_SIZE="$CAS_LIMIT_BYTES" \
  CLANG_ENABLE_PREFIX_MAPPING=YES \
  CLANG_ENABLE_PROJECT_PREFIX_MAPPING=YES \
  CLANG_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
  SDK_STAT_CACHE_DIR="$XCODE_SHARED_CACHE" \
  MODULE_CACHE_DIR="$XCODE_SHARED_CACHE/ModuleCache.noindex" \
  CODE_SIGN_IDENTITY=- CODE_SIGNING_REQUIRED=NO CODE_SIGNING_ALLOWED=NO build
KEY="$(cat "$KEY_FILE" 2>/dev/null || true)"
python3 "$ROOT/scripts/build-cache.py" store "${CACHE_ARGS[@]}" \
  ${KEY:+--key "$KEY"} --output "$PRODUCT_APP" --stamp "$STAMP_FILE" --sentinel "Pebble" --max-entries 2
# Keep Build/Intermediates.noindex, ModuleCache.noindex (Session.modulevalidation), and
# SDKExplicitPrecompiledModules by default so incremental Swift rebuilds stay fast;
# only prune redundant local cache dirs unless PEBBLE_PRUNE_INTERMEDIATES=1.
if [ -f "$ROOT/.git" ] && [ "${PEBBLE_KEEP_DERIVED_DATA:-0}" != "1" ]; then
  rm -rf \
    build/apple-ios-sim/CompilationCache.noindex \
    build/apple-ios-sim/SDKStatCaches.noindex \
    build/apple-ios-sim/Index.noindex
  if [ "${PEBBLE_PRUNE_INTERMEDIATES:-0}" = "1" ]; then
    rm -rf \
      build/apple-ios-sim/Build/Intermediates.noindex \
      build/apple-ios-sim/SDKExplicitPrecompiledModules \
      build/apple-ios-sim/ModuleCache.noindex
  fi
fi
compute_fast_fp > "$FAST_STAMP"
