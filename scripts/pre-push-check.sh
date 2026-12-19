#!/usr/bin/env bash
# Path-aware local pre-push verification for Pebble-Bot.
# Mirrors key CI checks locally before code hits GitHub / Xcode builds.
# Set SKIP_PRE_PUSH=1 to bypass in emergencies.
set -euo pipefail

if [[ "${SKIP_PRE_PUSH:-0}" == "1" ]]; then
  echo "[pre-push] SKIP_PRE_PUSH=1 set; skipping local verification."
  exit 0
fi

export PATH="/opt/homebrew/bin:/usr/local/bin:$HOME/.local/bin:$HOME/.cargo/bin:$PATH"
ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"
# Git hooks invoked from worktrees export GIT_DIR/GIT_WORK_TREE/etc., which break
# nested git commands (sibling repo checks and temp-repo unit tests).
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_COMMON_DIR
# Prevent local HTTP/SOCKS proxies (e.g. Clash/Mihomo on 127.0.0.1:7890) from intercepting test dials.
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
export NO_PROXY='*' no_proxy='*'

resolve_pebble_kit_dir() {
  if [[ -e "$ROOT/../pebble-kit/.git" ]]; then
    printf '%s\n' "$ROOT/../pebble-kit"
    return 0
  fi
  local common_dir parent_dir
  common_dir="$(git rev-parse --git-common-dir 2>/dev/null || true)"
  if [[ -n "$common_dir" ]]; then
    parent_dir="$(cd "$common_dir/../.." 2>/dev/null && pwd || true)"
    if [[ -n "$parent_dir" && -e "$parent_dir/pebble-kit/.git" ]]; then
      printf '%s\n' "$parent_dir/pebble-kit"
      return 0
    fi
  fi
  return 1
}

# 1. Guard against sibling pebble-kit having unpushed commits or dirty tracked edits
#    (CI clones pebble-kit origin/main as ../pebble-kit, so local-only kit edits will break CI).
#    Unset GIT_DIR/GIT_WORK_TREE/GIT_COMMON_DIR because git hooks export them for worktrees.
kit_git() {
  env -u GIT_DIR -u GIT_WORK_TREE -u GIT_COMMON_DIR git -C "$KIT_DIR" "$@"
}

KIT_DIR="$(resolve_pebble_kit_dir || true)"
if [[ -n "$KIT_DIR" ]]; then
  kit_ahead="$(kit_git rev-list --count origin/main..HEAD 2>/dev/null || echo 0)"
  if [[ "$kit_ahead" -gt 0 ]]; then
    echo "[pre-push] ERROR: $KIT_DIR is $kit_ahead commit(s) ahead of origin/main. Push pebble-kit first so CI sees the same code!" >&2
    exit 1
  fi
  if ! kit_git diff --quiet 2>/dev/null; then
    echo "[pre-push] WARNING: $KIT_DIR has uncommitted local edits; make sure this push does not depend on them." >&2
  fi
fi

kit_sha="$(awk '/github\.com\/jarvisluk\/pebble-kit[[:space:]]+v/{print $2}' go.mod | head -n1 | awk -F- '{print $NF}')"
if [[ -n "$kit_sha" && "${#kit_sha}" -ge 12 && -n "$KIT_DIR" ]]; then
  if ! kit_git merge-base --is-ancestor "$kit_sha" origin/main 2>/dev/null; then
    kit_git fetch origin main --quiet 2>/dev/null || true
    if ! kit_git merge-base --is-ancestor "$kit_sha" origin/main 2>/dev/null; then
      echo "[pre-push] ERROR: go.mod pins pebble-kit commit '$kit_sha' which is not on pebble-kit origin/main. Push pebble-kit first!" >&2
      exit 1
    fi
  fi
fi

changed_files=""
if [[ ! -t 0 ]]; then
  while read -r local_ref local_sha remote_ref remote_sha; do
    [[ -z "${local_ref:-}" ]] && continue
    [[ "$local_sha" =~ ^0+$ ]] && continue
    if [[ "$remote_sha" =~ ^0+$ ]]; then
      base="$(git merge-base origin/main "$local_sha" 2>/dev/null || git rev-parse "${local_sha}~1" 2>/dev/null || true)"
    else
      base="$remote_sha"
    fi
    if [[ -n "$base" ]]; then
      diff_out="$(git diff --name-only "$base...$local_sha" 2>/dev/null || true)"
      changed_files+=$'\n'"$diff_out"
    fi
  done
