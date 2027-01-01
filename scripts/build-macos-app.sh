#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
cd "$ROOT"
MODE="${1:-full}"; APP="${APP:-bin/Pebble.app}"; APP_CONFIG="${APP_CONFIG:-Release}"; UNIVERSAL="${UNIVERSAL:-0}"; DSYM="${DSYM:-0}"; WHOLE_MODULE="${WHOLE_MODULE:-0}"; XCODE_CAS_PATH="${XCODE_CAS_PATH:-}"; REBUILD_SIDECAR="${REBUILD_SIDECAR:-0}"; CODESIGN_IDENTITY="${CODESIGN_IDENTITY:-}"; CODESIGN_RUNTIME="${CODESIGN_RUNTIME:-0}"; AGENT_DESKTOP_VERSION="${AGENT_DESKTOP_VERSION:-1.0.2}"; AGENT_BROWSER_VERSION="${AGENT_BROWSER_VERSION:-0.41.0}"; VERIFY_HELPER_VERSIONS="${VERIFY_HELPER_VERSIONS:-0}"
GIT_COMMIT="${GIT_COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
GO_TAGS="${GO_TAGS:-}"; GO_LDFLAGS="${GO_LDFLAGS:-}"; FORCE_REBUILD="${FORCE_REBUILD:-0}"
if [ "$MODE" = "ui" ]; then
  APP_CONFIG="Debug"
fi
if [ "$UNIVERSAL" = "1" ]; then
  echo "ERROR: UNIVERSAL=1 is unsupported because the Go sidecar and bundled helpers are single-arch; build per-architecture packages instead" >&2
  exit 1
fi
RES_BIN="$APP/Contents/Resources/bin"
ARCH="$(uname -m)"
BH_ARCH="$ARCH"
if [ "$BH_ARCH" = "x86_64" ]; then BH_ARCH="x64"; fi
AD_SRC=""; AB_SRC=""; BH_SRC=""
if [ -n "${BOT_HOST_BIN:-}" ] && [ -f "${BOT_HOST_BIN}" ]; then
  BH_SRC="${BOT_HOST_BIN}"
fi
SIDECAR_OUT="bin/pebble"
if [ "$APP" != "bin/Pebble.app" ]; then
  SIDECAR_OUT="build/apple-mac/pebble"
  mkdir -p build/apple-mac
else
  mkdir -p bin
fi
NEED_SIDECAR=1
if [ "$MODE" = "ui" ] && [ "$REBUILD_SIDECAR" != "1" ] && [ -x "$RES_BIN/pebble" ]; then
  NEED_SIDECAR=0
fi
APP_SLUG="$(printf '%s' "$APP" | tr '/ :' '___')"
STAMP_DIR="build/.stamps"
mkdir -p "$STAMP_DIR"
FAST_STAMP="$STAMP_DIR/macos-fast-${MODE}-${APP_SLUG}.stamp"
BUNDLE_STAMP="$STAMP_DIR/macos-bundle-${MODE}-${APP_SLUG}.stamp"
SIGN_STAMP="$STAMP_DIR/macos-sign-${APP_SLUG}.stamp"
SIDECAR_STAMP="$STAMP_DIR/macos-sidecar-${APP_SLUG}.stamp"
PRODUCT_STAMP="$STAMP_DIR/macos-product-${APP_CONFIG}-${ARCH}.stamp"
PRODUCT_APP="build/apple-mac/Build/Products/${APP_CONFIG}/Pebble.app"

