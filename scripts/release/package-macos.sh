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

UNIVERSAL="${UNIVERSAL:-0}"
if [ "$UNIVERSAL" = "1" ]; then
  echo "ERROR: UNIVERSAL=1 is unsupported because the Go sidecar and bundled helper binaries are single-arch; build per-architecture macOS packages instead" >&2
  exit 1
fi
VERIFY_HELPER_VERSIONS="${VERIFY_HELPER_VERSIONS:-1}"
make app APP_CONFIG=Release UNIVERSAL="$UNIVERSAL" VERIFY_HELPER_VERSIONS="$VERIFY_HELPER_VERSIONS"

ARCH_LABEL="$(uname -m)"

ZIP_PATH="$OUT_DIR/Pebble_${VERSION}_macos_${ARCH_LABEL}.zip"
DMG_PATH="$OUT_DIR/Pebble_${VERSION}_macos_${ARCH_LABEL}.dmg"

rm -f "$ZIP_PATH" "$DMG_PATH"

STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
if [ -x "$ROOT/scripts/build-cache.py" ]; then
  python3 "$ROOT/scripts/build-cache.py" clone "$ROOT/bin/Pebble.app" "$STAGE/Pebble.app"
else
  cp -cR "$ROOT/bin/Pebble.app" "$STAGE/Pebble.app" 2>/dev/null || cp -R "$ROOT/bin/Pebble.app" "$STAGE/Pebble.app"
fi
ln -s /Applications "$STAGE/Applications"

ditto -c -k --sequesterRsrc --keepParent "$ROOT/bin/Pebble.app" "$ZIP_PATH" &
zip_pid=$!
hdiutil create -volname "Pebble" -srcfolder "$STAGE" -ov -format UDZO "$DMG_PATH" >/dev/null &
dmg_pid=$!
wait "$zip_pid"
wait "$dmg_pid"

SIGN_AUTH="$(codesign -dvv "$ROOT/bin/Pebble.app" 2>&1 | grep '^Authority=' | head -n 1 || true)"
IS_DEV_ID=0
if printf '%s' "$SIGN_AUTH" | grep -q "Developer ID Application"; then
  IS_DEV_ID=1
fi

has_notary_key_creds=0
if [ -n "${APPLE_NOTARY_KEY_PATH:-}" ] && [ -n "${APPLE_NOTARY_KEY_ID:-}" ] && [ -n "${APPLE_NOTARY_ISSUER_ID:-}" ]; then
  has_notary_key_creds=1
fi
has_notary_apple_id_creds=0
if [ -n "${APPLE_NOTARY_APPLE_ID:-}" ] && [ -n "${APPLE_NOTARY_TEAM_ID:-}" ] && [ -n "${APPLE_NOTARY_PASSWORD:-}" ]; then
  has_notary_apple_id_creds=1
fi

if [ "$IS_DEV_ID" = "1" ]; then
  if [ "$has_notary_key_creds" = "1" ] || [ "$has_notary_apple_id_creds" = "1" ]; then
    if [ "$has_notary_key_creds" = "1" ]; then
      xcrun notarytool submit "$DMG_PATH" \
        --key "$APPLE_NOTARY_KEY_PATH" \
        --key-id "$APPLE_NOTARY_KEY_ID" \
        --issuer "$APPLE_NOTARY_ISSUER_ID" \
        --wait
    else
      xcrun notarytool submit "$DMG_PATH" \
        --apple-id "$APPLE_NOTARY_APPLE_ID" \
        --team-id "$APPLE_NOTARY_TEAM_ID" \
        --password "$APPLE_NOTARY_PASSWORD" \
        --wait
    fi
    xcrun stapler staple "$DMG_PATH"
    xcrun stapler staple "$ROOT/bin/Pebble.app"
    rm -f "$ZIP_PATH"
    ditto -c -k --sequesterRsrc --keepParent "$ROOT/bin/Pebble.app" "$ZIP_PATH"
    echo "Notarized and stapled $DMG_PATH and $ZIP_PATH"
  elif [ "${REQUIRE_NOTARIZATION:-0}" = "1" ]; then
    echo "ERROR: REQUIRE_NOTARIZATION=1 but APPLE_NOTARY_* credentials were not configured" >&2
    exit 1
  else
    echo "note: Developer ID signed, but APPLE_NOTARY_* credentials not set; skipped notarization"
  fi
elif [ "${REQUIRE_DEV_ID_SIGNING:-0}" = "1" ]; then
  echo "ERROR: REQUIRE_DEV_ID_SIGNING=1 but $ROOT/bin/Pebble.app is not Developer ID signed (${SIGN_AUTH:-ad-hoc})" >&2
  exit 1
else
  echo "note: $ROOT/bin/Pebble.app is not Developer ID signed (${SIGN_AUTH:-ad-hoc}); skipped notarization"
fi

echo "Created $ZIP_PATH"
echo "Created $DMG_PATH"
