#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SEED_PY="$SCRIPT_DIR/regression_seed.py"; COLLAGE_PY="$SCRIPT_DIR/regression_collage.py"; SANDBOX_SH="$SCRIPT_DIR/regression-sandbox.sh"
usage() {
  cat <<'EOF' >&2
Usage:
  scripts/ui-regress.sh --out <dir> (--url <url> | --auto-sandbox) [options]

Options:
  --url <url>                  Target isolated sandbox URL (must not use port 3789)
  --token <tok>                Optional API token (sent via /api/login on Web, deep link/env on native)
  --out <dir>                  Output directory for captured PNG screenshots
  --targets <csv>              Comma-separated targets: web,macos,ios,ipad,android,wails
                               (default: web,macos,ios,ipad,android)
  --routes <csv>               Comma-separated routes (default: bot/assistant,settings/general)
  --themes <csv>               Comma-separated themes (default: dark,light)
  --lang <csv>                 UI language(s), comma-separated (default: zh-CN; e.g. zh-CN,en)
  --win-app                    Emulate Windows Wails shell (html.win-app + caption controls) on Web target
  --gallery <md-path>          Output Markdown gallery path (default: <out>/ui_regression_gallery.md)
  --baseline <dir-or-meta>     Optional baseline output dir or run_meta.json for Before/After collages
  --no-collage                 Disable automatic collage generation and embed raw screenshots
  --diff-panel                 Include a 3rd pixel-diff highlight panel in Before/After collages
  --only-changed               With --baseline, only render pairs with pixel/size changes into images
  --with-cross                 With --baseline, also emit separate cross-platform collages
  --collage-bg <mode>          Collage canvas theme: auto, dark, light (default: auto)
  --macos-app <path>           Path to macOS Pebble.app bundle (default: bin/Pebble.app)
  --wails-app <path>           Path to isolated Wails Pebble-wails.app bundle (for wails target)
  --ios-udid <udid>            Explicit iPhone simulator UDID (default: reuse booted standard model,
                               else boot "iPhone Air" on demand; prefers PEBBLE_IOS_SIM_NAME)
  --ipad-udid <udid>           Explicit iPad simulator UDID (default: reuse booted standard model,
                               else boot "iPad Pro 11-inch (M5)" on demand; prefers PEBBLE_IPAD_SIM_NAME)
  --keep-sim                   Keep simulators booted by this run after capture (default: shut down
                               any simulator booted on demand; ios/ipad run in parallel)
  --android-serial <serial>    Explicit adb device serial (default: auto-detect online device)
  --ios-agent-device <bin>     Optional agent-device binary for iOS (env: PEBBLE_IOS_AGENT_DEVICE)
  --ipad-agent-device <bin>    Optional agent-device binary for iPadOS (env: PEBBLE_IPAD_AGENT_DEVICE)
  --android-agent-device <bin> Optional agent-device binary for Android (env: PEBBLE_ANDROID_AGENT_DEVICE)
  --auto-sandbox               Automatically start/stop scripts/regression-sandbox.sh
  --preset <name>              Sandbox preset when --auto-sandbox is set (default: full)
  --fixture <json>             Optional JSON fixture overlay forwarded to regression-sandbox.sh
  --seed-script <script>       Optional post-start seed script forwarded to regression-sandbox.sh
  --after-route <script>       Optional hook script run after each route settles (before screenshot)
  --build                      Incrementally build/install only requested targets before running
  --bin <path>                 pebble binary path when --auto-sandbox is set
  --web-dir <dir>              PEBBLE_WEB_DIST_DIR override when --auto-sandbox is set
  --settle-ms <ms>             UI settle wait after each route navigation (default: 900)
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
_sh_quote() {
  local s="$1"
  local sq="'\\''"
  printf "'%s'" "${s//\'/$sq}"
}
parse_url_port() {
  local url="$1"
  local authority="${url#*://}"
  if [ "$authority" = "$url" ]; then
    printf '\n'
    return 0
  fi
  authority="${authority%%/*}"
  authority="${authority%%\?*}"
  authority="${authority%%\#*}"
  authority="${authority##*@}"
  local port=""
  if [[ "$authority" =~ ^\[[^]]+\]:([0-9]+)$ ]]; then
    port="${BASH_REMATCH[1]}"
  elif [[ "$authority" =~ ^\[[^]]+\]$ ]]; then
    port=""
  elif [[ "$authority" =~ ^[^:]+:([0-9]+)$ ]]; then
    port="${BASH_REMATCH[1]}"
  elif [[ "$authority" =~ ^[^:]+$ ]]; then
    port=""
  else
    python3 -c 'import urllib.parse,sys; u=urllib.parse.urlparse(sys.argv[1]); print(u.port or "")' "$url"
    return 0
  fi
  printf '%s\n' "$port"
}
parse_loopback_url_port() {
  local url="$1"
  local authority="${url#*://}"
  if [ "$authority" = "$url" ]; then
    printf '\n'
    return 0
  fi
  authority="${authority%%/*}"
  authority="${authority%%\?*}"
  authority="${authority%%\#*}"
  authority="${authority##*@}"
  if [[ "$authority" =~ ^(127\.0\.0\.1|localhost|\[::1\]):([0-9]+)$ ]]; then
    printf '%s\n' "${BASH_REMATCH[2]}"
    return 0
  elif [[ "$authority" =~ ^[^:]+(:[0-9]+)?$ || "$authority" =~ ^\[[^]]+\](:[0-9]+)?$ ]]; then
    printf '\n'
    return 0
  fi
  python3 -c 'import urllib.parse,sys; u=urllib.parse.urlparse(sys.argv[1]); print(u.port if (u.hostname in ("127.0.0.1","localhost","::1") and u.port) else "")' "$url"
}
find_cli() {
  local name="$1"; local found=""
  found="$(command -v "$name" 2>/dev/null || true)"
  if [ -n "$found" ] && [ -x "$found" ]; then
    echo "$found"
    return 0
  fi
  for cand in "/opt/homebrew/bin/$name" "/usr/local/bin/$name" "$HOME/.nvm/versions/node"/*/bin/"$name"; do
    if [ -x "$cand" ]; then
      echo "$cand"
      return 0
    fi
  done
  return 1
}
resolve_driver_bin() {
  local raw="$1"
  [ -z "$raw" ] && return 1
  if [[ "$raw" == */* ]]; then
    local abs
    abs="$(resolve_abs_path "$raw")"
    if [ -x "$abs" ]; then
      echo "$abs"
      return 0
    fi
    return 1
  fi
  find_cli "$raw"
}
find_adb() {
  local found=""
  found="$(command -v adb 2>/dev/null || true)"
  if [ -n "$found" ] && [ -x "$found" ]; then
    echo "$found"
    return 0
  fi
  local sdk="${ANDROID_HOME:-/opt/homebrew/share/android-commandlinetools}"
  if [ -x "$sdk/platform-tools/adb" ]; then
    echo "$sdk/platform-tools/adb"
    return 0
  fi
  if [ -x "$HOME/Library/Android/sdk/platform-tools/adb" ]; then
    echo "$HOME/Library/Android/sdk/platform-tools/adb"
    return 0
  fi
  return 1
}
detect_ios_bundle_id() {
  local xcconfig=""
  for xcconfig in \
    "$REPO_ROOT/apps/apple/Config/Signing.local.xcconfig" \
    "$REPO_ROOT/apps/apple/Config/Signing.xcconfig"; do
    if [ -f "$xcconfig" ]; then
      local found
      found="$(awk -F'=' '/^[[:space:]]*APP_BUNDLE_ID[[:space:]]*=/{sub(/\/\/.*/,"",$2); gsub(/[[:space:]]*/,"",$2); if ($2 != "") {print $2; exit}}' "$xcconfig" 2>/dev/null || true)"
      if [ -n "$found" ]; then
        echo "$found"
        return 0
      fi
    fi
  done
  echo "local.pebble.mobile"
}
find_android_fast_apk() {
  local dir="$REPO_ROOT/apps/android/app/build/outputs/apk/fastRelease"
  if [ -f "$dir/app-fastRelease.apk" ]; then
    echo "$dir/app-fastRelease.apk"
    return 0
  fi
  if [ -d "$dir" ]; then
    local found
    found="$(ls -t "$dir"/*.apk 2>/dev/null | head -n 1 || true)"
    if [ -n "$found" ] && [ -f "$found" ]; then
      echo "$found"
      return 0
    fi
  fi
  return 1
}
sanitize_slug() {
  printf '%s' "$1" | tr '/?&=:' '_____' | tr -cd 'a-zA-Z0-9._-'
}
sleep_ms() {
  local ms="${1:-800}"
  if [[ "$ms" =~ ^[0-9]+$ ]]; then
    ms=$((10#$ms))
  else
    echo "sleep_ms: invalid integer milliseconds: $ms" >&2
    return 1
  fi
  if (( ms < 50 )); then
    ms=50
  fi
  local sec=$((ms / 1000))
  local rem=$((ms % 1000))
  local frac
  printf -v frac '%03d' "$rem"
  sleep "${sec}.${frac}"
}
write_target_result() {
  local out_json="$1"; local target="$2"; local status="$3"; local reason="$4"; local cleanup="$5"; local captures_jsonl="$6"
  python3 - "$out_json" "$target" "$status" "$reason" "$cleanup" "$captures_jsonl" <<'PY'
import json, sys
from pathlib import Path
out_path, target, status, reason, cleanup, cap_file = sys.argv[1:]
captures = []
p = Path(cap_file)
if p.exists():
    for line in p.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if line:
            captures.append(json.loads(line))
payload = {
    "target": target,
    "status": status,
    "reason": reason,
    "cleanup": cleanup,
    "captures": captures,
}
Path(out_path).write_text(json.dumps(payload, indent=2) + "\n", encoding="utf-8")
PY
}
append_capture_record() {
  local captures_jsonl="$1"; local route="$2"; local theme="$3"; local lang="$4"; local viewport="$5"; local png_path="$6"
  python3 - "$SCRIPT_DIR" "$captures_jsonl" "$route" "$theme" "$lang" "$viewport" "$png_path" <<'PY'
import json, sys
from pathlib import Path
scripts_dir, cap_file, route, theme, lang, viewport, png_path = sys.argv[1:]
sys.path.insert(0, scripts_dir)
try:
    import regression_seed as rs
    ok, size, err = rs.validate_png(Path(png_path))
except Exception:
    ok, size, err = False, 0, "check failed"
rec = {
    "route": route,
    "theme": theme,
    "lang": lang,
    "viewport": viewport,
    "path": str(Path(png_path).resolve()),
    "bytes": int(size),
    "valid": bool(ok),
    "error": str(err),
}
with Path(cap_file).open("a", encoding="utf-8") as f:
    f.write(json.dumps(rec, ensure_ascii=False) + "\n")
PY
}
run_after_route_hook() {
  local target="$1"; local route="$2"; local theme="$3"; local browser_session="${4:-}"; local device_bin="${5:-}"
  [ -z "$AFTER_ROUTE_SCRIPT" ] && return 0
  local -a cmd
  if [ -x "$AFTER_ROUTE_SCRIPT" ]; then
    cmd=("$AFTER_ROUTE_SCRIPT")
  elif [[ "$AFTER_ROUTE_SCRIPT" == *.py ]]; then
    cmd=(python3 "$AFTER_ROUTE_SCRIPT")
  else
    cmd=(bash "$AFTER_ROUTE_SCRIPT")
  fi
  if ! PEBBLE_REGRESS_TARGET="$target" \
    PEBBLE_REGRESS_ROUTE="$route" \
    PEBBLE_REGRESS_THEME="$theme" \
    PEBBLE_REGRESS_URL="$URL" \
    PEBBLE_REGRESS_TOKEN="$TOKEN" \
    PEBBLE_REGRESS_BROWSER_SESSION="$browser_session" \
    PEBBLE_REGRESS_DEVICE_BIN="$device_bin" \
    "${cmd[@]}" >/dev/null; then
    echo "WARN: --after-route hook failed for target=$target route=$route theme=$theme" >&2
  fi
}
mobile_open_app() {
  local platform="$1"; local driver_bin="${2:-}"; local explicit_id="${3:-}"
  [ -z "$driver_bin" ] && return 0
  local app_id="ai.pebble.android"
  if [ "$platform" = "ios" ] || [ "$platform" = "ipad" ]; then
    app_id="$(detect_ios_bundle_id)"
  fi
  local -a extra_args=()
  if [ -n "$explicit_id" ]; then
    if [ "$platform" = "android" ]; then
      extra_args=(--serial "$explicit_id")
    else
      extra_args=(--udid "$explicit_id")
    fi
  fi
  "$driver_bin" open "$app_id" ${extra_args[@]+"${extra_args[@]}"} >/dev/null 2>&1 || true
}
mobile_open_url() {
  local platform="$1"; local url="$2"; local driver_bin="${3:-}"; local device_id="${4:-}"; local adb_bin="${5:-}"
  if [ -n "$driver_bin" ]; then
    local app_id="ai.pebble.android"
    if [ "$platform" = "ios" ] || [ "$platform" = "ipad" ]; then
      app_id="$(detect_ios_bundle_id)"
    fi
    local -a extra_args=()
    if [ -n "$device_id" ]; then
      if [ "$platform" = "android" ]; then
        extra_args=(--serial "$device_id")
      else
        extra_args=(--udid "$device_id")
      fi
    fi
    if [ "$platform" = "ios" ] || [ "$platform" = "ipad" ]; then
      if "$driver_bin" open "$url" ${extra_args[@]+"${extra_args[@]}"} >/dev/null 2>&1; then
        return 0
      fi
      "$driver_bin" open "$app_id" "$url" ${extra_args[@]+"${extra_args[@]}"} >/dev/null 2>&1
      return $?
    fi
    if "$driver_bin" open "$app_id" "$url" ${extra_args[@]+"${extra_args[@]}"} >/dev/null 2>&1; then
      return 0
    fi
    "$driver_bin" open "$url" ${extra_args[@]+"${extra_args[@]}"} >/dev/null 2>&1
    return $?
  fi
  if [ "$platform" = "ios" ] || [ "$platform" = "ipad" ]; then
    xcrun simctl openurl "$device_id" "$url" >/dev/null 2>&1
    return $?
  fi
  if [ "$platform" = "android" ]; then
    adb_start_view_intent "$adb_bin" "$device_id" "$url"
    return $?
  fi
  return 1
}
mobile_set_appearance() {
  local platform="$1"; local driver_bin="${2:-}"; local theme="${3:-}"; local explicit_id="${4:-}"
  if [ -z "$driver_bin" ]; then
    return 0
  fi
  if [ "$theme" != "dark" ] && [ "$theme" != "light" ]; then
    return 0
  fi
  local -a extra_args=()
  if [ -n "$explicit_id" ]; then
    if [ "$platform" = "android" ]; then
      extra_args=(--serial "$explicit_id")
    else
      extra_args=(--udid "$explicit_id")
    fi
  fi
  "$driver_bin" settings appearance "$theme" ${extra_args[@]+"${extra_args[@]}"} >/dev/null 2>&1 || true
}
mobile_screenshot() {
  local platform="$1"; local png_path="$2"; local driver_bin="${3:-}"; local device_id="${4:-}"; local adb_bin="${5:-}"
  if [ -n "$driver_bin" ]; then
    local -a extra_args=()
    if [ -n "$device_id" ]; then
      if [ "$platform" = "android" ]; then
        extra_args=(--serial "$device_id")
      else
        extra_args=(--udid "$device_id")
      fi
    fi
    "$driver_bin" screenshot "$png_path" ${extra_args[@]+"${extra_args[@]}"} >/dev/null 2>&1 || true
    return 0
  fi
  if [ "$platform" = "ios" ] || [ "$platform" = "ipad" ]; then
    xcrun simctl io "$device_id" screenshot "$png_path" >/dev/null 2>&1 || true
    return 0
  fi
  if [ "$platform" = "android" ]; then
    "$adb_bin" -s "$device_id" exec-out screencap -p > "$png_path" 2>/dev/null || true
    return 0
  fi
}
web_wait_settle() {
  local browser_bin="$1"; local session_id="$2"; local paint_ms=200
  if [ "$SETTLE_MS_EXPLICIT" -eq 1 ]; then
    paint_ms="$SETTLE_MS"
  fi
  local settle_js
  settle_js="$(python3 -c 'import sys; paint_ms=max(50, int(sys.argv[1])); print(f"(async()=>{{const deadline=Date.now()+4000;const isVis=el=>{{if(!el||!el.getClientRects||el.getClientRects().length===0)return false;const s=getComputedStyle(el);return s.display!==\"none\"&&s.visibility!==\"hidden\";}};await new Promise(r=>setTimeout(r,120));while(Date.now()<deadline){{const ready=document.readyState===\"complete\";const root=document.getElementById(\"root\");const hasRoot=Boolean(root&&root.childElementCount>0);const notBooting=!Array.from(document.querySelectorAll(\".dsetup-page\")).some(el=>isVis(el)&&!el.querySelector(\".dsetup-card\"));const imgsDone=Array.from(document.querySelectorAll(\"img\")).every(i=>!isVis(i)||i.complete);const noSpinner=!Array.from(document.querySelectorAll(\".loading\")).some(isVis);if(ready&&hasRoot&&notBooting&&imgsDone&&noSpinner)break;await new Promise(r=>setTimeout(r,80));}}await new Promise(r=>setTimeout(r,{paint_ms}));return true;}})()")' "$paint_ms")"
  if ! "$browser_bin" --session "$session_id" eval "$settle_js" >/dev/null 2>&1; then
    "$browser_bin" --session "$session_id" wait "$SETTLE_MS" >/dev/null 2>&1 || true
  fi
}
macos_send_cmd() {
  local cmd_file="$1"; local ack_file="$2"; local seq="$3"; local url="$4"; local timeout_sec="${5:-5.0}"
  python3 - "$cmd_file" "$ack_file" "$seq" "$url" "$timeout_sec" <<'PY'
import json, os, sys, time
from pathlib import Path

cmd_path = Path(sys.argv[1])
ack_path = Path(sys.argv[2])
seq = int(sys.argv[3])
url = sys.argv[4]
timeout_sec = float(sys.argv[5])

tmp_path = cmd_path.with_name(f"{cmd_path.name}.tmp.{os.getpid()}")
payload = json.dumps({"seq": seq, "url": url}, ensure_ascii=False)
tmp_path.write_text(payload + "\n", encoding="utf-8")
os.replace(tmp_path, cmd_path)

deadline = time.monotonic() + timeout_sec
while time.monotonic() < deadline:
    try:
        if ack_path.exists():
            data = json.loads(ack_path.read_text(encoding="utf-8"))
            if isinstance(data, dict) and int(data.get("seq", -1)) >= seq:
                sys.exit(0)
    except Exception:
        pass
    time.sleep(0.05)
sys.exit(1)
PY
}
run_target_web() {
  local result_json="$1"; local captures_jsonl="$RUN_META_DIR/captures_web.jsonl"; local browser_bin=""
  if ! browser_bin="$(find_cli agent-browser)"; then
    write_target_result "$result_json" "web" "skipped" "agent-browser not found in PATH" "none" "$captures_jsonl"
    return 0
  fi
  local session_id="pebble-ui-regress-$$-$(date +%s)"
  export AGENT_BROWSER_SESSION="$session_id"
  cleanup_web() {
    "$browser_bin" --session "$session_id" close >/dev/null 2>&1 || true
  }
  trap cleanup_web EXIT
  if ! "$browser_bin" --session "$session_id" open "$URL" >/dev/null 2>&1; then
    write_target_result "$result_json" "web" "skipped" "agent-browser failed to open $URL" "closed browser session $session_id" "$captures_jsonl"
    return 0
  fi
  "$browser_bin" --session "$session_id" wait 600 >/dev/null 2>&1 || true
  if [ -n "$TOKEN" ]; then
    local login_js
    login_js="$(python3 -c 'import json,sys; tok=sys.argv[1]; print(f"(async()=>{{const r=await fetch(\"/api/login\",{{method:\"POST\",headers:{{\"Content-Type\":\"application/json\"}},body:JSON.stringify({{token:{json.dumps(tok)}}})}}); return r.ok;}})()")' "$TOKEN")"
    "$browser_bin" --session "$session_id" eval "$login_js" >/dev/null 2>&1 || true
    "$browser_bin" --session "$session_id" reload >/dev/null 2>&1 || true
    "$browser_bin" --session "$session_id" wait 600 >/dev/null 2>&1 || true
  fi
  web_wait_settle "$browser_bin" "$session_id"
  local any_ok=0; local any_fail=0
  local -a vp_specs=("wide:1440:900" "narrow:390:844")
  if [ "$WIN_APP_MODE" -eq 1 ]; then
    vp_specs=("winwide:1100:760" "wintight:821:640" "winmin:680:520")
  fi
  local vp_spec lang_code lang_sfx
  for lang_code in ${LANG_ARR[@]+"${LANG_ARR[@]}"}; do
    lang_sfx=""
    if [ "${#LANG_ARR[@]}" -gt 1 ]; then
      lang_sfx="_$(sanitize_slug "$lang_code")"
    fi
    for vp_spec in "${vp_specs[@]}"; do
      local vp_name="${vp_spec%%:*}"
      local rest="${vp_spec#*:}"
      local vp_w="${rest%%:*}"
      local vp_h="${rest#*:}"
      "$browser_bin" --session "$session_id" set viewport "$vp_w" "$vp_h" >/dev/null 2>&1 || true
      local theme route
      for theme in ${THEME_ARR[@]+"${THEME_ARR[@]}"}; do
        "$browser_bin" --session "$session_id" set media "$theme" >/dev/null 2>&1 || true
        for route in ${ROUTE_ARR[@]+"${ROUTE_ARR[@]}"}; do
          local hash_frag
          hash_frag="$(python3 "$SEED_PY" route-url --platform web --base-url "$URL" --route "$route" --theme "$theme" --lang "$lang_code" --hash-only)"
          local nav_js
          nav_js="$(python3 -c 'import json,sys; print(f"window.location.hash = {json.dumps(sys.argv[1])};")' "$hash_frag")"
          "$browser_bin" --session "$session_id" eval "$nav_js" >/dev/null 2>&1 || true
          web_wait_settle "$browser_bin" "$session_id"
          if [ "$WIN_APP_MODE" -eq 1 ]; then
            "$browser_bin" --session "$session_id" eval "document.documentElement.classList.add('win-app');" >/dev/null 2>&1 || true
            sleep_ms 120
          fi
          run_after_route_hook "web" "$route" "$theme" "$session_id" ""
          local slug
          slug="$(sanitize_slug "$route")"
          local win_tag=""
          if [ "$WIN_APP_MODE" -eq 1 ]; then
            win_tag="_winapp"
          fi
          local png_path="$OUT_DIR/web${win_tag}_${vp_name}_${slug}_${theme}${lang_sfx}.png"
          "$browser_bin" --session "$session_id" screenshot "$png_path" >/dev/null 2>&1 || true
          append_capture_record "$captures_jsonl" "$route" "$theme" "$lang_code" "${vp_name} (${vp_w}x${vp_h})" "$png_path"
          if python3 "$SEED_PY" check-png "$png_path" >/dev/null 2>&1; then
            any_ok=1
          else
            any_fail=1
          fi
        done
      done
    done
  done
  cleanup_web
  trap - EXIT
  local status="ok"; local reason=""
  if [ "$any_ok" -eq 0 ]; then
    status="skipped"; reason="Web capture produced no valid PNG files"
  elif [ "$any_fail" -eq 1 ]; then
    status="partial"; reason="Some Web screenshots failed sanity check"
  fi
  write_target_result "$result_json" "web" "$status" "$reason" "closed browser session $session_id" "$captures_jsonl"
}
list_app_pids() {
  local exec_prefix="$1"
  ps -axo pid=,command= 2>/dev/null | awk -v pfx="$exec_prefix" 'index($0, pfx) > 0 {print $1}' | LC_ALL=C sort -u || true
}
list_sorted_window_ids() {
  local desktop_bin="$1"
  "$desktop_bin" list-windows --app Pebble 2>/dev/null | python3 "$SEED_PY" window-ids | LC_ALL=C sort -u || true
}
diff_new_line() {
  local before_list="$1"; local after_list="$2"
  LC_ALL=C comm -13 <(printf '%s\n' "$before_list" | sed '/^$/d' | LC_ALL=C sort -u) <(printf '%s\n' "$after_list" | sed '/^$/d' | LC_ALL=C sort -u) | head -n 1 || true
}
run_target_macos() {
  local result_json="$1"; local captures_jsonl="$RUN_META_DIR/captures_macos.jsonl"
  if [ "$(uname -s)" != "Darwin" ]; then
    write_target_result "$result_json" "macos" "skipped" "macOS target requires Darwin host" "none" "$captures_jsonl"
    return 0
  fi
  local desktop_bin=""
  if ! desktop_bin="$(find_cli agent-desktop)"; then
    write_target_result "$result_json" "macos" "skipped" "agent-desktop not found in PATH" "none" "$captures_jsonl"
    return 0
  fi
  if [ ! -d "$MACOS_APP" ]; then
    write_target_result "$result_json" "macos" "skipped" "macOS app bundle not found at $MACOS_APP (run make app-ui)" "none" "$captures_jsonl"
    return 0
  fi
  local app_abs
  app_abs="$(resolve_abs_path "$MACOS_APP")"
  local exec_prefix="${app_abs}/Contents/MacOS/"
  local before_pids before_wids
  before_pids="$(list_app_pids "$exec_prefix")"
  before_wids="$(list_sorted_window_ids "$desktop_bin")"
  local first_theme="${THEME_ARR[0]:-dark}"; local first_route="${ROUTE_ARR[0]:-bot/assistant}"; local first_lang="${LANG_ARR[0]:-zh-CN}"
  local first_route_url
  first_route_url="$(python3 "$SEED_PY" route-url --platform macos --base-url "$URL" --route "$first_route" --theme "$first_theme" --lang "$first_lang")"
  local cmd_file="$RUN_META_DIR/macos_cmd.json"; local ack_file="$RUN_META_DIR/macos_ack.json"
  printf '{"seq":0,"url":""}\n' > "$cmd_file"
  printf '{"seq":0,"ok":true,"url":""}\n' > "$ack_file"
  local spawned_pid=""
  cleanup_macos() {
    if [ -n "$spawned_pid" ] && kill -0 "$spawned_pid" 2>/dev/null; then
      kill -TERM "$spawned_pid" 2>/dev/null || true
      local i=0
      while [ "$i" -lt 30 ] && kill -0 "$spawned_pid" 2>/dev/null; do
        sleep 0.1
        i=$((i + 1))
      done
      if kill -0 "$spawned_pid" 2>/dev/null; then
        kill -KILL "$spawned_pid" 2>/dev/null || true
      fi
    fi
  }
  trap cleanup_macos EXIT
  local -a open_args=(
    -g -n -F "$app_abs"
    --env "PEBBLE_REGRESSION_URL=$URL"
    --env "PEBBLE_REGRESSION_THEME=$first_theme"
    --env "PEBBLE_REGRESSION_LANG=$LANG_CODE"
    --env "PEBBLE_REGRESSION_ROUTE=$first_route_url"
    --env "PEBBLE_REGRESSION_CMD_FILE=$cmd_file"
    --env "PEBBLE_REGRESSION_ACK_FILE=$ack_file"
  )
  if [ -n "$TOKEN" ]; then
    open_args+=(--env "PEBBLE_REGRESSION_TOKEN=$TOKEN")
  fi
  if ! open "${open_args[@]}" >/dev/null 2>&1; then
    write_target_result "$result_json" "macos" "skipped" "failed to launch $app_abs via open -g -n" "none" "$captures_jsonl"
    return 0
  fi
  local win_id=""; local wait_i=0
  while [ "$wait_i" -lt 40 ]; do
    if [ -z "$spawned_pid" ]; then
      local cur_pids
      cur_pids="$(list_app_pids "$exec_prefix")"
      spawned_pid="$(diff_new_line "$before_pids" "$cur_pids")"
    fi
    local cur_wids
    cur_wids="$(list_sorted_window_ids "$desktop_bin")"
    win_id="$(diff_new_line "$before_wids" "$cur_wids")"
    if [ -n "$win_id" ]; then
      break
    fi
    sleep 0.25
    wait_i=$((wait_i + 1))
  done
  if [ -z "$win_id" ]; then
    cleanup_macos
    trap - EXIT
    write_target_result "$result_json" "macos" "skipped" "timed out locating new Pebble macOS window via agent-desktop" "terminated spawned pid ${spawned_pid:-unknown}" "$captures_jsonl"
    return 0
  fi
  local any_ok=0; local any_fail=0; local cmd_seq=0
  local lang_code lang_sfx theme route
  for lang_code in ${LANG_ARR[@]+"${LANG_ARR[@]}"}; do
    lang_sfx=""
    if [ "${#LANG_ARR[@]}" -gt 1 ]; then
      lang_sfx="_$(sanitize_slug "$lang_code")"
    fi
    for theme in ${THEME_ARR[@]+"${THEME_ARR[@]}"}; do
      for route in ${ROUTE_ARR[@]+"${ROUTE_ARR[@]}"}; do
        cmd_seq=$((cmd_seq + 1))
        local deeplink
        deeplink="$(python3 "$SEED_PY" route-url --platform macos --base-url "$URL" --route "$route" --theme "$theme" --lang "$lang_code")"
        macos_send_cmd "$cmd_file" "$ack_file" "$cmd_seq" "$deeplink" 5.0 || true
        sleep_ms "$SETTLE_MS"
        run_after_route_hook "macos" "$route" "$theme" "" ""
        local slug
        slug="$(sanitize_slug "$route")"
        local png_path="$OUT_DIR/macos_${slug}_${theme}${lang_sfx}.png"
        "$desktop_bin" screenshot --window-id "$win_id" "$png_path" >/dev/null 2>&1 || true
        append_capture_record "$captures_jsonl" "$route" "$theme" "$lang_code" "macOS window" "$png_path"
        if python3 "$SEED_PY" check-png "$png_path" >/dev/null 2>&1; then
          any_ok=1
        else
          any_fail=1
        fi
      done
    done
  done
  cleanup_macos
  trap - EXIT
  local status="ok"; local reason=""
  if [ "$any_ok" -eq 0 ]; then
    status="skipped"; reason="macOS capture produced no valid PNG files"
  elif [ "$any_fail" -eq 1 ]; then
    status="partial"; reason="Some macOS screenshots failed sanity check"
  fi
  write_target_result "$result_json" "macos" "$status" "$reason" "terminated macOS regression pid ${spawned_pid:-none}" "$captures_jsonl"
}
run_target_wails() {
  local result_json="$1"; local captures_jsonl="$RUN_META_DIR/captures_wails.jsonl"
  if [ "$(uname -s)" != "Darwin" ]; then
    write_target_result "$result_json" "wails" "skipped" "Wails macOS window capture requires Darwin host" "none" "$captures_jsonl"
    return 0
  fi
  local desktop_bin=""
  if ! desktop_bin="$(find_cli agent-desktop)"; then
    write_target_result "$result_json" "wails" "skipped" "agent-desktop not found in PATH" "none" "$captures_jsonl"
    return 0
  fi
  if [ -z "$WAILS_APP" ] || [ ! -d "$WAILS_APP" ]; then
    write_target_result "$result_json" "wails" "skipped" "Wails app bundle not provided or missing (pass --wails-app <tmp>/Pebble-wails.app)" "none" "$captures_jsonl"
    return 0
  fi
  local app_abs
  app_abs="$(resolve_abs_path "$WAILS_APP")"
  local exec_prefix="${app_abs}/Contents/MacOS/"
  local wails_data_dir
  wails_data_dir="$(mktemp -d "${TMPDIR:-/tmp}/pebble-wails-regress-XXXXXX")"
  local before_pids before_wids
  before_pids="$(list_app_pids "$exec_prefix")"
  before_wids="$(list_sorted_window_ids "$desktop_bin")"
  local spawned_pid=""
  cleanup_wails() {
    if [ -n "$spawned_pid" ] && kill -0 "$spawned_pid" 2>/dev/null; then
      kill -TERM "$spawned_pid" 2>/dev/null || true
      local i=0
      while [ "$i" -lt 30 ] && kill -0 "$spawned_pid" 2>/dev/null; do
        sleep 0.1
        i=$((i + 1))
      done
      if kill -0 "$spawned_pid" 2>/dev/null; then
        kill -KILL "$spawned_pid" 2>/dev/null || true
      fi
    fi
    rm -rf "$wails_data_dir"
  }
  trap cleanup_wails EXIT
  if ! open -g -n -F "$app_abs" \
    --env "BOT_HUB_DATA_DIR=$wails_data_dir" \
    --env "PEBBLE_DATA_DIR=$wails_data_dir" >/dev/null 2>&1; then
    cleanup_wails
    trap - EXIT
    write_target_result "$result_json" "wails" "skipped" "failed to launch $app_abs via open -g -n" "removed temp data dir" "$captures_jsonl"
    return 0
  fi
  local win_id=""; local wait_i=0
  while [ "$wait_i" -lt 40 ]; do
    if [ -z "$spawned_pid" ]; then
      local cur_pids
      cur_pids="$(list_app_pids "$exec_prefix")"
      spawned_pid="$(diff_new_line "$before_pids" "$cur_pids")"
    fi
    local cur_wids
    cur_wids="$(list_sorted_window_ids "$desktop_bin")"
    win_id="$(diff_new_line "$before_wids" "$cur_wids")"
    if [ -n "$win_id" ]; then
      break
    fi
    sleep 0.25
    wait_i=$((wait_i + 1))
  done
  if [ -z "$win_id" ]; then
    cleanup_wails
    trap - EXIT
    write_target_result "$result_json" "wails" "skipped" "timed out locating new Wails window via agent-desktop" "terminated pid ${spawned_pid:-unknown} and removed temp dir" "$captures_jsonl"
    return 0
  fi
  sleep_ms "$SETTLE_MS"
  run_after_route_hook "wails" "desktop-setup" "system" "" ""
  local png_path="$OUT_DIR/wails_desktop_setup.png"
  "$desktop_bin" screenshot --window-id "$win_id" "$png_path" >/dev/null 2>&1 || true
  append_capture_record "$captures_jsonl" "desktop-setup" "system" "$LANG_CODE" "Wails window" "$png_path"
  local status="ok"; local reason=""
  if ! python3 "$SEED_PY" check-png "$png_path" >/dev/null 2>&1; then
    status="skipped"; reason="Wails screenshot failed sanity check"
  fi
  cleanup_wails
  trap - EXIT
  write_target_result "$result_json" "wails" "$status" "$reason" "terminated Wails pid ${spawned_pid:-none} and removed isolated data dir" "$captures_jsonl"
}
SIM_APP_BUNDLE="$REPO_ROOT/build/apple-ios-sim/Build/Products/Debug-iphonesimulator/Pebble.app"
sim_is_booted() {
  local udid="$1"
  xcrun simctl list devices booted -j 2>/dev/null | python3 -c 'import json,sys
target = sys.argv[1]
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(1)
for devs in (data.get("devices") or {}).values():
    for dev in devs or []:
        if str(dev.get("udid", "")) == target and dev.get("state") == "Booted":
            sys.exit(0)
sys.exit(1)' "$udid" 2>/dev/null
}
sim_boot_and_wait() {
  local udid="$1"
  if ! xcrun simctl boot "$udid" >/dev/null 2>&1; then
    if sim_is_booted "$udid"; then
      return 0
    fi
    return 1
  fi
  xcrun simctl bootstatus "$udid" -b >/dev/null 2>&1
}
sim_install_app_bundle() {
  local udid="$1"
  if [ -d "$SIM_APP_BUNDLE" ]; then
    echo "[sim] installing $SIM_APP_BUNDLE onto simulator $udid..." >&2
    xcrun simctl install "$udid" "$SIM_APP_BUNDLE" >&2
  fi
}
sim_shutdown_owned() {
  local target="$1"; local udid="$2"
  if [ "$KEEP_SIM" -eq 1 ]; then
    echo "[sim] keeping simulator $udid booted for ${target} (--keep-sim)" >&2
    return 0
  fi
  echo "[sim] shutting down on-demand simulator $udid after ${target} capture" >&2
  xcrun simctl shutdown "$udid" >/dev/null 2>&1 || true
}
run_target_sim() {
  local target="$1"; local sim_kind="$2"; local explicit_udid="$3"; local raw_driver="$4"; local result_json="$5"; local captures_jsonl="$RUN_META_DIR/captures_${target}.jsonl"; local driver_bin=""; local device_id=""; local viewport_label="${sim_kind} simulator"; local cleanup_msg=""; local booted_by_us=0
  if [ -n "$raw_driver" ]; then
    if ! driver_bin="$(resolve_driver_bin "$raw_driver")"; then
      write_target_result "$result_json" "$target" "skipped" "${target} agent-device binary not found or not executable: $raw_driver" "none" "$captures_jsonl"
      return 0
    fi
    device_id="$explicit_udid"
    viewport_label="${sim_kind} (agent-device)"
    cleanup_msg="agent-device driver (${target}) left clean"
  else
    if ! command -v xcrun >/dev/null 2>&1; then
      write_target_result "$result_json" "$target" "skipped" "xcrun not available" "none" "$captures_jsonl"
      return 0
    fi
    device_id="$explicit_udid"
    if [ -z "$device_id" ]; then
      device_id="$(python3 "$SEED_PY" detect-sim --kind "$sim_kind" || true)"
    fi
    if [ -z "$device_id" ]; then
      device_id="$(python3 "$SEED_PY" resolve-sim --kind "$sim_kind" || true)"
    fi
    if [ -z "$device_id" ]; then
      write_target_result "$result_json" "$target" "skipped" "no ${sim_kind} simulator found (create the canonical model or pass --${target}-udid)" "none" "$captures_jsonl"
      return 0
    fi
    if ! sim_is_booted "$device_id"; then
      echo "[sim] booting ${sim_kind} simulator $device_id on demand" >&2
      if sim_boot_and_wait "$device_id"; then
        booted_by_us=1
      else
        write_target_result "$result_json" "$target" "skipped" "failed to boot ${sim_kind} simulator $device_id" "none" "$captures_jsonl"
        return 0
      fi
    fi
    if [ "$booted_by_us" -eq 1 ]; then
      sim_install_app_bundle "$device_id" || true
    fi
    cleanup_msg="simulator $device_id left clean (no daemon spawned)"
  fi
  local connect_url
  connect_url="$(python3 "$SEED_PY" connect-url --base-url "$URL" --token "$TOKEN" --ephemeral)"
  if [ -n "$driver_bin" ]; then
    mobile_open_app "$target" "$driver_bin" "$device_id"
    if ! mobile_open_url "$target" "$connect_url" "$driver_bin" "$device_id"; then
      write_target_result "$result_json" "$target" "skipped" "agent-device open failed on ${target} ($driver_bin)" "none" "$captures_jsonl"
      return 0
    fi
  else
    if ! mobile_open_url "$target" "$connect_url" "" "$device_id"; then
      if [ "$booted_by_us" -eq 1 ]; then
        sim_shutdown_owned "$target" "$device_id"
        cleanup_msg="shut down on-demand simulator $device_id after openurl failure"
      fi
      write_target_result "$result_json" "$target" "skipped" "xcrun simctl openurl failed on simulator $device_id (is Pebble installed?)" "$cleanup_msg" "$captures_jsonl"
      return 0
    fi
  fi
  sleep_ms "$((SETTLE_MS + 600))"
  local any_ok=0; local any_fail=0
  local lang_code lang_sfx theme route
  for lang_code in ${LANG_ARR[@]+"${LANG_ARR[@]}"}; do
    lang_sfx=""
    if [ "${#LANG_ARR[@]}" -gt 1 ]; then
      lang_sfx="_$(sanitize_slug "$lang_code")"
    fi
    for theme in ${THEME_ARR[@]+"${THEME_ARR[@]}"}; do
      mobile_set_appearance "$target" "$driver_bin" "$theme" "$device_id"
      for route in ${ROUTE_ARR[@]+"${ROUTE_ARR[@]}"}; do
        local deeplink
        deeplink="$(python3 "$SEED_PY" route-url --platform "$target" --base-url "$URL" --route "$route" --theme "$theme" --lang "$lang_code")"
        mobile_open_url "$target" "$deeplink" "$driver_bin" "$device_id" || true
        sleep_ms "$SETTLE_MS"
        run_after_route_hook "$target" "$route" "$theme" "" "$driver_bin"
        local slug
        slug="$(sanitize_slug "$route")"
        local png_path="$OUT_DIR/${target}_${slug}_${theme}${lang_sfx}.png"
        mobile_screenshot "$target" "$png_path" "$driver_bin" "$device_id"
        append_capture_record "$captures_jsonl" "$route" "$theme" "$lang_code" "$viewport_label" "$png_path"
        if python3 "$SEED_PY" check-png "$png_path" >/dev/null 2>&1; then
          any_ok=1
        else
          any_fail=1
        fi
      done
    done
  done
  local status="ok"; local reason=""
  if [ "$any_ok" -eq 0 ]; then
    status="skipped"; reason="${target} capture produced no valid PNG files"
  elif [ "$any_fail" -eq 1 ]; then
    status="partial"; reason="Some ${target} screenshots failed sanity check"
  fi
  if [ "$booted_by_us" -eq 1 ]; then
    sim_shutdown_owned "$target" "$device_id"
    if [ "$KEEP_SIM" -eq 1 ]; then
      cleanup_msg="simulator $device_id kept booted (--keep-sim)"
    else
      cleanup_msg="shut down on-demand simulator $device_id after ${target} capture"
    fi
  fi
  write_target_result "$result_json" "$target" "$status" "$reason" "$cleanup_msg" "$captures_jsonl"
}
adb_start_view_intent() {
  local adb_bin="$1"; local serial="$2"; local intent_url="$3"
  local remote_cmd
  remote_cmd="am start -a android.intent.action.VIEW -d $(_sh_quote "$intent_url") ai.pebble.android/.MainActivity"
  "$adb_bin" -s "$serial" shell "$remote_cmd" >/dev/null 2>&1 || true
}
run_target_android() {
  local result_json="$1"; local captures_jsonl="$RUN_META_DIR/captures_android.jsonl"; local driver_bin=""; local adb_bin=""; local serial="$ANDROID_SERIAL"; local driver_serial="$ANDROID_SERIAL"; local viewport_label=""
  if [ -n "$ANDROID_AGENT_DEVICE" ]; then
    if ! driver_bin="$(resolve_driver_bin "$ANDROID_AGENT_DEVICE")"; then
      write_target_result "$result_json" "android" "skipped" "android agent-device binary not found or not executable: $ANDROID_AGENT_DEVICE" "none" "$captures_jsonl"
      return 0
    fi
    viewport_label="Android (agent-device)"
    adb_bin="$(find_adb 2>/dev/null || true)"
    if [ -n "$adb_bin" ] && [ -z "$serial" ]; then
      serial="$("$adb_bin" devices 2>/dev/null | tr -d '\r' | awk 'NR>1 && $2=="device" {print $1; exit}' || true)"
    fi
  else
    if ! adb_bin="$(find_adb)"; then
      write_target_result "$result_json" "android" "skipped" "adb not found in PATH or ANDROID_HOME" "none" "$captures_jsonl"
      return 0
    fi
    if [ -z "$serial" ]; then
      serial="$("$adb_bin" devices 2>/dev/null | tr -d '\r' | awk 'NR>1 && $2=="device" {print $1; exit}' || true)"
    fi
    if [ -z "$serial" ]; then
      write_target_result "$result_json" "android" "skipped" "no online Android device/emulator detected via adb devices" "none" "$captures_jsonl"
      return 0
    fi
    if ! "$adb_bin" -s "$serial" shell pm list packages ai.pebble.android 2>/dev/null | tr -d '\r' | grep -qx "package:ai.pebble.android"; then
      write_target_result "$result_json" "android" "skipped" "package ai.pebble.android not installed on $serial (build with make android-fast)" "none" "$captures_jsonl"
      return 0
    fi
    viewport_label="Android ($serial)"
  fi
  local reverse_port=""
  reverse_port="$(parse_loopback_url_port "$URL")"
  local reverse_added=0
  cleanup_android() {
    if [ "$reverse_added" -eq 1 ] && [ -n "$reverse_port" ] && [ -n "$adb_bin" ] && [ -n "$serial" ]; then
      "$adb_bin" -s "$serial" reverse --remove "tcp:${reverse_port}" >/dev/null 2>&1 || true
    fi
  }
  trap cleanup_android EXIT
  if [ -n "$reverse_port" ] && [ -n "$adb_bin" ] && [ -n "$serial" ]; then
    if "$adb_bin" -s "$serial" reverse "tcp:${reverse_port}" "tcp:${reverse_port}" >/dev/null 2>&1; then
      reverse_added=1
    fi
  fi
  local connect_url
  connect_url="$(python3 "$SEED_PY" connect-url --base-url "$URL" --token "$TOKEN" --ephemeral)"
  local open_device_id="$serial"
  if [ -n "$driver_bin" ]; then
    open_device_id="$driver_serial"
    mobile_open_app "android" "$driver_bin" "$open_device_id"
  fi
  mobile_open_url "android" "$connect_url" "$driver_bin" "$open_device_id" "$adb_bin" || true
  sleep_ms "$((SETTLE_MS + 600))"
  local any_ok=0; local any_fail=0
  local lang_code lang_sfx theme route
  for lang_code in ${LANG_ARR[@]+"${LANG_ARR[@]}"}; do
    lang_sfx=""
    if [ "${#LANG_ARR[@]}" -gt 1 ]; then
      lang_sfx="_$(sanitize_slug "$lang_code")"
    fi
    for theme in ${THEME_ARR[@]+"${THEME_ARR[@]}"}; do
      mobile_set_appearance "android" "$driver_bin" "$theme" "$open_device_id"
      for route in ${ROUTE_ARR[@]+"${ROUTE_ARR[@]}"}; do
        local deeplink
        deeplink="$(python3 "$SEED_PY" route-url --platform android --base-url "$URL" --route "$route" --theme "$theme" --lang "$lang_code")"
        mobile_open_url "android" "$deeplink" "$driver_bin" "$open_device_id" "$adb_bin" || true
        sleep_ms "$SETTLE_MS"
        run_after_route_hook "android" "$route" "$theme" "" "$driver_bin"
        local slug
        slug="$(sanitize_slug "$route")"
        local png_path="$OUT_DIR/android_${slug}_${theme}${lang_sfx}.png"
        mobile_screenshot "android" "$png_path" "$driver_bin" "$open_device_id" "$adb_bin"
        append_capture_record "$captures_jsonl" "$route" "$theme" "$lang_code" "$viewport_label" "$png_path"
        if python3 "$SEED_PY" check-png "$png_path" >/dev/null 2>&1; then
          any_ok=1
        else
          any_fail=1
        fi
      done
    done
  done
  cleanup_android
  trap - EXIT
  local status="ok"; local reason=""
  if [ "$any_ok" -eq 0 ]; then
    status="skipped"; reason="Android capture produced no valid PNG files"
  elif [ "$any_fail" -eq 1 ]; then
    status="partial"; reason="Some Android screenshots failed sanity check"
  fi
  local cleanup_msg=""
  if [ -n "$driver_bin" ]; then
    cleanup_msg="agent-device driver (android)"
    if [ "$reverse_added" -eq 1 ]; then
      cleanup_msg="${cleanup_msg}; removed adb reverse tcp:${reverse_port} on $serial"
    fi
  else
    cleanup_msg="device $serial"
    if [ "$reverse_added" -eq 1 ]; then
      cleanup_msg="removed adb reverse tcp:${reverse_port} on $serial"
    fi
  fi
  write_target_result "$result_json" "android" "$status" "$reason" "$cleanup_msg" "$captures_jsonl"
}
build_requested_targets() {
  local want_web=0; local want_macos=0; local want_ios=0; local want_ipad=0; local want_android=0
  local t
  for t in ${NORM_TARGETS[@]+"${NORM_TARGETS[@]}"}; do
    case "$t" in
      web) want_web=1 ;;
      macos) want_macos=1 ;;
      ios) want_ios=1 ;;
      ipad) want_ipad=1 ;;
      android) want_android=1 ;;
    esac
  done
  if [ "$want_web" -eq 1 ]; then
    echo "[build] building web (make web)..." >&2
    make -C "$REPO_ROOT" web >&2
    if [ -z "$SANDBOX_WEB_DIR" ]; then
      SANDBOX_WEB_DIR="$REPO_ROOT/internal/web/dist"
    fi
  fi
  if [ "$want_macos" -eq 1 ] && [ "$(uname -s)" = "Darwin" ]; then
    echo "[build] building macOS app (make app-ui)..." >&2
    local default_mac_abs cur_mac_abs
    default_mac_abs="$(resolve_abs_path "$REPO_ROOT/bin/Pebble.app")"
    cur_mac_abs="$(resolve_abs_path "$MACOS_APP")"
    if [ "$cur_mac_abs" = "$default_mac_abs" ]; then
      make -C "$REPO_ROOT" app-ui >&2
    else
      make -C "$REPO_ROOT" app-ui APP="$MACOS_APP" >&2
    fi
  fi
  if { [ "$want_ios" -eq 1 ] || [ "$want_ipad" -eq 1 ]; } && [ "$(uname -s)" = "Darwin" ]; then
    echo "[build] building iOS simulator app (make ios-sim)..." >&2
    make -C "$REPO_ROOT" ios-sim >&2
    local sim_app="$REPO_ROOT/build/apple-ios-sim/Build/Products/Debug-iphonesimulator/Pebble.app"
    if [ -d "$sim_app" ] && command -v xcrun >/dev/null 2>&1; then
      local installed_udids=""
      if [ "$want_ios" -eq 1 ]; then
        local ios_u="${IOS_UDID:-$(python3 "$SEED_PY" detect-sim --kind iphone || true)}"
        if [ -n "$ios_u" ]; then
          echo "[build] installing $sim_app onto iPhone simulator $ios_u..." >&2
          xcrun simctl install "$ios_u" "$sim_app" >&2
          installed_udids="|$ios_u|"
        fi
      fi
      if [ "$want_ipad" -eq 1 ]; then
        local ipad_u="${IPAD_UDID:-$(python3 "$SEED_PY" detect-sim --kind ipad || true)}"
        if [ -n "$ipad_u" ] && [[ "$installed_udids" != *"|$ipad_u|"* ]]; then
          echo "[build] installing $sim_app onto iPad simulator $ipad_u..." >&2
          xcrun simctl install "$ipad_u" "$sim_app" >&2
        fi
      fi
    fi
  fi
  if [ "$want_android" -eq 1 ]; then
    echo "[build] building Android fastRelease APK (make android-fast)..." >&2
    make -C "$REPO_ROOT" android-fast >&2
    local apk="" adb_bin="" serial=""
    if apk="$(find_android_fast_apk)" && adb_bin="$(find_adb)"; then
      serial="$ANDROID_SERIAL"
      if [ -z "$serial" ]; then
        serial="$("$adb_bin" devices 2>/dev/null | tr -d '\r' | awk 'NR>1 && $2=="device" {print $1; exit}' || true)"
      fi
      if [ -n "$serial" ]; then
        echo "[build] installing $apk onto Android device $serial..." >&2
        "$adb_bin" -s "$serial" install -r "$apk" >&2
      fi
    fi
  fi
}
URL=""; TOKEN=""; OUT_DIR=""; TARGETS_CSV="web,macos,ios,ipad,android"; ROUTES_CSV="bot/assistant,settings/general"; THEMES_CSV="dark,light"; LANG_CODE="zh-CN"; GALLERY_PATH=""; MACOS_APP="$REPO_ROOT/bin/Pebble.app"; WAILS_APP=""; IOS_UDID=""; IPAD_UDID=""; ANDROID_SERIAL=""; IOS_AGENT_DEVICE="${PEBBLE_IOS_AGENT_DEVICE:-}"; IPAD_AGENT_DEVICE="${PEBBLE_IPAD_AGENT_DEVICE:-}"; ANDROID_AGENT_DEVICE="${PEBBLE_ANDROID_AGENT_DEVICE:-}"; AUTO_SANDBOX=0; SANDBOX_PRESET="full"; FIXTURE_PATH=""; SEED_SCRIPT=""; AFTER_ROUTE_SCRIPT=""; DO_BUILD=0; SANDBOX_BIN=""; SANDBOX_WEB_DIR=""; SETTLE_MS=900
SETTLE_MS_EXPLICIT=0; KEEP_SIM=0; WIN_APP_MODE=0; BASELINE_PATH=""; NO_COLLAGE=0; DIFF_PANEL=0; ONLY_CHANGED=0; WITH_CROSS=0; COLLAGE_BG="auto"; SIM_LOCK_PREFIX="${TMPDIR:-/tmp}/pebble-sim"; SIM_LOCK_WAIT_SECONDS=1800
while [ "$#" -gt 0 ]; do
  case "$1" in
    --url=*) URL="${1#*=}" ;;
    --url) shift; URL="${1:-}" ;;
    --token=*) TOKEN="${1#*=}" ;;
    --token) shift; TOKEN="${1:-}" ;;
    --out=*) OUT_DIR="${1#*=}" ;;
    --out) shift; OUT_DIR="${1:-}" ;;
    --targets=*) TARGETS_CSV="${1#*=}" ;;
    --targets) shift; TARGETS_CSV="${1:-}" ;;
    --routes=*) ROUTES_CSV="${1#*=}" ;;
    --routes) shift; ROUTES_CSV="${1:-}" ;;
    --themes=*) THEMES_CSV="${1#*=}" ;;
    --themes) shift; THEMES_CSV="${1:-}" ;;
    --lang=*) LANG_CODE="${1#*=}" ;;
    --lang) shift; LANG_CODE="${1:-}" ;;
    --win-app) WIN_APP_MODE=1 ;;
    --gallery=*) GALLERY_PATH="${1#*=}" ;;
    --gallery) shift; GALLERY_PATH="${1:-}" ;;
    --baseline=*) BASELINE_PATH="${1#*=}" ;;
    --baseline) shift; BASELINE_PATH="${1:-}" ;;
    --no-collage) NO_COLLAGE=1 ;;
    --diff-panel) DIFF_PANEL=1 ;;
    --only-changed) ONLY_CHANGED=1 ;;
    --with-cross) WITH_CROSS=1 ;;
    --collage-bg=*) COLLAGE_BG="${1#*=}" ;;
    --collage-bg) shift; COLLAGE_BG="${1:-}" ;;
    --macos-app=*) MACOS_APP="${1#*=}" ;;
    --macos-app) shift; MACOS_APP="${1:-}" ;;
    --wails-app=*) WAILS_APP="${1#*=}" ;;
    --wails-app) shift; WAILS_APP="${1:-}" ;;
    --ios-udid=*) IOS_UDID="${1#*=}" ;;
    --ios-udid) shift; IOS_UDID="${1:-}" ;;
    --ipad-udid=*) IPAD_UDID="${1#*=}" ;;
    --ipad-udid) shift; IPAD_UDID="${1:-}" ;;
    --android-serial=*) ANDROID_SERIAL="${1#*=}" ;;
    --android-serial) shift; ANDROID_SERIAL="${1:-}" ;;
    --ios-agent-device=*) IOS_AGENT_DEVICE="${1#*=}" ;;
    --ios-agent-device) shift; IOS_AGENT_DEVICE="${1:-}" ;;
    --ipad-agent-device=*) IPAD_AGENT_DEVICE="${1#*=}" ;;
    --ipad-agent-device) shift; IPAD_AGENT_DEVICE="${1:-}" ;;
    --android-agent-device=*) ANDROID_AGENT_DEVICE="${1#*=}" ;;
    --android-agent-device) shift; ANDROID_AGENT_DEVICE="${1:-}" ;;
    --auto-sandbox) AUTO_SANDBOX=1 ;;
    --preset=*) SANDBOX_PRESET="${1#*=}" ;;
    --preset) shift; SANDBOX_PRESET="${1:-}" ;;
    --fixture=*) FIXTURE_PATH="${1#*=}" ;;
    --fixture) shift; FIXTURE_PATH="${1:-}" ;;
    --seed-script=*) SEED_SCRIPT="${1#*=}" ;;
    --seed-script) shift; SEED_SCRIPT="${1:-}" ;;
    --after-route=*) AFTER_ROUTE_SCRIPT="${1#*=}" ;;
    --after-route) shift; AFTER_ROUTE_SCRIPT="${1:-}" ;;
    --build) DO_BUILD=1 ;;
    --bin=*) SANDBOX_BIN="${1#*=}" ;;
    --bin) shift; SANDBOX_BIN="${1:-}" ;;
    --web-dir=*) SANDBOX_WEB_DIR="${1#*=}" ;;
    --web-dir) shift; SANDBOX_WEB_DIR="${1:-}" ;;
    --settle-ms=*) SETTLE_MS="${1#*=}"; SETTLE_MS_EXPLICIT=1 ;;
    --settle-ms) shift; SETTLE_MS="${1:-}"; SETTLE_MS_EXPLICIT=1 ;;
    --keep-sim) KEEP_SIM=1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "ERROR: unknown option: $1" >&2; usage; exit 2 ;;
  esac
  shift
