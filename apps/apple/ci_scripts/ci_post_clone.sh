#!/usr/bin/env bash
set -euo pipefail

ROOT="${CI_PRIMARY_REPOSITORY_PATH:-$(cd "$(dirname "$0")/../../.." && pwd)}"
cd "$ROOT"

ensure_go() {
  local want_ver
  want_ver="$(awk '/^go[[:space:]]+[0-9]/{print $2; exit}' "$ROOT/go.mod")"
  if command -v go >/dev/null 2>&1; then
    local cur_ver
    cur_ver="$(go env GOVERSION 2>/dev/null | sed 's/^go//')"
    if [ -n "$cur_ver" ] && [ "$cur_ver" = "$want_ver" ]; then
      return 0
    fi
  fi

  local arch
  case "$(uname -m)" in
    arm64|aarch64) arch="arm64" ;;
    x86_64) arch="amd64" ;;
    *) echo "ERROR: unsupported arch $(uname -m)" >&2; exit 1 ;;
  esac

  local go_root="$HOME/.local/go-${want_ver}"
  if [ ! -x "$go_root/bin/go" ]; then
    local tarball="go${want_ver}.darwin-${arch}.tar.gz"
    local tmp_dir
    tmp_dir="$(mktemp -d)"
    trap 'rm -rf "$tmp_dir"' RETURN
    echo "Installing Go ${want_ver} (${arch}) for Xcode Cloud..."
    curl -fsSL "https://go.dev/dl/${tarball}" -o "$tmp_dir/$tarball"
    mkdir -p "$go_root"
    tar -C "$go_root" --strip-components=1 -xzf "$tmp_dir/$tarball"
  fi
  export PATH="$go_root/bin:$PATH"
  go version
}

ensure_signing_config() {
  local local_xcconfig="$ROOT/apps/apple/Config/Signing.local.xcconfig"
  if [ -f "$local_xcconfig" ]; then
    return 0
  fi

  local team_id="${PEBBLE_DEVELOPMENT_TEAM:-${CI_TEAM_ID:-}}"
  local bundle_id="${PEBBLE_APP_BUNDLE_ID:-${CI_BUNDLE_ID:-}}"
  if [ -z "$team_id" ] || [ -z "$bundle_id" ]; then
    echo "NOTE: CI_TEAM_ID or CI_BUNDLE_ID not set; skipping Signing.local.xcconfig generation."
    return 0
  fi

  cat > "$local_xcconfig" <<EOF
DEVELOPMENT_TEAM = ${team_id}
APP_BUNDLE_ID = ${bundle_id}
APP_GROUP_ID = group.\$(APP_BUNDLE_ID)
EOF
  echo "Generated $local_xcconfig (team=${team_id}, bundle=${bundle_id})"
}

ensure_go
ensure_signing_config

# Build Go tunnel XCFramework required by Pebble iOS targets (skip x86_64 sim slice on CI).
IOS_UNIVERSAL_SIM=0 "$ROOT/scripts/build-tunnel-ios.sh"
