import Foundation
import SwiftUI

enum SyntaxHighlighter {
    static let maxHighlightBytes = 200 * 1024
    private static let maxCachedLineBytes = 4096

    enum LangFamily: String {
        case python, go, js, swift, kotlin, rust, java, c, shell
        case json, yaml, toml, sql, css, html, dockerfile, makefile, diff, plain
    }

    // MARK: - Language & Preview Kind Inference

    private static let extensionToLanguage: [String: String] = [
        "py": "python", "pyi": "python", "pyw": "python",
        "go": "go",
        "ts": "typescript", "mts": "typescript", "cts": "typescript",
        "tsx": "tsx",
        "js": "javascript", "mjs": "javascript", "cjs": "javascript",
        "jsx": "jsx",
        "swift": "swift",
        "kt": "kotlin", "kts": "kotlin",
        "rs": "rust",
        "java": "java",
        "c": "c", "h": "c",
        "cc": "cpp", "cpp": "cpp", "cxx": "cpp", "hpp": "cpp", "hh": "cpp", "hxx": "cpp",
        "sh": "bash", "bash": "bash", "zsh": "bash", "fish": "bash", "ksh": "bash",
        "json": "json", "jsonc": "json", "jsonl": "json",
        "yaml": "yaml", "yml": "yaml",
        "toml": "toml",
        "sql": "sql",
        "css": "css", "scss": "css", "sass": "css", "less": "css",
        "html": "html", "htm": "html", "xhtml": "html",
        "xml": "xml", "plist": "xml", "storyboard": "xml", "xib": "xml",
        "svg": "svg",
        "diff": "diff", "patch": "diff",
        "md": "markdown", "markdown": "markdown", "mdx": "markdown",
        "csv": "csv", "tsv": "tsv"
    ]

    private static let extensionToKind: [String: String] = [
        "png": "image", "jpg": "image", "jpeg": "image", "gif": "image", "webp": "image",
        "bmp": "image", "ico": "image", "heic": "image", "heif": "image", "avif": "image",
        "svg": "svg",
        "md": "markdown", "markdown": "markdown", "mdx": "markdown",
        "html": "html", "htm": "html", "xhtml": "html",
        "csv": "csv", "tsv": "csv",
        "diff": "diff", "patch": "diff",
        "pdf": "pdf",
        "mp3": "audio", "m4a": "audio", "wav": "audio", "aac": "audio",
        "ogg": "audio", "oga": "audio", "flac": "audio", "opus": "audio",
        "mp4": "video", "m4v": "video", "mov": "video", "webm": "video", "mkv": "video", "avi": "video",
        "py": "code", "pyi": "code", "pyw": "code", "go": "code",
        "ts": "code", "mts": "code", "cts": "code", "tsx": "code",
        "js": "code", "mjs": "code", "cjs": "code", "jsx": "code",
        "swift": "code", "kt": "code", "kts": "code", "rs": "code", "java": "code",
        "c": "code", "h": "code", "cc": "code", "cpp": "code", "cxx": "code",
        "hpp": "code", "hh": "code", "hxx": "code",
        "sh": "code", "bash": "code", "zsh": "code", "fish": "code",
        "json": "code", "jsonc": "code", "yaml": "code", "yml": "code",
        "toml": "code", "sql": "code",
        "css": "code", "scss": "code", "sass": "code", "less": "code",
        "xml": "code", "plist": "code", "mk": "code", "rb": "code",
        "php": "code", "lua": "code", "r": "code"
    ]

    private static let tokenToFamily: [String: LangFamily] = [
        "py": .python, "python": .python, "python3": .python, "pyi": .python,
        "go": .go, "golang": .go,
        "js": .js, "javascript": .js, "jsx": .js, "mjs": .js, "cjs": .js,
        "ts": .js, "typescript": .js, "tsx": .js, "mts": .js, "cts": .js, "node": .js,
        "swift": .swift,
        "kt": .kotlin, "kotlin": .kotlin, "kts": .kotlin,
        "rs": .rust, "rust": .rust,
        "java": .java,
        "c": .c, "h": .c, "cc": .c, "cpp": .c, "cxx": .c, "c++": .c,
        "hpp": .c, "hh": .c, "hxx": .c, "objc": .c, "obj-c": .c,
        "sh": .shell, "bash": .shell, "zsh": .shell, "shell": .shell,
        "console": .shell, "fish": .shell, "ksh": .shell, "powershell": .shell, "pwsh": .shell,
        "json": .json, "jsonc": .json, "jsonl": .json,
        "yaml": .yaml, "yml": .yaml,
        "toml": .toml, "ini": .toml, "cfg": .toml, "conf": .toml,
        "sql": .sql, "sqlite": .sql, "postgres": .sql, "postgresql": .sql, "mysql": .sql,
        "css": .css, "scss": .css, "sass": .css, "less": .css,
        "html": .html, "htm": .html, "xhtml": .html, "xml": .html,
        "svg": .html, "plist": .html, "vue": .html, "svelte": .html,
        "dockerfile": .dockerfile, "docker": .dockerfile,
        "makefile": .makefile, "make": .makefile, "mk": .makefile,
        "diff": .diff, "patch": .diff
    ]

    static func inferLanguage(explicit: String?, path: String = "", name: String = "", kind: String = "") -> String {
        if let explicit = explicit?.trimmingCharacters(in: .whitespacesAndNewlines), !explicit.isEmpty {
            return explicit.lowercased()
        }
        let target = name.isEmpty ? (path as NSString).lastPathComponent : name
        let lower = target.lowercased()
        if lower == "dockerfile" || lower.hasPrefix("dockerfile.") { return "dockerfile" }
        if lower == "makefile" || lower == "gnumakefile" || lower.hasSuffix(".mk") { return "makefile" }
        let ext = (lower as NSString).pathExtension
        if let lang = extensionToLanguage[ext] { return lang }
        switch kind {
        case "diff", "html", "svg": return kind
        default: return ""
        }
    }