done
if [ -z "$OUT_DIR" ]; then
  echo "ERROR: --out <dir> is required" >&2
  usage
  exit 2
fi
if [ "$AUTO_SANDBOX" -eq 0 ] && [ -z "$URL" ]; then
  echo "ERROR: either --url <url> or --auto-sandbox is required" >&2
  usage
  exit 2
fi
if [ -n "$FIXTURE_PATH" ]; then
  FIXTURE_PATH="$(resolve_abs_path "$FIXTURE_PATH")"
  if [ ! -f "$FIXTURE_PATH" ]; then
    echo "ERROR: --fixture file not found: $FIXTURE_PATH" >&2
    exit 2
  fi
fi
if [ -n "$SEED_SCRIPT" ]; then
  SEED_SCRIPT="$(resolve_abs_path "$SEED_SCRIPT")"
  if [ ! -f "$SEED_SCRIPT" ]; then
    echo "ERROR: --seed-script file not found: $SEED_SCRIPT" >&2
    exit 2
  fi
fi
if [ -n "$AFTER_ROUTE_SCRIPT" ]; then
  AFTER_ROUTE_SCRIPT="$(resolve_abs_path "$AFTER_ROUTE_SCRIPT")"
  if [ ! -f "$AFTER_ROUTE_SCRIPT" ]; then
    echo "ERROR: --after-route script not found: $AFTER_ROUTE_SCRIPT" >&2
    exit 2
  fi
