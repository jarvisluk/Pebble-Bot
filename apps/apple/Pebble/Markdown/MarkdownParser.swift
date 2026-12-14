import SwiftUI

private final class ParsedBlocksBox {
    let blocks: [MarkdownText.Block]
    init(_ blocks: [MarkdownText.Block]) { self.blocks = blocks }
}

private let parsedCache: NSCache<NSString, ParsedBlocksBox> = {
    let c = NSCache<NSString, ParsedBlocksBox>()
    c.countLimit = 1024
    return c
}()

private let rxDetailsOpen = MarkdownText.compileRegex("^<details(\\s+open)?\\s*>", options: [.caseInsensitive])
private let rxDetailsClose = MarkdownText.compileRegex("</details>", options: [.caseInsensitive])
private let rxSummary = MarkdownText.compileRegex("<summary>([\\s\\S]*?)</summary>", options: [.caseInsensitive])
private let rxSummaryOpen = MarkdownText.compileRegex("^<summary>", options: [.caseInsensitive])
private let rxSummaryClose = MarkdownText.compileRegex("</summary>$", options: [.caseInsensitive])
private let rxHeading = MarkdownText.compileRegex("^#{1,6}\\s+")
private let rxRule = MarkdownText.compileRegex("^(?:-\\s*){3,}$|^(?:\\*\\s*){3,}$|^(?:_\\s*){3,}$")
private let rxTableAlign = MarkdownText.compileRegex("^:?-{3,}:?$")
private let rxListUl = MarkdownText.compileRegex("^[-*+]\\s+")
private let rxListOl = MarkdownText.compileRegex("^(\\d+)[.)]\\s+")
private let rxListTask = MarkdownText.compileRegex("^\\[[xX ]\\]\\s+")
private let rxFootnoteDef = MarkdownText.compileRegex("^\\[\\^([^\\]]+)\\]:\\s*")

private struct StreamParseEntry {
    let prefix: String
    let blocks: [MarkdownText.Block]
}

private final class StreamParseCacheBox: @unchecked Sendable {
    private let lock = NSLock()
    private var entries: [StreamParseEntry] = []
    private let limit = 16

    func matchLongestPrefix(for normalized: String) -> (index: Int, prefix: String, blocks: [MarkdownText.Block])? {
        lock.lock()
        defer { lock.unlock() }
        var bestIdx = -1
        var bestLen = -1
        let normBytes = normalized.utf8.count
        for i in 0..<entries.count {
            let p = entries[i].prefix
            let pBytes = p.utf8.count
            if pBytes > bestLen && normBytes >= pBytes && normalized.hasPrefix(p) {
                bestIdx = i
                bestLen = pBytes
            }
        }
        guard bestIdx >= 0 else { return nil }
        let hit = entries[bestIdx]
        return (bestIdx, hit.prefix, hit.blocks)
    }

    func promote(index: Int) {
        lock.lock()
        defer { lock.unlock() }
        guard index > 0 && index < entries.count else { return }
        let item = entries.remove(at: index)
        entries.insert(item, at: 0)
    }

    func store(prefix: String, blocks: [MarkdownText.Block], replacing matchedPrefix: String?) {
        lock.lock()
        defer { lock.unlock() }
        if let matchedPrefix, let idx = entries.firstIndex(where: { $0.prefix == matchedPrefix }) {
            entries.remove(at: idx)
        } else if entries.count >= limit {
            entries.removeLast()
        }
        entries.insert(StreamParseEntry(prefix: prefix, blocks: blocks), at: 0)
    }
}

private let streamParseCache = StreamParseCacheBox()

extension MarkdownText {
    static func hasCachedBlocks(_ src: String) -> Bool {
        parsedCache.object(forKey: src as NSString) != nil
    }

    static func parse(_ src: String, useCache: Bool = true) -> [Block] {
        let cacheKey: NSString? = useCache ? (src as NSString) : nil
        if let cacheKey, let cached = parsedCache.object(forKey: cacheKey) {
            return cached.blocks
        }
        let normalized = src.contains("\r\n") ? src.replacingOccurrences(of: "\r\n", with: "\n") : src
        if !useCache {
            return parseStreaming(normalized)
        }
        let out = parseNormalized(normalized, useCache: true)
        if let cacheKey {
            parsedCache.setObject(ParsedBlocksBox(out), forKey: cacheKey)
        }
        return out
    }