    static func inferPreviewKind(kind: String, path: String = "", name: String = "", mimeType: String = "") -> String {
        let k = kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !k.isEmpty && k != "text" { return k }
        let target = name.isEmpty ? (path as NSString).lastPathComponent : name
        let lower = target.lowercased()
        if lower == "dockerfile" || lower.hasPrefix("dockerfile.") || lower == "makefile" || lower == "gnumakefile" {
            return "code"
        }
        let ext = (lower as NSString).pathExtension
        if ext == "xlsx" { return "xlsx" }
        if let resolved = extensionToKind[ext] { return resolved }
        let mime = mimeType.lowercased()
        if mime == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || mime == "application/vnd.ms-excel.sheet.macroenabled.12" { return "xlsx" }
        if mime.hasPrefix("image/svg") { return "svg" }
        if mime.hasPrefix("image/") { return "image" }
        if mime == "text/html" { return "html" }
        if mime == "text/csv" || mime == "text/tab-separated-values" { return "csv" }
        if mime == "application/pdf" { return "pdf" }
        if mime.hasPrefix("audio/") { return "audio" }
        if mime.hasPrefix("video/") { return "video" }
        return k.isEmpty ? "text" : k
    }

    static func family(for lang: String) -> LangFamily {
        if lang.isEmpty { return .plain }
        if let direct = tokenToFamily[lang] { return direct }
        let utf8 = lang.utf8
        var start = utf8.startIndex
        let end = utf8.endIndex
        while start < end && (utf8[start] == 32 || utf8[start] == 9 || utf8[start] == 10 || utf8[start] == 13) {
            start = utf8.index(after: start)
        }
        guard start < end else { return .plain }
        var tokenEnd = start
        var hasUpper = false
        var allASCII = true
        while tokenEnd < end {
            let b = utf8[tokenEnd]
            if b == 32 || b == 9 || b == 10 || b == 13 { break }
            if b >= 65 && b <= 90 { hasUpper = true } else if b >= 128 { allASCII = false }
            tokenEnd = utf8.index(after: tokenEnd)
        }
        if allASCII && !hasUpper {
            return tokenToFamily[String(decoding: utf8[start..<tokenEnd], as: UTF8.self)] ?? .plain
        }
        if allASCII {
            let len = utf8.distance(from: start, to: tokenEnd)
            var lower = [UInt8]()
            lower.reserveCapacity(len)
            var p = start
            while p < tokenEnd {
                let b = utf8[p]
                lower.append((b >= 65 && b <= 90) ? (b &+ 32) : b)
                p = utf8.index(after: p)
            }
            return tokenToFamily[String(decoding: lower, as: UTF8.self)] ?? .plain
        }
        let token = lang
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .split(whereSeparator: { $0.isWhitespace })
            .first
            .map(String.init) ?? ""
        return tokenToFamily[token] ?? .plain
    }

    // MARK: - Cached Platform Colors & Bounded Line Cache

    private struct ResolvedColors {
        let text: PlatformColor
        let keyword: PlatformColor
        let string: PlatformColor
        let number: PlatformColor
        let comment: PlatformColor
        let function: PlatformColor
        let type: PlatformColor
        let attr: PlatformColor
        let diffDelText: PlatformColor
        let diffAddBg: PlatformColor
        let diffDelBg: PlatformColor
        let diffHunkBg: PlatformColor

        init(_ p: Palette) {
            text = PlatformColor(p.text)
            keyword = PlatformColor(p.synKeyword)
            string = PlatformColor(p.synString)
            number = PlatformColor(p.synNumber)
            comment = PlatformColor(p.synComment)
            function = PlatformColor(p.synFunc)
            type = PlatformColor(p.synType)
            attr = PlatformColor(p.synAttr)
            diffDelText = PlatformColor(p.pinkInk)
            diffAddBg = PlatformColor(p.diffAddBg)
            diffDelBg = PlatformColor(p.diffDelBg)
            diffHunkBg = PlatformColor(p.diffHunkBg)
        }

        static let light = ResolvedColors(.light)
        static let dark = ResolvedColors(.dark)

        static func resolved(for p: Palette) -> ResolvedColors {
            p.dark ? .dark : .light
        }
    }

    private final class LineCacheKey: NSObject {
        let line: String
        let language: LangFamily
        let isDark: Bool
        private let precomputedHash: Int

        init(line: String, language: LangFamily, isDark: Bool) {
            self.line = line
            self.language = language
            self.isDark = isDark
            var h = Hasher()
            h.combine(language)
            h.combine(isDark)
            // O(1) bounded prefix/suffix UTF-8 sample hash (matches InlineCacheKey in MarkdownInline.swift);
            // isEqual still verifies full `line == other.line` for collision safety.
            let utf8 = line.utf8
            let n = utf8.count
            h.combine(n)
            let hashed = utf8.withContiguousStorageIfAvailable { buf -> Bool in
                if n <= 64 {
                    h.combine(bytes: UnsafeRawBufferPointer(buf))
                } else {
                    h.combine(bytes: UnsafeRawBufferPointer(start: buf.baseAddress, count: 32))
                    h.combine(bytes: UnsafeRawBufferPointer(start: buf.baseAddress?.advanced(by: n - 32), count: 32))
                }
                return true
            } ?? false
            if !hashed {
                if n <= 64 {
                    h.combine(line)
                } else {
                    for b in utf8.prefix(32) { h.combine(b) }
                    for b in utf8.suffix(32) { h.combine(b) }
                }
            }
            self.precomputedHash = h.finalize()
        }

        override var hash: Int { precomputedHash }

        override func isEqual(_ object: Any?) -> Bool {
            guard let other = object as? LineCacheKey else { return false }
            if self === other { return true }
            return precomputedHash == other.precomputedHash
                && isDark == other.isDark
                && language == other.language
                && line == other.line
        }
    }

    private final class AttributedBox: NSObject {
        let value: AttributedString
        init(_ value: AttributedString) { self.value = value }
    }