# Ultra-fast stat-fingerprint warm no-op fastpath (<100ms, zero python3/security/go/xcrun calls).
compute_fast_fp() {
  {
    printf 'v1|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s\n' \
      "$MODE" "$APP" "$APP_CONFIG" "$DSYM" "$WHOLE_MODULE" "$REBUILD_SIDECAR" \
      "$CODESIGN_IDENTITY" "$CODESIGN_RUNTIME" "$GIT_COMMIT" "$GO_TAGS" "$GO_LDFLAGS" \
      "$XCODE_CAS_PATH" "$VERIFY_HELPER_VERSIONS" "$AGENT_DESKTOP_VERSION" \
      "$AGENT_BROWSER_VERSION" "$NEED_SIDECAR"
    stat -f '%m:%z:%N' scripts/build-macos-app.sh "$APP/Contents/MacOS/Pebble" "$RES_BIN/pebble" 2>/dev/null || true
    if [ "$NEED_SIDECAR" = "1" ] && [ "$SIDECAR_OUT" = "bin/pebble" ]; then
      stat -f '%m:%z:%N' bin/pebble 2>/dev/null || true
    fi
    stat -f '%m:%z:%N' "$HOME/Library/Keychains/login.keychain-db" "/Library/Keychains/System.keychain" 2>/dev/null || true
    if [ -n "$BH_SRC" ]; then
      stat -L -f '%m:%z:%N' "$BH_SRC" 2>/dev/null || true
    fi
    find apps/apple -type f ! -name '.DS_Store' -exec stat -f '%m:%z:%N' {} + 2>/dev/null | LC_ALL=C sort
    if [ "$NEED_SIDECAR" = "1" ]; then
      stat -f '%m:%z:%N' go.mod go.sum scripts/go-build-tags.txt 2>/dev/null || true
      find cmd/pebble internal -type f ! -name '.DS_Store' -exec stat -f '%m:%z:%N' {} + 2>/dev/null | LC_ALL=C sort
    fi
  } | if [ -x /sbin/md5 ]; then /sbin/md5 -q; else shasum -a 256 | awk '{print $1}'; fi
}

if [ "$FORCE_REBUILD" != "1" ] && [ "${PEBBLE_NO_BUILD_CACHE:-0}" != "1" ] \
  && [ -f "$FAST_STAMP" ] && [ -x "$APP/Contents/MacOS/Pebble" ] && [ -x "$RES_BIN/pebble" ]; then
  FAST_FP="$(compute_fast_fp)"
  if [ "$(cat "$FAST_STAMP" 2>/dev/null || true)" = "$FAST_FP" ]; then
    echo "macos-bundle-signed: up-to-date (fast ${FAST_FP:0:12})"
    exit 0
  fi
fi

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

# Cache Keychain signing identity resolution keyed by Keychain DB stat + override env vars.
ID_CACHE="$STAMP_DIR/codesign-identity.cache"
KEYCHAIN_STAT="$(stat -f '%m:%z' "$HOME/Library/Keychains/login.keychain-db" "/Library/Keychains/System.keychain" 2>/dev/null | tr '\n' '|')"
ID_CACHE_KEY="${CODESIGN_IDENTITY}|${CODESIGN_RUNTIME}|${KEYCHAIN_STAT}"
IDENTITY=""
RUNTIME_FLAGS=""
ID_HIT=0
if [ -f "$ID_CACHE" ]; then
  {
    IFS= read -r cached_key || true
    IFS= read -r cached_id || true
    IFS= read -r cached_rt || true
  } < "$ID_CACHE"
  if [ "${cached_key:-}" = "$ID_CACHE_KEY" ] && [ -n "${cached_id:-}" ]; then
    IDENTITY="$cached_id"
    RUNTIME_FLAGS="${cached_rt:-}"
    ID_HIT=1
  fi
