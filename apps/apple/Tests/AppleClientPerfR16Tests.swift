import AppKit
import CryptoKit
import Foundation
import Observation
import SwiftUI

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR16Tests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Strings.swift \
//     apps/apple/Pebble/PebbleCore.swift \
//     apps/apple/Pebble/Theme.swift \
//     apps/apple/Pebble/Stage/StageState.swift \
//     apps/apple/Pebble/Stage/PebbleMotion.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/SSEEventDecoder.swift \
//     apps/apple/Pebble/Store/ChatHistoryCache.swift \
//     apps/apple/Pebble/Markdown.swift \
//     apps/apple/Pebble/Markdown/MarkdownParser.swift \
//     apps/apple/Pebble/Markdown/MarkdownInline.swift \
//     apps/apple/Pebble/Markdown/MarkdownBlocks.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     apps/apple/Pebble/Markdown/WorkspaceLinkResolver.swift \
//     apps/apple/Pebble/PlatformMarkdownSelection.swift \
//     apps/apple/Pebble/TerminalSurface.swift \
//     -o /tmp/apple_perf_r16_tests && /tmp/apple_perf_r16_tests

// MARK: - Minimal stubs for standalone compilation
typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}
func readClipboardString() -> String { "" }
let hubWebSocketSession: URLSession = .shared
final class HubWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    init(onOpen: @escaping @Sendable () -> Void, onClose: @escaping @Sendable (URLSessionWebSocketTask.CloseCode, Data?) -> Void) {}
}
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
func fastEpochMs(_ iso: String?) -> Int64? {
    guard let iso, !iso.isEmpty else { return nil }
    if let ms = parseFastRFC3339EpochMs(iso) { return ms }
    if let d = parseISO(iso) { return Int64((d.timeIntervalSince1970 * 1000.0).rounded()) }
    return nil
}
@Observable
final class HubStore {
    var bots: [BotStatus] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    func bot(for id: String) -> BotStatus? { bots.first { $0.id == id } }
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@Observable
final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font {
        .system(size: 14, weight: weight, design: design)
    }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont {
        NSFont.systemFont(ofSize: 14, weight: weight)
    }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont {
        NSFont.monospacedSystemFont(ofSize: 13, weight: weight)
    }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}

// MARK: - Assertion & Timing Helpers
private var failures = 0
private var checks = 0
private func expect(_ cond: Bool, _ msg: String) {
    checks += 1
    if !cond {
        failures += 1
        fputs("FAIL: \(msg)\n", stderr)
    }
}

private func benchMs(iterations: Int, _ body: () -> Void) -> Double {
    let clock = ContinuousClock()
    let warmup = max(1, min(iterations / 10, 50))
    for _ in 0..<warmup { body() }
    let t0 = clock.now
    for _ in 0..<iterations { body() }
    let d = t0.duration(to: clock.now)
    return Double(d.components.seconds) * 1000.0 + Double(d.components.attoseconds) / 1e15
}

// MARK: - Legacy ("Before") Reference Implementations

private let legacyIsoLock = NSLock()
private let legacyIsoFracFormatter: ISO8601DateFormatter = {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return f
}()
private func legacyFormatISO(_ d: Date) -> String {
    legacyIsoLock.lock(); defer { legacyIsoLock.unlock() }
    return legacyIsoFracFormatter.string(from: d)
}

