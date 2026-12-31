// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopV2WireCore.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

// MARK: - V2 Wire Constants & Header Parsing

public enum DesktopV2Wire {
    public static let headerSize: Int = 36
    public static let version: UInt8 = 0x02
}

public enum DesktopV2MsgType: UInt8, Equatable, Sendable {
    case codecConfig = 0x01
    case videoFrame = 0x02
    case stillJPEG = 0x03
}

public enum DesktopV2Codec: UInt8, Equatable, Sendable {
    case h264 = 0x01
    case hevc = 0x02
    case jpeg = 0x03

    public var label: String {
        switch self {
        case .h264: return "H.264"
        case .hevc: return "HEVC"
        case .jpeg: return "JPEG"
        }
    }

    public var displayLabel: String { label }

    public var queryValue: String {
        switch self {
        case .h264: return "h264"
        case .hevc: return "hevc"
        case .jpeg: return "jpeg"
        }
    }

    public var wireName: String { queryValue }
}

public struct DesktopV2Flags: OptionSet, Equatable, Sendable {
    public let rawValue: UInt8
    public init(rawValue: UInt8) { self.rawValue = rawValue }

    public static let key = DesktopV2Flags(rawValue: 0x01)
    public static let configChanged = DesktopV2Flags(rawValue: 0x02)
    public static let discontinuity = DesktopV2Flags(rawValue: 0x04)
    public static let remoteFallback = DesktopV2Flags(rawValue: 0x08)
    public static let idleHeartbeat = DesktopV2Flags(rawValue: 0x10)
}

public enum DesktopV2ParseError: Error, Equatable, LocalizedError, Sendable {
    case truncatedHeader(actual: Int)
    case unsupportedVersion(UInt8)
    case unknownMsgType(UInt8)
    case unknownCodec(UInt8)
    case codecMismatch(msgType: DesktopV2MsgType, codec: DesktopV2Codec)
    case invalidDimensions
    case payloadLengthMismatch(expected: Int, actual: Int)
    case malformedCodecConfig
    case malformedAudioPacket

    public var errorDescription: String? {
        switch self {
        case .truncatedHeader(let actual):
            return "Truncated V2 header (\(actual) bytes)"
        case .unsupportedVersion(let v):
            return "Unsupported V2 wire version \(v)"
        case .unknownMsgType(let t):
            return "Unknown V2 message type \(t)"
        case .unknownCodec(let c):
            return "Unknown V2 codec \(c)"
        case .codecMismatch(let msgType, let codec):
            return "V2 codec mismatch (msgType=\(msgType.rawValue), codec=\(codec.rawValue))"
        case .invalidDimensions:
            return "Invalid V2 frame dimensions"
        case .payloadLengthMismatch(let expected, let actual):
            return "V2 payload length mismatch (expected \(expected), got \(actual))"
        case .malformedCodecConfig:
            return "Malformed V2 codec config"
        case .malformedAudioPacket:
            return "Malformed V2 audio packet"
        }
    }
}

public struct DesktopV2FrameHeader: Equatable, Sendable {
    public var version: UInt8
    public var msgType: DesktopV2MsgType
    public var codec: DesktopV2Codec
    public var flags: DesktopV2Flags
    public var streamEpoch: UInt16
    public var reserved: UInt16
    public var ptsUs: UInt64
    public var seq: UInt32
    public var payloadLength: UInt32
    public var width: UInt16
    public var height: UInt16
    public var logicalW: UInt16
    public var logicalH: UInt16
    public var logicalX: Int16
    public var logicalY: Int16

    public var ver: UInt8 {
        get { version }
        set { version = newValue }
    }

    public var payloadLen: UInt32 {
        get { payloadLength }
        set { payloadLength = newValue }
    }

    public init(
        version: UInt8 = DesktopV2Wire.version,
        msgType: DesktopV2MsgType,
        codec: DesktopV2Codec,
        flags: DesktopV2Flags,
        streamEpoch: UInt16,
        reserved: UInt16 = 0,
        ptsUs: UInt64,
        seq: UInt32,
        payloadLength: UInt32,
        width: UInt16,
        height: UInt16,
        logicalW: UInt16 = 0,
        logicalH: UInt16 = 0,
        logicalX: Int16 = 0,
        logicalY: Int16 = 0
    ) {
        self.version = version
        self.msgType = msgType
        self.codec = codec
        self.flags = flags
        self.streamEpoch = streamEpoch
        self.reserved = reserved
        self.ptsUs = ptsUs
        self.seq = seq
        self.payloadLength = payloadLength
        self.width = width
        self.height = height
        self.logicalW = logicalW
        self.logicalH = logicalH
        self.logicalX = logicalX
        self.logicalY = logicalY
    }

    public init(
        ver: UInt8 = DesktopV2Wire.version,
        msgType: DesktopV2MsgType,
        codec: DesktopV2Codec,
        flags: DesktopV2Flags,
        streamEpoch: UInt16,
        reserved: UInt16 = 0,
        ptsUs: UInt64,
        seq: UInt32,
        payloadLen: UInt32,
        width: UInt16,
        height: UInt16,
        logicalW: UInt16 = 0,
        logicalH: UInt16 = 0,
        logicalX: Int16 = 0,
        logicalY: Int16 = 0
    ) {
        self.init(
            version: ver,
            msgType: msgType,
            codec: codec,
            flags: flags,
            streamEpoch: streamEpoch,
            reserved: reserved,
            ptsUs: ptsUs,
            seq: seq,
            payloadLength: payloadLen,
            width: width,
            height: height,
            logicalW: logicalW,
            logicalH: logicalH,
            logicalX: logicalX,
            logicalY: logicalY
        )
    }

