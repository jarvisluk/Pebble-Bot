import AppKit
import Foundation
import Observation
import SwiftUI

typealias PlatformImage = NSImage

// MARK: - Minimal stubs so we can compile production files standalone with `swiftc`
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
let zhStrings: [String: String] = ["today": "今天", "yesterday": "昨天", "enterValidAddr": "请输入有效地址", "invalidTokenErr": "令牌无效", "netTimeout": "超时", "netUnreachable": "无法连接", "downloadFailed": "下载失败", "projectErrGeneric": "项目错误", "deskControlHeld": "已被占用", "deskControlHeldBy": "已被 {name} 占用"]
let enStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "enterValidAddr": "Enter a valid address", "invalidTokenErr": "Invalid token", "netTimeout": "Timeout", "netUnreachable": "Unreachable", "downloadFailed": "Download failed", "projectErrGeneric": "Project error", "deskControlHeld": "Control held", "deskControlHeldBy": "Held by {name}"]
let platformDesktopClientName = "macos"
let platformCanHostLocalDesktop = false
let platformIsTouch = false
func copyToClipboard(_ text: String) {}
func readClipboardString() -> String { "" }

struct PlatformDesktopIdentitySnapshot { var hostId: String = ""; var nodeId: String = "" }
final class PlatformDesktopIdentityStore {
    static let shared = PlatformDesktopIdentityStore()
    func snapshot() -> PlatformDesktopIdentitySnapshot { PlatformDesktopIdentitySnapshot() }
}
struct ResolvedAPIRequestTarget { var url: URL; var attachAuth: Bool }
enum APIRequestTargetError: Error { case crossOriginRejected, invalidAddress }
func resolveAPIRequestTarget(base: String, path: String, requireSameOrigin: Bool = false) -> Result<ResolvedAPIRequestTarget, APIRequestTargetError> {
    guard let url = URL(string: base + path) else { return .failure(.invalidAddress) }
    return .success(ResolvedAPIRequestTarget(url: url, attachAuth: true))
}
func sanitizeTempFileName(_ name: String, fallback: String) -> String { name.isEmpty ? fallback : name }

@MainActor
@Observable
final class HubStore {
    var bots: [BotStatus] = [] { didSet { botsRevision &+= 1 } }
    var msgs: [String: [ChatMessage]] = [:]
    var last: [String: ChatMessage] = [:] { didSet { lastRevision &+= 1 } }
    var unread: [String: Int] = [:]
    var isAppActive = true
    var activeChat: String? = nil
    var takeovers: [TakeoverRequest] = []
    var secrets: [PendingSecretRequest] = []
    var approvals: [PendingApproval] = []
    var questions: [PendingQuestion] = []
    @ObservationIgnored var botsRevision: UInt64 = 0
    @ObservationIgnored var lastRevision: UInt64 = 0
    @ObservationIgnored var attentionRevision: UInt64 = 0
    @ObservationIgnored var messageUpdateSeq: Int = 0
    @ObservationIgnored let derivedCache = HubDerivedCacheStore()
    var resolvedUIMode: ResolvedUIMode { .focusDefault }
    func showContextStatsInChat(for botId: String?, override: SessionContextConfig? = nil) -> Bool { resolvedUIMode.chatFlag("contextCache") }
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
}

final class PushManager {
    static let shared = PushManager()
    func clearDeliveredNotifications(for botId: String) {}
}

enum MarkdownText {
    static func hasCachedBlocks(_ src: String) -> Bool { true }
    static func parse(_ src: String, useCache: Bool = true) -> [Int] { [] }
}

// MARK: - Legacy baselines for before-vs-after benchmarks
private func legacyDesktopV2PacketParseCopy(_ data: Data) throws -> DesktopV2Packet {
    let header = try DesktopV2FrameHeader.parse(data)
    let expectedTotal = UInt64(DesktopV2Wire.headerSize) + UInt64(header.payloadLen)
    guard expectedTotal == UInt64(data.count) else {
        throw DesktopV2ParseError.payloadLengthMismatch(expected: Int(expectedTotal), actual: data.count)
    }
    let payloadStart = data.startIndex + DesktopV2Wire.headerSize
    let payload = Data(data[payloadStart..<data.endIndex])
    return DesktopV2Packet(header: header, payload: payload)
}

