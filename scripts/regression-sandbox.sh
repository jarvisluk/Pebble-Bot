#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SEED_PY="$SCRIPT_DIR/regression_seed.py"
usage() {
  cat <<'EOF' >&2
Usage:
  scripts/regression-sandbox.sh start [options]
    --preset=chat|settings|stage|full   Fixture preset (default: full)
    --bin=<path>                        Path to pebble binary (default: bin/pebble)
    --web-dir=<dir>                     Optional PEBBLE_WEB_DIST_DIR override
    --dir=<tmp-dir>                     Isolated sandbox directory (default: mktemp)
    --port=<free-port>                  Loopback port (never 3789; default: auto free port)
    --token=<tok>                       API token (default: random ephemeral token; empty disables auth)
    --no-token                          Disable API token auth (loopback only)
    --fixture=<json>                    Optional declarative JSON fixture overlay
    --seed-script=<path>                Optional executable / .py / .sh hook run after sandbox is healthy
    --json                              Output sandbox metadata as JSON

  scripts/regression-sandbox.sh stop <dir>
  scripts/regression-sandbox.sh status <dir>
EOF
}
resolve_abs_path() {
  local target="$1"
  if [ -d "$target" ]; then
    (cd "$target" 2>/dev/null && pwd -P) && return 0
  fi
  local dir="${target%/*}"
  local base="${target##*/}"
  if [ "$dir" = "$target" ]; then
    printf '%s/%s\n' "$(pwd -P)" "$base"
    return 0
  fi
  if [ -z "$dir" ]; then
    dir="/"
  fi
  if [ -d "$dir" ]; then
    local abs_dir
    abs_dir="$(cd "$dir" 2>/dev/null && pwd -P)"
    if [ "$abs_dir" = "/" ]; then
      printf '/%s\n' "$base"
    else
      printf '%s/%s\n' "$abs_dir" "$base"
    fi
    return 0
  fi
  python3 -c 'import os,sys; print(os.path.abspath(sys.argv[1]))' "$target"
}
find_default_bin() {
  if [ -x "$REPO_ROOT/bin/pebble" ]; then
    echo "$REPO_ROOT/bin/pebble"
    return 0
  fi
  local main_wt=""
  if command -v git >/dev/null 2>&1; then
    main_wt="$(git -C "$REPO_ROOT" worktree list --porcelain 2>/dev/null | awk '/^worktree /{print substr($0, 10); exit}' || true)"
  fi
  if [ -n "$main_wt" ] && [ -x "$main_wt/bin/pebble" ]; then
    echo "$main_wt/bin/pebble"
    return 0
  fi
  return 1
}
is_pid_alive() {
  local pid="$1"
  [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null
}
is_sandbox_pid() {
  local pid="$1"; local sandbox_dir="$2"; local recorded_dir="${3:-}"
  [ -n "$pid" ] && [[ "$pid" =~ ^[0-9]+$ ]] || return 1
  is_pid_alive "$pid" || return 1
  local cmdline=""
  cmdline="$(ps -ww -p "$pid" -o command= 2>/dev/null || ps -ww -p "$pid" -o args= 2>/dev/null || true)"
  if [ -n "$cmdline" ]; then
    case "$cmdline" in
      *"${sandbox_dir}/config/bots.json"*) return 0 ;;
    esac
  fi
  python3 - "$pid" "$cmdline" "$sandbox_dir" "$recorded_dir" <<'PY'
import ctypes, ctypes.util, os, sys
pid, cmdline, sdir, rec_dir = int(sys.argv[1]), sys.argv[2], sys.argv[3], sys.argv[4]
if not cmdline and os.path.exists(f"/proc/{pid}/cmdline"):
    cmdline = open(f"/proc/{pid}/cmdline", "rb").read().replace(b"\x00", b" ").decode("utf-8", "replace")
if not cmdline and sys.platform == "darwin":
    libc = ctypes.CDLL(ctypes.util.find_library("c"))
    libc.sysctl.argtypes = [ctypes.POINTER(ctypes.c_int), ctypes.c_uint, ctypes.c_void_p, ctypes.POINTER(ctypes.c_size_t), ctypes.c_void_p, ctypes.c_size_t]
    mib, sz = (ctypes.c_int * 3)(1, 49, pid), ctypes.c_size_t(0)
    if libc.sysctl(mib, 3, None, ctypes.byref(sz), None, 0) == 0 and sz.value > 4:
        buf = ctypes.create_string_buffer(sz.value)
        if libc.sysctl(mib, 3, buf, ctypes.byref(sz), None, 0) == 0:
            cmdline = buf.raw[:sz.value].replace(b"\x00", b" ").decode("utf-8", "replace")
if not cmdline: sys.exit(1)
real_sdir = os.path.realpath(sdir)
candidates = {os.path.abspath(sdir), real_sdir}
if rec_dir and os.path.realpath(rec_dir) == real_sdir: candidates.add(os.path.abspath(rec_dir))
sys.exit(0 if any(os.path.join(d, "config", "bots.json") in cmdline for d in candidates) else 1)
PY
}
wait_pid_exit() {
  local pid="$1"; local max_tenths="${2:-50}"; local elapsed_ms=0; local max_ms=$((max_tenths * 100))
  while [ "$elapsed_ms" -lt "$max_ms" ]; do
    if ! is_pid_alive "$pid"; then
      return 0
    fi
    if [ "$elapsed_ms" -lt 500 ]; then
      sleep 0.02
      elapsed_ms=$((elapsed_ms + 20))
    else
      sleep 0.1
      elapsed_ms=$((elapsed_ms + 100))
    fi
  done
  return 1
}
LAUNCHED_PID=""
start_pebble_isolated() {
  local sandbox_dir="$1"; local bin_path="$2"; local web_dir="$3"; local log_file="$4"
  (
    cd "$sandbox_dir"
    unset PEBBLE_API_TOKEN BOT_HUB_API_TOKEN PEBBLE_HUB_URL BOT_HUB_URL PEBBLE_CONFIG BOT_HUB_CONFIG
    if [ -n "$web_dir" ]; then
      export PEBBLE_WEB_DIST_DIR="$web_dir"
    else
      unset PEBBLE_WEB_DIST_DIR
    fi
    exec "$bin_path" serve -config "$sandbox_dir/config/bots.json" >"$log_file" 2>&1 </dev/null
  ) &
  LAUNCHED_PID=$!
}
stop_pid_and_wait_port() {
  local pid="$1"; local port="$2"; local sandbox_dir="${3:-}"; local recorded_dir="${4:-}"
  local signal_pid=0
  if [ -n "$pid" ] && [[ "$pid" =~ ^[0-9]+$ ]]; then
    if [ -n "$sandbox_dir" ]; then
      if is_sandbox_pid "$pid" "$sandbox_dir" "$recorded_dir"; then
        signal_pid=1
      elif is_pid_alive "$pid"; then
        echo "WARN: refusing to kill pid $pid (command does not match sandbox $sandbox_dir)" >&2
      fi
    elif is_pid_alive "$pid"; then
      signal_pid=1
    fi
  fi
  local check_port=0
  if [ -n "$port" ] && [[ "$port" =~ ^[0-9]+$ ]] && [ "$port" -ne 3789 ]; then
    check_port=1
  fi
  if [ "$signal_pid" -eq 0 ] && [ "$check_port" -eq 0 ]; then
    return 0
  fi
  if [ "$signal_pid" -eq 1 ]; then
    kill -TERM "$pid" 2>/dev/null || true
    local py_rc=0
    python3 - "$pid" "$port" "$check_port" <<'PY' || py_rc=$?
import errno, os, socket, sys, time
pid, port, check_port = int(sys.argv[1]), int(sys.argv[2] or 0), sys.argv[3] == "1"
def alive(p):
    try:
        os.kill(p, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
deadline = time.monotonic() + 5.0
t0 = time.monotonic()
while alive(pid) and time.monotonic() < deadline:
    time.sleep(0.015 if time.monotonic() - t0 < 0.5 else 0.05)
if alive(pid):
    sys.exit(2)
if check_port:
    p_deadline = time.monotonic() + 5.0
    while time.monotonic() < p_deadline:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.settimeout(0.2)
            if s.connect_ex(("127.0.0.1", port)) != 0:
                sys.exit(0)
        time.sleep(0.02)
    sys.exit(1)
sys.exit(0)
PY
    if [ "$py_rc" -eq 2 ]; then
      if [ -z "$sandbox_dir" ] || is_sandbox_pid "$pid" "$sandbox_dir" "$recorded_dir"; then
        kill -KILL "$pid" 2>/dev/null || true
        wait_pid_exit "$pid" 20 || true
      fi
      if [ "$check_port" -eq 1 ]; then
        python3 - "$port" <<'PY' || true
import socket, sys, time
port = int(sys.argv[1])
deadline = time.monotonic() + 5.0
while time.monotonic() < deadline:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(0.2)
        if s.connect_ex(("127.0.0.1", port)) != 0:
            sys.exit(0)
    time.sleep(0.02)
sys.exit(1)
PY
      fi
    fi
  else
    python3 - "$port" <<'PY' || true
import socket, sys, time
port = int(sys.argv[1])
deadline = time.monotonic() + 5.0
while time.monotonic() < deadline:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(0.2)
        if s.connect_ex(("127.0.0.1", port)) != 0:
            sys.exit(0)
    time.sleep(0.02)
sys.exit(1)
PY
  fi
}
wait_healthz() {
  local pid="$1"; local url="$2"; local log_file="$3"; local label="${4:-pebble sandbox}"; local max_attempts="${5:-150}"
  local rc=0
  python3 - "$pid" "$url" "$max_attempts" <<'PY' || rc=$?
import os, sys, time, urllib.request
pid, url, max_attempts = int(sys.argv[1]), sys.argv[2], int(sys.argv[3])
health_url = f"{url}/healthz"
max_s = max_attempts * 0.1
t0 = time.monotonic()
deadline = t0 + max_s
def alive(p):
    try:
        os.kill(p, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
while time.monotonic() < deadline:
    if not alive(pid):
        sys.exit(2)
    try:
        with urllib.request.urlopen(health_url, timeout=1.0) as resp:
            if 200 <= resp.status < 300:
                sys.exit(0)
    except Exception:
        pass
    time.sleep(0.015 if time.monotonic() - t0 < 0.5 else 0.05)
sys.exit(3)
PY
  if [ "$rc" -eq 0 ]; then
    return 0
  fi
  if [ "$rc" -eq 2 ]; then
    echo "ERROR: ${label} process (pid $pid) exited prematurely" >&2
    if [ -f "$log_file" ]; then
      echo "--- $(basename "$log_file") ---" >&2
      tail -n 40 "$log_file" >&2 || true
    fi
    return 1
  fi
  echo "ERROR: ${label} timed out waiting for ${url}/healthz (15s)" >&2
  if [ -f "$log_file" ]; then
    echo "--- $(basename "$log_file") ---" >&2
    tail -n 40 "$log_file" >&2 || true
  fi
  kill -TERM "$pid" 2>/dev/null || true
  wait_pid_exit "$pid" 30 || kill -KILL "$pid" 2>/dev/null || true
  return 1
}
cmd_start() {
  local preset="full"; local bin_path=""; local web_dir="${PEBBLE_WEB_DIST_DIR:-}"; local sandbox_dir=""; local port=""; local token=""; local token_set=0; local no_token=0; local fixture_path=""; local seed_script=""; local out_json=0; local created_dir=0
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --preset=*) preset="${1#*=}" ;;
      --preset) shift; preset="${1:-}" ;;
      --bin=*) bin_path="${1#*=}" ;;
      --bin) shift; bin_path="${1:-}" ;;
      --web-dir=*) web_dir="${1#*=}" ;;
      --web-dir) shift; web_dir="${1:-}" ;;
      --dir=*) sandbox_dir="${1#*=}" ;;
      --dir) shift; sandbox_dir="${1:-}" ;;
      --port=*) port="${1#*=}" ;;
      --port) shift; port="${1:-}" ;;
      --token=*) token="${1#*=}"; token_set=1 ;;
      --token) shift; token="${1:-}"; token_set=1 ;;
      --no-token) no_token=1; token=""; token_set=1 ;;
      --fixture=*) fixture_path="${1#*=}" ;;
      --fixture) shift; fixture_path="${1:-}" ;;
      --seed-script=*) seed_script="${1#*=}" ;;
      --seed-script) shift; seed_script="${1:-}" ;;
      --json) out_json=1 ;;
      -h|--help) usage; exit 0 ;;
      *) echo "ERROR: unknown start option: $1" >&2; usage; exit 2 ;;
    esac
    shift
  done
  if [ -z "$bin_path" ]; then
    if ! bin_path="$(find_default_bin)"; then
      echo "ERROR: pebble binary not found. Run 'make build' or pass --bin=<path>." >&2
      exit 1
    fi
  fi
  bin_path="$(resolve_abs_path "$bin_path")"
  if [ ! -x "$bin_path" ]; then
    echo "ERROR: pebble binary is not executable: $bin_path" >&2
    exit 1
  fi
  if [ -n "$web_dir" ]; then
    web_dir="$(resolve_abs_path "$web_dir")"
    if [ ! -d "$web_dir" ]; then
      echo "ERROR: --web-dir does not exist: $web_dir" >&2
      exit 1
    fi
  fi
  if [ -n "$fixture_path" ]; then
    fixture_path="$(resolve_abs_path "$fixture_path")"
    if [ ! -f "$fixture_path" ]; then
      echo "ERROR: --fixture file does not exist: $fixture_path" >&2
      exit 1
    fi
  fi
  if [ -n "$seed_script" ]; then
    seed_script="$(resolve_abs_path "$seed_script")"
    if [ ! -f "$seed_script" ]; then
      echo "ERROR: --seed-script file does not exist: $seed_script" >&2
      exit 1
    fi
    if [ ! -x "$seed_script" ] && [[ "$seed_script" != *.py ]] && [[ "$seed_script" != *.sh ]]; then
      echo "ERROR: --seed-script must be executable or end with .py / .sh: $seed_script" >&2
      exit 1
    fi
  fi
  if [ -n "$port" ]; then
    if ! [[ "$port" =~ ^[0-9]+$ ]] || [ "$port" -eq 3789 ] || [ "$port" -lt 1 ] || [ "$port" -gt 65535 ]; then
      echo "ERROR: invalid --port '$port' (must be 1..65535 and never 3789)" >&2
      exit 1
    fi
  fi
  if [ -z "$sandbox_dir" ]; then
    sandbox_dir="$(mktemp -d "${TMPDIR:-/tmp}/pebble-regress-XXXXXX")"
    created_dir=1
  else
    mkdir -p "$sandbox_dir"
  fi
  sandbox_dir="$(resolve_abs_path "$sandbox_dir")"
  if [ "$sandbox_dir" = "$REPO_ROOT" ] || [ -e "$sandbox_dir/.git" ] || [ -e "$sandbox_dir/go.mod" ]; then
    echo "ERROR: refusing to run regression sandbox inside repository directory: $sandbox_dir" >&2
    exit 1
  fi
  if ! {
    IFS= read -r port
    IFS= read -r token
  } < <(python3 - "$SCRIPT_DIR" "$sandbox_dir" "$preset" "$port" "$token" "$token_set" "$no_token" "$fixture_path" <<'PY'
import secrets, sys
from pathlib import Path
script_dir, sdir, preset, port_str, token, token_set, no_token, fixture_path = sys.argv[1:]
sys.path.insert(0, script_dir)
import regression_seed as rs
port = int(port_str) if port_str else rs.pick_free_port("127.0.0.1")
if no_token == "0" and token_set == "0":
    token = f"regress_{secrets.token_hex(12)}"
fixture = Path(fixture_path) if fixture_path else None
rs.prepare_sandbox(Path(sdir), port=port, preset=preset, token=token, fixture=fixture)
print(port)
print(token)
PY
  ); then
    if [ "$created_dir" -eq 1 ]; then
      rm -rf "$sandbox_dir"
    fi
    exit 1
  fi
  local bootstrap_log="$sandbox_dir/bootstrap.log"; local log_file="$sandbox_dir/sandbox.log"; local pid_file="$sandbox_dir/sandbox.pid"; local meta_file="$sandbox_dir/sandbox.json"; local db_file="$sandbox_dir/state/hub.db"; local url="http://127.0.0.1:${port}"
  start_pebble_isolated "$sandbox_dir" "$bin_path" "$web_dir" "$bootstrap_log"
  local boot_pid="$LAUNCHED_PID"
  echo "$boot_pid" > "$pid_file"
  if ! wait_healthz "$boot_pid" "$url" "$bootstrap_log" "pebble bootstrap"; then
    stop_pid_and_wait_port "$boot_pid" "$port" "$sandbox_dir"
    if [ "$created_dir" -eq 1 ]; then
      rm -rf "$sandbox_dir"
    fi
    exit 1
  fi
  stop_pid_and_wait_port "$boot_pid" "$port" "$sandbox_dir"
  rm -f "$pid_file"
  if [ ! -f "$db_file" ]; then
    echo "ERROR: pebble bootstrap did not initialize $db_file" >&2
    if [ -f "$bootstrap_log" ]; then
      echo "--- bootstrap.log ---" >&2
      tail -n 40 "$bootstrap_log" >&2 || true
    fi
    if [ "$created_dir" -eq 1 ]; then
      rm -rf "$sandbox_dir"
    fi
    exit 1
  fi
  local -a pop_args=(
    "$SEED_PY" populate
    --dir "$sandbox_dir"
    --port "$port"
    --preset "$preset"
  )
  if [ -n "$fixture_path" ]; then
    pop_args+=(--fixture "$fixture_path")
  fi
  if ! python3 "${pop_args[@]}" >/dev/null; then
    echo "ERROR: failed to populate sandbox database: $db_file" >&2
    if [ "$created_dir" -eq 1 ]; then
      rm -rf "$sandbox_dir"
    fi
    exit 1
  fi
  start_pebble_isolated "$sandbox_dir" "$bin_path" "$web_dir" "$log_file"
  local pid="$LAUNCHED_PID"
  echo "$pid" > "$pid_file"
  if ! wait_healthz "$pid" "$url" "$log_file" "pebble sandbox"; then
    stop_pid_and_wait_port "$pid" "$port" "$sandbox_dir"
    if [ "$created_dir" -eq 1 ]; then
      rm -rf "$sandbox_dir"
    fi
    exit 1
  fi
  local meta_out=""
  meta_out="$(python3 - "$meta_file" "$url" "$port" "$token" "$sandbox_dir" "$db_file" "$pid" "$preset" "$bin_path" "$web_dir" "$fixture_path" "$seed_script" "$out_json" <<'PY'
