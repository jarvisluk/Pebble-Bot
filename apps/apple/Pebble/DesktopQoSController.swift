// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopQoSController.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

// MARK: - Canonical V2 Video Stream URL Builder

/// Builds canonical Pebble V2 video WebSocket URLs and query parameters, ensuring
/// adaptive resolution caps (`maxW`, `maxH`) and cellular hints (`net=cellular`) are
/// consistently applied across all Apple clients.
public enum DesktopVideoStreamURLBuilder {
    public static let defaultVideoPath: String = "/api/desktop/v2/video/ws"
    public static let ultraMaxWidth: Int = 3840
    public static let ultraMaxHeight: Int = 2160
    public static let cellularMaxWidth: Int = DesktopNetworkPathState.cellularMaxWidth
    public static let cellularMaxHeight: Int = DesktopNetworkPathState.cellularMaxHeight

    /// Builds canonical V2 video WebSocket query items.
    ///
    /// Resolution cap rules:
    /// - Explicit `maxWidth > 0` / `maxHeight > 0` always win.
    /// - Otherwise, `"ultra"` preset defaults to `3840x2160`.
    /// - Otherwise, cellular paths default to `1920x1080` and include `net=cellular`.
    public static func buildQueryItems(
        target: String,
        token: String? = nil,
        codec: String = "hevc",
        preset: String? = "auto",
        maxWidth: Int = 0,
        maxHeight: Int = 0,
        isCellular: Bool = false,
        viewOnly: Bool = false,
        traceId: String? = nil,
        fps: Int = 0
    ) -> [URLQueryItem] {
        var items: [URLQueryItem] = []
        items.reserveCapacity(10)

        let cleanTarget = target.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTarget.isEmpty {
            items.append(URLQueryItem(name: "target", value: cleanTarget))
        }

        if let token {
            let cleanToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
            if !cleanToken.isEmpty {
                items.append(URLQueryItem(name: "token", value: cleanToken))
            }
        }

        let cleanCodec = codec.trimmingCharacters(in: .whitespacesAndNewlines)
        items.append(URLQueryItem(name: "codec", value: cleanCodec.isEmpty ? "auto" : cleanCodec))

        let cleanPreset = (preset ?? "auto").trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanPreset.isEmpty {
            items.append(URLQueryItem(name: "preset", value: cleanPreset))
        }

        let presetLower = cleanPreset.lowercased()
        let isUltra = presetLower == "ultra" || presetLower == "crisp" || presetLower == "sharp"
        let effectiveWidth = maxWidth > 0 ? maxWidth : (isUltra ? ultraMaxWidth : (isCellular ? cellularMaxWidth : 0))
        let effectiveHeight = maxHeight > 0 ? maxHeight : (isUltra ? ultraMaxHeight : (isCellular ? cellularMaxHeight : 0))

        if effectiveWidth > 0 {
            items.append(URLQueryItem(name: "maxW", value: String(effectiveWidth)))
        }
        if effectiveHeight > 0 {
            items.append(URLQueryItem(name: "maxH", value: String(effectiveHeight)))
        }

        if fps > 0 {
            items.append(URLQueryItem(name: "fps", value: String(min(120, max(5, fps)))))
        }

        if isCellular {
            items.append(URLQueryItem(name: "net", value: "cellular"))
        }

        if viewOnly {
            items.append(URLQueryItem(name: "viewOnly", value: "1"))
        }

        if let traceId {
            let cleanTrace = traceId.trimmingCharacters(in: .whitespacesAndNewlines)
            if !cleanTrace.isEmpty {
                items.append(URLQueryItem(name: "trace_id", value: cleanTrace))
            }
        }

        return items
    }

    /// Convenience overload accepting `DesktopQualityPreset` and `DesktopNetworkPathState`.
    public static func buildQueryItems(
        target: String,
        token: String? = nil,
        codec: String = "hevc",
        preset: DesktopQualityPreset,
        maxWidth: Int = 0,
        maxHeight: Int = 0,
        networkState: DesktopNetworkPathState,
        viewOnly: Bool = false,
        traceId: String? = nil,
        fps: Int = 0
    ) -> [URLQueryItem] {
        buildQueryItems(
            target: target,
            token: token,
            codec: codec,
            preset: preset.rawValue,
            maxWidth: maxWidth,
            maxHeight: maxHeight,
            isCellular: networkState.isCellular,
            viewOnly: viewOnly,
            traceId: traceId,
            fps: fps
        )
    }