fi
if [ -n "$BASELINE_PATH" ]; then
  BASELINE_PATH="$(resolve_abs_path "$BASELINE_PATH")"
  if [ ! -e "$BASELINE_PATH" ]; then
    echo "ERROR: --baseline path not found: $BASELINE_PATH" >&2
    exit 2
  fi
fi
IFS=',' read -r -a TARGET_ARR <<< "$TARGETS_CSV"
IFS=',' read -r -a _RAW_ROUTES <<< "$ROUTES_CSV"
IFS=',' read -r -a _RAW_THEMES <<< "$THEMES_CSV"
IFS=',' read -r -a _RAW_LANGS <<< "$LANG_CODE"
NORM_TARGETS=()
for _raw_t in ${TARGET_ARR[@]+"${TARGET_ARR[@]}"}; do
  _nt="$(printf '%s' "$_raw_t" | tr '[:upper:]' '[:lower:]' | tr -d '[:space:]')"
  [ -n "$_nt" ] && NORM_TARGETS+=("$_nt")
done
ROUTE_ARR=()
for _r in ${_RAW_ROUTES[@]+"${_RAW_ROUTES[@]}"}; do
  _r="$(printf '%s' "$_r" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')"
  [ -n "$_r" ] && ROUTE_ARR+=("$_r")