    private static let lineCache: NSCache<LineCacheKey, AttributedBox> = {
        let cache = NSCache<LineCacheKey, AttributedBox>()
        cache.countLimit = 4096
        cache.totalCostLimit = 4 * 1024 * 1024
        return cache
    }()

    private static let blockCache: NSCache<LineCacheKey, AttributedBox> = {
        let cache = NSCache<LineCacheKey, AttributedBox>()
        cache.countLimit = 512
        cache.totalCostLimit = 8 * 1024 * 1024
        return cache
    }()

    static func clearCache() {
        lineCache.removeAllObjects()
        blockCache.removeAllObjects()
    }

    // MARK: - Public Highlighting API

    static func highlight(_ source: String, language: String, palette p: Palette) -> AttributedString {
        guard !source.isEmpty else { return AttributedString("") }
        let byteCount = source.utf8.count
        if byteCount > maxHighlightBytes {
            return AttributedString(source)
        }
        let fam = family(for: language)
        if fam == .plain {
            return AttributedString(source)
        }
        let key = LineCacheKey(line: source, language: fam, isDark: p.dark)
        if let cached = blockCache.object(forKey: key) {
            return cached.value
        }
        let rendered = highlightImpl(source, family: fam, colors: .resolved(for: p))
        blockCache.setObject(AttributedBox(rendered), forKey: key, cost: max(1, byteCount * 2))
        return rendered
    }

    static func highlightLine(_ line: String, language: String, palette p: Palette) -> AttributedString {
        guard !line.isEmpty else { return AttributedString("") }
        let fam = family(for: language)
        if fam == .plain {
            return AttributedString(line)
        }
        let byteCount = line.utf8.count
        if byteCount > maxHighlightBytes {
            return AttributedString(line)
        }
        if byteCount <= maxCachedLineBytes {
            let key = LineCacheKey(line: line, language: fam, isDark: p.dark)
            if let cached = lineCache.object(forKey: key) {
                return cached.value
            }
            let rendered = highlightImpl(line, family: fam, colors: .resolved(for: p))
            lineCache.setObject(AttributedBox(rendered), forKey: key, cost: max(1, byteCount * 2))
            return rendered
        }
        return highlightImpl(line, family: fam, colors: .resolved(for: p))
    }

    // MARK: - Single-Pass UTF-16 Tokenizer -> NSMutableAttributedString

    private static func isAllASCII(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
        guard let base = buf.baseAddress else { return true }
        let n = buf.count
        var i = 0
        while i + 8 <= n {
            var w: UInt64 = 0
            memcpy(&w, base.advanced(by: i), 8)
            if (w & 0x8080_8080_8080_8080) != 0 { return false }
            i += 8
        }
        while i < n {
            if (buf[i] & 0x80) != 0 { return false }
            i += 1
        }
        return true
    }

    private static func applyFamily<U: FixedWidthInteger & UnsignedInteger>(
        _ out: NSMutableAttributedString,
        _ buf: UnsafeBufferPointer<U>,
        family fam: LangFamily,
        colors c: ResolvedColors
    ) {
        switch fam {
        case .diff:
            applyDiff(out, buf, colors: c)
        case .html:
            applyHTML(out, buf, colors: c)
        case .json:
            applyJSON(out, buf, colors: c)
        case .yaml, .toml:
            applyConfig(out, buf, family: fam, colors: c)
        case .dockerfile, .makefile:
            applyBuildFile(out, buf, family: fam, colors: c)
        case .css:
            applyCSS(out, buf, colors: c)
        default:
            applyCode(out, buf, family: fam, colors: c)
        }
    }

    private static func highlightImpl(_ source: String, family fam: LangFamily, colors c: ResolvedColors) -> AttributedString {
        guard !source.isEmpty else { return AttributedString("") }
        let out = NSMutableAttributedString(string: source, attributes: [.foregroundColor: c.text])
        out.beginEditing()
        let usedUTF8 = source.utf8.withContiguousStorageIfAvailable { buf -> Bool in
            guard !buf.isEmpty else { return true }
            guard isAllASCII(buf) else { return false }
            applyFamily(out, buf, family: fam, colors: c)
            return true
        } ?? false
        if !usedUTF8 {
            let units = Array(source.utf16)
            units.withUnsafeBufferPointer { buf in
                applyFamily(out, buf, family: fam, colors: c)
            }
        }
        out.endEditing()
        return AttributedString(out)
    }

    // MARK: - ASCII/UTF-16 Fast Predicates

    @inline(__always) private static func setFG(_ out: NSMutableAttributedString, _ start: Int, _ end: Int, _ color: PlatformColor) {
        if start < end {
            out.addAttribute(.foregroundColor, value: color, range: NSRange(location: start, length: end - start))
        }
    }

    @inline(__always) private static func setColors(_ out: NSMutableAttributedString, _ start: Int, _ end: Int, fg: PlatformColor, bg: PlatformColor) {
        if start < end {
            out.addAttributes([.foregroundColor: fg, .backgroundColor: bg], range: NSRange(location: start, length: end - start))
        }
    }

    @inline(__always) private static func isDigit<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> Bool { u >= 48 && u <= 57 }
    @inline(__always) private static func isUpper<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> Bool { u >= 65 && u <= 90 }
    @inline(__always) private static func isLower<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> Bool { u >= 97 && u <= 122 }
    @inline(__always) private static func isLetter<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> Bool { isUpper(u) || isLower(u) }
    @inline(__always) private static func isIdentPart<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> Bool { isLetter(u) || isDigit(u) || u == 95 }
    @inline(__always) private static func isHex<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> Bool { isDigit(u) || (u >= 65 && u <= 70) || (u >= 97 && u <= 102) }
    @inline(__always) private static func isHSpace<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> Bool { u == 32 || u == 9 }

    @inline(__always) private static func matches<U: FixedWidthInteger & UnsignedInteger>(_ buf: UnsafeBufferPointer<U>, at idx: Int, ascii: StaticString) -> Bool {
        let len = ascii.utf8CodeUnitCount
        guard idx + len <= buf.count else { return false }
        return ascii.withUTF8Buffer { pat in
            for k in 0..<len {
                if buf[idx + k] != U(pat[k]) { return false }
            }
            return true
        }
    }