fi
if [ "$ID_HIT" != "1" ]; then
  SIGN_LINES="$(security find-identity -v -p codesigning 2>/dev/null || true)"
  IDENTITY="$CODESIGN_IDENTITY"
  if [ -z "$IDENTITY" ]; then
    IDENTITY="$(printf '%s\n' "$SIGN_LINES" | awk '/Developer ID Application:/ {print $2; exit}')"
  fi
  if [ -z "$IDENTITY" ]; then
    IDENTITY="$(printf '%s\n' "$SIGN_LINES" | awk '/Apple Development:/ {print $2; exit}')"
  fi
  if [ -z "$IDENTITY" ]; then
    IDENTITY="$(printf '%s\n' "$SIGN_LINES" | awk '/Pebble Local Signing/ {print $2; exit}')"
  fi
  if [ -z "$IDENTITY" ]; then
    IDENTITY="-"
    echo "WARNING: No code signing identity found; falling back to ad-hoc signing (-). Every rebuild will reset macOS TCC permissions (Screen Recording / Documents / etc.). Install an Apple Development certificate or create a trusted 'Pebble Local Signing' certificate in Keychain." >&2
  fi
  if [ "$IDENTITY" != "-" ] && { [ "$CODESIGN_RUNTIME" = "1" ] || printf '%s' "$IDENTITY" | grep -q "^Developer ID Application:" || \
    printf '%s\n' "$SIGN_LINES" | grep -F -- "$IDENTITY" | grep -q "Developer ID Application:"; }; then
    RUNTIME_FLAGS="--options runtime --timestamp"
  fi
  printf '%s\n%s\n%s\n' "$ID_CACHE_KEY" "$IDENTITY" "$RUNTIME_FLAGS" > "$ID_CACHE"
fi

# Pure-shell helper stat (avoids spawning python3 on every incremental build).
AD_REAL=""; AD_STAT="-"
AB_REAL=""; AB_STAT="-"
BH_REAL=""; BH_STAT="-"
if [ -n "$BH_SRC" ]; then
  BH_REAL="$BH_SRC"
  BH_STAT="$(stat -L -f '%z:%m' "$BH_SRC" 2>/dev/null || echo '-')"
fi

APPLE_CACHE_ARGS=(
  --root "$ROOT"
  --namespace "apple-mac-product"
  --git-path "apps/apple"
  --extra-path "apps/apple/Config/Signing.local.xcconfig"
  --salt "config=$APP_CONFIG"
  --salt "arch=$ARCH"
  --salt "dsym=$DSYM"
  --salt "whole_module=$WHOLE_MODULE"
  --salt "xcode=$XCODE_VER"
)
if [ "$NEED_SIDECAR" = "1" ]; then
  GO_META="$(go env GOVERSION GOOS GOARCH CGO_ENABLED | tr '\n' '|')"
  SIDECAR_CACHE_ARGS=(
    --root "$ROOT"
    --namespace "go-pebble"
    --git-path "cmd/pebble"
    --git-path "internal"
    --git-path "go.mod"
    --git-path "go.sum"
    --git-path "scripts/go-build-tags.txt"
    --extra-path "internal/web/dist"
    --salt "go=$GO_META"
    --salt "cgo_flags=${CGO_CFLAGS:-}|${CGO_LDFLAGS:-}"
    --salt "tags=$GO_TAGS"
    --salt "ldflags=$GO_LDFLAGS"
  )
  # Compute Apple and Go cache keys concurrently.
  _ak_tmp="$STAMP_DIR/.ak.$$"
  _sk_tmp="$STAMP_DIR/.sk.$$"
  python3 "$ROOT/scripts/build-cache.py" key "${APPLE_CACHE_ARGS[@]}" > "$_ak_tmp" &
  _ak_pid=$!
  python3 "$ROOT/scripts/build-cache.py" key "${SIDECAR_CACHE_ARGS[@]}" > "$_sk_tmp" &
  _sk_pid=$!
  wait "$_ak_pid"
  wait "$_sk_pid"
  APPLE_KEY="$(cat "$_ak_tmp")"
  SIDECAR_KEY="$(cat "$_sk_tmp")"
  rm -f "$_ak_tmp" "$_sk_tmp"
else
  APPLE_KEY="$(python3 "$ROOT/scripts/build-cache.py" key "${APPLE_CACHE_ARGS[@]}")"
  SIDECAR_KEY="$(stat -f '%z:%m' "$RES_BIN/pebble" 2>/dev/null || echo existing)"
