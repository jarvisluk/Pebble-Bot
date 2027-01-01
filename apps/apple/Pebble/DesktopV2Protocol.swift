import Foundation
enum DesktopV2ErrorMapper {
    static let allErrorCodes: [String: String] = ["screen_recording_denied": "deskScreenRecordingDenied", "accessibility_denied": "deskAccessibilityDenied", "capture_stalled": "deskCaptureStalled", "capture_interrupted": "deskCaptureInterrupted", "stream_timeout": "deskStreamTimeout", "decoder_failed": "deskDecoderFailed", "target_offline": "deskTargetOffline", "input_disabled": "deskInputDisabled", "input_overloaded": "deskInputOverloaded", "too_many_viewers": "deskTooManyViewers", "unsupported_slot": "deskUnsupportedSlot", "peer_view_disabled": "deskPeerViewDisabled", "peer_control_disabled": "deskPeerControlDisabled", "self_control_blocked": "deskSelfControlBlocked", "ffmpeg_missing": "deskFFmpegMissing", "display_asleep": "deskDisplayAsleep", "screen_locked": "deskScreenLocked", "permission_denied": "deskPermissionDenied", "no_display": "deskNoDisplay"]
    static func i18nKey(for code: String) -> String? {
        let normalized = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if let key = allErrorCodes[normalized] { return key }; if normalized == "control_held" { return "deskControlHeld" }; return nil
    }
    static func stateI18nKey(for state: DesktopSessionState) -> String? {
        switch state {
        case .connecting: return "deskStateConnecting"; case .waitingFirstFrame: return "deskStateWaitingFrame"; case .reconnecting: return "deskStateReconnecting"; case .paused: return "deskStatePaused"; case .blockedPermission: return "deskScreenRecordingDenied"; case .disconnected, .streaming, .degradedPolling, .error: return nil
        }
    }
    static func isTerminalTargetError(_ code: String) -> Bool {
        let clean = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if DesktopV2ErrorClassifier.fatalErrorCodes.contains(clean) {
            return true
        }
        switch clean {
        case "screen_locked", "display_asleep", "no_display",
             "http_502", "http_503", "bad_gateway", "service_unavailable",
             "ws_connect_failed", "network_error":
            return true
        default: return false
        }
    }
}
struct DesktopTargetDescriptor: Equatable, Sendable { var id: String; var canonicalId: String?; var local: Bool?; var virtual: Bool? = nil; var selfControl: Bool? = nil }
enum DesktopTargetResolver {
    static func isVirtual(_ target: String) -> Bool {
        let lower = target.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); return lower.hasPrefix("virtual:") || lower.contains(":virtual:")
    }
    static func isLoopbackURL(_ rawURL: String) -> Bool {
        let utf8 = rawURL.utf8
        var start = utf8.startIndex
        var end = utf8.endIndex
        while start < end && (utf8[start] == 0x20 || utf8[start] == 0x09 || utf8[start] == 0x0A || utf8[start] == 0x0D) {
            utf8.formIndex(after: &start)
        }
        while end > start {
            let prev = utf8.index(before: end)
            let b = utf8[prev]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { end = prev } else { break }
        }
        guard start < end else { return false }
        // Find "://" scheme separator in ASCII fast path.
        var schemeSep: String.UTF8View.Index? = nil
        var idx = start
        while idx < end {
            let b = utf8[idx]
            if b >= 0x80 {
                // Non-ASCII: fall back to Foundation URLComponents.
                guard let comps = URLComponents(string: rawURL.trimmingCharacters(in: .whitespacesAndNewlines)),
                      let host = comps.host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(), !host.isEmpty else { return false }
                let clean = host.trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
                return clean == "localhost" || clean == "::1" || clean == "127.0.0.1" || clean.hasPrefix("127.")
            }
            if b == 0x3A { // ':'
                let n1 = utf8.index(after: idx)
                if n1 < end && utf8[n1] == 0x2F {
                    let n2 = utf8.index(after: n1)
                    if n2 < end && utf8[n2] == 0x2F {
                        schemeSep = utf8.index(after: n2)
                    }
                }
                break
            }
            if b == 0x2F || b == 0x3F || b == 0x23 { break } // '/', '?', '#'
            utf8.formIndex(after: &idx)
        }
        guard var hostStart = schemeSep, hostStart < end else { return false }
        // Authority ends at '/', '?', or '#'.
        var authEnd = hostStart
        while authEnd < end {
            let b = utf8[authEnd]
            if b == 0x2F || b == 0x3F || b == 0x23 { break }
            if b == 0x40 { // '@' userinfo -> host starts after '@'
                hostStart = utf8.index(after: authEnd)
            }
            utf8.formIndex(after: &authEnd)
        }
        guard hostStart < authEnd else { return false }
        var hostEnd = authEnd
        if utf8[hostStart] == 0x5B { // '[' IPv6 literal
            var closeBracket = utf8.index(after: hostStart)
            var foundClose = false
            while closeBracket < authEnd {
                if utf8[closeBracket] == 0x5D { foundClose = true; break }
                utf8.formIndex(after: &closeBracket)
            }
            guard foundClose else { return false }
            hostStart = utf8.index(after: hostStart)
            hostEnd = closeBracket
        } else {
            var colon = hostStart
            while colon < authEnd {
                if utf8[colon] == 0x3A { hostEnd = colon; break }
                utf8.formIndex(after: &colon)
            }
        }
        let hostLen = utf8.distance(from: hostStart, to: hostEnd)
        guard hostLen > 0 else { return false }
        if hostLen == 3 {
            // "::1"
            let i0 = hostStart
            let i1 = utf8.index(after: i0)
            let i2 = utf8.index(after: i1)
            return utf8[i0] == 0x3A && utf8[i1] == 0x3A && utf8[i2] == 0x31
        }
        if hostLen >= 4 {
            // "127."
            let i0 = hostStart
            let i1 = utf8.index(after: i0)
            let i2 = utf8.index(after: i1)
            let i3 = utf8.index(after: i2)
            if utf8[i0] == 0x31 && utf8[i1] == 0x32 && utf8[i2] == 0x37 && utf8[i3] == 0x2E {
                return true
            }
        }
        if hostLen == 9 {
            // ASCII case-insensitive "localhost"
            let target: (UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8) = (0x6C, 0x6F, 0x63, 0x61, 0x6C, 0x68, 0x6F, 0x73, 0x74)
            var p = hostStart
            @inline(__always) func eqLower(_ expected: UInt8) -> Bool {
                let b = utf8[p]
                utf8.formIndex(after: &p)
                return ((b >= 0x41 && b <= 0x5A) ? (b + 32) : b) == expected
            }
            return eqLower(target.0) && eqLower(target.1) && eqLower(target.2)
                && eqLower(target.3) && eqLower(target.4) && eqLower(target.5)
                && eqLower(target.6) && eqLower(target.7) && eqLower(target.8)
        }
        return false
    }
    static func isLocal(target: String, targets: [DesktopTargetDescriptor] = [], selfHostId: String = "", clusterActiveHostId: String = "") -> Bool {
        let clean = target.trimmingCharacters(in: .whitespacesAndNewlines); let lookup = clean.isEmpty ? "local" : clean; if let matched = targets.first(where: { $0.id == lookup || $0.canonicalId == lookup }), let localFlag = matched.local { return localFlag }; if clean.isEmpty || clean == "local" || clean.hasPrefix("virtual:") || clean.hasPrefix("local:virtual:") { return true }; let hostId = !selfHostId.isEmpty ? selfHostId : clusterActiveHostId
        if !hostId.isEmpty {
            let prefix = "host:\(hostId)"; if clean == prefix || clean.hasPrefix("\(prefix):virtual:") { return true }
        }
        return false
    }
    static func isSelfControl(target: String, targets: [DesktopTargetDescriptor] = [], selfHostId: String = "", clusterActiveHostId: String = "", canHostLocalDesktop: Bool, clientSameHost: Bool? = nil, managedLocal: Bool = false, managedRemote: Bool = false, baseURL: String = "", localClientHostId: String = "", localClientNodeId: String = "") -> Bool {
        let clean = target.trimmingCharacters(in: .whitespacesAndNewlines); if isVirtual(clean) { return false }; let lookup = clean.isEmpty ? "local" : clean; let matched = targets.first(where: { $0.id == lookup || $0.canonicalId == lookup }); if matched?.virtual == true { return false }; if let explicit = matched?.selfControl { return explicit }; guard canHostLocalDesktop else { return false }; let cleanClientHost = localClientHostId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanClientHost.isEmpty {
            let hostTarget = "host:\(cleanClientHost)"; if clean.caseInsensitiveCompare(hostTarget) == .orderedSame
                || (matched?.canonicalId?.caseInsensitiveCompare(hostTarget) == .orderedSame) { return true }
        }
        let cleanClientNode = localClientNodeId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanClientNode.isEmpty {
            let nodeTarget = "node:\(cleanClientNode)"; if clean.caseInsensitiveCompare(cleanClientNode) == .orderedSame
                || clean.caseInsensitiveCompare(nodeTarget) == .orderedSame
                || (matched?.canonicalId?.caseInsensitiveCompare(nodeTarget) == .orderedSame) { return true }
        }
        let isLocal = isLocal(target: clean, targets: targets, selfHostId: selfHostId, clusterActiveHostId: clusterActiveHostId); guard isLocal else { return false }; let effectiveSelfHost = (!selfHostId.isEmpty ? selfHostId : clusterActiveHostId).trimmingCharacters(in: .whitespacesAndNewlines); if !cleanClientHost.isEmpty && !effectiveSelfHost.isEmpty { return cleanClientHost.caseInsensitiveCompare(effectiveSelfHost) == .orderedSame }; if let clientSameHost { return clientSameHost }; if managedLocal { return true }; if managedRemote { return false }; return isLoopbackURL(baseURL)
    }
}
enum DesktopSessionTiming {
    static let wsConnectTimeoutMs: Int = 2_500; static let wsConnectTimeoutCellularMs: Int = 3_500; static let firstFrameWatchdogMs: Int = 3_000; static let maxEpochWatchdogResets: Int = 2; static let pingIntervalMs: Int = 5_000; static let pongTimeoutMs: Int = 15_000; static let fastProbeTimeoutMs: Int = 1_500; static let backgroundKeepaliveGraceSec: TimeInterval = 25; static let reconnectBackoffMs: [Int] = [500, 1_000, 2_000, 4_000, 8_000]; static let reconnectJitterFraction: Double = 0.20; static let streamingResetMs: Int64 = 10_000; static let framePollTimeoutMs: Int = 2_500; static let framePollErrorThreshold: Int = 2; static let maxInitialTierRetries: Int = 0; static let maxTransientOfflineRetries: Int = 2; static let maxReconnectBeforeStepDown: Int = 3; static let maxTotalReconnects: Int = 5; static let maxConsecutiveDecodeFailures: Int = 3
    static func backoffDelayMs(attempt: Int, jitterUnit: Double? = nil) -> Int {
        let idx = min(max(0, attempt), reconnectBackoffMs.count - 1); let base = Double(reconnectBackoffMs[idx]); let u = max(-1.0, min(1.0, jitterUnit ?? Double.random(in: -1.0...1.0))); return max(100, Int((base * (1.0 + reconnectJitterFraction * u)).rounded()))
    }
    static func makeTraceId() -> String {
        let hex = String(format: "%08x", UInt32.random(in: 0...UInt32.max))
        return "ds_\(hex)"
    }
    static func effectiveFirstFrameWatchdogMs(
        baseTimeoutMs: Int = firstFrameWatchdogMs,
        isCellular: Bool,
        isRemoteLink: Bool,
        tier: DesktopTransportTier
    ) -> Int {
        if isCellular {
            return max(baseTimeoutMs, 8_000)
        }
        if isRemoteLink {
            return max(baseTimeoutMs, tier == .v2JPEG ? 8_000 : 6_000)
        }
        return baseTimeoutMs
    }
    static func buildConnectStatusText(
        state: DesktopSessionState,
        tier: DesktopTransportTier,
        elapsedSec: Double,
        wsOpen: Bool,
        videoReady: Bool,
        videoReadyCodec: String,
        codecConfigReady: Bool,
        binaryPackets: Int,
        keyFrames: Int,
        formatDescNilDrops: Int,
        layerNilDrops: Int,
        lastServerStage: String,
        lastStageDetail: String,
        lastStageWarning: String
    ) -> (substatus: String, stallHint: String) {
        let isStillJPEG = tier == .v2JPEG || videoReadyCodec.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "jpeg"
        let substatus: String
        if state == .degradedPolling {
            substatus = "Fetching compat frame…"
        } else if !lastStageDetail.isEmpty {
            substatus = lastStageDetail
        } else if !lastServerStage.isEmpty && !videoReady {
            substatus = lastServerStage
        } else if !wsOpen {
            substatus = "Opening WebSocket…"
        } else if !videoReady {
            substatus = "Waiting for video_ready…"
        } else if isStillJPEG {
            substatus = binaryPackets == 0 ? "Waiting for first JPEG frame…" : "Decoding JPEG frame…"
        } else if !codecConfigReady {
            substatus = "Waiting for codec config…"
        } else if keyFrames == 0 {
            substatus = "Waiting for keyframe…"
        } else if layerNilDrops > 0 {
            substatus = "Waiting for display layer…"
        } else {
            substatus = "Decoding first frame…"
        }
        let stallHint: String
        if elapsedSec >= 2.5 {
            if state == .degradedPolling {
                stallHint = "Compat snapshot fetch is taking longer than expected."
            } else if !lastStageWarning.isEmpty {
                stallHint = lastStageWarning
            } else if !wsOpen {
                stallHint = "WebSocket handshake is taking longer than expected."
            } else if !videoReady {
                stallHint = "Socket is open, waiting for remote encoder to start."
            } else if isStillJPEG {
                stallHint = binaryPackets == 0
                    ? "Stream initialized, waiting for first JPEG frame over network."
                    : "JPEG frame received, waiting for image decoder output."
            } else if formatDescNilDrops > 0 || (binaryPackets > 0 && !codecConfigReady) {
                stallHint = "Receiving video stream without codec configuration yet."
            } else if layerNilDrops > 0 {
                stallHint = "Video frames arrived before display surface attached."
            } else if binaryPackets == 0 {
                stallHint = "Stream initialized, but no video packets received yet."
            } else if keyFrames == 0 {
                stallHint = "Received \(binaryPackets) packets, waiting for a keyframe."
            } else {
                stallHint = "Keyframe received, waiting for hardware decoder output."
            }
        } else {
            stallHint = ""
        }
        return (substatus, stallHint)
    }
}
struct DesktopConnectStageEvent: Equatable, Sendable {
    var traceId: String = ""
    var stage: String = ""
    var detail: String = ""
    var transport: String = ""
    var route: String = ""
    var peerAddr: String = ""
    var elapsedMs: Int = 0
    var attempt: Int = 0
    var warning: String = ""
    var errorCode: String = ""
}
enum DesktopSessionState: String, Equatable, Sendable, CaseIterable {
    case disconnected; case connecting; case waitingFirstFrame = "waiting_first_frame"; case streaming; case reconnecting; case degradedPolling = "degraded_polling"; case paused; case blockedPermission = "blocked_permission"; case error
    var hasActiveOverlayCTA: Bool {
        switch self {
        case .connecting, .waitingFirstFrame, .degradedPolling, .paused, .blockedPermission, .error: return true
        case .disconnected, .streaming, .reconnecting: return false
        }
    }
}
enum DesktopTransportTier: String, Equatable, Sendable {
    case v2HEVC = "v2-hevc"; case v2H264 = "v2-h264"; case v2JPEG = "v2-jpeg"; case v1HEVC = "v1-hevc"; case v1H264 = "v1-h264"; case degradedPolling = "degraded-polling"
    var isV2: Bool {
        switch self {
        case .v2HEVC, .v2H264, .v2JPEG: return true; case .v1HEVC, .v1H264, .degradedPolling: return false
        }
    }
    var isPolling: Bool { self == .degradedPolling }
    var codecQuery: String {
        switch self {
        case .v2HEVC, .v1HEVC: return "hevc"; case .v2H264, .v1H264: return "h264"; case .v2JPEG, .degradedPolling: return "jpeg"
        }
    }
}
func isNodeDesktopTarget(_ target: String) -> Bool { target.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().hasPrefix("node:") }
struct DesktopSessionCapabilities: Equatable, Sendable {
    var supportsV2: Bool; var supportsV2HEVC: Bool; var supportsV1H264: Bool; var supportsV1HEVC: Bool; var isLocalTarget: Bool; var clientHWHEVC: Bool; var supportsV2RemoteVideo: Bool = false
    func buildTierLadder() -> [DesktopTransportTier] {
        if supportsV2 {
            if isLocalTarget || supportsV2RemoteVideo {
                if supportsV2HEVC && clientHWHEVC { return [.v2HEVC, .v2H264, .v2JPEG, .degradedPolling] }; return [.v2H264, .v2JPEG, .degradedPolling]
            }
            return [.v2JPEG, .degradedPolling]
        }
        if isLocalTarget && supportsV1H264 {
            if supportsV1HEVC && clientHWHEVC { return [.v1HEVC, .v1H264, .degradedPolling] }; return [.v1H264, .degradedPolling]
        }
        return [.degradedPolling]
    }
}
enum DesktopSessionEvent: Equatable, Sendable {
    case open(capabilities: DesktopSessionCapabilities); case wsOpened(attemptId: Int); case wsConnectTimeout(attemptId: Int); case wsFailed(attemptId: Int, code: String, message: String); case firstFrameRendered(attemptId: Int, nowMs: Int64); case firstFrameTimeout(attemptId: Int); case decoderFailed(attemptId: Int, message: String); case streamDropped(attemptId: Int, code: String, message: String, nowMs: Int64); case pongTimeout(attemptId: Int, nowMs: Int64); case probeFailed(attemptId: Int, nowMs: Int64); case reconnectTimerFired(attemptId: Int); case pollFrameRendered(attemptId: Int); case pollError(attemptId: Int, code: String, message: String); case serverError(attemptId: Int, code: String, message: String, retryable: Bool); case targetStateChanged(attemptId: Int, state: String, code: String, message: String); case streamingHeartbeat(attemptId: Int, nowMs: Int64); case pause; case resume; case manualRetry(capabilities: DesktopSessionCapabilities); case switchCompat; case permissionGranted(capabilities: DesktopSessionCapabilities); case disconnect
}
enum DesktopSessionEffect: Equatable, Sendable {
    case startVideoWS(attemptId: Int, tier: DesktopTransportTier, connectTimeoutMs: Int); case startFirstFrameWatchdog(attemptId: Int, timeoutMs: Int); case startPolling(attemptId: Int); case scheduleReconnect(attemptId: Int, delayMs: Int); case requestKeyframe; case stopTransport; case cancelTimers
}
struct DesktopSessionFSM: Equatable, Sendable {
    private(set) var state: DesktopSessionState = .disconnected; private(set) var attemptId: Int = 0; private(set) var ladder: [DesktopTransportTier] = [.degradedPolling]; private(set) var tierIndex: Int = 0; private(set) var initialTierRetries: Int = 0; private(set) var transientOfflineRetries: Int = 0; private(set) var reconnectAttempts: Int = 0; private(set) var totalReconnectAttempts: Int = 0; private(set) var consecutiveDecodeFailures: Int = 0; private(set) var consecutivePollErrors: Int = 0; private(set) var lastErrorCode: String = ""; private(set) var lastErrorMessage: String = ""; private(set) var streamingStartedAtMs: Int64? = nil; private(set) var hasRenderedFrameInSession: Bool = false
    var currentTier: DesktopTransportTier {
        guard tierIndex >= 0, tierIndex < ladder.count else { return .degradedPolling }; return ladder[tierIndex]
    }
    mutating func handle(_ event: DesktopSessionEvent, jitterUnit: Double? = nil) -> [DesktopSessionEffect] {
        switch event {
        case .open(let caps): return startFresh(capabilities: caps); case .manualRetry(let caps): return startFresh(capabilities: caps)
        case .permissionGranted(let caps):
            guard state == .blockedPermission || state == .error || state == .disconnected else { return [] }; return startFresh(capabilities: caps)
        case .disconnect:
            attemptId += 1; state = .disconnected; initialTierRetries = 0; transientOfflineRetries = 0; reconnectAttempts = 0; totalReconnectAttempts = 0; consecutiveDecodeFailures = 0; consecutivePollErrors = 0; streamingStartedAtMs = nil; hasRenderedFrameInSession = false; return [.cancelTimers, .stopTransport]
        case .pause:
            guard state == .streaming || state == .degradedPolling || state == .connecting || state == .waitingFirstFrame || state == .reconnecting else { return [] }; attemptId += 1; state = .paused; streamingStartedAtMs = nil; return [.cancelTimers, .stopTransport]
        case .resume:
            guard state == .paused else { return [] }; initialTierRetries = 0; transientOfflineRetries = 0; return startCurrentTier(preserveRenderedFrame: hasRenderedFrameInSession)
        case .switchCompat:
            guard state == .error || state == .connecting || state == .waitingFirstFrame || state == .reconnecting else { return [] }; attemptId += 1
            if let pollIdx = ladder.firstIndex(of: .degradedPolling) { tierIndex = pollIdx } else {
                ladder.append(.degradedPolling); tierIndex = ladder.count - 1
            }
            state = .degradedPolling; initialTierRetries = 0; transientOfflineRetries = 0; consecutivePollErrors = 0; lastErrorCode = ""; lastErrorMessage = ""; streamingStartedAtMs = nil; return [.cancelTimers, .stopTransport, .startPolling(attemptId: attemptId)]
        case .wsOpened(let aid):
            guard aid == attemptId else { return [] }
            switch state {
            case .connecting:
                state = .waitingFirstFrame; return [.startFirstFrameWatchdog(attemptId: aid, timeoutMs: DesktopSessionTiming.firstFrameWatchdogMs)]
            case .reconnecting: return [.startFirstFrameWatchdog(attemptId: aid, timeoutMs: DesktopSessionTiming.firstFrameWatchdogMs)]
            default: return []
            }
        case .wsConnectTimeout(let aid):
            guard aid == attemptId else { return [] }
            if state == .connecting && !hasRenderedFrameInSession {
                return enterError(code: "stream_timeout", message: "")
            }
            return handleTransportFailure(code: "stream_timeout", message: "", jitterUnit: jitterUnit)
        case .wsFailed(let aid, let code, let message):
            guard aid == attemptId else { return [] }; let cleanCode = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if cleanCode == "screen_recording_denied" || cleanCode == "permission_denied" { return enterBlockedPermission(message: message) }; if cleanCode == "target_offline" && (state == .connecting || state == .waitingFirstFrame || state == .reconnecting) { return handleTransientOffline(code: cleanCode, message: message, jitterUnit: jitterUnit) }; if DesktopV2ErrorMapper.isTerminalTargetError(cleanCode) { return enterError(code: cleanCode, message: message) }; if state == .connecting && !hasRenderedFrameInSession { return enterError(code: cleanCode.isEmpty ? "ws_connect_failed" : cleanCode, message: message) }; return handleTransportFailure(code: cleanCode.isEmpty ? "stream_timeout" : cleanCode, message: message, jitterUnit: jitterUnit)
        case .firstFrameRendered(let aid, let nowMs):
            guard aid == attemptId else { return [] }; guard state == .waitingFirstFrame || state == .connecting || state == .reconnecting || state == .streaming else { return [] }; let wasStreaming = (state == .streaming); state = .streaming; hasRenderedFrameInSession = true; initialTierRetries = 0; transientOfflineRetries = 0; consecutiveDecodeFailures = 0; consecutivePollErrors = 0; lastErrorCode = ""; lastErrorMessage = ""; if !wasStreaming { streamingStartedAtMs = nowMs } else { maybeResetBackoffAfterStability(nowMs: nowMs) }; return [.cancelTimers]
        case .streamingHeartbeat(let aid, let nowMs):
            guard aid == attemptId, state == .streaming else { return [] }; maybeResetBackoffAfterStability(nowMs: nowMs); return []
        case .firstFrameTimeout(let aid):
            guard aid == attemptId else { return [] }; guard state == .waitingFirstFrame || state == .connecting || state == .reconnecting else { return [] }; return handleTransportFailure(code: "stream_timeout", message: "", jitterUnit: jitterUnit)
        case .decoderFailed(let aid, let message):
            guard aid == attemptId else { return [] }
            if state == .streaming {
                consecutiveDecodeFailures += 1; if consecutiveDecodeFailures < DesktopSessionTiming.maxConsecutiveDecodeFailures { return [.requestKeyframe] }; consecutiveDecodeFailures = 0; return enterReconnecting(code: "decoder_failed", message: message, nowMs: nil, jitterUnit: jitterUnit)
            }
            guard state == .waitingFirstFrame || state == .connecting || state == .reconnecting else { return [] }; return handleTransportFailure(code: "decoder_failed", message: message, jitterUnit: jitterUnit)
        case .streamDropped(let aid, let code, let message, let nowMs):
            guard aid == attemptId else { return [] }; let cleanCode = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if cleanCode == "screen_recording_denied" || cleanCode == "permission_denied" { return enterBlockedPermission(message: message) }; if cleanCode == "target_offline" && (state == .connecting || state == .waitingFirstFrame || state == .reconnecting) { return handleTransientOffline(code: cleanCode, message: message, jitterUnit: jitterUnit) }; if DesktopV2ErrorMapper.isTerminalTargetError(cleanCode) { return enterError(code: cleanCode, message: message) }; if state == .streaming { return enterReconnecting(code: cleanCode, message: message, nowMs: nowMs, jitterUnit: jitterUnit) }; if state == .connecting && !hasRenderedFrameInSession { return enterError(code: cleanCode.isEmpty ? "ws_connect_failed" : cleanCode, message: message) }; if state == .connecting || state == .waitingFirstFrame || state == .reconnecting { return handleTransportFailure(code: cleanCode, message: message, jitterUnit: jitterUnit) }; return []
        case .pongTimeout(let aid, let nowMs):
            guard aid == attemptId else { return [] }; if state == .streaming { return enterReconnecting(code: "stream_timeout", message: "", nowMs: nowMs, jitterUnit: jitterUnit) }; if state == .connecting || state == .waitingFirstFrame || state == .reconnecting { return handleTransportFailure(code: "stream_timeout", message: "", jitterUnit: jitterUnit) }; return []
        case .probeFailed(let aid, let nowMs):
            guard aid == attemptId else { return [] }; if state == .streaming || state == .connecting || state == .waitingFirstFrame || state == .reconnecting { return enterImmediateReconnecting(code: "stream_timeout", message: "", nowMs: nowMs) }; return []
        case .reconnectTimerFired(let aid):
            guard aid == attemptId, state == .reconnecting else { return [] }; return [.startVideoWS(attemptId: aid, tier: currentTier, connectTimeoutMs: DesktopSessionTiming.wsConnectTimeoutMs)]
        case .pollFrameRendered(let aid):
            guard aid == attemptId, state == .degradedPolling else { return [] }; transientOfflineRetries = 0; consecutivePollErrors = 0; hasRenderedFrameInSession = true; lastErrorCode = ""; lastErrorMessage = ""; return []
        case .pollError(let aid, let code, let message):
            guard aid == attemptId, state == .degradedPolling else { return [] }; if code == "screen_recording_denied" { return enterBlockedPermission(message: message) }; if DesktopV2ErrorMapper.isTerminalTargetError(code) { return enterError(code: code, message: message) }; consecutivePollErrors += 1; if consecutivePollErrors >= DesktopSessionTiming.framePollErrorThreshold { return enterError(code: code.isEmpty ? "stream_timeout" : code, message: message) }; return []
        case .serverError(let aid, let code, let message, let retryable):
            guard aid == attemptId else { return [] }; if code == "screen_recording_denied" { return enterBlockedPermission(message: message) }; if code == "target_offline" && (state == .connecting || state == .waitingFirstFrame || state == .reconnecting) { return handleTransientOffline(code: code, message: message, jitterUnit: jitterUnit) }; if !retryable || DesktopV2ErrorMapper.isTerminalTargetError(code) { return enterError(code: code, message: message) }; if code == "capture_interrupted" && state == .streaming { return enterReconnecting(code: code, message: message, nowMs: nil, jitterUnit: jitterUnit) }; return handleTransportFailure(code: code, message: message, jitterUnit: jitterUnit)
        case .targetStateChanged(let aid, let targetState, let code, let message):
            guard aid == attemptId else { return [] }; let st = targetState.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if st == "permission_denied" || code == "screen_recording_denied" { return enterBlockedPermission(message: message) }
            if st == "offline" {
                let errCode = code.isEmpty ? "target_offline" : code
                if state == .connecting || state == .waitingFirstFrame || state == .reconnecting {
                    return handleTransientOffline(code: errCode, message: message, jitterUnit: jitterUnit)
                }
                return enterError(code: errCode, message: message)
            }
            if st == "locked" {
                let errCode = code.isEmpty ? "screen_locked" : code; return enterError(code: errCode, message: message)
            }
            if st == "asleep" {
                let errCode = code.isEmpty ? "display_asleep" : code; return enterError(code: errCode, message: message)
            }
            if st == "stopped" || st == "frozen" {
                let errCode = code.isEmpty ? "target_offline" : code; return enterError(code: errCode, message: message)
            }
            return []
        }
    }
    private mutating func startFresh(capabilities: DesktopSessionCapabilities) -> [DesktopSessionEffect] {
        ladder = capabilities.buildTierLadder(); tierIndex = 0; initialTierRetries = 0; transientOfflineRetries = 0; reconnectAttempts = 0; totalReconnectAttempts = 0; consecutiveDecodeFailures = 0; consecutivePollErrors = 0; lastErrorCode = ""; lastErrorMessage = ""; streamingStartedAtMs = nil; hasRenderedFrameInSession = false; return startCurrentTier(preserveRenderedFrame: false)
    }
    private mutating func startCurrentTier(preserveRenderedFrame: Bool) -> [DesktopSessionEffect] {
        attemptId += 1; let aid = attemptId; consecutiveDecodeFailures = 0; consecutivePollErrors = 0; streamingStartedAtMs = nil; if !preserveRenderedFrame { hasRenderedFrameInSession = false }; let tier = currentTier
        if tier.isPolling {
            state = .degradedPolling; return [.cancelTimers, .stopTransport, .startPolling(attemptId: aid)]
        }
        state = .connecting; return [.cancelTimers, .stopTransport, .startVideoWS(attemptId: aid, tier: tier, connectTimeoutMs: DesktopSessionTiming.wsConnectTimeoutMs)]
    }
    private mutating func handleTransientOffline(code: String, message: String, jitterUnit: Double?) -> [DesktopSessionEffect] {
        if transientOfflineRetries < DesktopSessionTiming.maxTransientOfflineRetries {
            transientOfflineRetries += 1; streamingStartedAtMs = nil; lastErrorCode = code; lastErrorMessage = message; attemptId += 1; state = .reconnecting; let delay = DesktopSessionTiming.backoffDelayMs(attempt: transientOfflineRetries - 1, jitterUnit: jitterUnit); return [.cancelTimers, .stopTransport, .scheduleReconnect(attemptId: attemptId, delayMs: delay)]
        }
        return enterError(code: code.isEmpty ? "target_offline" : code, message: message)
    }
    private mutating func handleTransportFailure(code: String, message: String, jitterUnit: Double?) -> [DesktopSessionEffect] {
        if state == .reconnecting {
            reconnectAttempts += 1; totalReconnectAttempts += 1; lastErrorCode = code; lastErrorMessage = message; if totalReconnectAttempts >= DesktopSessionTiming.maxTotalReconnects { return enterError(code: code.isEmpty ? "stream_timeout" : code, message: message) }
            if reconnectAttempts >= DesktopSessionTiming.maxReconnectBeforeStepDown {
                reconnectAttempts = 0; return stepDownTier(code: code, message: message)
            }
            attemptId += 1; let delay = DesktopSessionTiming.backoffDelayMs(attempt: totalReconnectAttempts, jitterUnit: jitterUnit); return [.cancelTimers, .stopTransport, .scheduleReconnect(attemptId: attemptId, delayMs: delay)]
        }
        if code != "decoder_failed", !currentTier.isPolling, initialTierRetries < DesktopSessionTiming.maxInitialTierRetries {
            initialTierRetries += 1; lastErrorCode = code; lastErrorMessage = message; return startCurrentTier(preserveRenderedFrame: hasRenderedFrameInSession)
        }
        return stepDownTier(code: code, message: message)
    }
    private mutating func stepDownTier(code: String, message: String) -> [DesktopSessionEffect] {
        lastErrorCode = code; lastErrorMessage = message; initialTierRetries = 0
        if tierIndex + 1 < ladder.count {
            tierIndex += 1; return startCurrentTier(preserveRenderedFrame: hasRenderedFrameInSession)
        }
        return enterError(code: code.isEmpty ? "stream_timeout" : code, message: message)
    }
    private mutating func enterReconnecting(code: String, message: String, nowMs: Int64?, jitterUnit: Double?) -> [DesktopSessionEffect] {
        if let nowMs { maybeResetBackoffAfterStability(nowMs: nowMs) }; streamingStartedAtMs = nil; lastErrorCode = code; lastErrorMessage = message; if totalReconnectAttempts >= DesktopSessionTiming.maxTotalReconnects { return enterError(code: code.isEmpty ? "stream_timeout" : code, message: message) }; attemptId += 1; state = .reconnecting; let delay = DesktopSessionTiming.backoffDelayMs(attempt: totalReconnectAttempts, jitterUnit: jitterUnit); return [.cancelTimers, .stopTransport, .scheduleReconnect(attemptId: attemptId, delayMs: delay)]
    }
    private mutating func enterImmediateReconnecting(code: String, message: String, nowMs: Int64?) -> [DesktopSessionEffect] {
        if let nowMs { maybeResetBackoffAfterStability(nowMs: nowMs) }; streamingStartedAtMs = nil; lastErrorCode = code; lastErrorMessage = message; attemptId += 1; state = .reconnecting; return [.cancelTimers, .stopTransport, .startVideoWS(attemptId: attemptId, tier: currentTier, connectTimeoutMs: DesktopSessionTiming.wsConnectTimeoutMs)]
    }
    private mutating func enterBlockedPermission(message: String) -> [DesktopSessionEffect] {
        attemptId += 1; state = .blockedPermission; lastErrorCode = "screen_recording_denied"; lastErrorMessage = message; streamingStartedAtMs = nil; return [.cancelTimers, .stopTransport]
    }
    private mutating func enterError(code: String, message: String) -> [DesktopSessionEffect] {
        attemptId += 1; state = .error; lastErrorCode = code; lastErrorMessage = message; streamingStartedAtMs = nil; return [.cancelTimers, .stopTransport]
    }
    private mutating func maybeResetBackoffAfterStability(nowMs: Int64) {
        if let start = streamingStartedAtMs, nowMs - start >= DesktopSessionTiming.streamingResetMs {
            reconnectAttempts = 0; totalReconnectAttempts = 0
        }
    }
}
struct DesktopMacScrollAccumulator: Sendable {
    static let discreteLinePixels: Double = 16.0
    private var remainderX: Double = 0
    private var remainderY: Double = 0
    mutating func reset() {
        remainderX = 0
        remainderY = 0
    }
    mutating func consume(scrollingDeltaX: Double, scrollingDeltaY: Double, hasPreciseDeltas: Bool) -> (dx: Int, dy: Int)? {
        let scale = hasPreciseDeltas ? 1.0 : Self.discreteLinePixels
        let deltaX = scrollingDeltaX.isFinite ? -scrollingDeltaX * scale : 0
        let deltaY = scrollingDeltaY.isFinite ? -scrollingDeltaY * scale : 0
        remainderX += deltaX
        remainderY += deltaY
        let stepX = Int(remainderX)
        let stepY = Int(remainderY)
        remainderX -= Double(stepX)
        remainderY -= Double(stepY)
        guard stepX != 0 || stepY != 0 else { return nil }
        return (stepX, stepY)
    }
}
enum DesktopMacScrollHelper: Sendable {
    static func phaseString(
        mayBegin: Bool = false,
        began: Bool = false,
        changed: Bool = false,
        ended: Bool = false,
        cancelled: Bool = false
    ) -> String? {
        if cancelled { return "cancelled" }
        if ended { return "ended" }
        if began { return "began" }
        if changed { return "changed" }
        if mayBegin { return "may_begin" }
        return nil
    }