done
THEME_ARR=()
for _t in ${_RAW_THEMES[@]+"${_RAW_THEMES[@]}"}; do
  _t="$(printf '%s' "$_t" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')"
  [ -n "$_t" ] && THEME_ARR+=("$_t")
done
LANG_ARR=()
for _l in ${_RAW_LANGS[@]+"${_RAW_LANGS[@]}"}; do
  _l="$(printf '%s' "$_l" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')"
  [ -n "$_l" ] && LANG_ARR+=("$_l")
done
if [ "${#LANG_ARR[@]}" -eq 0 ]; then
  LANG_ARR=("zh-CN")
fi
mkdir -p "$OUT_DIR"
OUT_DIR="$(resolve_abs_path "$OUT_DIR")"
if [ -z "$GALLERY_PATH" ]; then
  GALLERY_PATH="$OUT_DIR/ui_regression_gallery.md"
else
  GALLERY_PATH="$(resolve_abs_path "$GALLERY_PATH")"
fi
if [ -d "/tmp" ] && [ -w "/tmp" ]; then
  RUN_META_DIR="$(mktemp -d "/tmp/pebble-ui-regress-meta-XXXXXX")"
else
  RUN_META_DIR="$(mktemp -d "${TMPDIR:-/tmp}/pebble-ui-regress-meta-XXXXXX")"