    public static func parse(_ data: Data) throws -> DesktopV2FrameHeader {
        guard data.count >= DesktopV2Wire.headerSize else {
            throw DesktopV2ParseError.truncatedHeader(actual: data.count)
        }
        return try data.withUnsafeBytes { raw in
            let version = raw.load(fromByteOffset: 0, as: UInt8.self)
            guard version == DesktopV2Wire.version else {
                throw DesktopV2ParseError.unsupportedVersion(version)
            }
            let rawMsgType = raw.load(fromByteOffset: 1, as: UInt8.self)
            guard let msgType = DesktopV2MsgType(rawValue: rawMsgType) else {
                throw DesktopV2ParseError.unknownMsgType(rawMsgType)
            }
            let rawCodec = raw.load(fromByteOffset: 2, as: UInt8.self)
            guard let codec = DesktopV2Codec(rawValue: rawCodec) else {
                throw DesktopV2ParseError.unknownCodec(rawCodec)
            }
            let flags = DesktopV2Flags(rawValue: raw.load(fromByteOffset: 3, as: UInt8.self))
            let streamEpoch = raw.loadUnaligned(fromByteOffset: 4, as: UInt16.self).bigEndian
            let reserved = raw.loadUnaligned(fromByteOffset: 6, as: UInt16.self).bigEndian
            let ptsUs = raw.loadUnaligned(fromByteOffset: 8, as: UInt64.self).bigEndian
            let seq = raw.loadUnaligned(fromByteOffset: 16, as: UInt32.self).bigEndian
            let payloadLength = raw.loadUnaligned(fromByteOffset: 20, as: UInt32.self).bigEndian
            let width = raw.loadUnaligned(fromByteOffset: 24, as: UInt16.self).bigEndian
            let height = raw.loadUnaligned(fromByteOffset: 26, as: UInt16.self).bigEndian
            let logicalW = raw.loadUnaligned(fromByteOffset: 28, as: UInt16.self).bigEndian
            let logicalH = raw.loadUnaligned(fromByteOffset: 30, as: UInt16.self).bigEndian
            let logicalX = Int16(bitPattern: raw.loadUnaligned(fromByteOffset: 32, as: UInt16.self).bigEndian)
            let logicalY = Int16(bitPattern: raw.loadUnaligned(fromByteOffset: 34, as: UInt16.self).bigEndian)
            return DesktopV2FrameHeader(
                version: version,
                msgType: msgType,
                codec: codec,
                flags: flags,
                streamEpoch: streamEpoch,
                reserved: reserved,
                ptsUs: ptsUs,
                seq: seq,
                payloadLength: payloadLength,
                width: width,
                height: height,
                logicalW: logicalW,
                logicalH: logicalH,
                logicalX: logicalX,
                logicalY: logicalY
            )
        }
    }

    @inline(__always)
    internal func writeHeader(into base: UnsafeMutableRawPointer) {
        base.storeBytes(of: version, toByteOffset: 0, as: UInt8.self)
        base.storeBytes(of: msgType.rawValue, toByteOffset: 1, as: UInt8.self)
        base.storeBytes(of: codec.rawValue, toByteOffset: 2, as: UInt8.self)
        base.storeBytes(of: flags.rawValue, toByteOffset: 3, as: UInt8.self)
        storeU16BE(base, offset: 4, streamEpoch)
        storeU16BE(base, offset: 6, reserved)
        storeU64BE(base, offset: 8, ptsUs)
        storeU32BE(base, offset: 16, seq)
        storeU32BE(base, offset: 20, payloadLength)
        storeU16BE(base, offset: 24, width)
        storeU16BE(base, offset: 26, height)
        storeU16BE(base, offset: 28, logicalW)
        storeU16BE(base, offset: 30, logicalH)
        storeU16BE(base, offset: 32, UInt16(bitPattern: logicalX))
        storeU16BE(base, offset: 34, UInt16(bitPattern: logicalY))
    }

    public func encode() -> Data {
        var out = Data(count: DesktopV2Wire.headerSize)
        out.withUnsafeMutableBytes { raw in
            guard let base = raw.baseAddress else { return }
            writeHeader(into: base)
        }
        return out
    }
}

public struct DesktopV2Packet: Equatable, Sendable {
    public let header: DesktopV2FrameHeader
    public let payload: Data

    public init(header: DesktopV2FrameHeader, payload: Data) {
        self.header = header
        self.payload = payload
    }

    public static func parse(_ data: Data) throws -> DesktopV2Packet {
        let header = try DesktopV2FrameHeader.parse(data)
        let expected = Int(header.payloadLength)
        let actual = data.count - DesktopV2Wire.headerSize
        guard actual >= expected else {
            throw DesktopV2ParseError.payloadLengthMismatch(expected: expected, actual: actual)
        }
        let start = data.index(data.startIndex, offsetBy: DesktopV2Wire.headerSize)
        let end = data.index(start, offsetBy: expected)
        let payload = data[start..<end]
        return DesktopV2Packet(header: header, payload: payload)
    }

