#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT_BASE="$ROOT/build/mobile/ios"
TAGS_FILE="$ROOT/scripts/go-build-tags.txt"
if [ "${GO_TAGS+set}" != "set" ] && [ -f "$TAGS_FILE" ]; then
  GO_TAGS="$(grep -v '^#' "$TAGS_FILE" | grep -v '^$' | paste -sd, -)"
else
  GO_TAGS="${GO_TAGS:-}"
fi
IOS_UNIVERSAL_SIM="${IOS_UNIVERSAL_SIM:-1}"
if command -v shasum >/dev/null 2>&1; then
  SHA256_CMD=(shasum -a 256)
elif command -v sha256sum >/dev/null 2>&1; then
  SHA256_CMD=(sha256sum)
else
  echo "ERROR: neither shasum nor sha256sum is available" >&2
  exit 1
fi
compute_hash() {
  (
    cd "$ROOT"
    printf '%s\n%s\n%s\n%s\nIOS_UNIVERSAL_SIM=%s\n' "${GO_VERSION:-$(go version)}" "$IOS_SDK" "$SIM_SDK" "$GO_TAGS" "$IOS_UNIVERSAL_SIM"
    local -a src_dirs=()
    local d
    for d in cmd/libbothub internal/tunnel ../pebble-kit/mesh; do
      [ -d "$d" ] && src_dirs+=("$d")
    done
    if [ "${#src_dirs[@]}" -gt 0 ]; then
      find "${src_dirs[@]}" -type f -name '*.go' -print0 \
        | LC_ALL=C sort -z \
        | xargs -0 "${SHA256_CMD[@]}"
    fi
    "${SHA256_CMD[@]}" go.mod go.sum scripts/build-tunnel-ios.sh
    if [ -f "$TAGS_FILE" ]; then
      "${SHA256_CMD[@]}" scripts/go-build-tags.txt
    fi
  ) | "${SHA256_CMD[@]}" | awk '{print $1}'
}

HASH_FILE="$OUT_BASE/.build-hash"
FAST_STAMP="$OUT_BASE/.fast-fp"

# Ultra-fast stat-fingerprint warm no-op fastpath (<50ms, skips xcrun/go/full-file hashing).
compute_fast_fp() {
  (
    cd "$ROOT"
    printf 'v1|GO_TAGS=%s|IOS_UNIVERSAL_SIM=%s\n' "$GO_TAGS" "$IOS_UNIVERSAL_SIM"
    stat -f '%m:%z:%N' go.mod go.sum scripts/build-tunnel-ios.sh "$TAGS_FILE" \
      "$HASH_FILE" "$OUT_BASE/PebbleTunnel.xcframework/Info.plist" 2>/dev/null || true
    local -a src_dirs=()
    local d
    for d in cmd/libbothub internal/tunnel ../pebble-kit/mesh; do
      [ -d "$d" ] && src_dirs+=("$d")
    done
    if [ "${#src_dirs[@]}" -gt 0 ]; then
      find "${src_dirs[@]}" -type f -name '*.go' -exec stat -f '%m:%z:%N' {} + 2>/dev/null | LC_ALL=C sort
    fi
  ) | if [ -x /sbin/md5 ]; then /sbin/md5 -q; else "${SHA256_CMD[@]}" | awk '{print $1}'; fi
}

if [ "${FORCE_TUNNEL_REBUILD:-0}" != "1" ] && [ -f "$FAST_STAMP" ] && [ -f "$HASH_FILE" ] \
  && [ -f "$OUT_BASE/PebbleTunnel.xcframework/Info.plist" ]; then
  FAST_FP="$(compute_fast_fp)"
  if [ "$(cat "$FAST_STAMP" 2>/dev/null || true)" = "$FAST_FP" ]; then
    echo "iOS tunnel up-to-date (fast ${FAST_FP:0:12}), skipped rebuild."
    exit 0
  fi
fi