    /// Builds a `ws://` or `wss://` V2 video WebSocket `URL` from an HTTP(S) or WS(S) base URL.
    public static func buildURL(
        baseURL: String,
        path: String = defaultVideoPath,
        target: String,
        token: String? = nil,
        codec: String = "hevc",
        preset: String? = "auto",
        maxWidth: Int = 0,
        maxHeight: Int = 0,
        isCellular: Bool = false,
        viewOnly: Bool = false,
        traceId: String? = nil,
        fps: Int = 0
    ) -> URL? {
        let trimmedBase = baseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedBase.isEmpty, var comps = URLComponents(string: trimmedBase) else {
            return nil
        }

        switch comps.scheme?.lowercased() {
        case "https", "wss":
            comps.scheme = "wss"
        case "http", "ws":
            comps.scheme = "ws"
        default:
            return nil
        }

        let normalizedPath = path.hasPrefix("/") ? path : "/" + path
        comps.path = normalizedPath
        comps.queryItems = buildQueryItems(
            target: target,
            token: token,
            codec: codec,
            preset: preset,
            maxWidth: maxWidth,
            maxHeight: maxHeight,
            isCellular: isCellular,
            viewOnly: viewOnly,
            traceId: traceId,
            fps: fps
        )
        return comps.url
    }

    /// Builds a `URLRequest` for the V2 video WebSocket endpoint, optionally attaching a `Bearer` token header.
    public static func buildURLRequest(
        baseURL: String,
        path: String = defaultVideoPath,
        target: String,
        token: String? = nil,
        bearerToken: String? = nil,
        codec: String = "hevc",
        preset: String? = "auto",
        maxWidth: Int = 0,
        maxHeight: Int = 0,
        isCellular: Bool = false,
        viewOnly: Bool = false,
        traceId: String? = nil,
        fps: Int = 0
    ) -> URLRequest? {
        guard let url = buildURL(
            baseURL: baseURL,
            path: path,
            target: target,
            token: token,
            codec: codec,
            preset: preset,
            maxWidth: maxWidth,
            maxHeight: maxHeight,
            isCellular: isCellular,
            viewOnly: viewOnly,
            traceId: traceId,
            fps: fps
        ) else {
            return nil
        }
        var request = URLRequest(url: url)
        if let bearerToken {
            let cleanBearer = bearerToken.trimmingCharacters(in: .whitespacesAndNewlines)
            if !cleanBearer.isEmpty {
                request.setValue("Bearer \(cleanBearer)", forHTTPHeaderField: "Authorization")
            }
        }
        return request
    }
}

// MARK: - Zero-JSONSerialization QoS Wire Message Encoder

/// Zero-`JSONSerialization` fast JSON builders for V2 video WebSocket control/QoS messages.
public enum DesktopQoSMessageEncoder {
    private static let keyframeJSON = #"{"type":"keyframe"}"#

    /// Encodes a canonical V2 `qos_feedback` telemetry message without `JSONSerialization` overhead.
    public static func encodeQoSFeedback(
        rttMs: Int,
        decodeMs: Double,
        decodedFps: Int,
        droppedFrames: UInt64,
        queueDepth: Int
    ) -> String {
        let safeRtt = rttMs < 0 ? -1 : rttMs
        let safeFps = max(0, decodedFps)
        let safeQueue = max(0, queueDepth)
        let safeDecode = formatFiniteDecimal(decodeMs)
        return "{\"type\":\"qos_feedback\",\"rttMs\":\(safeRtt),\"decodeMs\":\(safeDecode),\"decodedFps\":\(safeFps),\"droppedFrames\":\(droppedFrames),\"queueDepth\":\(safeQueue)}"
    }

