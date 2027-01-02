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
  --filter=*) SUITE="${SUITE#--filter=}" ;;
esac

if [[ "$SUITE" != "contracts" && "$SUITE" != "all" && "$SUITE" != "voice" ]]; then
  echo "[apple-tests] ERROR: unknown suite '$SUITE' (expected: contracts | all | voice)" >&2
  exit 1
fi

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

cat > "$TMP_DIR/stub_fast_epoch.swift" << 'EOF'
import Foundation
func fastEpochMs(_ iso: String?) -> Int64? {
    guard let iso, !iso.isEmpty, let d = parseISO(iso) else { return nil }
    return Int64(d.timeIntervalSince1970 * 1000.0)
}
EOF

cat > "$TMP_DIR/stub_json_codec.swift" << 'EOF'
import Foundation
enum SharedJSONCodec {
    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        try JSONDecoder().decode(type, from: data)
    }
    static func encode<T: Encodable>(_ value: T) throws -> Data {
        try JSONEncoder().encode(value)
    }
}
EOF

cat > "$TMP_DIR/stub_chat_cache.swift" << 'EOF'
import Foundation
enum ConnState { case idle, connecting, connected, unauthorized, error }
func shouldShowConnectionGate(managedMode: Bool, hasActiveServer: Bool, connState: ConnState) -> Bool {
    if managedMode { return connState == .unauthorized }
    return !hasActiveServer || connState == .unauthorized
}
func shouldShowMacSetup(isRegressionMode: Bool, ephemeralPrefs: Bool, hasReceivedStatus: Bool, snapshotMode: String, lastConfiguredMode: String) -> Bool {
    if isRegressionMode || ephemeralPrefs { return false }
    if hasReceivedStatus { return snapshotMode.isEmpty }
    return lastConfiguredMode.isEmpty
}
func fastEpochMs(_ iso: String?) -> Int64? {
    guard let iso, !iso.isEmpty, let d = parseISO(iso) else { return nil }
    return Int64(d.timeIntervalSince1970 * 1000.0)
}
enum SharedJSONCodec {
    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        try JSONDecoder().decode(type, from: data)
    }
    static func encode<T: Encodable>(_ value: T) throws -> Data {
        try JSONEncoder().encode(value)
    }
}
EOF

if [[ "$SUITE" != "voice" ]]; then
python3 - apps/apple/Pebble/API.swift "$TMP_DIR/extracted_hub_error.swift" << 'PYEOF'
import sys
src_path, dst_path = sys.argv[1], sys.argv[2]
with open(src_path, "r", encoding="utf-8") as f:
    text = f.read()
start_marker = "struct HubError: LocalizedError, Equatable {"
end_marker = "\nfunc isCancellationError("
s = text.find(start_marker)
e = text.find(end_marker, s if s != -1 else 0)
if s == -1 or e == -1:
    sys.exit(f"[apple-tests] ERROR: failed to extract HubError from {src_path}")
with open(dst_path, "w", encoding="utf-8") as f:
    f.write("import Foundation\n\n" + text[s:e] + "\n")
PYEOF

python3 - apps/apple/Pebble/Platform.swift "$TMP_DIR/extracted_desktop_window_sizing.swift" << 'PYEOF'
import sys
src_path, dst_path = sys.argv[1], sys.argv[2]
with open(src_path, "r", encoding="utf-8") as f:
    text = f.read()
start_marker = "enum DesktopWindowSizing {"
end_marker = "#if os(macOS)\nprivate final class MacDesktopWindowFitView"
s = text.find(start_marker)
e = text.find(end_marker, s if s != -1 else 0)
if s == -1 or e == -1:
    sys.exit(f"[apple-tests] ERROR: failed to extract DesktopWindowSizing from {src_path}")
with open(dst_path, "w", encoding="utf-8") as f:
    f.write("#if os(macOS)\nimport AppKit\n#endif\nimport CoreGraphics\nimport Foundation\n\n" + text[s:e])
PYEOF

python3 - apps/apple/Pebble/Platform.swift "$TMP_DIR/extracted_visibility_policy.swift" << 'PYEOF'
import sys
src_path, dst_path = sys.argv[1], sys.argv[2]
with open(src_path, "r", encoding="utf-8") as f:
    text = f.read()
