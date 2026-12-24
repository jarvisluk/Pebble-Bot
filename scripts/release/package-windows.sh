#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

SKIP_WEB=0
VERSION=""
OUT_DIR=""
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

PYTHON_BIN=""
if command -v python3 >/dev/null 2>&1; then
  PYTHON_BIN="python3"
elif command -v python >/dev/null 2>&1; then
  PYTHON_BIN="python"
else
  echo "ERROR: python3 or python is required" >&2
  exit 1
fi

if [ -z "$VERSION" ]; then
  VERSION="$("$PYTHON_BIN" scripts/version.py show --field version)"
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
LDFLAGS="-s -w -H=windowsgui -X bot-hub/internal/protocol.AppVersion=$VERSION -X bot-hub/internal/protocol.BuildCommit=$GIT_COMMIT -X bot-hub/internal/protocol.BuildDate=$BUILD_DATE -X bot-hub/internal/protocol.EmbeddedVersionStamp=PEBBLE_META_V1:$VERSION:$GIT_COMMIT:END"

GO_TAGS="${GO_TAGS:-}"
if [ -z "$GO_TAGS" ] && [ -f "$ROOT/scripts/go-build-tags.txt" ]; then
  GO_TAGS="$(grep -v '^#' "$ROOT/scripts/go-build-tags.txt" | grep -v '^$' | paste -sd, - || true)"
fi
GO_TAG_ARGS=()
if [ -n "$GO_TAGS" ]; then
  GO_TAG_ARGS=(-tags="$GO_TAGS")
fi

WINDOWS_ARCHES="${WINDOWS_ARCHES:-amd64 arm64}"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

pack_zip() {
  local work_dir="$1"
  local folder_name="$2"
  local archive_path="$3"
  rm -f "$archive_path"
  if command -v zip >/dev/null 2>&1; then
    (cd "$work_dir" && zip -q -r "$archive_path" "$folder_name")
  else
    "$PYTHON_BIN" - "$work_dir" "$folder_name" "$archive_path" <<'PY'
import os, sys, zipfile
work_dir, folder_name, archive_path = sys.argv[1], sys.argv[2], sys.argv[3]
src_root = os.path.join(work_dir, folder_name)
with zipfile.ZipFile(archive_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
    for dirpath, dirnames, filenames in os.walk(src_root):
        dirnames.sort()
        filenames.sort()
        for fn in filenames:
            full = os.path.join(dirpath, fn)
            arcname = os.path.relpath(full, work_dir).replace(os.sep, "/")
            zf.write(full, arcname)
PY
  fi
}

for arch in $WINDOWS_ARCHES; do
  # Use `_windows_desktop_` so the archive name does not collide case-insensitively
  # with the CLI archive `pebble_<ver>_windows_<arch>.zip` on GitHub Releases or
  # case-insensitive filesystems (macOS/Windows).
  pkg_name="Pebble_${VERSION}_windows_desktop_${arch}"
  stage="$WORK/$pkg_name"
  mkdir -p "$stage"
  echo "Building $pkg_name (CGO_ENABLED=0 GOOS=windows GOARCH=$arch)..."
  if command -v nice >/dev/null 2>&1; then
    CGO_ENABLED=0 GOOS=windows GOARCH="$arch" \
      nice -n 10 go build -p "${PEBBLE_GO_JOBS:-4}" -trimpath "${GO_TAG_ARGS[@]}" -ldflags="$LDFLAGS" -o "$stage/Pebble.exe" ./cmd/bot-hub-desktop
  else
    CGO_ENABLED=0 GOOS=windows GOARCH="$arch" \
      go build -p "${PEBBLE_GO_JOBS:-4}" -trimpath "${GO_TAG_ARGS[@]}" -ldflags="$LDFLAGS" -o "$stage/Pebble.exe" ./cmd/bot-hub-desktop
  fi
  cp "$ROOT/LICENSE" "$ROOT/README.md" "$ROOT/README.zh-CN.md" "$stage/"
  archive="$OUT_DIR/${pkg_name}.zip"
  pack_zip "$WORK" "$pkg_name" "$archive"
  echo "Created $archive"
done
