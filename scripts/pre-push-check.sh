#!/usr/bin/env bash
# Path-aware, parallel, cache-friendly local pre-push verification for Pebble-Bot.
# Mirrors key CI checks locally before code hits GitHub / Xcode builds.
#
# Environment knobs:
#   SKIP_PRE_PUSH=1       Bypass all checks in emergencies.
#   PEBBLE_FULL_PREPUSH=1 Run full local suite (alias: PRE_PUSH_FULL=1): full -race ./..., cross-compile, xcodebuild, Android tests, Web browser audit.
#   PRE_PUSH_NO_CACHE=1   Force uncached Go tests (-count=1).
#   PRE_PUSH_VERBOSE=1    Print logs of passing jobs as well as failing jobs.
#   PEBBLE_GO_JOBS=N      Override Go parallelism (default: CPU count clamped to [2, 12]).
set -euo pipefail

if [[ "${SKIP_PRE_PUSH:-0}" == "1" ]]; then
  echo "[pre-push] SKIP_PRE_PUSH=1 set; skipping local verification."
  exit 0
fi

FULL_PREPUSH=0
if [[ "${PEBBLE_FULL_PREPUSH:-0}" == "1" || "${PRE_PUSH_FULL:-0}" == "1" ]]; then
  FULL_PREPUSH=1
fi

export PATH="$HOME/.local/bin:$HOME/.cargo/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"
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
if [[ -n "${PRE_PUSH_CHANGED_FILES:-}" ]]; then
  changed_files="$PRE_PUSH_CHANGED_FILES"
elif [[ ! -t 0 ]]; then
  while read -r local_ref local_sha remote_ref remote_sha; do
    [[ -z "${local_ref:-}" ]] && continue
    [[ "$local_sha" =~ ^0+$ ]] && continue
    if [[ "$remote_sha" =~ ^0+$ ]]; then
      base="$(git merge-base origin/main "$local_sha" 2>/dev/null || git rev-parse "${local_sha}~1" 2>/dev/null || true)"
    else
      base="$remote_sha"
    fi
    if [[ -n "$base" ]]; then
      if [[ "$remote_ref" == "refs/heads/main" ]]; then
        bad_authors="$(git log --format='%h %ae %an' "${base}..${local_sha}" 2>/dev/null | awk '$2 == "test@example.com" {print}' || true)"
        if [[ -n "$bad_authors" ]]; then
          echo "[pre-push] ERROR: refusing to push commit(s) authored by test@example.com to main:" >&2
          echo "$bad_authors" >&2
          exit 1
        fi
      fi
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

go_p_args=()
if [[ -n "${PEBBLE_GO_JOBS:-}" ]]; then
  go_p_args=(-p "$PEBBLE_GO_JOBS")
fi
GO_JOBS_DISPLAY="${PEBBLE_GO_JOBS:-wrapper-default}"
GO_TAGS=""
if [[ -f scripts/go-build-tags.txt ]]; then
  GO_TAGS="$(grep -v '^#' scripts/go-build-tags.txt | grep -v '^$' | paste -sd, -)"
fi
go_tag_args=()
if [[ -n "$GO_TAGS" ]]; then
  go_tag_args=(-tags="$GO_TAGS")
fi

# Cache-friendly by default; set PRE_PUSH_NO_CACHE=1 to force -count=1.
go_cache_args=()
if [[ "${PRE_PUSH_NO_CACHE:-0}" == "1" ]]; then
  go_cache_args=(-count=1)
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

