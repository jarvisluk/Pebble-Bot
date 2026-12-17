import AppKit
import CryptoKit
import Foundation
import SwiftUI

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
let zhStrings: [String: String] = [
    "today": "今天",
    "yesterday": "昨天",
    "codeTag": "[代码]",
    "msgToolCalls": "{count} 次工具调用",
    "toolSummaryReadOne": "读取 1 个文件",
    "toolSummaryRead": "读取 {count} 个文件",
    "toolSummaryEditOne": "编辑 1 个文件",
    "toolSummaryEdit": "编辑 {count} 个文件",
    "toolSummaryRunOne": "运行 1 条命令",
    "toolSummaryRun": "运行 {count} 条命令",
    "toolSummarySearchOne": "搜索 1 次",
    "toolSummarySearch": "搜索 {count} 次",
    "toolSummaryOtherOne": "调用 1 次工具",
    "toolSummaryOther": "调用 {count} 次工具",
    "toolSummaryListSep": "、",
    "mdDetails": "详情",
    "mdImageFallback": "[图片]",
    "mdImageFallbackAlt": "[图片: {alt}]"
]
let enStrings: [String: String] = [
    "today": "Today",
    "yesterday": "Yesterday",
    "codeTag": "[code]",
    "msgToolCalls": "{count} tool {count|call|calls}",
    "toolSummaryReadOne": "read 1 file",
    "toolSummaryRead": "read {count} files",
    "toolSummaryEditOne": "edited 1 file",
    "toolSummaryEdit": "edited {count} files",
    "toolSummaryRunOne": "ran 1 command",
    "toolSummaryRun": "ran {count} commands",
    "toolSummarySearchOne": "searched once",
    "toolSummarySearch": "searched {count} times",
    "toolSummaryOtherOne": "used 1 tool",
    "toolSummaryOther": "used {count} tools",
    "toolSummaryListSep": ", ",
    "mdDetails": "Details",
    "mdImageFallback": "[Image]",
    "mdImageFallbackAlt": "[Image: {alt}]"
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
func fastEpochMs(_ iso: String?) -> Int64? {
    guard let iso, !iso.isEmpty else { return nil }
    return parseFastRFC3339EpochMs(iso) ?? parseISO(iso).map { Int64(($0.timeIntervalSince1970 * 1000.0).rounded()) }
}

// Stubs for MarkdownParser.swift & MarkdownInline.swift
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
enum AppFont {
    static let body: CGFloat = 14
    static let bodyMono: CGFloat = 13
    static let caption: CGFloat = 11
    static let secondary: CGFloat = 13
    enum Role { case hero, title, cardTitle, body, secondary, caption }
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: body, weight: weight, design: design) }
}
enum WorkspaceLinkResolver {
    enum HrefKind { case external, file, unsafe }
    static func classifyHref(_ raw: String, allowMailto: Bool) -> HrefKind {
        let lower = raw.lowercased()
        if lower.hasPrefix("https://") || lower.hasPrefix("http://") || (allowMailto && lower.hasPrefix("mailto:")) { return .external }
        if lower.hasPrefix("javascript:") { return .unsafe }
        return .file
    }
    static func parseLinkTarget(_ raw: String) -> String { raw.trimmingCharacters(in: .whitespacesAndNewlines) }
    static func makeExternalURL(_ raw: String) -> URL? { URL(string: raw) }
    static func makeInternalFileURL(_ raw: String) -> URL? { URL(string: "pebble-file:///\(raw)") }
}
func renderMathAttributed(_ expr: String, baseColor: Color, baseSize: CGFloat) -> AttributedString { AttributedString(expr) }
struct MarkdownText {
    enum TableAlign: Hashable { case left, center, right }
    struct ListItem: Hashable { let marker: String; let task: Bool; let checked: Bool; let indent: Int; let text: String }
    indirect enum Block: Hashable {
        case code(lang: String, body: String)
        case math(String)
        case details(summary: String, isOpen: Bool, body: [Block])
        case heading(level: Int, text: String)
        case rule
        case quote(level: Int, text: String)
        case table(headers: [String], aligns: [TableAlign], rows: [[String]])
        case list(items: [ListItem])
        case footnote(id: String, text: String)
        case image(alt: String, url: String)
        case para(String)
    }
    static func compileRegex(_ pattern: String, options: NSRegularExpression.Options = []) -> NSRegularExpression {
        try! NSRegularExpression(pattern: pattern, options: options)
    }
    static func firstRange(_ rx: NSRegularExpression, in s: String, anchored: Bool = false) -> Range<String.Index>? {
        let nsRange = NSRange(s.startIndex..., in: s)
        let opts: NSRegularExpression.MatchingOptions = anchored ? [.anchored] : []
        guard let m = rx.firstMatch(in: s, options: opts, range: nsRange) else { return nil }
        return Range(m.range, in: s)
    }
    static func hasMatch(_ rx: NSRegularExpression, in s: String) -> Bool { firstRange(rx, in: s) != nil }
}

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
    body() // warmup
    let t0 = DispatchTime.now().uptimeNanoseconds
    for _ in 0..<iterations {
        body()
    }
    let t1 = DispatchTime.now().uptimeNanoseconds
    return Double(t1 - t0) / 1_000_000.0
}