private func legacyEnc(_ s: String) -> String {
    var allowed = CharacterSet.alphanumerics
    allowed.insert(charactersIn: "-_.!~*'()")
    return s.addingPercentEncoding(withAllowedCharacters: allowed) ?? s
}

private func legacyNormalizeAddress(_ raw: String) -> String {
    let trimmed = raw
        .trimmingCharacters(in: .whitespacesAndNewlines)
        .replacingOccurrences(of: "[\\r\\n]+", with: "", options: .regularExpression)
    var s = trimmed
    if let hash = s.firstIndex(of: "#") { s = String(s[..<hash]) }
    s = s.trimmingCharacters(in: .whitespacesAndNewlines)
    var withProto = s.range(of: "^https?://", options: [.regularExpression, .caseInsensitive]) != nil ? s : "http://\(s)"
    while withProto.hasSuffix("/") { withProto.removeLast() }
    return withProto
}

private func legacyQuotaParseAndFormat(_ iso: String) -> String? {
    let f1 = ISO8601DateFormatter()
    f1.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    var dt = f1.date(from: iso)
    if dt == nil {
        let f2 = ISO8601DateFormatter()
        f2.formatOptions = [.withInternetDateTime]
        dt = f2.date(from: iso)
    }
    guard let dt else { return nil }
    let df = DateFormatter()
    df.dateFormat = "MMM d HH:mm"
    return df.string(from: dt)
}

