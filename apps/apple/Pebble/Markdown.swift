import SwiftUI

struct MarkdownText: View {
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.markdownFileLinkHandler) private var markdownFileLinkHandler
    @Environment(\.markdownLoopbackLinkHandler) private var markdownLoopbackLinkHandler
    @Environment(\.markdownMessageContext) private var markdownMessageContext
    var text: String
    var color: Color?
    var isStreaming: Bool = false

    enum TableAlign: Hashable {
        case left, center, right
        var swiftUI: TextAlignment {
            switch self {
            case .left: return .leading
            case .center: return .center
            case .right: return .trailing
            }
        }
        var frameAlign: Alignment {
            switch self {
            case .left: return .leading
            case .center: return .center
            case .right: return .trailing
            }
        }
    }

    struct ListItem: Hashable {
        let marker: String
        let task: Bool
        let checked: Bool
        let indent: Int
        let text: String
    }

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

    var body: some View {
        let blocks = Self.parse(text, useCache: !isStreaming)
        let segments = Self.groupRenderSegments(blocks)
        let lastSegIdx = segments.count - 1
        VStack(alignment: .leading, spacing: 10) {
            ForEach(Array(segments.enumerated()), id: \.offset) { idx, seg in
                let useSegCache = !isStreaming || idx < lastSegIdx
                switch seg {
                case let .prose(proseBlocks):
                    HubSelectableMarkdownProse(
                        blocks: proseBlocks,
                        baseColor: color,
                        useInlineCache: useSegCache
                    ) {
                        VStack(alignment: .leading, spacing: 10) {
                            ForEach(Array(proseBlocks.enumerated()), id: \.offset) { pIdx, b in
                                block(b, isFirst: idx == 0 && pIdx == 0, useInlineCache: useSegCache || pIdx < proseBlocks.count - 1)
                            }
                        }
                    }
                case let .widget(b):
                    block(b, isFirst: idx == 0, useInlineCache: useSegCache)
                }
            }
        }
        .environment(\.openURL, OpenURLAction { url in
            if let href = WorkspaceLinkResolver.extractInternalFileHref(url) {
                markdownFileLinkHandler?(href)
                return .handled
            }
            if let loopback = parseLoopbackHttpLink(url.absoluteString),
               let handler = markdownLoopbackLinkHandler {
                handler(loopback, markdownMessageContext)
                return .handled
            }
            return .systemAction
        })
    }

    @ViewBuilder
    private func block(_ b: Block, isFirst: Bool = true, useInlineCache: Bool) -> some View {
        let fg = color ?? p.text
        let fgTag: UInt8 = color == nil ? 1 : 0
        switch b {
        case let .code(lang, body):
            CodeCard(lang: lang, code: body)
        case let .math(expr):
            MathBlockView(expr: expr, color: fg)
        case let .details(summary, isOpen, inner):
            DetailsBlockView(summary: summary, initiallyOpen: isOpen) {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array(inner.enumerated()), id: \.offset) { subIdx, sub in
                        AnyView(block(sub, isFirst: subIdx == 0, useInlineCache: useInlineCache))
                    }
                }
            }
        case let .heading(level, t):
            let role: AppFont.Role = level == 1 ? .hero : level == 2 ? .title : level == 3 ? .cardTitle : .body
            inline(t, baseColor: level >= 5 ? p.text2 : fg, colorTag: level >= 5 ? 2 : fgTag, useCache: useInlineCache)
                .font(AppFont.font(role, weight: .bold))
                .foregroundStyle(level >= 5 ? p.text2 : fg)
                .lineSpacing(2)
                .padding(.top, isFirst ? 0 : 4)
        case .rule:
            Rectangle().fill(p.s3).frame(height: 1).padding(.vertical, 4)
        case let .quote(level, t):
            HStack(alignment: .top, spacing: 8) {
                ForEach(0..<max(1, min(level, 4)), id: \.self) { _ in
                    RoundedRectangle(cornerRadius: 2).fill(p.s3).frame(width: 3)
                }
                inline(t, baseColor: p.text2, colorTag: 2, useCache: useInlineCache)
                    .font(AppFont.font(.body))
                    .foregroundStyle(p.text2)
                    .lineSpacing(4)
            }
            .fixedSize(horizontal: false, vertical: true)
        case let .table(headers, aligns, rows):
            TableBlockView(headers: headers, aligns: aligns, rows: rows, inlineBuilder: { cellText, bold in
                inline(cellText, baseColor: fg, colorTag: fgTag, useCache: useInlineCache)
                    .font(AppFont.font(.secondary, weight: bold ? .semibold : .regular))
                    .foregroundStyle(fg)
            })
        case let .list(items):
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(items.enumerated()), id: \.offset) { itemIdx, item in
                    let groupBreak = itemIdx > 0 && item.indent < items[itemIdx - 1].indent
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        if item.task {
                            Image(systemName: item.checked ? "checkmark.square.fill" : "square")
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(item.checked ? p.accent : p.mute)
                        } else {
                            Text(item.marker)
                                .foregroundStyle(p.mute)
                                .monospacedDigit()
                        }
                        inline(item.text, baseColor: item.task && item.checked ? p.text2 : fg, colorTag: item.task && item.checked ? 2 : fgTag, useCache: useInlineCache)
                            .foregroundStyle(item.task && item.checked ? p.text2 : fg)
                            .strikethrough(item.task && item.checked)
                            .lineSpacing(4)
                    }
                    .font(AppFont.font(.body))
                    .padding(.leading, CGFloat(item.indent) * 16)
                    .padding(.top, groupBreak ? 6 : 0)
                }
            }
        case let .footnote(id, t):
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text("[\(id)]")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                inline(t, baseColor: p.text2, colorTag: 2, useCache: useInlineCache)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
            }
        case let .image(alt, urlStr):
            MarkdownImageView(alt: alt, urlString: urlStr)
        case let .para(t):
            inline(t, baseColor: fg, colorTag: fgTag, useCache: useInlineCache)
                .font(AppFont.font(.body))
                .foregroundStyle(fg)
                .lineSpacing(4)
        }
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

    static func hasMatch(_ rx: NSRegularExpression, in s: String) -> Bool {
        firstRange(rx, in: s) != nil
    }

    private func inline(_ s: String, baseColor: Color, colorTag: UInt8, useCache: Bool) -> Text {
        let mathSize = AppFont.scaledPointSize(.body, for: dynamicTypeSize)
        return Text(Self.buildInlineAttributed(s, palette: p, baseColor: baseColor, mathBaseSize: mathSize, colorTag: colorTag, useCache: useCache))
    }
}