import json, os, shlex, sys
(
    meta_path,
    url,
    port,
    token,
    sdir,
    db_file,
    pid,
    preset,
    bin_path,
    web_dir,
    fixture_path,
    seed_script,
    out_json,
) = sys.argv[1:]
payload = {
    "url": url,
    "host": "127.0.0.1",
    "port": int(port),
    "token": token,
    "dir": sdir,
    "dbPath": db_file,
    "pid": int(pid),
    "preset": preset,
    "bin": bin_path,
    "webDir": web_dir,
    "fixture": fixture_path,
    "seedScript": seed_script,
}
data = (json.dumps(payload, indent=2) + "\n").encode("utf-8")
tmp_path = f"{meta_path}.tmp.{os.getpid()}"
fd = os.open(tmp_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
try:
    os.chmod(fd, 0o600)
    with os.fdopen(fd, "wb") as f:
        f.write(data)
    os.replace(tmp_path, meta_path)
except Exception:
    try:
        os.unlink(tmp_path)
    except OSError:
        pass
    raise
if out_json == "1":
    sys.stdout.buffer.write(data)
else:
    print(f"export PEBBLE_SANDBOX_URL={shlex.quote(payload['url'])}")
    print(f"export PEBBLE_SANDBOX_PORT={shlex.quote(str(payload['port']))}")
    print(f"export PEBBLE_SANDBOX_TOKEN={shlex.quote(payload['token'])}")
    print(f"export PEBBLE_SANDBOX_DIR={shlex.quote(payload['dir'])}")
    print(f"export PEBBLE_SANDBOX_DB={shlex.quote(payload['dbPath'])}")
    print(f"export PEBBLE_SANDBOX_PID={shlex.quote(str(payload['pid']))}")
PY
)"
  if [ -n "$seed_script" ]; then
    local seed_rc=0
    (
      export PEBBLE_SANDBOX_URL="$url"
      export PEBBLE_SANDBOX_PORT="$port"
      export PEBBLE_SANDBOX_TOKEN="$token"
      export PEBBLE_SANDBOX_DIR="$sandbox_dir"
      export PEBBLE_SANDBOX_DB="$db_file"
      export PEBBLE_SANDBOX_PID="$pid"
      if [ -x "$seed_script" ]; then
        "$seed_script"
      elif [[ "$seed_script" == *.py ]]; then
        python3 "$seed_script"
      elif [[ "$seed_script" == *.sh ]]; then
        bash "$seed_script"
      else
        echo "ERROR: seed script is not executable and has unsupported extension: $seed_script" >&2
        exit 1
      fi
    ) >&2 || seed_rc=$?
    if [ "$seed_rc" -ne 0 ]; then
      echo "ERROR: --seed-script exited with code $seed_rc: $seed_script" >&2
      stop_pid_and_wait_port "$pid" "$port"
      if [ "$created_dir" -eq 1 ]; then
        remove_sandbox_dir "$sandbox_dir"
      fi
      exit "$seed_rc"
    fi
  fi
  printf '%s\n' "$meta_out"
}
remove_sandbox_dir() {
  local dir="$1"; local attempt=0
  while [ -e "$dir" ] && [ "$attempt" -lt 10 ]; do
    rm -rf "$dir" 2>/dev/null || true
    if [ ! -e "$dir" ]; then
      return 0
    fi
    sleep 0.1
    attempt=$((attempt + 1))
  done
  rm -rf "$dir"
}
cmd_stop() {
  local raw_dir="${1:-}"
  if [ -z "$raw_dir" ]; then
    echo "ERROR: stop requires <sandbox-dir>" >&2
    usage
    exit 2
  fi
  if [ ! -d "$raw_dir" ]; then
    echo "sandbox directory already removed: $raw_dir" >&2
    exit 0
  fi
  local sandbox_dir
  sandbox_dir="$(resolve_abs_path "$raw_dir")"
  if [ "$sandbox_dir" = "$REPO_ROOT" ] || [ -e "$sandbox_dir/.git" ] || [ -e "$sandbox_dir/go.mod" ]; then
    echo "ERROR: refusing to stop/remove repository directory: $sandbox_dir" >&2
    exit 1
  fi
  if [ ! -f "$sandbox_dir/sandbox.pid" ] && [ ! -f "$sandbox_dir/sandbox.json" ]; then
    echo "ERROR: directory does not contain sandbox.pid or sandbox.json: $sandbox_dir" >&2
    exit 1
  fi
  local pid=""; local port=""; local meta_dir=""
  if [ -f "$sandbox_dir/sandbox.pid" ]; then
    pid="$(tr -d '[:space:]' < "$sandbox_dir/sandbox.pid" || true)"
  fi
  if [ -f "$sandbox_dir/sandbox.json" ]; then
    local meta_pid="" meta_port="" meta_sdir=""
    {
      IFS= read -r meta_pid || true
      IFS= read -r meta_port || true
      IFS= read -r meta_sdir || true
    } < <(python3 - "$sandbox_dir/sandbox.json" <<'PY'
import json, sys
from pathlib import Path
try:
    d = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
    print(d.get("pid", ""))
    print(d.get("port", ""))
    print(d.get("dir", ""))
except Exception:
    print("")
    print("")
    print("")
PY
    )
    if [ -z "$pid" ]; then pid="$meta_pid"; fi
    port="$meta_port"; meta_dir="$meta_sdir"
  fi
  stop_pid_and_wait_port "$pid" "$port" "$sandbox_dir" "$meta_dir"
  remove_sandbox_dir "$sandbox_dir"
}
cmd_status() {
  local raw_dir="${1:-}"
  if [ -z "$raw_dir" ] || [ ! -f "$raw_dir/sandbox.json" ]; then
    echo "ERROR: sandbox.json not found in '${raw_dir}'" >&2
    exit 1
  fi
  local sandbox_dir
  sandbox_dir="$(resolve_abs_path "$raw_dir")"
  local pid=""
  if [ -f "$sandbox_dir/sandbox.pid" ]; then
    pid="$(tr -d '[:space:]' < "$sandbox_dir/sandbox.pid" || true)"
  fi
  if is_sandbox_pid "$pid" "$sandbox_dir"; then
    cat "$sandbox_dir/sandbox.json"
    exit 0
  fi
  echo "ERROR: sandbox pid '${pid}' is not running" >&2
  exit 1
}
main() {
  local subcmd="${1:-}"
  if [ -z "$subcmd" ]; then
    usage
    exit 2
  fi
  shift
  case "$subcmd" in
    start) cmd_start "$@" ;;
    stop) cmd_stop "$@" ;;
    status) cmd_status "$@" ;;
    -h|--help) usage; exit 0 ;;
    *) echo "ERROR: unknown subcommand: $subcmd" >&2; usage; exit 2 ;;
  esac
}
main "$@"
