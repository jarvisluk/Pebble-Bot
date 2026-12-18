import AppKit
import Foundation
import SwiftUI

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR13Tests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/StreamSyncHelpers.swift \
//     apps/apple/Pebble/Store/SSEEventDecoder.swift \
//     apps/apple/Pebble/Store/ChatHistoryCache.swift \
//     apps/apple/Pebble/Markdown/MarkdownParser.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     -o /tmp/apple_perf_r13_tests && /tmp/apple_perf_r13_tests

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
typealias PlatformImage = NSImage
func fastEpochMs(_ s: String?) -> Int64? { nil }
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
let zhStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "codeTag": "[code]", "mdDetails": "Details", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]
let enStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "codeTag": "[code]", "mdDetails": "Details", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]
struct Palette {
    let dark: Bool = true
    let text: Color = .white
    let text2: Color = .gray
    let mute: Color = .secondary
    let accent: Color = .blue
    let accentBg: Color = .blue.opacity(0.2)
    let s1: Color = .gray.opacity(0.1)
    let s2: Color = .gray.opacity(0.2)
    let s3: Color = .gray.opacity(0.3)
    let warnBg: Color = .yellow.opacity(0.2)
}
private struct PaletteKey: EnvironmentKey { static let defaultValue = Palette() }
extension EnvironmentValues {
    var palette: Palette {
        get { self[PaletteKey.self] }
        set { self[PaletteKey.self] = newValue }
    }
}
enum AppFont {
    static let body: CGFloat = 14
    static let bodyMono: CGFloat = 13
    static let caption: CGFloat = 11
    static let secondary: CGFloat = 13
    enum Role { case hero, title, cardTitle, body, secondary, caption }
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: body, weight: weight, design: design) }
    static func scaledPointSize(_ role: Role, for size: DynamicTypeSize) -> CGFloat { body }
}
struct MarkdownText {
    enum TableAlign: Equatable { case left, center, right }
    struct ListItem: Equatable {
        let marker: String
        let task: Bool
        let checked: Bool
        let indent: Int
        let text: String
    }
    enum Block: Equatable {
        case heading(level: Int, text: String)
        case para(String)
        case code(lang: String, body: String)
        case list(items: [ListItem])
        case quote(level: Int, text: String)
        case rule
        case table(headers: [String], aligns: [TableAlign], rows: [[String]])
        case math(String)
        case image(alt: String, url: String)
        case details(summary: String, isOpen: Bool, body: [Block])
        case footnote(id: String, text: String)
    }
}

// MARK: - Assertion & Timing Helpers
private var failures = 0
private func expect(_ cond: Bool, _ msg: String) {
    if !cond {
        failures += 1
        fputs("FAIL: \(msg)\n", stderr)
    }
}

private func benchMs(iterations: Int, _ body: () -> Void) -> Double {
    let t0 = CFAbsoluteTimeGetCurrent()
    for _ in 0..<iterations { body() }
    return (CFAbsoluteTimeGetCurrent() - t0) * 1000.0
}

// MARK: - Pre-R13 Baselines for Parity & Benchmarking

private func baselineParseCursor(_ raw: String) -> (epoch: String, seq: UInt64)? {
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !s.isEmpty else { return nil }
    if let sep = s.firstIndex(of: ":") {
        let epoch = String(s[..<sep])
        let seqPart = String(s[s.index(after: sep)...])
        guard !epoch.isEmpty, !seqPart.isEmpty, !epoch.contains(":"),
              let seq = UInt64(seqPart) else { return nil }
        return (epoch, seq)
    }
    guard let seq = UInt64(s) else { return nil }
    return ("", seq)
}

private func baselineDecodeTaskChunk(_ rawData: Data, decoder: JSONDecoder) -> DecodedSSEFrame? {
    guard let env = try? decoder.decode(SSEEnvelope<SSETaskChunkPayload>.self, from: rawData) else { return nil }
    if let tid = env.payload.taskId, let ch = env.payload.chunk, !ch.isEmpty {
        return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .taskChunk(taskId: tid, chunk: ch))
    }
    return DecodedSSEFrame(seq: env.seq, epoch: nil, latestSeq: nil, event: .ignored)
}

