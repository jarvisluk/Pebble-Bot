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
    "msgToolCalls": "{count} 次工具调用"
]
let enStrings: [String: String] = [
    "today": "Today",
    "yesterday": "Yesterday",
    "codeTag": "[code]",
    "msgToolCalls": "{count} tool {count|call|calls}"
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
    let start = DispatchTime.now().uptimeNanoseconds
    for _ in 0..<iterations { body() }
    let end = DispatchTime.now().uptimeNanoseconds
    return Double(end - start) / 1_000_000.0
}

private func reportBench(_ name: String, legacyMs: Double, optMs: Double) {
    let speedup = optMs > 0 ? legacyMs / optMs : 0
    print(String(format: "[BENCH] %-42s legacy=%7.2fms  opt=%7.2fms  speedup=%6.2fx", (name as NSString).utf8String!, legacyMs, optMs, speedup))
}

// MARK: - 1. Streaming Bounded Append & Monotonic Guard (O(1) UTF-8 fast path vs O(N) `.count`)
private func legacyBoundedAppend(_ existing: String, chunk: String, maxChars: Int) -> String {
    guard !chunk.isEmpty else { return existing }
    let rem = max(0, maxChars - existing.count)
    guard rem > 0 else { return existing }
    return existing + (chunk.count > rem ? String(chunk.prefix(rem)) : chunk)
}

private func legacyBoundedSuffixAppend(_ existing: String, chunk: String, maxChars: Int) -> String {
    let combined = existing + chunk
    return combined.count > maxChars ? String(combined.suffix(maxChars)) : combined
}

private func testBoundedStreamingHelpers() {
    // Correctness (ASCII, CJK, emoji grapheme clusters, exact cap boundary)
    checkEqual(fastBoundedAppend("hello", chunk: " world", maxChars: 20), "hello world", "boundedAppend ascii under cap")
    checkEqual(fastBoundedAppend("hello", chunk: " world", maxChars: 8), "hello wo", "boundedAppend ascii at cap")
    checkEqual(fastBoundedAppend("hello", chunk: " world", maxChars: 5), "hello", "boundedAppend ascii already full")
    checkEqual(fastBoundedAppend("你好", chunk: "世界🌍!", maxChars: 5), "你好世界🌍", "boundedAppend unicode grapheme cap")
    checkEqual(fastBoundedAppend("", chunk: "abc", maxChars: 0), "", "boundedAppend zero cap")

    checkEqual(fastBoundedSuffixAppend("abcdef", chunk: "gh", maxChars: 5), "defgh", "boundedSuffixAppend ascii")
    checkEqual(fastBoundedSuffixAppend("你好世界", chunk: "🌍!", maxChars: 4), "世界🌍!", "boundedSuffixAppend unicode")
    checkEqual(fastBoundedSuffixAppend("abc", chunk: "def", maxChars: 10), "abcdef", "boundedSuffixAppend under cap")

    check(isTextLongerOrEqual("hello world", than: "hello"), "isTextLongerOrEqual prefix true")
    check(isTextLongerOrEqual("hello", than: "hello"), "isTextLongerOrEqual equal true")
    check(!isTextLongerOrEqual("hi", than: "hello"), "isTextLongerOrEqual shorter false")
    check(isTextLongerOrEqual("你好世界", than: "abc"), "isTextLongerOrEqual unicode longer true")
    check(!isTextLongerOrEqual("你好", than: "abcd"), "isTextLongerOrEqual unicode shorter false")

    // Benchmark: 800 streaming chunks (simulating 40s turn at 20Hz flush) into 160K maxChars buffer
    let chunk = "Implementing UTF-8 byte-level streaming updates for Pebble macOS client.\n"
    let chunkCount = 800
    let maxChars = 160_000

    var legacyFinal = ""
    let legacyMs = measureMs(5) {
        var buf = ""
        for _ in 0..<chunkCount {
            buf = legacyBoundedAppend(buf, chunk: chunk, maxChars: maxChars)
        }
        legacyFinal = buf
    }
    var optFinal = ""
    let optMs = measureMs(5) {
        var buf = ""
        for _ in 0..<chunkCount {
            buf = fastBoundedAppend(buf, chunk: chunk, maxChars: maxChars)
        }
        optFinal = buf
    }
    checkEqual(optFinal, legacyFinal, "streaming boundedAppend exact parity")
    reportBench("fastBoundedAppend (800 chunks x5)", legacyMs: legacyMs, optMs: optMs)

    // Benchmark: isTextLongerOrEqual during streaming snapshot merges
    let prev = String(repeating: "The quick brown fox jumps over the lazy dog. 你好世界。\n", count: 400)
    let next = prev + "More streamed output."
    var legTrue = 0
    let legCmpMs = measureMs(200) {
        if next.count >= prev.count { legTrue += 1 }
    }
    var optTrue = 0
    let optCmpMs = measureMs(200) {
        if isTextLongerOrEqual(next, than: prev) { optTrue += 1 }
    }
    checkEqual(optTrue, legTrue, "isTextLongerOrEqual parity")
    reportBench("isTextLongerOrEqual (25KB x200)", legacyMs: legCmpMs, optMs: optCmpMs)
}