# Compute changed Go packages plus reverse dependents inside the module via a single `go list`.
compute_affected_go_pkgs() {
  local changed_dirs="$1"
  local module_path
  module_path="$(awk '/^module[[:space:]]+/ {print $2; exit}' go.mod)"
  if [[ -z "$module_path" ]]; then
    printf '%s\n' "$changed_dirs" | awk '{print "./"$0}'
    return 0
  fi
  CHANGED_DIRS="$changed_dirs" MODULE_PATH="$module_path" python3 - << 'PYEOF'
import os, subprocess, sys
from collections import defaultdict, deque

module = os.environ["MODULE_PATH"]
changed_dirs = [d.strip().strip("/") for d in os.environ["CHANGED_DIRS"].splitlines() if d.strip()]
changed_pkgs = {module if d in ("", ".") else f"{module}/{d}" for d in changed_dirs}

try:
    out = subprocess.check_output(
        ["go", "list", "-f", '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}', "./..."],
        text=True,
        stderr=subprocess.DEVNULL,
    )
except Exception:
    for d in sorted(changed_dirs):
        print("./" if d in ("", ".") else f"./{d}")
    sys.exit(0)

all_pkgs = set()
rev_deps = defaultdict(set)
for line in out.splitlines():
    parts = line.split()
    if not parts:
        continue
    pkg = parts[0]
    all_pkgs.add(pkg)
    for dep in parts[1:]:
        if dep.startswith(module):
            rev_deps[dep].add(pkg)

# BFS reverse dependents so callers of modified packages are verified too.
affected = set(changed_pkgs) & all_pkgs
q = deque(affected)
while q:
    cur = q.popleft()
    for caller in rev_deps.get(cur, ()):
        if caller not in affected:
            affected.add(caller)
            q.append(caller)

for pkg in sorted(affected):
    if pkg == module:
        print(".")
    elif pkg.startswith(module + "/"):
        print("./" + pkg[len(module) + 1:])
PYEOF
}

run_scripts_unittests_parallel() {
  local script_py="$1"
  "$script_py" - << 'PYEOF'
import glob, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor, as_completed

script_tests = sorted(set(
    glob.glob(os.path.join("scripts", "test_*.py"))
    + glob.glob(os.path.join("scripts", "*_test.py"))
))
tasks = [(sys.executable, f) for f in script_tests]
if os.path.isdir("scripts/e2e"):
    e2e_tests = sorted(set(
        glob.glob(os.path.join("scripts/e2e", "test_*.py"))
        + glob.glob(os.path.join("scripts/e2e", "*_test.py"))
    ))
    tasks.extend(("python3", f) for f in e2e_tests)

if not tasks:
    sys.exit(0)

def run_one(py_bin, f):
    t0 = time.monotonic()
    p = subprocess.run([py_bin, "-m", "unittest", f], capture_output=True, text=True)
    return (f, p.returncode, time.monotonic() - t0, p.stdout, p.stderr)

all_results = []
workers = min(len(tasks), max(2, os.cpu_count() or 4))
with ThreadPoolExecutor(max_workers=workers) as ex:
    futs = [ex.submit(run_one, py_bin, f) for py_bin, f in tasks]
    for fut in as_completed(futs):
        all_results.append(fut.result())
all_results.sort(key=lambda r: r[0])

failed = 0
for f, rc, dt, out, err in all_results:
    status = "PASS" if rc == 0 else "FAIL"
    print(f"  [{status}] {f} ({dt:.2f}s)")
    if rc != 0:
        failed = 1
        if out:
            print(out, end="")
        if err:
            print(err, end="", file=sys.stderr)
sys.exit(failed)
PYEOF
}

LOG_DIR="$(mktemp -d)"
CROSS_TMP_DIR=""
HEAVY_SLOT="$ROOT/scripts/heavy-slot.sh"
run_heavy() {
  local label="$1"
  shift
  if [[ -x "$HEAVY_SLOT" ]]; then
    "$HEAVY_SLOT" --label "$label" -- "$@"
  else
    "$@"
  fi
}
cleanup() {
  rm -rf "$LOG_DIR"
  if [[ -n "$CROSS_TMP_DIR" ]]; then
    rm -rf "$CROSS_TMP_DIR"
  fi
}
trap cleanup EXIT

declare -a JOB_PIDS=()
declare -a JOB_NAMES=()
declare -a JOB_LOGS=()