private func baselinePrepareMessagesForCache(_ messages: [ChatMessage], limit: Int = maxCachedChatMessages) -> [ChatMessage] {
    let durable = messages.filter { !$0.id.isEmpty && !isSyntheticLocalMessage($0) }
    guard durable.count > limit else { return durable }
    return Array(durable.suffix(limit))
}

private func baselineReadLatexArg(_ chars: [Character], from idx: Int) -> (String, Int) {
    var i = idx
    while i < chars.count && chars[i] == " " { i += 1 }
    guard i < chars.count else { return ("", i) }
    if chars[i] == "{" {
        var depth = 0
        var j = i
        while j < chars.count {
            if chars[j] == "\\" && j + 1 < chars.count { j += 2; continue }
            if chars[j] == "{" { depth += 1 }
            else if chars[j] == "}" {
                depth -= 1
                if depth == 0 {
                    return (String(chars[(i + 1)..<j]), j + 1)
                }
            }
            j += 1
        }
        return (String(chars[(i + 1)...]), chars.count)
    }
    if chars[i] == "\\" {
        var j = i + 1
        while j < chars.count && chars[j].isLetter { j += 1 }
        if j == i + 1 && j < chars.count { j += 1 }
        return (String(chars[i..<j]), j)
    }
    return (String(chars[i]), i + 1)
}

private func baselineSplitTopLevelFracs(_ s: String) -> [(kind: Bool, a: String, b: String)]? {
    let chars = Array(s)
    var parts: [(Bool, String, String)] = []
    var buf = ""
    var i = 0
    var depth = 0
    var found = false
    while i < chars.count {
        if chars[i] == "{" { depth += 1; buf.append(chars[i]); i += 1; continue }
        if chars[i] == "}" { depth = max(0, depth - 1); buf.append(chars[i]); i += 1; continue }
        if depth == 0 && chars[i] == "\\" {
            var j = i + 1
            while j < chars.count && chars[j].isLetter { j += 1 }
            let cmd = String(chars[(i + 1)..<j])
            if cmd == "frac" || cmd == "dfrac" || cmd == "tfrac" {
                let (num, n1) = baselineReadLatexArg(chars, from: j)
                let (den, n2) = baselineReadLatexArg(chars, from: n1)
                if !num.isEmpty && !den.isEmpty {
                    if !buf.isEmpty { parts.append((false, buf, "")); buf = "" }
                    parts.append((true, num, den))
                    found = true
                    i = n2
                    continue
                }
            }
        }
        buf.append(chars[i])
        i += 1
    }
    if !found { return nil }
    if !buf.isEmpty { parts.append((false, buf, "")) }
    return parts
}

private let legacyTagSepSet = CharacterSet(charactersIn: ",，") // i18n:allow-cjk
private func baselineParseTags(_ raw: String) -> [String] {
    raw.components(separatedBy: legacyTagSepSet)
        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
        .filter { !$0.isEmpty }
}

private func fastParseTags(_ raw: String) -> [String] {
    guard !raw.isEmpty else { return [] }
    var out: [String] = []
    let utf8 = raw.utf8
    var segStart = utf8.startIndex
    let end = utf8.endIndex
    @inline(__always) func appendTrimmed(_ loIn: String.Index, _ hiIn: String.Index) {
        var lo = loIn
        var hi = hiIn
        while lo < hi {
            let b = utf8[lo]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C {
                lo = utf8.index(after: lo)
            } else if b >= 0x80 {
                let s = raw[lo..<hi].trimmingCharacters(in: .whitespacesAndNewlines)
                if !s.isEmpty { out.append(s) }
                return
            } else {
                break
            }
        }
        while hi > lo {
            let prev = utf8.index(before: hi)
            let b = utf8[prev]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0B || b == 0x0C {
                hi = prev
            } else if b >= 0x80 {
                let s = raw[lo..<hi].trimmingCharacters(in: .whitespacesAndNewlines)
                if !s.isEmpty { out.append(s) }
                return
            } else {
                break
            }
        }
        if lo < hi { out.append(String(raw[lo..<hi])) }
    }
    var idx = segStart
    while idx < end {
        let b = utf8[idx]
        if b == 0x2C {
            appendTrimmed(segStart, idx)
            idx = utf8.index(after: idx)
            segStart = idx
        } else if b == 0xEF {
            let n1 = utf8.index(after: idx)
            if n1 < end && utf8[n1] == 0xBC {
                let n2 = utf8.index(after: n1)
                if n2 < end && utf8[n2] == 0x8C {
                    appendTrimmed(segStart, idx)
                    idx = utf8.index(after: n2)
                    segStart = idx
                    continue
                }
            }
            idx = n1
        } else {
            idx = utf8.index(after: idx)
        }
    }
    if segStart < end { appendTrimmed(segStart, end) }
    return out
}

