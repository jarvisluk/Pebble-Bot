import AppKit
import Foundation
import Observation
import SwiftUI

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
let zhStrings: [String: String] = ["today": "今天", "yesterday": "昨天", "mdDetails": "详情", "mdImageFallback": "图片", "mdImageFallbackAlt": "图片: {alt}", "codeTag": "[代码]"]
let enStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "mdDetails": "Details", "mdImageFallback": "Image", "mdImageFallbackAlt": "Image: {alt}", "codeTag": "[code]"]
typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
func pebbleHash(_ s: String) -> UInt32 { 0 }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
let platformControlSize: ControlSize = .regular
let platformProgressControlSize: ControlSize = .small
func copyToClipboard(_ text: String) {}
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: 14, weight: weight) }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: 13, weight: weight) }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}
@Observable final class HubStore {
    var bots: [BotStatus] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    func bot(for id: String) -> BotStatus? { bots.first { $0.id == id } }
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@Observable final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: path, kind: .file, rawKind: "file", title: path) }
    static func filesTab(title: String, path: String) -> StageTab { StageTab(id: path, kind: .files, rawKind: "files", title: title) }
    static func browserTab(target: String, port: Int, deviceName: String, title: String?, path: String, botId: String, defaultTitle: String) -> StageTab { StageTab(id: "\(target):\(port)", kind: .browser, rawKind: "browser", title: title ?? defaultTitle) }
    static func basename(of path: String) -> String { (path as NSString).lastPathComponent }
}

// MARK: - Legacy baselines (pre-R6) for before-vs-after benchmarks
private let legacyRxHeading = try! NSRegularExpression(pattern: "^#{1,6}\\s+")
private let legacyRxRule = try! NSRegularExpression(pattern: "^(?:-\\s*){3,}$|^(?:\\*\\s*){3,}$|^(?:_\\s*){3,}$")
private let legacyRxTableAlign = try! NSRegularExpression(pattern: "^:?-{3,}:?$")
private let legacyRxListUl = try! NSRegularExpression(pattern: "^[-*+]\\s+")
private let legacyRxListOl = try! NSRegularExpression(pattern: "^(\\d+)[.)]\\s+")
private let legacyRxListTask = try! NSRegularExpression(pattern: "^\\[[xX ]\\]\\s+")
private let legacyRxFootnoteDef = try! NSRegularExpression(pattern: "^\\[\\^([^\\]]+)\\]:\\s*")

private func legacyFirstRange(_ rx: NSRegularExpression, in s: String) -> Range<String.Index>? {
    let nsRange = NSRange(s.startIndex..., in: s)
    guard let m = rx.firstMatch(in: s, options: [], range: nsRange) else { return nil }
    return Range(m.range, in: s)
}

private func legacySplitTableCells(_ line: String) -> [String] {
    var s = line.trimmingCharacters(in: .whitespaces)
    if s.hasPrefix("|") { s.removeFirst() }
    if s.hasSuffix("|") && !s.hasSuffix("\\|") { s.removeLast() }
    var cells: [String] = []
    var cur = ""
    let chars = Array(s)
    var i = 0
    while i < chars.count {
        if chars[i] == "\\", i + 1 < chars.count, chars[i + 1] == "|" { cur.append("|"); i += 2; continue }
        if chars[i] == "|" { cells.append(cur.trimmingCharacters(in: .whitespaces)); cur = "" } else { cur.append(chars[i]) }
        i += 1
    }
    cells.append(cur.trimmingCharacters(in: .whitespaces))
    return cells
}

