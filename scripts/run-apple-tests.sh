#!/usr/bin/env bash
# Compiles and executes pure-logic / contract standalone @main Swift tests under apps/apple/Tests/.
# Designed to run fast and deterministically on both macOS dev machines and GitHub Actions CI.
#
# Environment knobs:
#   PEBBLE_SWIFT_OPT=-Onone   Compiler optimization level (default: -Onone for fast CI compile)
#   PEBBLE_APPLE_TEST_JOBS=N  Parallel compilation/execution workers (default: 4)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

SUITE="${1:-contracts}"
case "$SUITE" in
  --suite=*) SUITE="${SUITE#--suite=}" ;;
esac

if ! command -v swiftc >/dev/null 2>&1; then
  echo "[apple-tests] ERROR: swiftc not found in PATH" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/pebble-apple-tests.XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

SWIFT_OPT="${PEBBLE_SWIFT_OPT:--Onone}"
JOBS="${PEBBLE_APPLE_TEST_JOBS:-4}"

cat > "$TMP_DIR/stub_lan.swift" << 'EOF'
import Foundation
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
EOF

cat > "$TMP_DIR/stub_iso.swift" << 'EOF'
import Foundation
func parseISO(_ raw: String?) -> Date? {
    guard let raw, !raw.isEmpty else { return nil }
    return ISO8601DateFormatter().date(from: raw)
}
EOF

cat > "$TMP_DIR/stub_L.swift" << 'EOF'
import Foundation
enum L {
    static func t(_ key: String) -> String { key }
    static func t(_ key: String, _ args: [String: Any]) -> String { key }
}
EOF

# Each entry: NAME|src1 src2 ...
# Tokens @LAN, @ISO, @L expand to the temp standalone stubs above.
CONTRACT_TESTS=(
  "AttachmentPickerTests|apps/apple/Tests/AttachmentPickerTests.swift apps/apple/Pebble/AttachmentPickerLogic.swift"
  "BotListLayoutTests|apps/apple/Tests/BotListLayoutTests.swift apps/apple/Pebble/BotListLayout.swift apps/apple/Pebble/Models.swift @LAN"
  "ChatSearchTests|apps/apple/Tests/ChatSearchTests.swift apps/apple/Pebble/Chat/ChatSearchLogic.swift"
  "DeepLinkRouteTests|apps/apple/Tests/DeepLinkRouteTests.swift apps/apple/Pebble/DeepLinkRoute.swift"
  "DesktopFullscreenTests|apps/apple/Tests/DesktopFullscreenTests.swift apps/apple/Pebble/Stage/StageState.swift apps/apple/Pebble/Models.swift @LAN @ISO @L"
  "DesktopV2ConformanceTests|apps/apple/Tests/DesktopV2ConformanceTests.swift apps/apple/Pebble/DesktopV2Protocol.swift apps/apple/Pebble/DesktopV2WireCore.swift"
  "KeyboardAvoidanceTests|apps/apple/Tests/KeyboardAvoidanceTests.swift apps/apple/Pebble/KeyboardAvoidance.swift"
  "MacMenuBarTests|apps/apple/Tests/MacMenuBarTests.swift apps/apple/Pebble/MacMenuBarPlanner.swift apps/apple/Pebble/LiveActivityPlanner.swift apps/apple/Pebble/Models.swift @LAN"
  "MeshContractTests|apps/apple/Tests/MeshContractTests.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "PebbleCoreGoldenTests|apps/apple/Tests/PebbleCoreGoldenTests.swift apps/apple/Pebble/PebbleCore.swift"
  "QuotaAnalyticsTests|apps/apple/Tests/QuotaAnalyticsTests.swift apps/apple/Pebble/Settings/QuotaCycleCurve.swift"
  "RoutineContractTests|apps/apple/Tests/RoutineContractTests.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "StreamSyncTests|apps/apple/Tests/StreamSyncTests.swift apps/apple/Pebble/Store/StreamSyncHelpers.swift"
)

if [[ "$SUITE" != "contracts" && "$SUITE" != "all" ]]; then
  echo "[apple-tests] ERROR: unknown suite '$SUITE' (expected: contracts | all)" >&2
  exit 1
fi

PYTHON_BIN="python3"
TMP_DIR="$TMP_DIR" SWIFT_OPT="$SWIFT_OPT" JOBS="$JOBS" TESTS_SPEC="$(printf '%s\n' "${CONTRACT_TESTS[@]}")" "$PYTHON_BIN" - << 'PYEOF'
import os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor, as_completed

tmp_dir = os.environ["TMP_DIR"]
swift_opt = os.environ["SWIFT_OPT"]
jobs = max(1, int(os.environ["JOBS"]))

stub_map = {
    "@LAN": os.path.join(tmp_dir, "stub_lan.swift"),
    "@ISO": os.path.join(tmp_dir, "stub_iso.swift"),
    "@L": os.path.join(tmp_dir, "stub_L.swift"),
}

specs = []
for line in os.environ["TESTS_SPEC"].splitlines():
    line = line.strip()
    if not line:
        continue
    name, raw_srcs = line.split("|", 1)
    srcs = [stub_map.get(s, s) for s in raw_srcs.split()]
    specs.append((name, srcs))

def run_one(spec):
    name, srcs = spec
    out_bin = os.path.join(tmp_dir, name)
    t0 = time.monotonic()
    cp = subprocess.run(
        ["swiftc", swift_opt, "-parse-as-library"] + srcs + ["-o", out_bin],
        capture_output=True,
        text=True,
    )
    if cp.returncode != 0:
        return (name, False, time.monotonic() - t0, "compile", cp.stderr or cp.stdout)
    rp = subprocess.run([out_bin], capture_output=True, text=True, timeout=60)
    dt = time.monotonic() - t0
    if rp.returncode != 0:
        return (name, False, dt, "run", (rp.stdout or "") + (rp.stderr or ""))
    last_line = (rp.stdout.strip().splitlines() or ["ok"])[-1]
    return (name, True, dt, "pass", last_line)

print(f"[apple-tests] Running {len(specs)} Swift contract tests (opt={swift_opt}, jobs={jobs})...")
results = []
with ThreadPoolExecutor(max_workers=jobs) as ex:
    futs = [ex.submit(run_one, s) for s in specs]
    for fut in as_completed(futs):
        results.append(fut.result())

results.sort(key=lambda r: r[0])
failed = 0
for name, ok, dt, stage, msg in results:
    if ok:
        print(f"  [PASS] {name} ({dt:.1f}s) — {msg}")
    else:
        failed += 1
        print(f"  [FAIL] {name} ({stage}, {dt:.1f}s):", file=sys.stderr)
        for line in msg.splitlines()[:40]:
            print(f"    {line}", file=sys.stderr)

print(f"[apple-tests] Summary: {len(results) - failed} passed, {failed} failed")
sys.exit(1 if failed else 0)
PYEOF
