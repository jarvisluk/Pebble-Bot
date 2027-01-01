import AppKit
import Foundation
import SwiftUI

// Standalone contract test for H264StreamController FPS/bitrate adoption after prewarm
// and DesktopControlClient / H264StreamController true pong RTT calculation.
// Registered in scripts/run-apple-tests.sh.

// MARK: - Minimal stubs for standalone compilation
typealias PlatformImage = NSImage
let hubWebSocketSession: URLSession = .shared
func decodePlatformImageSync(from data: Data) -> PlatformImage? { NSImage(data: data) }
extension Image {
    init(platform: PlatformImage) {
        self.init(nsImage: platform)
    }
}
final class HubWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    let onOpen: @Sendable () -> Void
    init(onOpen: @escaping @Sendable () -> Void) { self.onOpen = onOpen }
}
@MainActor final class ClientDiagnosticsLogger {
    static let shared = ClientDiagnosticsLogger()
    func log(_ level: String, category: String, _ message: String, fields: [String: String] = [:]) {}
}
struct ScreenState: Codable, Equatable, Sendable {
    var owner: String = ""
    var ownerClientName: String? = nil
}
func decodeAny<T: Decodable>(_ obj: Any) -> T? {
    guard JSONSerialization.isValidJSONObject(obj),
          let data = try? JSONSerialization.data(withJSONObject: obj) else { return nil }
    return try? JSONDecoder().decode(T.self, from: data)
}
@MainActor final class HubStore {
    var baseURL: String = "http://127.0.0.1:3789"
    var authToken: String = "tok"
    func makeDesktopV2VideoWSRequest(target: String, preset: String, codec: String, viewOnly: Bool, traceId: String, fps: Int = 0) -> URLRequest? { nil }
    func makeDesktopWSRequest(target: String, preset: String?, codec: String, viewOnly: Bool, traceId: String) -> URLRequest? { nil }
}
enum DesktopGestureMode: String, Sendable {
    case localZoom, remoteGestures
    static var platformDefault: DesktopGestureMode { .remoteGestures }
}
enum DesktopPointerMode: String, Sendable { case directTouch, trackpad }
struct DesktopPrecisionLoupeState: Equatable, Sendable {
    var screenPoint: CGPoint = .zero; var normalizedX: Double = 0; var normalizedY: Double = 0; var logicalX: Double = 0; var logicalY: Double = 0
}
struct DesktopViewportState: Equatable, Sendable {
    var scale: CGFloat = 1; var offset: CGSize = .zero
    var isZoomed: Bool { scale > 1.01 }
    func contentToViewport(_ pt: CGPoint, boxSize: CGSize) -> CGPoint { pt }
    func applyingEdgePan(pointer: CGPoint, boxSize: CGSize, imageSize: CGSize?) -> DesktopViewportState { self }
    func applyingZoom(factor: CGFloat, anchor: CGPoint, panDelta: CGSize, boxSize: CGSize, imageSize: CGSize?) -> DesktopViewportState { self }
    func snappedAfterGesture(boxSize: CGSize, imageSize: CGSize?) -> DesktopViewportState { self }
}
struct DesktopVirtualCursorState: Equatable, Sendable { var nx: Double = 0.5; var ny: Double = 0.5; var dragging: Bool = false }
enum DesktopGestureEventBuilder {
    static func pinchFactor(fromMagnification mag: Double) -> Double { 1.0 + mag }
    static func phaseString(began: Bool, ended: Bool, cancelled: Bool) -> String { began ? "began" : ((ended || cancelled) ? "ended" : "changed") }
    static func pinch(scale: Double, phase: String, nx: Double, ny: Double) -> [String: Any] { ["kind": "gesture", "gesture": "pinch", "scale": scale, "phase": phase, "nx": nx, "ny": ny] }
    static func rotate(rotation: Double, phase: String, nx: Double, ny: Double) -> [String: Any] { ["kind": "gesture", "gesture": "rotate", "rotation": rotation, "phase": phase, "nx": nx, "ny": ny] }
    static func swipe(direction: String, fingers: Int) -> [String: Any] { ["kind": "gesture", "gesture": direction, "fingers": fingers] }
    static func systemAction(_ action: DesktopRemoteSystemAction) -> [String: Any] { ["kind": "gesture", "gesture": action.rawValue] }
}
struct DesktopStylusMetadata: Sendable {
    static func fromMacTablet(pressure: Float, tiltX: Double, tiltY: Double) -> DesktopStylusMetadata { DesktopStylusMetadata() }
    func applying(to ev: [String: Any]) -> [String: Any] { ev }
}
public enum DesktopQualityPreset: String, CaseIterable, Sendable { case auto, ultra, high, medium, low }

