import SwiftUI
struct ParsedChatError: Equatable {
    var source: String?; var code: String?; var summary: String; var raw: String; var hasDetails: Bool
}
private final class ParsedChatErrorBox {
    let value: ParsedChatError
    init(_ value: ParsedChatError) { self.value = value }
}
private let parsedChatErrorCache: NSCache<NSString, ParsedChatErrorBox> = {
    let c = NSCache<NSString, ParsedChatErrorBox>()
    c.countLimit = 512
    return c
}()
private enum ChatErrorParser {
    static let summaryMax = 180
    static let harnessPrefix = try! NSRegularExpression(
        pattern: #"^([a-z0-9_.-]+)\s+failed\s+for\s+bot\s+"[^"\n]+"\s*:\s*"#,
        options: [.caseInsensitive]
    )
    static let trailingHTTP = try! NSRegularExpression(pattern: #"\s*\((HTTP\s+[1-5]\d{2})(?:,\s*([^)\n]+))?\)\s*$"#, options: [.caseInsensitive])
    static let inlineHTTP = try! NSRegularExpression(pattern: #"\b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b"#, options: [.caseInsensitive])
    static let phraseHTTP = try! NSRegularExpression(pattern: #"\b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b"#, options: [.caseInsensitive])
    static let sentenceEnd = try! NSRegularExpression(pattern: "(?:\\?\\s+|!\\s+|\\.\\s+(?=[A-Z\\u4E00-\\u9FFF])|[。？！])") // i18n:allow-cjk
    static let jsonMessageFallback = try! NSRegularExpression(
        pattern: #""message"\s*:\s*"((?:[^"\\]|\\.)+)""#
    )
    static func firstMatch(_ re: NSRegularExpression, in text: String) -> NSTextCheckingResult? { let ns = text as NSString; return re.firstMatch(in: text, range: NSRange(location: 0, length: ns.length)) }
    static func group(_ match: NSTextCheckingResult, _ idx: Int, in text: String) -> String? { guard idx < match.numberOfRanges else { return nil }; let range = match.range(at: idx); guard range.location != NSNotFound, let r = Range(range, in: text) else { return nil }; return String(text[r]) }

    @inline(__always)
    private static func asciiLower(_ b: UInt8) -> UInt8 { (b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b }

    @inline(__always)
    private static func hasASCIIPrefixCI(_ s: String, _ lowerBytes: [UInt8]) -> String.Index? {
        let u = s.utf8
        guard u.count >= lowerBytes.count else { return nil }
        var idx = u.startIndex
        for target in lowerBytes {
            if asciiLower(u[idx]) != target { return nil }
            idx = u.index(after: idx)
        }
        return idx
    }

    private static let enExecBytes: [UInt8] = Array("execution failed".utf8)
    private static let exitStatusBytes: [UInt8] = Array("exit status ".utf8)
    private static let processExitedBytes: [UInt8] = Array("process exited with code ".utf8)
    private static let commandFailedBytes: [UInt8] = Array("command failed".utf8)
    private static let errorBytes: [UInt8] = Array("error".utf8)

    static func stripEnExecPrefix(_ text: String) -> (rest: String, hasContext: Bool)? {
        guard var idx = hasASCIIPrefixCI(text, enExecBytes) else { return nil }
        let end = text.endIndex
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        var hasContext = false
        if idx < end, text[idx] == "(" {
            var p = text.index(after: idx)
            var count = 0
            while p < end && count <= 120 {
                let ch = text[p]
                if ch == "\n" { return nil }
                if ch == ")" {
                    if count == 0 { return nil }
                    hasContext = true
                    idx = text.index(after: p)
                    break
                }
                count += 1
                p = text.index(after: p)
            }
            if !hasContext { return nil }
            while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        }
        guard idx < end, text[idx] == ":" else { return nil }
        idx = text.index(after: idx)
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        return (String(text[idx...]).trimmingCharacters(in: .whitespacesAndNewlines), hasContext)
    }

    static func stripZhExecPrefix(_ text: String) -> (rest: String, hasContext: Bool)? {
        let prefix = "执行失败" // i18n:allow-cjk
        guard text.hasPrefix(prefix) else { return nil }
        var idx = text.index(text.startIndex, offsetBy: prefix.count)
        let end = text.endIndex
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        var hasContext = false
        if idx < end, text[idx] == "(" || text[idx] == "（" { // i18n:allow-cjk
            var p = text.index(after: idx)
            var count = 0
            while p < end && count <= 120 {
                let ch = text[p]
                if ch == "\n" { return nil }
                if ch == ")" || ch == "）" { // i18n:allow-cjk
                    if count == 0 { return nil }
                    hasContext = true
                    idx = text.index(after: p)
                    break
                }
                count += 1
                p = text.index(after: p)
            }
            if !hasContext { return nil }
            while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        }
        guard idx < end, text[idx] == ":" || text[idx] == "：" else { return nil } // i18n:allow-cjk
        idx = text.index(after: idx)
        while idx < end, text[idx].isWhitespace { idx = text.index(after: idx) }
        return (String(text[idx...]).trimmingCharacters(in: .whitespacesAndNewlines), hasContext)
    }

    static func isGenericFirstLine(_ line: String) -> Bool {
        let u = line.utf8
        let n = u.count
        if n == 0 || n > 40 { return false }
        if let idx = hasASCIIPrefixCI(line, exitStatusBytes) {
            return idx < u.endIndex && isAllASCIIDigits(u, from: idx)
        }
        if let idx = hasASCIIPrefixCI(line, processExitedBytes) {
            return idx < u.endIndex && isAllASCIIDigits(u, from: idx)
        }
        if let idx = hasASCIIPrefixCI(line, commandFailedBytes), idx == u.endIndex {
            return true
        }
        if let idx = hasASCIIPrefixCI(line, errorBytes) {
            if idx == u.endIndex { return true }
            let next = u.index(after: idx)
            return u[idx] == 0x3A && next == u.endIndex
        }
        return false
    }

    @inline(__always)
    private static func isAllASCIIDigits(_ u: String.UTF8View, from start: String.Index) -> Bool {
        var idx = start
        while idx < u.endIndex {
            let b = u[idx]
            if b < 0x30 || b > 0x39 { return false }
            idx = u.index(after: idx)
        }
        return true
    }

    static func collapseWhitespace(_ text: String) -> String {
        guard !text.isEmpty else { return "" }
        var needsWork = false
        var prevSpace = true
        for b in text.utf8 {
            if b >= 0x80 { needsWork = true; break }
            if b == 0x20 {
                if prevSpace { needsWork = true; break }
                prevSpace = true
            } else if b <= 0x20 {
                needsWork = true; break
            } else {
                prevSpace = false
            }
        }
        if !needsWork && !prevSpace { return text }
        var out = ""
        out.reserveCapacity(text.utf8.count)
        var pendingSpace = false
        for sc in text.unicodeScalars {
            if sc.properties.isWhitespace {
                if !out.isEmpty { pendingSpace = true }
            } else {
                if pendingSpace {
                    out.append(" ")
                    pendingSpace = false
                }
                out.unicodeScalars.append(sc)
            }
        }
        return out
    }

    static func extractJsonErrorMessage(_ text: String) -> String? {
        guard let start = text.firstIndex(of: "{"), let end = text.lastIndex(of: "}"), end > start else { return nil }
        let slice = String(text[start...end])
        if let data = slice.data(using: .utf8), let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
            if let errDict = obj["error"] as? [String: Any], let msg = errDict["message"] as? String {
                let clean = msg.trimmingCharacters(in: .whitespacesAndNewlines)
                if !clean.isEmpty { return clean }
            }
            for key in ["error", "message", "detail", "error_description"] {
                if let msg = obj[key] as? String {
                    let clean = msg.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !clean.isEmpty { return clean }
                }
            }
        }
        if let m = firstMatch(jsonMessageFallback, in: slice), let rawMsg = group(m, 1, in: slice) {
            let unescaped = rawMsg.replacingOccurrences(of: "\\\"", with: "\"").replacingOccurrences(of: "\\n", with: " ").trimmingCharacters(in: .whitespacesAndNewlines)
            if unescaped.count >= 4 { return unescaped }
        }
        return nil
    }
    static func shortenSingleLine(_ text: String) -> (summary: String, truncated: Bool) {
        let normalized = collapseWhitespace(text)
        guard normalized.count > summaryMax else { return (normalized, false) }
        let windowLen = min(normalized.count, summaryMax + 2)
        let windowEndIdx = normalized.index(normalized.startIndex, offsetBy: windowLen)
        let windowText = String(normalized[..<windowEndIdx])
        let windowNS = windowText as NSString
        let matches = sentenceEnd.matches(in: windowText, range: NSRange(location: 0, length: windowNS.length))
        for m in matches {
            guard let r = Range(m.range, in: windowText) else { continue }
            var tailEnd = r.upperBound
            while tailEnd > r.lowerBound, windowText[windowText.index(before: tailEnd)].isWhitespace {
                tailEnd = windowText.index(before: tailEnd)
            }
            let startCount = windowText.distance(from: windowText.startIndex, to: r.lowerBound)
            let trimmedCount = windowText.distance(from: r.lowerBound, to: tailEnd)
            let punctEnd = startCount + trimmedCount
            if punctEnd >= 24 && punctEnd <= summaryMax {
                let cutIdx = normalized.index(normalized.startIndex, offsetBy: punctEnd)
                return (String(normalized[..<cutIdx]).trimmingCharacters(in: .whitespaces), true)
            }
        }
        if let semiRange = normalized.range(of: "; ") {
            let semiPos = normalized.distance(from: normalized.startIndex, to: semiRange.lowerBound)
            if semiPos >= 32 && semiPos <= summaryMax {
                return ("\(String(normalized[..<semiRange.lowerBound]).trimmingCharacters(in: .whitespaces))…", true)
            }
        }
        let maxIdx = normalized.index(normalized.startIndex, offsetBy: summaryMax)
        let prefix = normalized[..<maxIdx]
        if let spaceIdx = prefix.lastIndex(of: " ") {
            let spacePos = normalized.distance(from: normalized.startIndex, to: spaceIdx)
            if spacePos >= 120 {
                return ("\(String(normalized[..<spaceIdx]).trimmingCharacters(in: .whitespaces))…", true)
            }
        }
        return ("\(String(prefix).trimmingCharacters(in: .whitespaces))…", true)
    }
}
func parseChatErrorUncached(_ input: String) -> ParsedChatError {
    let raw = input.trimmingCharacters(in: .whitespacesAndNewlines)
    if raw.isEmpty { return ParsedChatError(source: nil, code: nil, summary: "", raw: "", hasDetails: false) }
    var rest = raw
    var strippedContext = false
    if let en = ChatErrorParser.stripEnExecPrefix(rest) {
        strippedContext = en.hasContext
        rest = en.rest
    } else if let zh = ChatErrorParser.stripZhExecPrefix(rest) {
        strippedContext = zh.hasContext
        rest = zh.rest
    }
    var source: String? = nil
    if rest.utf8.contains(0x22 /* " */),
       let m = ChatErrorParser.firstMatch(ChatErrorParser.harnessPrefix, in: rest),
       let fullRange = Range(m.range, in: rest),
       let src = ChatErrorParser.group(m, 1, in: rest) {
        source = src.lowercased()
        rest = String(rest[fullRange.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    var code: String? = nil
    var hadTrailingSubcode = false
    if rest.utf8.last == 0x29 /* ) */,
       let m = ChatErrorParser.firstMatch(ChatErrorParser.trailingHTTP, in: rest),
       let fullRange = Range(m.range, in: rest),
       let httpPart = ChatErrorParser.group(m, 1, in: rest) {
        code = ChatErrorParser.collapseWhitespace(httpPart).uppercased()
        if let sub = ChatErrorParser.group(m, 2, in: rest)?.trimmingCharacters(in: .whitespacesAndNewlines), !sub.isEmpty { hadTrailingSubcode = true }
        let stripped = String(rest[..<fullRange.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
        if !stripped.isEmpty { rest = stripped }
    } else if let m = ChatErrorParser.firstMatch(ChatErrorParser.inlineHTTP, in: rest) ?? ChatErrorParser.firstMatch(ChatErrorParser.phraseHTTP, in: rest),
              let status = ChatErrorParser.group(m, 1, in: rest) {
        code = "HTTP \(status)"
    }
    var candidate = rest
    var transformed = false
    if candidate.utf8.contains(0x7B /* { */), let jsonMsg = ChatErrorParser.extractJsonErrorMessage(candidate) {
        candidate = jsonMsg
        transformed = true
    }
    var firstNonEmpty: String? = nil
    var secondNonEmpty: String? = nil
    var nonStackAfterFirst: String? = nil
    var lineCount = 0
    for rawLine in candidate.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline) {
        let trimmed = rawLine.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { continue }
        lineCount += 1
        if firstNonEmpty == nil {
            firstNonEmpty = trimmed
        } else {
            if secondNonEmpty == nil { secondNonEmpty = trimmed }
            if nonStackAfterFirst == nil && !trimmed.hasPrefix("at ") { nonStackAfterFirst = trimmed }
            if nonStackAfterFirst != nil { break }
        }
    }
    if lineCount > 1, let first = firstNonEmpty {
        transformed = true
        if ChatErrorParser.isGenericFirstLine(first) {
            candidate = nonStackAfterFirst ?? secondNonEmpty ?? first
        } else {
            candidate = first
        }
    } else if let only = firstNonEmpty {
        candidate = only
    }
    let shortened = ChatErrorParser.shortenSingleLine(candidate)
    if shortened.truncated { transformed = true }
    let summary = shortened.summary.isEmpty ? raw : shortened.summary
    let hasDetails = transformed || raw.utf8.contains(0x0A) || strippedContext || hadTrailingSubcode
    return ParsedChatError(source: source, code: code, summary: summary, raw: raw, hasDetails: hasDetails)
}
func parseChatError(_ input: String) -> ParsedChatError {
    let key: NSString? = input.utf8.count <= 8192 ? (input as NSString) : nil
    if let key, let cached = parsedChatErrorCache.object(forKey: key) { return cached.value }
    let parsed = parseChatErrorUncached(input)
    if let key { parsedChatErrorCache.setObject(ParsedChatErrorBox(parsed), forKey: key) }
    return parsed
}
struct ChatErrorCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var text: String; var inSidebar: Bool = false; var taskId: String? = nil; var onOpenTask: (() -> Void)? = nil
    @State private var showDetail = false
    @State private var copied = false
    @State private var copyFeedbackSeq = 0
    @State private var formContentHeight: CGFloat = 0
    @State private var headerHeight: CGFloat = 52
    private var parsed: ParsedChatError { parseChatError(text) }; private func estimatedPopoverHeight(info: ParsedChatError, meta: String) -> CGFloat { let rawLines = info.raw.split(separator: "\n", omittingEmptySubsequences: false).reduce(0) { acc, line in acc + max(1, Int(ceil(Double(max(1, line.count)) / 54.0))) }; var bodyHeight = CGFloat(max(1, rawLines)) * 16 + 22; if info.hasDetails || !meta.isEmpty { var metaSection: CGFloat = 22; if !meta.isEmpty { metaSection += 26 }; if info.hasDetails { let sumLines = max(1, Int(ceil(Double(max(1, info.summary.count)) / 42.0))); metaSection += CGFloat(sumLines) * 19 + 8 }; bodyHeight += metaSection + 22 }; if onOpenTask != nil && !(taskId ?? "").isEmpty { bodyHeight += 64 }; return min(max(headerHeight + 8 + bodyHeight + 14, 106), 460) }; private func resolvedPopoverHeight(info: ParsedChatError, meta: String) -> CGFloat { if formContentHeight > 0 { return min(max(headerHeight + formContentHeight, 106), 460) }; return estimatedPopoverHeight(info: info, meta: meta) }
    var body: some View {
        let info = parsed
        let meta = [info.source, info.code].compactMap { $0 }.joined(separator: " · ")
        let pillText = info.summary.isEmpty ? hub.t("chatErrorTitle") : info.summary
        let popoverHeight = resolvedPopoverHeight(info: info, meta: meta)
        Button { showDetail = true } label: {
            HStack(spacing: 6) {
                Image(systemName: "exclamationmark.triangle.fill").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.pinkInk)
                Text(pillText).font(AppFont.font(.caption)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.tail)
                if let code = info.code, !code.isEmpty { Text(code).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1).fixedSize(horizontal: true, vertical: false).layoutPriority(1) }
                Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute)
            }.padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: 34).background(p.card, in: Capsule()).hubCompactPillHitTarget()
        }.buttonStyle(PressStyle()).sensoryFeedback(.success, trigger: copyFeedbackSeq).accessibilityLabel(pillText).accessibilityHint(hub.t("chatErrorShowDetails"))
        .popover(isPresented: $showDetail) {
            HubSheetScaffold(
                title: hub.t("chatErrorTitle"),
                closeTitle: hub.t("close"),
                onClose: { showDetail = false },
                actionTitle: copied ? hub.t("copied") : hub.t("copy"),
                onAction: {
                    copyToClipboard(info.raw)
                    copyFeedbackSeq += 1
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { copied = false }
                },
                onHeaderHeightChange: { height in headerHeight = height }
            ) {
                Form {
                    if info.hasDetails || !meta.isEmpty {
                        Section {
                            if !meta.isEmpty { Label { Text(meta).font(AppFont.font(.secondary)).foregroundStyle(p.mute) } icon: { Image(systemName: "exclamationmark.triangle.fill").font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.pinkInk) } }
                            if info.hasDetails { Text(info.summary).font(AppFont.font(.body)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                        }
                    }
                    Section { Text(info.raw).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).fixedSize(horizontal: false, vertical: true).textSelection(.enabled) }
                    if let onOpenTask, !(taskId ?? "").isEmpty {
                        Section {
                            Button {
                                showDetail = false
                                onOpenTask()
                            } label: { Label(hub.t("rtOpenTask"), systemImage: "arrow.up.right.square").frame(maxWidth: .infinity) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                            .controlSize(platformControlSize)
                        }
                    }
                }.hubForm(compactBottom: true) { height in formContentHeight = height }
            }.frame(minWidth: compact ? nil : 320, idealWidth: compact ? nil : 420, maxWidth: compact ? nil : 460, minHeight: compact ? nil : popoverHeight, idealHeight: compact ? nil : popoverHeight, maxHeight: compact ? nil : 460).hubCompactFitDetents(compact, height: popoverHeight + 24).environment(\.palette, p).environment(\.colorScheme, p.dark ? .dark : .light).environment(\.hubCompact, compact)
        }.frame(maxWidth: 440, alignment: .center).frame(maxWidth: .infinity, alignment: .center).padding(.vertical, inSidebar ? 4 : 6).onChange(of: showDetail) { _, open in
            if !open { copied = false; formContentHeight = 0 }
        }
    }
}