private func legacySlugifyProjectID(_ raw: String) -> String {
    var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if let lastSlash = s.lastIndex(of: "/"), s.index(after: lastSlash) < s.endIndex {
        s = String(s[s.index(after: lastSlash)...])
    } else if let lastColon = s.lastIndex(of: ":"), s.index(after: lastColon) < s.endIndex {
        s = String(s[s.index(after: lastColon)...])
    }
    var lower = s.lowercased()
    if lower.hasSuffix(".git") { lower = String(lower.dropLast(4)) }
    var out = ""
    var prevDash = false
    for ch in lower {
        if (ch >= "a" && ch <= "z") || (ch >= "0" && ch <= "9") {
            out.append(ch); prevDash = false
        } else if (ch == "-" || ch == "_") && !out.isEmpty && !prevDash {
            out.append("-"); prevDash = true
        } else if !out.isEmpty && !prevDash {
            out.append("-"); prevDash = true
        }
    }
    let trimSet = CharacterSet(charactersIn: "-_.")
    var slug = out.trimmingCharacters(in: trimSet)
    if slug.count > 64 { slug = String(slug.prefix(64)).trimmingCharacters(in: trimSet) }
    return slug
}

private func legacyEncodeTerminalInput(_ data: String) -> String {
    var out = "{\"type\":\"input\",\"data\":\""
    out.reserveCapacity(out.utf8.count + data.utf8.count + 8)
    var needsEscape = false
    for b in data.utf8 {
        if b == 0x22 || b == 0x5C || b < 0x20 { needsEscape = true; break }
    }
    if !needsEscape {
        out.append(data)
    } else {
        for sc in data.unicodeScalars {
            switch sc.value {
            case 0x22: out.append("\\\"")
            case 0x5C: out.append("\\\\")
            case 0x08: out.append("\\b")
            case 0x0C: out.append("\\f")
            case 0x0A: out.append("\\n")
            case 0x0D: out.append("\\r")
            case 0x09: out.append("\\t")
            case 0x00..<0x20:
                let hex = String(sc.value, radix: 16, uppercase: false)
                out.append("\\u")
                if hex.count < 4 { out.append(String(repeating: "0", count: 4 - hex.count)) }
                out.append(hex)
            default:
                out.unicodeScalars.append(sc)
            }
        }
    }
    out.append("\"}")
    return out
}

private func legacyParseServerFrame(_ text: String) -> (type: String, data: String?, exitCode: Int?)? {
    let prefix = "{\"type\":\"output\",\"data\":\""
    if text.hasPrefix(prefix), text.hasSuffix("\"}") {
        let start = text.index(text.startIndex, offsetBy: prefix.count)
        let end = text.index(text.endIndex, offsetBy: -2)
        if start <= end {
            let slice = text[start..<end]
            var clean = true
            for b in slice.utf8 {
                if b == 0x22 || b == 0x5C { clean = false; break }
            }
            if clean {
                return ("output", String(slice), nil)
            }
        }
    }
    return TerminalSurfaceController.parseServerFrameData(Data(text.utf8))
}

private func legacyFindSafeStreamingSplitIndex(in normalized: String, from start: String.Index) -> String.Index {
    let utf8 = normalized.utf8
    var pos = start; var safeSplit = start; var fenceChar: Character = "\0"; var fenceLen = 0; var inMath = false; let end = utf8.endIndex
    while pos < end {
        var nl = pos
        while nl < end && utf8[nl] != 0x0A { nl = utf8.index(after: nl) }
        guard nl < end else { break }
        let trimmed = normalized[pos..<nl].trimmingCharacters(in: .whitespaces)
        let nextPos = utf8.index(after: nl)
        if fenceLen > 0 {
            if trimmed.hasPrefix(String(repeating: fenceChar, count: fenceLen)) { fenceLen = 0 }
        } else if inMath {
            if trimmed.hasSuffix("$$") { inMath = false }
        } else if trimmed.isEmpty {
            safeSplit = nextPos
        } else if trimmed.hasPrefix("```") {
            fenceChar = "`"; fenceLen = 3
        } else if trimmed.hasPrefix("$$") {
            if !(trimmed.count > 4 && trimmed.hasSuffix("$$")) { inMath = true }
        }
        pos = nextPos
    }
    return safeSplit
}

