#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

VERSION=""
OUT_DIR=""
SKIP_TUNNEL=0

while [ $# -gt 0 ]; do
  case "$1" in
    --version)
      VERSION="${2:-}"
      shift 2
      ;;
    --out-dir)
      OUT_DIR="${2:-}"
      shift 2
      ;;
    --skip-tunnel)
      SKIP_TUNNEL=1
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/release/package-ios.sh [--version <ver>] [--out-dir <dir>] [--skip-tunnel]

Builds an unsigned Release iOS/iPadOS .ipa (Pebble_<version>_ios_unsigned.ipa)
suitable for GitHub Releases and sideloading (AltStore / SideStore / TrollStore).
EOF
      exit 0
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

if [ "$SKIP_TUNNEL" != "1" ]; then
  IOS_UNIVERSAL_SIM="${IOS_UNIVERSAL_SIM:-0}" make ios-tunnel
fi

GIT_COMMIT="$(git rev-parse --short=8 HEAD 2>/dev/null || true)"
XCODE_SHARED_CACHE="${XCODE_SHARED_CACHE_DIR:-$HOME/Library/Caches/Pebble}"
CAS_PATH="${XCODE_CAS_PATH:-$XCODE_SHARED_CACHE/CompilationCache.noindex}"
XCODE_JOBS="${PEBBLE_XCODE_JOBS:-6}"
CAS_LIMIT_MB="${PEBBLE_CAS_LIMIT_MB:-2048}"
mkdir -p "$XCODE_SHARED_CACHE" "$XCODE_SHARED_CACHE/ModuleCache.noindex"

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/pebble-ios-ipa.XXXXXX")"
cleanup() {
  if [ -n "${WORK_DIR:-}" ] && [ -d "$WORK_DIR" ]; then
    rm -rf "$WORK_DIR"
  fi
}
trap cleanup EXIT

ARCHIVE_PATH="$WORK_DIR/Pebble-iOS-${VERSION}.xcarchive"
STAGE_DIR="$WORK_DIR/stage"
IPA_PATH="$OUT_DIR/Pebble_${VERSION}_ios_unsigned.ipa"

nice -n 10 xcodebuild -jobs "$XCODE_JOBS" archive \
  -project "$ROOT/apps/apple/Pebble.xcodeproj" \
  -scheme Pebble \
  -configuration Release \
  -destination 'generic/platform=iOS' \
  -archivePath "$ARCHIVE_PATH" \
  CODE_SIGNING_ALLOWED=NO \
  CODE_SIGNING_REQUIRED=NO \
  CODE_SIGN_IDENTITY="" \
  DEVELOPMENT_TEAM="" \
  PEBBLE_GIT_COMMIT="$GIT_COMMIT" \
  COMPILER_INDEX_STORE_ENABLE=NO \
  COMPILATION_CACHE_ENABLE_CACHING=YES \
  COMPILATION_CACHE_CAS_PATH="$CAS_PATH" \
  COMPILATION_CACHE_LIMIT_SIZE="$CAS_LIMIT_MB" \
  CLANG_OTHER_PREFIX_MAPPINGS="$ROOT=/^repo" \
  SDK_STAT_CACHE_DIR="$XCODE_SHARED_CACHE" \
  MODULE_CACHE_DIR="$XCODE_SHARED_CACHE/ModuleCache.noindex"

APP_SRC="$ARCHIVE_PATH/Products/Applications/Pebble.app"
if [ ! -d "$APP_SRC" ]; then
  echo "ERROR: expected iOS app bundle not found at $APP_SRC" >&2
  exit 1
fi

mkdir -p "$STAGE_DIR/Payload"
cp -cR "$APP_SRC" "$STAGE_DIR/Payload/Pebble.app" 2>/dev/null || cp -R "$APP_SRC" "$STAGE_DIR/Payload/Pebble.app"
find "$STAGE_DIR/Payload/Pebble.app" \( -name '_CodeSignature' -o -name 'embedded.mobileprovision' \) -exec rm -rf {} +

rm -f "$IPA_PATH"
(
  cd "$STAGE_DIR"
  COPYFILE_DISABLE=1 zip -qry "$IPA_PATH" Payload
)

if [ ! -s "$IPA_PATH" ]; then
  echo "ERROR: failed to create non-empty IPA at $IPA_PATH" >&2
  exit 1
fi

echo "Created $IPA_PATH"