// MARK: - Reference Legacy Baselines (Pre-R10)
private func legacyAnnexBNALURanges(_ data: Data) -> [Range<Data.Index>] {
    var out: [Range<Data.Index>] = []
    let base = data.startIndex
    data.withUnsafeBytes { raw in
        guard let ptr = raw.bindMemory(to: UInt8.self).baseAddress else { return }
        let n = raw.count
        var i = 0
        var naluStart = -1
        while i < n {
            var scLen = 0
            if i + 3 < n && ptr[i] == 0 && ptr[i + 1] == 0 && ptr[i + 2] == 0 && ptr[i + 3] == 1 { scLen = 4 }
            else if i + 2 < n && ptr[i] == 0 && ptr[i + 1] == 0 && ptr[i + 2] == 1 { scLen = 3 }
            if scLen > 0 {
                if naluStart >= 0 && i > naluStart { out.append((base + naluStart)..<(base + i)) }
                i += scLen
                naluStart = i
            } else {
                i += 1
            }
        }
        if naluStart >= 0 && n > naluStart { out.append((base + naluStart)..<(base + n)) }
    }
    return out
}

// Mirror of optimized production parseAnnexBNALURanges in H264StreamView.swift
private func fastAnnexBNALURanges(_ data: Data) -> [Range<Data.Index>] {
    var out: [Range<Data.Index>] = []
    let base = data.startIndex
    data.withUnsafeBytes { raw in
        guard let ptr = raw.bindMemory(to: UInt8.self).baseAddress else { return }
        let n = raw.count
        guard n >= 3 else { return }
        var searchFrom = 2
        var scanFloor = 0
        var naluStart = -1
        while searchFrom < n {
            guard let hit = memchr(ptr + searchFrom, 0x01, n - searchFrom) else { break }
            let pos = ptr.distance(to: UnsafePointer(hit.assumingMemoryBound(to: UInt8.self)))
            if pos >= scanFloor &+ 2 && ptr[pos &- 1] == 0 && ptr[pos &- 2] == 0 {
                let scStart = (pos >= scanFloor &+ 3 && ptr[pos &- 3] == 0) ? (pos &- 3) : (pos &- 2)
                if naluStart >= 0 && scStart > naluStart {
                    out.append((base &+ naluStart)..<(base &+ scStart))
                }
                let nextStart = pos &+ 1
                naluStart = nextStart
                scanFloor = nextStart
                searchFrom = nextStart &+ 2
            } else {
                searchFrom = pos &+ 1
            }
        }
        if naluStart >= 0 && n > naluStart {
            out.append((base &+ naluStart)..<(base &+ n))
        }
    }
    return out
}

private func legacySSEByteScanNewlines(_ chunk: Data) -> Int {
    var lines = 0
    chunk.withUnsafeBytes { rawBuf in
        guard let base = rawBuf.bindMemory(to: UInt8.self).baseAddress else { return }
        let count = rawBuf.count
        var start = 0
        while start < count {
            var nl = start
            while nl < count && base[nl] != 0x0A { nl &+= 1 }
            if nl < count {
                lines &+= 1
                start = nl &+ 1
            } else {
                break
            }
        }
    }
    return lines
}