fi
AUTO_SANDBOX_DIR=""; SANDBOX_STOPPED=0
cleanup_orchestrator() {
  if [ -n "$AUTO_SANDBOX_DIR" ] && [ "$SANDBOX_STOPPED" -eq 0 ]; then
    "$SANDBOX_SH" stop "$AUTO_SANDBOX_DIR" >/dev/null 2>&1 || true
    SANDBOX_STOPPED=1
  fi
  rm -rf "$RUN_META_DIR"
}
trap cleanup_orchestrator EXIT
if [ "$DO_BUILD" -eq 1 ]; then
  build_requested_targets
fi
if [ "$AUTO_SANDBOX" -eq 1 ]; then
  sb_args=(start --preset="$SANDBOX_PRESET" --json)
  if [ -n "$SANDBOX_BIN" ]; then
    sb_args+=(--bin="$SANDBOX_BIN")
  fi
  if [ -n "$SANDBOX_WEB_DIR" ]; then
    sb_args+=(--web-dir="$SANDBOX_WEB_DIR")
  fi
  if [ -n "$TOKEN" ]; then
    sb_args+=(--token="$TOKEN")
  fi
  if [ -n "$FIXTURE_PATH" ]; then
    sb_args+=(--fixture="$FIXTURE_PATH")
  fi
  if [ -n "$SEED_SCRIPT" ]; then
    sb_args+=(--seed-script="$SEED_SCRIPT")
  fi
  sb_json="$("$SANDBOX_SH" "${sb_args[@]}")"
  {
    IFS= read -r URL || true
    IFS= read -r TOKEN || true
    IFS= read -r AUTO_SANDBOX_DIR || true
  } < <(python3 -c 'import json,sys; d=json.loads(sys.argv[1]); print(d["url"]); print(d.get("token","")); print(d["dir"])' "$sb_json")
