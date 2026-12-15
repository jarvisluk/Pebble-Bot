import SwiftUI

struct ParsedChatError: Equatable {
    var source: String?
    var code: String?
    var summary: String
    var raw: String
    var hasDetails: Bool
}

private enum ChatErrorParser {
    static let summaryMax = 180

    static let enExecPrefix = try! NSRegularExpression(
        pattern: #"^execution failed(?:\s*(\([^)\n]{1,120}\)))?\s*:\s*"#,
        options: [.caseInsensitive]
    )
    static let zhExecPrefix = try! NSRegularExpression(pattern: #"^执行失败(?:\s*([（(][^）)\n]{1,120}[）)]))?[：:]\s*"#) // i18n:allow-cjk
    static let harnessPrefix = try! NSRegularExpression(
        pattern: #"^([a-z0-9_.-]+)\s+failed\s+for\s+bot\s+"[^"\n]+"\s*:\s*"#,
        options: [.caseInsensitive]
    )
    static let trailingHTTP = try! NSRegularExpression(
        pattern: #"\s*\((HTTP\s+[1-5]\d{2})(?:,\s*([^)\n]+))?\)\s*$"#,
        options: [.caseInsensitive]
    )
    static let inlineHTTP = try! NSRegularExpression(
        pattern: #"\b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b"#,
        options: [.caseInsensitive]
    )
    static let phraseHTTP = try! NSRegularExpression(
        pattern: #"\b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b"#,
        options: [.caseInsensitive]
    )
    static let genericFirstLine = try! NSRegularExpression(
        pattern: #"^(?:exit status \d+|process exited with code \d+|command failed|error:?)$"#,
        options: [.caseInsensitive]
    )
    static let sentenceEnd = try! NSRegularExpression(pattern: "(?:\\?\\s+|!\\s+|\\.\\s+(?=[A-Z\\u4E00-\\u9FFF])|[。？！])") // i18n:allow-cjk
    static let jsonMessageFallback = try! NSRegularExpression(
        pattern: #""message"\s*:\s*"((?:[^"\\]|\\.)+)""#
    )
    static let collapseWS = try! NSRegularExpression(pattern: #"\s+"#)

    static func firstMatch(_ re: NSRegularExpression, in text: String) -> NSTextCheckingResult? {
        let ns = text as NSString
        return re.firstMatch(in: text, range: NSRange(location: 0, length: ns.length))
    }

    static func group(_ match: NSTextCheckingResult, _ idx: Int, in text: String) -> String? {
        guard idx < match.numberOfRanges else { return nil }
        let range = match.range(at: idx)
        guard range.location != NSNotFound, let r = Range(range, in: text) else { return nil }
        return String(text[r])
    }

    static func extractJsonErrorMessage(_ text: String) -> String? {
        guard let start = text.firstIndex(of: "{"),
              let end = text.lastIndex(of: "}"),
              end > start else { return nil }
        let slice = String(text[start...end])
        if let data = slice.data(using: .utf8),
           let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
            if let errDict = obj["error"] as? [String: Any],
               let msg = errDict["message"] as? String {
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
        if let m = firstMatch(jsonMessageFallback, in: slice),
           let rawMsg = group(m, 1, in: slice) {
            let unescaped = rawMsg
                .replacingOccurrences(of: "\\\"", with: "\"")
                .replacingOccurrences(of: "\\n", with: " ")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if unescaped.count >= 4 { return unescaped }
        }
        return nil
    }

    static func shortenSingleLine(_ text: String) -> (summary: String, truncated: Bool) {
        let ns = text as NSString
        let normalized = collapseWS
            .stringByReplacingMatches(in: text, range: NSRange(location: 0, length: ns.length), withTemplate: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        guard normalized.count > summaryMax else {
            return (normalized, false)
        }

        let windowLen = min(normalized.count, summaryMax + 2)
        let windowEndIdx = normalized.index(normalized.startIndex, offsetBy: windowLen)
        let windowText = String(normalized[..<windowEndIdx])
        let windowNS = windowText as NSString
        let matches = sentenceEnd.matches(in: windowText, range: NSRange(location: 0, length: windowNS.length))
        for m in matches {
            guard let r = Range(m.range, in: windowText) else { continue }
            let matchedStr = String(windowText[r])
            let trimmedTail = matchedStr.replacingOccurrences(of: #"\s+$"#, with: "", options: .regularExpression)
            let startCount = windowText.distance(from: windowText.startIndex, to: r.lowerBound)
            let punctEnd = startCount + trimmedTail.count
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

func parseChatError(_ input: String) -> ParsedChatError {
    let raw = input.trimmingCharacters(in: .whitespacesAndNewlines)
    if raw.isEmpty {
        return ParsedChatError(source: nil, code: nil, summary: "", raw: "", hasDetails: false)
    }

    var rest = raw
    var strippedContext = false

    if let m = ChatErrorParser.firstMatch(ChatErrorParser.enExecPrefix, in: rest),
       let fullRange = Range(m.range, in: rest) {
        if let ctx = ChatErrorParser.group(m, 1, in: rest), !ctx.isEmpty {
            strippedContext = true
        }
        rest = String(rest[fullRange.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
    } else if let m = ChatErrorParser.firstMatch(ChatErrorParser.zhExecPrefix, in: rest),
              let fullRange = Range(m.range, in: rest) {
        if let ctx = ChatErrorParser.group(m, 1, in: rest), !ctx.isEmpty {
            strippedContext = true
        }
        rest = String(rest[fullRange.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var source: String? = nil
    if let m = ChatErrorParser.firstMatch(ChatErrorParser.harnessPrefix, in: rest),
       let fullRange = Range(m.range, in: rest),
       let src = ChatErrorParser.group(m, 1, in: rest) {
        source = src.lowercased()
        rest = String(rest[fullRange.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var code: String? = nil
    var hadTrailingSubcode = false
    if let m = ChatErrorParser.firstMatch(ChatErrorParser.trailingHTTP, in: rest),
       let fullRange = Range(m.range, in: rest),
       let httpPart = ChatErrorParser.group(m, 1, in: rest) {
        let normNS = httpPart as NSString
        code = ChatErrorParser.collapseWS
            .stringByReplacingMatches(in: httpPart, range: NSRange(location: 0, length: normNS.length), withTemplate: " ")
            .uppercased()
        if let sub = ChatErrorParser.group(m, 2, in: rest)?.trimmingCharacters(in: .whitespacesAndNewlines),
           !sub.isEmpty {
            hadTrailingSubcode = true
        }
        let stripped = String(rest[..<fullRange.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
        if !stripped.isEmpty {
            rest = stripped
        }
    } else if let m = ChatErrorParser.firstMatch(ChatErrorParser.inlineHTTP, in: rest)
                ?? ChatErrorParser.firstMatch(ChatErrorParser.phraseHTTP, in: rest),
              let status = ChatErrorParser.group(m, 1, in: rest) {
        code = "HTTP \(status)"
    }

    var candidate = rest
    var transformed = false

    if let jsonMsg = ChatErrorParser.extractJsonErrorMessage(candidate) {
        candidate = jsonMsg
        transformed = true
    }

    let lines = candidate
        .components(separatedBy: .newlines)
        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
        .filter { !$0.isEmpty }

    if lines.count > 1 {
        transformed = true
        if ChatErrorParser.firstMatch(ChatErrorParser.genericFirstLine, in: lines[0]) != nil {
            candidate = lines.dropFirst().first(where: { !$0.hasPrefix("at ") }) ?? lines[1]
        } else {
            candidate = lines[0]
        }
    } else if let only = lines.first {
        candidate = only
    }

    let shortened = ChatErrorParser.shortenSingleLine(candidate)
    if shortened.truncated {
        transformed = true
    }

    let summary = shortened.summary.isEmpty ? raw : shortened.summary
    let hasDetails = transformed || raw.contains("\n") || strippedContext || hadTrailingSubcode

    return ParsedChatError(
        source: source,
        code: code,
        summary: summary,
        raw: raw,
        hasDetails: hasDetails
    )
}

struct ChatErrorCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var text: String
    var inSidebar: Bool = false
    var taskId: String? = nil
    var onOpenTask: (() -> Void)? = nil

    @State private var showDetail = false
    @State private var copied = false
    @State private var copyFeedbackSeq = 0
    @State private var formContentHeight: CGFloat = 0
    @State private var headerHeight: CGFloat = 52

    private var parsed: ParsedChatError { parseChatError(text) }

    private func estimatedPopoverHeight(info: ParsedChatError, meta: String) -> CGFloat {
        let rawLines = info.raw.split(separator: "\n", omittingEmptySubsequences: false).reduce(0) { acc, line in
            acc + max(1, Int(ceil(Double(max(1, line.count)) / 54.0)))
        }
        var bodyHeight = CGFloat(max(1, rawLines)) * 16 + 22
        if info.hasDetails || !meta.isEmpty {
            var metaSection: CGFloat = 22
            if !meta.isEmpty { metaSection += 26 }
            if info.hasDetails {
                let sumLines = max(1, Int(ceil(Double(max(1, info.summary.count)) / 42.0)))
                metaSection += CGFloat(sumLines) * 19 + 8
            }
            bodyHeight += metaSection + 22
        }
        if onOpenTask != nil && !(taskId ?? "").isEmpty {
            bodyHeight += 64
        }
        return min(max(headerHeight + 8 + bodyHeight + 14, 106), 460)
    }

    private func resolvedPopoverHeight(info: ParsedChatError, meta: String) -> CGFloat {
        if formContentHeight > 0 {
            return min(max(headerHeight + formContentHeight, 106), 460)
        }
        return estimatedPopoverHeight(info: info, meta: meta)
    }

    var body: some View {
        let info = parsed
        let meta = [info.source, info.code].compactMap { $0 }.joined(separator: " · ")
        let pillText = info.summary.isEmpty ? hub.t("chatErrorTitle") : info.summary
        let popoverHeight = resolvedPopoverHeight(info: info, meta: meta)

        Button {
            showDetail = true
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.pinkInk)

                Text(pillText)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                    .truncationMode(.tail)

                if let code = info.code, !code.isEmpty {
                    Text(code)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                        .layoutPriority(1)
                }

                Image(systemName: "chevron.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .frame(minHeight: 34)
            .background(inSidebar ? p.s1 : p.card, in: Capsule())
            .hubCompactPillHitTarget()
        }
        .buttonStyle(PressStyle())
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
        .accessibilityLabel(pillText)
        .accessibilityHint(hub.t("chatErrorShowDetails"))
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
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                        copied = false
                    }
                },
                onHeaderHeightChange: { height in
                    headerHeight = height
                }
            ) {
                Form {
                    if info.hasDetails || !meta.isEmpty {
                        Section {
                            if !meta.isEmpty {
                                Label {
                                    Text(meta)
                                        .font(AppFont.font(.secondary))
                                        .foregroundStyle(p.mute)
                                } icon: {
                                    Image(systemName: "exclamationmark.triangle.fill")
                                        .font(AppFont.font(.secondary, weight: .semibold))
                                        .foregroundStyle(p.pinkInk)
                                }
                            }
                            if info.hasDetails {
                                Text(info.summary)
                                    .font(AppFont.font(.body))
                                    .foregroundStyle(p.text)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .textSelection(.enabled)
                            }
                        }
                    }

                    Section {
                        Text(info.raw)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                    }

                    if let onOpenTask, !(taskId ?? "").isEmpty {
                        Section {
                            Button {
                                showDetail = false
                                onOpenTask()
                            } label: {
                                Label(hub.t("rtOpenTask"), systemImage: "arrow.up.right.square")
                                    .frame(maxWidth: .infinity)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground()
                            .controlSize(platformControlSize)
                        }
                    }
                }
                .hubForm(compactBottom: true) { height in
                    formContentHeight = height
                }
            }
            .frame(
                minWidth: compact ? nil : 320,
                idealWidth: compact ? nil : 420,
                maxWidth: compact ? nil : 460,
                minHeight: compact ? nil : popoverHeight,
                idealHeight: compact ? nil : popoverHeight,
                maxHeight: compact ? nil : 460
            )
            .hubCompactFitDetents(compact, height: popoverHeight + 24)
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
        }
        .frame(maxWidth: 440, alignment: .center)
        .frame(maxWidth: .infinity, alignment: .center)
        .padding(.vertical, inSidebar ? 4 : 6)
        .onChange(of: showDetail) { _, open in
            if !open {
                copied = false
                formContentHeight = 0
            }
        }
    }
}