    @inline(__always) private static func findByte<U: FixedWidthInteger & UnsignedInteger>(_ buf: UnsafeBufferPointer<U>, _ needle: U, from: Int, to: Int) -> Int {
        if U.bitWidth == 8, from < to, let base = buf.baseAddress {
            let raw = UnsafeRawPointer(base).advanced(by: from)
            guard let hit = memchr(raw, Int32(truncatingIfNeeded: needle), to - from) else { return to }
            return UnsafeRawPointer(hit) - UnsafeRawPointer(base)
        }
        var i = from
        while i < to {
            if buf[i] == needle { return i }
            i += 1
        }
        return to
    }

    private static func findASCII<U: FixedWidthInteger & UnsignedInteger>(_ buf: UnsafeBufferPointer<U>, _ ascii: StaticString, from: Int) -> Int? {
        let len = ascii.utf8CodeUnitCount
        guard from + len <= buf.count else { return nil }
        return ascii.withUTF8Buffer { pat -> Int? in
            let first = U(pat[0])
            let limit = buf.count - len
            if U.bitWidth == 8, let base = buf.baseAddress, let patBase = pat.baseAddress {
                let rawBase = UnsafeRawPointer(base)
                let needle = Int32(patBase[0])
                var pos = from
                while pos <= limit {
                    guard let hit = memchr(rawBase.advanced(by: pos), needle, limit - pos + 1) else { return nil }
                    let idx = UnsafeRawPointer(hit) - rawBase
                    if len == 1 || memcmp(hit.advanced(by: 1), patBase.advanced(by: 1), len - 1) == 0 {
                        return idx + len
                    }
                    pos = idx + 1
                }
                return nil
            }
            var i = from
            while i <= limit {
                if buf[i] == first {
                    var ok = true
                    for k in 1..<len {
                        if buf[i + k] != U(pat[k]) { ok = false; break }
                    }
                    if ok { return i + len }
                }
                i += 1
            }
            return nil
        }
    }

    @inline(__always) private static func asciiLower<U: FixedWidthInteger & UnsignedInteger>(_ u: U) -> U {
        (u >= 65 && u <= 90) ? (u &+ 32) : u
    }

    /// Zero-allocation ASCII keyword table bucketed by length for UTF-16 token buffers.
    private struct KeywordTable {
        let minLen: Int
        let maxLen: Int
        let caseInsensitive: Bool
        /// Flat buckets indexed by `len - minLen`; each entry is `len` ASCII bytes.
        private let buckets: [[UInt8]]
        private let lengths: [Int]

        init(_ words: Set<String>, caseInsensitive: Bool = false) {
            self.caseInsensitive = caseInsensitive
            var lo = Int.max
            var hi = 0
            for w in words where !w.isEmpty {
                let n = w.utf8.count
                if n < lo { lo = n }
                if n > hi { hi = n }
            }
            if lo > hi {
                self.minLen = 0
                self.maxLen = -1
                self.buckets = []
                self.lengths = []
                return
            }
            self.minLen = lo
            self.maxLen = hi
            let bucketCount = hi - lo + 1
            var b = Array(repeating: [UInt8](), count: bucketCount)
            var l = Array(repeating: 0, count: bucketCount)
            for w in words where !w.isEmpty {
                let bytes = Array(w.utf8)
                let idx = bytes.count - lo
                if caseInsensitive {
                    for byte in bytes {
                        b[idx].append((byte >= 65 && byte <= 90) ? (byte &+ 32) : byte)
                    }
                } else {
                    b[idx].append(contentsOf: bytes)
                }
                l[idx] = bytes.count
            }
            self.buckets = b
            self.lengths = l
        }

        @inline(__always)
        func contains<U: FixedWidthInteger & UnsignedInteger>(_ buf: UnsafeBufferPointer<U>, start: Int, end: Int) -> Bool {
            let len = end - start
            guard len >= minLen && len <= maxLen else { return false }
            let bucket = buckets[len - minLen]
            let count = bucket.count
            guard count > 0 else { return false }
            let first = caseInsensitive ? asciiLower(buf[start]) : buf[start]
            var offset = 0
            while offset < count {
                if U(bucket[offset]) == first {
                    var match = true
                    var k = 1
                    while k < len {
                        let ch = caseInsensitive ? asciiLower(buf[start + k]) : buf[start + k]
                        if ch != U(bucket[offset + k]) { match = false; break }
                        k += 1
                    }
                    if match { return true }
                }
                offset += len
            }
            return false
        }
    }

    // MARK: - Scanners