fi

if [[ -z "${changed_files//[$'\n\r ']/}" ]]; then
  changed_files="$(git diff --name-only origin/main...HEAD 2>/dev/null || git diff --name-only HEAD~1...HEAD 2>/dev/null || true)"
fi

changed_files="$(printf '%s\n' "$changed_files" | sed '/^$/d' | sort -u)"
if [[ -z "$changed_files" ]]; then
  echo "[pre-push] Pebble-Bot: no changed files to verify."
  exit 0
fi

has_match() {
  printf '%s\n' "$changed_files" | grep -qE "$1"
}

GO_TAGS=""
if [[ -f scripts/go-build-tags.txt ]]; then
  GO_TAGS="$(grep -v '^#' scripts/go-build-tags.txt | grep -v '^$' | paste -sd, -)"
fi
go_tag_args=()
if [[ -n "$GO_TAGS" ]]; then
  go_tag_args=(-tags="$GO_TAGS")
fi

echo "[pre-push] Pebble-Bot: verifying changed paths..."

if has_match '^(VERSION$|version\.json$|scripts/|Makefile$|apps/apple/.*/project\.yml$|apps/android/app/build\.gradle\.kts$|\.github/workflows/ci\.yml$)'; then
  echo "[pre-push] -> version-check"
  make version-check
fi

resolve_pil_python() {
  local cand
  for cand in python3 /usr/bin/python3 /opt/homebrew/bin/python3; do
    if command -v "$cand" >/dev/null 2>&1 && "$cand" -c "import PIL" >/dev/null 2>&1; then
      printf '%s\n' "$cand"
      return 0
    fi
  done
  return 1
}

if has_match '^scripts/'; then
  echo "[pre-push] -> script unit tests"
  script_py="$(resolve_pil_python || echo python3)"
  "$script_py" -m unittest discover -s scripts -p 'test_*.py'
  if [[ -d scripts/e2e ]]; then
    python3 -m unittest discover -s scripts/e2e -p 'test_*.py'
  fi
fi

if has_match '^(apps/apple/|apps/android/|web/|internal/nativecheck/|Makefile$|\.github/workflows/ci\.yml$)'; then
  echo "[pre-push] -> native static guard"
  make check-native
fi

if has_match '^(apps/apple/|apps/android/|web/|i18n/|scripts/sync_i18n\.py$|internal/i18ncheck/|Makefile$|\.github/workflows/ci\.yml$)'; then
  echo "[pre-push] -> i18n static guard"
  make check-i18n
fi

if has_match '^(apps/apple/|apps/android/|web/|site/|scripts/.*icon|scripts/generate-win-syso\.py$|build/darwin/AppIcon\.icns$|cmd/bot-hub-desktop/assets/|cmd/bot-hub-desktop/rsrc_windows_.*\.syso$|Makefile$|\.github/workflows/ci\.yml$)'; then
  echo "[pre-push] -> icons & Windows syso static guard"
  make check-icons
  pil_py="$(resolve_pil_python || true)"
  if [[ -n "$pil_py" ]]; then
    "$pil_py" scripts/generate-win-syso.py --check
  else
    echo "[pre-push] -> skipping generate-win-syso.py --check (Pillow/PIL not installed)"
  fi
fi

if has_match '^(web/|internal/webcheck/|Makefile$|\.github/workflows/ci\.yml$)'; then
  echo "[pre-push] -> web static guard"
  make check-web
fi