start_marker = "struct PebbleVisibilitySnapshot: Equatable, Sendable {"
end_marker = "\nfunc platformReleaseMallocMemory()"
s = text.find(start_marker)
e = text.find(end_marker, s if s != -1 else 0)
if s == -1 or e == -1:
    sys.exit(f"[apple-tests] ERROR: failed to extract PebbleVisibilityPolicy from {src_path}")
with open(dst_path, "w", encoding="utf-8") as f:
    f.write("import Foundation\n\n" + text[s:e] + "\n")
PYEOF

python3 - apps/apple/Pebble/Chat/MessageBubble.swift "$TMP_DIR/extracted_bubble_row_layout.swift" << 'PYEOF'
import sys
src_path, dst_path = sys.argv[1], sys.argv[2]
with open(src_path, "r", encoding="utf-8") as f:
    text = f.read()
start_marker = "struct ChatBubbleRowLayout: Layout {"
end_marker = "\nprivate struct ChatBubbleSurface"
s = text.find(start_marker)
e = text.find(end_marker, s if s != -1 else 0)
if s == -1 or e == -1:
    sys.exit(f"[apple-tests] ERROR: failed to extract ChatBubbleRowLayout from {src_path}")
with open(dst_path, "w", encoding="utf-8") as f:
    f.write("import SwiftUI\n\n" + text[s:e] + "\n")
PYEOF

python3 - apps/apple/Pebble/Chat/ChatPromptCards.swift "$TMP_DIR/extracted_approval_expiry.swift" << 'PYEOF'
import sys
src_path, dst_path = sys.argv[1], sys.argv[2]
with open(src_path, "r", encoding="utf-8") as f:
    text = f.read()
start_marker = "private let approvalExpiryFormatter: ISO8601DateFormatter = {"
end_marker = "\nprivate struct BoundedExpiryTimelineSchedule: TimelineSchedule {"
s = text.find(start_marker)
e = text.find(end_marker, s if s != -1 else 0)
if s == -1 or e == -1:
    sys.exit(f"[apple-tests] ERROR: failed to extract ApprovalExpiryLogic from {src_path}")
with open(dst_path, "w", encoding="utf-8") as f:
    f.write("import Foundation\n\n" + text[s:e] + "\n")
PYEOF
fi