    static func momentumPhaseString(
        began: Bool = false,
        changed: Bool = false,
        ended: Bool = false,
        cancelled: Bool = false
    ) -> String? {
        if ended || cancelled { return "ended" }
        if began { return "began" }
        if changed { return "changed" }
        return nil
    }

    /// Normalizes a discrete macOS mouse-wheel event (where `hasPreciseScrollingDeltas == false`)
    /// into Web-direction integer line ticks (`+dx` right, `+dy` down).
    /// Prefers raw CGEvent discrete axis fields (`scrollWheelEventDeltaAxis2/1`) and falls back
    /// to `NSEvent.deltaX/deltaY` with a minimum magnitude of `±1` when non-zero.
    static func normalizeDiscreteWheel(
        cgDeltaX: Int?,
        cgDeltaY: Int?,
        fallbackDeltaX: Double,
        fallbackDeltaY: Double
    ) -> (dx: Int, dy: Int)? {
        let rawX: Int
        let rawY: Int
        if let cgX = cgDeltaX, let cgY = cgDeltaY, (cgX != 0 || cgY != 0) {
            rawX = cgX
            rawY = cgY
        } else {
            rawX = Self.floorMagnitudeOne(fallbackDeltaX)
            rawY = Self.floorMagnitudeOne(fallbackDeltaY)
        }
        // macOS wheel deltas use +Y = up, +X = left; negate to Web convention (+dy = down, +dx = right).
        let outX = -rawX
        let outY = -rawY
        if outX == 0 && outY == 0 {
            return nil
        }
        return (outX, outY)
    }

