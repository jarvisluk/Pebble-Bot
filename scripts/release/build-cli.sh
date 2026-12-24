#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
SKIP_WEB=0; VERSION=""; OUT_DIR=""
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-web)
      SKIP_WEB=1
      shift
      ;;
    --version)
      VERSION="${2:-}"
      shift 2
      ;;
    --out-dir)
      OUT_DIR="${2:-}"
      shift 2
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done
if [ -z "$VERSION" ]; then
  VERSION="$(python3 scripts/version.py show --field version)"
fi
if [ -z "$OUT_DIR" ]; then
  OUT_DIR="$ROOT/dist/release/$VERSION"
fi
mkdir -p "$OUT_DIR"
if [ "$SKIP_WEB" != "1" ]; then
  make web
fi
GIT_COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
BUILD_DATE="${BUILD_DATE:-$(TZ=UTC0 git show -s --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ)}"
LDFLAGS="-s -w -X bot-hub/internal/protocol.AppVersion=$VERSION -X bot-hub/internal/protocol.BuildCommit=$GIT_COMMIT -X bot-hub/internal/protocol.BuildDate=$BUILD_DATE -X bot-hub/internal/protocol.EmbeddedVersionStamp=PEBBLE_META_V1:$VERSION:$GIT_COMMIT:END"; GO_TAGS="${GO_TAGS:-}"
if [ -z "$GO_TAGS" ] && [ -f "$ROOT/scripts/go-build-tags.txt" ]; then
  GO_TAGS="$(grep -v '^#' "$ROOT/scripts/go-build-tags.txt" | grep -v '^$' | paste -sd, - || true)"
fi
GO_TAG_ARGS=()
if [ -n "$GO_TAGS" ]; then
  GO_TAG_ARGS=(-tags="$GO_TAGS")
fi
PLATFORMS="${PLATFORMS:-linux/amd64 linux/arm64 darwin/arm64 darwin/amd64 windows/amd64 windows/arm64}"
HOST_OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
build_target() {
  local target="$1"; local os="${target%/*}"
  local arch="${target#*/}"
  local cgo="${FORCE_CGO_ENABLED:-}"
  if [ -z "$cgo" ]; then
    if [ "$os" = "darwin" ] && [ "$HOST_OS" = "darwin" ]; then
      cgo="1"
    else
      cgo="0"
    fi
  fi
  local pkg_name="pebble_${VERSION}_${os}_${arch}"; local stage="$WORK/$pkg_name"
  mkdir -p "$stage"
  local bin_name="pebble"
  if [ "$os" = "windows" ]; then
    bin_name="pebble.exe"
  fi
  echo "Building $pkg_name (CGO_ENABLED=$cgo)..."
  CGO_ENABLED="$cgo" GOOS="$os" GOARCH="$arch" \
    nice -n 10 go build -p "${PEBBLE_GO_JOBS:-4}" -trimpath "${GO_TAG_ARGS[@]}" -ldflags="$LDFLAGS" -o "$stage/$bin_name" ./cmd/pebble
  cp "$ROOT/LICENSE" "$ROOT/README.md" "$ROOT/README.zh-CN.md" "$stage/"
  local archive
  if [ "$os" = "windows" ]; then
    archive="$OUT_DIR/${pkg_name}.zip"
    rm -f "$archive"
    (cd "$WORK" && zip -q -r "$archive" "$pkg_name")
  else
    archive="$OUT_DIR/${pkg_name}.tar.gz"
    rm -f "$archive"
    tar -C "$WORK" -czf "$archive" "$pkg_name"
  fi
  echo "Created $archive"
}
MAX_JOBS="${PEBBLE_RELEASE_JOBS:-3}"
pids=()
fail=0
for target in $PLATFORMS; do
  while [ "${#pids[@]}" -ge "$MAX_JOBS" ]; do
    new_pids=()
    for pid in "${pids[@]}"; do
      if kill -0 "$pid" 2>/dev/null; then
        new_pids+=("$pid")
      else
        if ! wait "$pid"; then
          fail=1
        fi
      fi
    done
    pids=("${new_pids[@]}")
    if [ "${#pids[@]}" -ge "$MAX_JOBS" ]; then
      sleep 0.2
    fi
  done
  build_target "$target" &
  pids+=($!)
done
for pid in "${pids[@]}"; do
  if ! wait "$pid"; then
    fail=1
  fi
done
if [ "$fail" != "0" ]; then
  exit 1
fi
