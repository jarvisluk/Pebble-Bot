#!/usr/bin/env bash
set -euo pipefail

DURATION=10
OUT_PATH=""
SAMPLE_SEC=2
PEBBLE_BIN="/Applications/Pebble.app/Contents/MacOS/Pebble"

usage() {
  cat <<'EOF'
Usage: scripts/bench-mac-energy.sh [--duration <sec>] [--out <json>] [--sample-sec <sec>] [--binary <path>]

Samples Pebble main process and WindowServer energy metrics on macOS:
  - CPU%, Idle Wakeups (IDLEW), Energy Impact (POWER), MEM via `top -l`
  - Power source (AC/Battery) via `pmset -g batt`
  - Power assertions summary via `pmset -g assertions`
  - Short `sample` hotspot frame summary for Pebble main PID
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --duration)
      DURATION="${2:-}"
      shift 2
      ;;
    --out)
      OUT_PATH="${2:-}"
      shift 2
      ;;
    --sample-sec)
      SAMPLE_SEC="${2:-}"
      shift 2
      ;;
    --binary)
      PEBBLE_BIN="${2:-}"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown argument: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if ! [[ "$DURATION" =~ ^[0-9]+$ ]] || [[ "$DURATION" -lt 1 ]]; then
  echo "ERROR: --duration must be a positive integer" >&2
  exit 1
fi
if ! [[ "$SAMPLE_SEC" =~ ^[0-9]+$ ]] || [[ "$SAMPLE_SEC" -lt 0 ]]; then
  echo "ERROR: --sample-sec must be a non-negative integer" >&2
  exit 1
fi

PEBBLE_PID="$(pgrep -f "$PEBBLE_BIN" | head -n 1 || true)"
if [[ -z "$PEBBLE_PID" ]]; then
  PEBBLE_PID="$(pgrep -x Pebble | head -n 1 || true)"
fi
WS_PID="$(pgrep -x WindowServer | head -n 1 || true)"

if [[ -z "$PEBBLE_PID" ]]; then
  echo "ERROR: Pebble process not found ($PEBBLE_BIN)" >&2
  exit 1
fi
if [[ -z "$WS_PID" ]]; then
  echo "ERROR: WindowServer process not found" >&2
  exit 1
fi

TOP_FILE="$(mktemp -t pebble_energy_top.XXXXXX)"
BATT_FILE="$(mktemp -t pebble_energy_batt.XXXXXX)"
ASSERT_FILE="$(mktemp -t pebble_energy_assert.XXXXXX)"
SAMPLE_FILE="$(mktemp -t pebble_energy_sample.XXXXXX)"
trap 'rm -f "$TOP_FILE" "$BATT_FILE" "$ASSERT_FILE" "$SAMPLE_FILE"' EXIT

pmset -g batt >"$BATT_FILE" 2>&1 || true
pmset -g assertions >"$ASSERT_FILE" 2>&1 || true

# Run top with 1 warmup frame + DURATION frames at 1s interval
TOP_SAMPLES=$((DURATION + 1))
if [[ "$SAMPLE_SEC" -gt 0 ]]; then
  sample "$PEBBLE_PID" "$SAMPLE_SEC" 1 -file "$SAMPLE_FILE" >/dev/null 2>&1 &
  SAMPLE_PID=$!
else
  SAMPLE_PID=""
fi

top -l "$TOP_SAMPLES" -s 1 -stats pid,command,cpu,idlew,power,mem -pid "$PEBBLE_PID" -pid "$WS_PID" >"$TOP_FILE" 2>&1

if [[ -n "$SAMPLE_PID" ]]; then
  wait "$SAMPLE_PID" || true
fi

export PEBBLE_PID WS_PID DURATION SAMPLE_SEC TOP_FILE BATT_FILE ASSERT_FILE SAMPLE_FILE OUT_PATH

python3 - <<'PY'
import json
import os
import re
from datetime import datetime, timezone

pebble_pid = os.environ["PEBBLE_PID"].strip()
ws_pid = os.environ["WS_PID"].strip()
duration = int(os.environ["DURATION"])
sample_sec = int(os.environ["SAMPLE_SEC"])
out_path = os.environ.get("OUT_PATH", "").strip()

def read_text(path):
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as f:
            return f.read()
    except OSError:
        return ""

top_text = read_text(os.environ["TOP_FILE"])
batt_text = read_text(os.environ["BATT_FILE"])
assert_text = read_text(os.environ["ASSERT_FILE"])
sample_text = read_text(os.environ["SAMPLE_FILE"])

# Parse top frames (skip first warmup frame)
blocks = re.split(r"(?=^Processes:)", top_text, flags=re.M)
blocks = [b for b in blocks if b.strip().startswith("Processes:")]
valid_blocks = blocks[1:] if len(blocks) > 1 else blocks

def init_proc(pid, name):
    return {
        "pid": int(pid),
        "command": name,
        "samples": 0,
        "cpu_pct_values": [],
        "idlew_values": [],
        "power_values": [],
        "mem_last": "",
    }

procs = {
    pebble_pid: init_proc(pebble_pid, "Pebble"),
    ws_pid: init_proc(ws_pid, "WindowServer"),
}
load_avgs = []
sys_idle_values = []