private func legacyInsertSyntheticForward(_ list: inout [ChatMessage], _ msg: ChatMessage) {
    if let msgMs = fastEpochMs(msg.createdAt) {
        if let insertAt = list.firstIndex(where: { other in
            guard let otherMs = fastEpochMs(other.createdAt) else { return false }
            return otherMs > msgMs
        }) {
            list.insert(msg, at: insertAt)
            return
        }
    }
    list.append(msg)
}

@MainActor
private func legacyBuildMacMarkdownAttributedString(blocks: [MarkdownText.Block], palette: Palette, fg: Color, fgTag: UInt8) -> NSAttributedString {
    let doc = NSMutableAttributedString()
    let baseNSColor = NSColor(fg)
    for (blockIdx, block) in blocks.enumerated() {
        let isLastBlock = blockIdx == blocks.count - 1
        if blockIdx > 0 { doc.append(NSAttributedString(string: "\n")) }
        if case let .para(t) = block {
            let bodyFont = AppFont.platformFont(.body)
            let para = NSMutableParagraphStyle(); para.lineSpacing = 4; para.paragraphSpacing = isLastBlock ? 0 : 10
            let inlineAttr = MarkdownText.buildInlineAttributed(t, palette: palette, baseColor: fg, mathBaseSize: 14, colorTag: fgTag, useCache: true)
            let tmp = NSMutableAttributedString()
            for run in inlineAttr.runs {
                let sub = String(inlineAttr[run.range].characters)
                if sub.isEmpty { continue }
                var font = bodyFont
                if let intent = run.inlinePresentationIntent {
                    if intent.contains(.code) {
                        font = NSFont.monospacedSystemFont(ofSize: bodyFont.pointSize * 0.92, weight: .regular)
                    } else {
                        if intent.contains(.stronglyEmphasized) {
                            font = NSFontManager.shared.convert(font, toHaveTrait: .boldFontMask)
                        }
                        if intent.contains(.emphasized) {
                            font = NSFontManager.shared.convert(font, toHaveTrait: .italicFontMask)
                        }
                    }
                }
                let attrs: [NSAttributedString.Key: Any] = [
                    .font: font,
                    .foregroundColor: run.foregroundColor.map { NSColor($0) } ?? baseNSColor,
                    .paragraphStyle: para
                ]
                tmp.append(NSAttributedString(string: sub, attributes: attrs))
            }
            doc.append(tmp)
        }
    }
    return doc
}