    /// Encodes a canonical V2 `profile` quality/resolution/FPS change message.
    public static func encodeProfileChange(
        preset: String,
        maxWidth: Int? = nil,
        maxHeight: Int? = nil,
        fps: Int? = nil
    ) -> String {
        let trimmed = preset.trimmingCharacters(in: .whitespacesAndNewlines)
        let effectivePreset = trimmed.isEmpty ? "auto" : trimmed
        let escapedPreset = escapeJSONString(effectivePreset)
        var out = "{\"type\":\"profile\",\"preset\":\"\(escapedPreset)\""
        if let maxWidth, maxWidth > 0 {
            out += ",\"maxWidth\":\(maxWidth)"
        }
        if let maxHeight, maxHeight > 0 {
            out += ",\"maxHeight\":\(maxHeight)"
        }
        if let fps, fps > 0 {
            out += ",\"fps\":\(min(120, max(5, fps)))"
        }
        out += "}"
        return out
    }

    /// Convenience overload accepting `DesktopQualityPreset`.
    public static func encodeProfileChange(
        preset: DesktopQualityPreset,
        maxWidth: Int? = nil,
        maxHeight: Int? = nil,
        fps: Int? = nil
    ) -> String {
        encodeProfileChange(preset: preset.rawValue, maxWidth: maxWidth, maxHeight: maxHeight, fps: fps)
    }

    /// Returns the static canonical V2 `keyframe` (PLI) request JSON string.
    public static func encodeKeyframeRequest() -> String {
        keyframeJSON
    }

    // MARK: - Locale-Independent Formatting & Escaping

    private static func formatFiniteDecimal(_ value: Double) -> String {
        guard value.isFinite, value > 0 else { return "0" }
        let hundredths = Int64((value * 100.0).rounded())
        if hundredths <= 0 { return "0" }
        let whole = hundredths / 100
        let frac = hundredths % 100
        if frac == 0 {
            return "\(whole)"
        }
        if frac % 10 == 0 {
            return "\(whole).\(frac / 10)"
        }
        return frac < 10 ? "\(whole).0\(frac)" : "\(whole).\(frac)"
    }

    private static func escapeJSONString(_ value: String) -> String {
        if value.utf8.allSatisfy({ $0 >= 0x20 && $0 != 0x22 && $0 != 0x5C }) {
            return value
        }
        var out = ""
        out.reserveCapacity(value.utf8.count)
        for scalar in value.unicodeScalars {
            switch scalar.value {
            case 0x22: out += "\\\""
            case 0x5C: out += "\\\\"
            case 0x08: out += "\\b"
            case 0x0C: out += "\\f"
            case 0x0A: out += "\\n"
            case 0x0D: out += "\\r"
            case 0x09: out += "\\t"
            case 0x00...0x1F:
                let hex = String(scalar.value, radix: 16, uppercase: false)
                out += "\\u" + String(repeating: "0", count: max(0, 4 - hex.count)) + hex
            default:
                out.unicodeScalars.append(scalar)
            }
        }
        return out
    }
}

// MARK: - Thread-Safe Smooth Render Lag & GOP Guard

/// Frame scheduling decision emitted by `DesktopSmoothRenderLagGuard`.
public enum DesktopSmoothFrameDecision: Equatable, Sendable {
    /// Decode and enqueue the frame; flush the display layer first only when `flushBeforeEnqueue == true`
    /// (guaranteed to be `false` for P-frames so we never trigger flush-before-P-frame stutter loops).
    case enqueue(flushBeforeEnqueue: Bool)
    /// Drop the frame; optionally flush the display layer and send a rate-limited PLI request.
    case dropAndRequestPLI(flushLayer: Bool, shouldSendPLI: Bool)
    /// Drop the frame without flushing or emitting a PLI request.
    case dropSilently
}

/// Snapshot of counters maintained by `DesktopSmoothRenderLagGuard`.
public struct DesktopSmoothRenderLagStats: Equatable, Sendable {
    public let droppedFrames: UInt64
    public let pliRequests: UInt64
    public let catchupFlushes: UInt64
    public let awaitingKeyframe: Bool

    public init(
        droppedFrames: UInt64 = 0,
        pliRequests: UInt64 = 0,
        catchupFlushes: UInt64 = 0,
        awaitingKeyframe: Bool = true
    ) {
        self.droppedFrames = droppedFrames
        self.pliRequests = pliRequests
        self.catchupFlushes = catchupFlushes
        self.awaitingKeyframe = awaitingKeyframe
    }
}