row_re = re.compile(r"^\s*(\d+)\s+(\S+)\s+([0-9.]+)\s+([0-9]+)\+?\s+([0-9.]+)\s+(\S+)")
load_re = re.compile(r"Load Avg:\s*([0-9.]+),\s*([0-9.]+),\s*([0-9.]+)")
idle_re = re.compile(r"CPU usage:.*?([0-9.]+)%\s*idle")

for blk in valid_blocks:
    m_load = load_re.search(blk)
    if m_load:
        load_avgs.append([float(m_load.group(1)), float(m_load.group(2)), float(m_load.group(3))])
    m_idle = idle_re.search(blk)
    if m_idle:
        sys_idle_values.append(float(m_idle.group(1)))
    in_table = False
    for line in blk.splitlines():
        if line.strip().startswith("PID ") and "IDLEW" in line:
            in_table = True
            continue
        if not in_table:
            continue
        m = row_re.match(line)
        if not m:
            continue
        pid, cmd, cpu, idlew, power, mem = m.groups()
        if pid not in procs:
            continue
        p = procs[pid]
        p["command"] = cmd
        p["samples"] += 1
        p["cpu_pct_values"].append(float(cpu))
        p["idlew_values"].append(int(idlew))
        p["power_values"].append(float(power))
        p["mem_last"] = mem

def summarize_proc(p):
    cpus = p["cpu_pct_values"]
    idlews = p["idlew_values"]
    powers = p["power_values"]
    idlew_delta = (idlews[-1] - idlews[0]) if len(idlews) >= 2 else 0
    return {
        "pid": p["pid"],
        "command": p["command"],
        "samples": p["samples"],
        "cpu_pct_avg": round(sum(cpus) / len(cpus), 2) if cpus else 0.0,
        "cpu_pct_max": round(max(cpus), 2) if cpus else 0.0,
        "cpu_pct_min": round(min(cpus), 2) if cpus else 0.0,
        "energy_impact_avg": round(sum(powers) / len(powers), 2) if powers else 0.0,
        "energy_impact_max": round(max(powers), 2) if powers else 0.0,
        "idle_wakeups_start": idlews[0] if idlews else 0,
        "idle_wakeups_end": idlews[-1] if idlews else 0,
        "idle_wakeups_delta": idlew_delta,
        "idle_wakeups_per_sec": round(idlew_delta / max(1, duration), 2),
        "mem": p["mem_last"],
    }

# Parse battery / power source
power_source = "Unknown"
if "AC Power" in batt_text:
    power_source = "AC"
elif "Battery Power" in batt_text:
    power_source = "Battery"
batt_pct = None
m_pct = re.search(r"(\d+)%", batt_text)
if m_pct:
    batt_pct = int(m_pct.group(1))
batt_state = ""
if "charging" in batt_text:
    batt_state = "charging"
elif "discharging" in batt_text:
    batt_state = "discharging"
elif "charged" in batt_text:
    batt_state = "charged"

# Parse pmset assertions
assertion_status = {}
in_status = False
pebble_assertions = []
total_owned_assertions = 0
for line in assert_text.splitlines():
    s = line.strip()
    if s.startswith("Assertion status system-wide:"):
        in_status = True
        continue
    if s.startswith("Listed by owning process:"):
        in_status = False
        continue
    if in_status and s:
        parts = s.split()
        if len(parts) >= 2 and parts[-1].isdigit():
            assertion_status[parts[0]] = int(parts[-1])
    elif s.startswith("pid "):
        total_owned_assertions += 1
        if "Pebble" in s or f"pid {pebble_pid}(" in s:
            pebble_assertions.append(s)

# Parse sample hotspot frames
hotspots = []
in_sort_top = False
for line in sample_text.splitlines():
    if "Sort by top of stack" in line:
        in_sort_top = True
        continue
    if in_sort_top:
        s = line.strip()
        if not s:
            if hotspots:
                break
            continue
        m_hs = re.match(r"^(.+?)\s+(\d+)$", s)
        if m_hs:
            hotspots.append({"frame": m_hs.group(1).strip(), "samples": int(m_hs.group(2))})
            if len(hotspots) >= 12:
                break

result = {
    "schema_version": 1,
    "timestamp": datetime.now(timezone.utc).isoformat(),
    "duration_sec": duration,
    "sample_sec": sample_sec,
    "power": {
        "source": power_source,
        "battery_pct": batt_pct,
        "battery_state": batt_state,
        "raw": batt_text.strip(),
    },
    "system": {
        "load_avg_last": load_avgs[-1] if load_avgs else None,
        "cpu_idle_pct_avg": round(sum(sys_idle_values) / len(sys_idle_values), 2) if sys_idle_values else None,
        "sample_frames": len(valid_blocks),
    },
    "pebble": summarize_proc(procs[pebble_pid]),
    "window_server": summarize_proc(procs[ws_pid]),
    "assertions": {
        "status": assertion_status,
        "total_owned_count": total_owned_assertions,
        "pebble_owned": pebble_assertions,
    },
    "pebble_sample_hotspots": hotspots,
}

payload = json.dumps(result, indent=2, ensure_ascii=False)
if out_path:
    os.makedirs(os.path.dirname(os.path.abspath(out_path)), exist_ok=True)
    with open(out_path, "w", encoding="utf-8") as f:
        f.write(payload + "\n")
    print(f"Wrote energy snapshot to {out_path}")
else:
    print(payload)
PY
