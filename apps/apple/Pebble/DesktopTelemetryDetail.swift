// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopTelemetryDetail.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation
#if canImport(VideoToolbox) && canImport(CoreMedia)
import CoreMedia
import VideoToolbox
#endif

/// Parsed metadata emitted by the server in Desktop V2 `video_ready` messages.
public struct DesktopVideoReadyMeta: Equatable, Sendable {
    public var codec: String
    public var codecMode: String
    public var preset: String
    public var transportClass: String
    public var backend: String
    public var captureBackend: String
    public var hwEncode: Bool?
    public var hostIP: String
    public var clientIP: String
    public var hostVersion: String
    public var hostOS: String

    public init(
        codec: String = "",
        codecMode: String = "",
        preset: String = "",
        transportClass: String = "",
        backend: String = "",
        captureBackend: String = "",
        hwEncode: Bool? = nil,
        hostIP: String = "",
        clientIP: String = "",
        hostVersion: String = "",
        hostOS: String = ""
    ) {
        self.codec = codec
        self.codecMode = codecMode
        self.preset = preset
        self.transportClass = transportClass
        self.backend = backend
        self.captureBackend = captureBackend
        self.hwEncode = hwEncode
        self.hostIP = hostIP
        self.clientIP = clientIP
        self.hostVersion = hostVersion
        self.hostOS = hostOS
    }

    public static func parse(from json: [String: Any]) -> DesktopVideoReadyMeta {
        DesktopVideoReadyMeta(
            codec: (json["codec"] as? String) ?? "",
            codecMode: (json["codecMode"] as? String) ?? "",
            preset: (json["preset"] as? String) ?? "",
            transportClass: (json["transportClass"] as? String) ?? "",
            backend: (json["backend"] as? String) ?? "",
            captureBackend: (json["captureBackend"] as? String) ?? "",
            hwEncode: json["hwEncode"] as? Bool,
            hostIP: (json["hostIP"] as? String) ?? "",
            clientIP: (json["clientIP"] as? String) ?? "",
            hostVersion: (json["hostVersion"] as? String) ?? "",
            hostOS: (json["hostOS"] as? String) ?? ""
        )
    }
}

/// Visual health classification for the connection telemetry header.
public enum DesktopStreamHealthLevel: Equatable, Sendable {
    case healthy
    case warning
    case degraded
    case offline
}

/// Semantic channel route classification mapped to localized strings by each client.
public enum DesktopEncryptedChannelKind: String, Equatable, Sendable {
    case lanQUIC = "lan_quic"
    case lanUDP = "lan_udp"
    case tailscale = "tailscale"
    case wanDirect = "wan_direct"
    case relay = "relay"
    case local = "local"
    case unknown = "unknown"
}

/// Pure formatting and health-classification helpers shared by Pebble and Pebble Desktop.
public enum DesktopTelemetryDetailFormat {
    public static func rttText(_ rttMs: Int?, live: Bool) -> String {
        guard live, let rttMs, rttMs >= 0 else { return "—" }
        if rttMs == 0 {
            return "<1 ms"
        }
        return "\(rttMs) ms"
    }

    public static func frameLatencyText(_ frameMs: Double?, live: Bool) -> String {
        guard live, let frameMs, frameMs.isFinite, frameMs >= 0 else { return "—" }
        return "\(Int(frameMs.rounded())) ms"
    }

    /// Compact top-pill badge for real end-to-end frame latency.
    /// Returns `nil` when unavailable so pills never fall back to bare control-channel RTT.
    public static func frameLatencyBadgeText(_ frameMs: Double?, live: Bool) -> String? {
        guard live, let frameMs, frameMs.isFinite, frameMs >= 0 else { return nil }
        return "\(Int(frameMs.rounded()))ms"
    }

    /// NTP-style clock offset in milliseconds: `clientWallMs + offsetMs ≈ hostWallMs`.
    public static func computeClockOffsetMs(
        clientSentMs: Int64,
        clientReceivedMs: Int64,
        hostTsMs: Int64
    ) -> Double? {
        guard clientSentMs > 0, clientReceivedMs >= clientSentMs, hostTsMs > 0 else { return nil }
        let rtt = clientReceivedMs - clientSentMs
        guard rtt <= 5_000 else { return nil }
        let midpoint = Double(clientSentMs) + Double(rtt) * 0.5
        return Double(hostTsMs) - midpoint
    }