// MARK: - 2. fastSplitLines vs String.split(separator: "\n", omittingEmptySubsequences: false)
private func testFastSplitLines() {
    let cases = [
        "",
        "single line",
        "\n",
        "\n\n",
        "a\nb\nc",
        "a\n\nb\n",
        "标题一\n\n- 项目 A\n- 项目 B 🚀\n```swift\nlet x = 1\n```\n"
    ]
    for c in cases {
        let expected = c.split(separator: "\n", omittingEmptySubsequences: false)
        let actual = fastSplitLines(c)
        checkEqual(actual, expected, "fastSplitLines parity for len=\(c.utf8.count)")
    }

    let doc = String(repeating: "## Section Heading\nHere is a paragraph with **bold**, `code`, and 中文内容.\n- Item 1\n- Item 2\n\n", count: 200)
    var legCount = 0
    let legMs = measureMs(200) {
        legCount = doc.split(separator: "\n", omittingEmptySubsequences: false).count
    }
    var optCount = 0
    let optMs = measureMs(200) {
        optCount = fastSplitLines(doc).count
    }
    checkEqual(optCount, legCount, "fastSplitLines benchmark line count parity")
    reportBench("fastSplitLines (1000 lines x200)", legacyMs: legMs, optMs: optMs)
}

// MARK: - 3. classifyToolName UTF-8 Single-Pass Normalizer vs Legacy String Chain
private func legacyClassifyToolName(_ raw: String) -> ToolSummaryCategory {
    var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if let idx = s.lastIndex(of: "\u{00d7}") { s = String(s[..<idx]).trimmingCharacters(in: .whitespacesAndNewlines) }
    if let range = s.range(of: "__", options: .backwards) { s = String(s[range.upperBound...]) }
    if let sep = s.lastIndex(where: { $0 == "/" || $0 == ":" || $0 == "." }) { s = String(s[s.index(after: sep)...]) }
    s = s.trimmingCharacters(in: .whitespacesAndNewlines).lowercased().replacingOccurrences(of: "-", with: "_").replacingOccurrences(of: " ", with: "_")
    if s.isEmpty { return .other }
    let readSet: Set<String> = ["read", "read_file", "view_file", "view_file_outline", "view_code_item", "cat", "ls", "list_dir", "list_directory", "read_memory", "recall_session", "recall_memory", "node_file", "read_terminal", "command_status", "get_file", "fetch", "web_fetch", "read_resource"]
    let editSet: Set<String> = ["edit", "edit_file", "write", "write_file", "write_to_file", "multi_edit", "replace_file_content", "multi_replace_file_content", "notebook_edit", "file_change", "apply_patch", "save_memory", "patch", "create_file", "delete_file"]
    let runSet: Set<String> = ["run_command", "bash", "shell", "shell_command", "exec", "exec_command", "terminal", "node_exec", "run_in_terminal", "send_command_input", "command"]
    let searchSet: Set<String> = ["grep", "grep_search", "search", "search_web", "web_search", "search_history", "find", "find_by_name", "glob", "ripgrep", "rg", "fd", "list_resources"]
    if readSet.contains(s) { return .read }
    if editSet.contains(s) { return .edit }
    if runSet.contains(s) { return .run }
    if searchSet.contains(s) { return .search }
    if s.contains("read") || s.contains("view_file") || s.contains("list_dir") { return .read }
    if s.contains("edit") || s.contains("write") || s.contains("patch") { return .edit }
    if s.contains("bash") || s.contains("shell") || s.contains("exec") || s.contains("command") { return .run }
    if s.contains("grep") || s.contains("search") || s.contains("glob") || s.contains("find") { return .search }
    return .other
}

