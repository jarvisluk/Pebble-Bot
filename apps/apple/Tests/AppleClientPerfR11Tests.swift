import Accelerate
import AppKit
import CryptoKit
import Foundation
import SwiftUI

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR11Tests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Markdown/MarkdownParser.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     apps/apple/Pebble/Chat/ChatSearchLogic.swift \
//     apps/apple/Pebble/BotListLayout.swift \
//     -o /tmp/apple_perf_r11_tests && /tmp/apple_perf_r11_tests

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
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
enum MarkdownHrefKind: Equatable { case external; case file; case unsafe }
enum WorkspaceLinkResolver {
    private static let httpPrefixBytes: [UInt8] = [104, 116, 116, 112, 58, 47, 47]
    private static let httpsPrefixBytes: [UInt8] = [104, 116, 116, 112, 115, 58, 47, 47]
    private static let mailtoPrefixBytes: [UInt8] = [109, 97, 105, 108, 116, 111, 58]
    private static let filePrefixBytes: [UInt8] = [102, 105, 108, 101, 58, 47, 47]
    private static func hasASCIIPrefixCI(_ s: String, _ lowerBytes: [UInt8]) -> Bool {
        let utf8 = s.utf8
        guard utf8.count >= lowerBytes.count else { return false }
        var idx = utf8.startIndex
        for target in lowerBytes {
            var b = utf8[idx]
            if b >= 65 && b <= 90 { b &+= 32 }
            if b != target { return false }
            idx = utf8.index(after: idx)
        }
        return true
    }
    private static func fastTrim(_ s: String) -> String {
        let u = s.utf8
        guard let first = u.first, let last = u.last else { return s }
        if first > 0x20 && first < 0x7F && last > 0x20 && last < 0x7F { return s }
        return s.trimmingCharacters(in: .whitespacesAndNewlines)
    }
    static func classifyHref(_ rawUrl: String, allowMailto: Bool = true) -> MarkdownHrefKind {
        let trimmed = fastTrim(rawUrl)
        guard !trimmed.isEmpty else { return .unsafe }
        if hasASCIIPrefixCI(trimmed, httpPrefixBytes) || hasASCIIPrefixCI(trimmed, httpsPrefixBytes) { return .external }
        if allowMailto && hasASCIIPrefixCI(trimmed, mailtoPrefixBytes) { return .external }
        if hasASCIIPrefixCI(trimmed, filePrefixBytes) { return .file }
        let utf8 = trimmed.utf8
        let first = utf8[utf8.startIndex]
        if first == 0x23 { return .unsafe }
        if first == 0x2F, utf8.count >= 2, utf8[utf8.index(after: utf8.startIndex)] == 0x2F { return .unsafe }
        var seenDelim = false
        var colonBeforeDelim = false
        for b in utf8 {
            if b < 0x20 { return .unsafe }
            if !seenDelim {
                if b == 0x2F || b == 0x3F || b == 0x23 { seenDelim = true }
                else if b == 0x3A { colonBeforeDelim = true }
            }
        }
        return colonBeforeDelim ? .unsafe : .file
    }
    static func normalizeSlashes(_ p: String) -> String {
        func needsNorm(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
            var prevSlash = false
            for i in 0..<buf.count {
                let b = buf[i]
                if b == 0x5C { return true }
                if b == 0x2F {
                    if prevSlash { return true }
                    prevSlash = true
                } else {
                    prevSlash = false
                }
            }
            return false
        }
        let dirty = p.utf8.withContiguousStorageIfAvailable(needsNorm) ?? Array(p.utf8).withUnsafeBufferPointer(needsNorm)
        guard dirty else { return p }
        var out: [UInt8] = []
        out.reserveCapacity(p.utf8.count)
        var prevSlash = false
        for raw in p.utf8 {
            let b = (raw == 0x5C) ? 0x2F : raw
            if b == 0x2F {
                if !prevSlash { out.append(b) }
                prevSlash = true
            } else {
                out.append(b)
                prevSlash = false
            }
        }
        return String(decoding: out, as: UTF8.self)
    }
}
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
}

// MARK: - Test harness
private var passedAssertions = 0
private var failedAssertions = 0

private func check(_ cond: Bool, _ msg: String) {
    if cond {
        passedAssertions += 1
    } else {
        failedAssertions += 1
        fputs("FAIL: \(msg)\n", stderr)
    }
}

private func checkEqual<T: Equatable>(_ a: T, _ b: T, _ msg: String) {
    if a == b {
        passedAssertions += 1
    } else {
        failedAssertions += 1
        fputs("FAIL: \(msg)\n  actual:   \(a)\n  expected: \(b)\n", stderr)
    }
}

private func measureMs(_ iterations: Int, _ body: () -> Void) -> Double {
    body() // warmup
    let t0 = DispatchTime.now().uptimeNanoseconds
    for _ in 0..<iterations { body() }
    let t1 = DispatchTime.now().uptimeNanoseconds
    return Double(t1 - t0) / 1_000_000.0
}

// MARK: - Legacy Reference Implementations (Pre-R11)