/// Thread-safe render lag and GOP continuity guard that prevents decode backlog without
/// ever flushing before a P-frame:
/// 1. Drops orphan P-frames via `DesktopGOPContinuityTracker` when waiting for an IDR.
/// 2. Flushes the display layer on an IDR when recovering or when queued depth `>= idrCatchupBacklogThreshold` (default `3`).
/// 3. Sheds load on severe non-keyframe backlog (`>= severeBacklogThreshold`, default `8`) by dropping,
///    flushing, and issuing a rate-limited PLI request.
/// 4. Preserves healthy P-frames below the severe backlog threshold without flushing.
public final class DesktopSmoothRenderLagGuard: @unchecked Sendable {
    public static let defaultIDRCatchupBacklogThreshold: Int = 3
    public static let defaultSevereBacklogThreshold: Int = 8
    public static let defaultPLICooldownSeconds: TimeInterval = 0.12

    public let idrCatchupBacklogThreshold: Int
    public let severeBacklogThreshold: Int

    private let lock = NSLock()
    private var gopTracker: DesktopGOPContinuityTracker
    private var droppedFramesCount: UInt64 = 0
    private var pliRequestsCount: UInt64 = 0
    private var catchupFlushesCount: UInt64 = 0

    public init(
        idrCatchupBacklogThreshold: Int = defaultIDRCatchupBacklogThreshold,
        severeBacklogThreshold: Int = defaultSevereBacklogThreshold,
        pliCooldownSeconds: TimeInterval = defaultPLICooldownSeconds
    ) {
        let safeIDR = max(1, idrCatchupBacklogThreshold)
        let safeSevere = max(safeIDR + 1, severeBacklogThreshold)
        self.idrCatchupBacklogThreshold = safeIDR
        self.severeBacklogThreshold = safeSevere
        self.gopTracker = DesktopGOPContinuityTracker(pliCooldownSeconds: pliCooldownSeconds)
    }

    public func reset() {
        lock.lock()
        gopTracker.reset()
        droppedFramesCount = 0
        pliRequestsCount = 0
        catchupFlushesCount = 0
        lock.unlock()
    }

    /// Marks a decoder/renderer error, enters `awaitingKeyframe`, and returns `true` if a rate-limited PLI should be sent.
    public func markDecoderError(
        now: TimeInterval = ProcessInfo.processInfo.systemUptime
    ) -> Bool {
        lock.lock()
        let shouldPLI = gopTracker.recordCorruptionOrDecodeFailure(now: now)
        if shouldPLI {
            pliRequestsCount &+= 1
        }
        lock.unlock()
        return shouldPLI
    }

    /// Evaluates whether an incoming video frame should be enqueued, flushed before enqueue, or dropped.
    public func evaluate(
        seq: UInt32,
        epoch: UInt16,
        isKeyframe: Bool,
        isDiscontinuity: Bool,
        pendingQueueDepth: Int,
        now: TimeInterval = ProcessInfo.processInfo.systemUptime
    ) -> DesktopSmoothFrameDecision {
        evaluateWithStats(
            seq: seq,
            epoch: epoch,
            isKeyframe: isKeyframe,
            isDiscontinuity: isDiscontinuity,
            pendingQueueDepth: pendingQueueDepth,
            now: now
        ).decision
    }