start_job() {
  local name="$1"
  shift
  local safe_name="${name//[^a-zA-Z0-9._-]/_}"
  local log_file="$LOG_DIR/${safe_name}.log"
  local time_file="$LOG_DIR/${safe_name}.time"
  (
    local t0 t1
    t0="$(date +%s)"
    if "$@" >"$log_file" 2>&1; then
      t1="$(date +%s)"
      printf '%s\n' "$((t1 - t0))" >"$time_file"
      exit 0
    else
      local rc=$?
      t1="$(date +%s)"
      printf '%s\n' "$((t1 - t0))" >"$time_file"
      exit "$rc"
    fi
  ) &
  JOB_PIDS+=("$!")
  JOB_NAMES+=("$name")
  JOB_LOGS+=("$log_file")
}

wait_all_jobs() {
  local overall_rc=0
  local i pid name log_file time_file elapsed rc
  for i in "${!JOB_PIDS[@]}"; do
    pid="${JOB_PIDS[$i]}"
    name="${JOB_NAMES[$i]}"
    log_file="${JOB_LOGS[$i]}"
    time_file="$LOG_DIR/${name//[^a-zA-Z0-9._-]/_}.time"
    rc=0
    wait "$pid" || rc=$?
    elapsed="$(cat "$time_file" 2>/dev/null || echo "?")"
    if [[ "$rc" -eq 0 ]]; then
      echo "[pre-push] PASS: $name (${elapsed}s)"
      if [[ "${PRE_PUSH_VERBOSE:-0}" == "1" && -s "$log_file" ]]; then
        cat "$log_file"
      fi
    else
      overall_rc=1
      echo "[pre-push] FAIL: $name (${elapsed}s, rc=$rc)" >&2
      if [[ -s "$log_file" ]]; then
        cat "$log_file" >&2
      fi
    fi
  done
  return "$overall_rc"
}

echo "[pre-push] Pebble-Bot: verifying changed paths (jobs=$GO_JOBS_DISPLAY, full=$FULL_PREPUSH, no_cache=${PRE_PUSH_NO_CACHE:-0})..."

# Collect Go static check packages into a single combined `go test` invocation.
static_check_pkgs=()

if has_match '^(VERSION$|version\.json$|scripts/|Makefile$|apps/apple/.*/project\.yml$|apps/android/app/build\.gradle\.kts$|\.github/workflows/ci\.yml$)'; then
  start_job "version-check" make --no-print-directory version-check
fi

if has_match '^scripts/'; then
  script_py="$(resolve_pil_python || echo python3)"
  start_job "scripts-unittest" run_scripts_unittests_parallel "$script_py"
fi

if has_match '^(apps/apple/|apps/android/|web/|internal/nativecheck/|Makefile$|\.github/workflows/ci\.yml$)'; then
  static_check_pkgs+=(./internal/nativecheck)
fi

if has_match '^(apps/apple/|apps/android/|web/|i18n/|scripts/sync_i18n\.py$|internal/i18ncheck/|Makefile$|\.github/workflows/ci\.yml$)'; then
  static_check_pkgs+=(./internal/i18ncheck)
fi

if has_match '^(version\.json$|apps/apple/|apps/android/|web/|site/|scripts/.*icon|scripts/generate-win-syso\.py$|build/darwin/AppIcon\.icns$|cmd/bot-hub-desktop/assets/|cmd/bot-hub-desktop/rsrc_windows_.*\.syso$|cmd/pebble/rsrc_windows_.*\.syso$|Makefile$|\.github/workflows/ci\.yml$)'; then
  pil_py="$(resolve_pil_python || true)"
  start_job "icons-and-syso" bash -c '
    set -euo pipefail
    make --no-print-directory check-icons
    "${1:-python3}" scripts/generate-win-syso.py --check
  ' _ "$pil_py"
fi

if has_match '^(web/|internal/webcheck/|Makefile$|\.github/workflows/ci\.yml$)'; then
  static_check_pkgs+=(./internal/webcheck)
fi