# Each entry: NAME|src1 src2 ...
# Tokens @LAN, @ISO, @L, @CHAT_CACHE, @HUB_ERROR, @WINDOW_SIZING, @BUBBLE_ROW_LAYOUT, @APPROVAL_EXPIRY expand to temp standalone stubs/extracts above.
CONTRACT_TESTS=(
  "ApprovalExpiryTests|apps/apple/Tests/ApprovalExpiryTests.swift @APPROVAL_EXPIRY"
  "AttachmentPickerTests|apps/apple/Tests/AttachmentPickerTests.swift apps/apple/Pebble/AttachmentPickerLogic.swift"
  "BotListLayoutTests|apps/apple/Tests/BotListLayoutTests.swift apps/apple/Pebble/BotListLayout.swift apps/apple/Pebble/Models.swift @LAN"
  "ChatHistoryCacheTests|apps/apple/Tests/ChatHistoryCacheTests.swift apps/apple/Pebble/Store/ChatHistoryCache.swift apps/apple/Pebble/Store/MessageOutboxStore.swift apps/apple/Pebble/Models.swift @LAN @ISO @CHAT_CACHE @HUB_ERROR"
  "ChatRoundtripInteractionTests|apps/apple/Tests/ChatRoundtripInteractionTests.swift apps/apple/Pebble/Models.swift apps/apple/Pebble/Store/StoreHelpers.swift apps/apple/Pebble/Store/SSEEventDecoder.swift apps/apple/Pebble/Store/ChatHistoryCache.swift apps/apple/Pebble/Store/MessageOutboxStore.swift apps/apple/Pebble/Chat/ChatSearchLogic.swift @FAST_EPOCH @HUB_ERROR"
  "ChatRoundtripStressBenchTests|apps/apple/Tests/ChatRoundtripStressBenchTests.swift apps/apple/Pebble/Models.swift apps/apple/Pebble/Store/StoreHelpers.swift apps/apple/Pebble/Store/SSEEventDecoder.swift apps/apple/Pebble/Store/ChatHistoryCache.swift apps/apple/Pebble/Store/MessageOutboxStore.swift apps/apple/Pebble/Chat/ChatSearchLogic.swift apps/apple/Pebble/Theme.swift apps/apple/Pebble/PebbleCore.swift apps/apple/Pebble/Markdown.swift apps/apple/Pebble/Markdown/MarkdownParser.swift apps/apple/Pebble/Markdown/MarkdownInline.swift apps/apple/Pebble/Markdown/MarkdownMath.swift apps/apple/Pebble/Markdown/WorkspaceLinkResolver.swift apps/apple/Pebble/PlatformMarkdownSelection.swift @FAST_EPOCH @HUB_ERROR @BUBBLE_ROW_LAYOUT"
  "ChatSearchTests|apps/apple/Tests/ChatSearchTests.swift apps/apple/Pebble/Chat/ChatSearchLogic.swift"
  "ClientUpdatePolicyTests|apps/apple/Tests/ClientUpdatePolicyTests.swift apps/apple/Pebble/Store/ClientUpdatePolicy.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "ConnectionHintResilienceTests|apps/apple/Tests/ConnectionHintResilienceTests.swift"
  "DesktopLocalAuthResilienceTests|apps/apple/Tests/DesktopLocalAuthResilienceTests.swift"
  "ProfileRouteHintsTests|apps/apple/Tests/ProfileRouteHintsTests.swift apps/apple/Pebble/Store/StreamSyncHelpers.swift apps/apple/Pebble/PebbleEndpointRacer.swift"
  "DeepLinkRouteTests|apps/apple/Tests/DeepLinkRouteTests.swift apps/apple/Pebble/DeepLinkRoute.swift"
  "DesktopFullscreenTests|apps/apple/Tests/DesktopFullscreenTests.swift apps/apple/Pebble/Stage/StageState.swift apps/apple/Pebble/Models.swift @LAN @ISO @L"
  "DesktopStreamTelemetryTests|apps/apple/Tests/DesktopStreamTelemetryTests.swift apps/apple/Pebble/H264StreamView.swift apps/apple/Pebble/DesktopControlClient.swift apps/apple/Pebble/DesktopControlCore.swift apps/apple/Pebble/DesktopV2Protocol.swift apps/apple/Pebble/DesktopV2WireCore.swift apps/apple/Pebble/DesktopAdaptiveInput.swift apps/apple/Pebble/DesktopStreamPrewarm.swift apps/apple/Pebble/DesktopTelemetryDetail.swift apps/apple/Pebble/DesktopQoSController.swift"
  "DesktopV2ConformanceTests|apps/apple/Tests/DesktopV2ConformanceTests.swift apps/apple/Pebble/DesktopV2Protocol.swift apps/apple/Pebble/DesktopV2WireCore.swift"
  "DesktopWindowSizingTests|apps/apple/Tests/DesktopWindowSizingTests.swift @WINDOW_SIZING"
  "I18nRuntimeTests|apps/apple/Tests/I18nRuntimeTests.swift apps/apple/Pebble/Models.swift apps/apple/Pebble/Store/StoreHelpers.swift apps/apple/Pebble/Store/ChatHistoryCache.swift apps/apple/Pebble/Store/MessageOutboxStore.swift @LAN @FAST_EPOCH @JSON_CODEC @HUB_ERROR"
  "ImageGalleryContractTests|apps/apple/Tests/ImageGalleryContractTests.swift apps/apple/Pebble/Models.swift apps/apple/Pebble/Store/StoreHelpers.swift apps/apple/Pebble/Store/ChatHistoryCache.swift apps/apple/Pebble/Store/MessageOutboxStore.swift @LAN @FAST_EPOCH @JSON_CODEC @HUB_ERROR"
  "IOSComplianceContractTests|apps/apple/Tests/IOSComplianceContractTests.swift apps/apple/Pebble/Theme.swift apps/apple/Pebble/PebbleCore.swift"
  "KeyboardAvoidanceTests|apps/apple/Tests/KeyboardAvoidanceTests.swift apps/apple/Pebble/KeyboardAvoidance.swift"
  "LiveActivityV2Tests|apps/apple/Tests/LiveActivityV2Tests.swift apps/apple/Pebble/LiveActivityPlanner.swift apps/apple/Shared/PebbleActivityAttributes.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "LiveTurnGoldenTests|apps/apple/Tests/LiveTurnGoldenTests.swift"
  "MacBackgroundLifecycleTests|apps/apple/Tests/MacBackgroundLifecycleTests.swift @VISIBILITY_POLICY"
  "MacSingleInstanceGuardTests|apps/apple/Tests/MacSingleInstanceGuardTests.swift apps/apple/Pebble/MacSingleInstanceGuard.swift"
  "MacWindowFrameStoreTests|apps/apple/Tests/MacWindowFrameStoreTests.swift apps/apple/Pebble/MacWindowFrameStore.swift"
  "MacMenuBarTests|apps/apple/Tests/MacMenuBarTests.swift apps/apple/Pebble/MacMenuBarPlanner.swift apps/apple/Pebble/LiveActivityPlanner.swift apps/apple/Pebble/Models.swift @LAN"
  "MeshContractTests|apps/apple/Tests/MeshContractTests.swift apps/apple/Pebble/Models.swift apps/apple/Pebble/PebbleMeshPairing.swift apps/apple/Pebble/LANDiscoveryBrowser.swift @LAN @ISO"
  "NotificationAvatarTests|apps/apple/Tests/NotificationAvatarTests.swift apps/apple/Shared/PebbleBotNotificationAvatar.swift apps/apple/Pebble/PebbleCore.swift"
  "PastedTextAttachmentTests|apps/apple/Tests/PastedTextAttachmentTests.swift apps/apple/Pebble/Chat/PastedTextAttachment.swift"
  "PebbleCoreGoldenTests|apps/apple/Tests/PebbleCoreGoldenTests.swift apps/apple/Pebble/PebbleCore.swift"
  "QuotaAccountMergeTests|apps/apple/Tests/QuotaAccountMergeTests.swift apps/apple/Pebble/Settings/QuotaAccountMerge.swift apps/apple/Pebble/Settings/QuotaCycleCurve.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "QuotaAnalyticsTests|apps/apple/Tests/QuotaAnalyticsTests.swift apps/apple/Pebble/Settings/QuotaCycleCurve.swift"
  "RoutineContractTests|apps/apple/Tests/RoutineContractTests.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "SettingsPlanATests|apps/apple/Tests/SettingsPlanATests.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "SplitColumnLayoutTests|apps/apple/Tests/SplitColumnLayoutTests.swift apps/apple/Pebble/SplitColumnLayoutPolicy.swift apps/apple/Pebble/MacWindowFrameStore.swift"
  "StreamSyncTests|apps/apple/Tests/StreamSyncTests.swift apps/apple/Pebble/Store/StreamSyncHelpers.swift"
  "TailscaleMobileTests|apps/apple/Tests/TailscaleMobileTests.swift apps/apple/Pebble/Store/TailscaleMobileHelpers.swift"
  "VaultDedupHelpersTests|apps/apple/Tests/VaultDedupHelpersTests.swift apps/apple/Pebble/Settings/VaultDedupHelpers.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "VaultOTPTests|apps/apple/Tests/VaultOTPTests.swift apps/apple/Pebble/Models.swift @LAN @ISO"
  "VoiceInputTests|apps/apple/Tests/VoiceInputTests.swift apps/apple/Pebble/Voice/VoicePolishModels.swift apps/apple/Pebble/Voice/VoiceSettings.swift apps/apple/Pebble/Voice/VoiceModelCatalog.swift apps/apple/Pebble/Voice/VoiceModelManager.swift apps/apple/Pebble/Voice/VoiceAudioCaptureSource.swift apps/apple/Pebble/Voice/SystemSpeechEngine.swift apps/apple/Pebble/Voice/LocalQwenASREngine.swift apps/apple/Pebble/Voice/CustomAPISpeechEngine.swift apps/apple/Pebble/Voice/VoiceInputController.swift"
  "VoiceModelManagerTests|apps/apple/Tests/VoiceModelManagerTests.swift apps/apple/Pebble/Voice/VoicePolishModels.swift apps/apple/Pebble/Voice/VoiceSettings.swift apps/apple/Pebble/Voice/VoiceModelCatalog.swift apps/apple/Pebble/Voice/VoiceModelManager.swift"
  "WorktreeContractTests|apps/apple/Tests/WorktreeContractTests.swift apps/apple/Pebble/Models.swift @LAN @ISO @HUB_ERROR"
)

