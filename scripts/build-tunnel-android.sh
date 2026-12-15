#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT_BASE="$ROOT/build/mobile/android/jniLibs"
NATIVE_LIBS="$ROOT/apps/android/app/src/main/jniLibs"
TAGS_FILE="$ROOT/scripts/go-build-tags.txt"
if [ "${GO_TAGS+set}" != "set" ] && [ -f "$TAGS_FILE" ]; then
  GO_TAGS="$(grep -v '^#' "$TAGS_FILE" | grep -v '^$' | paste -sd, -)"
else
  GO_TAGS="${GO_TAGS:-}"
fi
RAW_ABIS="${ANDROID_ABIS:-arm64-v8a,x86_64}"
ABIS_NORM="$(printf '%s' "$RAW_ABIS" | tr ',' '\n' | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' | grep -v '^$' | sort -u | paste -sd, -)"
if [ -z "$ABIS_NORM" ]; then
  ABIS_NORM="arm64-v8a,x86_64"
fi
IFS=',' read -r -a ABIS <<< "$ABIS_NORM"
for abi in "${ABIS[@]}"; do
  case "$abi" in
    arm64-v8a|x86_64) ;;
    *)
      echo "Unsupported Android ABI: $abi (supported: arm64-v8a, x86_64)" >&2
      exit 1
      ;;
  esac
done
ANDROID_SDK="${ANDROID_HOME:-}"
if [ -z "$ANDROID_SDK" ]; then
  if [ -d "/opt/homebrew/share/android-commandlinetools" ]; then
    ANDROID_SDK="/opt/homebrew/share/android-commandlinetools"
  elif [ -d "$HOME/Library/Android/sdk" ]; then
    ANDROID_SDK="$HOME/Library/Android/sdk"
  fi
fi
NDK="${ANDROID_NDK_HOME:-}"
if [ -z "$NDK" ] && [ -n "$ANDROID_SDK" ] && [ -d "$ANDROID_SDK/ndk" ]; then
  NDK="$(find "$ANDROID_SDK/ndk" -maxdepth 1 -mindepth 1 | sort -V | tail -n 1)"
fi
if [ -z "$NDK" ] || [ ! -d "$NDK" ]; then
  echo "ANDROID_NDK_HOME (or ANDROID_HOME/ndk) is not set" >&2
  exit 1
fi
HOST_OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
HOST_ARCH="$(uname -m)"
PREBUILT="$NDK/toolchains/llvm/prebuilt/${HOST_OS}-${HOST_ARCH}"
if [ ! -d "$PREBUILT" ]; then
  PREBUILT="$NDK/toolchains/llvm/prebuilt/${HOST_OS}-x86_64"
fi
if command -v shasum >/dev/null 2>&1; then
  SHA256_CMD=(shasum -a 256)
elif command -v sha256sum >/dev/null 2>&1; then
  SHA256_CMD=(sha256sum)
else
  echo "ERROR: neither shasum nor sha256sum is available" >&2
  exit 1
