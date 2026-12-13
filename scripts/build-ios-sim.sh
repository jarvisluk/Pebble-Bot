#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
cd "$ROOT"

XCODE_CAS_PATH="${XCODE_CAS_PATH:-}"
GIT_COMMIT="${GIT_COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
FORCE_REBUILD="${FORCE_REBUILD:-0}"

"$ROOT/scripts/build-tunnel-ios.sh"

ARCH="$(uname -m)"
XCODE_SHARED_CACHE="${XCODE_SHARED_CACHE_DIR:-$HOME/Library/Caches/Pebble}"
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
PRODUCT_APP="build/apple-ios-sim/Build/Products/Debug-iphonesimulator/Pebble.app"
STAMP_DIR="build/.stamps"
mkdir -p "$STAMP_DIR"
STAMP_FILE="$STAMP_DIR/ios-sim-${ARCH}.stamp"
KEY_FILE="$STAMP_DIR/ios-sim-${ARCH}.key"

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
  exit 0
fi

XCODE_JOBS="${PEBBLE_XCODE_JOBS:-6}"
CAS_LIMIT_MB="${PEBBLE_CAS_LIMIT_MB:-2048}"
mkdir -p "$XCODE_SHARED_CACHE" "$XCODE_SHARED_CACHE/ModuleCache.noindex"
nice -n 10 xcodebuild -jobs "$XCODE_JOBS" -project apps/apple/Pebble.xcodeproj -scheme Pebble -configuration Debug -derivedDataPath build/apple-ios-sim \
  -destination "generic/platform=iOS Simulator" \
  ARCHS="$ARCH" \
  ONLY_ACTIVE_ARCH=YES \
  PEBBLE_GIT_COMMIT="$GIT_COMMIT" \
  ENABLE_PREVIEWS=NO \
  DEBUG_INFORMATION_FORMAT=dwarf \
  COMPILER_INDEX_STORE_ENABLE=NO \
  SWIFT_ENABLE_BATCH_MODE=NO \
  COMPILATION_CACHE_ENABLE_CACHING=YES \
  COMPILATION_CACHE_CAS_PATH="$CAS_PATH" \
  COMPILATION_CACHE_LIMIT_SIZE="$CAS_LIMIT_MB" \
  SWIFT_ENABLE_PREFIX_MAPPING=YES \
  SWIFT_ENABLE_PROJECT_PREFIX_MAPPING=YES \
  SWIFT_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
  CLANG_ENABLE_PREFIX_MAPPING=YES \
  CLANG_ENABLE_PROJECT_PREFIX_MAPPING=YES \
  CLANG_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
  SDK_STAT_CACHE_DIR="$XCODE_SHARED_CACHE" \
  MODULE_CACHE_DIR="$XCODE_SHARED_CACHE/ModuleCache.noindex" \
  CODE_SIGN_IDENTITY=- CODE_SIGNING_REQUIRED=NO CODE_SIGNING_ALLOWED=NO build

KEY="$(cat "$KEY_FILE" 2>/dev/null || true)"
python3 "$ROOT/scripts/build-cache.py" store "${CACHE_ARGS[@]}" \
  ${KEY:+--key "$KEY"} --output "$PRODUCT_APP" --stamp "$STAMP_FILE" --sentinel "Pebble" --max-entries 2

if [ -f "$ROOT/.git" ] && [ "${PEBBLE_KEEP_DERIVED_DATA:-0}" != "1" ]; then
  rm -rf build/apple-ios-sim/Build/Intermediates.noindex \
    build/apple-ios-sim/SDKExplicitPrecompiledModules \
    build/apple-ios-sim/CompilationCache.noindex \
    build/apple-ios-sim/ModuleCache.noindex \
    build/apple-ios-sim/SDKStatCaches.noindex \
    build/apple-ios-sim/Index.noindex
fi