    private static func findSafeStreamingSplitIndex(in normalized: String, from start: String.Index) -> String.Index {
        var pos = start
        var safeSplit = start
        var fenceChar: Character = "\0"
        var fenceLen = 0
        var inMath = false
        var inDetails = false
        let end = normalized.endIndex

        while pos < end {
            guard let nl = normalized[pos..<end].firstIndex(of: "\n") else { break }
            let trimmed = normalized[pos..<nl].trimmingCharacters(in: .whitespaces)
            let nextPos = normalized.index(after: nl)

            if fenceLen > 0 {
                if isFenceClose(trimmed, char: fenceChar, minLen: fenceLen) {
                    fenceLen = 0
                }
            } else if inMath {
                if trimmed.hasSuffix("$$") {
                    inMath = false
                }
            } else if inDetails {
                if hasMatch(rxDetailsClose, in: trimmed) {
                    inDetails = false
                }
            } else if trimmed.isEmpty {
                safeSplit = nextPos
            } else {
                let first = trimmed.first
                if first == "`" || first == "~", let fence = matchFenceStart(trimmed) {
                    fenceChar = fence.char
                    fenceLen = fence.len
                } else if trimmed.hasPrefix("$$") {
                    if !(trimmed.count > 4 && trimmed.hasSuffix("$$")) {
                        inMath = true
                    }
                } else if first == "<", firstRange(rxDetailsOpen, in: trimmed) != nil {
                    if !hasMatch(rxDetailsClose, in: trimmed) {
                        inDetails = true
                    }
                }
            }

            pos = nextPos
        }

        return safeSplit
    }

    private static func parseStreaming(_ normalized: String) -> [Block] {
        let hit = streamParseCache.matchLongestPrefix(for: normalized)
        let baseIdx = hit.map { normalized.index(normalized.startIndex, offsetBy: $0.prefix.count) } ?? normalized.startIndex
        let baseBlocks = hit?.blocks ?? []
        let nextSplit = findSafeStreamingSplitIndex(in: normalized, from: baseIdx)

        var stableBlocks = baseBlocks
        if nextSplit > baseIdx {
            let delta = String(normalized[baseIdx..<nextSplit])
            stableBlocks.append(contentsOf: parseNormalized(delta, useCache: false))
            streamParseCache.store(
                prefix: String(normalized[..<nextSplit]),
                blocks: stableBlocks,
                replacing: hit?.prefix
            )
        } else if let hit {
            streamParseCache.promote(index: hit.index)
        }

        if nextSplit == normalized.endIndex {
            return stableBlocks
        }
        let tail = String(normalized[nextSplit...])
        if tail.isEmpty {
            return stableBlocks
        }
        let tailBlocks = parseNormalized(tail, useCache: false)
        if stableBlocks.isEmpty {
            return tailBlocks
        }
        var combined = stableBlocks
        combined.append(contentsOf: tailBlocks)
        return combined
    }

