import Foundation

enum PastedTextFormat: String, Equatable, Hashable, Sendable {
    case markdown = "md"
    case plainText = "txt"

    var fileExtension: String { rawValue }

    var mimeType: String {
        switch self {
        case .markdown: return "text/markdown"
        case .plainText: return "text/plain"
        }
    }

    var badgeLabel: String {
        switch self {
        case .markdown: return "MD"
        case .plainText: return "TXT"
        }
    }
}

enum PastedTextAttachmentPolicy {
    static let pasteToAttachmentThreshold = 4_000
    static let composerRevertMaxChars = 24_000
    static let pasteOverflowMinChars = 200
    static let maxTextPreviewChars = 200_000
    static let maxTextAttachmentBytes = 50 * 1024 * 1024
    static let draftPersistMaxChars = 64_000
    static let mentionScanMaxChars = 256

    private static let detectMaxSampleChars = 16_000
    private static let detectMaxSampleLines = 200
    private static let slugMaxLength = 36

    private static let previewableTextExtensions: Set<String> = [
        "txt", "md", "markdown", "mdown", "mkd", "mdx",
        "log", "csv", "tsv", "json", "jsonl", "ndjson",
        "yaml", "yml", "toml", "ini", "cfg", "conf", "env",
        "xml", "svg", "css", "scss", "less",
        "js", "jsx", "ts", "tsx", "mjs", "cjs",
        "swift", "kt", "kts", "java", "go", "rs", "py", "rb", "php",
        "c", "cc", "cpp", "cxx", "h", "hpp", "cs", "sh", "bash", "zsh", "fish",
        "sql", "graphql", "gql", "proto", "dockerfile", "makefile", "diff", "patch"
    ]

    private static let markdownExtensions: Set<String> = [
        "md", "markdown", "mdown", "mkd", "mdx"
    ]

    private static let htmlExtensions: Set<String> = [
        "html", "htm", "xhtml"
    ]

    private static let previewableApplicationMimes: Set<String> = [
        "application/json",
        "application/xml",
        "application/javascript",
        "application/x-javascript",
        "application/typescript",
        "application/yaml",
        "application/x-yaml",
        "application/toml",
        "application/sql",
        "application/x-sh",
        "application/markdown"
    ]