private func baselineReplyExcerpt(_ sourceText: String, maxChars: Int = 200) -> String {
    let singleLine = sourceText
        .components(separatedBy: .newlines).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }.joined(separator: " ")
    return singleLine.count > maxChars ? String(singleLine.prefix(maxChars)) + "…" : singleLine
}

private func fastReplyExcerpt(_ sourceText: String, maxChars: Int = 200) -> String {
    guard !sourceText.isEmpty, maxChars > 0 else { return "" }
    var out = ""
    out.reserveCapacity(min(sourceText.utf8.count, maxChars + 4))
    var count = 0
    var needSpace = false
    var inLine = false
    var pendingTrailingSpaces = ""
    for ch in sourceText {
        if ch.isNewline {
            if inLine {
                needSpace = true
                inLine = false
                pendingTrailingSpaces.removeAll(keepingCapacity: true)
            }
            continue
        }
        if ch.isWhitespace {
            if !inLine { continue }
            pendingTrailingSpaces.append(ch)
            continue
        }
        if needSpace && count > 0 {
            if count >= maxChars { out.append("…"); return out }
            out.append(" ")
            count &+= 1
            needSpace = false
        }
        if !pendingTrailingSpaces.isEmpty {
            for sp in pendingTrailingSpaces {
                if count >= maxChars { out.append("…"); return out }
                out.append(sp)
                count &+= 1
            }
            pendingTrailingSpaces.removeAll(keepingCapacity: true)
        }
        if count >= maxChars { out.append("…"); return out }
        out.append(ch)
        count &+= 1
        inLine = true
    }
    return out
}

private func baselineClampBotTag(_ raw: String) -> String {
    let single = raw.replacingOccurrences(of: "[\\r\\n\\t]+", with: " ", options: .regularExpression)
    if single.count <= 16 { return single }
    return String(single.prefix(16))
}

private func fastClampBotTag(_ raw: String) -> String {
    guard !raw.isEmpty else { return "" }
    var needsCollapse = false
    for b in raw.utf8 {
        if b == 0x0D || b == 0x0A || b == 0x09 { needsCollapse = true; break }
    }
    if !needsCollapse {
        if raw.utf8.count <= 16 { return raw }
        var count = 0
        var idx = raw.startIndex
        while idx < raw.endIndex && count < 16 {
            idx = raw.index(after: idx)
            count &+= 1
        }
        return idx == raw.endIndex ? raw : String(raw[..<idx])
    }
    var out = ""
    out.reserveCapacity(min(raw.utf8.count, 16))
    var count = 0
    var inControlRun = false
    for ch in raw {
        if ch == "\r" || ch == "\n" || ch == "\t" || ch == "\r\n" {
            if !inControlRun {
                if count >= 16 { break }
                out.append(" ")
                count &+= 1
                inControlRun = true
            }
        } else {
            inControlRun = false
            if count >= 16 { break }
            out.append(ch)
            count &+= 1
        }
    }
    return out
}