    private static func parseNormalized(_ normalized: String, useCache: Bool) -> [Block] {
        var out: [Block] = []
        let lines = normalized.components(separatedBy: "\n")
        var i = 0
        var para: [String] = []
        var list: [ListItem] = []

        func flushPara() {
            if !para.isEmpty {
                out.append(.para(para.joined(separator: "\n")))
                para = []
            }
        }
        func flushList() {
            if !list.isEmpty {
                out.append(.list(items: list))
                list = []
            }
        }

        while i < lines.count {
            let line = lines[i]
            let t = line.trimmingCharacters(in: .whitespaces)

            if let fence = matchFenceStart(t) {
                flushPara()
                flushList()
                var body: [String] = []
                i += 1
                while i < lines.count {
                    let ct = lines[i].trimmingCharacters(in: .whitespaces)
                    if isFenceClose(ct, char: fence.char, minLen: fence.len) {
                        i += 1
                        break
                    }
                    body.append(lines[i])
                    i += 1
                }
                out.append(.code(lang: fence.lang, body: body.joined(separator: "\n")))
                continue
            }

            if t.hasPrefix("$$") {
                flushPara()
                flushList()
                if t.count > 4, t.hasSuffix("$$") {
                    let inner = String(t.dropFirst(2).dropLast(2)).trimmingCharacters(in: .whitespaces)
                    out.append(.math(inner))
                    i += 1
                    continue
                }
                var exprLines: [String] = []
                let firstRest = String(t.dropFirst(2)).trimmingCharacters(in: .whitespaces)
                if !firstRest.isEmpty { exprLines.append(firstRest) }
                i += 1
                while i < lines.count {
                    let ct = lines[i].trimmingCharacters(in: .whitespaces)
                    if ct.hasSuffix("$$") {
                        let tail = String(ct.dropLast(2)).trimmingCharacters(in: .whitespaces)
                        if !tail.isEmpty { exprLines.append(tail) }
                        i += 1
                        break
                    }
                    exprLines.append(lines[i])
                    i += 1
                }
                out.append(.math(exprLines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)))
                continue
            }

            if t.first == "<", let dm = firstRange(rxDetailsOpen, in: t) {
                var endLineIdx: Int? = nil
                for k in i..<lines.count {
                    if hasMatch(rxDetailsClose, in: lines[k]) {
                        endLineIdx = k
                        break
                    }
                }
                if let endIdx = endLineIdx {
                    flushPara()
                    flushList()
                    let isOpen = t[dm].lowercased().contains("open")
                    var collected: [String] = []
                    let afterOpen = String(t[dm.upperBound...])
                    if !afterOpen.isEmpty { collected.append(afterOpen) }
                    if endIdx > i {
                        for k in (i + 1)...endIdx { collected.append(lines[k]) }
                    }
                    var rawBlock = collected.joined(separator: "\n")
                    if let closeRange = rawBlock.range(of: "</details>", options: [.caseInsensitive, .backwards]) {
                        rawBlock.removeSubrange(closeRange.lowerBound..<rawBlock.endIndex)
                    }
                    rawBlock = rawBlock.trimmingCharacters(in: .whitespacesAndNewlines)
                    var summary = L.t("mdDetails")
                    var bodyText = rawBlock
                    if let sm = firstRange(rxSummary, in: rawBlock) {
                        var inner = String(rawBlock[sm])
                        if let openR = firstRange(rxSummaryOpen, in: inner) {
                            inner.removeSubrange(openR)
                        }
                        if let closeR = firstRange(rxSummaryClose, in: inner) {
                            inner.removeSubrange(closeR)
                        }
                        inner = inner.trimmingCharacters(in: .whitespacesAndNewlines)
                        if !inner.isEmpty { summary = inner }
                        bodyText.removeSubrange(sm)
                        bodyText = bodyText.trimmingCharacters(in: .whitespacesAndNewlines)
                    }
                    let innerBlocks = bodyText.isEmpty ? [] : parse(bodyText, useCache: useCache)
                    out.append(.details(summary: summary, isOpen: isOpen, body: innerBlocks))
                    i = endIdx + 1
                    continue
                }
            }

            if t.isEmpty {
                flushPara()
                flushList()
                i += 1
                continue
            }

            let firstChar = t.first

            if firstChar == "#", let m = firstRange(rxHeading, in: t) {
                flushPara()
                flushList()
                let level = t[m].filter { $0 == "#" }.count
                out.append(.heading(level: level, text: String(t[m.upperBound...])))
                i += 1
                continue
            }

            if (firstChar == "-" || firstChar == "*" || firstChar == "_"), t.count >= 3, hasMatch(rxRule, in: t) {
                flushPara()
                flushList()
                out.append(.rule)
                i += 1
                continue
            }

            if t.contains("|"), i + 1 < lines.count, let aligns = parseTableAlignments(lines[i + 1]) {
                let headers = splitTableCells(line)
                if !headers.isEmpty {
                    flushPara()
                    flushList()
                    var rows: [[String]] = []
                    i += 2
                    while i < lines.count {
                        let rt = lines[i].trimmingCharacters(in: .whitespaces)
                        if rt.isEmpty || !rt.contains("|") || parseTableAlignments(lines[i]) != nil {
                            break
                        }
                        rows.append(splitTableCells(lines[i]))
                        i += 1
                    }
                    out.append(.table(headers: headers, aligns: aligns, rows: rows))
                    continue
                }
            }

            if firstChar == ">" {
                flushPara()
                flushList()
                var baseLevel = 0
                var qLines: [String] = []
                while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                    var lt = lines[i].trimmingCharacters(in: .whitespaces)
                    var lvl = 0
                    while lt.hasPrefix(">") {
                        lvl += 1
                        lt = String(lt.dropFirst()).trimmingCharacters(in: .whitespaces)
                    }
                    baseLevel = max(baseLevel, lvl)
                    qLines.append(lt)
                    i += 1
                }
                out.append(.quote(level: baseLevel, text: qLines.joined(separator: "\n")))
                continue
            }

            if let item = parseListLine(line) {
                flushPara()
                list.append(item)
                i += 1
                continue
            }

            if firstChar == "[", let fnMatch = parseFootnoteDef(t) {
                flushPara()
                flushList()
                out.append(.footnote(id: fnMatch.id, text: fnMatch.text))
                i += 1
                continue
            }

            if firstChar == "!", let img = parseStandaloneImage(t) {
                flushPara()
                flushList()
                out.append(.image(alt: img.alt, url: img.url))
                i += 1
                continue
            }

