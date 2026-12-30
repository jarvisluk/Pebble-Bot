import SwiftUI
struct MarkdownText: View {
    @Environment(\.palette) private var p; @Environment(\.dynamicTypeSize) private var dynamicTypeSize; @Environment(\.markdownFileLinkHandler) private var markdownFileLinkHandler; @Environment(\.markdownLoopbackLinkHandler) private var markdownLoopbackLinkHandler; @Environment(\.markdownImagePreviewHandler) private var markdownImagePreviewHandler; @Environment(\.markdownMessageContext) private var markdownMessageContext; var text: String
    var color: Color?
    var isStreaming: Bool = false
    enum TableAlign: Hashable {
        case left, center, right
        var swiftUI: TextAlignment { switch self { case .left: return .leading; case .center: return .center; case .right: return .trailing } }
        var frameAlign: Alignment { switch self { case .left: return .leading; case .center: return .center; case .right: return .trailing } }
    }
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
    var body: some View {
        let segments = Self.parseSegments(text, useCache: !isStreaming).segments; let lastSegIdx = segments.count - 1
        VStack(alignment: .leading, spacing: 10) {
            ForEach(segments.indices, id: \.self) { idx in
                let seg = segments[idx]
                let useSegCache = !isStreaming || idx < lastSegIdx
                switch seg {
                case let .prose(proseBlocks):
                    MarkdownProseSegmentView(blocks: proseBlocks, isFirstSegment: idx == 0, color: color, useInlineCache: useSegCache)
                        .equatable()
                case let .widget(b): block(b, isFirst: idx == 0, useInlineCache: useSegCache)
                }
            }
        }.environment(\.openURL, OpenURLAction { url in
            if let href = WorkspaceLinkResolver.extractInternalFileHref(url) { markdownFileLinkHandler?(href); return .handled }
            if let imgRef = extractMarkdownImagePreviewLink(url), let handler = markdownImagePreviewHandler {
                handler(imgRef.url, imgRef.alt)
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
    @ViewBuilder fileprivate func block(_ b: Block, isFirst: Bool = true, useInlineCache: Bool) -> some View {
        Self.renderBlock(b, palette: p, dynamicTypeSize: dynamicTypeSize, color: color, isFirst: isFirst, useInlineCache: useInlineCache)
    }
    @ViewBuilder fileprivate static func renderBlock(_ b: Block, palette p: Palette, dynamicTypeSize: DynamicTypeSize, color: Color?, isFirst: Bool = true, useInlineCache: Bool) -> some View {
        let fg = color ?? p.text; let fgTag: UInt8 = color == nil ? 1 : 0
        switch b {
        case let .code(lang, body): CodeCard(lang: lang, code: body).equatable()
        case let .math(expr): MathBlockView(expr: expr, color: fg, colorTag: fgTag).equatable()
        case let .details(summary, isOpen, inner):
            DetailsBlockView(summary: summary, initiallyOpen: isOpen) {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(inner.indices, id: \.self) { subIdx in
                        AnyView(renderBlock(inner[subIdx], palette: p, dynamicTypeSize: dynamicTypeSize, color: color, isFirst: subIdx == 0, useInlineCache: useInlineCache))
                    }
                }
            }
        case let .heading(level, t):
            let role: AppFont.Role = level == 1 ? .hero : level == 2 ? .title : level == 3 ? .cardTitle : .body
            renderInline(t, palette: p, dynamicTypeSize: dynamicTypeSize, baseColor: level >= 5 ? p.text2 : fg, colorTag: level >= 5 ? 2 : fgTag, useCache: useInlineCache).font(AppFont.font(role, weight: .bold)).foregroundStyle(level >= 5 ? p.text2 : fg).lineSpacing(2).padding(.top, isFirst ? 0 : 4)
        case .rule: Rectangle().fill(p.s3).frame(height: 1).padding(.vertical, 4).hubCollapsibleWidgetTap(inScrollView: true)
        case let .quote(level, t):
            HStack(alignment: .top, spacing: 8) {
                ForEach(0..<max(1, min(level, 4)), id: \.self) { _ in RoundedRectangle(cornerRadius: 2).fill(p.s3).frame(width: 3) }
                renderInline(t, palette: p, dynamicTypeSize: dynamicTypeSize, baseColor: p.text2, colorTag: 2, useCache: useInlineCache).font(AppFont.font(.body)).foregroundStyle(p.text2).lineSpacing(4)
            }.fixedSize(horizontal: false, vertical: true)
        case let .table(headers, aligns, rows): TableBlockView(headers: headers, aligns: aligns, rows: rows, inlineBuilder: { cellText, bold, rowIsStable in renderInline(cellText, palette: p, dynamicTypeSize: dynamicTypeSize, baseColor: fg, colorTag: fgTag, useCache: useInlineCache || rowIsStable).font(AppFont.font(.secondary, weight: bold ? .semibold : .regular)).foregroundStyle(fg) })
        case let .list(items):
            VStack(alignment: .leading, spacing: 6) {
                ForEach(items.indices, id: \.self) { itemIdx in
                    let item = items[itemIdx]
                    let groupBreak = itemIdx > 0 && item.indent < items[itemIdx - 1].indent
                    let itemStable = useInlineCache || itemIdx < items.count - 1
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        if item.task { Image(systemName: item.checked ? "checkmark.square.fill" : "square").font(AppFont.font(.secondary)).foregroundStyle(item.checked ? p.accent : p.mute).fixedSize(horizontal: true, vertical: false).accessibilityHidden(true) } else { Text(item.marker).foregroundStyle(p.mute).monospacedDigit().fixedSize(horizontal: true, vertical: false) }
                        renderInline(item.text, palette: p, dynamicTypeSize: dynamicTypeSize, baseColor: item.task && item.checked ? p.text2 : fg, colorTag: item.task && item.checked ? 2 : fgTag, useCache: itemStable).foregroundStyle(item.task && item.checked ? p.text2 : fg).strikethrough(item.task && item.checked).lineSpacing(4).fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
                    }.font(AppFont.font(.body)).padding(.leading, CGFloat(item.indent) * 16).padding(.top, groupBreak ? 6 : 0)
                }
            }
        case let .footnote(id, t):
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text("[\(id)]").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute)
                renderInline(t, palette: p, dynamicTypeSize: dynamicTypeSize, baseColor: p.text2, colorTag: 2, useCache: useInlineCache).font(AppFont.font(.caption)).foregroundStyle(p.text2)
            }
        case let .image(alt, urlStr): MarkdownImageView(alt: alt, urlString: urlStr)
        case let .para(t): renderInline(t, palette: p, dynamicTypeSize: dynamicTypeSize, baseColor: fg, colorTag: fgTag, useCache: useInlineCache).font(AppFont.font(.body)).foregroundStyle(fg).lineSpacing(4)
        }
    }
    static func compileRegex(_ pattern: String, options: NSRegularExpression.Options = []) -> NSRegularExpression { try! NSRegularExpression(pattern: pattern, options: options) }
    static func firstRange(_ rx: NSRegularExpression, in s: String, anchored: Bool = false) -> Range<String.Index>? { let nsRange = NSRange(s.startIndex..., in: s); let opts: NSRegularExpression.MatchingOptions = anchored ? [.anchored] : []; guard let m = rx.firstMatch(in: s, options: opts, range: nsRange) else { return nil }; return Range(m.range, in: s) }
    static func hasMatch(_ rx: NSRegularExpression, in s: String) -> Bool { firstRange(rx, in: s) != nil }
    private static func renderInline(_ s: String, palette p: Palette, dynamicTypeSize: DynamicTypeSize, baseColor: Color, colorTag: UInt8, useCache: Bool) -> Text {
        let mathSize = AppFont.scaledPointSize(.body, for: dynamicTypeSize)
        return Text(Self.buildInlineAttributed(s, palette: p, baseColor: baseColor, mathBaseSize: mathSize, colorTag: colorTag, useCache: useCache))
    }
}