private func legacyPlainPreviewUncached(_ s: String) -> String {
    guard !s.isEmpty else { return "" }
    var out = ""
    out.reserveCapacity(min(s.utf8.count, 512))
    var pendingSpace = false
    let end = s.endIndex
    var i = s.startIndex
    while i < end {
        let ch = s[i]
        for sc in ch.unicodeScalars {
            switch sc.value {
            case 0x23, 0x3E, 0x2A, 0x60, 0x5F, 0x5B, 0x5D: continue
            default: break
            }
            if sc.properties.isWhitespace {
                if !out.isEmpty { pendingSpace = true }
                continue
            }
            if pendingSpace {
                out.append(" ")
                pendingSpace = false
            }
            out.unicodeScalars.append(sc)
        }
        i = s.index(after: i)
    }
    return out
}

private func legacyCountToolCalls(_ tools: [String]?) -> Int {
    guard let tools, !tools.isEmpty else { return 0 }
    var total = 0
    for item in tools {
        if let idx = item.lastIndex(of: "\u{00d7}"),
           let n = Int(item[item.index(after: idx)...].trimmingCharacters(in: .whitespaces)),
           n > 0 {
            total += n
        } else {
            total += 1
        }
    }
    return total
}

private func legacyFormatClockTime(_ iso: String?) -> String {
    guard let d = parseISO(iso) else { return "" }
    let sec = Int64(floor(d.timeIntervalSince1970))
    let tz = TimeZone.current.secondsFromGMT(for: d)
    let localSec = sec + Int64(tz)
    let secOfDay = ((localSec % 86_400) + 86_400) % 86_400
    let h = Int(secOfDay / 3600)
    let m = Int((secOfDay % 3600) / 60)
    return String(format: "%02d:%02d", h, m)
}

private func legacySHA256Hex(_ data: Data) -> String {
    SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
}