    public func encode() -> Data {
        var hdr = header
        let payloadCount = payload.count
        hdr.payloadLength = UInt32(payloadCount)
        var out = Data(count: DesktopV2Wire.headerSize + payloadCount)
        out.withUnsafeMutableBytes { dst in
            guard let base = dst.baseAddress else { return }
            hdr.writeHeader(into: base)
            if payloadCount > 0 {
                payload.withUnsafeBytes { src in
                    if let srcBase = src.baseAddress {
                        _ = memcpy(base.advanced(by: DesktopV2Wire.headerSize), srcBase, payloadCount)
                    }
                }
            }
        }
        return out
    }
}

public struct DesktopV2ParamSet: Equatable, Sendable {
    public let nalType: UInt8
    public let data: Data

    public init(nalType: UInt8, data: Data) {
        self.nalType = nalType
        self.data = data
    }
}

public struct DesktopV2CodecConfig: Equatable, Sendable {
    public let codec: DesktopV2Codec
    public let codecStr: String
    public let description: Data
    public let nalLengthSize: Int
    public let paramSets: [DesktopV2ParamSet]

    public init(
        codec: DesktopV2Codec = .h264,
        codecStr: String,
        description: Data,
        nalLengthSize: Int = 4,
        paramSets: [DesktopV2ParamSet]
    ) {
        self.codec = codec
        self.codecStr = codecStr
        self.description = description
        self.nalLengthSize = nalLengthSize
        self.paramSets = paramSets
    }

    public static func parse(_ payload: Data, codec: DesktopV2Codec = .h264) throws -> DesktopV2CodecConfig {
        let base = payload.startIndex
        let end = payload.endIndex
        var cursor = base
        guard cursor + 1 <= end else { throw DesktopV2ParseError.malformedCodecConfig }
        let codecStrLen = Int(payload[cursor])
        cursor += 1
        guard cursor + codecStrLen <= end else { throw DesktopV2ParseError.malformedCodecConfig }
        let codecStrSlice = payload[cursor..<(cursor + codecStrLen)]
        guard let codecStr = String(bytes: codecStrSlice, encoding: .utf8) else {
            throw DesktopV2ParseError.malformedCodecConfig
        }
        cursor += codecStrLen

        guard cursor + 2 <= end else { throw DesktopV2ParseError.malformedCodecConfig }
        let descLen = Int((UInt16(payload[cursor]) << 8) | UInt16(payload[cursor + 1]))
        cursor += 2
        guard cursor + descLen <= end else { throw DesktopV2ParseError.malformedCodecConfig }
        let description = Data(payload[cursor..<(cursor + descLen)])
        cursor += descLen

        guard cursor + 1 <= end else { throw DesktopV2ParseError.malformedCodecConfig }
        let psCount = Int(payload[cursor])
        cursor += 1
        var paramSets: [DesktopV2ParamSet] = []
        paramSets.reserveCapacity(psCount)
        for _ in 0..<psCount {
            guard cursor + 3 <= end else { throw DesktopV2ParseError.malformedCodecConfig }
            let nalType = payload[cursor]
            let nalLen = Int((UInt16(payload[cursor + 1]) << 8) | UInt16(payload[cursor + 2]))
            cursor += 3
            guard cursor + nalLen <= end else { throw DesktopV2ParseError.malformedCodecConfig }
            let nalData = Data(payload[cursor..<(cursor + nalLen)])
            cursor += nalLen
            paramSets.append(DesktopV2ParamSet(nalType: nalType, data: nalData))
        }
        return DesktopV2CodecConfig(
            codec: codec,
            codecStr: codecStr,
            description: description,
            nalLengthSize: 4,
            paramSets: paramSets
        )
    }

    public func encode() -> Data {
        let utf8 = codecStr.utf8
        let strLen = min(utf8.count, 255)
        let psCount = min(paramSets.count, 255)
        var total = 1 + strLen + 2 + description.count + 1
        for i in 0..<psCount {
            total += 3 + paramSets[i].data.count
        }
        var out = Data(capacity: total)
        out.append(UInt8(strLen))
        out.append(contentsOf: utf8.prefix(strLen))
        appendUInt16BE(&out, UInt16(description.count))
        out.append(description)
        out.append(UInt8(psCount))
        for i in 0..<psCount {
            let ps = paramSets[i]
            out.append(ps.nalType)
            appendUInt16BE(&out, UInt16(ps.data.count))
            out.append(ps.data)
        }
        return out
    }

    public static func validateAVCCAccessUnit(_ payload: Data) -> Bool {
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
            return count > 0 && cursor == len
        }
    }
}

public enum DesktopV2AudioParseError: Error, Equatable, LocalizedError, Sendable {
    case truncatedHeader(actual: Int)
    case unsupportedVersion(UInt8)
    case unsupportedCodec(UInt8)
    case invalidChannels(UInt8)
    case invalidSampleRate(UInt32)
    case misalignedPCMPayload(bytes: Int)