go_test_ran_all=0
go_test_covered_pkgs=""
if has_match '(\.(go|c|cc|cpp|cxx|h|hh|hpp|hxx|m|mm)$|^go\.mod$|^go\.sum$|^scripts/go-build-tags\.txt$|^internal/archcheck/)'; then
  static_check_pkgs+=(./internal/archcheck)

  vet_tag_args=(${go_tag_args[@]+"${go_tag_args[@]}"})
  if [[ "$(uname -s)" == "Linux" ]] && ! (command -v pkg-config >/dev/null 2>&1 && pkg-config --exists gtk4 webkitgtk-6.0 2>/dev/null); then
    linux_vet_tags="purego"
    if [[ -n "$GO_TAGS" ]]; then
      linux_vet_tags="${GO_TAGS},purego"
    fi
    vet_tag_args=(-tags="$linux_vet_tags")
  fi

  # Decide affected Go packages (fast diff-aware -short by default; full -race ./... + cross-compile with PEBBLE_FULL_PREPUSH=1).
  go_test_timeout="${PRE_PUSH_GO_TEST_TIMEOUT:-120s}"
  if [[ "$FULL_PREPUSH" == "1" ]]; then
    go_test_timeout="${PRE_PUSH_GO_TEST_TIMEOUT:-420s}"
    start_job "go-vet" run_heavy "pre-push-go-vet" go vet ${vet_tag_args[@]+"${vet_tag_args[@]}"} ./...
    go_test_ran_all=1
    start_job "go-test" run_heavy "pre-push-go-test" go test ${go_p_args[@]+"${go_p_args[@]}"} -race ${go_cache_args[@]+"${go_cache_args[@]}"} -timeout="$go_test_timeout" ${vet_tag_args[@]+"${vet_tag_args[@]}"} ./...
  elif has_match '(^go\.mod$|^go\.sum$|^scripts/go-build-tags\.txt$)'; then
    start_job "go-vet" run_heavy "pre-push-go-vet" go vet ${vet_tag_args[@]+"${vet_tag_args[@]}"} ./...
    fast_pkgs=()
    while IFS= read -r pkg_line; do
      [[ -n "$pkg_line" ]] && fast_pkgs+=("$pkg_line")
    done < <(go list ${vet_tag_args[@]+"${vet_tag_args[@]}"} ./... | grep -Ev '/internal/stress(/|$)' || true)
    if [[ "${#fast_pkgs[@]}" -gt 0 ]]; then
      go_test_ran_all=1
      start_job "go-test-short" run_heavy "pre-push-go-test" go test ${go_p_args[@]+"${go_p_args[@]}"} -short ${go_cache_args[@]+"${go_cache_args[@]}"} -timeout="$go_test_timeout" ${vet_tag_args[@]+"${vet_tag_args[@]}"} "${fast_pkgs[@]}"
    fi
  else
    go_dirs="$(printf '%s\n' "$changed_files" | grep -E '\.(go|c|cc|cpp|cxx|h|hh|hpp|hxx|m|mm)$' | xargs -r -n1 dirname 2>/dev/null | grep -Ev '^internal/stress(/|$)' | sort -u || true)"
    if [[ -n "$go_dirs" ]]; then
      direct_pkgs_arr=()
      while IFS= read -r dir_line; do
        [[ -z "$dir_line" ]] && continue
        if [[ "$dir_line" == "." ]]; then
          direct_pkgs_arr+=(".")
        else
          direct_pkgs_arr+=("./$dir_line")
        fi
      done <<< "$go_dirs"
      max_go_pkgs="${PRE_PUSH_MAX_GO_PKGS:-20}"
      go_pkgs_arr=()
      while IFS= read -r pkg_line; do
        [[ -z "$pkg_line" ]] && continue
        go_pkgs_arr+=("$pkg_line")
      done < <(compute_affected_go_pkgs "$go_dirs" | grep -Ev '^\./internal/stress(/|$)' || true)
      if [[ "${#go_pkgs_arr[@]}" -eq 0 ]]; then
        go_pkgs_arr=("${direct_pkgs_arr[@]}")
      elif [[ "${#go_pkgs_arr[@]}" -gt "$max_go_pkgs" ]]; then
        echo "[pre-push] -> reverse-dep fanout returned ${#go_pkgs_arr[@]} packages (cap=$max_go_pkgs); keeping direct packages + remaining up to cap"
        capped_pkgs=("${direct_pkgs_arr[@]}")
        for pkg_line in "${go_pkgs_arr[@]}"; do
          [[ "${#capped_pkgs[@]}" -ge "$max_go_pkgs" ]] && break
          skip=0
          for existing in "${capped_pkgs[@]}"; do
            if [[ "$existing" == "$pkg_line" ]]; then
              skip=1
              break
            fi
          done
          if [[ "$skip" -eq 0 ]]; then
            capped_pkgs+=("$pkg_line")
          fi
        done
        go_pkgs_arr=("${capped_pkgs[@]}")
      fi
      if [[ "${#go_pkgs_arr[@]}" -gt 0 ]]; then
        go_test_covered_pkgs="$(printf '%s\n' "${go_pkgs_arr[@]}")"
        start_job "go-vet" run_heavy "pre-push-go-vet" go vet ${vet_tag_args[@]+"${vet_tag_args[@]}"} "${go_pkgs_arr[@]}"
        start_job "go-test-short" run_heavy "pre-push-go-test" go test ${go_p_args[@]+"${go_p_args[@]}"} -short ${go_cache_args[@]+"${go_cache_args[@]}"} -timeout="$go_test_timeout" ${vet_tag_args[@]+"${vet_tag_args[@]}"} "${go_pkgs_arr[@]}"
      fi
    fi
  fi

  # Cross-platform compilation is covered by GitHub Actions (verify-cross / verify-windows).
  # Run locally only when PEBBLE_FULL_PREPUSH=1.
  if [[ "$FULL_PREPUSH" == "1" ]]; then
    CROSS_TMP_DIR="$(mktemp -d)"
    linux_desktop_tags="purego"
    if [[ -n "$GO_TAGS" ]]; then
      linux_desktop_tags="${GO_TAGS},purego"
    fi
    start_job "cross-win-pebble" run_heavy "pre-push-cross" env CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ${go_p_args[@]+"${go_p_args[@]}"} -trimpath ${go_tag_args[@]+"${go_tag_args[@]}"} -o "$CROSS_TMP_DIR/pebble-windows-amd64.exe" ./cmd/pebble
    start_job "cross-win-desktop" run_heavy "pre-push-cross" env CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ${go_p_args[@]+"${go_p_args[@]}"} -trimpath ${go_tag_args[@]+"${go_tag_args[@]}"} -o "$CROSS_TMP_DIR/bot-hub-desktop-windows-amd64.exe" ./cmd/bot-hub-desktop
    start_job "cross-win-vet" run_heavy "pre-push-cross" env CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ${go_tag_args[@]+"${go_tag_args[@]}"} ./internal/... ./cmd/pebble ./cmd/bot-hub-desktop
    start_job "cross-linux-arm64-pebble" run_heavy "pre-push-cross" env CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ${go_p_args[@]+"${go_p_args[@]}"} -trimpath ${go_tag_args[@]+"${go_tag_args[@]}"} -o "$CROSS_TMP_DIR/pebble-linux-arm64" ./cmd/pebble
    start_job "cross-linux-arm64-desktop" run_heavy "pre-push-cross" env CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ${go_p_args[@]+"${go_p_args[@]}"} -trimpath -tags="$linux_desktop_tags" -o "$CROSS_TMP_DIR/bot-hub-desktop-linux-arm64" ./cmd/bot-hub-desktop
  else
    echo "[pre-push] -> skipping cross-compile (covered by CI verify-cross/verify-windows; set PEBBLE_FULL_PREPUSH=1 to run locally)"
  fi
