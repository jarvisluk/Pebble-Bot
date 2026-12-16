#!/usr/bin/env bash
set -euo pipefail

# Build pebble-core static libraries for iOS device + simulator and package
# them into build/mobile/ios/PebbleCore.xcframework with pebble_core.h.

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RUST_DIR="$ROOT/rust"
HEADER_SRC="$RUST_DIR/pebble-core/include/pebble_core.h"
OUT_BASE="$ROOT/build/mobile/ios"
XCFRAMEWORK_OUT="$OUT_BASE/PebbleCore.xcframework"
IOS_UNIVERSAL_SIM="${IOS_UNIVERSAL_SIM:-1}"
CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-$RUST_DIR/target-ios}"

export PATH="$HOME/.cargo/bin:$PATH"

if ! command -v cargo >/dev/null 2>&1; then
  echo "ERROR: cargo not found in PATH" >&2
  exit 1
fi
if ! command -v xcodebuild >/dev/null 2>&1; then
  echo "ERROR: xcodebuild not found (Xcode CLI tools required)" >&2
  exit 1
fi
if [ ! -f "$HEADER_SRC" ]; then
  echo "ERROR: missing C header at $HEADER_SRC" >&2
  exit 1
fi

TARGETS=("aarch64-apple-ios" "aarch64-apple-ios-sim")
if [ "$IOS_UNIVERSAL_SIM" = "1" ]; then
  TARGETS+=("x86_64-apple-ios")
fi

# Verify required Rust targets are installed.
if command -v rustup >/dev/null 2>&1; then
  INSTALLED="$(rustup target list --installed)"
  for target in "${TARGETS[@]}"; do
    if ! printf '%s\n' "$INSTALLED" | grep -qx "$target"; then
      echo "Installing missing Rust target: $target"
      rustup target add "$target"
    fi
  done
fi

# Size-optimized release settings for mobile footprint.
export CARGO_TARGET_DIR
export CARGO_PROFILE_RELEASE_OPT_LEVEL="${CARGO_PROFILE_RELEASE_OPT_LEVEL:-z}"
export CARGO_PROFILE_RELEASE_LTO="${CARGO_PROFILE_RELEASE_LTO:-true}"
export CARGO_PROFILE_RELEASE_CODEGEN_UNITS="${CARGO_PROFILE_RELEASE_CODEGEN_UNITS:-1}"
export CARGO_PROFILE_RELEASE_PANIC="${CARGO_PROFILE_RELEASE_PANIC:-abort}"
export CARGO_PROFILE_RELEASE_STRIP="${CARGO_PROFILE_RELEASE_STRIP:-symbols}"

for target in "${TARGETS[@]}"; do
  echo "Building pebble-core for $target (release)..."
  cargo build \
    --manifest-path "$RUST_DIR/Cargo.toml" \
    -p pebble-core \
    --release \
    --target "$target"
done

WORK="$(mktemp -d)"
cleanup() {
  rm -rf "$WORK"
}
trap cleanup EXIT

mkdir -p "$WORK/device/headers" "$WORK/sim/headers" "$OUT_BASE"

write_modulemap() {
  local hdr_dir="$1"
  cp "$HEADER_SRC" "$hdr_dir/pebble_core.h"
  cat > "$hdr_dir/module.modulemap" <<'EOF'
module PebbleCoreC {
  header "pebble_core.h"
  export *
}
EOF
}

cp "$CARGO_TARGET_DIR/aarch64-apple-ios/release/libpebble_core.a" "$WORK/device/libpebble_core.a"
write_modulemap "$WORK/device/headers"

if [ "$IOS_UNIVERSAL_SIM" = "1" ]; then
  lipo -create \
    "$CARGO_TARGET_DIR/aarch64-apple-ios-sim/release/libpebble_core.a" \
    "$CARGO_TARGET_DIR/x86_64-apple-ios/release/libpebble_core.a" \
    -output "$WORK/sim/libpebble_core.a"
else
  cp "$CARGO_TARGET_DIR/aarch64-apple-ios-sim/release/libpebble_core.a" "$WORK/sim/libpebble_core.a"
fi
write_modulemap "$WORK/sim/headers"

rm -rf "$XCFRAMEWORK_OUT"
xcodebuild -create-xcframework \
  -library "$WORK/device/libpebble_core.a" -headers "$WORK/device/headers" \
  -library "$WORK/sim/libpebble_core.a" -headers "$WORK/sim/headers" \
  -output "$XCFRAMEWORK_OUT"

echo "Built $XCFRAMEWORK_OUT"
ls -lh "$WORK/device/libpebble_core.a" "$WORK/sim/libpebble_core.a"