if has_match '(\.go$|^go\.mod$|^go\.sum$|^scripts/go-build-tags\.txt$|^internal/archcheck/)'; then
  echo "[pre-push] -> arch check + go vet + changed package race tests + cross-compile"
  make check-arch
  vet_tag_args=("${go_tag_args[@]}")
  if [[ "$(uname -s)" == "Linux" ]] && ! (command -v pkg-config >/dev/null 2>&1 && pkg-config --exists gtk4 webkitgtk-6.0 2>/dev/null); then
    linux_vet_tags="purego"
    if [[ -n "$GO_TAGS" ]]; then
      linux_vet_tags="${GO_TAGS},purego"
    fi
    vet_tag_args=(-tags="$linux_vet_tags")
  fi
  go vet "${vet_tag_args[@]}" ./...
  go_pkgs="$(printf '%s\n' "$changed_files" | grep -E '\.go$' | xargs -n1 dirname 2>/dev/null | sort -u | awk '{print "./"$0}' || true)"
  if [[ -n "$go_pkgs" ]]; then
    go_test_timeout="${PRE_PUSH_GO_TEST_TIMEOUT:-420s}"
    if [[ "${PRE_PUSH_FULL:-0}" == "1" ]]; then
      # shellcheck disable=SC2086
      go test -race -count=1 -timeout="$go_test_timeout" "${go_tag_args[@]}" $go_pkgs
    else
      # shellcheck disable=SC2086
      go test -race -short -count=1 -timeout="$go_test_timeout" "${go_tag_args[@]}" $go_pkgs
    fi
  fi

  # Skip heavy cross-compiles & Windows vet when only *_test.go files changed.
  needs_cross_build=0
  if [[ "${PRE_PUSH_FULL:-0}" == "1" ]] || has_match '(^go\.mod$|^go\.sum$|^scripts/go-build-tags\.txt$|^internal/archcheck/)'; then
    needs_cross_build=1
  elif printf '%s\n' "$changed_files" | grep -E '\.go$' | grep -vqE '_test\.go$'; then
    needs_cross_build=1
  fi

  if [[ "$needs_cross_build" == "1" ]]; then
    tmp_dir="$(mktemp -d)"
    trap 'rm -rf "$tmp_dir"' EXIT
    linux_desktop_tags="purego"
    if [[ -n "$GO_TAGS" ]]; then
      linux_desktop_tags="${GO_TAGS},purego"
    fi
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath "${go_tag_args[@]}" -o "$tmp_dir/pebble-windows-amd64.exe" ./cmd/pebble
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath "${go_tag_args[@]}" -o "$tmp_dir/bot-hub-desktop-windows-amd64.exe" ./cmd/bot-hub-desktop
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet "${go_tag_args[@]}" ./internal/... ./cmd/pebble ./cmd/bot-hub-desktop
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath "${go_tag_args[@]}" -o "$tmp_dir/pebble-linux-arm64" ./cmd/pebble
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -tags="$linux_desktop_tags" -o "$tmp_dir/bot-hub-desktop-linux-arm64" ./cmd/bot-hub-desktop
  else
    echo "[pre-push] -> skipping cross-compile (only *_test.go changed)"
  fi
fi

if has_match '^rust/'; then
  if command -v cargo >/dev/null 2>&1; then
    echo "[pre-push] -> Rust workspace check"
    (cd rust && cargo check --workspace --all-targets)
  else
    echo "[pre-push] -> skipping Rust check (cargo not installed)"
  fi
fi

if printf '%s\n' "$changed_files" | grep -E '^apps/apple/' | grep -vqE '\.(md|txt)$|/\.gitignore$'; then
  if [[ "$(uname -s)" != "Darwin" ]]; then
    echo "[pre-push] -> skipping Xcode build (non-Darwin host: $(uname -s))"
  elif ! command -v xcodebuild >/dev/null 2>&1; then
    echo "[pre-push] -> skipping Xcode build (xcodebuild not installed)"
  else
    xcode_cache_args=(ONLY_ACTIVE_ARCH=YES)
    # Reuse a persistent per-repo DerivedData & SPM clone dir across worktrees when
    # serialized by the local build queue (compile.lock) so worktrees build incrementally.
    if [[ "${BUILD_QUEUE_DISABLE:-0}" != "1" && "${XCODEBUILD_NO_QUEUE:-0}" != "1" ]]; then
      dd_root="${PRE_PUSH_DERIVED_DATA:-$HOME/Library/Developer/Xcode/DerivedData.noindex/Pebble-PrePush}"
      spm_root="${PRE_PUSH_SPM_CLONE_DIR:-$HOME/Library/Developer/Xcode/DerivedData.noindex/Pebble-PrePush-SPM}"
      xcode_cache_args+=(-derivedDataPath "$dd_root" -clonedSourcePackagesDirPath "$spm_root")
    fi
    apple_platforms="${PRE_PUSH_APPLE_PLATFORMS:-all}"
    echo "[pre-push] -> unsigned Xcode build (${apple_platforms}, incremental cache)"
    if [[ "$apple_platforms" == "all" || "$apple_platforms" == "macos" ]]; then
      xcodebuild -project apps/apple/Pebble.xcodeproj -scheme PebbleMac \
        -destination 'platform=macOS' CODE_SIGNING_ALLOWED=NO "${xcode_cache_args[@]}" build -quiet
    fi
    if [[ "$apple_platforms" == "all" || "$apple_platforms" == "ios" ]]; then
      xcodebuild -project apps/apple/Pebble.xcodeproj -scheme Pebble \
        -destination 'generic/platform=iOS' CODE_SIGNING_ALLOWED=NO "${xcode_cache_args[@]}" build -quiet
    fi
  fi