fi

if [[ "${#static_check_pkgs[@]}" -gt 0 ]]; then
  start_job "go-static-checks" go test ${go_p_args[@]+"${go_p_args[@]}"} ${go_cache_args[@]+"${go_cache_args[@]}"} ${static_check_pkgs[@]+"${static_check_pkgs[@]}"}
fi

if has_match '(pair|mesh_onboarding|QrScanner|QRScanner|PebbleMeshPairing)'; then
  if command -v go >/dev/null 2>&1; then
    skip_pairing_l1=0
    if [[ "$go_test_ran_all" -eq 1 ]]; then
      skip_pairing_l1=1
    elif [[ -n "$go_test_covered_pkgs" ]] && printf '%s\n' "$go_test_covered_pkgs" | grep -qx '\./internal/channel'; then
      skip_pairing_l1=1
    fi
    if [[ "$skip_pairing_l1" -eq 0 ]]; then
      start_job "pairing-l1-crossapp" go test ${go_p_args[@]+"${go_p_args[@]}"} ${go_cache_args[@]+"${go_cache_args[@]}"} ${go_tag_args[@]+"${go_tag_args[@]}"} -run 'TestPairingRoundtripCrossAppL2' ./internal/channel
    else
      echo "[pre-push] -> skipping duplicate pairing-l1-crossapp (already covered by go-test)"
    fi
  fi