private func testClassifyToolName() {
    let samples = [
        "mcp__filesystem__read-file ×3",
        "default_api:edit_file",
        "bash ×12",
        "tools/grep-search",
        "  Run Command ×2 ",
        "custom.namespace.apply-patch",
        "unknown_tool_xyz",
        "",
        "   ×4"
    ]
    for s in samples {
        checkEqual(classifyToolName(s), legacyClassifyToolName(s), "classifyToolName parity for '\(s)'")
    }
    var legSum = 0
    let legMs = measureMs(4000) {
        for s in samples { if legacyClassifyToolName(s) != .other { legSum &+= 1 } }
    }
    var optSum = 0
    let optMs = measureMs(4000) {
        for s in samples { if classifyToolName(s) != .other { optSum &+= 1 } }
    }
    checkEqual(optSum, legSum, "classifyToolName benchmark parity")
    reportBench("classifyToolName (36K calls)", legacyMs: legMs, optMs: optMs)
}

// MARK: - 4. fastLowercasedPathExtension vs (name as NSString).pathExtension.lowercased()
private func testFastLowercasedPathExtension() {
    let names = [
        "AppDelegate.swift",
        "README.MD",
        "archive.tar.GZ",
        ".gitignore",
        "Makefile",
        "folder/sub/Image.PNG",
        "trailing.",
        "/.hidden",
        "日本語ファイル.JSON",
        ""
    ]
    for n in names {
        let expected = (n as NSString).pathExtension.lowercased()
        let actual = fastLowercasedPathExtension(n)
        checkEqual(actual, expected, "fastLowercasedPathExtension parity for '\(n)'")
    }
    var legChars = 0
    let legMs = measureMs(10_000) {
        for n in names { legChars &+= (n as NSString).pathExtension.lowercased().utf8.count }
    }
    var optChars = 0
    let optMs = measureMs(10_000) {
        for n in names { optChars &+= fastLowercasedPathExtension(n).utf8.count }
    }
    checkEqual(optChars, legChars, "fastLowercasedPathExtension benchmark parity")
    reportBench("fastLowercasedPathExtension (100K)", legacyMs: legMs, optMs: optMs)
}

// MARK: - 5. parseUnifiedDiffLines vs Legacy components(separatedBy: "\n") + prefix checks
private func legacyParseDiffLines(_ patch: String) -> [(Int, UnifiedDiffLineKind, String)] {
    Array(patch.components(separatedBy: "\n").enumerated()).map { idx, line in
        let kind: UnifiedDiffLineKind
        if line.hasPrefix("@@") { kind = .hunk }
        else if line.hasPrefix("+") && !line.hasPrefix("+++") { kind = .addition }
        else if line.hasPrefix("-") && !line.hasPrefix("---") { kind = .deletion }
        else { kind = .context }
        return (idx, kind, line.isEmpty ? " " : line)
    }
}

private func testParseUnifiedDiffLines() {
    var lines: [String] = [
        "--- a/apps/apple/Pebble/Store.swift",
        "+++ b/apps/apple/Pebble/Store.swift"
    ]
    for h in 0..<40 {
        lines.append("@@ -\(h * 20),12 +\(h * 20),14 @@ func update()")
        for i in 0..<8 {
            lines.append("    let unchanged_\(i) = \(h)")
            lines.append("-   oldCall(\(i))")
            lines.append("+   fastCall(\(i))")
        }
    }
    let patch = lines.joined(separator: "\n")
    let expected = legacyParseDiffLines(patch)
    let actual = parseUnifiedDiffLines(patch)
    checkEqual(actual.count, expected.count, "parseUnifiedDiffLines count")
    for i in 0..<min(actual.count, expected.count) {
        checkEqual(actual[i].id, expected[i].0, "diff id \(i)")
        checkEqual(actual[i].kind, expected[i].1, "diff kind \(i)")
        checkEqual(actual[i].text, expected[i].2, "diff text \(i)")
    }
    var legCount = 0
    let legMs = measureMs(100) {
        legCount = legacyParseDiffLines(patch).count
    }
    var optCount = 0
    let optMs = measureMs(100) {
        optCount = parseUnifiedDiffLines(patch).count
    }
    checkEqual(optCount, legCount, "parseUnifiedDiffLines benchmark parity")
    reportBench("parseUnifiedDiffLines (1K lines x100)", legacyMs: legMs, optMs: optMs)
}

