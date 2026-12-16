#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
MODE="archive"; EXPORT_OPTIONS=""
while [ $# -gt 0 ]; do
  case "$1" in
    --export)
      MODE="export"
      shift
      ;;
    --upload)
      MODE="upload"
      shift
      ;;
    --export-options)
      EXPORT_OPTIONS="${2:-}"
      shift 2
      ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/release/archive-ios.sh [--export | --upload] [--export-options <ExportOptions.plist>]

Creates a signed Release .xcarchive for iOS/iPadOS (never publishes unsigned IPA to GitHub Releases).
Requires apps/apple/Config/Signing.local.xcconfig with DEVELOPMENT_TEAM and APP_BUNDLE_ID configured.
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done
LOCAL_XCCONFIG="$ROOT/apps/apple/Config/Signing.local.xcconfig"
if [ ! -f "$LOCAL_XCCONFIG" ]; then
  echo "ERROR: $LOCAL_XCCONFIG not found; copy Signing.local.xcconfig.example and fill DEVELOPMENT_TEAM & APP_BUNDLE_ID" >&2
  exit 1
fi
TEAM_ID="$(awk -F= '/^[[:space:]]*DEVELOPMENT_TEAM[[:space:]]*=/{gsub(/^[[:space:]]+|[[:space:]]+$/, "", $2); print $2}' "$LOCAL_XCCONFIG" | tail -n 1)"
BUNDLE_ID="$(awk -F= '/^[[:space:]]*APP_BUNDLE_ID[[:space:]]*=/{gsub(/^[[:space:]]+|[[:space:]]+$/, "", $2); print $2}' "$LOCAL_XCCONFIG" | tail -n 1)"
if [ -z "$TEAM_ID" ] || [ -z "$BUNDLE_ID" ] || [ "$BUNDLE_ID" = "local.pebble.mobile" ]; then
  echo "ERROR: set a real DEVELOPMENT_TEAM and non-placeholder APP_BUNDLE_ID in $LOCAL_XCCONFIG" >&2
  exit 1
fi
VERSION="$(python3 scripts/version.py show --field version)"
OUT_DIR="$ROOT/build/release"; ARCHIVE_PATH="$OUT_DIR/Pebble-iOS-${VERSION}.xcarchive"; EXPORT_DIR="$OUT_DIR/Pebble-iOS-${VERSION}-export"
mkdir -p "$OUT_DIR"
make ios-tunnel
GIT_COMMIT="$(git rev-parse --short=8 HEAD 2>/dev/null || true)"
XCODE_SHARED_CACHE="${XCODE_SHARED_CACHE_DIR:-$HOME/Library/Caches/Pebble}"; CAS_PATH="${XCODE_CAS_PATH:-$XCODE_SHARED_CACHE/CompilationCache.noindex}"; XCODE_JOBS="${PEBBLE_XCODE_JOBS:-6}"; CAS_LIMIT_MB="${PEBBLE_CAS_LIMIT_MB:-2048}"
mkdir -p "$XCODE_SHARED_CACHE" "$XCODE_SHARED_CACHE/ModuleCache.noindex"
AUTH_ARGS=()
if [ -n "${APPLE_ASC_KEY_PATH:-}" ] && [ -n "${APPLE_ASC_KEY_ID:-}" ] && [ -n "${APPLE_ASC_ISSUER_ID:-}" ]; then
  AUTH_ARGS=(
    -allowProvisioningUpdates
    -authenticationKeyPath "$APPLE_ASC_KEY_PATH"
    -authenticationKeyID "$APPLE_ASC_KEY_ID"
    -authenticationKeyIssuerID "$APPLE_ASC_ISSUER_ID"
  )
fi
rm -rf "$ARCHIVE_PATH"
nice -n 10 xcodebuild -jobs "$XCODE_JOBS" archive \
  -project "$ROOT/apps/apple/Pebble.xcodeproj" \
  -scheme Pebble \
  -configuration Release \
  -destination 'generic/platform=iOS' \
  -archivePath "$ARCHIVE_PATH" \
  PEBBLE_GIT_COMMIT="$GIT_COMMIT" \
  COMPILER_INDEX_STORE_ENABLE=NO \
  COMPILATION_CACHE_ENABLE_CACHING=YES \
  COMPILATION_CACHE_CAS_PATH="$CAS_PATH" \
  COMPILATION_CACHE_LIMIT_SIZE="$CAS_LIMIT_MB" \
  CLANG_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
  SDK_STAT_CACHE_DIR="$XCODE_SHARED_CACHE" \
  MODULE_CACHE_DIR="$XCODE_SHARED_CACHE/ModuleCache.noindex" \
  ${AUTH_ARGS[@]+"${AUTH_ARGS[@]}"}
echo "Created $ARCHIVE_PATH"
if [ "$MODE" = "archive" ]; then
  echo "Open $ARCHIVE_PATH in Xcode Organizer to distribute to TestFlight / App Store."
  exit 0
fi
TMP_DIR=""
cleanup() {
  if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
}
trap cleanup EXIT
if [ -z "$EXPORT_OPTIONS" ]; then
  TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/pebble-ios-export.XXXXXX")"
  chmod 700 "$TMP_DIR"
  TMP_PLIST="$TMP_DIR/ExportOptions.plist"; DEST_VAL="export"
  if [ "$MODE" = "upload" ]; then
    DEST_VAL="upload"
  fi
  cat > "$TMP_PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>method</key>
  <string>app-store-connect</string>
  <key>destination</key>
  <string>${DEST_VAL}</string>
  <key>signingStyle</key>
  <string>automatic</string>
  <key>teamID</key>
  <string>${TEAM_ID}</string>
</dict>
</plist>
EOF
  EXPORT_OPTIONS="$TMP_PLIST"
fi
rm -rf "$EXPORT_DIR"
xcodebuild -exportArchive \
  -archivePath "$ARCHIVE_PATH" \
  -exportPath "$EXPORT_DIR" \
  -exportOptionsPlist "$EXPORT_OPTIONS" \
  ${AUTH_ARGS[@]+"${AUTH_ARGS[@]}"}
echo "Completed iOS $MODE in $EXPORT_DIR"