    private static func applyDiff<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, colors c: ResolvedColors) {
        let count = buf.count
        var idx = 0
        while idx < count {
            let lineEnd = findByte(buf, 10 /* \n */, from: idx, to: count)
            if idx < lineEnd {
                let first = buf[idx]
                if matches(buf, at: idx, ascii: "@@") {
                    setColors(out, idx, lineEnd, fg: c.function, bg: c.diffHunkBg)
                } else if matches(buf, at: idx, ascii: "+++") || matches(buf, at: idx, ascii: "---")
                    || matches(buf, at: idx, ascii: "diff ") || matches(buf, at: idx, ascii: "index ") {
                    setFG(out, idx, lineEnd, c.comment)
                } else if first == 43 /* + */ {
                    setColors(out, idx, lineEnd, fg: c.string, bg: c.diffAddBg)
                } else if first == 45 /* - */ {
                    setColors(out, idx, lineEnd, fg: c.diffDelText, bg: c.diffDelBg)
                }
            }
            idx = lineEnd + 1
        }
    }

    private static func applyHTML<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, colors c: ResolvedColors) {
        let count = buf.count
        var i = 0
        while i < count {
            if buf[i] == 60 /* < */ {
                if matches(buf, at: i, ascii: "<!--") {
                    let close = findASCII(buf, "-->", from: i + 4) ?? count
                    setFG(out, i, close, c.comment)
                    i = close
                    continue
                }
                let tagStart = i
                var j = i + 1
                if j < count && (buf[j] == 47 || buf[j] == 33 || buf[j] == 63) { // / ! ?
                    j += 1
                }
                let nameStart = j
                while j < count && (isLetter(buf[j]) || isDigit(buf[j]) || buf[j] == 45 || buf[j] == 95 || buf[j] == 58) {
                    j += 1
                }
                if nameStart < j {
                    setFG(out, tagStart, j, c.keyword)
                }
                while j < count && buf[j] != 62 /* > */ {
                    let u = buf[j]
                    if u == 34 || u == 39 { // " '
                        let q = u
                        let s = j
                        j += 1
                        while j < count && buf[j] != q { j += 1 }
                        if j < count { j += 1 }
                        setFG(out, s, j, c.string)
                    } else if isLetter(u) || u == 95 || u == 64 || u == 58 { // _ @ :
                        let s = j
                        while j < count && (isLetter(buf[j]) || isDigit(buf[j]) || buf[j] == 45 || buf[j] == 95 || buf[j] == 58 || buf[j] == 46 || buf[j] == 64) {
                            j += 1
                        }
                        setFG(out, s, j, c.attr)
                    } else {
                        j += 1
                    }
                }
                if j < count {
                    setFG(out, j, j + 1, c.keyword)
                    j += 1
                }
                i = j
            } else {
                i += 1
            }
        }
    }

    private static func applyJSON<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, colors c: ResolvedColors) {
        let count = buf.count
        var i = 0
        while i < count {
            let u = buf[i]
            if u == 34 /* " */ {
                let s = i
                i = scanString(buf, from: i, quote: 34, allowEscape: true, limit: count)
                var k = i
                while k < count && isHSpace(buf[k]) { k += 1 }
                let isKey = k < count && buf[k] == 58 /* : */
                setFG(out, s, i, isKey ? c.function : c.string)
            } else if u == 47 && i + 1 < count && buf[i + 1] == 47 { // //
                let lineEnd = findByte(buf, 10, from: i, to: count)
                setFG(out, i, lineEnd, c.comment)
                i = lineEnd
            } else if isDigit(u) || (u == 45 && i + 1 < count && isDigit(buf[i + 1])) {
                let s = i
                i = scanNumber(buf, from: i, limit: count)
                setFG(out, s, i, c.number)
            } else if isLetter(u) {
                let s = i
                while i < count && isLetter(buf[i]) { i += 1 }
                let len = i - s
                if (len == 4 && (matches(buf, at: s, ascii: "true") || matches(buf, at: s, ascii: "null")))
                    || (len == 5 && matches(buf, at: s, ascii: "false")) {
                    setFG(out, s, i, c.keyword)
                }
            } else {
                i += 1
            }
        }
    }

    private static func applyConfig<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, family: LangFamily, colors c: ResolvedColors) {
        let count = buf.count
        let sep: U = (family == .toml) ? 61 /* = */ : 58 /* : */
        var i = 0
        while i < count {
            let lineEnd = findByte(buf, 10, from: i, to: count)
            var cursor = i
            while cursor < lineEnd && isHSpace(buf[cursor]) { cursor += 1 }
            if cursor < lineEnd {
                if buf[cursor] == 35 /* # */ {
                    setFG(out, cursor, lineEnd, c.comment)
                } else if family == .toml && buf[cursor] == 91 /* [ */ {
                    let close = findByte(buf, 93 /* ] */, from: cursor, to: lineEnd)
                    setFG(out, cursor, close < lineEnd ? close + 1 : lineEnd, c.type)
                } else {
                    if family == .yaml && buf[cursor] == 45 /* - */ && cursor + 1 < lineEnd && buf[cursor + 1] == 32 {
                        cursor += 2
                    }
                    let keyStart = cursor
                    var foundSep = -1
                    var scan = cursor
                    while scan < lineEnd {
                        let ch = buf[scan]
                        if ch == 34 || ch == 39 || ch == 35 { break } // " ' #
                        if ch == sep { foundSep = scan; break }
                        scan += 1
                    }
                    if foundSep >= 0 {
                        setFG(out, keyStart, foundSep, c.function)
                        applyConfigValue(out, buf, from: foundSep + 1, to: lineEnd, colors: c)
                    } else {
                        applyConfigValue(out, buf, from: cursor, to: lineEnd, colors: c)
                    }
                }
            }
            i = lineEnd + 1
        }
    }

    private static func applyConfigValue<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, from: Int, to: Int, colors c: ResolvedColors) {
        var i = from
        while i < to {
            let u = buf[i]
            if u == 35 /* # */ {
                setFG(out, i, to, c.comment)
                return
            } else if u == 34 || u == 39 {
                let s = i
                i = scanString(buf, from: i, quote: u, allowEscape: u == 34, limit: to)
                setFG(out, s, i, c.string)
            } else if isDigit(u) {
                let s = i
                i = scanNumber(buf, from: i, limit: to)
                setFG(out, s, i, c.number)
            } else if isLetter(u) {
                let s = i
                while i < to && isIdentPart(buf[i]) { i += 1 }
                if configKeywordTable.contains(buf, start: s, end: i) {
                    setFG(out, s, i, c.keyword)
                }
            } else {
                i += 1
            }
        }
    }

    private static func applyBuildFile<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, family: LangFamily, colors c: ResolvedColors) {
        let count = buf.count
        var i = 0
        while i < count {
            let lineEnd = findByte(buf, 10, from: i, to: count)
            var cursor = i
            while cursor < lineEnd && isHSpace(buf[cursor]) { cursor += 1 }
            if cursor < lineEnd {
                if buf[cursor] == 35 /* # */ {
                    setFG(out, cursor, lineEnd, c.comment)
                } else if family == .dockerfile {
                    let s = cursor
                    var k = cursor
                    while k < lineEnd && isLetter(buf[k]) { k += 1 }
                    if dockerKeywordTable.contains(buf, start: s, end: k) {
                        setFG(out, s, k, c.keyword)
                    }
                    applyConfigValue(out, buf, from: k, to: lineEnd, colors: c)
                } else {
                    let colon = findByte(buf, 58 /* : */, from: cursor, to: lineEnd)
                    if colon < lineEnd {
                        setFG(out, cursor, colon, c.function)
                    }
                }
            }
            i = lineEnd + 1
        }
    }

    private static func applyCSS<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, colors c: ResolvedColors) {
        let count = buf.count
        var i = 0
        while i < count {
            let u = buf[i]
            if u == 47 && i + 1 < count && buf[i + 1] == 42 { // /*
                let close = findASCII(buf, "*/", from: i + 2) ?? count
                setFG(out, i, close, c.comment)
                i = close
            } else if u == 34 || u == 39 {
                let s = i
                i = scanString(buf, from: i, quote: u, allowEscape: true, limit: count)
                setFG(out, s, i, c.string)
            } else if u == 35 /* # */ {
                let s = i
                i += 1
                while i < count && isHex(buf[i]) { i += 1 }
                if i - s >= 4 { setFG(out, s, i, c.number) }
            } else if u == 64 /* @ */ {
                let s = i
                i += 1
                while i < count && (isLetter(buf[i]) || buf[i] == 45) { i += 1 }
                setFG(out, s, i, c.keyword)
            } else if isDigit(u) {
                let s = i
                i = scanNumber(buf, from: i, limit: count)
                while i < count && (isLetter(buf[i]) || buf[i] == 37 /* % */) { i += 1 }
                setFG(out, s, i, c.number)
            } else if isLetter(u) || u == 45 /* - */ {
                let s = i
                while i < count && (isIdentPart(buf[i]) || buf[i] == 45) { i += 1 }
                var k = i
                while k < count && buf[k] == 32 { k += 1 }
                if k < count && buf[k] == 58 /* : */ { setFG(out, s, i, c.function) }
            } else {
                i += 1
            }
        }
    }

    private static func applyCode<U: FixedWidthInteger & UnsignedInteger>(_ out: NSMutableAttributedString, _ buf: UnsafeBufferPointer<U>, family: LangFamily, colors c: ResolvedColors) {
        let count = buf.count
        let keywords = keywordTables[family]
        let usesHashComment = (family == .python || family == .shell)
        let usesSlashComment = (family != .python && family != .sql)
        let usesDashComment = (family == .sql)
        let usesBacktick = (family == .js || family == .go || family == .sql)
        let usesAtAttr = (family == .swift || family == .python || family == .kotlin || family == .java || family == .js)
        let uppercaseIsType = (family != .sql && family != .shell)
        var i = 0
        while i < count {
            let u = buf[i]
            if usesSlashComment && u == 47 /* / */ && i + 1 < count {
                let next = buf[i + 1]
                if next == 47 { // line comment
                    let lineEnd = findByte(buf, 10, from: i, to: count)
                    setFG(out, i, lineEnd, c.comment)
                    i = lineEnd
                    continue
                }
                if next == 42 { // block comment
                    let close = findASCII(buf, "*/", from: i + 2) ?? count
                    setFG(out, i, close, c.comment)
                    i = close
                    continue
                }
            }
            if usesHashComment && u == 35 /* # */ {
                let lineEnd = findByte(buf, 10, from: i, to: count)
                setFG(out, i, lineEnd, c.comment)
                i = lineEnd
                continue
            }
            if usesDashComment && u == 45 && i + 1 < count && buf[i + 1] == 45 {
                let lineEnd = findByte(buf, 10, from: i, to: count)
                setFG(out, i, lineEnd, c.comment)
                i = lineEnd
                continue
            }
            if family == .python && (u == 34 || u == 39) && i + 2 < count && buf[i + 1] == u && buf[i + 2] == u {
                let close = findASCII(buf, u == 34 ? "\"\"\"" : "'''", from: i + 3) ?? count
                setFG(out, i, close, c.string)
                i = close
                continue
            }
            if u == 34 || u == 39 || (usesBacktick && u == 96 /* ` */) {
                let s = i
                i = scanString(buf, from: i, quote: u, allowEscape: u != 96, limit: count)
                setFG(out, s, i, c.string)
                continue
            }
            if usesAtAttr && u == 64 /* @ */ {
                let s = i
                i += 1
                while i < count && isIdentPart(buf[i]) { i += 1 }
                if i - s > 1 { setFG(out, s, i, c.attr) }
                continue
            }
            if family == .shell && u == 36 /* $ */ {
                let s = i
                i += 1
                if i < count && buf[i] == 123 /* { */ {
                    let close = findByte(buf, 125 /* } */, from: i, to: count)
                    let end = close < count ? close + 1 : count
                    setFG(out, s, end, c.attr)
                    i = end
                } else {
                    while i < count && isIdentPart(buf[i]) { i += 1 }
                    if i - s > 1 { setFG(out, s, i, c.attr) }
                }
                continue
            }
            if isDigit(u) {
                let prevIsIdent = i > 0 && (isLetter(buf[i - 1]) || buf[i - 1] == 95)
                let s = i
                i = scanNumber(buf, from: i, limit: count)
                if !prevIsIdent { setFG(out, s, i, c.number) }
                continue
            }
            if isLetter(u) || u == 95 /* _ */ {
                let s = i
                while i < count && isIdentPart(buf[i]) { i += 1 }
                if let keywords, keywords.contains(buf, start: s, end: i) {
                    setFG(out, s, i, c.keyword)
                } else if i < count && buf[i] == 40 /* ( */ {
                    setFG(out, s, i, c.function)
                } else if uppercaseIsType && isUpper(u) {
                    setFG(out, s, i, c.type)
                }
                continue
            }
            i += 1
        }
    }

    private static func scanString<U: FixedWidthInteger & UnsignedInteger>(_ buf: UnsafeBufferPointer<U>, from start: Int, quote: U, allowEscape: Bool, limit: Int) -> Int {
        var i = start + 1
        while i < limit {
            let u = buf[i]
            if allowEscape && u == 92 /* \ */ {
                i = min(limit, i + 2)
                continue
            }
            if u == quote { return i + 1 }
            if u == 10 && quote != 96 { return i }
            i += 1
        }
        return limit
    }

    private static func scanNumber<U: FixedWidthInteger & UnsignedInteger>(_ buf: UnsafeBufferPointer<U>, from start: Int, limit: Int) -> Int {
        var i = start
        if buf[i] == 45 /* - */ { i += 1 }
        if i < limit && buf[i] == 48 /* 0 */ && i + 1 < limit {
            let next = buf[i + 1]
            if next == 120 || next == 88 || next == 98 || next == 66 || next == 111 || next == 79 { // x X b B o O
                i += 2
                while i < limit && (isHex(buf[i]) || buf[i] == 95) { i += 1 }
                return i
            }
        }
        while i < limit && (isDigit(buf[i]) || buf[i] == 46 || buf[i] == 95) { i += 1 }
        if i < limit && (buf[i] == 101 || buf[i] == 69) { // e E
            i += 1
            if i < limit && (buf[i] == 43 || buf[i] == 45) { i += 1 }
            while i < limit && isDigit(buf[i]) { i += 1 }
        }
        return i
    }

    // MARK: - Precomputed Keyword Tables

    private static let configKeywords: Set<String> = ["true", "false", "null", "none", "yes", "no"]
    private static let configKeywordTable = KeywordTable(configKeywords, caseInsensitive: true)

    private static let dockerKeywords: Set<String> = [
        "FROM", "AS", "RUN", "CMD", "LABEL", "EXPOSE", "ENV", "ADD", "COPY",
        "ENTRYPOINT", "VOLUME", "USER", "WORKDIR", "ARG", "ONBUILD", "STOPSIGNAL", "HEALTHCHECK", "SHELL"
    ]
    private static let dockerKeywordTable = KeywordTable(dockerKeywords, caseInsensitive: true)

    private static let commonControl: Set<String> = ["if", "else", "for", "while", "return", "break", "continue", "true", "false"]
    private static let commonOOP: Set<String> = ["class", "interface", "enum", "public", "private", "protected", "static", "this", "super", "new", "null", "try", "catch", "finally", "throw", "switch", "case", "default", "do", "import"]

    private static let keywordSets: [LangFamily: Set<String>] = [
        .python: commonControl.union([
            "def", "class", "import", "from", "as", "elif", "try", "except", "finally", "with", "yield",
            "lambda", "pass", "in", "is", "not", "and", "or", "True", "False", "None",
            "async", "await", "raise", "global", "nonlocal", "assert", "del"
        ]),
        .go: commonControl.union([
            "package", "import", "func", "var", "const", "type", "struct", "interface", "map", "chan",
            "go", "defer", "select", "case", "default", "range", "switch", "fallthrough", "nil", "iota"
        ]),
        .js: commonControl.union(commonOOP).union([
            "export", "from", "function", "const", "let", "var", "extends", "implements", "type",
            "async", "await", "yield", "typeof", "instanceof", "in", "of", "undefined", "as", "readonly"
        ]),
        .swift: commonControl.union([
            "import", "struct", "class", "enum", "protocol", "extension", "func", "var", "let",
            "guard", "switch", "case", "default", "in", "repeat", "do", "try", "catch", "throw",
            "throws", "rethrows", "async", "await", "actor", "some", "any", "where", "as", "is",
            "nil", "self", "Self", "super", "private", "fileprivate", "internal", "public", "open",
            "static", "mutating", "override", "final", "weak", "unowned", "defer", "init", "deinit", "typealias"
        ]),
        .kotlin: commonControl.union(commonOOP).union([
            "package", "fun", "val", "var", "object", "data", "sealed", "override", "open",
            "abstract", "internal", "when", "in", "is", "as", "suspend", "companion", "init"
        ]),
        .rust: commonControl.union([
            "fn", "let", "mut", "const", "static", "struct", "enum", "trait", "impl", "pub",
            "use", "mod", "crate", "super", "self", "Self", "match", "in", "loop",
            "async", "await", "move", "ref", "where", "as", "unsafe", "type", "extern", "dyn"
        ]),
        .java: commonControl.union(commonOOP).union([
            "package", "extends", "implements", "final", "abstract", "void", "throws",
            "boolean", "int", "long", "double", "float", "byte", "short", "char", "var", "record", "sealed"
        ]),
        .c: commonControl.union([
            "include", "define", "ifdef", "ifndef", "endif", "switch", "case", "default", "do",
            "struct", "union", "enum", "typedef", "static", "extern", "const", "volatile", "inline",
            "void", "char", "short", "int", "long", "float", "double", "signed", "unsigned", "bool",
            "NULL", "nullptr", "class", "template", "typename", "namespace", "using", "auto",
            "public", "private", "protected", "virtual", "override", "new", "delete", "sizeof"
        ]),
        .shell: commonControl.union([
            "then", "elif", "fi", "in", "do", "done", "until", "case", "esac", "function",
            "exit", "export", "local", "readonly", "set", "unset", "source", "echo", "printf",
            "cd", "pwd", "ls", "mkdir", "rm", "cp", "mv", "grep", "sed", "awk", "curl"
        ]),
        .sql: [
            "SELECT", "FROM", "WHERE", "INSERT", "INTO", "VALUES", "UPDATE", "SET", "DELETE",
            "CREATE", "TABLE", "ALTER", "DROP", "INDEX", "VIEW", "JOIN", "LEFT", "RIGHT",
            "INNER", "OUTER", "FULL", "ON", "AS", "AND", "OR", "NOT", "NULL", "IS", "IN",
            "EXISTS", "BETWEEN", "LIKE", "ORDER", "BY", "GROUP", "HAVING", "LIMIT", "OFFSET",
            "DISTINCT", "UNION", "ALL", "CASE", "WHEN", "THEN", "ELSE", "END", "ASC", "DESC",
            "PRIMARY", "KEY", "FOREIGN", "REFERENCES", "DEFAULT", "CONSTRAINT", "BEGIN", "COMMIT", "ROLLBACK"
        ]
    ]

    private static let keywordTables: [LangFamily: KeywordTable] = {
        var out: [LangFamily: KeywordTable] = [:]
        out.reserveCapacity(keywordSets.count)
        for (fam, words) in keywordSets {
            out[fam] = KeywordTable(words, caseInsensitive: fam == .sql)
        }
        return out
    }()

    // MARK: - JSON, CSV & SVG Helpers

    static func prettyPrintJSON(_ text: String) -> String? {
        guard let data = text.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data, options: [.fragmentsAllowed]),
              let formatted = try? JSONSerialization.data(withJSONObject: obj, options: [.prettyPrinted, .sortedKeys]),
              let result = String(data: formatted, encoding: .utf8) else {
            return nil
        }
        return result
    }

    static func parseCSV(_ text: String, delimiter: Character) -> [[String]] {
        guard let delimByte = delimiter.asciiValue else {
            return parseCSVFallback(text, delimiter: delimiter)
        }
        if let rows = text.utf8.withContiguousStorageIfAvailable({ buf in
            parseCSVBytes(buf, delimByte: delimByte)
        }) {
            return rows
        }
        return Array(text.utf8).withUnsafeBufferPointer { buf in
            parseCSVBytes(buf, delimByte: delimByte)
        }
    }

    private static func parseCSVBytes(_ bytes: UnsafeBufferPointer<UInt8>, delimByte: UInt8) -> [[String]] {
        let count = bytes.count
        var rows: [[String]] = []
        var row: [String] = []
        var expectedCols = 0
        var scratch: [UInt8] = []
        var usingScratch = false
        var fieldStart = 0
        var inQuotes = false
        var i = 0

        @inline(__always) func flushField(end: Int) -> String {
            if usingScratch {
                let s = String(decoding: scratch, as: UTF8.self)
                scratch.removeAll(keepingCapacity: true)
                usingScratch = false
                return s
            }
            return fieldStart < end ? String(decoding: UnsafeBufferPointer(rebasing: bytes[fieldStart..<end]), as: UTF8.self) : ""
        }

        while i < count {
            let b = bytes[i]
            if inQuotes {
                if b == 34 /* " */ {
                    if i + 1 < count && bytes[i + 1] == 34 {
                        if !usingScratch {
                            scratch.append(contentsOf: bytes[fieldStart..<i])
                            usingScratch = true
                        }
                        scratch.append(34)
                        i += 2
                        continue
                    }
                    if !usingScratch {
                        scratch.append(contentsOf: bytes[fieldStart..<i])
                        usingScratch = true
                    }
                    inQuotes = false
                } else if usingScratch {
                    scratch.append(b)
                }
            } else {
                if b == 34 && !usingScratch && fieldStart == i {
                    inQuotes = true
                    fieldStart = i + 1
                } else if b == delimByte {
                    row.append(flushField(end: i))
                    fieldStart = i + 1
                } else if b == 13 || b == 10 { // \r or \n
                    row.append(flushField(end: i))
                    if b == 13 && i + 1 < count && bytes[i + 1] == 10 { i += 1 }
                    fieldStart = i + 1
                    if !row.allSatisfy({ $0.isEmpty }) || !rows.isEmpty {
                        if expectedCols == 0 { expectedCols = row.count }
                        rows.append(row)
                    }
                    row = []
                    if expectedCols > 0 { row.reserveCapacity(expectedCols) }
                } else if usingScratch {
                    scratch.append(b)
                }
            }
            i += 1
        }
        if usingScratch || fieldStart < count || !row.isEmpty {
            row.append(flushField(end: count))
            rows.append(row)
        }
        return rows
    }

    private static func parseCSVFallback(_ text: String, delimiter: Character) -> [[String]] {
        var rows: [[String]] = []
        var row: [String] = []
        var field = ""
        var inQuotes = false
        let chars = Array(text)
        var i = 0
        while i < chars.count {
            let c = chars[i]
            if inQuotes {
                if c == "\"" {
                    if i + 1 < chars.count && chars[i + 1] == "\"" {
                        field.append("\""); i += 2; continue
                    }
                    inQuotes = false
                } else {
                    field.append(c)
                }
            } else if c == "\"" && field.isEmpty {
                inQuotes = true
            } else if c == delimiter {
                row.append(field); field = ""
            } else if c == "\r" || c == "\n" {
                if c == "\r" && i + 1 < chars.count && chars[i + 1] == "\n" { i += 1 }
                row.append(field); field = ""
                if !row.allSatisfy({ $0.isEmpty }) || !rows.isEmpty { rows.append(row) }
                row = []
            } else {
                field.append(c)
            }
            i += 1
        }
        if !field.isEmpty || !row.isEmpty {
            row.append(field); rows.append(row)
        }
        return rows
    }

    static func wrapSVGInHTML(_ svg: String, dark: Bool) -> String {
        let a = dark ? "#262628" : "#f0f0f2"
        let b = dark ? "#1c1c1e" : "#ffffff"
        return """
        <!doctype html>
        <html>
        <head>
        <meta name="viewport" content="width=device-width,initial-scale=1">
        <style>
        html,body{margin:0;padding:16px;min-height:100vh;box-sizing:border-box;display:flex;align-items:center;justify-content:center;
        background-color:\(b);
        background-image:linear-gradient(45deg,\(a) 25%,transparent 25%),linear-gradient(-45deg,\(a) 25%,transparent 25%),linear-gradient(45deg,transparent 75%,\(a) 75%),linear-gradient(-45deg,transparent 75%,\(a) 75%);
        background-size:20px 20px;background-position:0 0,0 10px,10px -10px,-10px 0;}
        svg{max-width:100%;max-height:85vh;height:auto;}
        </style>
        </head>
        <body>\(svg)</body>
        </html>
        """
    }
}