IOS_SDK="$(xcrun --sdk iphoneos --show-sdk-path)"
SIM_SDK="$(xcrun --sdk iphonesimulator --show-sdk-path)"
GO_VERSION="$(go version)"
copy_tree() {
  local src="$1" dst="$2"
  # Native APFS zero-copy clone first (avoids python3 startup overhead).
  cp -cR "$src" "$dst" 2>/dev/null || cp -R "$src" "$dst"
}
BUILD_HASH="$(compute_hash)"
CACHE_ROOT="${PEBBLE_TUNNEL_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/pebble-tunnel}/ios"
CACHE_DIR="$CACHE_ROOT/$BUILD_HASH"
if [ "${FORCE_TUNNEL_REBUILD:-0}" != "1" ] && [ -f "$HASH_FILE" ] && [ "$(cat "$HASH_FILE")" = "$BUILD_HASH" ] \
  && [ -f "$OUT_BASE/PebbleTunnel.xcframework/Info.plist" ]; then
  compute_fast_fp > "$FAST_STAMP"
  echo "iOS tunnel up-to-date (hash ${BUILD_HASH:0:12}), skipped rebuild."
  exit 0
fi
if [ "${FORCE_TUNNEL_REBUILD:-0}" != "1" ] && [ -f "$CACHE_DIR/PebbleTunnel.xcframework/Info.plist" ]; then
  mkdir -p "$OUT_BASE"
  rm -rf "$OUT_BASE/BotHubTunnel.xcframework" "$OUT_BASE/PebbleTunnel.xcframework"
  copy_tree "$CACHE_DIR/PebbleTunnel.xcframework" "$OUT_BASE/PebbleTunnel.xcframework"
  printf '%s\n' "$BUILD_HASH" > "$HASH_FILE"
  compute_fast_fp > "$FAST_STAMP"
  echo "iOS tunnel restored from shared cache (hash ${BUILD_HASH:0:12})."
  exit 0
fi
WORK=""
TMP_CACHE=""
LOCK_DIR=""
cleanup() {
  if [ -n "$WORK" ]; then
    rm -rf "$WORK"
  fi
  if [ -n "$TMP_CACHE" ]; then
    rm -rf "$TMP_CACHE"
  fi
  if [ -n "$LOCK_DIR" ]; then
    rmdir "$LOCK_DIR" 2>/dev/null || true
  fi
}
trap cleanup EXIT
CLANG="$(xcrun --find clang)"
WORK="$(mktemp -d)"
mkdir -p "$WORK/device/headers" "$WORK/sim-arm64" "$WORK/sim-amd64" "$WORK/sim/headers" "$OUT_BASE"
DEFAULT_SLICE_JOBS=5
if [ "$IOS_UNIVERSAL_SIM" = "1" ]; then
  DEFAULT_SLICE_JOBS=4
fi
SLICE_JOBS="${PEBBLE_GO_JOBS:-$DEFAULT_SLICE_JOBS}"
build_slice() {
  local goarch="$1" sdk="$2" target="$3" dir="$4"
  local -a tag_args=()
  if [ -n "$GO_TAGS" ]; then
    tag_args=(-tags="$GO_TAGS")
  fi
  CGO_ENABLED=1 GOOS=ios GOARCH="$goarch" CC="$CLANG" \
    CGO_CFLAGS="-isysroot $sdk -target $target" \
    CGO_LDFLAGS="-isysroot $sdk -target $target" \
    "$ROOT/scripts/heavy-slot.sh" --label "ios-tunnel-$goarch" -- nice -n 10 go build -p "$SLICE_JOBS" -trimpath ${tag_args[@]+"${tag_args[@]}"} -ldflags="-s -w" -buildmode=c-archive \
    -o "$dir/libbothub.a" "$ROOT/cmd/libbothub"
}
write_modulemap() {
  local hdr_dir="$1"
  cat > "$hdr_dir/module.modulemap" <<'EOF'
module PebbleTunnelC {
  header "libbothub.h"
  export *
}
EOF
}
build_slice arm64 "$IOS_SDK" "arm64-apple-ios16.0" "$WORK/device" &
pid_dev=$!
build_slice arm64 "$SIM_SDK" "arm64-apple-ios16.0-simulator" "$WORK/sim-arm64" &
pid_sim_arm64=$!
if [ "$IOS_UNIVERSAL_SIM" = "1" ]; then
  build_slice amd64 "$SIM_SDK" "x86_64-apple-ios16.0-simulator" "$WORK/sim-amd64" &
  pid_sim_amd64=$!
