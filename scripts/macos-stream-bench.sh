#!/usr/bin/env bash
# Compiles and executes the real macOS SwiftUI + AppKit streaming rendering backtest
# (apps/apple/Bench/MacStreamBench.swift) directly against the production apps/apple/Pebble/ sources.
#
# Usage:
#   ./scripts/macos-stream-bench.sh --out /tmp/bench-before --theme dark --label before-fix
#
# Options:
#   --out <dir>        Output directory for PNG screenshots, report.json, report.txt
#   --theme <t>        dark | light (default: dark)
#   --lang <l>         zh-CN | en (default: zh-CN)
#   --label <name>     Label written into report (default: run)
#   --chunk-ms <n>     Simulated token chunk interval in ms (default: 28)
#   --opt <flag>       Swift optimization level: -Onone | -O (default: -O)
#   --rebuild          Force recompilation even if cached binary matches sources
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$ROOT"

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "[macos-stream-bench] ERROR: must be run on macOS" >&2
  exit 1
fi

OUT_DIR="/tmp/pebble-macos-stream-bench"
THEME="dark"
LANG_PREF="zh-CN"
LABEL="run"
CHUNK_MS="28"
SWIFT_OPT="-O"
FORCE_REBUILD="0"
EXTRA_ARGS=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --out) OUT_DIR="$2"; shift 2 ;;
    --theme) THEME="$2"; shift 2 ;;
    --lang) LANG_PREF="$2"; shift 2 ;;
    --label) LABEL="$2"; shift 2 ;;
    --chunk-ms) CHUNK_MS="$2"; shift 2 ;;
    --opt) SWIFT_OPT="$2"; shift 2 ;;
    --rebuild) FORCE_REBUILD="1"; shift ;;
    *) EXTRA_ARGS+=("$1"); shift ;;
  esac
done

BUILD_DIR="${PEBBLE_STREAM_BENCH_BUILD_DIR:-/tmp/pebble-stream-bench-build}"
APP_BUNDLE="$BUILD_DIR/PebbleStreamBench.app"
BIN_PATH="$APP_BUNDLE/Contents/MacOS/PebbleStreamBench"
RES_DIR="$APP_BUNDLE/Contents/Resources"
STAMP_FILE="$BUILD_DIR/sources.sha256"

mkdir -p "$BUILD_DIR" "$OUT_DIR"

# Compute source fingerprint so repeated runs with unchanged sources skip recompile
CUR_HASH="$(
  {
    printf '%s\n' "$SWIFT_OPT"
    find apps/apple/Pebble apps/apple/Bench apps/apple/Shared/PebbleBotNotificationAvatar.swift \
      -type f \( -name '*.swift' -o -name '*.json' \) \
      | LC_ALL=C sort \
      | xargs shasum -a 256
  } | shasum -a 256 | awk '{print $1}'
)"

NEED_BUILD=1
if [[ "$FORCE_REBUILD" != "1" && -x "$BIN_PATH" && -f "$STAMP_FILE" ]]; then
  if [[ "$(cat "$STAMP_FILE")" == "$CUR_HASH" ]]; then
    NEED_BUILD=0
  fi
fi

if [[ "$NEED_BUILD" == "1" ]]; then
  echo "[macos-stream-bench] Compiling PebbleStreamBench.app ($SWIFT_OPT)..."
  GEN_DIR="$BUILD_DIR/gen"
  rm -rf "$GEN_DIR" "$APP_BUNDLE"
  mkdir -p "$GEN_DIR" "$APP_BUNDLE/Contents/MacOS" "$RES_DIR"

  # Strip @main from PebbleApp.swift into a temporary copy so MacStreamBenchMain owns @main
  python3 - apps/apple/Pebble/PebbleApp.swift "$GEN_DIR/PebbleAppNoMain.swift" << 'PYEOF'
import sys
src, dst = sys.argv[1], sys.argv[2]
with open(src, "r", encoding="utf-8") as f:
    text = f.read()
lines = text.splitlines(keepends=True)
out = []
replaced = False
for line in lines:
    if not replaced and line.strip() == "@main":
        out.append("// @main stripped by macos-stream-bench\n")
        replaced = True
    else:
        out.append(line)
if not replaced:
    sys.exit("[macos-stream-bench] ERROR: @main not found in PebbleApp.swift")
with open(dst, "w", encoding="utf-8") as f:
    f.writelines(out)
PYEOF

  SOURCES=()
  while IFS= read -r f; do
    if [[ "$f" == "apps/apple/Pebble/PebbleApp.swift" ]]; then
      SOURCES+=("$GEN_DIR/PebbleAppNoMain.swift")
    else
      SOURCES+=("$f")
    fi
  done < <(find apps/apple/Pebble -type f -name '*.swift' | LC_ALL=C sort)

  SOURCES+=("apps/apple/Shared/PebbleBotNotificationAvatar.swift")
  SOURCES+=("apps/apple/Bench/MacStreamBench.swift")

  SDK_PATH="$(xcrun --sdk macosx --show-sdk-path)"
  ARCH="$(uname -m)"
  TARGET="${ARCH}-apple-macosx15.0"

  t0="$(python3 -c 'import time; print(time.time())')"
  swiftc \
    -sdk "$SDK_PATH" \
    -target "$TARGET" \
    "$SWIFT_OPT" \
    -parse-as-library \
    -module-name PebbleStreamBench \
    -j "${PEBBLE_SWIFT_JOBS:-6}" \
    -o "$BIN_PATH" \
    "${SOURCES[@]}"
  t1="$(python3 -c 'import time; print(time.time())')"
  python3 -c "print(f'[macos-stream-bench] Compiled in {${t1} - ${t0}:.1f}s')"

  # Copy string & bench scenario resources + minimal Info.plist so Bundle.main works identically to PebbleMac
  cp apps/apple/Pebble/strings-zh.json "$RES_DIR/"
  cp apps/apple/Pebble/strings-en.json "$RES_DIR/"
  cp apps/apple/Bench/stream_scenario_zh.json "$RES_DIR/"
  cat > "$APP_BUNDLE/Contents/Info.plist" << 'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>PebbleStreamBench</string>
  <key>CFBundleIdentifier</key><string>local.pebble.macos.streambench</string>
  <key>CFBundleName</key><string>PebbleStreamBench</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
  printf '%s' "$CUR_HASH" > "$STAMP_FILE"
fi

echo "[macos-stream-bench] Running backtest -> $OUT_DIR (theme=$THEME, label=$LABEL)..."
"$BIN_PATH" \
  --out "$OUT_DIR" \
  --theme "$THEME" \
  --lang "$LANG_PREF" \
  --label "$LABEL" \
  --chunk-ms "$CHUNK_MS" \
  "${EXTRA_ARGS[@]+"${EXTRA_ARGS[@]}"}"