    /// Estimates one-way capture-to-client frame latency in milliseconds from host PTS (µs)
    /// and calibrated clock offset (ms). Clamps out negative/bogus skew samples by returning `nil`.
    public static func estimateOneWayFrameLatencyMs(
        arrivalWallUs: UInt64,
        hostPTSUs: UInt64,
        clockOffsetMs: Double?,
        maxPlausibleMs: Double = 5_000.0
    ) -> Double? {
        guard arrivalWallUs > 0, hostPTSUs > 0, let clockOffsetMs, clockOffsetMs.isFinite else {
            return nil
        }
        // Only treat PTSUs as Unix-epoch microseconds if it looks like a real wall clock timestamp
        // (>= 2020-01-01T00:00:00Z = 1_577_836_800_000_000 µs).
        guard hostPTSUs >= 1_577_836_800_000_000 else { return nil }
        let estimatedHostNowUs = Double(arrivalWallUs) + clockOffsetMs * 1000.0
        let latencyMs = (estimatedHostNowUs - Double(hostPTSUs)) / 1000.0
        guard latencyMs.isFinite, latencyMs >= 0, latencyMs <= maxPlausibleMs else {
            return nil
        }
        return latencyMs
    }

    public static func fpsText(_ fps: Int, live: Bool) -> String {
        guard live else { return "—" }
        return "\(max(0, fps))"
    }

    public static func bitrateText(kbps: Int, live: Bool) -> String {
        guard live else { return "—" }
        let clamped = max(0, kbps)
        if clamped >= 1000 {
            return String(format: "%.1f Mbps", Double(clamped) / 1000.0)
        }
        return String(format: "%.1f Kbps", Double(clamped))
    }

    public static func bitrateText(exactKbps: Double, live: Bool) -> String {
        guard live, exactKbps.isFinite else { return "—" }
        let clamped = max(0, exactKbps)
        if clamped >= 1000.0 {
            return String(format: "%.1f Mbps", clamped / 1000.0)
        }
        return String(format: "%.1f Kbps", clamped)
    }

    public static func lossPercentValue(decoded: UInt64, dropped: UInt64) -> Double? {
        let total = decoded &+ dropped
        guard total > 0, total >= decoded else { return nil }
        return (Double(dropped) / Double(total)) * 100.0
    }

    public static func lossPercentText(decoded: UInt64, dropped: UInt64, live: Bool) -> String {
        guard live, let pct = lossPercentValue(decoded: decoded, dropped: dropped) else {
            return "—"
        }
        return String(format: "%.1f%%", min(100.0, max(0.0, pct)))
    }

    public static func lossPercentText(_ pct: Double?, live: Bool) -> String {
        guard live, let pct, pct.isFinite, pct >= 0 else { return "—" }
        return String(format: "%.1f%%", min(100.0, pct))
    }

    public static func healthLevel(
        live: Bool,
        fps: Int,
        rttMs: Int?,
        lossPercent: Double?
    ) -> DesktopStreamHealthLevel {
        guard live else { return .offline }
        if let loss = lossPercent, loss >= 5.0 {
            return .degraded
        }
        if let rtt = rttMs, rtt >= 180 {
            return .degraded
        }
        if fps <= 0 {
            // Differentiate an idle/stalled video stream over a healthy control link
            // from a disconnected or high-latency session.
            if let rtt = rttMs, rtt >= 0, rtt < 80 {
                return .warning
            }
            return .degraded
        }
        if let loss = lossPercent, loss >= 1.5 {
            return .warning
        }
        if let rtt = rttMs, rtt >= 80 {
            return .warning
        }
        return .healthy
    }

    public static func signalBarsFilled(for level: DesktopStreamHealthLevel, rttMs: Int?) -> Int {
        switch level {
        case .offline:
            return 0
        case .degraded:
            return 1
        case .warning:
            return 2
        case .healthy:
            if let rtt = rttMs, rtt >= 40 {
                return 2
            }
            return 3
        }
    }

    public static func classifyChannel(
        transportClass: String,
        backend: String,
        route: String = ""
    ) -> DesktopEncryptedChannelKind {
        let tc = transportClass.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let be = backend.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let rt = route.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()

        if rt.contains("relay") || tc.contains("relay") || be.contains("relay") {
            return .relay
        }
        if rt.contains("tailscale") || rt.contains("tailcat") || tc.contains("tailscale") || tc.contains("tailcat") {
            return .tailscale
        }
        if be.contains("quic-datagram") || be.contains("quic-stream") || be.contains("mesh/quic") {
            if tc == "tailscale" || tc == "tailcat" {
                return .tailscale
            }
            if tc == "wan" || tc == "cellular" || rt.contains("wan") || rt.contains("cellular") {
                return .wanDirect
            }
            if tc == "lan" || rt.contains("lan") {
                return .lanQUIC
            }
            return .lanQUIC
        }
        if tc == "wan" || tc == "cellular" || rt.contains("wan") || rt.contains("cellular") {
            return .wanDirect
        }
        if tc == "lan" || rt == "lan" || rt == "lan-direct" {
            return .lanUDP
        }
        if tc == "local" || rt == "local" {
            return .local
        }
        return .unknown
    }