private let legacyHarnessRegex = try! NSRegularExpression(pattern: #"^(claude|codex|gemini|opencode|openclaw|pi)\s*:\s*(.*)$"#, options: [.caseInsensitive, .dotMatchesLineSeparators])
private let legacyTrailingHTTPRegex = try! NSRegularExpression(pattern: #"^((?:api|http|upstream|server|request|provider)?\s*error)\s*[:\-]?\s*([45]\d{2})\b"#, options: [.caseInsensitive])
private let legacyInlineHTTPRegex = try! NSRegularExpression(pattern: #"\b(?:http|status(?:\s+code)?)\s*[:=]?\s*([45]\d{2})\b"#, options: [.caseInsensitive])

private func baselineMatchHarnessAndHTTP(_ text: String) -> (harness: String?, code: Int?) {
    let ns = text as NSString
    let full = NSRange(location: 0, length: ns.length)
    var harness: String? = nil
    var body = text
    if let m = legacyHarnessRegex.firstMatch(in: text, range: full) {
        harness = ns.substring(with: m.range(at: 1)).lowercased()
        body = ns.substring(with: m.range(at: 2))
    }
    let bns = body as NSString
    let bfull = NSRange(location: 0, length: bns.length)
    var code: Int? = nil
    if let m = legacyTrailingHTTPRegex.firstMatch(in: body, range: bfull) {
        code = Int(bns.substring(with: m.range(at: 2)))
    } else if let m = legacyInlineHTTPRegex.firstMatch(in: body, range: bfull) {
        code = Int(bns.substring(with: m.range(at: 1)))
    }
    return (harness, code)
}

private func fastMatchHarnessAndHTTP(_ text: String) -> (harness: String?, code: Int?) {
    let harnesses = ["claude", "codex", "gemini", "opencode", "openclaw", "pi"]
    var harness: String? = nil
    var body = text
    let utf8 = text.utf8
    for h in harnesses {
        let hUtf8 = h.utf8
        if utf8.count > hUtf8.count {
            var idx = utf8.startIndex
            var matched = true
            for tb in hUtf8 {
                var b = utf8[idx]
                if b >= 65 && b <= 90 { b &+= 32 }
                if b != tb { matched = false; break }
                idx = utf8.index(after: idx)
            }
            if matched {
                while idx < utf8.endIndex && (utf8[idx] == 0x20 || utf8[idx] == 0x09) { idx = utf8.index(after: idx) }
                if idx < utf8.endIndex && utf8[idx] == 0x3A {
                    idx = utf8.index(after: idx)
                    while idx < utf8.endIndex && (utf8[idx] == 0x20 || utf8[idx] == 0x09) { idx = utf8.index(after: idx) }
                    harness = h
                    body = String(text[idx...])
                    break
                }
            }
        }
    }
    // Zero-regex scan for HTTP 4xx/5xx status codes
    var code: Int? = nil
    let bu = body.utf8
    var i = bu.startIndex
    while i < bu.endIndex {
        let b = bu[i]
        if (b == 0x34 || b == 0x35) {
            let n1 = bu.index(after: i)
            if n1 < bu.endIndex {
                let d1 = bu[n1]
                let n2 = bu.index(after: n1)
                if d1 >= 0x30 && d1 <= 0x39 && n2 < bu.endIndex {
                    let d2 = bu[n2]
                    if d2 >= 0x30 && d2 <= 0x39 {
                        let after = bu.index(after: n2)
                        let boundaryAfter = after == bu.endIndex || !(bu[after] >= 0x30 && bu[after] <= 0x39)
                        if boundaryAfter {
                            code = Int(b - 0x30) * 100 + Int(d1 - 0x30) * 10 + Int(d2 - 0x30)
                            break
                        }
                    }
                }
            }
        }
        i = bu.index(after: i)
    }
    return (harness, code)
}

// MARK: - Main Entry
@main
struct AppleClientPerfR13Tests {
    static func main() {
        print("=== Pebble Apple Round-13 Performance Verification ===")

        // 1. SSECursorTracker.parseCursor & observe
        do {
            let samples = [
                "ep_2026_12_17:1042",
                "  ep1:999999  ",
                "42",
                " 0 ",
                "bad:notnum",
                ":123",
                "ep:",
                "a:b:123",
                "",
                "   ",
                "ep1:18446744073709551615",
                "ep1:18446744073709551616"
            ]
            for s in samples {
                let a = baselineParseCursor(s)
                let b = SSECursorTracker.parseCursor(s)
                expect(a?.epoch == b?.epoch && a?.seq == b?.seq, "parseCursor mismatch for '\(s)': baseline=\(String(describing: a)) fast=\(String(describing: b))")
            }
            var tracker = SSECursorTracker()
            expect(!tracker.observe(event: "turn_chunk", eventId: "epoch_long_identifier_123456:1", payloadSeq: 1), "first frame should not resync")
            expect(!tracker.observe(event: "turn_chunk", eventId: "epoch_long_identifier_123456:2", payloadSeq: 2), "consecutive frame should not resync")
            expect(tracker.observe(event: "turn_chunk", eventId: "epoch_long_identifier_123456:5", payloadSeq: 5), "gap should trigger resync")
            expect(tracker.observe(event: "turn_chunk", eventId: "epoch_long_identifier_999999:6", payloadSeq: 6), "epoch change should trigger resync")

            let iters = 200_000
            let tBase = benchMs(iterations: iters) { _ = baselineParseCursor("epoch_2026_12_17_prod:1048576") }
            let tFast = benchMs(iterations: iters) { _ = SSECursorTracker.parseCursor("epoch_2026_12_17_prod:1048576") }
            print(String(format: "[1] SSECursorTracker.parseCursor (200k): baseline=%.2fms fast=%.2fms speedup=%.2fx", tBase, tFast, tBase / max(tFast, 0.001)))
        }

        // 2. SSEEventDecoder fastDecodeTaskChunk vs JSONDecoder
        do {
            let decoder = JSONDecoder()
            let payloads = [
                #"{"seq":42,"payload":{"taskId":"task_01JABC","chunk":"Compiling Swift sources...\nDone.\t\"OK\""}}"#,
                #"{"seq":43,"taskId":"task_01JABC","chunk":"plain token chunk without escapes"}"#,
                #"{"seq":44,"payload":{"taskId":"task_01JABC","chunk":""}}"#,
                #"{"seq":45,"payload":{"taskId":null,"chunk":"ignored"}}"#,
                #"{"seq":46,"payload":{"taskId":"task_01JABC","chunk":"unicode \u4e2d\u6587"}}"#
            ].map { Data($0.utf8) }

            for (idx, d) in payloads.enumerated() {
                let base = baselineDecodeTaskChunk(d, decoder: decoder)
                let fast = SSEEventDecoder.decode(event: "task_chunk", rawData: d, decoder: decoder)
                expect(base?.seq == fast?.seq, "task_chunk seq mismatch at \(idx)")
                if let bEv = base?.event, let fEv = fast?.event {
                    switch (bEv, fEv) {
                    case let (.taskChunk(t1, c1), .taskChunk(t2, c2)):
                        expect(t1 == t2 && c1 == c2, "task_chunk content mismatch at \(idx)")
                    case (.ignored, .ignored):
                        break
                    default:
                        expect(false, "task_chunk event kind mismatch at \(idx)")
                    }
                } else {
                    expect(false, "task_chunk nil frame at \(idx)")
                }
            }

            let hotPayload = Data(#"{"seq":98765,"payload":{"taskId":"task_01JXYZ999","chunk":"Running swiftc -O on AppleClientPerfR13Tests.swift\n"}}"#.utf8)
            let iters = 100_000
            let tBase = benchMs(iterations: iters) { _ = baselineDecodeTaskChunk(hotPayload, decoder: decoder) }
            let tFast = benchMs(iterations: iters) { _ = SSEEventDecoder.fastDecodeTaskChunk(from: hotPayload) }
            print(String(format: "[2] SSEEventDecoder task_chunk (100k): baseline=%.2fms fast=%.2fms speedup=%.2fx", tBase, tFast, tBase / max(tFast, 0.001)))
        }

        // 3. MarkdownParser streaming prefix + contiguous paragraph/code slicing
        do {
            var docParts: [String] = []
            for i in 0..<25 {
                docParts.append("## Section \(i)\n\nHere is a multi-line paragraph for section \(i).\nIt spans multiple contiguous lines without needing intermediate Substring arrays.\n\n```swift\nfunc step\(i)(_ x: Int) -> Int {\n    return x * \(i + 1)\n}\n```\n")
            }
            let fullDoc = docParts.joined(separator: "\n")
            let fullBlocks = MarkdownText.parse(fullDoc)
            expect(fullBlocks.count == 75, "expected 75 blocks, got \(fullBlocks.count)")
            let streamPrefix = String(fullDoc.prefix(fullDoc.count - 40))
            _ = MarkdownText.parse(streamPrefix, useCache: false)
            let streamFull = MarkdownText.parse(fullDoc, useCache: false)
            expect(streamFull == fullBlocks, "streaming parse must match full parse")

            let iters = 2_000
            let tFull = benchMs(iterations: iters) { _ = MarkdownText.parse(fullDoc + "\n", useCache: false) }
            let tStream = benchMs(iterations: iters) {
                _ = MarkdownText.parse(streamPrefix, useCache: false)
                _ = MarkdownText.parse(fullDoc, useCache: false)
            }
            print(String(format: "[3] MarkdownParser 75-block doc (2k): uncached=%.2fms streaming_prefix_pair=%.2fms", tFull, tStream))
        }

        // 4. MarkdownMath zero-Array<Character> renderMathAttributed (uncached)
        do {
            let exprs = [
                #"\frac{-b \pm \sqrt{b^2 - 4ac}}{2a}"#,
                #"E = mc^2 + \frac{p^2}{2m} + \sum_{i=1}^{n} \alpha_i x_i"#,
                #"\int_{0}^{\infty} e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}"#,
                #"\alpha + \beta \cdot \gamma \leq \delta"#
            ]
            for expr in exprs {
                let attr = MarkdownText.renderMathAttributed(expr, baseColor: .white, baseSize: 14, displayMode: false, depth: 1)
                let rendered = String(attr.characters)
                expect(!rendered.isEmpty, "renderMathAttributed produced empty output for \(expr)")
                let cached = MarkdownText.renderMathAttributed(expr, baseColor: .white, baseSize: 14, displayMode: false, depth: 0)
                expect(String(cached.characters) == rendered, "renderMathAttributed cached/uncached mismatch for \(expr)")
            }
            let iters = 5_000
            let expr = exprs[1]
            let tFast = benchMs(iterations: iters) { _ = MarkdownText.renderMathAttributed(expr, baseColor: .white, baseSize: 14, displayMode: false, depth: 1) }
            let tCached = benchMs(iterations: iters) { _ = MarkdownText.renderMathAttributed(expr, baseColor: .white, baseSize: 14, displayMode: false, depth: 0) }
            print(String(format: "[4] MarkdownMath.renderMathAttributed (5k): uncached=%.2fms cached=%.2fms", tFast, tCached))
        }

        // 5. ChatHistoryCache.prepareMessagesForCache
        do {
            var msgs: [ChatMessage] = []
            msgs.reserveCapacity(500)
            for i in 0..<500 {
                let id = (i % 37 == 0) ? "local_\(i)" : "msg_\(i)"
                msgs.append(ChatMessage(id: id, role: "assistant", text: "Message \(i)"))
            }
            let base = baselinePrepareMessagesForCache(msgs, limit: 200)
            let fast = prepareMessagesForCache(msgs, limit: 200)
            expect(base == fast, "prepareMessagesForCache parity failed")

            var allDurable: [ChatMessage] = []
            for i in 0..<180 {
                allDurable.append(ChatMessage(id: "m_\(i)", role: "assistant", text: "Durable \(i)"))
            }
            expect(baselinePrepareMessagesForCache(allDurable, limit: 200) == prepareMessagesForCache(allDurable, limit: 200), "all-durable fast path parity failed")

            let iters = 50_000
            let tBase = benchMs(iterations: iters) { _ = baselinePrepareMessagesForCache(msgs, limit: 200) }
            let tFast = benchMs(iterations: iters) { _ = prepareMessagesForCache(msgs, limit: 200) }
            print(String(format: "[5] prepareMessagesForCache 500->200 (50k): baseline=%.2fms fast=%.2fms speedup=%.2fx", tBase, tFast, tBase / max(tFast, 0.001)))
        }

        // 6. MemoryKindConstants.parseTags
        do {
            let cases = [
                "swift, macos, performance ,  apple ",
                "架构，性能，测试,  swift ", // i18n:allow-cjk
                "  ,,,  ,, ",
                "",
                "single-tag"
            ]
            for c in cases {
                expect(baselineParseTags(c) == fastParseTags(c), "parseTags mismatch for '\(c)'")
            }
            let sample = "swift, macos, performance, apple, 架构，性能，缓存, sse, markdown" // i18n:allow-cjk
            let iters = 100_000
            let tBase = benchMs(iterations: iters) { _ = baselineParseTags(sample) }
            let tFast = benchMs(iterations: iters) { _ = fastParseTags(sample) }
            print(String(format: "[6] MemoryKindConstants.parseTags (100k): baseline=%.2fms fast=%.2fms speedup=%.2fx", tBase, tFast, tBase / max(tFast, 0.001)))
        }

        // 7. makeReplyExcerpt capped single-pass scanner on long messages
        do {
            let longMsg = (0..<200).map { "   Line \($0): Here is a detailed log output with trailing spaces   " }.joined(separator: "\n\n")
            let edgeCases = [
                "",
                "   \n\n  ",
                "Hello\nWorld",
                "  First line  \n\n   Second   line  \nThird",
                longMsg
            ]
            for c in edgeCases {
                let b = baselineReplyExcerpt(c, maxChars: 200)
                let f = fastReplyExcerpt(c, maxChars: 200)
                expect(b == f, "replyExcerpt mismatch:\n  base='\(b)'\n  fast='\(f)'")
            }
            let iters = 10_000
            let tBase = benchMs(iterations: iters) { _ = baselineReplyExcerpt(longMsg, maxChars: 200) }
            let tFast = benchMs(iterations: iters) { _ = fastReplyExcerpt(longMsg, maxChars: 200) }
            print(String(format: "[7] makeReplyExcerpt 12KB msg (10k): baseline=%.2fms fast=%.2fms speedup=%.2fx", tBase, tFast, tBase / max(tFast, 0.001)))
        }

        // 8. clampBotTagInput zero-regex
        do {
            let cases = [
                "frontend",
                "very-long-bot-tag-name-exceeding-limit",
                "line1\n\n\tline2\r\nline3",
                "a\tb\nc",
                ""
            ]
            for c in cases {
                expect(baselineClampBotTag(c) == fastClampBotTag(c), "clampBotTagInput mismatch for '\(c)'")
            }
            let sample = "release-bot\n\tproduction-cluster"
            let iters = 100_000
            let tBase = benchMs(iterations: iters) { _ = baselineClampBotTag(sample) }
            let tFast = benchMs(iterations: iters) { _ = fastClampBotTag(sample) }
            print(String(format: "[8] clampBotTagInput (100k): baseline=%.2fms fast=%.2fms speedup=%.2fx", tBase, tFast, tBase / max(tFast, 0.001)))
        }

        // 9. ChatErrorParser zero-regex harness + HTTP status scan
        do {
            let cases = [
                "claude: API Error: 429 rate limit exceeded",
                "codex: HTTP 503 Service Unavailable",
                "gemini: request failed with status code 500",
                "Plain error without prefix or status"
            ]
            for c in cases {
                let b = baselineMatchHarnessAndHTTP(c)
                let f = fastMatchHarnessAndHTTP(c)
                expect(b.harness == f.harness && b.code == f.code, "ChatError regex parity mismatch for '\(c)'")
            }
            let sample = "claude: API Error: 429 rate limit exceeded, please retry after 30s"
            let iters = 100_000
            let tBase = benchMs(iterations: iters) { _ = baselineMatchHarnessAndHTTP(sample) }
            let tFast = benchMs(iterations: iters) { _ = fastMatchHarnessAndHTTP(sample) }
            print(String(format: "[9] ChatErrorParser zero-regex (100k): baseline=%.2fms fast=%.2fms speedup=%.2fx", tBase, tFast, tBase / max(tFast, 0.001)))
        }

        if failures > 0 {
            fputs("FAILED with \(failures) assertion failure(s)\n", stderr)
            exit(1)
        }
        print("ALL ROUND-13 PARITY ASSERTIONS PASSED!")
    }
}