@MainActor
@main
enum AppleClientPerfR5Tests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond { passed += 1 }
        else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) }
    }

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected { passed += 1 }
        else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) }
    }

    private static func measureMs(_ iterations: Int, _ body: () -> Void) -> Double {
        let t0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<iterations { body() }
        return (CFAbsoluteTimeGetCurrent() - t0) * 1000.0
    }

    static func main() {
        // 1. DesktopV2Packet & DesktopV2AudioHeader zero-copy parsing + NSData bridging verification
        do {
            let payloadSize = 256 * 1024
            var rawPayload = Data(count: payloadSize)
            rawPayload.withUnsafeMutableBytes { buf in
                let p = buf.bindMemory(to: UInt8.self)
                for i in 0..<payloadSize { p[i] = UInt8(truncatingIfNeeded: (i * 31) ^ 0x5A) }
            }
            let hdr = DesktopV2FrameHeader(
                msgType: .videoFrame, codec: .hevc, flags: [.key], streamEpoch: 1,
                ptsUs: 123_456, seq: 7, payloadLen: UInt32(payloadSize),
                width: 2560, height: 1440, logicalW: 1280, logicalH: 720, logicalX: 0, logicalY: 0
            )
            let wire = DesktopV2Packet(header: hdr, payload: rawPayload).encode()

            let parsed = try! DesktopV2Packet.parse(wire)
            expectEqual(parsed.payload.count, payloadSize, "DesktopV2Packet.parse preserves payload length")
            expectEqual(parsed.payload.startIndex, DesktopV2Wire.headerSize, "DesktopV2Packet.parse returns zero-copy slice")
            // Verify Foundation NSData bridging (used by enqueueZeroCopyAVCC -> CMBlockBufferCreateWithMemoryBlock)
            let bridged = parsed.payload as NSData
            expectEqual(bridged.length, payloadSize, "bridged sliced NSData has exact payload length")
            let bridgedFirst = bridged.bytes.load(fromByteOffset: 0, as: UInt8.self)
            let bridgedLast = bridged.bytes.load(fromByteOffset: payloadSize - 1, as: UInt8.self)
            expectEqual(bridgedFirst, rawPayload[0], "bridged sliced NSData first byte matches")
            expectEqual(bridgedLast, rawPayload[payloadSize - 1], "bridged sliced NSData last byte matches")

            let audioHdr = DesktopV2AudioHeader(channels: 2, sampleRate: 48_000, ptsUs: 99_000)
            let pcm = Data(repeating: 0x3C, count: 3840)
            let audioWire = audioHdr.encode(pcmPayload: pcm)
            let audioParsed = try! DesktopV2AudioHeader.parse(audioWire)
            expectEqual(audioParsed.pcmPayload.count, pcm.count, "DesktopV2AudioHeader.parse preserves PCM length")
            expectEqual(audioParsed.pcmPayload.startIndex, DesktopV2AudioHeader.headerSize, "DesktopV2AudioHeader.parse returns zero-copy slice")

            let iters = 2_000
            let beforeMs = measureMs(iters) { _ = try! legacyDesktopV2PacketParseCopy(wire) }
            let afterMs = measureMs(iters) { _ = try! DesktopV2Packet.parse(wire) }
            let speedup = beforeMs / max(afterMs, 0.001)
            print(String(format: "BENCH DesktopV2Packet.parse (256KB x %d): before=%.2fms after=%.2fms speedup=%.1fx", iters, beforeMs, afterMs, speedup))
            expect(afterMs < beforeMs, "zero-copy DesktopV2Packet.parse faster than copy baseline")
        }

        // 2. TerminalOutputBatcher correctness & IPC coalescing benchmark
        do {
            var batcher = TerminalOutputBatcher(intervalSec: 0.008, maxChunks: 64, maxChars: 65_536)
            // First chunk when idle flushes immediately (0ms interactive latency)
            let first = batcher.enqueue("SGVsbG8=", now: 10.000)
            expectEqual(first, ["SGVsbG8="], "first idle terminal chunk flushes immediately")
            // Burst within 8ms coalesces
            expect(batcher.enqueue("V29ybGQ=", now: 10.001) == nil, "burst chunk 1 coalesces")
            expect(batcher.enqueue("IQ==", now: 10.002) == nil, "burst chunk 2 coalesces")
            let flushed = batcher.flush(now: 10.008)
            expectEqual(flushed, ["V29ybGQ=", "IQ=="], "flush returns coalesced burst in order")
            let js = TerminalOutputBatcher.buildWriteJS(chunks: flushed ?? []) ?? ""
            expect(js.contains("t.writeBase64('V29ybGQ=');t.writeBase64('IQ==');"), "batched JS writes all chunks in 1 eval")
            let sanitized = TerminalOutputBatcher.sanitizeBase64("abc'def")
            expectEqual(sanitized, "abcdef", "sanitizeBase64 strips single quotes")

            // Benchmark: 1,000 burst chunks arriving over 20ms (0.02ms apart)
            var sim = TerminalOutputBatcher(intervalSec: 0.008, maxChunks: 64, maxChars: 65_536)
            var ipcCalls = 0
            var deliveredChunks = 0
            for i in 0..<1_000 {
                let t = Double(i) * 0.00002
                if let batch = sim.enqueue("Y2h1bms=", now: t) {
                    ipcCalls += 1
                    deliveredChunks += batch.count
                }
            }
            if let rem = sim.flush(now: 0.03) {
                ipcCalls += 1
                deliveredChunks += rem.count
            }
            expectEqual(deliveredChunks, 1_000, "all 1,000 burst chunks delivered")
            let ipcReduction = 1000.0 / Double(max(1, ipcCalls))
            print(String(format: "BENCH TerminalOutputBatcher (1000 burst chunks): before=1000 IPCs after=%d IPCs reduction=%.1fx", ipcCalls, ipcReduction))
            expect(ipcCalls <= 20, "burst coalescing reduces 1000 IPCs to <=20")
        }

        // 3. HubStore O(1) botIndex / bot lookup vs O(N) linear scan
        do {
            let store = HubStore()
            var bots: [BotStatus] = []
            for i in 0..<120 {
                let json = Data("{\"id\":\"bot-\(i)\",\"name\":\"Bot \(i)\"}".utf8)
                bots.append(try! JSONDecoder().decode(BotStatus.self, from: json))
            }
            store.bots = bots
            expectEqual(store.botIndex(for: "bot-0"), 0, "botIndex finds first bot")
            expectEqual(store.botIndex(for: "bot-119"), 119, "botIndex finds last bot")
            expectEqual(store.bot(for: "bot-77")?.id, "bot-77", "bot(for:) returns matching bot")
            expect(store.bot(for: "missing") == nil, "bot(for:) returns nil for missing id")

            // Mutation invalidates revision cache automatically
            let extra = try! JSONDecoder().decode(BotStatus.self, from: Data("{\"id\":\"bot-new\",\"name\":\"New\"}".utf8))
            store.bots.append(extra)
            expectEqual(store.botIndex(for: "bot-new"), 120, "botIndex updates after bots mutation")

            let lookups = 5_000
            let targetId = "bot-119"
            var sink = 0
            let beforeMs = measureMs(lookups) {
                if let idx = store.bots.firstIndex(where: { $0.id == targetId }) { sink &+= idx }
            }
            let afterMs = measureMs(lookups) {
                if let idx = store.botIndex(for: targetId) { sink &+= idx }
            }
            let speedup = beforeMs / max(afterMs, 0.001)
            print(String(format: "BENCH HubStore.botIndex (121 bots x %d): before=%.2fms after=%.2fms speedup=%.1fx (sink=%d)", lookups, beforeMs, afterMs, speedup, sink))
            expect(afterMs < beforeMs, "O(1) botIndex faster than O(N) firstIndex")
        }

        // 4. SettingsQuotaTab static DateFormatter + fast parseISO vs legacy per-call formatters
        do {
            let sample = "2026-12-18T02:15:30.456Z"
            let staticDf = DateFormatter()
            staticDf.dateFormat = "MMM d HH:mm"
            let legacyOut = legacyQuotaParseAndFormat(sample)
            let fastOut = parseISO(sample).map { staticDf.string(from: $0) }
            expectEqual(fastOut, legacyOut, "fast parseISO + static DateFormatter matches legacy output")

            let iters = 1_000
            let beforeMs = measureMs(iters) { _ = legacyQuotaParseAndFormat(sample) }
            let afterMs = measureMs(iters) {
                if let dt = parseISO(sample) { _ = staticDf.string(from: dt) }
            }
            let speedup = beforeMs / max(afterMs, 0.001)
            print(String(format: "BENCH QuotaDateFormat (%d calls): before=%.2fms after=%.2fms speedup=%.1fx", iters, beforeMs, afterMs, speedup))
            expect(afterMs < beforeMs, "cached formatter + fast parseISO faster than per-call allocation")
        }

        // 5. API.swift static CharacterSet enc(_:) & zero-regex normalizeAddress
        do {
            let rawParam = "bots/my bot #1?x=1&y=2"
            expectEqual(enc(rawParam), legacyEnc(rawParam), "enc matches legacy CharacterSet encoding")
            let rawURL = "  HTTPS://example.com:3789///\n#token=abc  "
            expectEqual(normalizeAddress(rawURL).cleanAddress, legacyNormalizeAddress(rawURL), "normalizeAddress matches legacy regex")
            expectEqual(normalizeAddress(rawURL).token, "abc", "normalizeAddress extracts token")
            expectEqual(normalizeAddress("127.0.0.1:3789/").cleanAddress, "http://127.0.0.1:3789", "normalizeAddress prepends http://")

            let iters = 5_000
            let beforeMs = measureMs(iters) {
                _ = legacyEnc(rawParam)
                _ = legacyNormalizeAddress(rawURL)
            }
            let afterMs = measureMs(iters) {
                _ = enc(rawParam)
                _ = normalizeAddress(rawURL)
            }
            let speedup = beforeMs / max(afterMs, 0.001)
            print(String(format: "BENCH API enc+normalizeAddress (%d calls): before=%.2fms after=%.2fms speedup=%.1fx", iters, beforeMs, afterMs, speedup))
            expect(afterMs < beforeMs, "static CharacterSet + zero-regex normalizeAddress faster than legacy")
        }

        print("AppleClientPerfR5Tests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