    public var errorDescription: String? {
        switch self {
        case .truncatedHeader(let actual):
            return "Truncated V2 audio header (\(actual) bytes)"
        case .unsupportedVersion(let v):
            return "Unsupported V2 audio wire version \(v)"
        case .unsupportedCodec(let c):
            return "Unsupported V2 audio codec \(c)"
        case .invalidChannels(let ch):
            return "Invalid V2 audio channels \(ch)"
        case .invalidSampleRate(let sr):
            return "Invalid V2 audio sample rate \(sr)"
        case .misalignedPCMPayload(let bytes):
            return "Misaligned V2 PCM audio payload (\(bytes) bytes)"
        }
    }
}

/// Canonical 16-byte V2 audio frame header matching Go `desktop/audio_hub.go` (`V2AudioHeaderLen = 16`):
/// `[ver:1][codec:1][channels:1][reserved:1][sampleRate:4 BE][ptsUs:8 BE][pcm16le...]`
public struct DesktopV2AudioHeader: Equatable, Sendable {
    public static let headerSize: Int = 16
    public static let version: UInt8 = 2
    public static let codecPCMInt16LE: UInt8 = 1

    public var ver: UInt8
    public var codec: UInt8
    public var channels: UInt8
    public var reserved: UInt8
    public var sampleRate: UInt32
    public var ptsUs: UInt64

    public var version: UInt8 {
        get { ver }
        set { ver = newValue }
    }

    public init(
        ver: UInt8 = DesktopV2AudioHeader.version,
        codec: UInt8 = DesktopV2AudioHeader.codecPCMInt16LE,
        channels: UInt8 = 1,
        reserved: UInt8 = 0,
        sampleRate: UInt32 = 24_000,
        ptsUs: UInt64 = 0
    ) {
        self.ver = ver
        self.codec = codec
        self.channels = channels
        self.reserved = reserved
        self.sampleRate = sampleRate
        self.ptsUs = ptsUs
    }

    public static func parse(_ data: Data) throws -> (header: DesktopV2AudioHeader, pcmPayload: Data) {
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
        let start = data.index(data.startIndex, offsetBy: Self.headerSize)
        let payload = data[start..<data.endIndex]
        let frameBytes = Int(header.channels) * 2
        if !payload.isEmpty && (payload.count % frameBytes != 0) {
            throw DesktopV2AudioParseError.misalignedPCMPayload(bytes: payload.count)
        }
        return (header, payload)
    }

    public func encode(pcmPayload: Data) -> Data {
        let pcmCount = pcmPayload.count
        var out = Data(count: Self.headerSize + pcmCount)
        out.withUnsafeMutableBytes { dst in
            guard let base = dst.baseAddress else { return }
            base.storeBytes(of: ver, toByteOffset: 0, as: UInt8.self)
            base.storeBytes(of: codec, toByteOffset: 1, as: UInt8.self)
            base.storeBytes(of: channels, toByteOffset: 2, as: UInt8.self)
            base.storeBytes(of: UInt8(0), toByteOffset: 3, as: UInt8.self)
            storeU32BE(base, offset: 4, sampleRate)
            storeU64BE(base, offset: 8, ptsUs)
            if pcmCount > 0 {
                pcmPayload.withUnsafeBytes { src in
                    if let srcBase = src.baseAddress {
                        _ = memcpy(base.advanced(by: Self.headerSize), srcBase, pcmCount)
                    }
                }
            }
        }
        return out
    }
}

public enum DesktopMacButtonMapper {
    public static func buttonName(for buttonNumber: Int) -> String {
        switch buttonNumber {
        case 0: return "left"
        case 1: return "right"
        case 2: return "middle"
        case 3: return "back"
        case 4: return "forward"
        default: return "left"
        }
    }

    public static func buttonName(forButtonNumber buttonNumber: Int) -> String {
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

public struct DesktopDisplayInfo: Identifiable, Codable, Equatable, Sendable {
    public let id: Int
    public let name: String
    public let width: Int
    public let height: Int
    public let isPrimary: Bool

    public init(id: Int, name: String, width: Int, height: Int, isPrimary: Bool = false) {
        self.id = id
        self.name = name
        self.width = width
        self.height = height
        self.isPrimary = isPrimary
    }
}

public enum DesktopCursorShape: String, Codable, Equatable, Sendable {
    case arrow
    case iBeam = "ibeam"
    case pointingHand = "pointer"
    case crosshair
    case openHand = "grab"
    case closedHand = "grabbing"
    case resizeLeftRight = "ew-resize"
    case resizeUpDown = "ns-resize"
    case notAllowed = "not-allowed"
    case hidden
}

// MARK: - Shared Ephemeral WebSocket Runtime Helpers

private let pebbleTeardownQueue = DispatchQueue(label: "com.pebble.desktopkit.teardown", qos: .utility)

/// Cancels a `URLSessionWebSocketTask` off the main thread so user-initiated disconnects
/// never stall on `URLSession` / `NWConnection` locks when the network is slow or congested.
public func pebbleCancelWebSocketAsync(
    _ task: URLSessionWebSocketTask?,
    delegate: PebbleWebSocketTaskDelegate? = nil
) {
    guard let task else { return }
    pebbleTeardownQueue.async {
        task.cancel(with: .goingAway, reason: nil)
        _ = delegate
    }
}

/// Ephemeral URLSession configured for low-latency WebSocket streaming without cookie/cache overhead.
public enum PebbleWebSocketSession {
    public static let shared: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.httpShouldSetCookies = false
        config.httpCookieAcceptPolicy = .never
        config.urlCache = nil
        config.waitsForConnectivity = false
        config.timeoutIntervalForRequest = 3.0
        config.timeoutIntervalForResource = 0
        return URLSession(configuration: config)
    }()

    /// Dedicated short-timeout ephemeral URLSession for HTTP probes and still-frame polling.
    public static let probe: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.httpShouldSetCookies = false
        config.httpCookieAcceptPolicy = .never
        config.urlCache = nil
        config.waitsForConnectivity = false
        config.timeoutIntervalForRequest = 3.0
        config.timeoutIntervalForResource = 5.0
        return URLSession(configuration: config)
    }()
}

