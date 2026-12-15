import SwiftUI
#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

struct MessageActionCallbacks {
    var messageId: String
    var onReply: (() -> Void)?
    var onQuoteSelection: ((String) -> Void)?
    var onCopy: (() -> Void)?
    var onSelectText: (() -> Void)?
}

private struct MessageActionCallbacksKey: EnvironmentKey {
    static let defaultValue: MessageActionCallbacks? = nil
}

extension EnvironmentValues {
    var messageActionCallbacks: MessageActionCallbacks? {
        get { self[MessageActionCallbacksKey.self] }
        set { self[MessageActionCallbacksKey.self] = newValue }
    }
}

enum MarkdownRenderSegment: Hashable {
    case prose([MarkdownText.Block])
    case widget(MarkdownText.Block)
}

extension MarkdownText {
    static func isProseSelectableBlock(_ block: Block) -> Bool {
        switch block {
        case .heading, .para, .list, .quote, .footnote:
            return true
        case .code, .math, .details, .table, .image, .rule:
            return false
        }
    }

    static func groupRenderSegments(_ blocks: [Block]) -> [MarkdownRenderSegment] {
        var out: [MarkdownRenderSegment] = []
        var buf: [Block] = []
        for b in blocks {
            if isProseSelectableBlock(b) {
                buf.append(b)
            } else {
                if !buf.isEmpty {
                    out.append(.prose(buf))
                    buf = []
                }
                out.append(.widget(b))
            }
        }
        if !buf.isEmpty {
            out.append(.prose(buf))
        }
        return out
    }
}

struct HubSelectableMarkdownProse<Fallback: View>: View {
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.markdownFileLinkHandler) private var markdownFileLinkHandler
    @Environment(\.markdownLoopbackLinkHandler) private var markdownLoopbackLinkHandler
    @Environment(\.markdownMessageContext) private var markdownMessageContext
    @Environment(\.messageActionCallbacks) private var messageActions

    var blocks: [MarkdownText.Block]
    var baseColor: Color?
    var useInlineCache: Bool
    @ViewBuilder var fallback: () -> Fallback

    var body: some View {
        #if os(macOS)
        let fg = baseColor ?? p.text
        let fgTag: UInt8 = baseColor == nil ? 1 : 0
        let built = buildMacMarkdownAttributedString(
            blocks: blocks,
            palette: p,
            fg: fg,
            fgTag: fgTag,
            dynamicTypeSize: dynamicTypeSize,
            useCache: useInlineCache
        )
        let renderKey = MacSelectableRenderKey(
            id: "\(p.dark ? 1 : 0)|\(L.lang)|\(fgTag)|\(blocks.hashValue)",
            textLength: built.length
        )
        HubMacSelectableTextView(
            attributedText: built,
            renderKey: renderKey,
            quoteBarColor: NSColor(p.s3),
            actions: messageActions,
            onOpenURL: { url in
                handleMarkdownURL(url)
            }
        )
        #else
        if messageActions != nil {
            fallback()
                .textSelection(.disabled)
        } else {
            fallback()
                .textSelection(.enabled)
        }
        #endif
    }

    #if os(macOS)
    private func handleMarkdownURL(_ url: URL) {
        if let href = WorkspaceLinkResolver.extractInternalFileHref(url) {
            markdownFileLinkHandler?(href)
            return
        }
        if let loopback = parseLoopbackHttpLink(url.absoluteString),
           let handler = markdownLoopbackLinkHandler {
            handler(loopback, markdownMessageContext)
            return
        }
        NSWorkspace.shared.open(url)
    }
    #endif
}

struct HubSelectablePlainText: View {
    @Environment(\.palette) private var p
    @Environment(\.messageActionCallbacks) private var messageActions

    var text: String
    var attributed: AttributedString? = nil
    var fontRole: AppFont.Role = .body
    var monospaced: Bool = false
    var color: Color? = nil
    var onOpenURL: ((URL) -> Void)? = nil