@main
enum DesktopStreamTelemetryTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectNil<T>(
        _ actual: T?,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == nil {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: nil\n  actual:   \(String(describing: actual))\n", stderr)
        }
    }

    private static func expectTrue(
        _ cond: Bool,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        expectEqual(cond, true, label, file: file, line: line)
    }

    @MainActor
    static func main() {
        runPrewarmAdoptTrackFPSTests()
        runVideoPongRTTTests()
        runControlClientPongRTTTests()
        print("DesktopStreamTelemetryTests: \(passed) passed, \(failed) failed")
        if failed > 0 {
            exit(1)
        }
    }

    @MainActor
    private static func runPrewarmAdoptTrackFPSTests() {
        let ctrl = H264StreamController()
        // 1. Prewarm V2 stream with trackFPS: false (matches DesktopStreamHub.prewarm)
        ctrl.preparePrewarmedStateForTesting(isV2: true, trackFPS: false)
        ctrl.applyStatsTick(decoded: 60, dropped: 1, queueDepth: 0, decodeMs: 2.0, bytes: 300_000)
        expectEqual(ctrl.fps, 0, "prewarm(trackFPS=false) does not publish fps")
        expectEqual(ctrl.liveBitrateKbps, 0, "prewarm(trackFPS=false) does not publish bitrate")
        expectEqual(ctrl.totalDecodedFramesCount, 60, "totalDecodedFramesCount still accumulates during prewarm")
        expectEqual(ctrl.totalDroppedFramesCount, 1, "totalDroppedFramesCount still accumulates during prewarm")

        // 2. Stage adopts the prewarmed stream with trackFPS: true
        var openedAid = -1
        var firstFrameAid = -1
        _ = ctrl.adopt(
            attemptId: 42,
            trackFPS: true,
            callbacks: DesktopStreamCallbacks(
                onWSOpened: { openedAid = $0 },
                onFirstFrame: { firstFrameAid = $0 }
            )
        )
        expectEqual(openedAid, 42, "adopt replays onWSOpened with new attemptId")
        expectEqual(firstFrameAid, 42, "adopt replays onFirstFrame with new attemptId")

        // 3. Subsequent 1Hz tick MUST publish live fps and bitrate (previously stuck at 0 due to captured enabled=false)
        ctrl.applyStatsTick(decoded: 58, dropped: 2, queueDepth: 1, decodeMs: 3.5, bytes: 500_000)
        expectEqual(ctrl.fps, 58, "after adopt(trackFPS=true), fps updates to 58")
        expectEqual(ctrl.liveBitrateKbps, 4000, "after adopt(trackFPS=true), liveBitrateKbps updates to 4000 kbps")
        expectTrue(abs(ctrl.liveBitrateExactKbps - 4000.0) < 0.01, "liveBitrateExactKbps matches exact kbps")
        expectEqual(ctrl.totalDecodedFramesCount, 118, "totalDecodedFramesCount increments across adopt")
        expectEqual(ctrl.totalDroppedFramesCount, 3, "totalDroppedFramesCount increments across adopt")

        // 4. Disabling trackFPS clears published gauges; re-enabling resumes live updates
        ctrl.setTrackFPS(false)
        expectEqual(ctrl.fps, 0, "setTrackFPS(false) clears fps")
        expectEqual(ctrl.liveBitrateKbps, 0, "setTrackFPS(false) clears liveBitrateKbps")
        ctrl.applyStatsTick(decoded: 30, dropped: 0, queueDepth: 0, decodeMs: 1.0, bytes: 125_000)
        expectEqual(ctrl.fps, 0, "while trackFPS=false, tick leaves fps at 0")
        ctrl.setTrackFPS(true)
        ctrl.applyStatsTick(decoded: 30, dropped: 0, queueDepth: 0, decodeMs: 1.0, bytes: 125_000)
        expectEqual(ctrl.fps, 30, "after re-enabling trackFPS=true, fps updates again")
        expectEqual(ctrl.liveBitrateKbps, 1000, "after re-enabling trackFPS=true, bitrate updates again")
    }

    @MainActor
    private static func runVideoPongRTTTests() {
        let ctrl = H264StreamController()
        ctrl.preparePrewarmedStateForTesting(isV2: true, trackFPS: true)
        expectNil(ctrl.rttMs, "video rttMs starts nil before first pong")

        // Host-only pong with skewed clock (+5000ms ahead) and no pending ping must NOT report 0 ms
        let r0 = ctrl.handlePongTextForTesting(
            "{\"type\":\"pong\",\"ts\":1734500005000}",
            nowUptime: 100.050,
            nowWallMs: 1734500000000
        )
        expectNil(r0, "host-only pong without pending ping keeps rttMs nil")
        expectNil(ctrl.rttMs, "video rttMs stays nil when no valid local sample")

        // Matched seq pong computes monotonic RTT accurately even with skewed host ts
        let seq1 = ctrl.recordPingSentForTesting(nowUptime: 200.000)
        let r1 = ctrl.handlePongTextForTesting(
            "{\"type\":\"pong\",\"seq\":\(seq1),\"ts\":1734500099999,\"clientTs\":1734500000000}",
            nowUptime: 200.027,
            nowWallMs: 1734500000027
        )
        expectEqual(r1, 27, "video pong matched by seq computes 27ms monotonic RTT")
        expectEqual(ctrl.rttMs, 27, "video controller rttMs published as 27ms")

        // ClientTs echo fallback works even if seq is unknown, immune to skewed host ts
        let r2 = ctrl.handlePongTextForTesting(
            "{\"type\":\"pong\",\"ts\":1734500999999,\"clientTs\":1734500001000}",
            nowUptime: 201.045,
            nowWallMs: 1734500001045
        )
        expectEqual(r2, 45, "video pong echoed clientTs computes 45ms RTT immune to host clock skew")
        expectEqual(ctrl.rttMs, 45, "video controller rttMs updated to 45ms")
    }

    @MainActor
    private static func runControlClientPongRTTTests() {
        let client = DesktopControlClient()
        expectNil(client.rttMs, "control rttMs starts nil before first pong")

        var sentPayloads: [[String: Any]] = []
        client.onSendControlJSONForTesting = { sentPayloads.append($0) }

        // Host-only pong with skewed clock and no pending ping must NOT set 0 ms
        let ignored = client.handlePongTextForTesting(
            "{\"type\":\"pong\",\"ts\":1734500060000}",
            receivedUptime: 10.0,
            receivedWallMs: 1734500000000
        )
        expectNil(ignored, "control pong with host-only ts and no pending ping keeps rttMs nil")
        expectNil(client.rttMs, "control rttMs remains nil before valid measurement")

        // Immediate ping includes seq, ts, and clientTs
        let t0 = Date(timeIntervalSince1970: 1_734_500_000.0)
        let seq1 = client.sendImmediatePingForTesting(now: t0, nowUptime: 500.000)
        expectEqual(sentPayloads.count, 1, "immediate ping sent 1 JSON payload")
        expectEqual(sentPayloads.first?["type"] as? String, "ping", "payload type == ping")
        expectEqual(sentPayloads.first?["seq"] as? Int, Int(seq1), "payload carries seq")
        expectEqual(sentPayloads.first?["clientTs"] as? Int64, 1_734_500_000_000, "payload carries clientTs")

        // Pong echoing seq + clientTs computes exact monotonic RTT despite host clock being +30s ahead
        let r1 = client.handlePongTextForTesting(
            "{\"type\":\"pong\",\"seq\":\(seq1),\"ts\":1734500030000,\"clientTs\":1734500000000}",
            receivedUptime: 500.019,
            receivedWallMs: 1_734_500_000_019
        )
        expectEqual(r1, 19, "control pong matched by seq computes 19ms RTT")
        expectEqual(client.rttMs, 19, "control rttMs published as 19ms")

        // Echoed clientTs without seq still computes true local delta (nowWallMs - clientTs)
        let r2 = client.handlePongTextForTesting(
            "{\"type\":\"pong\",\"ts\":1734500999999,\"clientTs\":1734500005000}",
            receivedUptime: 505.033,
            receivedWallMs: 1_734_500_005_033
        )
        expectEqual(r2, 33, "control pong echoed clientTs computes 33ms RTT")
        expectEqual(client.rttMs, 33, "control rttMs updated to 33ms")

        // Legacy server omitting seq & clientTs falls back to FIFO pending monotonic ping
        _ = client.sendImmediatePingForTesting(now: Date(timeIntervalSince1970: 1_734_500_010.0), nowUptime: 510.000)
        let r3 = client.handlePongTextForTesting(
            "{\"type\":\"pong\",\"ts\":1734500999999}",
            receivedUptime: 510.064,
            receivedWallMs: 1_734_500_010_064
        )
        expectEqual(r3, 64, "legacy pong without seq/clientTs uses FIFO monotonic ping (64ms)")
        expectEqual(client.rttMs, 64, "control rttMs updated to 64ms")

        // Disconnect resets rttMs back to nil
        client.disconnect()
        expectNil(client.rttMs, "disconnect resets control rttMs to nil")
    }
}