/// Minimal URLSessionWebSocketDelegate bridge that notifies when the WebSocket handshake opens.
public final class PebbleWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    private let onOpen: @Sendable () -> Void
    private let onClose: (@Sendable (URLSessionWebSocketTask.CloseCode, Data?) -> Void)?

    public init(
        onOpen: @escaping @Sendable () -> Void,
        onClose: (@Sendable (URLSessionWebSocketTask.CloseCode, Data?) -> Void)? = nil
    ) {
        self.onOpen = onOpen
        self.onClose = onClose
    }

    public func urlSession(
        _ session: URLSession,
        webSocketTask: URLSessionWebSocketTask,
        didOpenWithProtocol protocol: String?
    ) {
        onOpen()
    }

    public func urlSession(
        _ session: URLSession,
        webSocketTask: URLSessionWebSocketTask,
        didCloseWith closeCode: URLSessionWebSocketTask.CloseCode,
        reason: Data?
    ) {
        onClose?(closeCode, reason)
    }
}

// MARK: - Canonical Fatal Video Error & 401 Classifier (SSOT across Apple clients)

public struct DesktopV2ParsedVideoError: Equatable, Sendable {
    public let code: String
    public let message: String
    public let isFatal: Bool
    public let isPermissionDenied: Bool

    public var isScreenLocked: Bool {
        DesktopV2ErrorClassifier.isScreenLocked(code: code, message: message)
    }

    public var isDisplayAsleep: Bool {
        DesktopV2ErrorClassifier.isDisplayAsleep(code: code, message: message)
    }

    public var isNoDisplay: Bool {
        DesktopV2ErrorClassifier.isNoDisplay(code: code, message: message)
    }

    public init(code: String, message: String, isFatal: Bool, isPermissionDenied: Bool = false) {
        self.code = code
        self.message = message
        self.isFatal = isFatal
        self.isPermissionDenied = isPermissionDenied
    }
}

public enum DesktopV2ErrorClassifier {
    public static let wsClosePolicyViolation: Int = 1008
    /// Upper bound on automatic display-wake retry attempts when a host reports `display_asleep`.
    /// Callers that support active wake-on-connect must never retry more than once.
    public static let maxDisplayWakeRetries: Int = 1

    public static let fatalErrorCodes: Set<String> = [
        "screen_recording_denied",
        "permission_denied",
        "screen_locked",
        "locked",
        "display_asleep",
        "asleep",
        "no_display",
        "unsupported_slot",
        "unauthorized",
        "forbidden",
        "fatal_error",
        "target_offline",
        "too_many_viewers",
        "peer_view_disabled",
        "self_control_blocked",
        "ffmpeg_missing",
        "policy_violation",
        "http_401",
        "http_403",
    ]

    private static let fatalMessageMarkers: [String] = [
        "screen_recording_denied",
        "permission_denied",
        "screen_locked",
        "host screen is locked",
        "screen is locked",
        "display_asleep",
        "host display is asleep",
        "display is asleep",
        "virtual screen is asleep",
        "no_display",
        "no active display",
        "unsupported_slot",
        "fatal_error",
        "target_offline",
        "too_many_viewers",
        "peer_view_disabled",
        "self_control_blocked",
        "ffmpeg_missing",
        "ffmpeg is required",
        "declined tccs",
        "screen recording permission",
        "http 401",
        "http 403",
        "status 401",
        "status 403",
        "401 unauthorized",
        "403 forbidden",
        "unauthorized",
        "forbidden",
        "invalid token",
        "authentication required",
        "connection refused",
        "could not connect to the server",
        "econnrefused",
        "cannot connect to host",
        "cannot find host",
        "hostname could not be found",
        "nodename nor servname",
        "dns lookup failed",
        "dns failure",
        "network is unreachable",
        "not connected to the internet",
        "no route to host",
        "host is down",
        "data not allowed",
        "network unreachable",
        "nsurlerror -1003",
        "nsurlerror -1004",
        "nsurlerror -1006",
        "nsurlerror -1009",
        "error -1003",
        "error -1004",
        "error -1006",
        "error -1009",
    ]

    public static func isPermissionDenied(code: String, message: String = "") -> Bool {
        let normalizedCode = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalizedCode == "screen_recording_denied" || normalizedCode == "permission_denied" {
            return true
        }
        let lowerMsg = message.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lowerMsg.contains("screen_recording_denied")
            || lowerMsg.contains("permission_denied")
            || lowerMsg.contains("declined tccs")
            || lowerMsg.contains("screen recording permission")
    }

