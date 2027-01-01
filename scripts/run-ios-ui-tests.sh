#!/usr/bin/env bash
# Runs real iOS Simulator XCUITest UI interaction tests (PebbleUITests) against the
# Pebble iOS app using its embedded loopback StubHubServer (never touches port 3789).
#
# Usage:
#   ./scripts/run-ios-ui-tests.sh
#   ./scripts/run-ios-ui-tests.sh --suite perf --assert-mode baseline
#   ./scripts/run-ios-ui-tests.sh --suite keyboard
#   ./scripts/run-ios-ui-tests.sh --only-testing PebbleUITests/PebbleChatKeyboardUITests/testTapBlankSpaceDismissesKeyboardAndThreadSettlesDuringLiveTurn
#   ./scripts/run-ios-ui-tests.sh --device "iPad Pro 11-inch (M5)" --result-bundle /tmp/pebble-ui.xcresult
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$ROOT"

DEVICE_NAME="${PEBBLE_IOS_SIM_NAME:-iPhone Air}"
UDID="${PEBBLE_IOS_SIM_UDID:-}"
ONLY_TESTING=""
SUITE="all"
ASSERT_MODE="${PEBBLE_PERF_ASSERT_MODE:-baseline}"
RESULT_BUNDLE=""
KEEP_SIM=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --device) DEVICE_NAME="${2:?missing value for --device}"; shift 2 ;;
    --udid) UDID="${2:?missing value for --udid}"; shift 2 ;;
    --only-testing) ONLY_TESTING="${2:?missing value for --only-testing}"; shift 2 ;;
    --suite) SUITE="${2:?missing value for --suite}"; shift 2 ;;
    --assert-mode) ASSERT_MODE="${2:?missing value for --assert-mode}"; shift 2 ;;
    --result-bundle) RESULT_BUNDLE="${2:?missing value for --result-bundle}"; shift 2 ;;
    --keep-sim) KEEP_SIM=1; shift ;;
    -h|--help)
      sed -n '2,11p' "$0"
      exit 0
      ;;
    *)
      echo "[ios-ui-tests] ERROR: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

if [ "$(uname -s)" != "Darwin" ]; then
  echo "[ios-ui-tests] ERROR: iOS Simulator XCUITests require macOS" >&2
  exit 1
fi

# Ensure PebbleTunnel.xcframework exists for the simulator architecture.
if [ ! -f "build/mobile/ios/PebbleTunnel.xcframework/Info.plist" ]; then
  IOS_UNIVERSAL_SIM="${IOS_UNIVERSAL_SIM:-0}" "$ROOT/scripts/build-tunnel-ios.sh"
fi

# Resolve target simulator UDID and whether it was already booted.
RESOLVED_INFO="$(python3 - "$DEVICE_NAME" "$UDID" <<'PYEOF'
import json, subprocess, sys

preferred_name = sys.argv[1].strip()
explicit_udid = sys.argv[2].strip()
raw = subprocess.check_output(["xcrun", "simctl", "list", "devices", "available", "--json"], text=True)
data = json.loads(raw)

devices = []
for runtime, items in (data.get("devices") or {}).items():
    if "iOS" not in runtime:
        continue
    for d in items:
        if not d.get("isAvailable", True):
            continue
        d["_runtime"] = runtime
        devices.append(d)

def pick():
    if explicit_udid:
        for d in devices:
            if d.get("udid") == explicit_udid:
                return d
        return None
    # Prefer exact match on requested device name (booted first)
    exact = [d for d in devices if d.get("name") == preferred_name]
    if exact:
        exact.sort(key=lambda d: (0 if d.get("state") == "Booted" else 1, d["_runtime"]), reverse=False)
        booted = [d for d in exact if d.get("state") == "Booted"]
        return booted[0] if booted else exact[-1]
    # Fallback: match family (iPad vs iPhone)
    want_ipad = "ipad" in preferred_name.lower()
    fam = [d for d in devices if ("ipad" in d.get("name", "").lower()) == want_ipad]
    if fam:
        booted = [d for d in fam if d.get("state") == "Booted"]
        return booted[0] if booted else fam[-1]
    return devices[-1] if devices else None

chosen = pick()
if not chosen:
    sys.exit("ERROR: no available iOS Simulator found")
print(f"{chosen['udid']}|{chosen['name']}|{chosen.get('state', 'Shutdown')}")
PYEOF
)"

IFS='|' read -r SIM_UDID SIM_NAME SIM_PREV_STATE <<< "$RESOLVED_INFO"
BOOTED_BY_US=0