fi

if has_match '^rust/'; then
  if command -v cargo >/dev/null 2>&1; then
    start_job "rust-check" run_heavy "pre-push-rust" bash -c 'cd rust && cargo check --workspace --all-targets'
  else
    echo "[pre-push] -> skipping Rust check (cargo not installed)"
  fi
fi

if printf '%s\n' "$changed_files" | grep -E '^apps/apple/' | grep -vqE '\.(md|txt)$|/\.gitignore$'; then
  if [[ "$(uname -s)" == "Darwin" ]] && command -v swiftc >/dev/null 2>&1 && [[ -f scripts/run-apple-tests.sh ]]; then
    start_job "apple-contracts" run_heavy "pre-push-apple-contracts" bash scripts/run-apple-tests.sh --suite=contracts
  fi
  if [[ "$FULL_PREPUSH" != "1" ]]; then
    echo "[pre-push] -> skipping full Xcode build (fast Swift contracts run on Darwin; set PEBBLE_FULL_PREPUSH=1 for Xcode build)"
  elif [[ "$(uname -s)" != "Darwin" ]]; then
    echo "[pre-push] -> skipping Xcode build (non-Darwin host: $(uname -s))"
  elif ! command -v xcodebuild >/dev/null 2>&1; then
    echo "[pre-push] -> skipping Xcode build (xcodebuild not installed)"
  else
    xcode_cache_args=(ONLY_ACTIVE_ARCH=YES)
    if [[ "${BUILD_QUEUE_DISABLE:-0}" != "1" && "${XCODEBUILD_NO_QUEUE:-0}" != "1" ]]; then
      dd_root="${PRE_PUSH_DERIVED_DATA:-$HOME/Library/Developer/Xcode/DerivedData.noindex/Pebble-PrePush}"
      spm_root="${PRE_PUSH_SPM_CLONE_DIR:-$HOME/Library/Developer/Xcode/DerivedData.noindex/Pebble-PrePush-SPM}"
      xcode_cache_args+=(-derivedDataPath "$dd_root" -clonedSourcePackagesDirPath "$spm_root")
    fi
    apple_platforms="${PRE_PUSH_APPLE_PLATFORMS:-}"
    if [[ -z "$apple_platforms" ]]; then
      apple_changed="$(printf '%s\n' "$changed_files" | grep -E '^apps/apple/' | grep -vE '\.(md|txt)$|/\.gitignore$' || true)"
      need_mac=0
      need_ios=0
      while IFS= read -r af; do
        [[ -z "$af" ]] && continue
        case "$af" in
          apps/apple/macOS/*|apps/apple/Info-macOS.plist|apps/apple/Pebble/PebbleMac.entitlements|apps/apple/Pebble/Assets.xcassets/MenuBarIcon.imageset/*|*macOS*|*Mac.swift)
            need_mac=1
            ;;
          apps/apple/iOS/*|apps/apple/Info.plist|apps/apple/PebbleLiveActivity/*|apps/apple/PebbleNotificationService/*|*iOS*)
            need_ios=1
            ;;
          apps/apple/Shared/*|*)
            need_mac=1
            need_ios=1
            ;;
        esac
      done <<< "$apple_changed"
      if [[ "$need_mac" -eq 1 && "$need_ios" -eq 0 ]]; then
        apple_platforms="macos"
      elif [[ "$need_ios" -eq 1 && "$need_mac" -eq 0 ]]; then
        apple_platforms="ios"
      else
        apple_platforms="all"
      fi
    fi
    start_job "xcode-build" run_heavy "pre-push-xcode" bash -c '
      set -euo pipefail
      apple_platforms="$1"; shift
      if [[ "$apple_platforms" == "all" || "$apple_platforms" == "macos" ]]; then
        xcodebuild -project apps/apple/Pebble.xcodeproj -scheme PebbleMac \
          -destination "platform=macOS" CODE_SIGNING_ALLOWED=NO "$@" build -quiet
      fi
      if [[ "$apple_platforms" == "all" || "$apple_platforms" == "ios" ]]; then
        xcodebuild -project apps/apple/Pebble.xcodeproj -scheme Pebble \
          -destination "generic/platform=iOS" CODE_SIGNING_ALLOWED=NO "$@" build -quiet
      fi
    ' _ "$apple_platforms" ${xcode_cache_args[@]+"${xcode_cache_args[@]}"}
  fi
fi

if has_match '^(web/|internal/web/|internal/channel/|scripts/web-layout-audit\.mjs$|scripts/headless-browser\.mjs$)'; then
  if [[ "$FULL_PREPUSH" != "1" ]]; then
    if has_match '^web/' && [[ -d web/node_modules ]] && command -v npm >/dev/null 2>&1; then
      start_job "web-unit-tests" run_heavy "pre-push-web-test" npm --prefix web test
    fi
    echo "[pre-push] -> skipping full Web build, browser layout/FPS audit & PEBBLE_REQUIRE_WEB_DIST -race tests (covered by CI verify-web; set PEBBLE_FULL_PREPUSH=1 to run locally)"
  else
    need_web_build=0
  if has_match '^(web/|scripts/web-layout-audit\.mjs$|scripts/headless-browser\.mjs$)'; then
    need_web_build=1
  fi
  run_web_dist_web=1
  run_web_dist_channel=1
  if [[ "$go_test_ran_all" -eq 1 && "$need_web_build" -eq 0 ]]; then
    run_web_dist_web=0
    run_web_dist_channel=0
  elif [[ "$need_web_build" -eq 0 && -n "$go_test_covered_pkgs" ]]; then
    if printf '%s\n' "$go_test_covered_pkgs" | grep -qx '\./internal/web'; then
      run_web_dist_web=0
    fi
    if printf '%s\n' "$go_test_covered_pkgs" | grep -qx '\./internal/channel'; then
      run_web_dist_channel=0
    fi
  fi
  if [[ "$need_web_build" -eq 1 ]]; then
    start_job "web-build-test-audit-and-dist" run_heavy "pre-push-web-full" bash -c '
      set -euo pipefail
      run_web="$1"; run_channel="$2"; shift 2
      if [[ -d web/node_modules ]] && command -v npm >/dev/null 2>&1; then
        npm --prefix web run build
        npm --prefix web test
      fi
      if [[ -f scripts/web-layout-audit.mjs ]] && command -v node >/dev/null 2>&1; then
        node scripts/web-layout-audit.mjs
      fi
      if [[ -f internal/web/dist/index.html ]]; then
        if [[ "$run_web" == "1" ]]; then
          PEBBLE_REQUIRE_WEB_DIST=1 go test -race "$@" ./internal/web
        fi
        if [[ "$run_channel" == "1" ]]; then
          PEBBLE_REQUIRE_WEB_DIST=1 go test -race "$@" -run "TestWebDistFSDefaultAndOverride|TestPublicFaviconUnauthenticatedOnLoginPage|TestWebUICSPAndScopedDesktopViewerAllowed" ./internal/channel
        fi
      else
        echo "[pre-push] -> skipping PEBBLE_REQUIRE_WEB_DIST test (internal/web/dist/index.html not built)"
      fi
    ' _ "$run_web_dist_web" "$run_web_dist_channel" ${go_p_args[@]+"${go_p_args[@]}"} ${go_cache_args[@]+"${go_cache_args[@]}"} ${go_tag_args[@]+"${go_tag_args[@]}"}
  elif [[ "$run_web_dist_web" -eq 1 || "$run_web_dist_channel" -eq 1 ]]; then
    if [[ -f internal/web/dist/index.html ]]; then
      start_job "web-dist-go-tests" run_heavy "pre-push-web-go" bash -c '
        set -euo pipefail
        run_web="$1"; run_channel="$2"; shift 2
        if [[ "$run_web" == "1" ]]; then
          PEBBLE_REQUIRE_WEB_DIST=1 go test -race "$@" ./internal/web
        fi
        if [[ "$run_channel" == "1" ]]; then
          PEBBLE_REQUIRE_WEB_DIST=1 go test -race "$@" -run "TestWebDistFSDefaultAndOverride|TestPublicFaviconUnauthenticatedOnLoginPage|TestWebUICSPAndScopedDesktopViewerAllowed" ./internal/channel
        fi
      ' _ "$run_web_dist_web" "$run_web_dist_channel" ${go_p_args[@]+"${go_p_args[@]}"} ${go_cache_args[@]+"${go_cache_args[@]}"} ${go_tag_args[@]+"${go_tag_args[@]}"}
    else
      echo "[pre-push] -> skipping PEBBLE_REQUIRE_WEB_DIST test (internal/web/dist/index.html not built)"
    fi
    else
      echo "[pre-push] -> skipping duplicate web-dist-go-tests (already covered by go-test)"
    fi
  fi
fi

if has_match '^apps/android/' && [[ -x apps/android/gradlew ]]; then
  if [[ "$FULL_PREPUSH" == "1" ]]; then
    start_job "android-unit-tests" ./scripts/android-gradle.sh :app:testDebugUnitTest --quiet
  else
    echo "[pre-push] -> skipping Android unit tests (covered by CI verify-android; set PEBBLE_FULL_PREPUSH=1 to run locally)"
  fi
fi

if [[ -x scripts/check-generated-sync.sh ]] && has_match '^(apps/apple/|apps/android/|web/|site/|internal/desktop/|internal/vault/|internal/diaglog/|scripts/version\.py$|scripts/sync_i18n\.py$|scripts/release/|scripts/check-generated-sync\.sh$|testdata/pebble/)'; then
  start_job "generated-sync" ./scripts/check-generated-sync.sh --push
fi

KIT_LAG_DIR=""
if [[ -d "$ROOT/../pebble-kit/scripts" ]]; then
  KIT_LAG_DIR="$ROOT/../pebble-kit"
elif [[ -n "${PEBBLE_KIT_DIR:-}" && -d "${PEBBLE_KIT_DIR}/scripts" ]]; then
  KIT_LAG_DIR="$PEBBLE_KIT_DIR"
fi
if [[ -n "$KIT_LAG_DIR" && -x "$KIT_LAG_DIR/scripts/bump-consumers-gomod.sh" ]]; then
  start_job "kit-pin-check" bash -c '
    set -euo pipefail
    if ! BOTHUB_ROOT="$1" PRD_ROOT="/nonexistent-skip-prd" bash "$2/scripts/bump-consumers-gomod.sh" --check --ref origin/main; then
      if [[ "${PEBBLE_STRICT_KIT_PIN:-0}" == "1" ]]; then
        echo "[pre-push] ERROR: go.mod pebble-kit pin lags behind origin/main (PEBBLE_STRICT_KIT_PIN=1)." >&2
        exit 1
      fi
      echo "[pre-push] WARNING: go.mod pebble-kit pin lags behind origin/main. Run $2/scripts/bump-consumers-gomod.sh to update." >&2
    fi
  ' _ "$ROOT" "$KIT_LAG_DIR"
fi

if ! wait_all_jobs; then
  echo "[pre-push] Pebble-Bot: one or more checks FAILED." >&2
  exit 1
fi

echo "[pre-push] Pebble-Bot: all checks passed."