    static func normalizePreciseDelta(_ value: Double) -> Double {
        guard value.isFinite, value != 0 else { return 0 }
        return value
    }

    static func isLifecycleBoundary(phase: String?, momentumPhase: String?) -> Bool {
        switch phase {
        case "may_begin", "began", "ended", "cancelled":
            return true
        default:
            break
        }
        switch momentumPhase {
        case "began", "ended":
            return true
        default:
            return false
        }
    }

    static func shouldStripShift(
        scrollUnit: String,
        dx: Int,
        dy: Int
    ) -> Bool {
        scrollUnit == "line" && dx != 0 && dy == 0
    }

    private static func floorMagnitudeOne(_ value: Double) -> Int {
        guard value.isFinite, value != 0 else { return 0 }
        let rounded = Int(value.rounded())
        if rounded != 0 { return rounded }
        return value > 0 ? 1 : -1
    }
}
public enum DesktopRemoteSystemAction: String, CaseIterable, Sendable {
    case spaceLeft = "space_left"
    case spaceRight = "space_right"
    case missionControl = "mission_control"
    case appExpose = "app_expose"

    var i18nKey: String {
        switch self {
        case .spaceLeft: return "deskSpaceLeft"
        case .spaceRight: return "deskSpaceRight"
        case .missionControl: return "deskMissionControl"
        case .appExpose: return "deskAppExpose"
        }
    }