@inline(__always)
private func scanInteractiveLinkUTF8(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
    let n = buf.count
    guard n >= 2, let base = buf.baseAddress else { return false }
    var i = 0
    while i < n {
        let b = base[i]
        if b == 0x5D /* ] */ {
            if i &+ 1 < n && base[i &+ 1] == 0x28 /* ( */ { return true }
        } else if b == 0x68 /* h */ {
            if i &+ 6 < n && base[i &+ 1] == 0x74 && base[i &+ 2] == 0x74 && base[i &+ 3] == 0x70 {
                let b4 = base[i &+ 4]
                if b4 == 0x3A /* : */ && base[i &+ 5] == 0x2F && base[i &+ 6] == 0x2F {
                    return true
                }
                if b4 == 0x73 /* s */ && i &+ 7 < n && base[i &+ 5] == 0x3A && base[i &+ 6] == 0x2F && base[i &+ 7] == 0x2F {
                    return true
                }
            }
        }
        i &+= 1
    }
    return false
}

internal func markdownContainsInteractiveLink(_ s: String) -> Bool {
    guard s.utf8.count >= 2 else { return false }
    if let hit = s.utf8.withContiguousStorageIfAvailable(scanInteractiveLinkUTF8) {
        return hit
    }
    return Array(s.utf8).withUnsafeBufferPointer(scanInteractiveLinkUTF8)
}