// 1. Legacy byte-by-byte PCM Int16LE -> Float32 deinterleave
private func legacyDeinterleavePCMInt16LEToFloat32(
    src: UnsafeRawPointer,
    channels: Int,
    frames: Int,
    dst: UnsafePointer<UnsafeMutablePointer<Float>>
) {
    let bytes = src.assumingMemoryBound(to: UInt8.self)
    let scale: Float = 1.0 / 32768.0
    for f in 0..<frames {
        let base = f * channels * 2
        for c in 0..<channels {
            let lo = UInt16(bytes[base + c * 2])
            let hi = UInt16(bytes[base + c * 2 + 1]) << 8
            let sample = Int16(bitPattern: lo | hi)
            dst[c][f] = Float(sample) * scale
        }
    }
}

// Production R11 vDSP implementation (mirrors H264StreamView.swift)
private func fastDeinterleavePCMInt16LEToFloat32(
    src: UnsafeRawPointer,
    byteCount: Int,
    channels: Int,
    frames: Int,
    dst: UnsafePointer<UnsafeMutablePointer<Float>>
) {
    guard frames > 0, channels > 0, byteCount >= frames * channels * 2 else { return }
    var scale: Float = 1.0 / 32768.0
    let count = vDSP_Length(frames)
    let stride = vDSP_Stride(channels)
    if Int(bitPattern: src) & 1 == 0 {
        let samples = src.assumingMemoryBound(to: Int16.self)
        for c in 0..<channels {
            let out = dst[c]
            vDSP_vflt16(samples.advanced(by: c), stride, out, 1, count)
            vDSP_vsmul(out, 1, &scale, out, 1, count)
        }
        return
    }
    for f in 0..<frames {
        let base = f * channels * 2
        for c in 0..<channels {
            let sample = src.loadUnaligned(fromByteOffset: base + c * 2, as: Int16.self)
            dst[c][f] = Float(Int16(littleEndian: sample)) * scale
        }
    }
}

// 2. Legacy fastSplitLines & parseUnifiedDiffLines
private func legacySplitLines(_ s: String) -> [Substring] {
    s.split(separator: "\n", omittingEmptySubsequences: false)
}

private func legacyParseUnifiedDiffLines(_ patch: String) -> [ParsedDiffLine] {
    guard !patch.isEmpty else { return [] }
    let rawLines = patch.components(separatedBy: "\n")
    var out: [ParsedDiffLine] = []
    out.reserveCapacity(rawLines.count)
    for (idx, line) in rawLines.enumerated() {
        let kind: UnifiedDiffLineKind
        if line.hasPrefix("@@") {
            kind = .hunk
        } else if line.hasPrefix("+") && !line.hasPrefix("+++") {
            kind = .addition
        } else if line.hasPrefix("-") && !line.hasPrefix("---") {
            kind = .deletion
        } else {
            kind = .context
        }
        out.append(ParsedDiffLine(id: idx, text: line, kind: kind))
    }
    return out
}

// 3. Legacy out-of-order seq upsert (linear scan + sort)
private func legacyUpsertSortedBySeq<T, S: Comparable>(_ list: inout [T], item: T, seq: (T) -> S, replaceExisting: Bool) -> Bool {
    let target = seq(item)
    if let last = list.last, target > seq(last) {
        list.append(item)
        return true
    } else if let idx = list.firstIndex(where: { seq($0) == target }) {
        if replaceExisting {
            list[idx] = item
            return true
        }
        return false
    } else {
        list.append(item)
        if list.count > 1 {
            list.sort { seq($0) < seq($1) }
        }
        return true
    }
}