if [[ "$SUITE" == "voice" ]]; then
  SELECTED_TESTS=(
    "VoiceInputTests|apps/apple/Tests/VoiceInputTests.swift apps/apple/Pebble/Voice/VoicePolishModels.swift apps/apple/Pebble/Voice/VoiceSettings.swift apps/apple/Pebble/Voice/VoiceModelCatalog.swift apps/apple/Pebble/Voice/VoiceModelManager.swift apps/apple/Pebble/Voice/VoiceAudioCaptureSource.swift apps/apple/Pebble/Voice/SystemSpeechEngine.swift apps/apple/Pebble/Voice/LocalQwenASREngine.swift apps/apple/Pebble/Voice/CustomAPISpeechEngine.swift apps/apple/Pebble/Voice/VoiceInputController.swift"
    "VoiceModelManagerTests|apps/apple/Tests/VoiceModelManagerTests.swift apps/apple/Pebble/Voice/VoicePolishModels.swift apps/apple/Pebble/Voice/VoiceSettings.swift apps/apple/Pebble/Voice/VoiceModelCatalog.swift apps/apple/Pebble/Voice/VoiceModelManager.swift"
  )
else
  SELECTED_TESTS=("${CONTRACT_TESTS[@]}")
fi

PYTHON_BIN="python3"
TMP_DIR="$TMP_DIR" SWIFT_OPT="$SWIFT_OPT" JOBS="$JOBS" TESTS_SPEC="$(printf '%s\n' "${SELECTED_TESTS[@]}")" "$PYTHON_BIN" - << 'PYEOF'
import os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor, as_completed