    // Compiled regexes (thread-safe immutable NSRegularExpression instances).
    private static let yamlKeyRegex = try! NSRegularExpression(pattern: #"^[A-Za-z0-9_.-]+\s*:\s*.*"#)
    private static let atxHeadingRegex = try! NSRegularExpression(pattern: #"^\s{0,3}#{1,6}[ \t]+\S"#)
    private static let tableMultiColDelimRegex = try! NSRegularExpression(pattern: #"^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$"#)
    private static let tableSingleColDelimRegex = try! NSRegularExpression(pattern: #"^\s*\|\s*:?-{3,}:?\s*\|\s*$"#)
    private static let taskListRegex = try! NSRegularExpression(pattern: #"^\s*[-*+][ \t]+\[[ xX]\][ \t]+\S"#)
    private static let listItemRegex = try! NSRegularExpression(pattern: #"^\s*(?:[-*+]|\d{1,3}[.)])[ \t]+\S"#)
    private static let blockquoteRegex = try! NSRegularExpression(pattern: #"^\s{0,3}>[ \t]+\S"#)
    private static let markdownLinkRegex = try! NSRegularExpression(pattern: #"!?\[[^\]\n]+\]\((?:https?://|/|\./|\.\./|#)[^)\s]*\)"#)
    private static let inlineBoldRegex = try! NSRegularExpression(pattern: #"\*\*[^*\s][^*\n]*\*\*"#)
    private static let inlineCodeRegex = try! NSRegularExpression(pattern: #"`[^`\n]+`"#)
    private static let logTimestampRegex = try! NSRegularExpression(pattern: #"^\s*(?:\[?\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}|\[?\d{2}:\d{2}:\d{2}(?:[.,]\d+)?\]?\s|(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}\s)"#)
    private static let logLevelRegex = try! NSRegularExpression(pattern: #"^\s*(?:\[(?:TRACE|DEBUG|INFO|NOTICE|WARN|WARNING|ERROR|ERR|FATAL|CRIT|CRITICAL|PANIC|trace|debug|info|warn|warning|error|fatal)\]|(?:TRACE|DEBUG|INFO|NOTICE|WARN|WARNING|ERROR|ERR|FATAL|CRIT|CRITICAL|PANIC)(?:\s*[:|\-]|\s+\S))"#)
    private static let headingExtractRegex = try! NSRegularExpression(pattern: #"^\s{0,3}#{1,6}[ \t]+(.+?)\s*$"#)
    private static let inlineLinkStripRegex = try! NSRegularExpression(pattern: #"!?\[([^\]]+)\]\([^)]*\)"#)

    static func shouldConvertPastedText(_ pastedText: String, currentDraftLength: Int = 0) -> Bool {
        guard pastedText.utf8.count >= pasteOverflowMinChars else { return false }
        guard pastedText.contains(where: { !$0.isWhitespace }) else { return false }
        let len = pastedText.count
        guard len >= pasteOverflowMinChars else { return false }
        if len >= pasteToAttachmentThreshold { return true }
        return max(0, currentDraftLength) + len >= pasteToAttachmentThreshold
    }

    static func detectPastedTextFormat(_ text: String) -> PastedTextFormat {
        guard !text.isEmpty else { return .plainText }
        var sampleStart = text.startIndex
        if text[sampleStart] == "\u{FEFF}" {
            sampleStart = text.index(after: sampleStart)
        }
        let sample = text[sampleStart...].prefix(detectMaxSampleChars)
        guard !sample.isEmpty else { return .plainText }

        // Single-pass UTF-8 line slicing handling \r\n, \r, and \n without Character grapheme-cluster issues.
        var allLines: [Substring] = []
        allLines.reserveCapacity(min(detectMaxSampleLines, 64))
        let utf8 = sample.utf8
        var lineStart = utf8.startIndex
        var scanIdx = utf8.startIndex
        let utf8End = utf8.endIndex
        while scanIdx < utf8End && allLines.count < detectMaxSampleLines {
            let b = utf8[scanIdx]
            if b == 0x0A /* \n */ || b == 0x0D /* \r */ {
                allLines.append(sample[lineStart..<scanIdx])
                let nextIdx = utf8.index(after: scanIdx)
                if b == 0x0D && nextIdx < utf8End && utf8[nextIdx] == 0x0A {
                    scanIdx = utf8.index(after: nextIdx)
                } else {
                    scanIdx = nextIdx
                }
                lineStart = scanIdx
                continue
            }
            scanIdx = utf8.index(after: scanIdx)
        }
        if allLines.count < detectMaxSampleLines && lineStart <= utf8End {
            allLines.append(sample[lineStart..<utf8End])
        }
        guard !allLines.isEmpty else { return .plainText }
        let sampleEnd = sample.endIndex

        // Inspect only the first 16 non-whitespace characters for negative guards.
        var negStart = sample.startIndex
        while negStart < sampleEnd && sample[negStart].isWhitespace {
            negStart = sample.index(after: negStart)
        }
        let lowerPrefix = String(sample[negStart...].prefix(16)).lowercased()
        var hasNegativeGuard =
            lowerPrefix.hasPrefix("{") ||
            lowerPrefix.hasPrefix("[") ||
            lowerPrefix.hasPrefix("<?xml") ||
            lowerPrefix.hasPrefix("<html") ||
            lowerPrefix.hasPrefix("<!doctype")

        var nonEmptyLines = 0
        var logLikeLines = 0
        for line in allLines {
            guard let lead = firstNonWhitespaceByteInfo(in: line) else { continue }
            nonEmptyLines += 1
            if (couldMatchLogTimestamp(lead.byte) && matches(logTimestampRegex, in: line))
                || (couldMatchLogLevel(lead.byte) && matches(logLevelRegex, in: line)) {
                logLikeLines += 1
            }
        }
        if !hasNegativeGuard && nonEmptyLines > 0 && logLikeLines * 10 >= nonEmptyLines * 4 {
            hasNegativeGuard = true
        }

        var hasFrontmatter = false
        var startIdx = 0
        if allLines.count >= 3 && allLines[0].trimmingCharacters(in: .whitespaces) == "---" {
            var foundKeyValue = false
            let maxFrontmatterIdx = min(allLines.count, 40)
            for idx in 1..<maxFrontmatterIdx {
                let line = allLines[idx]
                let trimmed = line.trimmingCharacters(in: .whitespaces)
                if trimmed == "---" || trimmed == "..." {
                    if foundKeyValue {
                        hasFrontmatter = true
                        startIdx = idx + 1
                    }
                    break
                }
                if !foundKeyValue && couldMatchYAMLKey(line) && matches(yamlKeyRegex, in: line) {
                    foundKeyValue = true
                }
            }
        }

        var inFence = false
        var fenceChar: Character = "`"
        var fenceLen = 0
        var openedFenceCount = 0
        var closedFenceCount = 0
        var fenceWithLang = false

        var headingCount = 0
        var hasTable = false
        var taskListCount = 0
        var listLineCount = 0
        var blockquoteCount = 0
        var linkCount = 0
        var inlineStyleCount = 0
        var prevLineHadPipe = false

        for idx in startIdx..<allLines.count {
            let line = allLines[idx]
            if inFence {
                if isClosingFence(line, char: fenceChar, minLen: fenceLen) {
                    inFence = false
                    closedFenceCount += 1
                    prevLineHadPipe = false
                }
                continue
            }
            if let open = parseOpeningFence(line) {
                inFence = true
                fenceChar = open.char
                fenceLen = open.length
                openedFenceCount += 1
                if !open.info.isEmpty { fenceWithLang = true }
                prevLineHadPipe = false
                continue
            }

            let lead = firstNonWhitespaceByteInfo(in: line)
            if let lead = lead {
                let b = lead.byte
                if lead.leadingSpaces <= 3 && b == 0x23 /* # */ && matches(atxHeadingRegex, in: line) {
                    headingCount += 1
                }
                if prevLineHadPipe && !hasTable && containsASCIIByte(line, 0x2D /* - */) &&
                    (matches(tableMultiColDelimRegex, in: line) || matches(tableSingleColDelimRegex, in: line)) {
                    hasTable = true
                }
                prevLineHadPipe = containsASCIIByte(line, 0x7C /* | */)

                if (b == 0x2D /* - */ || b == 0x2A /* * */ || b == 0x2B /* + */) {
                    if containsASCIIByte(line, 0x5B /* [ */) && matches(taskListRegex, in: line) {
                        taskListCount += 1
                    }
                    if matches(listItemRegex, in: line) {
                        listLineCount += 1
                    }
                } else if b >= 0x30 && b <= 0x39 /* 0-9 */ {
                    if matches(listItemRegex, in: line) {
                        listLineCount += 1
                    }
                } else if b == 0x3E /* > */ && lead.leadingSpaces <= 3 {
                    if matches(blockquoteRegex, in: line) {
                        blockquoteCount += 1
                    }
                } else if b >= 0x80 {
                    // Unicode whitespace edge case: keep exact regex fallback if line starts non-ASCII.
                    if matches(atxHeadingRegex, in: line) { headingCount += 1 }
                    if matches(taskListRegex, in: line) { taskListCount += 1 }
                    if matches(listItemRegex, in: line) { listLineCount += 1 }
                    if matches(blockquoteRegex, in: line) { blockquoteCount += 1 }
                }

                if containsASCIIByte(line, 0x28 /* ( */) && line.contains("](") {
                    linkCount += matchCount(markdownLinkRegex, in: line)
                }
                if containsASCIIByte(line, 0x2A /* * */) && line.contains("**") {
                    inlineStyleCount += matchCount(inlineBoldRegex, in: line)
                }
                if containsASCIIByte(line, 0x60 /* ` */) {
                    inlineStyleCount += matchCount(inlineCodeRegex, in: line)
                }
            } else {
                prevLineHadPipe = false
            }
        }

        var score = 0
        if hasFrontmatter { score += 3 }
        if closedFenceCount > 0 || fenceWithLang {
            score += 3
        } else if openedFenceCount > 0 {
            score += 2
        }
        if headingCount >= 2 {
            score += 3
        } else if headingCount == 1 {
            score += 2
        }
        if hasTable { score += 3 }
        if linkCount >= 2 {
            score += 3
        } else if linkCount == 1 {
            score += 2
        }
        if taskListCount >= 1 { score += 2 }
        if listLineCount >= 3 { score += 1 }
        if inlineStyleCount >= 2 { score += 1 }
        if blockquoteCount >= 2 || (blockquoteCount >= 1 && score > 0) {
            score += 1
        }

        if hasNegativeGuard {
            return score >= 5 ? .markdown : .plainText
        }
        return score >= 3 ? .markdown : .plainText
    }

    static func buildPastedTextFileName(
        _ text: String,
        format: PastedTextFormat,
        existingNames: Set<String> = [],
        now: Date = Date()
    ) -> String {
        var baseName: String? = nil
        if format == .markdown {
            baseName = extractMarkdownHeadingSlug(from: text)
        }
        let stem = baseName ?? defaultFallbackStem(format: format, now: now)
        let ext = format.fileExtension
        let existingLower = Set(existingNames.map { $0.lowercased() })
        let initial = "\(stem).\(ext)"
        if !existingLower.contains(initial.lowercased()) {
            return initial
        }
        var suffix = 2
        while true {
            let candidate = "\(stem)-\(suffix).\(ext)"
            if !existingLower.contains(candidate.lowercased()) {
                return candidate
            }
            suffix += 1
        }
    }

    static func countTextLines(_ text: String) -> Int {
        guard !text.isEmpty else { return 0 }
        let bytes = text.utf8
        var lines = 1
        var prevCR = false
        for b in bytes {
            if b == 0x0A { // '\n'
                lines += 1
                prevCR = false
            } else {
                if prevCR {
                    lines += 1
                }
                prevCR = (b == 0x0D) // '\r'
            }
        }
        if prevCR {
            lines += 1
        }
        return lines
    }

    static func formatCompactCharCount(_ count: Int) -> String {
        let clamped = max(0, count)
        if clamped < 1_000 {
            return "\(clamped)"
        }
        if clamped < 10_000 {
            let tenths = Int((Double(clamped) / 100.0).rounded())
            if tenths >= 100 {
                return "10K"
            }
            let whole = tenths / 10
            let frac = tenths % 10
            return frac == 0 ? "\(whole)K" : "\(whole).\(frac)K"
        }
        if clamped < 1_000_000 {
            let k = Int((Double(clamped) / 1_000.0).rounded())
            if k >= 1_000 {
                return "1M"
            }
            return "\(k)K"
        }
        let tenthsM = Int((Double(clamped) / 100_000.0).rounded())
        let whole = tenthsM / 10
        let frac = tenthsM % 10
        return frac == 0 ? "\(whole)M" : "\(whole).\(frac)M"
    }

    static func isPreviewableTextAttachment(name: String?, mimeType: String?, isImage: Bool) -> Bool {
        if isImage { return false }
        let baseMime = normalizedBaseMimeType(mimeType)
        if baseMime == "text/html" || baseMime == "application/xhtml+xml" {
            return false
        }
        let ext = normalizedExtension(from: name)
        if !ext.isEmpty && htmlExtensions.contains(ext) {
            return false
        }
        if !ext.isEmpty && previewableTextExtensions.contains(ext) {
            return true
        }
        if !baseMime.isEmpty {
            if baseMime.hasPrefix("text/") { return true }
            if previewableApplicationMimes.contains(baseMime) { return true }
            if baseMime.hasSuffix("+json") || baseMime.hasSuffix("+xml") { return true }
        }
        return false
    }

    static func isMarkdownAttachment(name: String?, mimeType: String?) -> Bool {
        let ext = normalizedExtension(from: name)
        if !ext.isEmpty && markdownExtensions.contains(ext) {
            return true
        }
        let baseMime = normalizedBaseMimeType(mimeType)
        return baseMime == "text/markdown" || baseMime == "text/x-markdown" || baseMime == "application/markdown"
    }

    static func canRevertPastedTextToDraft(pastedTextLength: Int, currentDraftLength: Int) -> Bool {
        max(0, pastedTextLength) + max(0, currentDraftLength) <= composerRevertMaxChars
    }

    static func mergeRevertedTextIntoDraft(existingDraft: String, revertedText: String) -> String {
        guard !revertedText.isEmpty else { return existingDraft }
        if existingDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return revertedText
        }
        if existingDraft.hasSuffix("\n\n") {
            return existingDraft + revertedText
        }
        if existingDraft.hasSuffix("\n") {
            return existingDraft + "\n" + revertedText
        }
        return existingDraft + "\n\n" + revertedText
    }

    static func previewSlice(_ text: String, maxChars: Int = maxTextPreviewChars) -> (text: String, isTruncated: Bool, totalChars: Int) {
        let limit = max(1, maxChars)
        if text.utf8.count <= limit {
            return (text, false, text.count)
        }
        let total = text.count
        if total <= limit {
            return (text, false, total)
        }
        return (String(text.prefix(limit)), true, total)
    }

    static func activeMentionRange(
        in input: String,
        maxBackwardChars: Int = mentionScanMaxChars
    ) -> (range: Range<String.Index>, query: String)? {
        guard !input.isEmpty, maxBackwardChars > 0 else { return nil }
        var idx = input.endIndex
        var scanned = 0
        while idx > input.startIndex && scanned < maxBackwardChars {
            idx = input.index(before: idx)
            scanned += 1
            let ch = input[idx]
            if ch.isWhitespace {
                return nil
            }
            if ch == "@" {
                if idx != input.startIndex {
                    let prev = input[input.index(before: idx)]
                    if !prev.isWhitespace { return nil }
                }
                let queryStart = input.index(after: idx)
                return (idx..<input.endIndex, String(input[queryStart...]))
            }
        }
        return nil
    }

    // MARK: - Helpers

    private static func normalizedBaseMimeType(_ mimeType: String?) -> String {
        guard let raw = mimeType, !raw.isEmpty else { return "" }
        let base = raw.split(separator: ";", maxSplits: 1).first.map(String.init) ?? raw
        return base.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    private static func normalizedExtension(from name: String?) -> String {
        guard let raw = name else { return "" }
        let clean = raw
            .split(separator: "?", maxSplits: 1).first.map(String.init)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !clean.isEmpty else { return "" }
        let ext = (clean as NSString).pathExtension.lowercased()
        return ext
    }

    private static func extractMarkdownHeadingSlug(from text: String) -> String? {
        let sample = String(text.prefix(4_096))
            .replacingOccurrences(of: "\r\n", with: "\n")
            .replacingOccurrences(of: "\r", with: "\n")
        let lines = sample.split(separator: "\n", omittingEmptySubsequences: false)
        var nonEmptySeen = 0
        for rawLine in lines {
            let line = String(rawLine)
            if line.trimmingCharacters(in: .whitespaces).isEmpty { continue }
            nonEmptySeen += 1
            let nsLine = line as NSString
            let range = NSRange(location: 0, length: nsLine.length)
            if let match = headingExtractRegex.firstMatch(in: line, range: range), match.numberOfRanges >= 2 {
                let rawHeading = nsLine.substring(with: match.range(at: 1))
                if let slug = sanitizeHeadingSlug(rawHeading) {
                    return slug
                }
            }
            if nonEmptySeen >= 10 { break }
        }
        return nil
    }

    private static func sanitizeHeadingSlug(_ rawHeading: String) -> String? {
        var cleaned = rawHeading.trimmingCharacters(in: .whitespacesAndNewlines)
        // Strip optional closing ATX hashes (`## Title ##`)
        while cleaned.hasSuffix("#") {
            cleaned.removeLast()
        }
        cleaned = cleaned.trimmingCharacters(in: .whitespacesAndNewlines)
        // Unwrap inline markdown links/images `[label](url)` -> `label`
        let nsRange = NSRange(location: 0, length: (cleaned as NSString).length)
        cleaned = inlineLinkStripRegex.stringByReplacingMatches(in: cleaned, range: nsRange, withTemplate: "$1")
        // Strip inline formatting markers
        let markers: Set<Character> = ["*", "_", "`", "~"]
        cleaned = String(cleaned.filter { !markers.contains($0) })

        // Sanitize filesystem-unsafe chars and collapse whitespace / dashes to `-`
        let unsafeChars = CharacterSet(charactersIn: "/\\:*?\"<>|\0").union(.controlCharacters)
        var result = ""
        result.reserveCapacity(min(cleaned.count, slugMaxLength))
        var pendingDash = false
        for scalar in cleaned.unicodeScalars {
            if unsafeChars.contains(scalar) || CharacterSet.whitespacesAndNewlines.contains(scalar) || scalar == "-" {
                if !result.isEmpty {
                    pendingDash = true
                }
                continue
            }
            if CharacterSet.alphanumerics.contains(scalar) || scalar == "_" {
                if pendingDash && !result.isEmpty {
                    result.append("-")
                }
                pendingDash = false
                result.unicodeScalars.append(scalar)
            } else if !result.isEmpty {
                pendingDash = true
            }
        }
        while result.hasPrefix("-") || result.hasPrefix(".") {
            result.removeFirst()
        }
        while result.hasSuffix("-") || result.hasSuffix(".") {
            result.removeLast()
        }
        if result.count > slugMaxLength {
            result = String(result.prefix(slugMaxLength))
            while result.hasSuffix("-") || result.hasSuffix(".") {
                result.removeLast()
            }
        }
        return result.count >= 2 ? result : nil
    }

    private static func defaultFallbackStem(format: PastedTextFormat, now: Date) -> String {
        let cal = Calendar.current
        let comps = cal.dateComponents([.hour, .minute, .second], from: now)
        let hh = String(format: "%02d", comps.hour ?? 0)
        let mm = String(format: "%02d", comps.minute ?? 0)
        let ss = String(format: "%02d", comps.second ?? 0)
        let prefix = format == .markdown ? "pasted-note" : "pasted-text"
        return "\(prefix)-\(hh)\(mm)\(ss)"
    }

    private static func parseOpeningFence(_ line: Substring) -> (char: Character, length: Int, info: Substring)? {
        var idx = line.startIndex
        var spaces = 0
        while idx < line.endIndex && line[idx] == " " && spaces < 3 {
            idx = line.index(after: idx)
            spaces += 1
        }
        guard idx < line.endIndex else { return nil }
        let ch = line[idx]
        guard ch == "`" || ch == "~" else { return nil }
        var count = 0
        while idx < line.endIndex && line[idx] == ch {
            idx = line.index(after: idx)
            count += 1
        }
        guard count >= 3 else { return nil }
        var infoStart = idx
        while infoStart < line.endIndex && (line[infoStart] == " " || line[infoStart] == "\t") {
            infoStart = line.index(after: infoStart)
        }
        var infoEnd = line.endIndex
        while infoEnd > infoStart {
            let prev = line.index(before: infoEnd)
            if line[prev] == " " || line[prev] == "\t" {
                infoEnd = prev
            } else {
                break
            }
        }
        let info = line[infoStart..<infoEnd]
        if ch == "`" && containsASCIIByte(info, 0x60) { return nil }
        return (ch, count, info)
    }

    private static func isClosingFence(_ line: Substring, char: Character, minLen: Int) -> Bool {
        var idx = line.startIndex
        var spaces = 0
        while idx < line.endIndex && line[idx] == " " && spaces < 3 {
            idx = line.index(after: idx)
            spaces += 1
        }
        var count = 0
        while idx < line.endIndex && line[idx] == char {
            idx = line.index(after: idx)
            count += 1
        }
        guard count >= minLen else { return false }
        while idx < line.endIndex {
            if line[idx] != " " && line[idx] != "\t" { return false }
            idx = line.index(after: idx)
        }
        return true
    }

    @inline(__always)
    private static func firstNonWhitespaceByteInfo(in line: Substring) -> (byte: UInt8, leadingSpaces: Int)? {
        let utf8 = line.utf8
        var spaces = 0
        for b in utf8 {
            if b == 0x20 || b == 0x09 || b == 0x0B || b == 0x0C || b == 0x0D || b == 0x0A {
                spaces += 1
                continue
            }
            if b >= 0x80 {
                // Verify whether the line is truly non-empty when Unicode whitespace is possible.
                if let firstChar = line.first(where: { !$0.isWhitespace }) {
                    let fb = firstChar.utf8.first ?? b
                    return (fb, spaces)
                }
                return nil
            }
            return (b, spaces)
        }
        return nil
    }

    @inline(__always)
    private static func containsASCIIByte(_ s: Substring, _ needle: UInt8) -> Bool {
        if let hit = s.utf8.withContiguousStorageIfAvailable({ buf -> Bool in
            for b in buf where b == needle { return true }
            return false
        }) {
            return hit
        }
        for b in s.utf8 where b == needle { return true }
        return false
    }

    @inline(__always)
    private static func couldMatchLogTimestamp(_ leadByte: UInt8) -> Bool {
        if leadByte >= 0x80 { return true }
        if leadByte == 0x5B /* [ */ || (leadByte >= 0x30 && leadByte <= 0x39) { return true }
        switch leadByte {
        case 0x4A /* J */, 0x46 /* F */, 0x4D /* M */, 0x41 /* A */,
             0x53 /* S */, 0x4F /* O */, 0x4E /* N */, 0x44 /* D */:
            return true
        default:
            return false
        }
    }

    @inline(__always)
    private static func couldMatchLogLevel(_ leadByte: UInt8) -> Bool {
        if leadByte >= 0x80 { return true }
        switch leadByte {
        case 0x5B /* [ */, 0x54 /* T */, 0x44 /* D */, 0x49 /* I */,
             0x4E /* N */, 0x57 /* W */, 0x45 /* E */, 0x46 /* F */,
             0x43 /* C */, 0x50 /* P */:
            return true
        default:
            return false
        }
    }

    @inline(__always)
    private static func couldMatchYAMLKey(_ line: Substring) -> Bool {
        guard let first = line.utf8.first else { return false }
        let validStart = (first >= 0x41 && first <= 0x5A)
            || (first >= 0x61 && first <= 0x7A)
            || (first >= 0x30 && first <= 0x39)
            || first == 0x5F || first == 0x2E || first == 0x2D
        return validStart && containsASCIIByte(line, 0x3A /* : */)
    }

    @inline(__always)
    private static func matches(_ regex: NSRegularExpression, in text: Substring) -> Bool {
        let s = String(text)
        let range = NSRange(location: 0, length: s.utf16.count)
        return regex.firstMatch(in: s, range: range) != nil
    }

    @inline(__always)
    private static func matchCount(_ regex: NSRegularExpression, in text: Substring) -> Int {
        let s = String(text)
        let range = NSRange(location: 0, length: s.utf16.count)
        return regex.numberOfMatches(in: s, range: range)
    }
}