            flushList()
            para.append(line)
            i += 1
        }

        flushPara()
        flushList()
        return out
    }

    private static func matchFenceStart(_ t: String) -> (char: Character, len: Int, lang: String)? {
        guard let first = t.first, first == "`" || first == "~" else { return nil }
        var len = 0
        for c in t {
            if c == first { len += 1 } else { break }
        }
        guard len >= 3 else { return nil }
        let rest = String(t.dropFirst(len)).trimmingCharacters(in: .whitespaces)
        return (first, len, rest)
    }

    private static func isFenceClose(_ t: String, char: Character, minLen: Int) -> Bool {
        guard !t.isEmpty else { return false }
        var len = 0
        for c in t {
            if c == char { len += 1 } else { return false }
        }
        return len >= minLen
    }

    private static func splitTableCells(_ line: String) -> [String] {
        var s = line.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("|") { s.removeFirst() }
        if s.hasSuffix("|") && !s.hasSuffix("\\|") { s.removeLast() }
        var cells: [String] = []
        var cur = ""
        let chars = Array(s)
        var i = 0
        while i < chars.count {
            if chars[i] == "\\", i + 1 < chars.count, chars[i + 1] == "|" {
                cur.append("|")
                i += 2
                continue
            }
            if chars[i] == "|" {
                cells.append(cur.trimmingCharacters(in: .whitespaces))
                cur = ""
            } else {
                cur.append(chars[i])
            }
            i += 1
        }
        cells.append(cur.trimmingCharacters(in: .whitespaces))
        return cells
    }

    private static func parseTableAlignments(_ line: String) -> [TableAlign]? {
        let t = line.trimmingCharacters(in: .whitespaces)
        guard t.contains("|") else { return nil }
        let cells = splitTableCells(t)
        guard !cells.isEmpty else { return nil }
        var aligns: [TableAlign] = []
        for c in cells {
            guard hasMatch(rxTableAlign, in: c) else { return nil }
            if c.hasPrefix(":") && c.hasSuffix(":") { aligns.append(.center) }
            else if c.hasSuffix(":") { aligns.append(.right) }
            else { aligns.append(.left) }
        }
        return aligns
    }

    private static func parseListLine(_ line: String) -> ListItem? {
        var indentSpaces = 0
        var idx = line.startIndex
        while idx < line.endIndex {
            let ch = line[idx]
            if ch == " " { indentSpaces += 1 }
            else if ch == "\t" { indentSpaces += 2 }
            else { break }
            idx = line.index(after: idx)
        }
        guard idx < line.endIndex else { return nil }
        let first = line[idx]
        let isUlCandidate = first == "-" || first == "*" || first == "+"
        let isOlCandidate = first.asciiValue.map { $0 >= 48 && $0 <= 57 } ?? false
        guard isUlCandidate || isOlCandidate else { return nil }

        let rest = String(line[idx...])
        let indent = min(4, indentSpaces / 2)

        var marker = "•"
        var body = ""
        if isUlCandidate, let m = firstRange(rxListUl, in: rest) {
            body = String(rest[m.upperBound...])
        } else if isOlCandidate, let m = firstRange(rxListOl, in: rest) {
            let digits = rest[m].prefix { $0.isNumber }
            marker = "\(digits)."
            body = String(rest[m.upperBound...])
        } else {
            return nil
        }

        var task = false
        var checked = false
        if body.first == "[", let tm = firstRange(rxListTask, in: body) {
            task = true
            let markChar = body[body.index(after: body.startIndex)]
            checked = markChar == "x" || markChar == "X"
            body = String(body[tm.upperBound...])
        }
        return ListItem(marker: marker, task: task, checked: checked, indent: indent, text: body)
    }

    private static func parseFootnoteDef(_ t: String) -> (id: String, text: String)? {
        guard t.hasPrefix("[^"), let m = firstRange(rxFootnoteDef, in: t) else { return nil }
        let prefix = String(t[m])
        guard let closeIdx = prefix.firstIndex(of: "]") else { return nil }
        let idStart = prefix.index(prefix.startIndex, offsetBy: 2)
        let id = String(prefix[idStart..<closeIdx])
        let text = String(t[m.upperBound...])
        return (id, text)
    }

    private static func parseStandaloneImage(_ t: String) -> (alt: String, url: String)? {
        guard t.hasPrefix("!["), t.hasSuffix(")"),
              let closeBracket = t.firstIndex(of: "]") else { return nil }
        let afterBracket = t.index(after: closeBracket)
        guard afterBracket < t.endIndex, t[afterBracket] == "(" else { return nil }
        let altStart = t.index(t.startIndex, offsetBy: 2)
        let alt = String(t[altStart..<closeBracket]).trimmingCharacters(in: .whitespaces)
        let urlStart = t.index(after: afterBracket)
        let urlEnd = t.index(before: t.endIndex)
        let rawTarget = String(t[urlStart..<urlEnd]).trimmingCharacters(in: .whitespaces)
        let url = rawTarget.components(separatedBy: .whitespaces).first ?? ""
        guard !url.isEmpty else { return nil }
        return (alt, url)
    }
}