    public static func codecModeText(rawCodec: String, codecMode: String = "") -> String {
        let candidate = codecMode.trimmingCharacters(in: .whitespacesAndNewlines)
        if !candidate.isEmpty {
            return candidate.uppercased()
        }
        switch rawCodec.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "hevc", "h265", "h.265", "hev1", "hvc1":
            return "H265"
        case "h264", "h.264", "avc", "avc1":
            return "H264"
        case "jpeg", "jpg", "mjpeg", "still_jpeg":
            return "JPEG"
        case "":
            return "—"
        default:
            return rawCodec.uppercased()
        }
    }

    public static func captureBackendText(rawBackend: String, captureBackend: String = "") -> String {
        let explicit = captureBackend.trimmingCharacters(in: .whitespacesAndNewlines)
        if !explicit.isEmpty {
            return explicit
        }
        let b = rawBackend.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if b.isEmpty { return "—" }
        let prefix = b.split(separator: "/", maxSplits: 1).first.map(String.init) ?? b
        switch prefix {
        case "sck":
            return "SCK"
        case "pipewire":
            return "PipeWire"
        case "native":
            if b.contains("x11") { return "X11" }
            if b.contains("pipewire") { return "PipeWire" }
            return "Native"
        case "ffmpeg":
            if b.contains("x11grab") { return "X11" }
            if b.contains("pipewire") { return "PipeWire" }
            return "FFmpeg"
        case "fallback-win32":
            return "Win32"
        case "fallback-screencapture":
            return "ScreenCapture"
        case "mesh":
            return "—"
        default:
            if b.contains("screencapturekit") { return "SCK" }
            if b.contains("x11") { return "X11" }
            if b.contains("pipewire") { return "PipeWire" }
            return rawBackend
        }
    }

    public static func codecPipelineText(
        hwEncode: Bool?,
        hwDecode: Bool?,
        hwEncodeLabel: String,
        swEncodeLabel: String,
        hwDecodeLabel: String,
        swDecodeLabel: String
    ) -> String {
        let enc: String = {
            switch hwEncode {
            case true?: return hwEncodeLabel
            case false?: return swEncodeLabel
            case nil: return "—"
            }
        }()
        let dec: String = {
            switch hwDecode {
            case true?: return hwDecodeLabel
            case false?: return swDecodeLabel
            case nil: return "—"
            }
        }()
        if enc == "—" && dec == "—" {
            return "—"
        }
        return "\(enc) / \(dec)"
    }

    public static func hardwareDecodeSupported(for codecMode: String) -> Bool? {
        #if canImport(VideoToolbox) && canImport(CoreMedia)
        let normalized = codecModeText(rawCodec: codecMode)
        if normalized == "H265" {
            return VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC)
        }
        if normalized == "H264" {
            return VTIsHardwareDecodeSupported(kCMVideoCodecType_H264)
        }
        if normalized == "JPEG" {
            return false
        }
        return nil
        #else
        return nil
        #endif
    }

    public static func platformName() -> String {
        #if canImport(AppKit) && !targetEnvironment(macCatalyst)
        return "macOS"
        #elseif targetEnvironment(macCatalyst)
        return "macOS"
        #elseif canImport(UIKit)
        return "iOS"
        #else
        return "Apple"
        #endif
    }

    public static func clientVersionText(bundle: Bundle = .main) -> String {
        guard let short = bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String,
              !short.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return "—"
        }
        let cleaned = short.trimmingCharacters(in: .whitespacesAndNewlines)
        let prefix = cleaned.lowercased().hasPrefix("v") ? cleaned : "v\(cleaned)"
        return "\(platformName()) \(prefix)"
    }

    public static func clientOSText() -> String {
        let v = ProcessInfo.processInfo.operatingSystemVersion
        if v.patchVersion > 0 {
            return "\(platformName()) \(v.majorVersion).\(v.minorVersion).\(v.patchVersion)"
        }
        return "\(platformName()) \(v.majorVersion).\(v.minorVersion)"
    }
}
