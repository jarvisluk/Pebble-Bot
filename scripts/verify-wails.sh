#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
BUNDLE=0; FORCE_PUREGO="${WAILS_PUREGO:-0}"
usage() {
  cat <<'EOF'
Usage: scripts/verify-wails.sh [--bundle] [--purego]

Headless regression verification for the Wails desktop shell (cmd/bot-hub-desktop).
  --bundle   macOS only: also test `make app-wails` into a temporary .app bundle
             and verify Info.plist, bundle layout, CLI symlink, and codesign --verify.
  --purego   Add Wails `purego` build tag (also auto-enabled on Linux when
             gtk4/webkitgtk-6.0/x11 pkg-config headers are unavailable, or via WAILS_PUREGO=1).
EOF
}
while [ $# -gt 0 ]; do
  case "$1" in
    --bundle)
      BUNDLE=1
      shift
      ;;
    --purego)
      FORCE_PUREGO=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done
HOST_OS="$(uname -s)"
if [ "$BUNDLE" = "1" ] && [ "$HOST_OS" != "Darwin" ]; then
  echo "ERROR: --bundle is only supported on macOS (current OS: $HOST_OS)" >&2
  exit 1
fi
GO_TAGS="${GO_TAGS:-}"
if [ -z "$GO_TAGS" ] && [ -f "$ROOT/scripts/go-build-tags.txt" ]; then
  GO_TAGS="$(grep -v '^#' "$ROOT/scripts/go-build-tags.txt" | grep -v '^$' | paste -sd, - || true)"
fi
append_tag() {
  local tag="$1"
  case ",$GO_TAGS," in
    *",$tag,"*) ;;
    ",,") GO_TAGS="$tag" ;;
    *) GO_TAGS="${GO_TAGS},$tag" ;;
  esac
}
if [ "$FORCE_PUREGO" = "1" ]; then
  append_tag "purego"
elif [ "$HOST_OS" = "Linux" ]; then
  if ! command -v pkg-config >/dev/null 2>&1 || ! pkg-config --exists gtk4 webkitgtk-6.0 x11 2>/dev/null; then
    echo "note: Linux GTK4/WebKitGTK 6.0/X11 pkg-config headers not found; enabling Wails purego backend (-tags purego)"
    append_tag "purego"
  fi
fi
GO_TAG_ARGS=()
if [ -n "$GO_TAGS" ]; then
  GO_TAG_ARGS=(-tags="$GO_TAGS")
fi
GO_P_ARGS=()
if [ -n "${PEBBLE_GO_JOBS:-}" ]; then
  GO_P_ARGS=(-p "$PEBBLE_GO_JOBS")