fi
SIGN_SIG="${IDENTITY}|${RUNTIME_FLAGS}"
BUNDLE_KEY="$(printf '%s\n' "$MODE" "$APP" "$APPLE_KEY" "$GIT_COMMIT" "$SIDECAR_KEY" "$AD_STAT" "$AB_STAT" "$BH_STAT" "$SIGN_SIG" "$VERIFY_HELPER_VERSIONS" "$AGENT_DESKTOP_VERSION" "$AGENT_BROWSER_VERSION" "sign-dylibs-v1" | shasum -a 256 | awk '{print $1}')"
if python3 "$ROOT/scripts/build-cache.py" fetch \
  --root "$ROOT" --namespace "macos-bundle-signed" --key "$BUNDLE_KEY" \
  --output "$APP" --stamp "$BUNDLE_STAMP" --sentinel "Contents/MacOS/Pebble"; then
  if [ "$NEED_SIDECAR" = "1" ] && [ "$SIDECAR_OUT" = "bin/pebble" ] && [ ! -x "bin/pebble" ] && [ -x "$RES_BIN/pebble" ]; then
    cp -fc "$RES_BIN/pebble" bin/pebble 2>/dev/null || cp -f "$RES_BIN/pebble" bin/pebble
    ln -sf pebble bin/bot-hub
  fi
  printf '%s\n' "$SIGN_SIG" > "$SIGN_STAMP"
  if [ "$NEED_SIDECAR" = "1" ]; then
    printf '%s\n' "$SIDECAR_KEY" > "$SIDECAR_STAMP"
  fi
  compute_fast_fp > "$FAST_STAMP"
  exit 0
fi