cleanup() {
  if [ "$BOOTED_BY_US" = "1" ] && [ "$KEEP_SIM" != "1" ]; then
    echo "[ios-ui-tests] Shutting down simulator booted by this run: $SIM_NAME ($SIM_UDID)"
    xcrun simctl shutdown "$SIM_UDID" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

# Disable Simulator hardware keyboard auto-connect so the iOS software keyboard appears
# reliably when tapping the chat composer during UI interaction tests.
defaults write com.apple.iphonesimulator ConnectHardwareKeyboard -bool false 2>/dev/null || true

if [ "$SIM_PREV_STATE" != "Booted" ]; then
  echo "[ios-ui-tests] Booting simulator: $SIM_NAME ($SIM_UDID)"
  xcrun simctl boot "$SIM_UDID" >/dev/null 2>&1 || true
  xcrun simctl bootstatus "$SIM_UDID" -b
  sleep 3
  BOOTED_BY_US=1
else
  echo "[ios-ui-tests] Reusing already-booted simulator: $SIM_NAME ($SIM_UDID)"
fi

# Ensure software keyboard is enabled inside the booted simulator.
xcrun simctl spawn "$SIM_UDID" defaults write com.apple.Preferences AutomaticMinimizationEnabled -bool false 2>/dev/null || true
# Dismiss any leftover software keyboard suppression flag in simulator preferences.
defaults write com.apple.iphonesimulator ConnectHardwareKeyboard -bool false 2>/dev/null || true
# Terminate any stale SpringBoard-restored instance so XCUIApplication.launchEnvironment always applies cleanly.
xcrun simctl terminate "$SIM_UDID" local.pebble.mobile >/dev/null 2>&1 || true

XCODE_SHARED_CACHE="${XCODE_SHARED_CACHE_DIR:-$HOME/Library/Caches/Pebble}"
SPM_CACHE_PATH="${XCODE_SPM_CACHE_DIR:-$XCODE_SHARED_CACHE/SourcePackages}"
CAS_PATH="${XCODE_CAS_PATH:-$XCODE_SHARED_CACHE/CompilationCache.noindex}"
CAS_LIMIT_MB="${PEBBLE_CAS_LIMIT_MB:-2048}"
CAS_LIMIT_BYTES=$(( CAS_LIMIT_MB * 1024 * 1024 ))
ARCH="$(uname -m)"
NCPU="$(sysctl -n hw.ncpu 2>/dev/null || echo 8)"
MEM_BYTES="$(sysctl -n hw.memsize 2>/dev/null || echo 0)"
MEM_GIB="$(( MEM_BYTES / 1073741824 ))"
XCODE_JOBS="${PEBBLE_XCODE_JOBS:-}"
if [ -z "$XCODE_JOBS" ]; then
  XCODE_JOBS=$(( NCPU / 2 ))
  if [ "$XCODE_JOBS" -lt 1 ]; then XCODE_JOBS=1; fi
  if [ "$MEM_GIB" -gt 0 ] && [ "$MEM_GIB" -le 16 ]; then
    if [ "$XCODE_JOBS" -gt 4 ]; then XCODE_JOBS=4; fi
  elif [ "$XCODE_JOBS" -gt 6 ]; then
    XCODE_JOBS=6
  fi
fi
GIT_COMMIT="${GIT_COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
DERIVED_DATA="${PEBBLE_IOS_UI_TESTS_DERIVED_DATA:-build/apple-ios-ui-tests}"

mkdir -p "$XCODE_SHARED_CACHE" "$XCODE_SHARED_CACHE/ModuleCache.noindex" "$SPM_CACHE_PATH"

xcode_args=(
  -jobs "$XCODE_JOBS"
  -project apps/apple/Pebble.xcodeproj
  -scheme Pebble
  -configuration Debug
  -derivedDataPath "$DERIVED_DATA"
  -clonedSourcePackagesDirPath "$SPM_CACHE_PATH"
  -destination "platform=iOS Simulator,id=$SIM_UDID"
  ARCHS="$ARCH"
  ONLY_ACTIVE_ARCH=YES
  PEBBLE_GIT_COMMIT="$GIT_COMMIT"
  ENABLE_PREVIEWS=NO
  DEBUG_INFORMATION_FORMAT=dwarf
  COMPILER_INDEX_STORE_ENABLE=NO
  SWIFT_COMPILATION_MODE=incremental
  SWIFT_EMIT_LOC_STRINGS=NO
  SWIFT_ENABLE_BATCH_MODE=NO
  COMPILATION_CACHE_ENABLE_CACHING=YES
  COMPILATION_CACHE_CAS_PATH="$CAS_PATH"
  COMPILATION_CACHE_LIMIT_SIZE="$CAS_LIMIT_BYTES"
  SDK_STAT_CACHE_DIR="$XCODE_SHARED_CACHE"
  MODULE_CACHE_DIR="$XCODE_SHARED_CACHE/ModuleCache.noindex"
  CODE_SIGN_IDENTITY=-
  CODE_SIGNING_REQUIRED=NO
  CODE_SIGNING_ALLOWED=NO
)

if [ "$MEM_GIB" -gt 0 ] && [ "$MEM_GIB" -le 16 ]; then
  xcode_args+=(-parallel-testing-enabled NO)
fi

if [ -n "$ONLY_TESTING" ]; then
  xcode_args+=(-only-testing:"$ONLY_TESTING")
else
  case "$SUITE" in
    all) xcode_args+=(-only-testing:PebbleUITests) ;;
    keyboard) xcode_args+=(-only-testing:PebbleUITests/PebbleChatKeyboardUITests) ;;
    perf) xcode_args+=(-only-testing:PebbleUITests/PebbleAnimationHitchUITests) ;;
    *)
      echo "[ios-ui-tests] ERROR: unknown --suite '$SUITE' (expected: all|keyboard|perf)" >&2
      exit 2
      ;;
  esac
fi

if [ -n "$RESULT_BUNDLE" ]; then
  rm -rf "$RESULT_BUNDLE"
  xcode_args+=(-resultBundlePath "$RESULT_BUNDLE")
fi

echo "[ios-ui-tests] Running PebbleUITests (suite=$SUITE, assert_mode=$ASSERT_MODE) on $SIM_NAME ($SIM_UDID)..."
"$ROOT/scripts/heavy-slot.sh" --label ios-ui-tests -- env TEST_RUNNER_PEBBLE_PERF_ASSERT_MODE="$ASSERT_MODE" nice -n 10 xcodebuild "${xcode_args[@]}" test