// MARK: - 6. sha256Hex Lookup Table vs String(format: "%02x", $0)
private func legacySha256Hex(_ s: String) -> String {
    let digest = SHA256.hash(data: Data(s.utf8))
    return digest.map { String(format: "%02x", $0) }.joined()
}

private func testSha256Hex() {
    let inputs = ["", "bot-alpha", "scope:https://hub.example.com:8080/v1", "中文作用域-🚀"]
    for s in inputs {
        checkEqual(sha256Hex(s), legacySha256Hex(s), "sha256Hex parity for '\(s)'")
    }
    var legLen = 0
    let legMs = measureMs(2000) {
        for s in inputs { legLen &+= legacySha256Hex(s).utf8.count }
    }
    var optLen = 0
    let optMs = measureMs(2000) {
        for s in inputs { optLen &+= sha256Hex(s).utf8.count }
    }
    checkEqual(optLen, legLen, "sha256Hex benchmark parity")
    reportBench("sha256Hex lookup table (8K hashes)", legacyMs: legMs, optMs: optMs)
}

// MARK: - 7. fastEpochMs vs parseISO (ChatHistoryCache & Bot Previews)
private func testFastEpochMs() {
    let stamps = [
        "2026-12-17T14:15:48Z",
        "2026-12-17T14:15:48.123Z",
        "2026-12-17T22:15:48+08:00",
        "2026-01-05T09:00:00.500-05:00"
    ]
    for s in stamps {
        let leg = parseISO(s).map { Int64(($0.timeIntervalSince1970 * 1000.0).rounded()) }
        let opt = fastEpochMs(s)
        checkEqual(opt, leg, "fastEpochMs parity for \(s)")
    }
    var legSum: Int64 = 0
    let legMs = measureMs(5000) {
        for s in stamps { legSum &+= parseISO(s).map { Int64(($0.timeIntervalSince1970 * 1000.0).rounded()) } ?? 0 }
    }
    var optSum: Int64 = 0
    let optMs = measureMs(5000) {
        for s in stamps { optSum &+= fastEpochMs(s) ?? 0 }
    }
    checkEqual(optSum, legSum, "fastEpochMs benchmark parity")
    reportBench("fastEpochMs vs parseISO (20K parses)", legacyMs: legMs, optMs: optMs)
}

// MARK: - 8. MarkdownInline Unclosed Backtick O(N) Exhaustion & MarkdownParser Streaming Split
private func testMarkdownOptimizations() {
    // Streaming Markdown parse with LF-only content (exercises CRLF fast path + UTF-8 newline split)
    var md = ""
    for i in 0..<80 {
        md += "## Block \(i)\n\nParagraph \(i) with `inline` and https://example.com/item/\(i).\n\n"
    }
    let blocks = MarkdownText.parse(md, useCache: false)
    check(blocks.count == 160, "MarkdownParser streaming parsed all 160 blocks (got \(blocks.count))")

    let parseMs = measureMs(20) {
        _ = MarkdownText.parse(md, useCache: false)
    }
    print(String(format: "[BENCH] %-42s opt=%7.2fms (160 blocks x20 streaming)", ("MarkdownParser streaming parse" as NSString).utf8String!, parseMs))

    // Unclosed backtick + URL parens in MarkdownInline
    let pal = Palette()
    let unclosed = "prefix `unclosed code span " + String(repeating: "word ", count: 200)
    let attr = MarkdownText.buildInlineAttributed(unclosed, palette: pal, baseColor: .white, mathBaseSize: 14, colorTag: 1, useCache: false)
    check(!attr.characters.isEmpty, "MarkdownInline unclosed backticks rendered")

    let urlLine = "Check (https://example.com/path_(1)). and `code()` plus **bold**."
    let urlAttr = MarkdownText.buildInlineAttributed(urlLine, palette: pal, baseColor: .white, mathBaseSize: 14, colorTag: 1, useCache: false)
    check(String(urlAttr.characters).contains("https://example.com/path_(1)"), "MarkdownInline balanced URL parens preserved")
}

// MARK: - Main
@main
struct AppleClientPerfR9Runner {
    @MainActor
    static func main() {
        testBoundedStreamingHelpers()
        testFastSplitLines()
        testClassifyToolName()
        testFastLowercasedPathExtension()
        testParseUnifiedDiffLines()
        testSha256Hex()
        testFastEpochMs()
        testMarkdownOptimizations()
        print("\nRound-9 Apple Performance Tests: \(passedAssertions) passed, \(failedAssertions) failed.")
        if failedAssertions > 0 { exit(1) }
    }
}