NCPU="$(sysctl -n hw.ncpu 2>/dev/null || echo 8)"
MEM_BYTES="$(sysctl -n hw.memsize 2>/dev/null || echo 0)"
MEM_GIB="$(( MEM_BYTES / 1073741824 ))"
build_sidecar() {
  local stamp="$STAMP_DIR/go-pebble-$(printf '%s' "$SIDECAR_OUT" | tr '/ ' '__').stamp"
  if python3 "$ROOT/scripts/build-cache.py" fetch "${SIDECAR_CACHE_ARGS[@]}" \
    --key "$SIDECAR_KEY" --output "$SIDECAR_OUT" --stamp "$stamp" --executable; then
    if [ "$SIDECAR_OUT" = "bin/pebble" ]; then ln -sf pebble bin/bot-hub; fi
    return 0
  fi
  local -a tag_args=()
  if [ -n "$GO_TAGS" ]; then
    tag_args=(-tags="$GO_TAGS")
  fi
  local -a go_p_args=()
  if [ -n "${PEBBLE_GO_JOBS:-}" ]; then
    go_p_args=(-p "$PEBBLE_GO_JOBS")
  fi
  "$ROOT/scripts/heavy-slot.sh" --label macos-sidecar -- nice -n 10 go build ${go_p_args[@]+"${go_p_args[@]}"} -trimpath ${tag_args[@]+"${tag_args[@]}"} -ldflags="$GO_LDFLAGS" -o "$SIDECAR_OUT" ./cmd/pebble
  if [ "$SIDECAR_OUT" = "bin/pebble" ]; then ln -sf pebble bin/bot-hub; fi
  python3 "$ROOT/scripts/build-cache.py" store "${SIDECAR_CACHE_ARGS[@]}" \
    --key "$SIDECAR_KEY" --output "$SIDECAR_OUT" --stamp "$stamp" --max-entries 3
}
build_xcode() {
  if python3 "$ROOT/scripts/build-cache.py" fetch "${APPLE_CACHE_ARGS[@]}" \
    --key "$APPLE_KEY" --output "$PRODUCT_APP" --stamp "$PRODUCT_STAMP" --sentinel "Contents/MacOS/Pebble"; then
    return 0
  fi
  local -a extra_args=()
  if [ "$DSYM" != "1" ]; then
    extra_args+=(DEBUG_INFORMATION_FORMAT=dwarf)
  fi
  if [ "$APP_CONFIG" = "Debug" ]; then
    extra_args+=(SWIFT_COMPILATION_MODE=incremental)
  elif [ "$APP_CONFIG" = "Release" ] && [ "$WHOLE_MODULE" != "1" ]; then
    extra_args+=(SWIFT_COMPILATION_MODE=incremental SWIFT_OPTIMIZATION_LEVEL=-O)
  fi
  local xcode_jobs="${PEBBLE_XCODE_JOBS:-}"
  if [ -z "$xcode_jobs" ]; then
    xcode_jobs=$(( NCPU / 2 ))
    if [ "$xcode_jobs" -lt 1 ]; then xcode_jobs=1; fi
    if [ "$MEM_GIB" -gt 0 ] && [ "$MEM_GIB" -le 16 ]; then
      if [ "$xcode_jobs" -gt 4 ]; then xcode_jobs=4; fi
    elif [ "$xcode_jobs" -gt 6 ]; then
      xcode_jobs=6
    fi
  fi
  local -a xcode_jobs_args=(-jobs "$xcode_jobs")
  local cas_limit_mb="${PEBBLE_CAS_LIMIT_MB:-2048}"; local cas_limit_bytes=$(( cas_limit_mb * 1024 * 1024 ))
  mkdir -p "$XCODE_SHARED_CACHE" "$XCODE_SHARED_CACHE/ModuleCache.noindex" "$SPM_CACHE_PATH"
  "$ROOT/scripts/heavy-slot.sh" --label macos-xcode -- nice -n 10 xcodebuild ${xcode_jobs_args[@]+"${xcode_jobs_args[@]}"} -project apps/apple/Pebble.xcodeproj -scheme PebbleMac -configuration "$APP_CONFIG" \
    -derivedDataPath build/apple-mac \
    -clonedSourcePackagesDirPath "$SPM_CACHE_PATH" \
    -destination "platform=macOS,arch=$ARCH" ONLY_ACTIVE_ARCH=YES \
    ${extra_args[@]+"${extra_args[@]}"} \
    PEBBLE_GIT_COMMIT="$GIT_COMMIT" \
    ENABLE_PREVIEWS=NO \
    COMPILER_INDEX_STORE_ENABLE=NO \
    SWIFT_EMIT_LOC_STRINGS=NO \
    SWIFT_ENABLE_BATCH_MODE=NO \
    COMPILATION_CACHE_ENABLE_CACHING=YES \
    COMPILATION_CACHE_CAS_PATH="$CAS_PATH" \
    COMPILATION_CACHE_LIMIT_SIZE="$cas_limit_bytes" \
    SWIFT_ENABLE_PREFIX_MAPPING=YES \
    SWIFT_ENABLE_PROJECT_PREFIX_MAPPING=YES \
    SWIFT_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
    CLANG_ENABLE_PREFIX_MAPPING=YES \
    CLANG_ENABLE_PROJECT_PREFIX_MAPPING=YES \
    CLANG_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
    SDK_STAT_CACHE_DIR="$XCODE_SHARED_CACHE" \
    MODULE_CACHE_DIR="$XCODE_SHARED_CACHE/ModuleCache.noindex" \
    CODE_SIGN_IDENTITY=- CODE_SIGNING_REQUIRED=NO CODE_SIGNING_ALLOWED=NO build
  python3 "$ROOT/scripts/build-cache.py" store "${APPLE_CACHE_ARGS[@]}" \
    --key "$APPLE_KEY" --output "$PRODUCT_APP" --stamp "$PRODUCT_STAMP" --sentinel "Contents/MacOS/Pebble" --max-entries 2
  # Keep Build/Intermediates.noindex, ModuleCache.noindex (Session.modulevalidation), and
  # SDKExplicitPrecompiledModules by default so incremental Swift rebuilds stay fast;
  # only prune redundant local cache dirs unless PEBBLE_PRUNE_INTERMEDIATES=1.
  if [ -f "$ROOT/.git" ] && [ "${PEBBLE_KEEP_DERIVED_DATA:-0}" != "1" ]; then
    rm -rf \
      build/apple-mac/CompilationCache.noindex \
      build/apple-mac/SDKStatCaches.noindex \
      build/apple-mac/Index.noindex
    if [ "${PEBBLE_PRUNE_INTERMEDIATES:-0}" = "1" ]; then
      rm -rf \
        build/apple-mac/Build/Intermediates.noindex \
        build/apple-mac/SDKExplicitPrecompiledModules \
        build/apple-mac/ModuleCache.noindex
    fi
  fi
}
go_pid=""; xcode_pid=""
cleanup() {
  if [ -n "$go_pid" ]; then kill "$go_pid" 2>/dev/null || true; fi
  if [ -n "$xcode_pid" ]; then kill "$xcode_pid" 2>/dev/null || true; fi
}
trap cleanup EXIT INT TERM
if [ "$NEED_SIDECAR" = "1" ]; then
  build_sidecar &
  go_pid=$!