fi
URL_PORT="$(parse_url_port "$URL")"
if [ "$URL_PORT" = "3789" ]; then
  echo "ERROR: refusing to run UI regression against default production port 3789 ($URL)" >&2
  exit 1
fi
PIDS=()
RESULT_FILES=()
run_target_sim_locked() {
  local target="$1"; local sim_kind="$2"; local explicit_udid="$3"; local raw_driver="$4"; local result_json="$5"; local captures_jsonl="$RUN_META_DIR/captures_${target}.jsonl"; local lock_file="${SIM_LOCK_PREFIX}-${target}.lock"
  if command -v flock >/dev/null 2>&1; then
    exec 9>"$lock_file"
    if ! flock -w "$SIM_LOCK_WAIT_SECONDS" 9; then
      write_target_result "$result_json" "$target" "skipped" "timed out waiting for local simulator lock ($lock_file)" "none" "$captures_jsonl"
      return 0
    fi
    run_target_sim "$target" "$sim_kind" "$explicit_udid" "$raw_driver" "$result_json" || true
    flock -u 9 2>/dev/null || true
    exec 9>&- 2>/dev/null || true
  else
    run_target_sim "$target" "$sim_kind" "$explicit_udid" "$raw_driver" "$result_json" || true
  fi
}
for target in ${NORM_TARGETS[@]+"${NORM_TARGETS[@]}"}; do
  res_file="$RUN_META_DIR/result_${target}.json"
  RESULT_FILES+=("$res_file")
  case "$target" in
    web)
      run_target_web "$res_file" &
      PIDS+=("$!")
      ;;
    macos)
      run_target_macos "$res_file" &
      PIDS+=("$!")
      ;;
    ios)
      run_target_sim_locked "ios" "iphone" "$IOS_UDID" "$IOS_AGENT_DEVICE" "$res_file" &
      PIDS+=("$!")
      ;;
    ipad)
      run_target_sim_locked "ipad" "ipad" "$IPAD_UDID" "$IPAD_AGENT_DEVICE" "$res_file" &
      PIDS+=("$!")
      ;;
    android)
      run_target_android "$res_file" &
      PIDS+=("$!")
      ;;
    wails)
      run_target_wails "$res_file" &
      PIDS+=("$!")
      ;;
    *)
      write_target_result "$res_file" "$target" "skipped" "unknown target '$target'" "none" "$RUN_META_DIR/empty_${target}.jsonl"
      ;;
  esac