fi
GO_VERSION="$(go version)"
compute_hash() {
  local abis_key="${1:-$ABIS_NORM}"
  (
    cd "$ROOT"
    printf '%s\n%s\n%s\n%s\n' "$GO_VERSION" "$PREBUILT" "$GO_TAGS" "$abis_key"
    local -a src_dirs=()
    local d
    for d in cmd/libbothub internal/tunnel internal/mesh; do
      [ -d "$d" ] && src_dirs+=("$d")
    done
    if [ "${#src_dirs[@]}" -gt 0 ]; then
      find "${src_dirs[@]}" -type f -name '*.go' -print0 \
        | LC_ALL=C sort -z \
        | xargs -0 "${SHA256_CMD[@]}"
    fi
    "${SHA256_CMD[@]}" go.mod go.sum scripts/build-tunnel-android.sh
    if [ -f "$TAGS_FILE" ]; then
      "${SHA256_CMD[@]}" scripts/go-build-tags.txt
    fi
  ) | "${SHA256_CMD[@]}" | awk '{print $1}'
}
copy_tree() {
  local src="$1" dst="$2"
  if [ -x "$ROOT/scripts/build-cache.py" ] && python3 "$ROOT/scripts/build-cache.py" clone "$src" "$dst" 2>/dev/null; then
    return 0
  fi
  cp -cR "$src" "$dst" 2>/dev/null || cp -R "$src" "$dst"
}
sync_abi_dir() {
  local src_dir="$1" dst_dir="$2" abi_hash="${3:-}"
  mkdir -p "$dst_dir"
  local stamp="$dst_dir/.sync-hash"
  if [ -n "$abi_hash" ] && [ -f "$stamp" ] && [ "$(cat "$stamp" 2>/dev/null)" = "$abi_hash" ] \
    && [ -f "$dst_dir/libbothub.so" ] && [ -f "$src_dir/libbothub.so" ]; then
    local s_sz d_sz
    s_sz="$(wc -c < "$src_dir/libbothub.so")"
    d_sz="$(wc -c < "$dst_dir/libbothub.so")"
    if [ "$s_sz" = "$d_sz" ]; then
      return 0
    fi
  fi
  local f base
  for f in "$src_dir"/*; do
    [ -e "$f" ] || continue
    base="$(basename "$f")"
    case "$base" in .*) continue ;; esac
    if [ ! -e "$dst_dir/$base" ] || ! cmp -s "$f" "$dst_dir/$base"; then
      cp -c "$f" "$dst_dir/$base" 2>/dev/null || cp "$f" "$dst_dir/$base"
    fi
  done
  for f in "$dst_dir"/*; do
    [ -e "$f" ] || continue
    base="$(basename "$f")"
    case "$base" in .*) continue ;; esac
    if [ ! -e "$src_dir/$base" ]; then
      rm -f "$f"
    fi
  done
  if [ -n "$abi_hash" ]; then
    printf '%s\n' "$abi_hash" > "$stamp"
  fi
}
sync_all() {
  local abi abi_hash
  for abi in "${ABIS[@]}"; do
    abi_hash="$(abi_hash_for "$abi")"
    sync_abi_dir "$OUT_BASE/$abi" "$NATIVE_LIBS/$abi" "$abi_hash"
  done
}
abi_hash_for() {
  local abi="$1"
  local hfile="$OUT_BASE/$abi/.build-hash"
  if [ -f "$hfile" ]; then
    cat "$hfile"
  else
    printf '%s\n' "$BUILD_HASH:$abi"
  fi
}
have_all_outputs() {
  local base="$1" abi
  for abi in "${ABIS[@]}"; do
    [ -f "$base/$abi/libbothub.so" ] || return 1
  done
  return 0
}
BASE_HASH="$(compute_hash "__base__")"
BUILD_HASH="$(compute_hash "$ABIS_NORM")"
HASH_FILE="$OUT_BASE/.build-hash"
CACHE_ROOT="${PEBBLE_TUNNEL_CACHE_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/pebble-tunnel}/android"
CACHE_DIR="$CACHE_ROOT/$BUILD_HASH"
all_local_fresh=1
if [ "${FORCE_TUNNEL_REBUILD:-0}" != "1" ]; then
  for abi in "${ABIS[@]}"; do
    abi_key="${BASE_HASH}_${abi}"
    if [ ! -f "$OUT_BASE/$abi/libbothub.so" ] || [ ! -f "$OUT_BASE/$abi/.build-hash" ] \
      || [ "$(cat "$OUT_BASE/$abi/.build-hash" 2>/dev/null)" != "$abi_key" ]; then
      all_local_fresh=0
      break
    fi
  done
else
  all_local_fresh=0
fi
if [ "$all_local_fresh" = "1" ]; then
  sync_all
  echo "Android tunnel up-to-date (hash ${BUILD_HASH:0:12}, abis ${ABIS_NORM}), skipped rebuild."
  exit 0
fi
if [ "${FORCE_TUNNEL_REBUILD:-0}" != "1" ] && [ -f "$HASH_FILE" ] && [ "$(cat "$HASH_FILE")" = "$BUILD_HASH" ] \
  && have_all_outputs "$OUT_BASE"; then
  for abi in "${ABIS[@]}"; do
    printf '%s\n' "${BASE_HASH}_${abi}" > "$OUT_BASE/$abi/.build-hash"
  done
  sync_all
  echo "Android tunnel up-to-date (hash ${BUILD_HASH:0:12}, abis ${ABIS_NORM}), skipped rebuild."
  exit 0
fi
MISSING_ABIS=()
if [ "${FORCE_TUNNEL_REBUILD:-0}" != "1" ]; then
  mkdir -p "$OUT_BASE"
  for abi in "${ABIS[@]}"; do
    abi_key="${BASE_HASH}_${abi}"
    if [ -f "$OUT_BASE/$abi/libbothub.so" ] && [ -f "$OUT_BASE/$abi/.build-hash" ] \
      && [ "$(cat "$OUT_BASE/$abi/.build-hash" 2>/dev/null)" = "$abi_key" ]; then
      continue
    fi
    abi_cache="$CACHE_ROOT/abi-${abi}-${BASE_HASH}"
    if [ -f "$abi_cache/$abi/libbothub.so" ]; then
      rm -rf "$OUT_BASE/$abi"
      copy_tree "$abi_cache/$abi" "$OUT_BASE/$abi"
      printf '%s\n' "$abi_key" > "$OUT_BASE/$abi/.build-hash"
    elif [ -f "$CACHE_DIR/$abi/libbothub.so" ]; then
      rm -rf "$OUT_BASE/$abi"
      copy_tree "$CACHE_DIR/$abi" "$OUT_BASE/$abi"
      printf '%s\n' "$abi_key" > "$OUT_BASE/$abi/.build-hash"
    else
      MISSING_ABIS+=("$abi")
    fi
  done
  if [ "${#MISSING_ABIS[@]}" -eq 0 ]; then
    printf '%s\n' "$BUILD_HASH" > "$HASH_FILE"
    sync_all
    echo "Android tunnel restored from shared cache (hash ${BUILD_HASH:0:12}, abis ${ABIS_NORM})."
    exit 0
  fi
else
  MISSING_ABIS=("${ABIS[@]}")
fi
build_abi() {
  local goarch="$1" triple="$2" abi="$3"
  local cc="$PREBUILT/bin/${triple}24-clang"
  mkdir -p "$OUT_BASE/$abi"
  local -a tag_args=()
  if [ -n "$GO_TAGS" ]; then
    tag_args=(-tags="$GO_TAGS")
  fi
  CGO_ENABLED=1 GOOS=android GOARCH="$goarch" CC="$cc" \
    CGO_LDFLAGS="-Wl,-z,max-page-size=16384" \
    nice -n 10 go build -p "${PEBBLE_GO_JOBS:-4}" -trimpath ${tag_args[@]+"${tag_args[@]}"} -ldflags="-s -w" -buildmode=c-shared \
    -o "$OUT_BASE/$abi/libbothub.so" "$ROOT/cmd/libbothub"
  printf '%s\n' "${BASE_HASH}_${abi}" > "$OUT_BASE/$abi/.build-hash"
}
pids=()
for abi in "${MISSING_ABIS[@]}"; do
  case "$abi" in
    arm64-v8a)
      build_abi arm64 aarch64-linux-android arm64-v8a &
      pids+=($!)
      ;;
    x86_64)
      build_abi amd64 x86_64-linux-android x86_64 &
      pids+=($!)
      ;;
  esac
done
for pid in "${pids[@]}"; do
  wait "$pid"
done
printf '%s\n' "$BUILD_HASH" > "$HASH_FILE"
sync_all
TMP_CACHE=""
LOCK_DIR=""
cleanup() {
  if [ -n "$TMP_CACHE" ]; then
    rm -rf "$TMP_CACHE"
  fi
  if [ -n "$LOCK_DIR" ]; then
    rmdir "$LOCK_DIR" 2>/dev/null || true
  fi
}
trap cleanup EXIT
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
for abi in "${ABIS[@]}"; do
  abi_cache="$CACHE_ROOT/abi-${abi}-${BASE_HASH}"
  if [ ! -d "$abi_cache" ] || [ "${FORCE_TUNNEL_REBUILD:-0}" = "1" ]; then
    TMP_CACHE="$(mktemp -d "$CACHE_ROOT/.tmp.XXXXXX")"
    copy_tree "$OUT_BASE/$abi" "$TMP_CACHE/$abi"
    publish_cache "$TMP_CACHE" "$abi_cache" "${FORCE_TUNNEL_REBUILD:-0}"
  fi
done
if command -v python3 >/dev/null 2>&1; then
  python3 - "$CACHE_ROOT" "${PEBBLE_TUNNEL_CACHE_MAX:-3}" <<'PY' 2>/dev/null || true
import shutil, sys
from pathlib import Path
root = Path(sys.argv[1])
keep = max(1, int(sys.argv[2]))
groups = {}
for p in root.iterdir():
    if p.name.startswith(".") or p.name.endswith(".lock") or not p.is_dir():
        continue
    if p.name.startswith("abi-arm64-v8a-"):
        g = "arm64-v8a"
    elif p.name.startswith("abi-x86_64-"):
        g = "x86_64"
    else:
        g = "legacy"
    groups.setdefault(g, []).append(p)
for g, items in groups.items():
    items.sort(key=lambda p: p.stat().st_mtime, reverse=True)
    limit = 0 if g == "legacy" else keep
    for old in items[limit:]:
        shutil.rmtree(old, ignore_errors=True)
PY
fi
echo "Built Android jniLibs under $OUT_BASE (abis ${ABIS_NORM}, synced to $NATIVE_LIBS)"