fi
build_xcode &
xcode_pid=$!
if [ -n "$go_pid" ]; then
  wait "$go_pid"
  go_pid=""
fi
wait "$xcode_pid"
xcode_pid=""
trap - EXIT INT TERM
mkdir -p "$(dirname "$APP")"
if [ ! -d "$APP" ]; then
  cp -cR "$PRODUCT_APP" "$APP" 2>/dev/null || cp -R "$PRODUCT_APP" "$APP"
  rm -rf "$APP/Contents/_CodeSignature"
else
  rsync -a --delete --exclude '/Contents/Resources/bin' --exclude '/Contents/_CodeSignature' \
    "$PRODUCT_APP/" "$APP/"
fi
mkdir -p "$RES_BIN"
CUR_PLIST_COMMIT="$(/usr/libexec/PlistBuddy -c 'Print :PebbleGitCommit' "$APP/Contents/Info.plist" 2>/dev/null || true)"
if [ "$CUR_PLIST_COMMIT" != "$GIT_COMMIT" ]; then
  plutil -replace PebbleGitCommit -string "$GIT_COMMIT" "$APP/Contents/Info.plist"
fi
if [ ! -f "$APP/Contents/Resources/AppIcon.icns" ] && [ -f build/darwin/AppIcon.icns ]; then
  cp -fc build/darwin/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns" 2>/dev/null || cp build/darwin/AppIcon.icns "$APP/Contents/Resources/AppIcon.icns"
fi
PREV_SIGN_SIG=""
if [ -f "$SIGN_STAMP" ]; then
  PREV_SIGN_SIG="$(cat "$SIGN_STAMP" 2>/dev/null || true)"
fi
FORCE_RESIGN_ALL=0
if [ "$PREV_SIGN_SIG" != "$SIGN_SIG" ] || [ "$FORCE_REBUILD" = "1" ]; then
  FORCE_RESIGN_ALL=1
fi
RESIGN_NAMES=()
PREV_SIDECAR_KEY=""
if [ -f "$SIDECAR_STAMP" ]; then
  PREV_SIDECAR_KEY="$(cat "$SIDECAR_STAMP" 2>/dev/null || true)"
fi
if [ "$NEED_SIDECAR" = "1" ]; then
  if [ "$FORCE_RESIGN_ALL" = "1" ] || [ ! -x "$RES_BIN/pebble" ] || [ "$PREV_SIDECAR_KEY" != "$SIDECAR_KEY" ]; then
    cp -fc "$SIDECAR_OUT" "$RES_BIN/pebble" 2>/dev/null || cp -f "$SIDECAR_OUT" "$RES_BIN/pebble"
    chmod +x "$RES_BIN/pebble"
    RESIGN_NAMES+=(pebble)
  fi
  ln -sf pebble "$RES_BIN/bot-hub"
elif [ ! -L "$RES_BIN/bot-hub" ]; then
  ln -sf pebble "$RES_BIN/bot-hub"
