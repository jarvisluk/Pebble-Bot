import AppKit
import Foundation
import QuartzCore
import SwiftUI
import WebKit

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
let zhStrings: [String: String] = [
    "today": "今天",
    "yesterday": "昨天",
    "codeTag": "[代码]",
    "msgToolCalls": "{count} 次工具调用",
    "rtEveryShort": "每 {n} 分钟",
    "subBotNeedAttentionMulti": "{n} 个子助手需要处理（{name} 等）",
    "pluralDemo": "{n} {n|item|items} in {place}"
]
let enStrings: [String: String] = [
    "today": "Today",
    "yesterday": "Yesterday",
    "codeTag": "[code]",
    "msgToolCalls": "{count} tool {count|call|calls}",
    "rtEveryShort": "Every {n}m",
    "subBotNeedAttentionMulti": "{n} sub-bots need attention ({name} and more)",
    "pluralDemo": "{n} {n|item|items} in {place}"
]
typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
func copyToClipboard(_ s: String) {}
func readClipboardString() -> String { "" }
func pebbleHash(_ s: String) -> UInt32 {
    var h: UInt32 = 2166136261
    for b in s.utf8 { h = (h ^ UInt32(b)) &* 16777619 }
    return h
}
final class ClientDiagnosticsLogger: @unchecked Sendable {
    static let shared = ClientDiagnosticsLogger()
    func log(_ level: String, category: String, _ message: String, fields: [String: String] = [:]) {}
}
func makeURLSession(timeout: TimeInterval = 30) -> URLSession { .shared }
func addAuth(_ req: inout URLRequest, _ token: String) {}
let hubWebSocketSession: URLSession = .shared
final class HubWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    init(onOpen: @escaping @Sendable () -> Void, onClose: (@Sendable (URLSessionWebSocketTask.CloseCode, Data?) -> Void)? = nil) {}
}
enum APIClient { static func attachClientHeaders(_ req: inout URLRequest) {} }
struct HubError: Error { let message: String }
final class HubStore { var baseURL = ""; var authToken = "" }

// MARK: - Test Harness
private var passedAssertions = 0
private var failedAssertions = 0

private func check(_ cond: @autoclosure () -> Bool, _ msg: String, file: StaticString = #file, line: UInt = #line) {
    if cond() {
        passedAssertions += 1
    } else {
        failedAssertions += 1
        fputs("FAIL [\(file):\(line)]: \(msg)\n", stderr)
    }
}

private func checkEqual<T: Equatable>(_ a: T, _ b: T, _ msg: String, file: StaticString = #file, line: UInt = #line) {
    if a == b {
        passedAssertions += 1
    } else {
        failedAssertions += 1
        fputs("FAIL [\(file):\(line)]: \(msg)\n  got:      \(a)\n  expected: \(b)\n", stderr)
    }
}

private func measureMs(_ iterations: Int, _ body: () -> Void) -> Double {
    let start = DispatchTime.now().uptimeNanoseconds
    for _ in 0..<iterations { body() }
    let end = DispatchTime.now().uptimeNanoseconds
    return Double(end - start) / 1_000_000.0
}

// MARK: - 1. L.t Single-Pass Interpolation vs Legacy resolvePlurals + replacingOccurrences
private func legacyNumericCount(_ value: Any) -> Double? {
    switch value {
    case let v as Int: return Double(v)
    case let v as Int64: return Double(v)
    case let v as UInt: return Double(v)
    case let v as Double: return v
    case let v as Float: return Double(v)
    case let v as String: return Double(v)
    default: return Double("\(value)")
    }
}

