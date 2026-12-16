#!/usr/bin/env bash
set -euo pipefail

# Build pebble-core shared libraries (libpebble_core.so) for Android ABIs
# (arm64-v8a, x86_64) and sync them into apps/android/app/src/main/jniLibs.

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RUST_DIR="$ROOT/rust"
OUT_BASE="$ROOT/build/mobile/android/jniLibs"
NATIVE_LIBS="$ROOT/apps/android/app/src/main/jniLibs"
CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-$RUST_DIR/target-android}"
ANDROID_API_LEVEL="${ANDROID_API_LEVEL:-24}"
RAW_ABIS="${ANDROID_ABIS:-arm64-v8a,x86_64}"

export PATH="$HOME/.cargo/bin:$PATH"

if ! command -v cargo >/dev/null 2>&1; then
  echo "ERROR: cargo not found in PATH" >&2
  exit 1
fi

ABIS_NORM="$(printf '%s' "$RAW_ABIS" | tr ',' '\n' | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' | grep -v '^$' | sort -u | paste -sd, - || true)"
if [ -z "$ABIS_NORM" ]; then
  ABIS_NORM="arm64-v8a,x86_64"
fi

IFS=',' read -r -a ABIS <<< "$ABIS_NORM"
if [ "${#ABIS[@]}" -eq 0 ]; then
  ABIS=("arm64-v8a" "x86_64")
fi

for abi in "${ABIS[@]}"; do
  case "$abi" in
    arm64-v8a|x86_64) ;;
    *)
      echo "ERROR: unsupported Android ABI: $abi (supported: arm64-v8a, x86_64)" >&2
      exit 1
      ;;
  esac
done

ANDROID_SDK="${ANDROID_HOME:-}"
if [ -z "$ANDROID_SDK" ]; then
  if [ -d "/opt/homebrew/share/android-commandlinetools" ]; then
    ANDROID_SDK="/opt/homebrew/share/android-commandlinetools"
  elif [ -d "$HOME/Library/Android/sdk" ]; then
    ANDROID_SDK="$HOME/Library/Android/sdk"
  fi
fi

NDK="${ANDROID_NDK_HOME:-}"
if [ -z "$NDK" ] && [ -n "$ANDROID_SDK" ] && [ -d "$ANDROID_SDK/ndk" ]; then
  NDK="$(find "$ANDROID_SDK/ndk" -maxdepth 1 -mindepth 1 -type d | sort -V | tail -n 1)"
fi
if [ -z "$NDK" ] || [ ! -d "$NDK" ]; then
  echo "ERROR: ANDROID_NDK_HOME (or ANDROID_HOME/ndk) is not set" >&2
  exit 1
fi

HOST_OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
HOST_ARCH="$(uname -m)"
PREBUILT="$NDK/toolchains/llvm/prebuilt/${HOST_OS}-${HOST_ARCH}"
if [ ! -d "$PREBUILT" ]; then
  PREBUILT="$NDK/toolchains/llvm/prebuilt/${HOST_OS}-x86_64"
fi
if [ ! -d "$PREBUILT" ]; then
  echo "ERROR: NDK llvm prebuilt toolchain not found under $NDK" >&2
  exit 1
fi

# Size-optimized release settings for mobile footprint.
export CARGO_TARGET_DIR
export CARGO_PROFILE_RELEASE_OPT_LEVEL="${CARGO_PROFILE_RELEASE_OPT_LEVEL:-z}"
export CARGO_PROFILE_RELEASE_LTO="${CARGO_PROFILE_RELEASE_LTO:-true}"
export CARGO_PROFILE_RELEASE_CODEGEN_UNITS="${CARGO_PROFILE_RELEASE_CODEGEN_UNITS:-1}"
export CARGO_PROFILE_RELEASE_PANIC="${CARGO_PROFILE_RELEASE_PANIC:-abort}"
export CARGO_PROFILE_RELEASE_STRIP="${CARGO_PROFILE_RELEASE_STRIP:-symbols}"

build_abi() {
  local abi="$1" rust_target="$2" clang_triple="$3" cargo_env_target="$4"
  local linker="$PREBUILT/bin/${clang_triple}${ANDROID_API_LEVEL}-clang"
  local strip_bin="$PREBUILT/bin/llvm-strip"

  if [ ! -x "$linker" ]; then
    echo "ERROR: NDK linker not found at $linker" >&2
    exit 1
  fi

  if command -v rustup >/dev/null 2>&1; then
    if ! rustup target list --installed | grep -qx "$rust_target"; then
      echo "Installing missing Rust target: $rust_target"
      rustup target add "$rust_target"
    fi
  fi

  echo "Building pebble-core for Android $abi ($rust_target)..."
  env \
    "CARGO_TARGET_${cargo_env_target}_LINKER=$linker" \
    "CARGO_TARGET_${cargo_env_target}_RUSTFLAGS=-C link-arg=-Wl,-z,max-page-size=16384" \
    cargo build \
      --manifest-path "$RUST_DIR/Cargo.toml" \
      -p pebble-core \
      --features android-jni \
      --release \
      --target "$rust_target"

  local src_so="$CARGO_TARGET_DIR/$rust_target/release/libpebble_core.so"
  mkdir -p "$OUT_BASE/$abi" "$NATIVE_LIBS/$abi"
  cp "$src_so" "$OUT_BASE/$abi/libpebble_core.so"
  if [ -x "$strip_bin" ]; then
    "$strip_bin" --strip-unneeded "$OUT_BASE/$abi/libpebble_core.so" || true
  fi
  cp "$OUT_BASE/$abi/libpebble_core.so" "$NATIVE_LIBS/$abi/libpebble_core.so"
  ls -lh "$OUT_BASE/$abi/libpebble_core.so"
}

for abi in "${ABIS[@]}"; do
  case "$abi" in
    arm64-v8a)
      build_abi "arm64-v8a" "aarch64-linux-android" "aarch64-linux-android" "AARCH64_LINUX_ANDROID"
      ;;
    x86_64)
      build_abi "x86_64" "x86_64-linux-android" "x86_64-linux-android" "X86_64_LINUX_ANDROID"
      ;;
  esac
done

echo "Built Android jniLibs under $OUT_BASE (synced to $NATIVE_LIBS)"