@inline(__always)
internal func markdownHasHTTPPrefix(_ s: String) -> Bool {
    func check(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
        let n = buf.count
        guard n >= 7, let base = buf.baseAddress else { return false }
        @inline(__always) func lower(_ b: UInt8) -> UInt8 { (b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b }
        guard lower(base[0]) == 0x68 && lower(base[1]) == 0x74 && lower(base[2]) == 0x74 && lower(base[3]) == 0x70 else {
            return false
        }
        let b4 = lower(base[4])
        if b4 == 0x3A /* : */ {
            return base[5] == 0x2F && base[6] == 0x2F
        }
        if b4 == 0x73 /* s */ && n >= 8 {
            return base[5] == 0x3A && base[6] == 0x2F && base[7] == 0x2F
        }
        return false
    }
    guard s.utf8.count >= 7 else { return false }
    if let hit = s.utf8.withContiguousStorageIfAvailable(check) { return hit }
    return Array(s.utf8).withUnsafeBufferPointer(check)
}

private struct MarkdownProseSegmentView: View, Equatable {
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    var blocks: [MarkdownText.Block]
    var isFirstSegment: Bool
    var color: Color?
    var useInlineCache: Bool
    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.useInlineCache && rhs.useInlineCache &&
            lhs.isFirstSegment == rhs.isFirstSegment &&
            lhs.color == rhs.color &&
            lhs.blocks == rhs.blocks
    }
    private static func accessibleSummary(for blocks: [MarkdownText.Block]) -> (text: String, hasInteractiveLinks: Bool) {
        var parts: [String] = []
        parts.reserveCapacity(blocks.count)
        var hasLinks = false
        func scanLinks(_ s: String) {
            guard !hasLinks else { return }
            if markdownContainsInteractiveLink(s) {
                hasLinks = true
            }
        }
        for b in blocks {
            switch b {
            case let .heading(_, t), let .para(t), let .quote(_, t):
                scanLinks(t)
                parts.append(t)
            case let .footnote(id, t):
                scanLinks(t)
                parts.append("[\(id)] \(t)")
            case let .list(items):
                for item in items {
                    scanLinks(item.text)
                    parts.append(item.text)
                }
            default:
                break
            }
        }
        return (parts.joined(separator: "\n"), hasLinks)
    }
    var body: some View {
        let ax = Self.accessibleSummary(for: blocks)
        let content = HubSelectableMarkdownProse(blocks: blocks, baseColor: color, useInlineCache: useInlineCache) {
            VStack(alignment: .leading, spacing: 10) {
                ForEach(blocks.indices, id: \.self) { pIdx in
                    let b = blocks[pIdx]
                    MarkdownText.renderBlock(b, palette: p, dynamicTypeSize: dynamicTypeSize, color: color, isFirst: isFirstSegment && pIdx == 0, useInlineCache: useInlineCache || pIdx < blocks.count - 1)
                }
            }
        }
        if ax.hasInteractiveLinks {
            content
        } else {
            content
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(ax.text)
                .accessibilityAddTraits(.isStaticText)
        }
    }
}