private func legacyResolvePlurals(_ text: String, vars: [String: Any]) -> String {
    guard text.contains("|") else { return text }
    var result = ""
    var i = text.startIndex
    while i < text.endIndex {
        if text[i] == "{",
           let close = text[i...].firstIndex(of: "}") {
            let inner = text[text.index(after: i)..<close]
            let parts = inner.split(separator: "|", omittingEmptySubsequences: false)
            if parts.count == 3 {
                let varName = String(parts[0])
                if let raw = vars[varName] {
                    let isOne = legacyNumericCount(raw) == 1
                    result.append(contentsOf: isOne ? parts[1] : parts[2])
                    i = text.index(after: close)
                    continue
                }
            }
        }
        result.append(text[i])
        i = text.index(after: i)
    }
    return result
}

private func legacyLt(_ key: String, _ vars: [String: Any] = [:]) -> String {
    var s = (L.lang == "en" ? enStrings[key] : zhStrings[key]) ?? zhStrings[key] ?? key
    if !vars.isEmpty {
        s = legacyResolvePlurals(s, vars: vars)
        for (k, v) in vars { s = s.replacingOccurrences(of: "{\(k)}", with: "\(v)") }
    }
    return s
}

private func testAndBenchLtInterpolation() {
    L.lang = "en"
    let cases: [(String, [String: Any])] = [
        ("msgToolCalls", ["count": 1]),
        ("msgToolCalls", ["count": 5]),
        ("rtEveryShort", ["n": 15]),
        ("subBotNeedAttentionMulti", ["n": 3, "name": "@verifier"]),
        ("pluralDemo", ["n": 1, "place": "Tokyo"]),
        ("pluralDemo", ["n": 42, "place": "Osaka"]),
    ]
    for (k, v) in cases {
        checkEqual(L.t(k, v), legacyLt(k, v), "L.t parity for \(k)")
    }
    // Nested brace edge case
    checkEqual(L.interpolate("prefix {unmatched {n}} suffix", vars: ["n": 7]), "prefix {unmatched 7} suffix", "L.interpolate nested brace")
    checkEqual(L.interpolate("no vars here", vars: ["n": 1]), "no vars here", "L.interpolate no-brace fast exit")

    let iters = 30_000
    var legacyLen = 0
    let legacyMs = measureMs(iters) {
        for (k, v) in cases { legacyLen &+= legacyLt(k, v).utf8.count }
    }
    var fastLen = 0
    let fastMs = measureMs(iters) {
        for (k, v) in cases { fastLen &+= L.t(k, v).utf8.count }
    }
    checkEqual(fastLen, legacyLen, "L.t bench parity")
    print(String(format: "[BENCH] L.t single-pass interpolation vs legacy (%d x 6 calls): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 2. Zero-DateFormatter formatClockTime vs Legacy DateFormatter + NSLock
private let legacyClockLock = NSLock()
private let legacyHhmmEnFormatter: DateFormatter = { let f = DateFormatter(); f.locale = Locale(identifier: "en_US"); f.dateFormat = "h:mm a"; return f }()
private let legacyHhmmZhFormatter: DateFormatter = { let f = DateFormatter(); f.locale = Locale(identifier: "zh_CN"); f.dateFormat = "HH:mm"; return f }()

private func legacyFormatClockTime(_ iso: String?) -> String {
    guard let d = parseISO(iso) else { return "" }
    legacyClockLock.lock()
    defer { legacyClockLock.unlock() }
    let f = L.lang == "en" ? legacyHhmmEnFormatter : legacyHhmmZhFormatter
    return f.string(from: d)
}

private func testAndBenchFormatClockTime() {
    let samples = [
        "2026-01-15T00:00:00Z",
        "2026-01-15T00:05:12.345Z",
        "2026-01-15T11:59:59Z",
        "2026-01-15T12:00:00Z",
        "2026-01-15T12:34:56Z",
        "2026-07-15T15:09:00+09:00",
        "2026-07-15T23:59:00-07:00",
    ]
    for lang in ["en", "zh-CN"] {
        L.lang = lang
        for iso in samples {
            checkEqual(formatClockTime(iso), legacyFormatClockTime(iso), "formatClockTime parity (\(lang)) for \(iso)")
        }
    }

    L.lang = "en"
    let iters = 25_000
    var legacyLen = 0
    let legacyMs = measureMs(iters) {
        for iso in samples { legacyLen &+= legacyFormatClockTime(iso).utf8.count }
    }
    var fastLen = 0
    let fastMs = measureMs(iters) {
        for iso in samples { fastLen &+= formatClockTime(iso).utf8.count }
    }
    checkEqual(fastLen, legacyLen, "formatClockTime bench parity")
    print(String(format: "[BENCH] formatClockTime arithmetic vs DateFormatter+NSLock (%d x 7 calls): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 3. DesktopV2FrameHeader.parse & validateAVCCAccessUnit (withUnsafeBytes vs Data subscript)
private func legacyReadUInt16BE(_ data: Data, at offset: Data.Index) -> UInt16 {
    (UInt16(data[offset]) << 8) | UInt16(data[offset + 1])
}
private func legacyReadUInt32BE(_ data: Data, at offset: Data.Index) -> UInt32 {
    (UInt32(data[offset]) << 24) | (UInt32(data[offset + 1]) << 16) | (UInt32(data[offset + 2]) << 8) | UInt32(data[offset + 3])
}
private func legacyReadUInt64BE(_ data: Data, at offset: Data.Index) -> UInt64 {
    let hi = UInt64(legacyReadUInt32BE(data, at: offset))
    let lo = UInt64(legacyReadUInt32BE(data, at: offset + 4))
    return (hi << 32) | lo
}
private func legacyParseV2Header(_ data: Data) throws -> DesktopV2FrameHeader {
    guard data.count >= DesktopV2Wire.headerSize else { throw DesktopV2ParseError.truncatedHeader(actual: data.count) }
    let base = data.startIndex
    let ver = data[base]
    guard ver == DesktopV2Wire.version else { throw DesktopV2ParseError.unsupportedVersion(ver) }
    guard let msgType = DesktopV2MsgType(rawValue: data[base + 1]) else { throw DesktopV2ParseError.unknownMsgType(data[base + 1]) }
    guard let codec = DesktopV2Codec(rawValue: data[base + 2]) else { throw DesktopV2ParseError.unknownCodec(data[base + 2]) }
    switch msgType {
    case .codecConfig, .videoFrame: guard codec == .h264 || codec == .hevc else { throw DesktopV2ParseError.codecMismatch(msgType: msgType, codec: codec) }
    case .stillJPEG: guard codec == .jpeg else { throw DesktopV2ParseError.codecMismatch(msgType: msgType, codec: codec) }
    }
    let flags = DesktopV2Flags(rawValue: data[base + 3])
    let streamEpoch = legacyReadUInt16BE(data, at: base + 4)
    let reserved = legacyReadUInt16BE(data, at: base + 6)
    let ptsUs = legacyReadUInt64BE(data, at: base + 8)
    let seq = legacyReadUInt32BE(data, at: base + 16)
    let payloadLen = legacyReadUInt32BE(data, at: base + 20)
    let width = legacyReadUInt16BE(data, at: base + 24)
    let height = legacyReadUInt16BE(data, at: base + 26)
    guard width > 0 && height > 0 else { throw DesktopV2ParseError.invalidDimensions }
    let logicalW = legacyReadUInt16BE(data, at: base + 28)
    let logicalH = legacyReadUInt16BE(data, at: base + 30)
    let logicalX = Int16(bitPattern: legacyReadUInt16BE(data, at: base + 32))
    let logicalY = Int16(bitPattern: legacyReadUInt16BE(data, at: base + 34))
    return DesktopV2FrameHeader(ver: ver, msgType: msgType, codec: codec, flags: flags, streamEpoch: streamEpoch, reserved: reserved, ptsUs: ptsUs, seq: seq, payloadLen: payloadLen, width: width, height: height, logicalW: logicalW, logicalH: logicalH, logicalX: logicalX, logicalY: logicalY)
}
private func legacyValidateAVCC(_ payload: Data) -> Bool {
    let end = payload.endIndex; var cursor = payload.startIndex; var count = 0
    while cursor < end {
        guard cursor + 4 <= end else { return false }
        let nalLen = Int(legacyReadUInt32BE(payload, at: cursor)); cursor += 4
        guard nalLen > 0, cursor + nalLen <= end else { return false }
        cursor += nalLen; count += 1
    }
    return count > 0
}

private func testAndBenchDesktopV2Wire() {
    let sampleHdr = DesktopV2FrameHeader(
        ver: 2, msgType: .videoFrame, codec: .hevc, flags: [.key],
        streamEpoch: 7, reserved: 0, ptsUs: 123_456_789_012, seq: 9981,
        payloadLen: 4096, width: 2560, height: 1440, logicalW: 1280, logicalH: 720, logicalX: -1280, logicalY: 0
    )
    let hdrBytes = sampleHdr.encode()
    let parsedFast = try! DesktopV2FrameHeader.parse(hdrBytes)
    let parsedLegacy = try! legacyParseV2Header(hdrBytes)
    checkEqual(parsedFast, parsedLegacy, "DesktopV2FrameHeader.parse parity")
    checkEqual(parsedFast, sampleHdr, "DesktopV2FrameHeader.parse round-trip")

    // Build a realistic 12-NALU AVCC access unit
    var au = Data()
    for n in 1...12 {
        var len = UInt32(n * 32).bigEndian
        withUnsafeBytes(of: &len) { au.append(contentsOf: $0) }
        au.append(Data(repeating: 0x41, count: n * 32))
    }
    checkEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(au), legacyValidateAVCC(au), "validateAVCCAccessUnit valid parity")
    checkEqual(DesktopV2CodecConfig.validateAVCCAccessUnit(Data([0, 0, 0, 10, 1, 2])), false, "validateAVCCAccessUnit truncated")

    let iters = 250_000
    var legacySeq: UInt64 = 0
    let legacyMs = measureMs(iters) {
        if let h = try? legacyParseV2Header(hdrBytes), legacyValidateAVCC(au) {
            legacySeq &+= UInt64(h.seq)
        }
    }
    var fastSeq: UInt64 = 0
    let fastMs = measureMs(iters) {
        if let h = try? DesktopV2FrameHeader.parse(hdrBytes), DesktopV2CodecConfig.validateAVCCAccessUnit(au) {
            fastSeq &+= UInt64(h.seq)
        }
    }
    checkEqual(fastSeq, legacySeq, "DesktopV2 wire bench parity")
    print(String(format: "[BENCH] DesktopV2 header+AVCC parse withUnsafeBytes vs Data subscript (%d frames): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 4. DesktopControlClient Direct JSON Encoder & Zero-Copy normalizeV2Event
private func legacyEncodeControlJSON(_ obj: [String: Any]) -> String? {
    guard JSONSerialization.isValidJSONObject(obj),
          let data = try? JSONSerialization.data(withJSONObject: obj),
          let text = String(data: data, encoding: .utf8) else { return nil }
    return text
}
@MainActor
private func legacyNormalizeV2Event(_ raw: [String: Any]) -> [String: Any] {
    var ev = raw
    ev.removeValue(forKey: DesktopControlClient.coalescedMarkerKey)
    if let kind = ev["kind"] as? String {
        switch kind { case "scroll": ev["kind"] = "wheel"; case "type": ev["kind"] = "text"; default: break }
    }
    if ev["dx"] == nil, let dx = ev["deltaX"] { ev["dx"] = dx }
    ev.removeValue(forKey: "deltaX")
    if ev["dy"] == nil, let dy = ev["deltaY"] { ev["dy"] = dy }
    ev.removeValue(forKey: "deltaY")
    return ev
}

@MainActor
private func testAndBenchDesktopControlHotPath() {
    let moveEvent: [String: Any] = [
        "kind": "move", "nx": 0.48125, "ny": 0.7231, "x": 924.0, "y": 781.0,
        "buttons": 1, "buttonsSet": true, "shift": true
    ]
    let msg: [String: Any] = ["type": "input", "id": 0, "event": moveEvent]
    let textEvent: [String: Any] = ["kind": "text", "text": "hello \"world\"\nline2\t\\end"]
    let textMsg: [String: Any] = ["type": "input", "id": 42, "event": textEvent]

    // Verify 100% JSON parse round-trip equivalence
    for sample in [msg, textMsg] {
        let fastStr = DesktopControlClient.encodeControlJSON(sample)!
        let legacyStr = legacyEncodeControlJSON(sample)!
        let fastParsed = try! JSONSerialization.jsonObject(with: Data(fastStr.utf8)) as! NSDictionary
        let legacyParsed = try! JSONSerialization.jsonObject(with: Data(legacyStr.utf8)) as! NSDictionary
        checkEqual(fastParsed, legacyParsed, "DesktopControlClient.encodeControlJSON round-trip parity")
    }

    // Verify normalizeV2Event parity
    let legacyScroll: [String: Any] = ["kind": "scroll", "deltaX": 1.5, "deltaY": -3.0, DesktopControlClient.coalescedMarkerKey: true]
    let normFast = DesktopControlClient.normalizeV2Event(legacyScroll) as NSDictionary
    let normLegacy = legacyNormalizeV2Event(legacyScroll) as NSDictionary
    checkEqual(normFast, normLegacy, "normalizeV2Event legacy mapping parity")
    checkEqual(DesktopControlClient.normalizeV2Event(moveEvent) as NSDictionary, legacyNormalizeV2Event(moveEvent) as NSDictionary, "normalizeV2Event zero-copy parity")

    let iters = 60_000
    var legacyBytes = 0
    let legacyMs = measureMs(iters) {
        let norm = legacyNormalizeV2Event(moveEvent)
        if let s = legacyEncodeControlJSON(["type": "input", "id": 0, "event": norm]) {
            legacyBytes &+= s.utf8.count
        }
    }
    var fastBytes = 0
    let fastMs = measureMs(iters) {
        let norm = DesktopControlClient.normalizeV2Event(moveEvent)
        if let s = DesktopControlClient.encodeControlJSON(["type": "input", "id": 0, "event": norm]) {
            fastBytes &+= s.utf8.count
        }
    }
    check(fastBytes > 0 && legacyBytes > 0, "DesktopControl bench non-empty")
    print(String(format: "[BENCH] DesktopControl normalize+encodeJSON vs JSONSerialization (%d move events): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 5. TerminalSurface Hot Paths (sanitizeBase64, parseServerFrame, encodeTerminalJSON)
private func legacySanitizeBase64(_ b64: String) -> String {
    b64.contains("'") ? b64.replacingOccurrences(of: "'", with: "") : b64
}
private func legacyParseTerminalFrame(_ s: String) -> (type: String, data: String?, exitCode: Int?)? {
    let jsonData = Data(s.utf8)
    guard let obj = try? JSONSerialization.jsonObject(with: jsonData) as? [String: Any],
          let type = obj["type"] as? String else { return nil }
    return (type, obj["data"] as? String, (obj["exitCode"] as? NSNumber)?.intValue)
}
private func legacyEncodeTerminalJSON(_ obj: [String: Any]) -> String? {
    guard let data = try? JSONSerialization.data(withJSONObject: obj),
          let text = String(data: data, encoding: .utf8) else { return nil }
    return text
}

@MainActor
private func testAndBenchTerminalHotPath() {
    let b64Chunk = String(repeating: "SGVsbG8gV29ybGQhIFRoaXMgaXMgYSB0ZXJtaW5hbCBvdXRwdXQgY2h1bmsuCg==", count: 16)
    let wsFrame = "{\"type\":\"output\",\"data\":\"\(b64Chunk)\"}"
    let exitFrame = "{\"type\":\"exit\",\"exitCode\":0}"

    checkEqual(TerminalOutputBatcher.sanitizeBase64(b64Chunk), legacySanitizeBase64(b64Chunk), "sanitizeBase64 clean parity")
    checkEqual(TerminalOutputBatcher.sanitizeBase64("abc'def'ghi"), legacySanitizeBase64("abc'def'ghi"), "sanitizeBase64 apostrophe parity")

    let pFast = TerminalSurfaceController.parseServerFrame(wsFrame)!
    let pLegacy = legacyParseTerminalFrame(wsFrame)!
    checkEqual(pFast.type, pLegacy.type, "parseServerFrame output type")
    checkEqual(pFast.data, pLegacy.data, "parseServerFrame output data")

    let eFast = TerminalSurfaceController.parseServerFrame(exitFrame)!
    let eLegacy = legacyParseTerminalFrame(exitFrame)!
    checkEqual(eFast.type, eLegacy.type, "parseServerFrame exit type")
    checkEqual(eFast.exitCode, eLegacy.exitCode, "parseServerFrame exitCode")

    let resizeObj: [String: Any] = ["type": "resize", "cols": 140, "rows": 42]
    let keyObj: [String: Any] = ["type": "input", "data": "ls -la \"foo\"\r"]
    for obj in [resizeObj, keyObj] {
        let a = try! JSONSerialization.jsonObject(with: Data(TerminalSurfaceController.encodeTerminalJSON(obj)!.utf8)) as! NSDictionary
        let b = try! JSONSerialization.jsonObject(with: Data(legacyEncodeTerminalJSON(obj)!.utf8)) as! NSDictionary
        checkEqual(a, b, "encodeTerminalJSON parity")
    }

    let iters = 40_000
    var legacyLen = 0
    let legacyMs = measureMs(iters) {
        if let f = legacyParseTerminalFrame(wsFrame), let d = f.data {
            legacyLen &+= legacySanitizeBase64(d).utf8.count
        }
        if let s = legacyEncodeTerminalJSON(keyObj) { legacyLen &+= s.utf8.count }
    }
    var fastLen = 0
    let fastMs = measureMs(iters) {
        if let f = TerminalSurfaceController.parseServerFrame(wsFrame), let d = f.data {
            fastLen &+= TerminalOutputBatcher.sanitizeBase64(d).utf8.count
        }
        if let s = TerminalSurfaceController.encodeTerminalJSON(keyObj) { fastLen &+= s.utf8.count }
    }
    checkEqual(fastLen, legacyLen, "Terminal hot path bench parity")
    print(String(format: "[BENCH] Terminal parseServerFrame+sanitizeBase64+encodeJSON vs legacy (%d frames): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 6. Zero-Allocation Short-Circuiting Vault/Routine Search vs Joined Lowercase Haystack
private struct MockVaultItem {
    let title: String; let subtitle: String?; let username: String?; let url: String?
    let sshHost: String?; let targetNodeId: String?; let sshFingerprint: String?
    let passkeyRpId: String?; let passkeyRpName: String?; let passkeyUserDisplayName: String?
    let externalSource: String?; let hosts: [String]?; let envKeys: [String]?
}

private func legacyVaultMatches(_ it: MockVaultItem, lowerQ: String) -> Bool {
    let hay = [it.title, it.subtitle ?? "", it.username ?? "", it.url ?? "", it.sshHost ?? "", it.targetNodeId ?? "", it.sshFingerprint ?? "", it.passkeyRpId ?? "", it.passkeyRpName ?? "", it.passkeyUserDisplayName ?? "", it.externalSource ?? "", (it.hosts ?? []).joined(separator: " "), (it.envKeys ?? []).joined(separator: " ")]
        .joined(separator: " ").lowercased()
    return hay.contains(lowerQ)
}

private func fastVaultMatches(_ it: MockVaultItem, lowerQ q: String) -> Bool {
    if fastCaseInsensitiveContains(it.title, lowerNeedle: q) { return true }
    if let v = it.subtitle, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.username, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.url, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.sshHost, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.targetNodeId, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.sshFingerprint, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.passkeyRpId, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.passkeyRpName, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.passkeyUserDisplayName, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let v = it.externalSource, fastCaseInsensitiveContains(v, lowerNeedle: q) { return true }
    if let hosts = it.hosts { for h in hosts where fastCaseInsensitiveContains(h, lowerNeedle: q) { return true } }
    if let envKeys = it.envKeys { for k in envKeys where fastCaseInsensitiveContains(k, lowerNeedle: q) { return true } }
    return false
}

private func testAndBenchVaultFilter() {
    let items: [MockVaultItem] = (0..<120).map { i in
        MockVaultItem(
            title: i % 10 == 0 ? "GitHub Deploy Key \(i)" : "Production Service \(i)",
            subtitle: "cluster-tokyo-\(i)",
            username: "deploy-\(i)",
            url: "https://service-\(i).internal.example.com",
            sshHost: "node-\(i).local",
            targetNodeId: "mac-mini-\(i)",
            sshFingerprint: "SHA256:abcdef0123456789\(i)",
            passkeyRpId: nil, passkeyRpName: nil, passkeyUserDisplayName: nil,
            externalSource: "1Password",
            hosts: ["api-\(i).example.com", "db-\(i).example.com"],
            envKeys: ["API_KEY_\(i)", "SECRET_TOKEN_\(i)"]
        )
    }
    let queries = ["github", "tokyo-42", "SECRET_TOKEN_99", "nonexistent-xyz"]
    for q in queries {
        let lowerQ = q.lowercased()
        let legacyCount = items.filter { legacyVaultMatches($0, lowerQ: lowerQ) }.count
        let fastCount = items.filter { fastVaultMatches($0, lowerQ: lowerQ) }.count
        checkEqual(fastCount, legacyCount, "Vault filter parity for '\(q)'")
    }
    // Non-ASCII fallback parity
    checkEqual(fastCaseInsensitiveContains("部署密钥 Tokyo", lowerNeedle: "部署"), true, "fastCaseInsensitiveContains CJK match") // i18n:allow-cjk
    checkEqual(fastCaseInsensitiveContains("部署密钥 Tokyo", lowerNeedle: "大阪"), false, "fastCaseInsensitiveContains CJK miss") // i18n:allow-cjk

    let iters = 300
    var legacyHits = 0
    let legacyMs = measureMs(iters) {
        for q in queries {
            let lowerQ = q.lowercased()
            for it in items where legacyVaultMatches(it, lowerQ: lowerQ) { legacyHits &+= 1 }
        }
    }
    var fastHits = 0
    let fastMs = measureMs(iters) {
        for q in queries {
            let lowerQ = q.lowercased()
            for it in items where fastVaultMatches(it, lowerQ: lowerQ) { fastHits &+= 1 }
        }
    }
    checkEqual(fastHits, legacyHits, "Vault filter bench parity")
    print(String(format: "[BENCH] Vault UTF-8 short-circuit filter vs joined-lowercase haystack (120 items x 4 queries x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

@main
struct AppleClientPerfR8Runner {
    @MainActor
    static func main() {
        testAndBenchLtInterpolation()
        testAndBenchFormatClockTime()
        testAndBenchDesktopV2Wire()
        testAndBenchDesktopControlHotPath()
        testAndBenchTerminalHotPath()
        testAndBenchVaultFilter()
        print("AppleClientPerfR8Tests: \(passedAssertions) passed, \(failedAssertions) failed")
        if failedAssertions > 0 { exit(1) }
    }
}