private func legacyParseBlocks(_ src: String) -> Int {
    let lines = src.components(separatedBy: "\n")
    var count = 0
    var i = 0
    while i < lines.count {
        let line = lines[i]
        let t = line.trimmingCharacters(in: .whitespaces)
        if t.isEmpty { i += 1; continue }
        let first = t.first
        if first == "#", legacyFirstRange(legacyRxHeading, in: t) != nil { count += 1; i += 1; continue }
        if (first == "-" || first == "*" || first == "_"), t.count >= 3, legacyFirstRange(legacyRxRule, in: t) != nil { count += 1; i += 1; continue }
        if t.contains("|"), i + 1 < lines.count {
            let nextT = lines[i + 1].trimmingCharacters(in: .whitespaces)
            if nextT.contains("|") {
                let cells = legacySplitTableCells(nextT)
                if !cells.isEmpty && cells.allSatisfy({ legacyFirstRange(legacyRxTableAlign, in: $0) != nil }) {
                    _ = legacySplitTableCells(line)
                    count += 1; i += 2
                    while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).contains("|") {
                        _ = legacySplitTableCells(lines[i]); i += 1
                    }
                    continue
                }
            }
        }
        var idx = line.startIndex
        while idx < line.endIndex, line[idx] == " " || line[idx] == "\t" { idx = line.index(after: idx) }
        if idx < line.endIndex {
            let rest = String(line[idx...])
            if let m = legacyFirstRange(legacyRxListUl, in: rest) ?? legacyFirstRange(legacyRxListOl, in: rest) {
                let body = String(rest[m.upperBound...])
                _ = legacyFirstRange(legacyRxListTask, in: body)
                count += 1; i += 1; continue
            }
        }
        if first == "[", legacyFirstRange(legacyRxFootnoteDef, in: t) != nil { count += 1; i += 1; continue }
        count += 1; i += 1
    }
    return count
}

private func legacyClassifyHref(_ rawUrl: String, allowMailto: Bool = true) -> MarkdownHrefKind {
    let trimmed = rawUrl.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return .unsafe }
    let lower = trimmed.lowercased()
    if lower.hasPrefix("http://") || lower.hasPrefix("https://") { return .external }
    if allowMailto && lower.hasPrefix("mailto:") { return .external }
    if lower.hasPrefix("file://") { return .file }
    if trimmed.hasPrefix("#") || trimmed.hasPrefix("//") { return .unsafe }
    if trimmed.unicodeScalars.contains(where: { $0.value < 0x20 }) { return .unsafe }
    let delimSet = CharacterSet(charactersIn: "/?#")
    let head: String
    if let r = trimmed.rangeOfCharacter(from: delimSet) { head = String(trimmed[..<r.lowerBound]) } else { head = trimmed }
    if head.contains(":") { return .unsafe }
    return .file
}

private func legacyBotListResolveSearch(layout: BotListLayoutState, bots: [BotStatus], lastTimestamps: [String: String], sortMode: BotSortMode, query: String) -> [ResolvedBotItem] {
    let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let indexed = bots.enumerated().map { ResolvedBotItem(rawIndex: $0.offset, bot: $0.element) }
    _ = Dictionary(uniqueKeysWithValues: indexed.map { ($0.id, $0) })
    let pinnedRank = Dictionary(uniqueKeysWithValues: layout.pinnedIds.enumerated().map { ($0.element, $0.offset) })
    let matched = indexed.filter { item in
        let b = item.bot
        return b.displayName.lowercased().contains(q) || b.trimmedTag.lowercased().contains(q) || b.id.lowercased().contains(q) || (b.description ?? "").lowercased().contains(q)
    }
    let flatOrder = Dictionary(uniqueKeysWithValues: layout.flattenedManualBotIds().enumerated().map { ($0.element, $0.offset) })
    return matched.sorted { a, b in
        let ap = pinnedRank[a.id]; let bp = pinnedRank[b.id]
        if let ap, let bp { return ap < bp }
        if ap != nil { return true }; if bp != nil { return false }
        switch sortMode {
        case .recent:
            let ta = lastTimestamps[a.id] ?? ""; let tb = lastTimestamps[b.id] ?? ""
            if ta != tb { return ta > tb }
            return a.rawIndex < b.rawIndex
        case .manual:
            let ma = flatOrder[a.id]; let mb = flatOrder[b.id]
            if let ma, let mb { return ma < mb }
            if ma != nil { return true }; if mb != nil { return false }
            return a.rawIndex < b.rawIndex
        }
    }
}