    var systemImage: String {
        switch self {
        case .spaceLeft: return "chevron.left.square"
        case .spaceRight: return "chevron.right.square"
        case .missionControl: return "rectangle.3.group"
        case .appExpose: return "macwindow.on.rectangle"
        }
    }

    var macShortcutHint: String {
        switch self {
        case .spaceLeft: return "⌃⌥⌘←"
        case .spaceRight: return "⌃⌥⌘→"
        case .missionControl: return "⌃⌥⌘↑"
        case .appExpose: return "⌃⌥⌘↓"
        }
    }
}
enum DesktopTrackpadCursorMath {
    static func step(
        nx: Double,
        ny: Double,
        dx: Double,
        dy: Double,
        contentWidth: Double,
        contentHeight: Double,
        viewportScale: Double,
        dt: Double? = nil
    ) -> (nx: Double, ny: Double) {
        let w = max(contentWidth, 40.0)
        let h = max(contentHeight, 40.0)
        let clampedDt: Double
        if let dt, dt.isFinite, dt > 0 {
            clampedDt = min(max(dt, 0.004), 0.05)
        } else {
            clampedDt = 1.0 / 60.0
        }
        let velocity = hypot(dx, dy) / clampedDt
        let gain: Double
        if velocity <= 80.0 {
            gain = 1.0
        } else if velocity < 400.0 {
            gain = 1.0 + 0.6 * ((velocity - 80.0) / 320.0)
        } else {
            gain = min(2.2, 1.6 + 0.6 * ((velocity - 400.0) / 400.0))
        }
        let zoomDamping = max(1.0, viewportScale.isFinite ? viewportScale : 1.0)
        let nextNx = min(max(nx + (dx * gain) / (w * zoomDamping), 0.0), 1.0)
        let nextNy = min(max(ny + (dy * gain) / (h * zoomDamping), 0.0), 1.0)
        return (nextNx, nextNy)
    }
}
struct DesktopPointerMoveCoalescer<Payload> {
    let minInterval: TimeInterval
    private(set) var lastSentAt: TimeInterval = -1000
    private(set) var pending: Payload? = nil
    init(minInterval: TimeInterval = 0.016) {
        self.minInterval = minInterval
    }
    mutating func reset() {
        pending = nil
        lastSentAt = -1000
    }
    mutating func clearPending() {
        pending = nil
    }
    mutating func enqueue(_ payload: Payload, now: TimeInterval) -> Payload? {
        if now - lastSentAt >= minInterval && pending == nil {
            lastSentAt = now
            return payload
        }
        pending = payload
        return nil
    }
    mutating func flush(now: TimeInterval) -> Payload? {
        guard let item = pending else { return nil }
        pending = nil
        lastSentAt = now
        return item
    }
    func nextFlushDelay(now: TimeInterval) -> TimeInterval {
        max(0.002, minInterval - (now - lastSentAt))
    }
}
struct DesktopStageDisplayInfo: Equatable, Identifiable, Sendable {
    var id: String
    var name: String
    var width: Int = 0
    var height: Int = 0
    var x: Int = 0
    var y: Int = 0
    var scale: Double = 1.0
    var isPrimary: Bool = false