done
if [ "${#PIDS[@]}" -gt 0 ]; then
  for pid in "${PIDS[@]}"; do
    wait "$pid" || true
  done
fi
CLEANUP_SUMMARY="隔离实例保持由调用方管理"
if [ -n "$AUTO_SANDBOX_DIR" ]; then
  "$SANDBOX_SH" stop "$AUTO_SANDBOX_DIR" >/dev/null 2>&1 || true
  SANDBOX_STOPPED=1; CLEANUP_SUMMARY="已自动终止隔离测试服务（端口 ${URL_PORT} 已释放）并清理临时目录"
fi
GIT_COMMIT="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || echo "unknown")"
COMBINED_META="$OUT_DIR/run_meta.json"
PEBBLE_PROV_REPO="$REPO_ROOT" \
PEBBLE_PROV_COMMIT="$GIT_COMMIT" \
PEBBLE_PROV_WEB_DIR="$SANDBOX_WEB_DIR" \
PEBBLE_PROV_MACOS_APP="$MACOS_APP" \
PEBBLE_PROV_WAILS_APP="$WAILS_APP" \
python3 - "$COMBINED_META" "$URL" "$ROUTES_CSV" "$THEMES_CSV" "$LANG_CODE" "$CLEANUP_SUMMARY" ${RESULT_FILES[@]+"${RESULT_FILES[@]}"} <<'PY'
import json, os, sys
from datetime import datetime, timezone
from pathlib import Path