private func legacyNormalizeBotHex(_ s: String?) -> String? {
    let clean = (s ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    guard clean.count == 7, clean.hasPrefix("#") else { return nil }
    let hexDigits = CharacterSet(charactersIn: "0123456789abcdef")
    guard clean.dropFirst().unicodeScalars.allSatisfy({ hexDigits.contains($0) }) else { return nil }
    return clean
}

private func legacyUnmatchedDelimScan(_ src: String) -> Int {
    let chars = Array(src)
    let n = chars.count
    var i = 0
    var scans = 0
    while i < n {
        if i + 1 < n, chars[i] == "~", chars[i + 1] == "~", i + 2 < n, !chars[i + 2].isWhitespace {
            var j = i + 2
            while j <= n - 2 {
                scans += 1
                if chars[j] == "~", chars[j + 1] == "~", !chars[j - 1].isWhitespace { break }
                j += 1
            }
        }
        i += 1
    }
    return scans
}

@MainActor
@main
enum AppleClientPerfR6Tests {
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

    private static func measureMs(_ body: () -> Void) -> Double {
        let t0 = ContinuousClock.now
        body()
        let dur = t0.duration(to: .now)
        return Double(dur.components.seconds) * 1000.0 + Double(dur.components.attoseconds) / 1e15
    }

    private static func makeSampleBot(id: String, name: String, tag: String?, desc: String?) -> BotStatus {
        let tagJSON = tag.map { "\"\($0)\"" } ?? "null"
        let descJSON = desc.map { "\"\($0)\"" } ?? "null"
        let json = """
        {"id":"\(id)","name":"\(name)","tag":\(tagJSON),"description":\(descJSON),"harness":"codex","running":false}
        """
        return try! JSONDecoder().decode(BotStatus.self, from: Data(json.utf8))
    }

    static func main() {
        let pal = Palette.light

        // 1. Correctness: MarkdownParser zero-regex blocks
        let mdDoc = """
        # Heading One
        ###### Heading Six
        ####### Not A Heading

        - [x] Done task
        - [ ] Open task
          1. Nested ordered
          2) Paren ordered

        ---
        * * *

        | Col A | Col B | Col C |
        | :--- | :---: | ---: |
        | a\\|1 | b2 | c3 |
        | d4 | e5 | f6 |

        > Quote line 1
        >> Nested quote

        ```swift
        let x = 1
        ```

        [^fn1]: Footnote body text
        ![Alt text](https://example.com/pic.png "title")
        """
        let blocks = MarkdownText.parse(mdDoc, useCache: false)
        expect(blocks.count >= 10, "parsed all markdown block types")
        if case let .heading(lvl, txt) = blocks[0] {
            expectEqual(lvl, 1, "h1 level")
            expectEqual(txt, "Heading One", "h1 text")
        } else { expect(false, "expected h1") }
        if case let .heading(lvl, txt) = blocks[1] {
            expectEqual(lvl, 6, "h6 level")
            expectEqual(txt, "Heading Six", "h6 text")
        } else { expect(false, "expected h6") }
        if case let .para(txt) = blocks[2] {
            expectEqual(txt, "####### Not A Heading", "7 hashes stays paragraph")
        } else { expect(false, "expected para for 7 hashes") }
        if case let .list(items) = blocks[3] {
            expectEqual(items.count, 4, "4 list items")
            expect(items[0].task && items[0].checked && items[0].text == "Done task", "checked task")
            expect(items[1].task && !items[1].checked && items[1].text == "Open task", "unchecked task")
            expect(items[2].marker == "1." && items[2].indent == 1, "ordered dot marker + indent")
            expect(items[3].marker == "2." && items[3].indent == 1, "ordered paren marker + indent")
        } else { expect(false, "expected list block") }
        expectEqual(blocks[4], .rule, "dash rule")
        expectEqual(blocks[5], .rule, "spaced star rule")
        if case let .table(headers, aligns, rows) = blocks[6] {
            expectEqual(headers, ["Col A", "Col B", "Col C"], "table headers")
            expectEqual(aligns, [.left, .center, .right], "table aligns")
            expectEqual(rows.count, 2, "table row count")
            expectEqual(rows[0], ["a|1", "b2", "c3"], "table escaped pipe")
        } else { expect(false, "expected table block") }
        if case let .quote(lvl, txt) = blocks[7] {
            expectEqual(lvl, 2, "nested quote level")
            expectEqual(txt, "Quote line 1\nNested quote", "quote text")
        } else { expect(false, "expected quote block") }
        if case let .code(lang, body) = blocks[8] {
            expectEqual(lang, "swift", "code fence lang")
            expectEqual(body, "let x = 1", "code fence body")
        } else { expect(false, "expected code block") }
        if case let .footnote(id, text) = blocks[9] {
            expectEqual(id, "fn1", "footnote id")
            expectEqual(text, "Footnote body text", "footnote text")
        } else { expect(false, "expected footnote block") }
        if case let .image(alt, url) = blocks[10] {
            expectEqual(alt, "Alt text", "standalone image alt")
            expectEqual(url, "https://example.com/pic.png", "standalone image url")
        } else { expect(false, "expected standalone image") }

        // 2. Correctness: MarkdownInline zero-regex & math
        let inlineSrc = "Line1<br/>Line2<BR />Line3 <https://pebble.app/x> $12.50$ and $\\frac{a+b}{c} + \\sin(x)$"
        let inlineAttr = MarkdownText.buildInlineAttributed(inlineSrc, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        let inlineStr = String(inlineAttr.characters)
        expect(inlineStr.contains("Line1\nLine2\nLine3"), "zero-regex <br/> and <BR />")
        expect(inlineAttr.runs.compactMap { $0.link?.absoluteString } == ["https://pebble.app/x"], "zero-regex autolink")
        expect(inlineStr.contains("$12.50$"), "numeric dollar amount stays literal")
        expect(inlineStr.contains("(a+b)/c"), "math frac renders with parens")

        // 3. Correctness: WorkspaceLinkResolver.classifyHref
        expectEqual(WorkspaceLinkResolver.classifyHref("https://example.com"), .external, "https external")
        expectEqual(WorkspaceLinkResolver.classifyHref("HTTP://example.com"), .external, "HTTP uppercase external")
        expectEqual(WorkspaceLinkResolver.classifyHref("mailto:a@b.com"), .external, "mailto external")
        expectEqual(WorkspaceLinkResolver.classifyHref("file:///tmp/a.md"), .file, "file url")
        expectEqual(WorkspaceLinkResolver.classifyHref("docs/readme.md"), .file, "relative file")
        expectEqual(WorkspaceLinkResolver.classifyHref("javascript:alert(1)"), .unsafe, "javascript unsafe")
        expectEqual(WorkspaceLinkResolver.classifyHref("#section"), .unsafe, "anchor unsafe")
        expectEqual(WorkspaceLinkResolver.classifyHref("//evil.com/x"), .unsafe, "protocol-relative unsafe")

        // 4. Correctness: fastFormatByteCount
        for bytes: Int64 in [0, 512, 1024, 1536, 1_048_576, 5_368_709_120] {
            let expected = ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)
            expectEqual(fastFormatByteCount(bytes), expected, "fastFormatByteCount(\(bytes))")
        }

        // 5. Correctness: normalizeBotHex
        expectEqual(normalizeBotHex(" #7AAA98 "), "#7aaa98", "normalizeBotHex upper")
        expectEqual(normalizeBotHex("#abcdef"), "#abcdef", "normalizeBotHex lower")
        expectEqual(normalizeBotHex("#12345g"), nil, "normalizeBotHex invalid char")
        expectEqual(normalizeBotHex("123456"), nil, "normalizeBotHex missing hash")

        // 6. Correctness: BotListLayoutState.resolve
        let bots = (0..<200).map { i in
            makeSampleBot(id: "bot-\(i)", name: "Assistant \(i)", tag: i % 5 == 0 ? "Core" : nil, desc: "Handles task \(i)")
        }
        let groups = (0..<20).map { g in
            BotGroup(id: "grp-\(g)", name: "Group \(g)", botIds: (0..<10).map { "bot-\(g * 10 + $0)" }, collapsed: false)
        }
        let entries = groups.map { BotManualEntry.group($0.id) }
        let layout = BotListLayoutState(pinnedIds: ["bot-3", "bot-17", "bot-99"], groups: groups, entries: entries)
        let timestamps = Dictionary(uniqueKeysWithValues: bots.enumerated().map { ("bot-\($0.offset)", String(format: "2026-12-18T00:%02d:%02dZ", $0.offset / 60, $0.offset % 60)) })
        let resSearch = layout.resolve(bots: bots, lastTimestamps: timestamps, sortMode: .recent, query: "assistant 1")
        let legacyRes = legacyBotListResolveSearch(layout: layout, bots: bots, lastTimestamps: timestamps, sortMode: .recent, query: "assistant 1")
        expectEqual(resSearch.searchResults.map(\.id), legacyRes.map(\.id), "bot search order matches legacy exactly")

        // MARK: - Benchmarks (Before vs After)

        // Bench 1: Markdown block parser
        let bigDoc = Array(repeating: mdDoc, count: 8).joined(separator: "\n\n")
        var sink = 0
        let mdLegacyMs = measureMs {
            for _ in 0..<200 { sink &+= legacyParseBlocks(bigDoc) }
        }
        let mdNewMs = measureMs {
            for _ in 0..<200 { sink &+= MarkdownText.parse(bigDoc, useCache: false).count }
        }
        let mdSpeedup = mdLegacyMs / max(0.001, mdNewMs)
        print(String(format: "BENCH markdown_block_parse: legacy=%.2fms optimized=%.2fms speedup=%.2fx", mdLegacyMs, mdNewMs, mdSpeedup))
        expect(mdSpeedup >= 1.5, "markdown block parse speedup >= 1.5x (got \(String(format: "%.2fx", mdSpeedup)))")

        // Bench 2: Markdown inline unmatched delimiters (O(N^2) -> O(N))
        let unmatchedLine = Array(repeating: "~~token ", count: 350).joined() + "tail"
        let delimLegacyMs = measureMs {
            for _ in 0..<80 { sink &+= legacyUnmatchedDelimScan(unmatchedLine) }
        }
        let delimNewMs = measureMs {
            for _ in 0..<80 { sink &+= MarkdownText.buildInlineAttributed(unmatchedLine, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false).characters.count }
        }
        let delimSpeedup = delimLegacyMs / max(0.001, delimNewMs)
        print(String(format: "BENCH markdown_inline_unmatched: legacy=%.2fms optimized=%.2fms speedup=%.2fx", delimLegacyMs, delimNewMs, delimSpeedup))
        expect(delimSpeedup >= 1.5, "markdown inline unmatched speedup >= 1.5x (got \(String(format: "%.2fx", delimSpeedup)))")

        // Bench 3: WorkspaceLinkResolver.classifyHref
        let sampleHrefs = [
            "https://github.com/jarvisluk/pebble-bot/pull/123",
            "docs/architecture/overview.md",
            "file:///Users/zippy/codespace/bot-hub/README.md",
            "mailto:ops@pebble.app",
            "javascript:void(0)",
            "src/components/Button.swift"
        ]
        let hrefLegacyMs = measureMs {
            for _ in 0..<10_000 {
                for h in sampleHrefs { if legacyClassifyHref(h) == .file { sink &+= 1 } }
            }
        }
        let hrefNewMs = measureMs {
            for _ in 0..<10_000 {
                for h in sampleHrefs { if WorkspaceLinkResolver.classifyHref(h) == .file { sink &+= 1 } }
            }
        }
        let hrefSpeedup = hrefLegacyMs / max(0.001, hrefNewMs)
        print(String(format: "BENCH workspace_classify_href: legacy=%.2fms optimized=%.2fms speedup=%.2fx", hrefLegacyMs, hrefNewMs, hrefSpeedup))
        expect(hrefSpeedup >= 1.5, "classifyHref speedup >= 1.5x (got \(String(format: "%.2fx", hrefSpeedup)))")

        // Bench 4: BotListLayoutState.resolve search (.recent mode, 200 bots, 20 groups)
        let botLegacyMs = measureMs {
            for _ in 0..<500 { sink &+= legacyBotListResolveSearch(layout: layout, bots: bots, lastTimestamps: timestamps, sortMode: .recent, query: "core").count }
        }
        let botNewMs = measureMs {
            for _ in 0..<500 { sink &+= layout.resolve(bots: bots, lastTimestamps: timestamps, sortMode: .recent, query: "core").searchResults.count }
        }
        let botSpeedup = botLegacyMs / max(0.001, botNewMs)
        print(String(format: "BENCH bot_list_search_resolve: legacy=%.2fms optimized=%.2fms speedup=%.2fx", botLegacyMs, botNewMs, botSpeedup))
        expect(botSpeedup >= 1.5, "bot list search resolve speedup >= 1.5x (got \(String(format: "%.2fx", botSpeedup)))")

        // Bench 5: fastFormatByteCount vs ByteCountFormatter.string(fromByteCount:)
        let sizes: [Int64] = [0, 512, 4096, 128_512, 4_250_000, 1_850_000_000]
        let byteLegacyMs = measureMs {
            for _ in 0..<2_000 {
                for s in sizes { sink &+= ByteCountFormatter.string(fromByteCount: s, countStyle: .file).utf8.count }
            }
        }
        let byteNewMs = measureMs {
            for _ in 0..<2_000 {
                for s in sizes { sink &+= fastFormatByteCount(s).utf8.count }
            }
        }
        let byteSpeedup = byteLegacyMs / max(0.001, byteNewMs)
        print(String(format: "BENCH byte_count_formatter: legacy=%.2fms optimized=%.2fms speedup=%.2fx", byteLegacyMs, byteNewMs, byteSpeedup))
        expect(byteSpeedup >= 1.5, "byte count formatter speedup >= 1.5x (got \(String(format: "%.2fx", byteSpeedup)))")

        // Bench 6: normalizeBotHex
        let hexInputs: [String?] = ["#7aaa98", "#D9774B", "#5b8bb5", "#invalid", nil, " #9A7BC0 "]
        let hexLegacyMs = measureMs {
            for _ in 0..<10_000 {
                for h in hexInputs { if legacyNormalizeBotHex(h) != nil { sink &+= 1 } }
            }
        }
        let hexNewMs = measureMs {
            for _ in 0..<10_000 {
                for h in hexInputs { if normalizeBotHex(h) != nil { sink &+= 1 } }
            }
        }
        let hexSpeedup = hexLegacyMs / max(0.001, hexNewMs)
        print(String(format: "BENCH normalize_bot_hex: legacy=%.2fms optimized=%.2fms speedup=%.2fx", hexLegacyMs, hexNewMs, hexSpeedup))
        expect(hexSpeedup >= 1.5, "normalizeBotHex speedup >= 1.5x (got \(String(format: "%.2fx", hexSpeedup)))")

        _ = sink
        print("AppleClientPerfR6Tests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