    var displayLabel: String {
        let base = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let label = base.isEmpty ? id : base
        if width > 0 && height > 0 {
            return "\(label) (\(width)x\(height))"
        }
        return label
    }

    static func parseList(from raw: Any?) -> [DesktopStageDisplayInfo] {
        guard let arr = raw as? [[String: Any]] else { return [] }
        var out: [DesktopStageDisplayInfo] = []
        out.reserveCapacity(arr.count)
        for item in arr {
            let idStr: String
            if let s = item["id"] as? String {
                idStr = s.trimmingCharacters(in: .whitespacesAndNewlines)
            } else if let n = item["id"] as? NSNumber {
                idStr = n.stringValue
            } else {
                continue
            }
            guard !idStr.isEmpty else { continue }
            let name = (item["name"] as? String)
                ?? (item["label"] as? String)
                ?? idStr
            let width = (item["width"] as? NSNumber)?.intValue
                ?? (item["pixelWidth"] as? NSNumber)?.intValue
                ?? (item["logicalWidth"] as? NSNumber)?.intValue
                ?? 0
            let height = (item["height"] as? NSNumber)?.intValue
                ?? (item["pixelHeight"] as? NSNumber)?.intValue
                ?? (item["logicalHeight"] as? NSNumber)?.intValue
                ?? 0
            let x = (item["x"] as? NSNumber)?.intValue
                ?? (item["logicalX"] as? NSNumber)?.intValue
                ?? 0
            let y = (item["y"] as? NSNumber)?.intValue
                ?? (item["logicalY"] as? NSNumber)?.intValue
                ?? 0
            let scale = (item["scale"] as? NSNumber)?.doubleValue
                ?? (item["scaleFactor"] as? NSNumber)?.doubleValue
                ?? 1.0
            let isPrimary = (item["primary"] as? Bool)
                ?? (item["isPrimary"] as? Bool)
                ?? false
            out.append(DesktopStageDisplayInfo(
                id: idStr,
                name: name,
                width: max(0, width),
                height: max(0, height),
                x: x,
                y: y,
                scale: scale > 0 ? scale : 1.0,
                isPrimary: isPrimary
            ))
        }
        return out
    }
}
enum DesktopStageCursorShape: String, Equatable, Sendable, CaseIterable {
    case `default` = "default"
    case pointer = "pointer"
    case text = "text"
    case grab = "grab"
    case grabbing = "grabbing"
    case ewResize = "ew-resize"
    case nsResize = "ns-resize"
    case neswResize = "nesw-resize"
    case nwseResize = "nwse-resize"
    case move = "move"
    case crosshair = "crosshair"
    case notAllowed = "not-allowed"
    case wait = "wait"
    case progress = "progress"
    case none = "none"