    var body: some View {
        #if os(macOS)
        let fg = color ?? p.text
        let nsAttr: NSAttributedString = {
            if let attributed {
                let baseFont = monospaced
                    ? AppFont.platformMonospacedFont(fontRole)
                    : AppFont.platformFont(fontRole)
                let para = NSMutableParagraphStyle()
                para.lineSpacing = 3
                return convertSwiftAttributedString(attributed, baseFont: baseFont, baseColor: NSColor(fg), paragraphStyle: para)
            }
            let baseFont = monospaced
                ? AppFont.platformMonospacedFont(fontRole)
                : AppFont.platformFont(fontRole)
            let para = NSMutableParagraphStyle()
            para.lineSpacing = 3
            return NSAttributedString(string: text, attributes: [
                .font: baseFont,
                .foregroundColor: NSColor(fg),
                .paragraphStyle: para,
            ])
        }()
        let keyStr = attributed.map { "\($0.hashValue)" } ?? text
        let renderKey = MacSelectableRenderKey(
            id: "plain|\(p.dark ? 1 : 0)|\(monospaced ? 1 : 0)|\(keyStr.hashValue)",
            textLength: nsAttr.length
        )
        HubMacSelectableTextView(
            attributedText: nsAttr,
            renderKey: renderKey,
            quoteBarColor: NSColor(p.s3),
            actions: messageActions,
            onOpenURL: { url in
                if let onOpenURL {
                    onOpenURL(url)
                } else {
                    NSWorkspace.shared.open(url)
                }
            }
        )
        #else
        let content = Group {
            if let attributed {
                Text(attributed)
                    .font(AppFont.font(fontRole, design: monospaced ? .monospaced : .default))
            } else {
                Text(text)
                    .font(AppFont.font(fontRole, design: monospaced ? .monospaced : .default))
            }
        }
        .foregroundStyle(color ?? p.text)
        if messageActions != nil {
            content.textSelection(.disabled)
        } else {
            content.textSelection(.enabled)
        }
        #endif
    }
}

extension View {
    @ViewBuilder
    func hubMessageBubbleContextMenu(
        onReply: (() -> Void)?,
        onCopy: (() -> Void)?,
        onSelectText: (() -> Void)?
    ) -> some View {
        if onReply != nil || onCopy != nil || onSelectText != nil {
            self.contextMenu {
                if let onReply {
                    Button {
                        onReply()
                    } label: {
                        Label(L.t("msgReply"), systemImage: "arrowshape.turn.up.left")
                    }
                }
                if let onCopy {
                    Button {
                        onCopy()
                    } label: {
                        Label(L.t("copy"), systemImage: "doc.on.doc")
                    }
                }
                #if !os(macOS)
                if let onSelectText {
                    Button {
                        onSelectText()
                    } label: {
                        Label(L.t("msgSelectText"), systemImage: "text.cursor")
                    }
                }
                #endif
            }
        } else {
            self
        }
    }
}

struct HubFreeSelectTextView: View {
    @Environment(\.palette) private var p
    var text: String
    @Binding var selectedText: String

    var body: some View {
        #if canImport(UIKit)
        HubUIKitFreeSelectTextView(text: text, textColor: UIColor(p.text), selectedText: $selectedText)
        #elseif canImport(AppKit)
        HubAppKitFreeSelectTextView(text: text, textColor: NSColor(p.text), selectedText: $selectedText)
        #endif
    }
}

#if os(macOS)
private let pebbleQuoteLevelAttrKey = NSAttributedString.Key("pebble.quoteLevel")
internal let pebbleInlineBackgroundColorAttrKey = NSAttributedString.Key("pebble.inlineBackgroundColor")

private struct MacSelectableRenderKey: Equatable {
    var id: String
    var textLength: Int
}

private func applyTraits(_ traits: NSFontTraitMask, to font: NSFont) -> NSFont {
    let converted = NSFontManager.shared.convert(font, toHaveTrait: traits)
    return converted
}