// MARK: - Main Entry Point
@main
enum AppleClientPerfR16Tests {
    @MainActor
    static func main() {
        print("=== Apple Client Perf Round-16 Verification & Benchmarks ===")
        var rows: [(name: String, beforeMs: Double, afterMs: Double, speedup: Double)] = []

        // 1. SSEEventDecoder.fastDecodeTurnChunk vs JSONDecoder
        do {
            let flatJSON = Data(#"{"seq":4219,"botId":"bot-alpha","turnId":"turn_991","sessionId":"sess_12","turn":4,"startedAt":1766041800123,"chunk":"Hello, \"world\"\nNext line","segmentSeq":2,"interimKind":"prose","interimText":"Hello, \"world\"","interimOrder":1766041800125}"#.utf8)
            let wrappedJSON = Data(#"{"seq":4220,"payload":{"botId":"bot-beta","turnId":"turn_992","chunk":"Streaming token ","segmentSeq":3,"segments":[{"seq":1,"kind":"prose","text":"Hi"}]}}"#.utf8)
            let unicodeEscapeJSON = Data(#"{"seq":4221,"botId":"bot-u","chunk":"hi \u0041"}"#.utf8)
            let decoder = JSONDecoder()

            if let fast = SSEEventDecoder.fastDecodeTurnChunk(from: flatJSON),
               case let .turnChunk(p, segs) = fast.event {
                expect(fast.seq == 4219, "turn_chunk flat seq")
                expect(p.botId == "bot-alpha", "turn_chunk flat botId")
                expect(p.turnId == "turn_991", "turn_chunk flat turnId")
                expect(p.sessionId == "sess_12", "turn_chunk flat sessionId")
                expect(p.turn == 4, "turn_chunk flat turn")
                expect(p.startedAt == 1766041800123, "turn_chunk flat startedAt")
                expect(p.chunk == "Hello, \"world\"\nNext line", "turn_chunk flat chunk escape")
                expect(p.segmentSeq == 2, "turn_chunk flat segmentSeq")
                expect(p.interimKind == "prose", "turn_chunk flat interimKind")
                expect(p.interimOrder == 1766041800125, "turn_chunk flat interimOrder")
                expect(segs == nil, "turn_chunk flat no segments")
            } else {
                expect(false, "turn_chunk flat fast decode failed")
            }

            if let wrapped = SSEEventDecoder.fastDecodeTurnChunk(from: wrappedJSON),
               case let .turnChunk(p, segs) = wrapped.event {
                expect(wrapped.seq == 4220, "turn_chunk wrapped seq")
                expect(p.botId == "bot-beta", "turn_chunk wrapped botId")
                expect(p.chunk == "Streaming token ", "turn_chunk wrapped chunk")
                expect(segs != nil, "turn_chunk wrapped detected segments")
            } else {
                expect(false, "turn_chunk wrapped fast decode failed")
            }

            expect(SSEEventDecoder.fastDecodeTurnChunk(from: unicodeEscapeJSON) == nil, "turn_chunk \\uXXXX falls back to JSONDecoder")
            if let fallback = SSEEventDecoder.decode(event: "turn_chunk", rawData: unicodeEscapeJSON, decoder: decoder),
               case let .turnChunk(p, _) = fallback.event {
                expect(p.chunk == "hi A", "turn_chunk fallback decodes \\u0041")
            } else {
                expect(false, "turn_chunk fallback failed")
            }

            let iters = 20_000
            let before = benchMs(iterations: iters) {
                _ = try? decoder.decode(SSEEnvelope<SSETurnChunkPayload>.self, from: flatJSON)
            }
            let after = benchMs(iterations: iters) {
                _ = SSEEventDecoder.fastDecodeTurnChunk(from: flatJSON)
            }
            rows.append(("SSE turn_chunk decode (20k)", before, after, before / max(after, 0.001)))
        }

        // 2. MarkdownText.findSafeStreamingSplitIndex (SIMD memchr + fast prose skip)
        do {
            var doc = ""
            for i in 0..<80 {
                doc += "This is a regular streaming markdown paragraph line number \(i) with plain English text.\n"
                if i % 10 == 9 { doc += "\n" }
            }
            doc += "```swift\nlet x = 1\n\nlet y = 2\n```\n\nFinal paragraph in progress..."
            let fastIdx = MarkdownText.findSafeStreamingSplitIndex(in: doc, from: doc.startIndex)
            let legacyIdx = legacyFindSafeStreamingSplitIndex(in: doc, from: doc.startIndex)
            expect(fastIdx == legacyIdx, "findSafeStreamingSplitIndex matches legacy split offset")

            let iters = 5_000
            let before = benchMs(iterations: iters) {
                _ = legacyFindSafeStreamingSplitIndex(in: doc, from: doc.startIndex)
            }
            let after = benchMs(iterations: iters) {
                _ = MarkdownText.findSafeStreamingSplitIndex(in: doc, from: doc.startIndex)
            }
            rows.append(("Markdown streaming split (5k)", before, after, before / max(after, 0.001)))
        }

        // 3. Mac Markdown NSAttributedString builder + cached render pair
        do {
            let pal = Palette.light
            let blocks: [MarkdownText.Block] = (0..<12).map { i in
                .para("Paragraph \(i) with regular prose text and **bold** highlight for macOS TextKit rendering.")
            }
            resetMacMarkdownAttrCacheForTesting()
            let (built, rk1) = cachedMacMarkdownRenderPair(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .large, useCache: true)
            let (built2, rk2) = cachedMacMarkdownRenderPair(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .large, useCache: true)
            expect(built === built2, "cachedMacMarkdownRenderPair returns cached NSAttributedString")
            expect(rk1 == rk2, "cachedMacMarkdownRenderPair returns stable MacSelectableRenderKey")
            expect(built.length > 100, "built macOS markdown attributed string is non-empty")

            let iters = 1_000
            let before = benchMs(iterations: iters) {
                _ = legacyBuildMacMarkdownAttributedString(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1)
            }
            let after = benchMs(iterations: iters) {
                _ = buildMacMarkdownAttributedString(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .large, useCache: true)
            }
            rows.append(("Mac Markdown NSAttr build (1k)", before, after, before / max(after, 0.001)))

            // Cached SwiftUI render-pair lookup (eliminates 2nd blocks.hashValue + renderKey string interpolation)
            let hitIters = 10_000
            let beforeHit = benchMs(iterations: hitIters) {
                let b = cachedMacMarkdownAttributedString(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .large, useCache: true)
                _ = MacSelectableRenderKey(id: "\(pal.dark ? 1 : 0)|\(L.lang)|1|\(DynamicTypeSize.large)|\(blocks.hashValue)", textLength: b.length)
            }
            let afterHit = benchMs(iterations: hitIters) {
                _ = cachedMacMarkdownRenderPair(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .large, useCache: true)
            }
            rows.append(("Mac Markdown renderKey hit (10k)", beforeHit, afterHit, beforeHit / max(afterHit, 0.001)))
        }

        // 4. TerminalSurfaceController.encodeTerminalJSON + parseServerFrame
        do {
            let ansiInput = "\u{1B}[A\u{1B}[B\u{1B}[1;5Cecho \"hello\\n\"\r"
            let encFast = TerminalSurfaceController.encodeTerminalJSON(["type": "input", "data": ansiInput])
            let encLegacy = legacyEncodeTerminalInput(ansiInput)
            expect(encFast == encLegacy, "encodeTerminalJSON matches legacy for ANSI escapes")

            let outFrame = "{\"type\":\"output\",\"data\":\"" + String(repeating: "SGVsbG8gd29ybGQK", count: 16) + "\"}"
            let exitFrame = "{\"type\":\"exit\",\"exitCode\":130}"
            let pOut = TerminalSurfaceController.parseServerFrame(outFrame)
            let pOutLegacy = legacyParseServerFrame(outFrame)
            expect(pOut?.type == pOutLegacy?.type && pOut?.data == pOutLegacy?.data, "parseServerFrame output matches legacy")
            let pExit = TerminalSurfaceController.parseServerFrame(exitFrame)
            expect(pExit?.type == "exit" && pExit?.exitCode == 130, "parseServerFrame exit fast path")

            let iters = 30_000
            let beforeEnc = benchMs(iterations: iters) {
                _ = legacyEncodeTerminalInput(ansiInput)
            }
            let afterEnc = benchMs(iterations: iters) {
                _ = TerminalSurfaceController.encodeTerminalJSON(["type": "input", "data": ansiInput])
            }
            rows.append(("Terminal ANSI JSON encode (30k)", beforeEnc, afterEnc, beforeEnc / max(afterEnc, 0.001)))

            let beforeParse = benchMs(iterations: iters) {
                _ = legacyParseServerFrame(outFrame)
                _ = legacyParseServerFrame(exitFrame)
            }
            let afterParse = benchMs(iterations: iters) {
                _ = TerminalSurfaceController.parseServerFrame(outFrame)
                _ = TerminalSurfaceController.parseServerFrame(exitFrame)
            }
            rows.append(("Terminal frame parse (30k)", beforeParse, afterParse, beforeParse / max(afterParse, 0.001)))
        }

        // 5. Lock-free formatISO(_:) vs NSLock + ISO8601DateFormatter
        do {
            let testTimestamps: [TimeInterval] = [
                1766041859.123, 1700000000.0, 1700000000.9996, 1709164800.5, // 2024-02-29 leap day
                0.0, -0.4, -86400.25, 946684800.001
            ]
            for ts in testTimestamps {
                let d = Date(timeIntervalSince1970: ts)
                let fast = formatISO(d)
                let legacy = legacyFormatISO(d)
                expect(fast == legacy, "formatISO(\(ts)) expected \(legacy), got \(fast)")
            }

            let sampleDate = Date(timeIntervalSince1970: 1766041859.456)
            let iters = 50_000
            let before = benchMs(iterations: iters) {
                _ = legacyFormatISO(sampleDate)
            }
            let after = benchMs(iterations: iters) {
                _ = formatISO(sampleDate)
            }
            rows.append(("formatISO UTC RFC3339 (50k)", before, after, before / max(after, 0.001)))
        }

        // 6. slugifyProjectID(_:) vs legacy CharacterSet + String allocations
        do {
            let cases = [
                "https://github.com/jarvisluk/Pebble-Bot.git",
                "git@github.com:jarvisluk/My_Awesome_Repo.git",
                "  /Users/zippy/codespace/bot-hub  ",
                "foo:bar/",
                "   ---Hello___World...2026---   ",
                String(repeating: "abc-def-", count: 15)
            ]
            for c in cases {
                let fast = slugifyProjectID(c)
                let legacy = legacySlugifyProjectID(c)
                expect(fast == legacy, "slugifyProjectID(\(c)) expected '\(legacy)', got '\(fast)'")
            }

            let sample = "https://github.com/jarvisluk/Pebble-Bot.git"
            let iters = 50_000
            let before = benchMs(iterations: iters) {
                _ = legacySlugifyProjectID(sample)
            }
            let after = benchMs(iterations: iters) {
                _ = slugifyProjectID(sample)
            }
            rows.append(("slugifyProjectID UTF-8 (50k)", before, after, before / max(after, 0.001)))
        }

        // 7. ChatHistoryCache mergeFetchedMessages (reverse-scan synthetic insert)
        do {
            let fetched: [ChatMessage] = (0..<200).map { i in
                let sec = 1766040000 + i * 5
                let ts = formatISO(Date(timeIntervalSince1970: TimeInterval(sec)))
                return ChatMessage(id: "m_\(i)", role: i % 2 == 0 ? "user" : "assistant", text: "Message \(i)", createdAt: ts)
            }
            let synthetic = ChatMessage(id: "cmd_999", role: "system", from: "command", text: "/status", createdAt: formatISO(Date(timeIntervalSince1970: TimeInterval(1766040000 + 199 * 5 + 1))))
            let current = fetched + [synthetic]
            let preFetchIds = Set(fetched.map(\.id))

            let merged = mergeFetchedMessages(fetched: fetched, current: current, preFetchIds: preFetchIds)
            expect(merged.messages.count == 201 && merged.messages.last?.id == "cmd_999", "mergeFetchedMessages places tail synthetic message accurately")

            let iters = 5_000
            let before = benchMs(iterations: iters) {
                var copy = fetched
                legacyInsertSyntheticForward(&copy, synthetic)
            }
            let after = benchMs(iterations: iters) {
                var copy = fetched
                insertMessageOrdered(&copy, synthetic)
            }
            rows.append(("ChatHistory tail insert (5k)", before, after, before / max(after, 0.001)))
        }

        print("")
        print("| Benchmark | Before (ms) | After (ms) | Speedup |")
        print("|---|---:|---:|---:|")
        for r in rows {
            print(String(format: "| %@ | %.2f | %.2f | %.2fx |", r.name, r.beforeMs, r.afterMs, r.speedup))
        }
        print("")
        print("Checks: \(checks), Failures: \(failures)")
        if failures > 0 { exit(1) }
    }
}