    static func parse(_ raw: String?) -> DesktopStageCursorShape {
        guard let raw, !raw.isEmpty else { return .default }
        let utf8 = raw.utf8
        var needsNormalize = false
        if let first = utf8.first, let last = utf8.last {
            if first <= 0x20 || last <= 0x20 || first >= 0x80 || last >= 0x80 {
                needsNormalize = true
            } else {
                for b in utf8 {
                    if (b >= 0x41 && b <= 0x5A) || b >= 0x80 {
                        needsNormalize = true
                        break
                    }
                }
            }
        }
        let clean = needsNormalize ? raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() : raw
        switch clean {
        case "pointer", "hand", "pointinghand", "pointing-hand": return .pointer
        case "text", "ibeam", "i-beam": return .text
        case "grab", "openhand", "open-hand": return .grab
        case "grabbing", "closedhand", "closed-hand": return .grabbing
        case "ew-resize", "col-resize", "resize-ew", "e-resize", "w-resize": return .ewResize
        case "ns-resize", "row-resize", "resize-ns", "n-resize", "s-resize": return .nsResize
        case "nesw-resize": return .neswResize
        case "nwse-resize": return .nwseResize
        case "move", "all-scroll": return .move
        case "crosshair": return .crosshair
        case "not-allowed", "no-drop", "forbidden": return .notAllowed
        case "wait": return .wait
        case "progress": return .progress
        case "none", "hidden": return .none
        default: return .default
        }
    }
}
