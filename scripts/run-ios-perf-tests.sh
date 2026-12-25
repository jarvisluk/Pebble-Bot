#!/usr/bin/env bash
# Runs the Pebble iOS Simulator Animation Frame Rate & Hitch Performance Suite
# (`PebbleAnimationHitchUITests`), captures real CADisplayLink frame/hitch metrics
# across all 12 interaction scenarios, prints a summary table, and exports JSON.
#
# Usage:
#   ./scripts/run-ios-perf-tests.sh
#   ./scripts/run-ios-perf-tests.sh --assert-mode strict
#   ./scripts/run-ios-perf-tests.sh --device "iPhone 18 Pro" --out-json /tmp/pebble-ios-perf.json
#   ./scripts/run-ios-perf-tests.sh --only-testing PebbleUITests/PebbleAnimationHitchUITests/test02_KeyboardTapBlankDismissHitch
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$ROOT"

OUT_JSON="/tmp/pebble-ios-perf-baseline.json"
LOG_FILE="/tmp/pebble-ios-perf-xcodebuild.log"
PASS_ARGS=()
HAS_ONLY_TESTING=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --out-json) OUT_JSON="${2:?missing value for --out-json}"; shift 2 ;;
    --log-file) LOG_FILE="${2:?missing value for --log-file}"; shift 2 ;;
    --only-testing) HAS_ONLY_TESTING=1; PASS_ARGS+=("$1" "${2:?missing value for --only-testing}"); shift 2 ;;
    -h|--help)
      sed -n '2,10p' "$0"
      exit 0
      ;;
    *)
      PASS_ARGS+=("$1")
      shift
      ;;
  esac
done

if [ "$HAS_ONLY_TESTING" = "0" ]; then
  PASS_ARGS=(--suite perf ${PASS_ARGS[@]+"${PASS_ARGS[@]}"})
fi

mkdir -p "$(dirname "$OUT_JSON")" "$(dirname "$LOG_FILE")"
: > "$LOG_FILE"

set +e
"$ROOT/scripts/run-ios-ui-tests.sh" ${PASS_ARGS[@]+"${PASS_ARGS[@]}"} 2>&1 | tee "$LOG_FILE"
RC=${PIPESTATUS[0]}
set -e

python3 - "$LOG_FILE" "$OUT_JSON" <<'PYEOF'
import json
import sys
from pathlib import Path

log_path = Path(sys.argv[1])
out_path = Path(sys.argv[2])

reports = []
seen = set()
for line in log_path.read_text(encoding="utf-8", errors="replace").splitlines():
    marker = "PERF_BASELINE_JSON: "
    idx = line.find(marker)
    if idx == -1:
        continue
    raw = line[idx + len(marker):].strip()
    try:
        obj = json.loads(raw)
    except json.JSONDecodeError:
        continue
    sid = obj.get("scenarioId", "")
    if sid and sid not in seen:
        seen.add(sid)
        reports.append(obj)

reports.sort(key=lambda r: r.get("scenarioId", ""))

payload = {
    "schema": "pebble.ios.hitch.baseline.v1",
    "scenarioCount": len(reports),
    "passedCount": sum(1 for r in reports if r.get("passedThresholds")),
    "degradedCount": sum(1 for r in reports if not r.get("passedThresholds")),
    "scenarios": reports,
}
out_path.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

print("\n================ Pebble iOS Animation Hitch Baseline ================")
if not reports:
    print("No PERF_BASELINE_JSON records captured.")
else:
    header = f"{'ID':<8} {'AvgFPS':>6} {'Min.5s':>6} {'P50ms':>6} {'P95ms':>6} {'P99ms':>6} {'Maxms':>6} {'Jank%':>6} {'Hitch/s':>8} {'Status':<16} Scenario"
    print(header)
    print("-" * len(header))
    for r in reports:
        status = "PASS" if r.get("passedThresholds") else "BELOW_THRESH"
        print(
            f"{r['scenarioId']:<8} "
            f"{r['avgFps']:>6.1f} "
            f"{r['minHalfSecFps']:>6.1f} "
            f"{r['p50FrameMs']:>6.1f} "
            f"{r['p95FrameMs']:>6.1f} "
            f"{r['p99FrameMs']:>6.1f} "
            f"{r['maxFrameMs']:>6.1f} "
            f"{r['jankPct']:>6.1f} "
            f"{r['hitchRateMsPerSec']:>8.1f} "
            f"{status:<16} "
            f"{r['scenarioTitle']}"
        )
        if not r.get("passedThresholds") and r.get("thresholdViolations"):
            print(f"         -> violations: {', '.join(r['thresholdViolations'])}")
print(f"Saved JSON baseline to: {out_path}")
PYEOF

exit "$RC"