fi
GO_JOBS_DISPLAY="${PEBBLE_GO_JOBS:-wrapper-default}"
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/pebble-wails-verify.XXXXXX")"
HAD_BIN_DIR=0; HAD_PREV_DESKTOP_BIN=0; PREV_DESKTOP_BIN="$TMP_DIR/prev-bot-hub-desktop"
cleanup() {
  if [ "$BUNDLE" = "1" ]; then
    if [ "$HAD_PREV_DESKTOP_BIN" = "1" ] && [ -f "$PREV_DESKTOP_BIN" ]; then
      mkdir -p "$ROOT/bin"
      mv -f "$PREV_DESKTOP_BIN" "$ROOT/bin/bot-hub-desktop"
    else
      rm -f "$ROOT/bin/bot-hub-desktop"
      if [ "$HAD_BIN_DIR" = "0" ] && [ -d "$ROOT/bin" ]; then
        rmdir "$ROOT/bin" 2>/dev/null || true
      fi
    fi
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT
echo "==> [1/3] Running go vet and build in parallel on cmd/bot-hub-desktop (jobs=$GO_JOBS_DISPLAY)"
TMP_BIN="$TMP_DIR/bot-hub-desktop"
VET_LOG="$TMP_DIR/vet.log"
BUILD_LOG="$TMP_DIR/build.log"
go vet ${GO_TAG_ARGS[@]+"${GO_TAG_ARGS[@]}"} ./cmd/bot-hub-desktop/... >"$VET_LOG" 2>&1 &
VET_PID=$!
go build ${GO_P_ARGS[@]+"${GO_P_ARGS[@]}"} -trimpath ${GO_TAG_ARGS[@]+"${GO_TAG_ARGS[@]}"} -o "$TMP_BIN" ./cmd/bot-hub-desktop >"$BUILD_LOG" 2>&1 &
BUILD_PID=$!
VET_RC=0; BUILD_RC=0
wait "$VET_PID" || VET_RC=$?
wait "$BUILD_PID" || BUILD_RC=$?
if [ -s "$VET_LOG" ]; then cat "$VET_LOG"; fi
if [ -s "$BUILD_LOG" ]; then cat "$BUILD_LOG"; fi
if [ "$VET_RC" -ne 0 ]; then exit "$VET_RC"; fi
if [ "$BUILD_RC" -ne 0 ]; then exit "$BUILD_RC"; fi
if [ ! -x "$TMP_BIN" ]; then
  echo "ERROR: built binary missing or not executable: $TMP_BIN" >&2
  exit 1
fi
echo "==> [2/3] Running headless Wails & desktophost tests (-race, jobs=$GO_JOBS_DISPLAY)"
go test -race ${GO_P_ARGS[@]+"${GO_P_ARGS[@]}"} -count=1 -v ${GO_TAG_ARGS[@]+"${GO_TAG_ARGS[@]}"} ./cmd/bot-hub-desktop/... ./internal/desktophost/...
echo "==> [3/3] Verifying CLI passthrough on temporary binary"
"$TMP_BIN" version
if [ "$BUNDLE" = "1" ]; then
  echo "==> [bundle] Packaging temporary Wails macOS bundle via make app-wails"
  if [ -d "$ROOT/bin" ]; then
    HAD_BIN_DIR=1
  fi
  if [ -f "$ROOT/bin/bot-hub-desktop" ]; then
    HAD_PREV_DESKTOP_BIN=1
    cp -cp "$ROOT/bin/bot-hub-desktop" "$PREV_DESKTOP_BIN" 2>/dev/null || cp -p "$ROOT/bin/bot-hub-desktop" "$PREV_DESKTOP_BIN"
  fi
  TMP_APP="$TMP_DIR/Pebble-wails.app"; SIGN_ID="${CODESIGN_IDENTITY:--}"
  make app-wails APP="$TMP_APP" CODESIGN_IDENTITY="$SIGN_ID"
  echo "==> [bundle] Verifying bundle layout and metadata"
  for required_file in \
    "$TMP_APP/Contents/Info.plist" \
    "$TMP_APP/Contents/Resources/AppIcon.icns"; do
    if [ ! -f "$required_file" ]; then
      echo "ERROR: missing required bundle file: $required_file" >&2
      exit 1
    fi
  done
  for required_dir in \
    "$TMP_APP/Contents/Resources/en.lproj" \
    "$TMP_APP/Contents/Resources/zh-Hans.lproj"; do
    if [ ! -d "$required_dir" ]; then
      echo "ERROR: missing required localization directory: $required_dir" >&2
      exit 1
    fi
  done
  for required_link in \
    "$TMP_APP/Contents/Resources/bin/pebble" \
    "$TMP_APP/Contents/Resources/bin/bot-hub"; do
    if [ ! -L "$required_link" ]; then
      echo "ERROR: expected symlink in bundle Resources/bin: $required_link" >&2
      exit 1
    fi
    if [ ! -x "$required_link" ]; then
      echo "ERROR: broken or non-executable symlink: $required_link -> $(readlink "$required_link")" >&2
      exit 1
    fi
  done
  for required_exec in \
    "$TMP_APP/Contents/MacOS/bot-hub-desktop"; do
    if [ ! -x "$required_exec" ]; then
      echo "ERROR: missing or non-executable bundle binary: $required_exec" >&2
      exit 1
    fi
  done
  for legacy_bin in \
    "$TMP_APP/Contents/Resources/bin/agent-desktop" \
    "$TMP_APP/Contents/Resources/bin/agent-browser"; do
    if [ -e "$legacy_bin" ]; then
      echo "ERROR: unexpected legacy helper bundled in Resources/bin (native pebble gui/browser are built-in): $legacy_bin" >&2
      exit 1
    fi
  done
  plutil -lint "$TMP_APP/Contents/Info.plist"
  echo "==> [bundle] Verifying bundled pebble symlink CLI passthrough"
  "$TMP_APP/Contents/Resources/bin/pebble" version
  echo "==> [bundle] Verifying code signature"
  codesign --verify --deep --strict "$TMP_APP"
fi
echo "==> Wails verification passed"