    /// Evaluates an incoming frame and returns both the scheduling decision and updated stats
    /// in a single lock acquisition (eliminating 3 extra lock acquisitions per 60fps video frame).
    public func evaluateWithStats(
        seq: UInt32,
        epoch: UInt16,
        isKeyframe: Bool,
        isDiscontinuity: Bool,
        pendingQueueDepth: Int,
        now: TimeInterval = ProcessInfo.processInfo.systemUptime
    ) -> (decision: DesktopSmoothFrameDecision, stats: DesktopSmoothRenderLagStats) {
        lock.lock()
        defer { lock.unlock() }

        let decision: DesktopSmoothFrameDecision
        // Severe backlog on a non-keyframe: shed load, flush, and request a rate-limited IDR.
        if !isKeyframe && pendingQueueDepth >= severeBacklogThreshold {
            droppedFramesCount &+= 1
            let shouldPLI = gopTracker.recordCorruptionOrDecodeFailure(now: now)
            if shouldPLI {
                pliRequestsCount &+= 1
            }
            catchupFlushesCount &+= 1
            decision = .dropAndRequestPLI(flushLayer: true, shouldSendPLI: shouldPLI)
        } else {
            let gopDecision = gopTracker.evaluateFrame(
                seq: seq,
                epoch: epoch,
                isKey: isKeyframe,
                isDiscontinuity: isDiscontinuity,
                now: now
            )
            if gopDecision.shouldDecode {
                // Only flush before a keyframe (IDR recovery, discontinuity IDR, or IDR with backlog >= 3).
                // Never flush right before a P-frame!
                let flushBeforeIDR = isKeyframe && (
                    gopDecision.shouldFlushBeforeDecode || pendingQueueDepth >= idrCatchupBacklogThreshold
                )
                if flushBeforeIDR {
                    catchupFlushesCount &+= 1
                }
                decision = .enqueue(flushBeforeEnqueue: flushBeforeIDR)
            } else {
                droppedFramesCount &+= 1
                if gopDecision.shouldRequestPLI {
                    pliRequestsCount &+= 1
                    decision = .dropAndRequestPLI(flushLayer: gopDecision.shouldFlushBeforeDecode, shouldSendPLI: true)
                } else {
                    decision = .dropSilently
                }
            }
        }

        let snap = DesktopSmoothRenderLagStats(
            droppedFrames: droppedFramesCount,
            pliRequests: pliRequestsCount,
            catchupFlushes: catchupFlushesCount,
            awaitingKeyframe: gopTracker.awaitingKeyframe
        )
        return (decision, snap)
    }

    public var stats: DesktopSmoothRenderLagStats {
        lock.lock()
        let snap = DesktopSmoothRenderLagStats(
            droppedFrames: droppedFramesCount,
            pliRequests: pliRequestsCount,
            catchupFlushes: catchupFlushesCount,
            awaitingKeyframe: gopTracker.awaitingKeyframe
        )
        lock.unlock()
        return snap
    }

    public var droppedFrames: UInt64 { stats.droppedFrames }
    public var pliRequests: UInt64 { stats.pliRequests }
    public var catchupFlushes: UInt64 { stats.catchupFlushes }
    public var awaitingKeyframe: Bool { stats.awaitingKeyframe }
}

// MARK: - GOP Continuity, Orphan P-Frame Skip & Fast Throttled PLI

public struct DesktopGOPFrameDecision: Equatable, Sendable {
    public let shouldDecode: Bool
    public let shouldFlushBeforeDecode: Bool
    public let shouldRequestPLI: Bool
    public let droppedOrphanPFrame: Bool
    public let reason: String?

    public init(
        shouldDecode: Bool,
        shouldFlushBeforeDecode: Bool = false,
        shouldRequestPLI: Bool = false,
        droppedOrphanPFrame: Bool = false,
        reason: String? = nil
    ) {
        self.shouldDecode = shouldDecode
        self.shouldFlushBeforeDecode = shouldFlushBeforeDecode
        self.shouldRequestPLI = shouldRequestPLI
        self.droppedOrphanPFrame = droppedOrphanPFrame
        self.reason = reason
    }
}

/// Tracks V2 video frame sequence continuity and stream epoch to skip doomed orphan P-frames
/// after packet loss or discontinuity, and throttles PLI (Picture Loss Indication) requests
/// (default 120ms cooldown) until a clean IDR keyframe restores the GOP.
public struct DesktopGOPContinuityTracker: Sendable {
    public private(set) var awaitingKeyframe: Bool = true
    public private(set) var lastSeq: UInt32? = nil
    public private(set) var lastEpoch: UInt16? = nil
    public private(set) var lastPLISentAt: TimeInterval = 0
    public private(set) var frameDropCount: UInt64 = 0
    public private(set) var pliCount: UInt64 = 0
    public let pliCooldownSeconds: TimeInterval

    public init(pliCooldownSeconds: TimeInterval = 0.12) {
        self.pliCooldownSeconds = max(0.05, pliCooldownSeconds)
    }

    public mutating func reset() {
        awaitingKeyframe = true
        lastSeq = nil
        lastEpoch = nil
        lastPLISentAt = 0
        frameDropCount = 0
        pliCount = 0
    }

