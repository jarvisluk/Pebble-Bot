import Foundation
enum DesktopV2Wire {
    static let headerSize = 36; static let version: UInt8 = 0x02
}
enum DesktopV2MsgType: UInt8, Equatable, Sendable {
    case codecConfig = 0x01; case videoFrame = 0x02; case stillJPEG = 0x03
}
enum DesktopV2Codec: UInt8, Equatable, Sendable {
    case h264 = 0x01; case hevc = 0x02; case jpeg = 0x03
    var wireName: String {
        switch self {
        case .h264: return "h264"; case .hevc: return "hevc"; case .jpeg: return "jpeg"
        }
    }
    var displayLabel: String {
        switch self {
        case .h264: return "H.264"; case .hevc: return "HEVC"; case .jpeg: return "JPEG"
        }
    }
}
struct DesktopV2Flags: OptionSet, Equatable, Sendable {
    let rawValue: UInt8; static let key = DesktopV2Flags(rawValue: 0x01); static let configChanged = DesktopV2Flags(rawValue: 0x02); static let discontinuity = DesktopV2Flags(rawValue: 0x04); static let remoteFallback = DesktopV2Flags(rawValue: 0x08); static let idleHeartbeat = DesktopV2Flags(rawValue: 0x10)
}
enum DesktopV2ParseError: Error, Equatable, Sendable {
    case truncatedHeader(actual: Int); case unsupportedVersion(UInt8); case unknownMsgType(UInt8); case unknownCodec(UInt8); case codecMismatch(msgType: DesktopV2MsgType, codec: DesktopV2Codec); case invalidDimensions; case lengthMismatch(expected: Int, actual: Int); case truncatedCodecConfig; case invalidCodecString; case trailingCodecConfigBytes(remaining: Int); case invalidAccessUnit
}
struct DesktopV2FrameHeader: Equatable, Sendable {
    var ver: UInt8 = DesktopV2Wire.version; var msgType: DesktopV2MsgType; var codec: DesktopV2Codec; var flags: DesktopV2Flags; var streamEpoch: UInt16; var reserved: UInt16 = 0; var ptsUs: UInt64; var seq: UInt32; var payloadLen: UInt32; var width: UInt16; var height: UInt16; var logicalW: UInt16; var logicalH: UInt16; var logicalX: Int16; var logicalY: Int16
    static func parse(_ data: Data) throws -> DesktopV2FrameHeader {
        guard data.count >= DesktopV2Wire.headerSize else { throw DesktopV2ParseError.truncatedHeader(actual: data.count) }
        return try data.withUnsafeBytes { raw in
            let ver = raw.load(fromByteOffset: 0, as: UInt8.self)
            guard ver == DesktopV2Wire.version else { throw DesktopV2ParseError.unsupportedVersion(ver) }
            let rawMsgType = raw.load(fromByteOffset: 1, as: UInt8.self)
            guard let msgType = DesktopV2MsgType(rawValue: rawMsgType) else { throw DesktopV2ParseError.unknownMsgType(rawMsgType) }
            let rawCodec = raw.load(fromByteOffset: 2, as: UInt8.self)
            guard let codec = DesktopV2Codec(rawValue: rawCodec) else { throw DesktopV2ParseError.unknownCodec(rawCodec) }
            switch msgType {
            case .codecConfig, .videoFrame:
                guard codec == .h264 || codec == .hevc else { throw DesktopV2ParseError.codecMismatch(msgType: msgType, codec: codec) }
            case .stillJPEG:
                guard codec == .jpeg else { throw DesktopV2ParseError.codecMismatch(msgType: msgType, codec: codec) }
            }
            let flags = DesktopV2Flags(rawValue: raw.load(fromByteOffset: 3, as: UInt8.self))
            let streamEpoch = raw.loadUnaligned(fromByteOffset: 4, as: UInt16.self).bigEndian
            let reserved = raw.loadUnaligned(fromByteOffset: 6, as: UInt16.self).bigEndian
            let ptsUs = raw.loadUnaligned(fromByteOffset: 8, as: UInt64.self).bigEndian
            let seq = raw.loadUnaligned(fromByteOffset: 16, as: UInt32.self).bigEndian
            let payloadLen = raw.loadUnaligned(fromByteOffset: 20, as: UInt32.self).bigEndian
            let width = raw.loadUnaligned(fromByteOffset: 24, as: UInt16.self).bigEndian
            let height = raw.loadUnaligned(fromByteOffset: 26, as: UInt16.self).bigEndian
            guard width > 0 && height > 0 else { throw DesktopV2ParseError.invalidDimensions }
            let logicalW = raw.loadUnaligned(fromByteOffset: 28, as: UInt16.self).bigEndian
            let logicalH = raw.loadUnaligned(fromByteOffset: 30, as: UInt16.self).bigEndian
            let logicalX = Int16(bitPattern: raw.loadUnaligned(fromByteOffset: 32, as: UInt16.self).bigEndian)
            let logicalY = Int16(bitPattern: raw.loadUnaligned(fromByteOffset: 34, as: UInt16.self).bigEndian)
            return DesktopV2FrameHeader(ver: ver, msgType: msgType, codec: codec, flags: flags, streamEpoch: streamEpoch, reserved: reserved, ptsUs: ptsUs, seq: seq, payloadLen: payloadLen, width: width, height: height, logicalW: logicalW, logicalH: logicalH, logicalX: logicalX, logicalY: logicalY)
        }
    }
    func encode() -> Data {
        var out = Data(capacity: DesktopV2Wire.headerSize); out.append(ver); out.append(msgType.rawValue); out.append(codec.rawValue); out.append(flags.rawValue); appendUInt16BE(&out, streamEpoch); appendUInt16BE(&out, 0); appendUInt64BE(&out, ptsUs); appendUInt32BE(&out, seq); appendUInt32BE(&out, payloadLen); appendUInt16BE(&out, width); appendUInt16BE(&out, height); appendUInt16BE(&out, logicalW); appendUInt16BE(&out, logicalH); appendUInt16BE(&out, UInt16(bitPattern: logicalX)); appendUInt16BE(&out, UInt16(bitPattern: logicalY)); return out
    }
}
struct DesktopV2Packet: Equatable, Sendable {
    var header: DesktopV2FrameHeader; var payload: Data
    static func parse(_ data: Data) throws -> DesktopV2Packet {
        let header = try DesktopV2FrameHeader.parse(data); let expectedTotal = UInt64(DesktopV2Wire.headerSize) + UInt64(header.payloadLen)
        guard expectedTotal == UInt64(data.count) else {
            let clampedExpected = expectedTotal > UInt64(Int.max) ? Int.max : Int(expectedTotal); throw DesktopV2ParseError.lengthMismatch(expected: clampedExpected, actual: data.count)
        }
        let payloadStart = data.startIndex + DesktopV2Wire.headerSize; let payload = data[payloadStart..<data.endIndex]; return DesktopV2Packet(header: header, payload: payload)
    }
    func encode() -> Data {
        var hdr = header; hdr.payloadLen = UInt32(payload.count); var out = Data(capacity: DesktopV2Wire.headerSize + payload.count); out.append(hdr.encode()); out.append(payload); return out
    }
}
struct DesktopV2ParamSet: Equatable, Sendable { var nalType: UInt8; var data: Data }
struct DesktopV2CodecConfig: Equatable, Sendable {
    var codecStr: String; var description: Data; var paramSets: [DesktopV2ParamSet]
    static func parse(_ payload: Data) throws -> DesktopV2CodecConfig {
        let base = payload.startIndex; let end = payload.endIndex; var cursor = base; guard cursor + 1 <= end else { throw DesktopV2ParseError.truncatedCodecConfig }; let codecStrLen = Int(payload[cursor]); cursor += 1; guard cursor + codecStrLen <= end else { throw DesktopV2ParseError.truncatedCodecConfig }; let codecStrSlice = payload[cursor..<(cursor + codecStrLen)]; guard let codecStr = String(bytes: codecStrSlice, encoding: .utf8) else { throw DesktopV2ParseError.invalidCodecString }; cursor += codecStrLen; guard cursor + 2 <= end else { throw DesktopV2ParseError.truncatedCodecConfig }; let descLen = Int(readUInt16BE(payload, at: cursor)); cursor += 2; guard cursor + descLen <= end else { throw DesktopV2ParseError.truncatedCodecConfig }; let description = Data(payload[cursor..<(cursor + descLen)]); cursor += descLen; guard cursor + 1 <= end else { throw DesktopV2ParseError.truncatedCodecConfig }; let psCount = Int(payload[cursor]); cursor += 1; var paramSets: [DesktopV2ParamSet] = []; paramSets.reserveCapacity(psCount)
        for _ in 0..<psCount {
            guard cursor + 3 <= end else { throw DesktopV2ParseError.truncatedCodecConfig }; let nalType = payload[cursor]; let nalLen = Int(readUInt16BE(payload, at: cursor + 1)); cursor += 3; guard cursor + nalLen <= end else { throw DesktopV2ParseError.truncatedCodecConfig }; let nalData = Data(payload[cursor..<(cursor + nalLen)]); cursor += nalLen; paramSets.append(DesktopV2ParamSet(nalType: nalType, data: nalData))
        }
        if cursor != end { throw DesktopV2ParseError.trailingCodecConfigBytes(remaining: end - cursor) }; return DesktopV2CodecConfig(codecStr: codecStr, description: description, paramSets: paramSets)
    }
    func encode() -> Data {
        let strBytes = Array(codecStr.utf8); var out = Data(); out.append(UInt8(min(strBytes.count, 255))); out.append(contentsOf: strBytes.prefix(255)); appendUInt16BE(&out, UInt16(description.count)); out.append(description); out.append(UInt8(min(paramSets.count, 255)))
        for ps in paramSets.prefix(255) {
            out.append(ps.nalType); appendUInt16BE(&out, UInt16(ps.data.count)); out.append(ps.data)
        }
        return out
    }
    static func validateAVCCAccessUnit(_ payload: Data) -> Bool {
        let len = payload.count
        guard len >= 5 else { return false }
        return payload.withUnsafeBytes { raw in
            var cursor = 0
            var count = 0
            while cursor < len {
                guard cursor + 4 <= len else { return false }
                let nalLen = Int(raw.loadUnaligned(fromByteOffset: cursor, as: UInt32.self).bigEndian)
                cursor += 4
                guard nalLen > 0, cursor + nalLen <= len else { return false }
                cursor += nalLen
                count += 1
            }
            return count > 0
        }
    }
}
enum DesktopV2ErrorMapper {
    static let allErrorCodes: [String: String] = ["screen_recording_denied": "deskScreenRecordingDenied", "accessibility_denied": "deskAccessibilityDenied", "capture_stalled": "deskCaptureStalled", "capture_interrupted": "deskCaptureInterrupted", "stream_timeout": "deskStreamTimeout", "decoder_failed": "deskDecoderFailed", "target_offline": "deskTargetOffline", "input_disabled": "deskInputDisabled", "input_overloaded": "deskInputOverloaded", "too_many_viewers": "deskTooManyViewers", "unsupported_slot": "deskUnsupportedSlot", "peer_view_disabled": "deskPeerViewDisabled", "peer_control_disabled": "deskPeerControlDisabled", "self_control_blocked": "deskSelfControlBlocked"]
    static func i18nKey(for code: String) -> String? {
        let normalized = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); if let key = allErrorCodes[normalized] { return key }; if normalized == "control_held" { return "deskControlHeld" }; return nil
    }
    static func stateI18nKey(for state: DesktopSessionState) -> String? {
        switch state {
        case .connecting: return "deskStateConnecting"; case .waitingFirstFrame: return "deskStateWaitingFrame"; case .reconnecting: return "deskStateReconnecting"; case .paused: return "deskStatePaused"; case .blockedPermission: return "deskScreenRecordingDenied"; case .disconnected, .streaming, .degradedPolling, .error: return nil
        }
    }
    static func isTerminalTargetError(_ code: String) -> Bool {
        switch code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "target_offline", "peer_view_disabled", "unsupported_slot", "too_many_viewers", "self_control_blocked",
             "http_401", "http_403", "http_502", "http_503", "unauthorized", "forbidden", "bad_gateway", "service_unavailable",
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
        guard let comps = URLComponents(string: rawURL.trimmingCharacters(in: .whitespacesAndNewlines)), let host = comps.host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(), !host.isEmpty else { return false }; let clean = host.trimmingCharacters(in: CharacterSet(charactersIn: "[]")); return clean == "localhost" || clean == "::1" || clean == "127.0.0.1" || clean.hasPrefix("127.")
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
private func readUInt16BE(_ data: Data, at offset: Data.Index) -> UInt16 { (UInt16(data[offset]) << 8) | UInt16(data[offset + 1]) }
private func readUInt32BE(_ data: Data, at offset: Data.Index) -> UInt32 {
    (UInt32(data[offset]) << 24)
        | (UInt32(data[offset + 1]) << 16)
        | (UInt32(data[offset + 2]) << 8)
        | UInt32(data[offset + 3])
}
private func readUInt64BE(_ data: Data, at offset: Data.Index) -> UInt64 {
    let hi = UInt64(readUInt32BE(data, at: offset)); let lo = UInt64(readUInt32BE(data, at: offset + 4)); return (hi << 32) | lo
}
private func appendUInt16BE(_ data: inout Data, _ value: UInt16) {
    var be = value.bigEndian; withUnsafeBytes(of: &be) { data.append(contentsOf: $0) }
}
private func appendUInt32BE(_ data: inout Data, _ value: UInt32) {
    var be = value.bigEndian; withUnsafeBytes(of: &be) { data.append(contentsOf: $0) }
}
private func appendUInt64BE(_ data: inout Data, _ value: UInt64) {
    var be = value.bigEndian; withUnsafeBytes(of: &be) { data.append(contentsOf: $0) }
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
enum DesktopMacButtonMapper {
    static func buttonName(forButtonNumber buttonNumber: Int) -> String {
        switch buttonNumber {
        case 0: return "left"
        case 1: return "right"
        case 2: return "middle"
        case 3: return "back"
        case 4: return "forward"
        default: return "middle"
        }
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
struct DesktopDisplayInfo: Equatable, Identifiable, Sendable {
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

    static func parseList(from raw: Any?) -> [DesktopDisplayInfo] {
        guard let arr = raw as? [[String: Any]] else { return [] }
        var out: [DesktopDisplayInfo] = []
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
            out.append(DesktopDisplayInfo(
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
enum DesktopCursorShape: String, Equatable, Sendable, CaseIterable {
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

    static func parse(_ raw: String?) -> DesktopCursorShape {
        let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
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
enum DesktopV2AudioParseError: Error, Equatable, Sendable {
    case truncatedHeader(actual: Int)
    case unsupportedVersion(UInt8)
    case unsupportedCodec(UInt8)
    case invalidChannels(UInt8)
    case invalidSampleRate(UInt32)
    case misalignedPCMPayload(bytes: Int)
}
struct DesktopV2AudioHeader: Equatable, Sendable {
    static let headerSize = 16
    static let version: UInt8 = 2
    static let codecPCMInt16LE: UInt8 = 1

    var ver: UInt8 = DesktopV2AudioHeader.version
    var codec: UInt8 = DesktopV2AudioHeader.codecPCMInt16LE
    var channels: UInt8 = 1
    var reserved: UInt8 = 0
    var sampleRate: UInt32 = 24_000
    var ptsUs: UInt64 = 0

    static func parse(_ data: Data) throws -> (header: DesktopV2AudioHeader, pcmPayload: Data) {
        guard data.count >= Self.headerSize else {
            throw DesktopV2AudioParseError.truncatedHeader(actual: data.count)
        }
        let header: DesktopV2AudioHeader = try data.withUnsafeBytes { raw in
            let ver = raw.load(fromByteOffset: 0, as: UInt8.self)
            guard ver == Self.version else {
                throw DesktopV2AudioParseError.unsupportedVersion(ver)
            }
            let codec = raw.load(fromByteOffset: 1, as: UInt8.self)
            guard codec == Self.codecPCMInt16LE else {
                throw DesktopV2AudioParseError.unsupportedCodec(codec)
            }
            let channels = raw.load(fromByteOffset: 2, as: UInt8.self)
            guard channels >= 1 && channels <= 8 else {
                throw DesktopV2AudioParseError.invalidChannels(channels)
            }
            let reserved = raw.load(fromByteOffset: 3, as: UInt8.self)
            let sampleRate = raw.loadUnaligned(fromByteOffset: 4, as: UInt32.self).bigEndian
            guard sampleRate >= 8_000 && sampleRate <= 192_000 else {
                throw DesktopV2AudioParseError.invalidSampleRate(sampleRate)
            }
            let ptsUs = raw.loadUnaligned(fromByteOffset: 8, as: UInt64.self).bigEndian
            return DesktopV2AudioHeader(
                ver: ver,
                codec: codec,
                channels: channels,
                reserved: reserved,
                sampleRate: sampleRate,
                ptsUs: ptsUs
            )
        }
        let payload = data[(data.startIndex + Self.headerSize)..<data.endIndex]
        let frameBytes = Int(header.channels) * 2
        if !payload.isEmpty && (payload.count % frameBytes != 0) {
            throw DesktopV2AudioParseError.misalignedPCMPayload(bytes: payload.count)
        }
        return (header, payload)
    }

    func encode(pcmPayload: Data) -> Data {
        var out = Data(capacity: Self.headerSize + pcmPayload.count)
        out.append(ver)
        out.append(codec)
        out.append(channels)
        out.append(0)
        appendUInt32BE(&out, sampleRate)
        appendUInt64BE(&out, ptsUs)
        out.append(pcmPayload)
        return out
    }
}