    public static func isScreenLocked(code: String, message: String = "") -> Bool {
        let normalizedCode = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalizedCode == "screen_locked" || normalizedCode == "locked" {
            return true
        }
        let lowerMsg = message.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lowerMsg.contains("screen_locked")
            || lowerMsg.contains("host screen is locked")
            || lowerMsg.contains("screen is locked")
    }

    public static func isDisplayAsleep(code: String, message: String = "") -> Bool {
        let normalizedCode = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalizedCode == "display_asleep" || normalizedCode == "asleep" {
            return true
        }
        let lowerMsg = message.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lowerMsg.contains("display_asleep")
            || lowerMsg.contains("host display is asleep")
            || lowerMsg.contains("display is asleep")
            || lowerMsg.contains("virtual screen is asleep")
    }

    public static func isNoDisplay(code: String, message: String = "") -> Bool {
        let normalizedCode = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normalizedCode == "no_display" {
            return true
        }
        let lowerMsg = message.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lowerMsg.contains("no_display") || lowerMsg.contains("no active display")
    }

    /// Returns `true` only when the error indicates a sleeping display (never locked)
    /// and the caller has not exhausted `maxDisplayWakeRetries` (1 bounded wake attempt).
    public static func shouldAttemptDisplayWake(
        code: String,
        message: String = "",
        priorWakeAttempts: Int
    ) -> Bool {
        guard priorWakeAttempts >= 0, priorWakeAttempts < maxDisplayWakeRetries else {
            return false
        }
        if isScreenLocked(code: code, message: message) {
            return false
        }
        return isDisplayAsleep(code: code, message: message)
    }

