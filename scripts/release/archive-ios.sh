#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

MODE="archive"
EXPORT_OPTIONS=""
SKIP_TUNNEL=0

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
    --skip-tunnel)
      SKIP_TUNNEL=1
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/release/archive-ios.sh [--export | --upload] [--export-options <ExportOptions.plist>] [--skip-tunnel]

Creates a signed Release .xcarchive for iOS/iPadOS and optionally exports or uploads it to TestFlight / App Store Connect.
Reads DEVELOPMENT_TEAM and APP_BUNDLE_ID from PEBBLE_DEVELOPMENT_TEAM / PEBBLE_APP_BUNDLE_ID env vars or apps/apple/Config/Signing.local.xcconfig.
For headless CI TestFlight uploads, set APPLE_ASC_KEY_PATH, APPLE_ASC_KEY_ID, and APPLE_ASC_ISSUER_ID.
For unsigned GitHub Releases IPAs, use scripts/release/package-ios.sh instead.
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
TEAM_ID="${PEBBLE_DEVELOPMENT_TEAM:-}"
BUNDLE_ID="${PEBBLE_APP_BUNDLE_ID:-}"

if [ -f "$LOCAL_XCCONFIG" ]; then
  if [ -z "$TEAM_ID" ]; then
    TEAM_ID="$(awk -F= '/^[[:space:]]*DEVELOPMENT_TEAM[[:space:]]*=/{gsub(/^[[:space:]]+|[[:space:]]+$/, "", $2); print $2}' "$LOCAL_XCCONFIG" | tail -n 1)"
  fi
  if [ -z "$BUNDLE_ID" ]; then
    BUNDLE_ID="$(awk -F= '/^[[:space:]]*APP_BUNDLE_ID[[:space:]]*=/{gsub(/^[[:space:]]+|[[:space:]]+$/, "", $2); print $2}' "$LOCAL_XCCONFIG" | tail -n 1)"
  fi
fi

if [ -z "$TEAM_ID" ] || [ -z "$BUNDLE_ID" ] || [ "$BUNDLE_ID" = "local.pebble.mobile" ]; then
  echo "ERROR: set a real DEVELOPMENT_TEAM and non-placeholder APP_BUNDLE_ID via PEBBLE_DEVELOPMENT_TEAM/PEBBLE_APP_BUNDLE_ID or $LOCAL_XCCONFIG" >&2
  exit 1
fi

AUTH_ARGS=(-allowProvisioningUpdates)
if [ -n "${APPLE_ASC_KEY_PATH:-}" ] || [ -n "${APPLE_ASC_KEY_ID:-}" ] || [ -n "${APPLE_ASC_ISSUER_ID:-}" ]; then
  if [ -z "${APPLE_ASC_KEY_PATH:-}" ] || [ -z "${APPLE_ASC_KEY_ID:-}" ] || [ -z "${APPLE_ASC_ISSUER_ID:-}" ]; then
    echo "ERROR: APPLE_ASC_KEY_PATH, APPLE_ASC_KEY_ID, and APPLE_ASC_ISSUER_ID must all be set together" >&2
    exit 1
  fi
  if [ ! -f "$APPLE_ASC_KEY_PATH" ]; then
    echo "ERROR: App Store Connect API key not found at $APPLE_ASC_KEY_PATH" >&2
    exit 1
  fi
  AUTH_ARGS+=(
    -authenticationKeyPath "$APPLE_ASC_KEY_PATH"
    -authenticationKeyID "$APPLE_ASC_KEY_ID"
    -authenticationKeyIssuerID "$APPLE_ASC_ISSUER_ID"
  )
fi

VERSION="$(python3 scripts/version.py show --field version)"
OUT_DIR="$ROOT/build/release"
ARCHIVE_PATH="$OUT_DIR/Pebble-iOS-${VERSION}.xcarchive"
EXPORT_DIR="$OUT_DIR/Pebble-iOS-${VERSION}-export"
mkdir -p "$OUT_DIR"

if [ "$SKIP_TUNNEL" != "1" ]; then
  IOS_UNIVERSAL_SIM="${IOS_UNIVERSAL_SIM:-0}" make ios-tunnel
fi

GIT_COMMIT="$(git rev-parse --short=8 HEAD 2>/dev/null || true)"
XCODE_SHARED_CACHE="${XCODE_SHARED_CACHE_DIR:-$HOME/Library/Caches/Pebble}"
CAS_PATH="${XCODE_CAS_PATH:-$XCODE_SHARED_CACHE/CompilationCache.noindex}"
XCODE_JOBS="${PEBBLE_XCODE_JOBS:-6}"
CAS_LIMIT_MB="${PEBBLE_CAS_LIMIT_MB:-2048}"
CAS_LIMIT_BYTES=$(( CAS_LIMIT_MB * 1024 * 1024 ))
mkdir -p "$XCODE_SHARED_CACHE" "$XCODE_SHARED_CACHE/ModuleCache.noindex"

rm -rf "$ARCHIVE_PATH"
nice -n 10 xcodebuild -jobs "$XCODE_JOBS" archive \
  -project "$ROOT/apps/apple/Pebble.xcodeproj" \
  -scheme Pebble \
  -configuration Release \
  -destination 'generic/platform=iOS' \
  -archivePath "$ARCHIVE_PATH" \
  ${AUTH_ARGS[@]+"${AUTH_ARGS[@]}"} \
  DEVELOPMENT_TEAM="$TEAM_ID" \
  APP_BUNDLE_ID="$BUNDLE_ID" \
  APP_GROUP_ID="group.$BUNDLE_ID" \
  PEBBLE_GIT_COMMIT="$GIT_COMMIT" \
  COMPILER_INDEX_STORE_ENABLE=NO \
  COMPILATION_CACHE_ENABLE_CACHING=YES \
  COMPILATION_CACHE_CAS_PATH="$CAS_PATH" \
  COMPILATION_CACHE_LIMIT_SIZE="$CAS_LIMIT_BYTES" \
  CLANG_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
  SDK_STAT_CACHE_DIR="$XCODE_SHARED_CACHE" \
  MODULE_CACHE_DIR="$XCODE_SHARED_CACHE/ModuleCache.noindex"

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
  TMP_PLIST="$TMP_DIR/ExportOptions.plist"
  DEST_VAL="export"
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