fi

if has_match '^(web/|internal/web/|internal/channel/|scripts/web-layout-audit\.mjs$)'; then
  echo "[pre-push] -> web build, unit tests, layout audit & embedded dist tests"
  if has_match '^(web/|scripts/web-layout-audit\.mjs$)'; then
    if [[ -d web/node_modules ]] && command -v npm >/dev/null 2>&1; then
      npm --prefix web run build
      npm --prefix web test
    fi
    if [[ -f scripts/web-layout-audit.mjs ]] && command -v node >/dev/null 2>&1; then
      node scripts/web-layout-audit.mjs
    fi
  fi
  if [[ -f internal/web/dist/index.html ]]; then
    PEBBLE_REQUIRE_WEB_DIST=1 go test -race -count=1 "${go_tag_args[@]}" ./internal/web
    PEBBLE_REQUIRE_WEB_DIST=1 go test -race -count=1 "${go_tag_args[@]}" -run 'TestWebDistFSDefaultAndOverride|TestPublicFaviconUnauthenticatedOnLoginPage|TestWebUICSPAndScopedDesktopViewerAllowed' ./internal/channel
  else
    echo "[pre-push] -> skipping PEBBLE_REQUIRE_WEB_DIST test (internal/web/dist/index.html not built)"
  fi
fi

if has_match '^apps/android/' && [[ -x apps/android/gradlew ]]; then
  echo "[pre-push] -> Android unit tests"
  (cd apps/android && ./gradlew testDebugUnitTest --no-configuration-cache --quiet)
fi

if [[ -x scripts/check-generated-sync.sh ]] && has_match '^(apps/apple/|apps/android/|web/|site/|internal/desktop/|internal/vault/|internal/diaglog/|scripts/version\.py$|scripts/sync_i18n\.py$|scripts/release/|scripts/check-generated-sync\.sh$|testdata/pebble/)'; then
  echo "[pre-push] -> generated pebble-kit mirror sync guard"
  ./scripts/check-generated-sync.sh --push
fi

KIT_LAG_DIR=""
if [[ -d "$ROOT/../pebble-kit/scripts" ]]; then
  KIT_LAG_DIR="$ROOT/../pebble-kit"
elif [[ -n "${PEBBLE_KIT_DIR:-}" && -d "${PEBBLE_KIT_DIR}/scripts" ]]; then
  KIT_LAG_DIR="$PEBBLE_KIT_DIR"
fi
if [[ -n "$KIT_LAG_DIR" && -x "$KIT_LAG_DIR/scripts/bump-consumers-gomod.sh" ]]; then
  if ! BOTHUB_ROOT="$ROOT" PRD_ROOT="/nonexistent-skip-prd" bash "$KIT_LAG_DIR/scripts/bump-consumers-gomod.sh" --check --ref origin/main; then
    if [[ "${PEBBLE_STRICT_KIT_PIN:-0}" == "1" ]]; then
      echo "[pre-push] ERROR: go.mod pebble-kit pin lags behind origin/main (PEBBLE_STRICT_KIT_PIN=1)." >&2
      exit 1
    fi
    echo "[pre-push] WARNING: go.mod pebble-kit pin lags behind origin/main. Run $KIT_LAG_DIR/scripts/bump-consumers-gomod.sh to update." >&2
  fi
fi

echo "[pre-push] Pebble-Bot: all checks passed."