    private static func normalizeCanonicalCode(_ rawCode: String) -> String {
        switch rawCode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "locked":
            return "screen_locked"
        case "asleep":
            return "display_asleep"
        case let other:
            return other
        }
    }

    public static func isHttp401ErrorMessage(_ message: String?) -> Bool {
        guard let raw = message else { return false }
        let m = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !m.isEmpty else { return false }
        return m.contains("http 401")
            || m.contains("http_401")
            || m.contains("status 401")
            || m.contains("code=401")
            || m.contains("(401)")
            || (m.contains("unauthorized") && m.contains("401"))
    }

    public static func isFatalCodeOrMessage(code: String, message: String) -> Bool {
        let normalizedCode = code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !normalizedCode.isEmpty && fatalErrorCodes.contains(normalizedCode) {
            return true
        }
        let lowerMsg = message.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !lowerMsg.isEmpty {
            for marker in fatalMessageMarkers where lowerMsg.contains(marker) {
                return true
            }
        }
        return false
    }

    public static func parseServerTextMessage(_ text: String) -> DesktopV2ParsedVideoError? {
        guard text.contains("\"error\"")
            || text.contains("\"connect_stage\"")
            || text.contains("\"target_state\"")
            || text.contains("\"fatal_error\"")
            || text.contains("\"permissionRequired\"")
            || text.contains("\"screen_recording_denied\"")
            || text.contains("\"screen_locked\"")
            || text.contains("\"display_asleep\"")
            || text.contains("\"no_display\"") else {
            return nil
        }
        guard let data = text.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let msgType = (obj["type"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() else {
            return nil
        }

        switch msgType {
        case "error":
            let rawCode = normalizeCanonicalCode((obj["code"] as? String) ?? (obj["errorCode"] as? String) ?? "")
            let rawMessage = ((obj["error"] as? String) ?? (obj["message"] as? String) ?? (obj["detail"] as? String) ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            let retryable = obj["retryable"] as? Bool
            let permissionRequired = (obj["permissionRequired"] as? Bool) == true
                || isPermissionDenied(code: rawCode, message: rawMessage)
            let effectiveCode: String = {
                if !rawCode.isEmpty { return rawCode }
                if permissionRequired { return "screen_recording_denied" }
                if isScreenLocked(code: "", message: rawMessage) { return "screen_locked" }
                if isDisplayAsleep(code: "", message: rawMessage) { return "display_asleep" }
                if isNoDisplay(code: "", message: rawMessage) { return "no_display" }
                return ""
            }()
            let fatal = permissionRequired
                || retryable == false
                || isFatalCodeOrMessage(code: effectiveCode, message: rawMessage)
            let display = humanReadableMessage(rawMessage: rawMessage, code: effectiveCode)
            return DesktopV2ParsedVideoError(
                code: effectiveCode,
                message: display,
                isFatal: fatal,
                isPermissionDenied: permissionRequired
            )

        case "connect_stage":
            let stage = ((obj["stage"] as? String) ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
                .lowercased()
            guard stage == "fatal_error" else { return nil }
            let rawCode = normalizeCanonicalCode((obj["errorCode"] as? String) ?? (obj["code"] as? String) ?? "fatal_error")
            let rawMessage = ((obj["error"] as? String) ?? (obj["message"] as? String) ?? (obj["detail"] as? String) ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            let permissionDenied = (obj["permissionRequired"] as? Bool) == true
                || isPermissionDenied(code: rawCode, message: rawMessage)
            let effectiveCode = rawCode.isEmpty && permissionDenied ? "screen_recording_denied" : (rawCode.isEmpty ? "fatal_error" : rawCode)
            let display = humanReadableMessage(rawMessage: rawMessage, code: effectiveCode)
            return DesktopV2ParsedVideoError(
                code: effectiveCode,
                message: display,
                isFatal: true,
                isPermissionDenied: permissionDenied
            )

        case "target_state":
            let stateStr = ((obj["state"] as? String) ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
                .lowercased()
            let rawCode = normalizeCanonicalCode((obj["code"] as? String) ?? (obj["errorCode"] as? String) ?? "")
            let rawMessage = ((obj["error"] as? String) ?? (obj["message"] as? String) ?? (obj["detail"] as? String) ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            let permissionRequired = (obj["permissionRequired"] as? Bool) == true
                || stateStr == "permission_denied"
                || isPermissionDenied(code: rawCode, message: rawMessage)
            let isOffline = stateStr == "offline"
            let isLocked = stateStr == "locked" || stateStr == "screen_locked"
                || isScreenLocked(code: rawCode, message: rawMessage)
            let isAsleep = stateStr == "asleep" || stateStr == "display_asleep"
                || isDisplayAsleep(code: rawCode, message: rawMessage)
            let isNoDisplayState = stateStr == "no_display"
                || isNoDisplay(code: rawCode, message: rawMessage)
            guard permissionRequired || isOffline || isLocked || isAsleep || isNoDisplayState || !rawCode.isEmpty || !rawMessage.isEmpty else {
                return nil
            }
            let effectiveCode: String = {
                if !rawCode.isEmpty { return rawCode }
                if permissionRequired { return "screen_recording_denied" }
                if isLocked { return "screen_locked" }
                if isAsleep { return "display_asleep" }
                if isNoDisplayState { return "no_display" }
                if isOffline { return "target_offline" }
                return ""
            }()
            let retryable = obj["retryable"] as? Bool
            let fatal = permissionRequired
                || isOffline
                || isLocked
                || isAsleep
                || isNoDisplayState
                || retryable == false
                || isFatalCodeOrMessage(code: effectiveCode, message: rawMessage)
            let display = humanReadableMessage(rawMessage: rawMessage, code: effectiveCode)
            return DesktopV2ParsedVideoError(
                code: effectiveCode,
                message: display,
                isFatal: fatal,
                isPermissionDenied: permissionRequired
            )

        default:
            return nil
        }
    }

    public static func classifyClose(
        closeCode: URLSessionWebSocketTask.CloseCode,
        reason: Data?,
        existingErrorMessage: String? = nil
    ) -> DesktopV2ParsedVideoError? {
        classifyClose(closeCodeRaw: closeCode.rawValue, reason: reason, existingErrorMessage: existingErrorMessage)
    }

    public static func classifyClose(
        closeCodeRaw: Int,
        reason: Data?,
        existingErrorMessage: String? = nil
    ) -> DesktopV2ParsedVideoError? {
        let reasonStr = reason
            .flatMap { String(data: $0, encoding: .utf8) }?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let reasonLower = reasonStr.lowercased()
        let existingTrimmed = existingErrorMessage?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

        let isPolicyViolation = (closeCodeRaw == wsClosePolicyViolation)
        let reasonIsFatal = isFatalCodeOrMessage(code: reasonLower, message: reasonStr)
        let existingIsFatal = !existingTrimmed.isEmpty && isFatalCodeOrMessage(code: "", message: existingTrimmed)

        guard isPolicyViolation || reasonIsFatal || existingIsFatal else {
            return nil
        }

        let effectiveCode: String = {
            if !reasonLower.isEmpty { return normalizeCanonicalCode(reasonLower) }
            if isPolicyViolation { return "policy_violation" }
            return ""
        }()

        let message: String = {
            if !existingTrimmed.isEmpty && existingTrimmed.lowercased() != effectiveCode {
                return existingTrimmed
            }
            return humanReadableMessage(rawMessage: reasonStr, code: effectiveCode)
        }()

        let permDenied = isPermissionDenied(code: effectiveCode, message: message)
        return DesktopV2ParsedVideoError(
            code: effectiveCode,
            message: message,
            isFatal: true,
            isPermissionDenied: permDenied
        )
    }

    /// Canonical parsed payload for any `connect_stage` JSON frame (progress, `stall_warning`, or `fatal_error`).
    public struct ParsedConnectStage: Equatable, Sendable {
        public let stage: String
        public let traceId: String
        public let detail: String
        public let transport: String
        public let route: String
        public let peerAddr: String
        public let elapsedMs: Int
        public let attempt: Int
        public let warning: String
        public let errorCode: String
        public let errorMessage: String
        public let permissionRequired: Bool

        public var isFatal: Bool { stage == "fatal_error" }
        public var isStallWarning: Bool { stage == "stall_warning" }
        public var isDecodingPhase: Bool { stage == "capture_starting" || stage == "first_frame_proxied" }
    }

    /// Parses any `connect_stage` JSON text frame (non-fatal progress, `stall_warning`, or `fatal_error`).
    public static func parseConnectStage(_ text: String) -> ParsedConnectStage? {
        guard text.contains("\"connect_stage\""),
              let data = text.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let msgType = (obj["type"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
              msgType == "connect_stage" else {
            return nil
        }
        let stage = ((obj["stage"] as? String) ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        guard !stage.isEmpty else { return nil }
        let rawCode = ((obj["errorCode"] as? String) ?? (obj["code"] as? String) ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        let rawMessage = ((obj["error"] as? String) ?? (obj["message"] as? String) ?? (obj["detail"] as? String) ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let permDenied = (obj["permissionRequired"] as? Bool) == true
            || (stage == "fatal_error" && isPermissionDenied(code: rawCode, message: rawMessage))
        return ParsedConnectStage(
            stage: stage,
            traceId: ((obj["traceId"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            detail: ((obj["detail"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            transport: ((obj["transport"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            route: ((obj["route"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            peerAddr: ((obj["peerAddr"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            elapsedMs: (obj["elapsedMs"] as? NSNumber)?.intValue ?? 0,
            attempt: (obj["attempt"] as? NSNumber)?.intValue ?? 0,
            warning: ((obj["warning"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines),
            errorCode: rawCode,
            errorMessage: rawMessage,
            permissionRequired: permDenied
        )
    }

    /// Returns a stable i18n message key for a canonical Desktop V2 error code.
    public static func errorMessageKey(code: String) -> String {
        switch code.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "screen_recording_denied": return "desktop_err_screen_recording_denied"
        case "permission_denied": return "desktop_err_permission_denied"
        case "unsupported_slot": return "desktop_err_unsupported_slot"
        case "unauthorized", "http_401": return "desktop_err_unauthorized"
        case "forbidden", "http_403": return "desktop_err_forbidden"
        case "target_offline": return "desktop_err_target_offline"
        case "too_many_viewers": return "desktop_err_too_many_viewers"
        case "peer_view_disabled": return "desktop_err_peer_view_disabled"
        case "self_control_blocked": return "desktop_err_self_control_blocked"
        case "ffmpeg_missing": return "desktop_err_ffmpeg_missing"
        case "display_asleep", "asleep": return "desktop_err_display_asleep"
        case "screen_locked", "locked": return "desktop_err_screen_locked"
        case "no_display": return "desktop_err_no_display"
        case "fatal_error": return "desktop_err_fatal"
        case "policy_violation": return "desktop_err_policy_violation"
        default: return "desktop_err_generic"
        }
    }

    public static func humanReadableMessage(rawMessage: String, code: String) -> String {
        let trimmedMsg = rawMessage.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedCode = normalizeCanonicalCode(code)
        if !trimmedMsg.isEmpty && normalizeCanonicalCode(trimmedMsg) != normalizedCode {
            return trimmedMsg
        }
        switch normalizedCode {
        case "screen_recording_denied":
            return "Screen Recording permission is required on the remote host."
        case "permission_denied":
            return "Permission denied by the remote host."
        case "unsupported_slot":
            return "Requested desktop display slot is not supported by the remote host."
        case "unauthorized", "http_401":
            return "Authentication failed or pairing expired. Please re-pair with the remote host."
        case "forbidden", "http_403":
            return "Access forbidden by the remote host."
        case "target_offline":
            return "Target desktop is offline."
        case "too_many_viewers":
            return "Too many active viewers connected to the remote host."
        case "peer_view_disabled":
            return "Remote desktop viewing is disabled on this host."
        case "self_control_blocked":
            return "Cannot connect a host to itself."
        case "ffmpeg_missing":
            return "FFmpeg is required on this host to enable video streaming."
        case "display_asleep", "asleep":
            return "Host display is asleep."
        case "screen_locked", "locked":
            return "Host screen is locked."
        case "no_display":
            return "No active display is available on the remote host."
        case "fatal_error":
            return "Remote desktop stream failed with a fatal error."
        case "policy_violation":
            return "Connection rejected by remote host (policy violation)."
        default:
            if !trimmedMsg.isEmpty { return trimmedMsg }
            if !normalizedCode.isEmpty { return normalizedCode }
            return "Desktop stream error"
        }
    }
}

// MARK: - Big-Endian Encoding Helpers

@inline(__always)
private func storeU16BE(_ base: UnsafeMutableRawPointer, offset: Int, _ v: UInt16) {
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 8), toByteOffset: offset, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v), toByteOffset: offset + 1, as: UInt8.self)
}

@inline(__always)
private func storeU32BE(_ base: UnsafeMutableRawPointer, offset: Int, _ v: UInt32) {
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 24), toByteOffset: offset, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 16), toByteOffset: offset + 1, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 8), toByteOffset: offset + 2, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v), toByteOffset: offset + 3, as: UInt8.self)
}

@inline(__always)
private func storeU64BE(_ base: UnsafeMutableRawPointer, offset: Int, _ v: UInt64) {
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 56), toByteOffset: offset, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 48), toByteOffset: offset + 1, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 40), toByteOffset: offset + 2, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 32), toByteOffset: offset + 3, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 24), toByteOffset: offset + 4, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 16), toByteOffset: offset + 5, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v >> 8), toByteOffset: offset + 6, as: UInt8.self)
    base.storeBytes(of: UInt8(truncatingIfNeeded: v), toByteOffset: offset + 7, as: UInt8.self)
}

private func appendUInt16BE(_ out: inout Data, _ v: UInt16) {
    var be = v.bigEndian
    withUnsafeBytes(of: &be) { out.append(contentsOf: $0) }
}
