#!/bin/sh
set -euo pipefail

# In Xcode Cloud, generate the gitignored Signing.local.xcconfig so Archive/Export
# uses the App Store Connect bundle identifier instead of local.pebble.mobile.
if [ "${CI_XCODE_CLOUD:-}" = "TRUE" ]; then
  REPO_ROOT="${CI_PRIMARY_REPOSITORY_PATH:-$(cd "$(dirname "$0")/../../.." && pwd)}"
  LOCAL_XCCONFIG="$REPO_ROOT/apps/apple/Config/Signing.local.xcconfig"
  if [ ! -f "$LOCAL_XCCONFIG" ]; then
    cat << 'XCEOF' > "$LOCAL_XCCONFIG"
DEVELOPMENT_TEAM = 9SK9K2BH23
APP_BUNDLE_ID = com.jarvislu.pebble
APP_GROUP_ID = group.$(APP_BUNDLE_ID)
XCEOF
    echo "Generated $LOCAL_XCCONFIG for Xcode Cloud signing."
  fi
fi