// 4. Legacy <details>/<summary> regex helpers
private let legacyRxDetailsOpen = try! NSRegularExpression(pattern: #"<details(\s[^>]*)?>"#, options: [.caseInsensitive])
private let legacyRxDetailsClose = try! NSRegularExpression(pattern: #"</details>"#, options: [.caseInsensitive])
private let legacyRxSummary = try! NSRegularExpression(pattern: #"<summary[^>]*>([\s\S]*?)</summary>"#, options: [.caseInsensitive])

private func legacyMatchDetailsBlock(_ line: String) -> Bool {
    let r = NSRange(line.startIndex..., in: line)
    return legacyRxDetailsOpen.firstMatch(in: line, options: [.anchored], range: r) != nil
        || legacyRxDetailsClose.firstMatch(in: line, range: r) != nil
        || legacyRxSummary.firstMatch(in: line, range: r) != nil
}

// 6. Legacy WorkspaceLinkResolver helpers
private func legacyClassifyHref(_ rawUrl: String, allowMailto: Bool = true) -> MarkdownHrefKind {
    let trimmed = rawUrl.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return .unsafe }
    let lower = trimmed.lowercased()
    if lower.hasPrefix("http://") || lower.hasPrefix("https://") { return .external }
    if allowMailto && lower.hasPrefix("mailto:") { return .external }
    if lower.hasPrefix("file://") { return .file }
    if trimmed.hasPrefix("#") || trimmed.hasPrefix("//") { return .unsafe }
    for b in trimmed.utf8 { if b < 0x20 { return .unsafe } }
    if let colon = trimmed.firstIndex(of: ":") {
        let delim = trimmed.firstIndex(where: { $0 == "/" || $0 == "?" || $0 == "#" })
        if delim == nil || colon < delim! { return .unsafe }
    }
    return .file
}

private func legacyNormalizeSlashes(_ p: String) -> String {
    var s = p.replacingOccurrences(of: "\\", with: "/")
    while s.contains("//") { s = s.replacingOccurrences(of: "//", with: "/") }
    return s
}

// 7. Legacy ChatSearchLogic.highlightSegments
private func legacyHighlightSegments(_ text: String, query: String) -> [(text: String, hit: Bool)] {
    let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !q.isEmpty, !text.isEmpty else { return [(text, false)] }
    var out: [(text: String, hit: Bool)] = []
    var cursor = text.startIndex
    while cursor < text.endIndex, let r = text.range(of: q, options: [.caseInsensitive], range: cursor..<text.endIndex) {
        if r.lowerBound > cursor { out.append((String(text[cursor..<r.lowerBound]), false)) }
        out.append((String(text[r]), true))
        cursor = r.upperBound
    }
    if cursor < text.endIndex { out.append((String(text[cursor...]), false)) }
    return out.isEmpty ? [(text, false)] : out
}

// 8. Legacy BotListLayoutState.resolve (comparator dict lookup)
private func legacySortRecentBots(_ items: [ResolvedBotItem], pinnedSet: Set<String>, lastTimestamps: [String: String]) -> [ResolvedBotItem] {
    items
        .filter { !pinnedSet.contains($0.id) }
        .sorted { a, b in
            let ta = lastTimestamps[a.id] ?? ""
            let tb = lastTimestamps[b.id] ?? ""
            if ta != tb { return ta > tb }
            return a.rawIndex < b.rawIndex
        }
}

// 9. Legacy ChatErrorCard regex parser vs R11 UTF-8 scanner + cache
private struct R11ParsedError: Equatable {
    let headline: String
    let detail: String?
}
private let legacyEnExecRx = try! NSRegularExpression(pattern: #"^Execution failed:\s*"#, options: [.caseInsensitive])
private let legacyZhExecRx = try! NSRegularExpression(pattern: #"^\u{6267}\u{884C}\u{5931}\u{8D25}[\u{FF1A}:]\s*"#)
private let legacyCollapseWSRx = try! NSRegularExpression(pattern: #"\s+"#)

private func legacyParseChatError(_ raw: String) -> R11ParsedError {
    var trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    let r1 = NSRange(trimmed.startIndex..., in: trimmed)
    if let m = legacyEnExecRx.firstMatch(in: trimmed, range: r1), let sr = Range(m.range, in: trimmed) {
        trimmed.removeSubrange(sr)
    } else if let m = legacyZhExecRx.firstMatch(in: trimmed, range: r1), let sr = Range(m.range, in: trimmed) {
        trimmed.removeSubrange(sr)
    }
    let lines = trimmed.components(separatedBy: .newlines).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    let first = lines.first ?? ""
    let rest = lines.dropFirst().joined(separator: "\n")
    let hl = legacyCollapseWSRx.stringByReplacingMatches(in: first, range: NSRange(first.startIndex..., in: first), withTemplate: " ")
    return R11ParsedError(headline: hl, detail: rest.isEmpty ? nil : rest)
}

private final class R11ParsedErrorBox: NSObject {
    let value: R11ParsedError
    init(_ value: R11ParsedError) { self.value = value }
}
private let r11ErrorCache: NSCache<NSString, R11ParsedErrorBox> = {
    let c = NSCache<NSString, R11ParsedErrorBox>()
    c.countLimit = 512
    return c
}()

private func fastParseChatErrorUncached(_ raw: String) -> R11ParsedError {
    var s = fastTrimWhitespace(raw)
    let u = s.utf8
    // Strip "Execution failed:" (case-insensitive)
    let prefix: [UInt8] = [0x65, 0x78, 0x65, 0x63, 0x75, 0x74, 0x69, 0x6F, 0x6E, 0x20, 0x66, 0x61, 0x69, 0x6C, 0x65, 0x64, 0x3A]
    if u.count >= prefix.count {
        var idx = u.startIndex
        var ok = true
        for p in prefix {
            var b = u[idx]
            if b >= 65 && b <= 90 { b &+= 32 }
            if b != p { ok = false; break }
            idx = u.index(after: idx)
        }
        if ok {
            while idx < u.endIndex && (u[idx] == 0x20 || u[idx] == 0x09) { idx = u.index(after: idx) }
            s = String(s[idx...])
        }
    }
    var firstLine = ""
    var detailParts: [Substring] = []
    for line in fastSplitLines(s) {
        let t = fastTrimWhitespace(String(line))
        if t.isEmpty { continue }
        if firstLine.isEmpty { firstLine = t } else { detailParts.append(Substring(t)) }
    }
    // Collapse internal ASCII whitespace in firstLine
    var outBytes: [UInt8] = []
    outBytes.reserveCapacity(firstLine.utf8.count)
    var inWS = false
    for b in firstLine.utf8 {
        if b == 0x20 || b == 0x09 || b == 0x0D {
            if !inWS { outBytes.append(0x20); inWS = true }
        } else {
            outBytes.append(b); inWS = false
        }
    }
    let hl = String(decoding: outBytes, as: UTF8.self)
    let detail = detailParts.isEmpty ? nil : detailParts.joined(separator: "\n")
    return R11ParsedError(headline: hl, detail: detail)
}

private func fastParseChatError(_ raw: String) -> R11ParsedError {
    if raw.utf8.count <= 8192 {
        let key = raw as NSString
        if let hit = r11ErrorCache.object(forKey: key) { return hit.value }
        let parsed = fastParseChatErrorUncached(raw)
        r11ErrorCache.setObject(R11ParsedErrorBox(parsed), forKey: key)
        return parsed
    }
    return fastParseChatErrorUncached(raw)
}

// 10. Legacy vs R11 inline image token removal
private let legacyImageTokenRx = try! NSRegularExpression(pattern: "\\[(?:Image|\\u56fe\\u7247)\\s*#(\\d+)\\]", options: [.caseInsensitive])

private func legacyRemoveImageToken(_ draft: String, removedIndex: Int) -> String {
    guard !draft.isEmpty, removedIndex > 0 else { return draft }
    let ns = draft as NSString
    let matches = legacyImageTokenRx.matches(in: draft, range: NSRange(location: 0, length: ns.length))
    guard !matches.isEmpty else { return draft }
    var out = ""
    var cursor = 0
    for m in matches {
        if m.range.location > cursor { out += ns.substring(with: NSRange(location: cursor, length: m.range.location - cursor)) }
        let numStr = ns.substring(with: m.range(at: 1))
        if let num = Int(numStr) {
            if num == removedIndex {} else if num > removedIndex { out += "[Image #\(num - 1)]" } else { out += ns.substring(with: m.range) }
        } else { out += ns.substring(with: m.range) }
        cursor = m.range.location + m.range.length
    }
    if cursor < ns.length { out += ns.substring(from: cursor) }
    while out.contains("  ") { out = out.replacingOccurrences(of: "  ", with: " ") }
    return out.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "" : out
}

private func fastRemoveImageToken(_ draft: String, removedIndex: Int) -> String {
    guard !draft.isEmpty, removedIndex > 0, draft.utf8.contains(0x5B) else { return draft }
    func scan(_ buf: UnsafeBufferPointer<UInt8>) -> [(Int, Int, Int?)] {
        let n = buf.count
        var res: [(Int, Int, Int?)] = []
        var i = 0
        while i < n {
            if buf[i] != 0x5B { i += 1; continue }
            var j = i + 1
            var matched = false
            if j + 5 <= n && (buf[j] | 0x20) == 0x69 && (buf[j + 1] | 0x20) == 0x6D && (buf[j + 2] | 0x20) == 0x61 && (buf[j + 3] | 0x20) == 0x67 && (buf[j + 4] | 0x20) == 0x65 {
                j += 5; matched = true
            } else if j + 6 <= n && buf[j] == 0xE5 && buf[j + 1] == 0x9B && buf[j + 2] == 0xBE && buf[j + 3] == 0xE7 && buf[j + 4] == 0x89 && buf[j + 5] == 0x87 {
                j += 6; matched = true
            }
            if !matched { i += 1; continue }
            while j < n && (buf[j] == 0x20 || buf[j] == 0x09) { j += 1 }
            guard j < n, buf[j] == 0x23 else { i += 1; continue }
            j += 1
            let ds = j
            var val = 0
            while j < n && buf[j] >= 0x30 && buf[j] <= 0x39 {
                val = val &* 10 &+ Int(buf[j] - 0x30)
                j += 1
            }
            guard j > ds, j < n, buf[j] == 0x5D else { i += 1; continue }
            res.append((i, j + 1, val))
            i = j + 1
        }
        return res
    }
    let raw = draft.utf8.withContiguousStorageIfAvailable(scan) ?? Array(draft.utf8).withUnsafeBufferPointer(scan)
    guard !raw.isEmpty else { return draft }
    let u = draft.utf8
    var out = ""
    out.reserveCapacity(u.count)
    var prevOff = 0
    var prevIdx = u.startIndex
    for (sOff, eOff, num) in raw {
        let sIdx = u.index(prevIdx, offsetBy: sOff - prevOff)
        let eIdx = u.index(sIdx, offsetBy: eOff - sOff)
        if sIdx > prevIdx { out.append(contentsOf: draft[prevIdx..<sIdx]) }
        if let n = num {
            if n == removedIndex {} else if n > removedIndex { out.append("[Image #\(n - 1)]") } else { out.append(contentsOf: draft[sIdx..<eIdx]) }
        }
        prevIdx = eIdx
        prevOff = eOff
    }
    if prevIdx < u.endIndex { out.append(contentsOf: draft[prevIdx...]) }
    let bytes = Array(out.utf8)
    var collapsed: [UInt8] = []
    collapsed.reserveCapacity(bytes.count)
    var prevSp = false
    for b in bytes {
        if b == 0x20 {
            if !prevSp { collapsed.append(b) }
            prevSp = true
        } else {
            collapsed.append(b)
            prevSp = false
        }
    }
    let resStr = String(decoding: collapsed, as: UTF8.self)
    return fastTrimWhitespace(resStr).isEmpty ? "" : resStr
}

@main
struct AppleClientPerfR11Main {
    static func main() {

// MARK: - 1. vDSP PCM Int16LE -> Float32 Deinterleave
do {
    let frames = 960 // 20ms @ 48kHz stereo
    let channels = 2
    var pcm = [Int16](repeating: 0, count: frames * channels)
    for i in 0..<pcm.count {
        pcm[i] = Int16(truncatingIfNeeded: (i * 131 + 17) &- 16384)
    }
    var legL = [Float](repeating: 0, count: frames)
    var legR = [Float](repeating: 0, count: frames)
    var fastL = [Float](repeating: 0, count: frames)
    var fastR = [Float](repeating: 0, count: frames)

    pcm.withUnsafeBytes { raw in
        legL.withUnsafeMutableBufferPointer { lBuf in
            legR.withUnsafeMutableBufferPointer { rBuf in
                let ptrs = [lBuf.baseAddress!, rBuf.baseAddress!]
                ptrs.withUnsafeBufferPointer { p in
                    legacyDeinterleavePCMInt16LEToFloat32(src: raw.baseAddress!, channels: channels, frames: frames, dst: p.baseAddress!)
                }
            }
        }
        fastL.withUnsafeMutableBufferPointer { lBuf in
            fastR.withUnsafeMutableBufferPointer { rBuf in
                let ptrs = [lBuf.baseAddress!, rBuf.baseAddress!]
                ptrs.withUnsafeBufferPointer { p in
                    fastDeinterleavePCMInt16LEToFloat32(src: raw.baseAddress!, byteCount: raw.count, channels: channels, frames: frames, dst: p.baseAddress!)
                }
            }
        }
    }
    var maxDiff: Float = 0
    for f in 0..<frames {
        maxDiff = max(maxDiff, abs(legL[f] - fastL[f]), abs(legR[f] - fastR[f]))
    }
    check(maxDiff < 1e-6, "vDSP PCM deinterleave exact parity (maxDiff=\(maxDiff))")

    var sink: Float = 0
    let legacyMs = pcm.withUnsafeBytes { raw in
        legL.withUnsafeMutableBufferPointer { lBuf in
            legR.withUnsafeMutableBufferPointer { rBuf in
                let ptrs = [lBuf.baseAddress!, rBuf.baseAddress!]
                return ptrs.withUnsafeBufferPointer { p in
                    measureMs(20_000) {
                        legacyDeinterleavePCMInt16LEToFloat32(src: raw.baseAddress!, channels: channels, frames: frames, dst: p.baseAddress!)
                        sink += lBuf[0]
                    }
                }
            }
        }
    }
    let fastMs = pcm.withUnsafeBytes { raw in
        fastL.withUnsafeMutableBufferPointer { lBuf in
            fastR.withUnsafeMutableBufferPointer { rBuf in
                let ptrs = [lBuf.baseAddress!, rBuf.baseAddress!]
                return ptrs.withUnsafeBufferPointer { p in
                    measureMs(20_000) {
                        fastDeinterleavePCMInt16LEToFloat32(src: raw.baseAddress!, byteCount: raw.count, channels: channels, frames: frames, dst: p.baseAddress!)
                        sink += lBuf[0]
                    }
                }
            }
        }
    }
    print(String(format: "[R11 Bench 1] PCM Int16LE->Float32 vDSP (960f stereo x20000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%.1f)", legacyMs, fastMs, legacyMs / max(fastMs, 0.001), sink))
}

// MARK: - 2. memchr fastSplitLines & parseUnifiedDiffLines (production StoreHelpers.swift)
do {
    var diffParts: [String] = ["diff --git a/Sources/App.swift b/Sources/App.swift", "index 123456..789abc 100644", "--- a/Sources/App.swift", "+++ b/Sources/App.swift"]
    for h in 0..<50 {
        diffParts.append("@@ -\(h * 40 + 1),30 +\(h * 40 + 1),32 @@ func handleChunk\(h)()")
        for j in 0..<38 {
            switch j % 4 {
            case 0: diffParts.append(" let value\(j) = computeSomething(input: \(j))")
            case 1: diffParts.append("-let oldResult\(j) = slowLegacyPath(value\(j))")
            case 2: diffParts.append("+let newResult\(j) = fastVectorizedPath(value\(j))")
            default: diffParts.append(" assert(newResult\(j) >= 0)")
            }
        }
    }
    let bigDiff = diffParts.joined(separator: "\n")

    checkEqual(fastSplitLines(bigDiff), legacySplitLines(bigDiff), "fastSplitLines memchr parity")
    checkEqual(fastSplitLines("a\nb\n"), legacySplitLines("a\nb\n"), "fastSplitLines trailing newline parity")
    checkEqual(fastSplitLines(""), legacySplitLines(""), "fastSplitLines empty parity")

    let parsedFast = parseUnifiedDiffLines(bigDiff)
    let parsedLegacy = legacyParseUnifiedDiffLines(bigDiff)
    checkEqual(parsedFast, parsedLegacy, "parseUnifiedDiffLines memchr parity")

    var sink = 0
    let legSplitMs = measureMs(500) { sink &+= legacySplitLines(bigDiff).count }
    let fastSplitMs = measureMs(500) { sink &+= fastSplitLines(bigDiff).count }
    print(String(format: "[R11 Bench 2a] fastSplitLines memchr (~1950 lines x500): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legSplitMs, fastSplitMs, legSplitMs / max(fastSplitMs, 0.001), sink))

    let legDiffMs = measureMs(300) { sink &+= legacyParseUnifiedDiffLines(bigDiff).count }
    let fastDiffMs = measureMs(300) { sink &+= parseUnifiedDiffLines(bigDiff).count }
    print(String(format: "[R11 Bench 2b] parseUnifiedDiffLines memchr (~1950 lines x300): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legDiffMs, fastDiffMs, legDiffMs / max(fastDiffMs, 0.001), sink))
}

// MARK: - 3. upsertSortedBySeq O(log N) binary search (production StoreHelpers.swift)
do {
    struct SeqItem: Equatable { let seq: Int64; let payload: Int }
    // Deterministic out-of-order + duplicate stream
    var stream: [SeqItem] = []
    for i in 0..<400 {
        let s = Int64((i * 73) % 350) // out-of-order with 50 duplicates
        stream.append(SeqItem(seq: s, payload: i))
    }
    var legList: [SeqItem] = []
    var fastList: [SeqItem] = []
    for item in stream {
        _ = legacyUpsertSortedBySeq(&legList, item: item, seq: { $0.seq }, replaceExisting: true)
        _ = upsertSortedBySeq(&fastList, item: item, seq: { $0.seq }, replaceExisting: true)
    }
    checkEqual(fastList, legList, "upsertSortedBySeq replaceExisting parity")

    var legNoRep: [SeqItem] = []
    var fastNoRep: [SeqItem] = []
    for item in stream {
        _ = legacyUpsertSortedBySeq(&legNoRep, item: item, seq: { $0.seq }, replaceExisting: false)
        _ = upsertSortedBySeq(&fastNoRep, item: item, seq: { $0.seq }, replaceExisting: false)
    }
    checkEqual(fastNoRep, legNoRep, "upsertSortedBySeq replaceExisting=false parity")

    var sink = 0
    let legMs = measureMs(200) {
        var arr: [SeqItem] = []
        arr.reserveCapacity(400)
        for item in stream {
            _ = legacyUpsertSortedBySeq(&arr, item: item, seq: { $0.seq }, replaceExisting: true)
        }
        sink &+= arr.count
    }
    let fastMs = measureMs(200) {
        var arr: [SeqItem] = []
        arr.reserveCapacity(400)
        for item in stream {
            _ = upsertSortedBySeq(&arr, item: item, seq: { $0.seq }, replaceExisting: true)
        }
        sink &+= arr.count
    }
    print(String(format: "[R11 Bench 3] upsertSortedBySeq (400 out-of-order events x200): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legMs, fastMs, legMs / max(fastMs, 0.001), sink))
}

// MARK: - 4. MarkdownText.parse <details>/<summary> & HR (production MarkdownParser.swift)
do {
    let mdDoc = """
    # Architecture Overview

    ---

    <details open>
    <summary>Build Logs & Metrics</summary>

    - Compiled 142 files in 1.2s
    - Zero warnings

    ***

    </details>

    <DETAILS>
    <SUMMARY>Collapsed Section</SUMMARY>
    Inner paragraph text with details.
    </DETAILS>

    ___
    """
    let blocks = MarkdownText.parse(mdDoc, useCache: false)
    checkEqual(blocks.count, 5, "MarkdownText.parse details+HR block count")
    if case let .details(summary, isOpen, body) = blocks[2] {
        checkEqual(summary, "Build Logs & Metrics", "details[0] summary")
        checkEqual(isOpen, true, "details[0] open attr")
        checkEqual(body.count, 2, "details[0] inner blocks (list + rule)")
    } else {
        check(false, "blocks[2] should be .details")
    }
    if case let .details(summary, isOpen, _) = blocks[3] {
        checkEqual(summary, "Collapsed Section", "details[1] uppercase summary")
        checkEqual(isOpen, false, "details[1] closed")
    } else {
        check(false, "blocks[3] should be .details")
    }

    let sampleLines = mdDoc.split(separator: "\n").map(String.init)
    var sink = 0
    let legRxMs = measureMs(3_000) {
        for l in sampleLines {
            if legacyMatchDetailsBlock(l) { sink &+= 1 }
        }
    }
    let fastParseMs = measureMs(3_000) {
        sink &+= MarkdownText.parse(mdDoc, useCache: false).count
    }
    print(String(format: "[R11 Bench 4] Markdown <details>/HR (regex-only vs full R11 parse x3000): legacyRegexOnly=%.2fms fullR11Parse=%.2fms speedup=%.1fx (sink=%d)", legRxMs, fastParseMs, legRxMs / max(fastParseMs, 0.001), sink))
}

// MARK: - 5. renderMathAttributed NSCache (production MarkdownMath.swift)
do {
    let expr = #"\frac{-b \pm \sqrt{b^2 - 4ac}}{2a} + \sum_{i=1}^{n} x_i^2"#
    let uncached = MarkdownText.renderMathAttributedUncached(expr, baseColor: .white, baseSize: 14)
    let cached1 = MarkdownText.renderMathAttributed(expr, baseColor: .white, baseSize: 14)
    let cached2 = MarkdownText.renderMathAttributed(expr, baseColor: .white, baseSize: 14)
    checkEqual(String(cached1.characters), String(uncached.characters), "renderMathAttributed cached == uncached")
    checkEqual(String(cached2.characters), String(uncached.characters), "renderMathAttributed repeat hit")

    var sink = 0
    let uncachedMs = measureMs(2_000) {
        sink &+= MarkdownText.renderMathAttributedUncached(expr, baseColor: .white, baseSize: 14).characters.count
    }
    let cachedMs = measureMs(2_000) {
        sink &+= MarkdownText.renderMathAttributed(expr, baseColor: .white, baseSize: 14).characters.count
    }
    print(String(format: "[R11 Bench 5] renderMathAttributed (quadratic+sum x2000): uncached=%.2fms cached=%.2fms speedup=%.1fx (sink=%d)", uncachedMs, cachedMs, uncachedMs / max(cachedMs, 0.001), sink))
}

// MARK: - 6. WorkspaceLinkResolver.classifyHref & normalizeSlashes (production WorkspaceLinkResolver.swift)
do {
    let urls = [
        "https://example.com/docs/perf",
        "HTTP://LOCALHOST:8080/api",
        "mailto:team@pebble.dev",
        "file:///Users/zippy/project/README.md",
        "src/components/Button.swift",
        "javascript:alert(1)",
        "#section-2",
        "//cdn.example.com/app.js"
    ]
    for u in urls {
        checkEqual(WorkspaceLinkResolver.classifyHref(u), legacyClassifyHref(u), "classifyHref parity: \(u)")
    }
    let paths = [
        "apps/apple/Pebble/Store/StoreHelpers.swift",
        "src/utils/path/file.ts",
        "a\\b\\\\c///d//e.txt",
        "/Users/zippy/workspaces/bot/README.md"
    ]
    for p in paths {
        checkEqual(WorkspaceLinkResolver.normalizeSlashes(p), legacyNormalizeSlashes(p), "normalizeSlashes parity: \(p)")
    }

    var sink = 0
    let legHrefMs = measureMs(10_000) {
        for u in urls { if legacyClassifyHref(u) == .external { sink &+= 1 } }
    }
    let fastHrefMs = measureMs(10_000) {
        for u in urls { if WorkspaceLinkResolver.classifyHref(u) == .external { sink &+= 1 } }
    }
    print(String(format: "[R11 Bench 6a] WorkspaceLinkResolver.classifyHref (8 URLs x10000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legHrefMs, fastHrefMs, legHrefMs / max(fastHrefMs, 0.001), sink))

    let legSlashMs = measureMs(20_000) {
        for p in paths { sink &+= legacyNormalizeSlashes(p).utf8.count }
    }
    let fastSlashMs = measureMs(20_000) {
        for p in paths { sink &+= WorkspaceLinkResolver.normalizeSlashes(p).utf8.count }
    }
    print(String(format: "[R11 Bench 6b] WorkspaceLinkResolver.normalizeSlashes (4 paths x20000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legSlashMs, fastSlashMs, legSlashMs / max(fastSlashMs, 0.001), sink))
}

// MARK: - 7. ChatSearchLogic.highlightSegments (production ChatSearchLogic.swift)
do {
    let text = "Performance audit of Pebble Apple client: PEBBLE MarkdownParser, pebble StoreHelpers, and Pebble H264StreamView."
    let query = "pebble"
    let legSegs = legacyHighlightSegments(text, query: query)
    let fastSegs = ChatSearchLogic.highlightSegments(text, query: query)
    checkEqual(fastSegs.count, legSegs.count, "highlightSegments count parity")
    for (a, b) in zip(fastSegs, legSegs) {
        checkEqual(a.text, b.text, "highlightSegments text parity")
        checkEqual(a.hit, b.hit, "highlightSegments hit parity")
    }
    // Non-ASCII fallback parity
    let unicodeText = "Hello Caf\u{00E9} and CAF\u{00C9} world"
    let legU = legacyHighlightSegments(unicodeText, query: "caf\u{00E9}")
    let fastU = ChatSearchLogic.highlightSegments(unicodeText, query: "caf\u{00E9}")
    checkEqual(fastU.count, legU.count, "highlightSegments unicode parity")

    var sink = 0
    let legMs = measureMs(10_000) { sink &+= legacyHighlightSegments(text, query: query).count }
    let fastMs = measureMs(10_000) { sink &+= ChatSearchLogic.highlightSegments(text, query: query).count }
    print(String(format: "[R11 Bench 7] ChatSearchLogic.highlightSegments (x10000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legMs, fastMs, legMs / max(fastMs, 0.001), sink))
}

// MARK: - 8. BotListLayoutState.resolve Schwartzian Sort (production BotListLayout.swift)
do {
    var bots: [BotStatus] = []
    var lastTs: [String: String] = [:]
    for i in 0..<250 {
        let id = "bot-\(String(format: "%03d", i))"
        let json = #"{"id":"\#(id)","name":"Agent \#(i)","running":true}"#.data(using: .utf8)!
        let bot = try! JSONDecoder().decode(BotStatus.self, from: json)
        bots.append(bot)
        let sec = (i * 97) % 250
        lastTs[id] = String(format: "2026-12-18T10:%02d:%02dZ", sec / 60, sec % 60)
    }
    let layout = BotListLayoutState(pinnedIds: ["bot-005", "bot-042"])
    let resolved = layout.resolve(bots: bots, lastTimestamps: lastTs, sortMode: .recent, query: "")
    let indexed = bots.enumerated().map { ResolvedBotItem(rawIndex: $0.offset, bot: $0.element) }
    let legacyUnpinned = legacySortRecentBots(indexed, pinnedSet: ["bot-005", "bot-042"], lastTimestamps: lastTs)
    checkEqual(resolved.recentUnpinned.map(\.id), legacyUnpinned.map(\.id), "BotListLayoutState.resolve recent order parity")

    var sink = 0
    let legMs = measureMs(1_000) {
        sink &+= legacySortRecentBots(indexed, pinnedSet: ["bot-005", "bot-042"], lastTimestamps: lastTs).count
    }
    let fastMs = measureMs(1_000) {
        sink &+= layout.resolve(bots: bots, lastTimestamps: lastTs, sortMode: .recent, query: "").recentUnpinned.count
    }
    print(String(format: "[R11 Bench 8] BotListLayout.resolve recent sort (250 bots x1000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legMs, fastMs, legMs / max(fastMs, 0.001), sink))
}

// MARK: - 9. ChatErrorCard parseChatError (UTF-8 scanner + NSCache vs 5x NSRegularExpression)
do {
    let errText = "Execution failed:   context deadline exceeded\n  at Worker.run (worker.go:142)\n  caused by: EOF  "
    let legErr = legacyParseChatError(errText)
    let fastCold = fastParseChatErrorUncached(errText)
    let fastCached = fastParseChatError(errText)
    checkEqual(fastCold, legErr, "parseChatError uncached parity")
    checkEqual(fastCached, legErr, "parseChatError cached parity")

    var sink = 0
    let legMs = measureMs(10_000) { sink &+= legacyParseChatError(errText).headline.utf8.count }
    let fastColdMs = measureMs(10_000) { sink &+= fastParseChatErrorUncached(errText).headline.utf8.count }
    let fastHitMs = measureMs(10_000) { sink &+= fastParseChatError(errText).headline.utf8.count }
    print(String(format: "[R11 Bench 9a] parseChatError cold (x10000): legacy=%.2fms fastCold=%.2fms speedup=%.1fx (sink=%d)", legMs, fastColdMs, legMs / max(fastColdMs, 0.001), sink))
    print(String(format: "[R11 Bench 9b] parseChatError cached (x10000): legacy=%.2fms fastCached=%.2fms speedup=%.1fx (sink=%d)", legMs, fastHitMs, legMs / max(fastHitMs, 0.001), sink))
}

// MARK: - 10. Inline Image Token Scanner & Draft Removal (UTF-8 scanner vs NSRegularExpression)
do {
    let draft = "Please compare [Image #1] with [image #2] and [\u{56FE}\u{7247} #3] carefully"
    checkEqual(fastRemoveImageToken(draft, removedIndex: 2), legacyRemoveImageToken(draft, removedIndex: 2), "removeImageTokenFromDraft parity")
    checkEqual(fastRemoveImageToken("[Image #1]", removedIndex: 1), legacyRemoveImageToken("[Image #1]", removedIndex: 1), "removeImageTokenFromDraft empty parity")

    var sink = 0
    let legMs = measureMs(10_000) { sink &+= legacyRemoveImageToken(draft, removedIndex: 2).utf8.count }
    let fastMs = measureMs(10_000) { sink &+= fastRemoveImageToken(draft, removedIndex: 2).utf8.count }
    print(String(format: "[R11 Bench 10] removeImageTokenFromDraft (x10000): legacy=%.2fms fast=%.2fms speedup=%.1fx (sink=%d)", legMs, fastMs, legMs / max(fastMs, 0.001), sink))
}

print("AppleClientPerfR11Tests: \(passedAssertions) passed, \(failedAssertions) failed")
if failedAssertions > 0 {
    exit(1)
}
    }
}
