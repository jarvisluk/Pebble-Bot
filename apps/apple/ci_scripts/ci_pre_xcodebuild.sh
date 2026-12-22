#!/bin/sh
set -euo pipefail

# Only run on build/archive/build-for-testing actions.
case "${CI_XCODEBUILD_ACTION:-build}" in
  build|archive|build-for-testing) ;;
  *)
    echo "Skipping pre-xcodebuild hook for action=${CI_XCODEBUILD_ACTION:-unknown}."
    exit 0
    ;;
esac

REPO_ROOT="${CI_PRIMARY_REPOSITORY_PATH:-$(cd "$(dirname "$0")/../../.." && pwd)}"
cd "$REPO_ROOT"

# Build Go tunnel XCFramework for iOS if not already present (gitignored in repo).
if [ "${CI_PRODUCT_PLATFORM:-}" = "iOS" ] && [ ! -d "$REPO_ROOT/build/mobile/ios/PebbleTunnel.xcframework" ]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "Installing Go via Homebrew for PebbleTunnel.xcframework..."
    HOMEBREW_NO_AUTO_UPDATE=1 brew install go
  fi
  if [ -n "${PEBBLE_KIT_TOKEN:-}" ]; then
    export GOPRIVATE="github.com/jarvisluk/pebble-kit"
    git config --global "url.https://x-access-token:${PEBBLE_KIT_TOKEN}@github.com/.insteadOf" "https://github.com/"
  fi
  echo "Building PebbleTunnel.xcframework ($(go version))..."
  IOS_UNIVERSAL_SIM=0 make ios-tunnel
fi