out_file, url, routes_csv, themes_csv, lang, base_cleanup, *res_files = sys.argv[1:]
repo_root = Path(os.environ.get("PEBBLE_PROV_REPO", "."))
git_commit = os.environ.get("PEBBLE_PROV_COMMIT", "unknown") or "unknown"
web_dir_env = os.environ.get("PEBBLE_PROV_WEB_DIR", "").strip()
macos_app_env = os.environ.get("PEBBLE_PROV_MACOS_APP", "").strip()
wails_app_env = os.environ.get("PEBBLE_PROV_WAILS_APP", "").strip()

def fmt_mtime(path: Path) -> str:
    return datetime.fromtimestamp(path.stat().st_mtime, timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")

def detect_artifact_mtime(target: str) -> str:
    candidates: list[Path] = []
    if target == "web":
        wdir = Path(web_dir_env) if web_dir_env else (repo_root / "internal" / "web" / "dist")
        candidates = [wdir / "index.html", wdir]
    elif target == "macos" and macos_app_env:
        app = Path(macos_app_env)
        candidates = [app / "Contents" / "MacOS" / "Pebble", app]
    elif target in ("ios", "ipad"):
        sim_app = repo_root / "build" / "apple-ios-sim" / "Build" / "Products" / "Debug-iphonesimulator" / "Pebble.app"
        candidates = [sim_app / "Pebble", sim_app]
    elif target == "android":
        for variant in ("fastRelease", "release"):
            apk_dir = repo_root / "apps" / "android" / "app" / "build" / "outputs" / "apk" / variant
            if apk_dir.is_dir():
                apks = sorted(apk_dir.glob("*.apk"), key=lambda p: p.stat().st_mtime, reverse=True)
                if apks:
                    candidates.append(apks[0])
                    break
    elif target == "wails" and wails_app_env:
        app = Path(wails_app_env)
        candidates = [app / "Contents" / "MacOS" / "bot-hub-desktop", app]

    for c in candidates:
        if c.exists():
            try:
                return fmt_mtime(c)
            except OSError:
                continue
    return ""

targets = []
cleanup_parts = [base_cleanup]
artifact_mtimes: dict[str, str] = {}

for rf in res_files:
    p = Path(rf)
    if not p.exists():
        continue
    d = json.loads(p.read_text(encoding="utf-8"))
    tname = str(d.get("target", "")).lower()
    mtime = detect_artifact_mtime(tname)
    if mtime:
        artifact_mtimes[tname] = mtime
        d["artifactMtime"] = mtime
    targets.append(d)
    c = str(d.get("cleanup", "")).strip()
    if c and c != "none":
        cleanup_parts.append(f"{d.get('target')}: {c}")

if artifact_mtimes:
    mtime_summary = ", ".join(f"{k}={v}" for k, v in artifact_mtimes.items())
    cleanup_parts.append(f"构建来源：commit {git_commit}（{mtime_summary}）")
else:
    cleanup_parts.append(f"构建来源：commit {git_commit}")

payload = {
    "url": url,
    "routes": [r.strip() for r in routes_csv.split(",") if r.strip()],
    "themes": [t.strip() for t in themes_csv.split(",") if t.strip()],
    "lang": lang,
    "gitCommit": git_commit,
    "artifactMtimes": artifact_mtimes,
    "generatedAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    "cleanupStatus": "；".join(cleanup_parts),
    "targets": targets,
}
Path(out_file).write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
PY
COLLAGE_MANIFEST=""
if [ "$NO_COLLAGE" -eq 0 ] && [ -f "$COLLAGE_PY" ]; then
  COLLAGE_DIR="$OUT_DIR/collages"; COLLAGE_MANIFEST_CAND="$OUT_DIR/collage_manifest.json"
  collage_args=(compose --meta "$COMBINED_META" --out-dir "$COLLAGE_DIR" --manifest "$COLLAGE_MANIFEST_CAND" --bg "$COLLAGE_BG")
  if [ -n "$BASELINE_PATH" ]; then
    collage_args+=(--baseline "$BASELINE_PATH")
  fi
  if [ "$DIFF_PANEL" -eq 1 ]; then
    collage_args+=(--diff-panel)
  fi
  if [ "$ONLY_CHANGED" -eq 1 ]; then
    collage_args+=(--only-changed)
  fi
  if [ "$WITH_CROSS" -eq 1 ]; then
    collage_args+=(--with-cross)
  fi
  collage_py_bin="python3"
  if ! "$collage_py_bin" -c "import PIL" >/dev/null 2>&1 && [ -x "/usr/bin/python3" ] && /usr/bin/python3 -c "import PIL" >/dev/null 2>&1; then
    collage_py_bin="/usr/bin/python3"
  fi
  if "$collage_py_bin" "$COLLAGE_PY" "${collage_args[@]}" >/dev/null 2>&1; then
    COLLAGE_MANIFEST="$COLLAGE_MANIFEST_CAND"
  else
    echo "WARN: collage composition failed; falling back to individual screenshots" >&2
  fi
fi
gal_args=(generate-gallery --meta "$COMBINED_META" --out "$GALLERY_PATH")
if [ -n "$COLLAGE_MANIFEST" ]; then
  gal_args+=(--collage-manifest "$COLLAGE_MANIFEST")
fi
python3 "$SEED_PY" "${gal_args[@]}" >/dev/null
echo "Gallery generated: $GALLERY_PATH"
if [ -n "$COLLAGE_MANIFEST" ] && [ -f "$COLLAGE_MANIFEST" ]; then
  python3 - "$COLLAGE_MANIFEST" <<'PY'
import json, sys
from pathlib import Path
m = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
paths = []
for s in m.get("compareSheets") or []:
    paths.append(("compare", s.get("path", "")))
for s in m.get("crossSheets") or []:
    paths.append(("cross", s.get("path", "")))
for sheets in (m.get("platformSheets") or {}).values():
    for s in sheets:
        paths.append((s.get("kind", "sheet"), s.get("path", "")))
if paths:
    tok = m.get("tokenEstimate") or {}
    tok_note = ""
    if tok.get("rawEstTokens"):
        tok_note = f", est img tokens {tok['rawEstTokens']} -> {tok['collageEstTokens']} (-{tok.get('savedPercent', 0)}%)"
    print(f"Collages generated ({len(paths)} from {m.get('rawCount', 0)} raw{tok_note}):")
    for kind, p in paths:
        print(f"  [{kind}] {p}")
PY
fi