tmp_dir = os.environ["TMP_DIR"]
swift_opt = os.environ["SWIFT_OPT"]
jobs = max(1, int(os.environ["JOBS"]))

stub_map = {
    "@LAN": os.path.join(tmp_dir, "stub_lan.swift"),
    "@ISO": os.path.join(tmp_dir, "stub_iso.swift"),
    "@L": os.path.join(tmp_dir, "stub_L.swift"),
    "@CHAT_CACHE": os.path.join(tmp_dir, "stub_chat_cache.swift"),
    "@FAST_EPOCH": os.path.join(tmp_dir, "stub_fast_epoch.swift"),
    "@JSON_CODEC": os.path.join(tmp_dir, "stub_json_codec.swift"),
    "@HUB_ERROR": os.path.join(tmp_dir, "extracted_hub_error.swift"),
    "@WINDOW_SIZING": os.path.join(tmp_dir, "extracted_desktop_window_sizing.swift"),
    "@VISIBILITY_POLICY": os.path.join(tmp_dir, "extracted_visibility_policy.swift"),
    "@BUBBLE_ROW_LAYOUT": os.path.join(tmp_dir, "extracted_bubble_row_layout.swift"),
    "@APPROVAL_EXPIRY": os.path.join(tmp_dir, "extracted_approval_expiry.swift"),
}

specs = []
for line in os.environ["TESTS_SPEC"].splitlines():
    line = line.strip()
    if not line:
        continue
    name, raw_srcs = line.split("|", 1)
    srcs = [stub_map.get(s, s) for s in raw_srcs.split()]
    if "apps/apple/Pebble/Models.swift" in srcs and "apps/apple/Pebble/Voice/VoicePolishModels.swift" not in srcs:
        srcs.append("apps/apple/Pebble/Voice/VoicePolishModels.swift")
    if "apps/apple/Pebble/Models.swift" in srcs and "apps/apple/Pebble/Chat/PastedTextAttachment.swift" not in srcs:
        srcs.append("apps/apple/Pebble/Chat/PastedTextAttachment.swift")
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