private func convertSwiftAttributedString(
    _ attr: AttributedString,
    baseFont: NSFont,
    baseColor: NSColor,
    paragraphStyle: NSParagraphStyle,
    strikethroughOverride: Bool = false
) -> NSMutableAttributedString {
    let out = NSMutableAttributedString()
    for run in attr.runs {
        let sub = String(attr[run.range].characters)
        if sub.isEmpty { continue }
        var font = baseFont
        var isCode = false
        if let intent = run.inlinePresentationIntent {
            if intent.contains(.code) {
                isCode = true
                font = AppFont.platformMonospacedFont(.secondary)
            }
            if intent.contains(.stronglyEmphasized) {
                font = applyTraits(.boldFontMask, to: font)
            }
            if intent.contains(.emphasized) {
                font = applyTraits(.italicFontMask, to: font)
            }
        }
        if let offset = run.baselineOffset, abs(offset) > 0.5, !isCode {
            font = AppFont.platformFont(.caption, weight: offset >= 3.5 ? .semibold : .regular)
        }
        var attrs: [NSAttributedString.Key: Any] = [
            .font: font,
            .foregroundColor: run.foregroundColor.map { NSColor($0) } ?? baseColor,
            .paragraphStyle: paragraphStyle,
        ]
        if let bg = run.backgroundColor {
            attrs[pebbleInlineBackgroundColorAttrKey] = NSColor(bg)
        }
        if let link = run.link {
            attrs[.link] = link
        }
        if strikethroughOverride || run.strikethroughStyle != nil {
            attrs[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
        }
        if run.underlineStyle != nil {
            attrs[.underlineStyle] = NSUnderlineStyle.single.rawValue
        }
        if let offset = run.baselineOffset, abs(offset) > 0.01 {
            attrs[.baselineOffset] = offset
        }
        out.append(NSAttributedString(string: sub, attributes: attrs))
    }
    return out
}

internal func buildMacMarkdownAttributedString(
    blocks: [MarkdownText.Block],
    palette: Palette,
    fg: Color,
    fgTag: UInt8,
    dynamicTypeSize: DynamicTypeSize,
    useCache: Bool
) -> NSAttributedString {
    let doc = NSMutableAttributedString()
    let mathSize = AppFont.scaledPointSize(.body, for: dynamicTypeSize)
    let baseNSColor = NSColor(fg)
    let muteNSColor = NSColor(palette.mute)
    let text2NSColor = NSColor(palette.text2)
    let accentNSColor = NSColor(palette.accent)

    for (blockIdx, block) in blocks.enumerated() {
        let isLastBlock = blockIdx == blocks.count - 1
        if blockIdx > 0 {
            doc.append(NSAttributedString(string: "\n"))
        }

        switch block {
        case let .heading(level, t):
            let role: AppFont.Role = level == 1 ? .hero : level == 2 ? .title : level == 3 ? .cardTitle : .body
            let headFont = AppFont.platformFont(role, weight: .bold)
            let headColor = level >= 5 ? palette.text2 : fg
            let headNSColor = level >= 5 ? text2NSColor : baseNSColor
            let para = NSMutableParagraphStyle()
            para.lineSpacing = 3
            para.paragraphSpacingBefore = blockIdx > 0 ? 4 : 0
            para.paragraphSpacing = isLastBlock ? 0 : 10
            let inlineAttr = MarkdownText.buildInlineAttributed(
                t,
                palette: palette,
                baseColor: headColor,
                mathBaseSize: mathSize,
                colorTag: level >= 5 ? 2 : fgTag,
                useCache: useCache
            )
            doc.append(convertSwiftAttributedString(inlineAttr, baseFont: headFont, baseColor: headNSColor, paragraphStyle: para))

        case let .para(t):
            let bodyFont = AppFont.platformFont(.body)
            let para = NSMutableParagraphStyle()
            para.lineSpacing = 4
            para.paragraphSpacing = isLastBlock ? 0 : 10
            let inlineAttr = MarkdownText.buildInlineAttributed(
                t,
                palette: palette,
                baseColor: fg,
                mathBaseSize: mathSize,
                colorTag: fgTag,
                useCache: useCache
            )
            doc.append(convertSwiftAttributedString(inlineAttr, baseFont: bodyFont, baseColor: baseNSColor, paragraphStyle: para))

        case let .list(items):
            let bodyFont = AppFont.platformFont(.body)
            for (itemIdx, item) in items.enumerated() {
                if itemIdx > 0 {
                    doc.append(NSAttributedString(string: "\n"))
                }
                let isLastItem = itemIdx == items.count - 1
                let indentPx = CGFloat(item.indent) * 16
                let markerGap: CGFloat = item.marker.count > 2 ? 26 : 18
                let para = NSMutableParagraphStyle()
                para.lineSpacing = 4
                para.firstLineHeadIndent = indentPx
                para.headIndent = indentPx + markerGap
                para.tabStops = [NSTextTab(textAlignment: .left, location: indentPx + markerGap)]
                para.paragraphSpacing = isLastItem ? (isLastBlock ? 0 : 8) : 5

                let markerText: String
                let markerColor: NSColor
                if item.task {
                    markerText = (item.checked ? "☑" : "☐") + "\t"
                    markerColor = item.checked ? accentNSColor : muteNSColor
                } else {
                    markerText = item.marker + "\t"
                    markerColor = muteNSColor
                }
                doc.append(NSAttributedString(string: markerText, attributes: [
                    .font: bodyFont,
                    .foregroundColor: markerColor,
                    .paragraphStyle: para,
                ]))
                let itemBaseColor = (item.task && item.checked) ? palette.text2 : fg
                let itemNSColor = (item.task && item.checked) ? text2NSColor : baseNSColor
                let inlineAttr = MarkdownText.buildInlineAttributed(
                    item.text,
                    palette: palette,
                    baseColor: itemBaseColor,
                    mathBaseSize: mathSize,
                    colorTag: (item.task && item.checked) ? 2 : fgTag,
                    useCache: useCache
                )
                doc.append(convertSwiftAttributedString(
                    inlineAttr,
                    baseFont: bodyFont,
                    baseColor: itemNSColor,
                    paragraphStyle: para,
                    strikethroughOverride: item.task && item.checked
                ))
            }

        case let .quote(level, t):
            let clamped = max(1, min(level, 4))
            let indent = CGFloat(clamped) * 11 + 4
            let bodyFont = AppFont.platformFont(.body)
            let para = NSMutableParagraphStyle()
            para.lineSpacing = 4
            para.firstLineHeadIndent = indent
            para.headIndent = indent
            para.paragraphSpacing = isLastBlock ? 0 : 10
            let inlineAttr = MarkdownText.buildInlineAttributed(
                t,
                palette: palette,
                baseColor: palette.text2,
                mathBaseSize: mathSize,
                colorTag: 2,
                useCache: useCache
            )
            let chunk = convertSwiftAttributedString(inlineAttr, baseFont: bodyFont, baseColor: text2NSColor, paragraphStyle: para)
            chunk.addAttribute(pebbleQuoteLevelAttrKey, value: clamped, range: NSRange(location: 0, length: chunk.length))
            doc.append(chunk)

        case let .footnote(id, t):
            let capFont = AppFont.platformFont(.caption)
            let capBold = AppFont.platformFont(.caption, weight: .semibold)
            let para = NSMutableParagraphStyle()
            para.lineSpacing = 3
            para.paragraphSpacing = isLastBlock ? 0 : 6
            doc.append(NSAttributedString(string: "[\(id)] ", attributes: [
                .font: capBold,
                .foregroundColor: muteNSColor,
                .paragraphStyle: para,
            ]))
            let inlineAttr = MarkdownText.buildInlineAttributed(
                t,
                palette: palette,
                baseColor: palette.text2,
                mathBaseSize: mathSize,
                colorTag: 2,
                useCache: useCache
            )
            doc.append(convertSwiftAttributedString(inlineAttr, baseFont: capFont, baseColor: text2NSColor, paragraphStyle: para))

        default:
            break
        }
    }

    return doc
}

internal final class HubSelectableNSTextView: NSTextView {
    private static weak var activeSelectionOwner: HubSelectableNSTextView?

    static func makeTextKit1() -> HubSelectableNSTextView {
        let storage = NSTextStorage()
        let lm = NSLayoutManager()
        let tc = NSTextContainer(size: NSSize(width: 10_000, height: CGFloat.greatestFiniteMagnitude))
        tc.lineFragmentPadding = 0
        tc.widthTracksTextView = false
        lm.addTextContainer(tc)
        storage.addLayoutManager(lm)
        let tv = HubSelectableNSTextView(frame: .zero, textContainer: tc)
        tv.isEditable = false
        tv.isSelectable = true
        tv.isRichText = true
        tv.drawsBackground = false
        tv.isVerticallyResizable = false
        tv.isHorizontallyResizable = false
        tv.textContainerInset = .zero
        tv.linkTextAttributes = [.cursor: NSCursor.pointingHand]
        tv.usesAdaptiveColorMappingForDarkAppearance = false
        return tv
    }

    func measureSize(proposedWidth: CGFloat?) -> CGSize {
        guard let lm = layoutManager, let tc = textContainer else { return .zero }
        if let w = proposedWidth, w.isFinite, w <= 0 {
            return CGSize(width: 1, height: 1)
        }
        let maxW: CGFloat = (proposedWidth.flatMap { $0.isFinite && $0 > 0 ? $0 : nil }) ?? 10_000
        tc.containerSize = NSSize(width: maxW, height: .greatestFiniteMagnitude)
        lm.ensureLayout(for: tc)
        let used = lm.usedRect(for: tc)
        let rawW = ceil(used.maxX) + 2
        let width = proposedWidth.flatMap { $0.isFinite && $0 > 0 ? min($0, rawW) : nil } ?? rawW
        return CGSize(width: max(1, width), height: max(1, ceil(used.height)))
    }

    var quoteBarColor: NSColor = .separatorColor
    var messageActions: MessageActionCallbacks?
    var onOpenURL: ((URL) -> Void)?

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool {
        true
    }

    override func mouseDown(with event: NSEvent) {
        if let prev = Self.activeSelectionOwner, prev !== self, prev.selectedRange().length > 0 {
            prev.setSelectedRange(NSRange(location: 0, length: 0))
        }
        Self.activeSelectionOwner = self
        super.mouseDown(with: event)
    }

    override func layout() {
        super.layout()
        if let tc = textContainer, bounds.width > 0 {
            let target = NSSize(width: bounds.width, height: .greatestFiniteMagnitude)
            if abs(tc.containerSize.width - target.width) > 0.5 {
                tc.containerSize = target
                layoutManager?.ensureLayout(for: tc)
            }
        }
    }

    override func drawBackground(in rect: NSRect) {
        for segment in inlineBackgroundSegments(in: rect) {
            segment.color.setFill()
            NSBezierPath(roundedRect: segment.rect, xRadius: 4, yRadius: 4).fill()
        }
        super.drawBackground(in: rect)
        guard let storage = textStorage, let lm = layoutManager, let tc = textContainer, storage.length > 0 else { return }
        let fullRange = NSRange(location: 0, length: storage.length)
        quoteBarColor.setFill()
        storage.enumerateAttribute(pebbleQuoteLevelAttrKey, in: fullRange, options: []) { value, range, _ in
            guard let level = value as? Int, level > 0 else { return }
            let glyphRange = lm.glyphRange(forCharacterRange: range, actualCharacterRange: nil)
            let blockRect = lm.boundingRect(forGlyphRange: glyphRange, in: tc)
            guard blockRect.height > 1 else { return }
            let clamped = max(1, min(level, 4))
            for idx in 0..<clamped {
                let x = CGFloat(idx) * 11
                let barRect = NSRect(x: x, y: blockRect.minY + 1, width: 3, height: max(4, blockRect.height - 2))
                NSBezierPath(roundedRect: barRect, xRadius: 1.5, yRadius: 1.5).fill()
            }
        }
    }

    internal func inlineBackgroundSegments(in dirtyRect: NSRect? = nil) -> [(rect: NSRect, color: NSColor)] {
        guard let storage = textStorage, let lm = layoutManager, let tc = textContainer, storage.length > 0 else {
            return []
        }
        lm.ensureLayout(for: tc)
        let fullRange = NSRange(location: 0, length: storage.length)
        let origin = textContainerOrigin
        let maxContainerWidth = tc.containerSize.width
        let nsString = storage.string as NSString
        let totalGlyphs = lm.numberOfGlyphs
        let isNewline: (unichar) -> Bool = { code in
            guard let scalar = UnicodeScalar(code) else { return false }
            return CharacterSet.newlines.contains(scalar)
        }
        let isWhitespace: (unichar) -> Bool = { code in
            guard let scalar = UnicodeScalar(code) else { return false }
            return CharacterSet.whitespaces.contains(scalar)
        }
        var segments: [(rect: NSRect, color: NSColor)] = []

        storage.enumerateAttribute(pebbleInlineBackgroundColorAttrKey, in: fullRange, options: []) { value, range, _ in
            guard let color = value as? NSColor else { return }
            let glyphRange = lm.glyphRange(forCharacterRange: range, actualCharacterRange: nil)
            guard glyphRange.length > 0 else { return }

            lm.enumerateLineFragments(forGlyphRange: glyphRange) { _, usedRect, _, lineGlyphRange, _ in
                var lineRunGlyphRange = NSIntersectionRange(lineGlyphRange, glyphRange)
                while lineRunGlyphRange.length > 0 {
                    let firstGlyph = lineRunGlyphRange.location
                    let props = lm.propertyForGlyph(at: firstGlyph)
                    let charIdx = lm.characterIndexForGlyph(at: firstGlyph)
                    let ch = charIdx < nsString.length ? nsString.character(at: charIdx) : 0
                    if props.contains(.controlCharacter) || isNewline(ch) {
                        lineRunGlyphRange.location += 1
                        lineRunGlyphRange.length -= 1
                    } else {
                        break
                    }
                }
                while lineRunGlyphRange.length > 0 {
                    let lastGlyph = NSMaxRange(lineRunGlyphRange) - 1
                    let props = lm.propertyForGlyph(at: lastGlyph)
                    let charIdx = lm.characterIndexForGlyph(at: lastGlyph)
                    let ch = charIdx < nsString.length ? nsString.character(at: charIdx) : 0
                    let isNewlineOrControl = props.contains(.controlCharacter) || isNewline(ch)
                    let isWrappedTrailingSpace = NSMaxRange(lineRunGlyphRange) < NSMaxRange(glyphRange)
                        && isWhitespace(ch)
                    if isNewlineOrControl || isWrappedTrailingSpace {
                        lineRunGlyphRange.length -= 1
                    } else {
                        break
                    }
                }
                guard lineRunGlyphRange.length > 0 else { return }

                let glyphBounds = lm.boundingRect(forGlyphRange: lineRunGlyphRange, in: tc)
                let rawMinX = max(glyphBounds.minX, usedRect.minX)
                let rawMaxX = min(glyphBounds.maxX, usedRect.maxX)
                guard rawMaxX > rawMinX else { return }

                let hPad: CGFloat = 1.5
                let minX = max(0, rawMinX - hPad)
                let maxX = min(maxContainerWidth, rawMaxX + hPad)
                guard maxX > minX else { return }

                let firstCharIdx = lm.characterIndexForGlyph(at: lineRunGlyphRange.location)
                let paraStyle = firstCharIdx < nsString.length
                    ? storage.attribute(.paragraphStyle, at: firstCharIdx, effectiveRange: nil) as? NSParagraphStyle
                    : nil
                let lastLineGlyph = NSMaxRange(lineRunGlyphRange) - 1
                let lastLineCharIdx = lm.characterIndexForGlyph(at: lastLineGlyph)
                let isParagraphEnd = NSMaxRange(lineGlyphRange) >= totalGlyphs
                    || (lastLineCharIdx < nsString.length && isNewline(nsString.character(at: lastLineCharIdx)))
                let appliedLineSpacing = isParagraphEnd ? 0 : max(0, paraStyle?.lineSpacing ?? 0)
                let contentBottom = max(usedRect.minY + 4, usedRect.maxY - appliedLineSpacing)
                let vInset: CGFloat = (contentBottom - usedRect.minY) > 6 ? 0.5 : 0
                let minY = usedRect.minY + vInset
                let maxY = contentBottom - vInset
                guard maxY > minY else { return }

                let bgRect = NSRect(x: minX + origin.x, y: minY + origin.y, width: maxX - minX, height: maxY - minY)
                if let dirtyRect, !bgRect.intersects(dirtyRect) { return }
                segments.append((rect: bgRect, color: color))
            }
        }
        return segments
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        let baseMenu = super.menu(for: event) ?? NSMenu()
        guard let actions = messageActions else { return baseMenu }
        let selected = currentSelectedSubstring()
        var customItems: [NSMenuItem] = []

        if !selected.isEmpty, actions.onQuoteSelection != nil {
            let item = NSMenuItem(title: L.t("msgQuoteSelection"), action: #selector(handleQuoteSelection), keyEquivalent: "")
            item.target = self
            customItems.append(item)
        }
        if actions.onReply != nil {
            let item = NSMenuItem(title: L.t("msgReply"), action: #selector(handleReplyAction), keyEquivalent: "")
            item.target = self
            customItems.append(item)
        }
        if selected.isEmpty, actions.onCopy != nil {
            let item = NSMenuItem(title: L.t("copy"), action: #selector(handleCopyAllAction), keyEquivalent: "")
            item.target = self
            customItems.append(item)
        }

        if !customItems.isEmpty {
            if !baseMenu.items.isEmpty {
                baseMenu.insertItem(.separator(), at: 0)
            }
            for item in customItems.reversed() {
                baseMenu.insertItem(item, at: 0)
            }
        }
        return baseMenu
    }

    private func currentSelectedSubstring() -> String {
        let range = selectedRange()
        guard range.length > 0, let str = textStorage?.string as NSString?,
              range.location + range.length <= str.length else { return "" }
        return str.substring(with: range).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    @objc private func handleQuoteSelection() {
        let sel = currentSelectedSubstring()
        guard !sel.isEmpty else { return }
        messageActions?.onQuoteSelection?(sel)
    }

    @objc private func handleReplyAction() {
        messageActions?.onReply?()
    }

    @objc private func handleCopyAllAction() {
        messageActions?.onCopy?()
    }
}

private struct HubMacSelectableTextView: NSViewRepresentable {
    var attributedText: NSAttributedString
    var renderKey: MacSelectableRenderKey
    var quoteBarColor: NSColor
    var actions: MessageActionCallbacks?
    var onOpenURL: (URL) -> Void

    final class Coordinator: NSObject, NSTextViewDelegate {
        var lastRenderKey: MacSelectableRenderKey?
        var onOpenURL: ((URL) -> Void)?

        func textView(_ textView: NSTextView, clickedOnLink link: Any, at charIndex: Int) -> Bool {
            if let url = link as? URL {
                onOpenURL?(url)
                return true
            }
            if let str = link as? String, let url = URL(string: str) {
                onOpenURL?(url)
                return true
            }
            return false
        }
    }

    func makeCoordinator() -> Coordinator {
        Coordinator()
    }

    func makeNSView(context: Context) -> HubSelectableNSTextView {
        let tv = HubSelectableNSTextView.makeTextKit1()
        tv.delegate = context.coordinator
        context.coordinator.onOpenURL = onOpenURL
        tv.quoteBarColor = quoteBarColor
        tv.messageActions = actions
        tv.onOpenURL = onOpenURL
        tv.textStorage?.setAttributedString(attributedText)
        context.coordinator.lastRenderKey = renderKey
        return tv
    }

    func updateNSView(_ tv: HubSelectableNSTextView, context: Context) {
        context.coordinator.onOpenURL = onOpenURL
        tv.quoteBarColor = quoteBarColor
        tv.messageActions = actions
        tv.onOpenURL = onOpenURL
        if context.coordinator.lastRenderKey != renderKey {
            let prevRange = tv.selectedRange()
            tv.textStorage?.setAttributedString(attributedText)
            if prevRange.length > 0, prevRange.location + prevRange.length <= attributedText.length {
                tv.setSelectedRange(prevRange)
            }
            context.coordinator.lastRenderKey = renderKey
            tv.invalidateIntrinsicContentSize()
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: HubSelectableNSTextView, context: Context) -> CGSize? {
        nsView.measureSize(proposedWidth: proposal.width)
    }
}

private struct HubAppKitFreeSelectTextView: NSViewRepresentable {
    var text: String
    var textColor: NSColor
    @Binding var selectedText: String

    final class Coordinator: NSObject, NSTextViewDelegate {
        @Binding var selectedText: String
        init(selectedText: Binding<String>) {
            _selectedText = selectedText
        }

        func textViewDidChangeSelection(_ notification: Notification) {
            guard let tv = notification.object as? NSTextView,
                  let ns = tv.textStorage?.string as NSString? else { return }
            let r = tv.selectedRange()
            if r.length > 0, r.location + r.length <= ns.length {
                let next = ns.substring(with: r).trimmingCharacters(in: .whitespacesAndNewlines)
                if selectedText != next { selectedText = next }
            } else if !selectedText.isEmpty {
                selectedText = ""
            }
        }
    }

    func makeCoordinator() -> Coordinator {
        Coordinator(selectedText: $selectedText)
    }

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSScrollView()
        scroll.hasVerticalScroller = true
        scroll.drawsBackground = false
        let tv = NSTextView()
        tv.isEditable = false
        tv.isSelectable = true
        tv.drawsBackground = false
        tv.font = AppFont.platformFont(.body)
        tv.textColor = textColor
        tv.textContainerInset = NSSize(width: 12, height: 12)
        tv.string = text
        tv.delegate = context.coordinator
        tv.isVerticallyResizable = true
        tv.isHorizontallyResizable = false
        tv.autoresizingMask = [.width]
        tv.textContainer?.widthTracksTextView = true
        scroll.documentView = tv
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let tv = scroll.documentView as? NSTextView else { return }
        tv.textColor = textColor
        if tv.string != text {
            tv.string = text
        }
    }
}
#elseif canImport(UIKit)
private struct HubUIKitFreeSelectTextView: UIViewRepresentable {
    var text: String
    var textColor: UIColor
    @Binding var selectedText: String

    final class Coordinator: NSObject, UITextViewDelegate {
        @Binding var selectedText: String
        init(selectedText: Binding<String>) {
            _selectedText = selectedText
        }

        func textViewDidChangeSelection(_ textView: UITextView) {
            let r = textView.selectedRange
            guard let ns = textView.text as NSString? else { return }
            if r.length > 0, r.location + r.length <= ns.length {
                let next = ns.substring(with: r).trimmingCharacters(in: .whitespacesAndNewlines)
                if selectedText != next { selectedText = next }
            } else if !selectedText.isEmpty {
                selectedText = ""
            }
        }
    }

    func makeCoordinator() -> Coordinator {
        Coordinator(selectedText: $selectedText)
    }

    func makeUIView(context: Context) -> UITextView {
        let tv = UITextView()
        tv.isEditable = false
        tv.isSelectable = true
        tv.backgroundColor = .clear
        tv.font = AppFont.platformFont(.body)
        tv.textColor = textColor
        tv.textContainerInset = UIEdgeInsets(top: 14, left: 16, bottom: 20, right: 16)
        tv.text = text
        tv.delegate = context.coordinator
        return tv
    }

    func updateUIView(_ tv: UITextView, context: Context) {
        tv.textColor = textColor
        if tv.text != text {
            tv.text = text
        }
    }
}
#endif