@main
enum AppleClientPerfR10Main {
    static func main() {
// MARK: - 1. fastTrimWhitespace
do {
    let cases = [
        "",
        "   \t\r\n  ",
        "hello world",
        "  hello world  ",
        "\n\t  leading and trailing \r\n ",
        "你好世界",
        "  你好世界  ",
        "\u{3000}全角空格\u{00A0}",
        "🚀 pebble performance 🎯",
        "  🚀 pebble  "
    ]
    for c in cases {
        checkEqual(fastTrimWhitespace(c), c.trimmingCharacters(in: .whitespacesAndNewlines), "fastTrimWhitespace parity for '\(c)'")
    }

    let bigClean = String(repeating: "Streaming assistant response token with 中文内容 and code snippets. ", count: 250) + "end"
    let bigDirty = "   \n\t" + bigClean + "\n  "
    var sink = 0
    let legacyCleanMs = measureMs(2000) {
        sink &+= bigClean.trimmingCharacters(in: .whitespacesAndNewlines).utf8.count
    }
    let fastCleanMs = measureMs(2000) {
        sink &+= fastTrimWhitespace(bigClean).utf8.count
    }
    let legacyDirtyMs = measureMs(2000) {
        sink &+= bigDirty.trimmingCharacters(in: .whitespacesAndNewlines).utf8.count
    }
    let fastDirtyMs = measureMs(2000) {
        sink &+= fastTrimWhitespace(bigDirty).utf8.count
    }
    print(String(format: "[R10 Bench 1a] fastTrimWhitespace (16KB clean x2000): legacy=%.2fms fast=%.2fms speedup=%.1fx", legacyCleanMs, fastCleanMs, legacyCleanMs / max(fastCleanMs, 0.001)))
    print(String(format: "[R10 Bench 1b] fastTrimWhitespace (16KB dirty x2000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legacyDirtyMs, fastDirtyMs, legacyDirtyMs / max(fastDirtyMs, 0.001), sink))
}

// MARK: - 2. SIMD memchr Annex-B NALU Scanner
do {
    let edgeCases: [Data] = [
        Data(),
        Data([0, 0]),
        Data([0, 0, 1]),
        Data([0, 0, 0, 1]),
        Data([0, 0, 1, 0x67, 0x42, 0x00, 0x00, 0x01, 0x68, 0xCE]),
        Data([0, 0, 0, 1, 0x67, 0x42, 0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x00, 0x00, 0x01, 0x65, 0x88]),
        Data([0, 0, 0, 0, 1, 0x65, 0xAA, 0x00, 0x00, 0x01, 0x00, 0x01, 0xBB]),
        Data([0xFF, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x00, 0x00, 0x01, 0x41, 0x00, 0x00, 0x00, 0x01]),
        Data([0, 0, 0, 1, 0, 0, 0, 1, 0x65, 0x01])
    ]
    for (idx, sample) in edgeCases.enumerated() {
        checkEqual(fastAnnexBNALURanges(sample), legacyAnnexBNALURanges(sample), "Annex-B parity edge case #\(idx)")
        if sample.count > 2 {
            let sliced = sample.dropFirst(1)
            checkEqual(fastAnnexBNALURanges(sliced), legacyAnnexBNALURanges(sliced), "Annex-B parity sliced #\(idx)")
        }
    }

    // Build realistic 256KB H.264 IDR keyframe: SPS + PPS + 4 slices
    var frame = Data()
    frame.reserveCapacity(262_144)
    frame.append(contentsOf: [0, 0, 0, 1, 0x67, 0x64, 0x00, 0x28, 0xAC, 0xD9])
    frame.append(contentsOf: [0, 0, 0, 1, 0x68, 0xEB, 0xE3, 0xCB])
    for s in 0..<4 {
        frame.append(contentsOf: [0, 0, 0, 1, 0x65])
        var payload = [UInt8](repeating: 0, count: 64_000)
        for i in 0..<payload.count {
            let v = UInt8((i &* 31 &+ s &* 17) & 0xFF)
            payload[i] = v == 0 ? 0x03 : v // emulation-prevention-safe payload
        }
        frame.append(contentsOf: payload)
    }
    checkEqual(fastAnnexBNALURanges(frame), legacyAnnexBNALURanges(frame), "Annex-B 256KB frame parity")

    var sink = 0
    let legacyMs = measureMs(200) {
        sink &+= legacyAnnexBNALURanges(frame).count
    }
    let fastMs = measureMs(200) {
        sink &+= fastAnnexBNALURanges(frame).count
    }
    let speedup = legacyMs / max(fastMs, 0.001)
    print(String(format: "[R10 Bench 2] parseAnnexBNALURanges (256KB x200): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legacyMs, fastMs, speedup, sink))
}

// MARK: - 3. SIMD memchr SSEFrameParser.feed
do {
    var streamBytes = Data()
    let bigPayload = String(repeating: "token_delta_payload_with_json_fields_", count: 60)
    for i in 0..<40 {
        let frame = "id: \(i + 1)\nevent: turn_chunk\ndata: {\"seq\":\(i + 1),\"payload\":{\"botId\":\"b1\",\"chunk\":\"\(bigPayload)\"}}\n\n"
        streamBytes.append(Data(frame.utf8))
    }
    // Verify split-chunk correctness
    var parser = SSEFrameParser()
    var frames: [(String, String, Int)] = []
    let splitPoint = streamBytes.count / 3
    parser.feed(streamBytes[..<splitPoint]) { ev, id, data, hasData in
        if hasData { frames.append((ev, id, data.count)) }
    }
    parser.feed(streamBytes[splitPoint...]) { ev, id, data, hasData in
        if hasData { frames.append((ev, id, data.count)) }
    }
    checkEqual(frames.count, 40, "SSEFrameParser split-chunk frame count")
    checkEqual(frames.first?.0, "turn_chunk", "SSEFrameParser first event name")
    checkEqual(frames.last?.1, "40", "SSEFrameParser last event id")

    var sink = 0
    let legacyMs = measureMs(200) {
        sink &+= legacySSEByteScanNewlines(streamBytes)
    }
    let fastMs = measureMs(200) {
        var p = SSEFrameParser()
        p.feed(streamBytes) { _, _, data, hasData in
            if hasData { sink &+= data.count }
        }
    }
    let speedup = legacyMs / max(fastMs, 0.001)
    print(String(format: "[R10 Bench 3] SSEFrameParser.feed (~92KB x200): legacyScanOnly=%.2fms fastFullParse=%.2fms ratio=%.2fx (sink=%d)", legacyMs, fastMs, speedup, sink))
}

// MARK: - 4. MarkdownText.buildInlineAttributed (Zero-Copy InlineCacheKey + Unclosed '[')
do {
    let palette = Palette()
    let sample = "Check **bold**, *italic*, `inline_code`, [docs](https://example.com/docs), and array[0] + array[1] in 中文段落."
    let a1 = MarkdownText.buildInlineAttributed(sample, palette: palette, baseColor: palette.text, mathBaseSize: 14, colorTag: 1, useCache: true)
    check(MarkdownText.hasCachedInline(sample, palette: palette, colorTag: 1, mathBaseSize: 14), "inlineCache hit after build")
    let a2 = MarkdownText.buildInlineAttributed(sample, palette: palette, baseColor: palette.text, mathBaseSize: 14, colorTag: 1, useCache: true)
    checkEqual(String(a1.characters), String(a2.characters), "cached inline attributed text parity")

    // Unclosed '[' worst case (previously O(N^2))
    let unclosedBrackets = String(repeating: "[item ", count: 300) + "done"
    let bAttr = MarkdownText.buildInlineAttributed(unclosedBrackets, palette: palette, baseColor: palette.text, mathBaseSize: 14, colorTag: 1, useCache: false)
    checkEqual(String(bAttr.characters), unclosedBrackets, "unclosed brackets exact text preservation")

    let longPara = String(repeating: "Here is a **formatted** paragraph with `code()` and 中文说明 text for scroll cache benchmarking. ", count: 40)
    _ = MarkdownText.buildInlineAttributed(longPara, palette: palette, baseColor: palette.text, mathBaseSize: 14, colorTag: 1, useCache: true)

    let legacyCache = NSCache<NSString, NSString>()
    legacyCache.setObject("ok" as NSString, forKey: "\(L.lang)|\(palette.dark ? 1 : 0)|14|1|\(longPara)" as NSString)

    var sink = 0
    let legacyLookupMs = measureMs(5000) {
        let k = "\(L.lang)|\(palette.dark ? 1 : 0)|14|1|\(longPara)" as NSString
        if legacyCache.object(forKey: k) != nil { sink &+= 1 }
    }
    let fastLookupMs = measureMs(5000) {
        let res = MarkdownText.buildInlineAttributed(longPara, palette: palette, baseColor: palette.text, mathBaseSize: 14, colorTag: 1, useCache: true)
        if res.startIndex != res.endIndex { sink &+= 1 }
    }
    let speedup = legacyLookupMs / max(fastLookupMs, 0.001)
    print(String(format: "[R10 Bench 4] InlineCacheKey lookup (3.7KB x5000): legacyInterpolatedKey=%.2fms fastZeroCopyLookup=%.2fms speedup=%.1fx (sink=%d)", legacyLookupMs, fastLookupMs, speedup, sink))
}

// MARK: - 5. plainPreviewUncached & plainPreview
do {
    let previewCases = [
        "Hello **world** `code` _italic_",
        "  ### Heading\n> Quote   with\tspaces  ",
        "中文\u{3000}测试\u{00A0}空格 和 emoji 🚀✨",
        "Before ```swift\nlet x = 1\n``` after",
        "See [Pebble Docs](https://example.com) now"
    ]
    for s in previewCases where !s.contains("```") && !s.contains("](") {
        checkEqual(plainPreviewUncached(s), legacyPlainPreviewUncached(s), "plainPreviewUncached parity for '\(s)'")
    }
    check(plainPreviewUncached("Before ```swift\nlet x = 1\n``` after").contains("after"), "plainPreview fenced code")
    checkEqual(plainPreviewUncached("See [Pebble Docs](https://example.com) now"), "See Pebble Docs now", "plainPreview link")

    let bigPreview = String(repeating: "### Summary **result** with `metrics` and 中文日志输出\n> details here   \n", count: 60)
    checkEqual(plainPreviewUncached(bigPreview), legacyPlainPreviewUncached(bigPreview), "plainPreviewUncached 4KB parity")

    var sink = 0
    let legacyMs = measureMs(500) {
        sink &+= legacyPlainPreviewUncached(bigPreview).utf8.count
    }
    let fastMs = measureMs(500) {
        sink &+= plainPreviewUncached(bigPreview).utf8.count
    }
    let speedup = legacyMs / max(fastMs, 0.001)
    print(String(format: "[R10 Bench 5] plainPreviewUncached (4KB x500): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legacyMs, fastMs, speedup, sink))
}

// MARK: - 6. formatClockTime Caching
do {
    let iso = "2026-12-18T08:30:45.123Z"
    let first = formatClockTime(iso)
    check(!first.isEmpty, "formatClockTime non-empty")
    checkEqual(formatClockTime(iso), first, "formatClockTime stable on cache hit")
    checkEqual(formatClockTime(""), "", "formatClockTime empty")
    checkEqual(formatClockTime(nil), "", "formatClockTime nil")

    var sink = 0
    let legacyMs = measureMs(10_000) {
        sink &+= legacyFormatClockTime(iso).utf8.count
    }
    let fastMs = measureMs(10_000) {
        sink &+= formatClockTime(iso).utf8.count
    }
    let speedup = legacyMs / max(fastMs, 0.001)
    print(String(format: "[R10 Bench 6] formatClockTime (x10000): legacy=%.2fms fastCached=%.2fms speedup=%.1fx (sink=%d)", legacyMs, fastMs, speedup, sink))
}

// MARK: - 7. countToolCalls, formatToolSummary, buildLiveTimeline, sha256Hex(Data)
do {
    let tools = ["read_file \u{00d7}12", "edit_file \u{00d7}4", "run_command \u{00d7}3", "grep_search \u{00d7}7", "custom_tool"]
    checkEqual(countToolCalls(tools), legacyCountToolCalls(tools), "countToolCalls parity")
    checkEqual(countToolCalls(tools), 27, "countToolCalls exact sum")
    let summary = formatToolSummary(tools) { k, vars in L.t(k, vars) }
    check(!summary.isEmpty, "formatToolSummary non-empty")

    let steps = (1...20).map { i in LiveTurnStep(seq: i, kind: "tool", tool: i % 2 == 0 ? "read_file" : "grep_search", createdAt: Int64(1_700_000_000_000 + i * 100), order: Int64(i)) }
    let segs = [LiveTurnSegment(seq: 1, kind: "thought", text: "Analyzing hot paths", createdAt: 1_700_000_000_050, order: 1)]
    let live = LiveTurn(turnId: "t1", sessionId: "s1", turn: 1, startedAt: 1_700_000_000_000, steps: steps, tools: nil, toolCount: 20, lastTool: "read_file", text: nil, segmentSeq: 2, interimKind: "prose", interimText: "Streaming live response with **markdown**", interimOrder: 25, segments: segs, plan: nil)
    let timeline = buildLiveTimeline(for: live)
    checkEqual(timeline.count, 3, "buildLiveTimeline item count (thought + toolBurst + prose)")

    var sink = 0
    let legacyToolMs = measureMs(20_000) {
        sink &+= legacyCountToolCalls(tools)
    }
    let fastToolMs = measureMs(20_000) {
        sink &+= countToolCalls(tools)
    }
    print(String(format: "[R10 Bench 7a] countToolCalls (5 items x20000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legacyToolMs, fastToolMs, legacyToolMs / max(fastToolMs, 0.001), sink))

    let blob = Data((0..<65_536).map { UInt8($0 & 0xFF) })
    checkEqual(sha256Hex(blob), legacySHA256Hex(blob), "sha256Hex(Data) parity")
    let legacyShaMs = measureMs(200) {
        sink &+= legacySHA256Hex(blob).utf8.count
    }
    let fastShaMs = measureMs(200) {
        sink &+= sha256Hex(blob).utf8.count
    }
    print(String(format: "[R10 Bench 7b] sha256Hex(Data 64KB x200): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legacyShaMs, fastShaMs, legacyShaMs / max(fastShaMs, 0.001), sink))
}

print("AppleClientPerfR10Tests: \(passedAssertions) passed, \(failedAssertions) failed")
if failedAssertions > 0 {
    exit(1)
}
    }
}