fi
wait "$pid_dev"
wait "$pid_sim_arm64"
if [ "$IOS_UNIVERSAL_SIM" = "1" ]; then
  wait "$pid_sim_amd64"
fi
mv "$WORK/device/libbothub.h" "$WORK/device/headers/libbothub.h"
write_modulemap "$WORK/device/headers"
if [ "$IOS_UNIVERSAL_SIM" = "1" ]; then
  lipo -create "$WORK/sim-arm64/libbothub.a" "$WORK/sim-amd64/libbothub.a" -output "$WORK/sim/libbothub.a"
else
  mv "$WORK/sim-arm64/libbothub.a" "$WORK/sim/libbothub.a"
fi
mv "$WORK/sim-arm64/libbothub.h" "$WORK/sim/headers/libbothub.h"
write_modulemap "$WORK/sim/headers"
rm -rf "$OUT_BASE/BotHubTunnel.xcframework" "$OUT_BASE/PebbleTunnel.xcframework"
xcodebuild -create-xcframework \
  -library "$WORK/device/libbothub.a" -headers "$WORK/device/headers" \
  -library "$WORK/sim/libbothub.a" -headers "$WORK/sim/headers" \
  -output "$OUT_BASE/PebbleTunnel.xcframework"
printf '%s\n' "$BUILD_HASH" > "$HASH_FILE"
compute_fast_fp > "$FAST_STAMP"
publish_cache() {
  local tmp_cache="$1" cache_dir="$2" force="$3"
  local lock_path="${cache_dir}.lock"
  local -a mv_cmd=(mv)
  case "${OSTYPE:-}" in
    linux*) mv_cmd=(mv -T) ;;
  esac
  if mkdir "$lock_path" 2>/dev/null; then
    LOCK_DIR="$lock_path"
    if [ "$force" = "1" ] && [ -e "$cache_dir" ]; then
      local old_cache="${cache_dir}.old.$$.$RANDOM"
      rm -rf "$old_cache"
      if "${mv_cmd[@]}" "$cache_dir" "$old_cache" 2>/dev/null; then
        if "${mv_cmd[@]}" "$tmp_cache" "$cache_dir" 2>/dev/null; then
          TMP_CACHE=""
          rm -rf "$old_cache"
        else
          "${mv_cmd[@]}" "$old_cache" "$cache_dir" 2>/dev/null || true
        fi
      fi
    elif [ ! -e "$cache_dir" ]; then
      if "${mv_cmd[@]}" "$tmp_cache" "$cache_dir" 2>/dev/null; then
        TMP_CACHE=""
      fi
    fi
    if [ -n "$TMP_CACHE" ]; then
      rm -rf "$TMP_CACHE"
      TMP_CACHE=""
    fi
    rmdir "$LOCK_DIR" 2>/dev/null || true
    LOCK_DIR=""
  else
    rm -rf "$tmp_cache"
    TMP_CACHE=""
  fi
}
mkdir -p "$CACHE_ROOT"
if [ ! -d "$CACHE_DIR" ] || [ "${FORCE_TUNNEL_REBUILD:-0}" = "1" ]; then
  TMP_CACHE="$(mktemp -d "$CACHE_ROOT/.tmp.XXXXXX")"
  copy_tree "$OUT_BASE/PebbleTunnel.xcframework" "$TMP_CACHE/PebbleTunnel.xcframework"
  publish_cache "$TMP_CACHE" "$CACHE_DIR" "${FORCE_TUNNEL_REBUILD:-0}"
fi
if command -v python3 >/dev/null 2>&1; then
  python3 - "$CACHE_ROOT" "${PEBBLE_TUNNEL_CACHE_MAX:-3}" <<'PY' 2>/dev/null || true
import shutil, sys
from pathlib import Path
root = Path(sys.argv[1])
keep = max(1, int(sys.argv[2]))
entries = [p for p in root.iterdir() if not p.name.startswith(".") and not p.name.endswith(".lock") and p.is_dir()]
entries.sort(key=lambda p: p.stat().st_mtime, reverse=True)
for old in entries[keep:]:
    shutil.rmtree(old, ignore_errors=True)
PY
fi
echo "Built $OUT_BASE/PebbleTunnel.xcframework"