    public mutating func evaluateFrame(
        seq: UInt32,
        epoch: UInt16,
        isKey: Bool,
        isDiscontinuity: Bool,
        now: TimeInterval = ProcessInfo.processInfo.systemUptime
    ) -> DesktopGOPFrameDecision {
        let epochChanged = (lastEpoch != nil && epoch != lastEpoch!)

        if isDiscontinuity || epochChanged {
            if isKey {
                awaitingKeyframe = false
                lastSeq = seq
                lastEpoch = epoch
                return DesktopGOPFrameDecision(
                    shouldDecode: true,
                    shouldFlushBeforeDecode: true,
                    shouldRequestPLI: false,
                    droppedOrphanPFrame: false,
                    reason: isDiscontinuity ? "discontinuity_idr" : "epoch_change_idr"
                )
            }
            awaitingKeyframe = true
            lastEpoch = epoch
            lastSeq = nil
            frameDropCount &+= 1
            let firePLI = tryFirePLI(now: now)
            return DesktopGOPFrameDecision(
                shouldDecode: false,
                shouldFlushBeforeDecode: true,
                shouldRequestPLI: firePLI,
                droppedOrphanPFrame: true,
                reason: isDiscontinuity ? "discontinuity_orphan_pframe" : "epoch_change_orphan_pframe"
            )
        }

        if isKey {
            let wasAwaiting = awaitingKeyframe
            awaitingKeyframe = false
            lastSeq = seq
            lastEpoch = epoch
            return DesktopGOPFrameDecision(
                shouldDecode: true,
                shouldFlushBeforeDecode: wasAwaiting,
                shouldRequestPLI: false,
                droppedOrphanPFrame: false,
                reason: wasAwaiting ? "idr_recovery" : nil
            )
        }

        if awaitingKeyframe {
            frameDropCount &+= 1
            let firePLI = tryFirePLI(now: now)
            return DesktopGOPFrameDecision(
                shouldDecode: false,
                shouldFlushBeforeDecode: false,
                shouldRequestPLI: firePLI,
                droppedOrphanPFrame: true,
                reason: "awaiting_keyframe"
            )
        }

        if let prev = lastSeq {
            let delta = seq &- prev
            if delta == 0 || delta > 0x8000_0000 {
                // Duplicate or late out-of-order P-frame; drop without invalidating the active GOP.
                frameDropCount &+= 1
                return DesktopGOPFrameDecision(
                    shouldDecode: false,
                    shouldFlushBeforeDecode: false,
                    shouldRequestPLI: false,
                    droppedOrphanPFrame: true,
                    reason: "out_of_order_pframe"
                )
            }
            if delta > 1 {
                // Sequence gap detected: reference chain is broken; skip orphan P-frames and fire PLI.
                awaitingKeyframe = true
                frameDropCount &+= 1
                let firePLI = tryFirePLI(now: now)
                return DesktopGOPFrameDecision(
                    shouldDecode: false,
                    shouldFlushBeforeDecode: true,
                    shouldRequestPLI: firePLI,
                    droppedOrphanPFrame: true,
                    reason: "seq_gap"
                )
            }
        }

        lastSeq = seq
        lastEpoch = epoch
        return DesktopGOPFrameDecision(
            shouldDecode: true,
            shouldFlushBeforeDecode: false,
            shouldRequestPLI: false,
            droppedOrphanPFrame: false,
            reason: nil
        )
    }

    /// Marks the stream corrupted (parse error, VideoToolbox decode failure, or renderer failure),
    /// enters `awaitingKeyframe`, and returns `true` if a throttled PLI should be emitted now.
    public mutating func recordCorruptionOrDecodeFailure(
        now: TimeInterval = ProcessInfo.processInfo.systemUptime
    ) -> Bool {
        awaitingKeyframe = true
        frameDropCount &+= 1
        return tryFirePLI(now: now)
    }

    private mutating func tryFirePLI(now: TimeInterval) -> Bool {
        if lastPLISentAt == 0 || (now - lastPLISentAt) >= pliCooldownSeconds {
            lastPLISentAt = now
            pliCount &+= 1
            return true
        }
        return false
    }
}