fi
install_helper() {
  local tool="$1" real="$2" want_ver="$3"
  if [ -z "$real" ]; then
    return 0
  fi
  if [ "$VERIFY_HELPER_VERSIONS" = "1" ] && [ -n "$want_ver" ]; then
    local got_ver
    got_ver="$("$real" --version 2>&1 || true)"
    case "$got_ver" in
      *"$want_ver"*) ;;
      *) echo "ERROR: $tool version mismatch: got '$got_ver', expected '$want_ver'" >&2; exit 1 ;;
    esac
  fi
  if [ "$FORCE_RESIGN_ALL" = "1" ] || [ ! -x "$RES_BIN/$tool" ] || [ "$real" -nt "$RES_BIN/$tool" ]; then
    cp -fc "$real" "$RES_BIN/$tool" 2>/dev/null || cp -f "$real" "$RES_BIN/$tool"
    chmod +x "$RES_BIN/$tool"
    RESIGN_NAMES+=("$tool")
  fi
}
if [ -n "$BH_REAL" ]; then
  install_helper "bot-host" "$BH_REAL" ""
else
  rm -f "$RES_BIN/bot-host"
fi
if [ -z "$AB_SRC" ]; then
  rm -f "$RES_BIN/agent-browser"
fi
if [ -z "$AD_SRC" ]; then
  rm -f "$RES_BIN/agent-desktop"
fi
if [ "$FORCE_RESIGN_ALL" = "1" ]; then
  RESIGN_NAMES=()
  for f in "$RES_BIN"/*; do
    if [ -f "$f" ] && [ ! -L "$f" ]; then
      RESIGN_NAMES+=("$(basename "$f")")
    fi
  done
fi
if [ "$MODE" = "ui" ]; then
  echo "Signing $APP (incremental) with identity: $IDENTITY"
else
  echo "Signing $APP with identity: $IDENTITY"
fi
for name in ${RESIGN_NAMES[@]+"${RESIGN_NAMES[@]}"}; do
  codesign --force $RUNTIME_FLAGS --sign "$IDENTITY" "$RES_BIN/$name"
done
for dylib in "$APP/Contents/MacOS"/*.dylib "$APP/Contents/Frameworks"/*.dylib; do
  if [ -f "$dylib" ] && [ ! -L "$dylib" ]; then
    dylib_base="$(basename "$dylib")"
    dylib_stamp="$STAMP_DIR/dylib-${APP_SLUG}-${dylib_base}.stamp"
    dylib_sha="$(shasum -a 256 "$dylib" | awk '{print $1}')"
    if [ "$FORCE_RESIGN_ALL" = "1" ] || [ ! -f "$dylib_stamp" ] || [ "$(cat "$dylib_stamp" 2>/dev/null || true)" != "${SIGN_SIG}|${dylib_sha}" ]; then
      codesign --force $RUNTIME_FLAGS --sign "$IDENTITY" "$dylib"
      dylib_sha="$(shasum -a 256 "$dylib" | awk '{print $1}')"
      printf '%s\n' "${SIGN_SIG}|${dylib_sha}" > "$dylib_stamp"
    fi
  fi
done
codesign --force $RUNTIME_FLAGS --sign "$IDENTITY" --entitlements apps/apple/Pebble/PebbleMac.entitlements "$APP"
if [ "$MODE" != "ui" ]; then
  codesign --verify --deep --strict "$APP"
fi
printf '%s\n' "$SIGN_SIG" > "$SIGN_STAMP"
if [ "$NEED_SIDECAR" = "1" ]; then
  printf '%s\n' "$SIDECAR_KEY" > "$SIDECAR_STAMP"
fi
python3 "$ROOT/scripts/build-cache.py" store \
  --root "$ROOT" --namespace "macos-bundle-signed" --key "$BUNDLE_KEY" \
  --output "$APP" --stamp "$BUNDLE_STAMP" --sentinel "Contents/MacOS/Pebble" --max-entries 2
compute_fast_fp > "$FAST_STAMP"
