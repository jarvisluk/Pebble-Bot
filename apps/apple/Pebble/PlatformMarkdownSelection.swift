import SwiftUI
#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif
struct MessageActionCallbacks { var messageId: String; var onReply: (() -> Void)?; var onQuoteSelection: ((String) -> Void)?; var onForward: (() -> Void)? = nil; var onStartMultiSelect: (() -> Void)? = nil; var onCopy: (() -> Void)?; var onSelectText: (() -> Void)?; var onRetry: (() -> Void)? = nil; var onDeleteFailed: (() -> Void)? = nil; var onSteerQueued: (() -> Void)? = nil; var steerQueuedLabel: String? = nil; var onDeleteQueued: (() -> Void)? = nil; var onViewSubsession: (() -> Void)? = nil; var viewSubsessionSubtitle: String? = nil }
private struct MessageActionCallbacksKey: EnvironmentKey { static let defaultValue: MessageActionCallbacks? = nil }
private struct BubbleBodyPlainClickActionKey: EnvironmentKey { static let defaultValue: (() -> Void)? = nil }
private struct ChatMultiSelectActiveKey: EnvironmentKey { static let defaultValue: Bool = false }
extension EnvironmentValues {
    var messageActionCallbacks: MessageActionCallbacks? {
        get { self[MessageActionCallbacksKey.self] }
        set { self[MessageActionCallbacksKey.self] = newValue }
    }
    var bubbleBodyPlainClickAction: (() -> Void)? {
        get { self[BubbleBodyPlainClickActionKey.self] }
        set { self[BubbleBodyPlainClickActionKey.self] = newValue }
    }
    var chatMultiSelectActive: Bool {
        get { self[ChatMultiSelectActiveKey.self] }
        set { self[ChatMultiSelectActiveKey.self] = newValue }
    }
}
#if os(macOS)
internal final class HubMacPlainClickNSView: NSView {
    var onPlainClick: (() -> Void)?
    var showsPointingHandCursor: Bool = false
    var allowShiftClick: Bool = false
    private var downPointInView: NSPoint?
    private var downClickCount = 0
    private var downHasModifier = false

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override func isAccessibilityElement() -> Bool { false }
    override func accessibilityHitTest(_ point: NSPoint) -> Any? { nil }

    override func hitTest(_ point: NSPoint) -> NSView? {
        guard !isHidden, alphaValue > 0.01 else { return nil }
        let local = convert(point, from: superview)
        guard bounds.contains(local), visibleRect.contains(local) else { return nil }
        return super.hitTest(point)
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        downPointInView = nil
    }

    override func resetCursorRects() {
        super.resetCursorRects()
        if showsPointingHandCursor, !visibleRect.isEmpty {
            addCursorRect(visibleRect, cursor: .pointingHand)
        }
    }

    override func mouseDown(with event: NSEvent) {
        downPointInView = convert(event.locationInWindow, from: nil)
        downClickCount = event.clickCount
        let disallowed: NSEvent.ModifierFlags = allowShiftClick ? [.command, .option, .control] : [.shift, .command, .option, .control]
        downHasModifier = !event.modifierFlags.intersection(disallowed).isEmpty
    }

    override func mouseUp(with event: NSEvent) {
        guard let start = downPointInView else { return }
        downPointInView = nil
        let end = convert(event.locationInWindow, from: nil)
        let drag = hypot(Double(end.x - start.x), Double(end.y - start.y))
        if ChatBubbleFold.shouldToggleOnPlainClick(
            clickCount: downClickCount,
            hasModifier: downHasModifier,
            hadSelectionBefore: false,
            hasSelectionAfter: false,
            clickedLink: false,
            dragDistance: drag
        ) {
            onPlainClick?()
        }
    }
}

private struct HubMacPlainClickBridge: NSViewRepresentable {
    var onPlainClick: () -> Void
    var showsPointingHandCursor: Bool = false
    var allowShiftClick: Bool = false
    func makeNSView(context: Context) -> HubMacPlainClickNSView {
        let v = HubMacPlainClickNSView()
        v.onPlainClick = onPlainClick
        v.showsPointingHandCursor = showsPointingHandCursor
        v.allowShiftClick = allowShiftClick
        return v
    }
    func updateNSView(_ nsView: HubMacPlainClickNSView, context: Context) {
        nsView.onPlainClick = onPlainClick
        nsView.allowShiftClick = allowShiftClick
        if nsView.showsPointingHandCursor != showsPointingHandCursor {
            nsView.showsPointingHandCursor = showsPointingHandCursor
            nsView.window?.invalidateCursorRects(for: nsView)
        }
    }
}
#endif

private struct HubCollapsibleWidgetTapModifier: ViewModifier {
    @Environment(\.bubbleBodyPlainClickAction) private var plainClickAction
    var useAppKitBridge: Bool = false

    func body(content: Content) -> some View {
        #if os(macOS)
        if let plainClickAction {
            if useAppKitBridge {
                content
                    .overlay {
                        HubMacPlainClickBridge(onPlainClick: plainClickAction)
                            .accessibilityHidden(true)
                    }
            } else {
                content
                    .contentShape(Rectangle())
                    .onTapGesture { plainClickAction() }
            }
        } else {
            content
        }
        #else
        content
        #endif
    }
}
extension View {
    @ViewBuilder func hubCollapsibleBodyTap(_ onToggle: (() -> Void)?) -> some View {
        if let onToggle {
            #if os(macOS)
            self
                .environment(\.bubbleBodyPlainClickAction, onToggle)
                .background {
                    HubMacPlainClickBridge(onPlainClick: onToggle)
                        .accessibilityHidden(true)
                }
            #else
            self
                .environment(\.bubbleBodyPlainClickAction, onToggle)
                .contentShape(Rectangle())
                .onTapGesture { onToggle() }
            #endif
        } else {
            self
        }
    }

    @ViewBuilder func hubMacScrollSafeClick(_ action: (() -> Void)?, pointingHand: Bool = true) -> some View {
        #if os(macOS)
        if let action {
            self.overlay {
                HubMacPlainClickBridge(onPlainClick: action, showsPointingHandCursor: pointingHand)
                    .accessibilityHidden(true)
            }
        } else {
            self
        }
        #else
        self
        #endif
    }

    func hubCollapsibleWidgetTap(inScrollView: Bool = false) -> some View {
        modifier(HubCollapsibleWidgetTapModifier(useAppKitBridge: inScrollView))
    }

    @ViewBuilder func hubMultiSelectRowTap(_ action: (() -> Void)?) -> some View {
        if let action {
            #if os(macOS)
            self
                .contentShape(Rectangle())
                .onTapGesture { action() }
                .overlay {
                    HubMacPlainClickBridge(
                        onPlainClick: action,
                        showsPointingHandCursor: true,
                        allowShiftClick: true
                    )
                    .accessibilityHidden(true)
                }
            #else
            self
                .contentShape(Rectangle())
                .onTapGesture { action() }
            #endif
        } else {
            self
        }
    }
}
enum MarkdownRenderSegment: Hashable {
    case prose([MarkdownText.Block])
    case widget(MarkdownText.Block)
}
extension MarkdownText {
    static func isProseSelectableBlock(_ block: Block) -> Bool { switch block { case .heading, .para, .list, .quote, .footnote: return true; case .code, .math, .details, .table, .image, .rule: return false } }
    static func groupRenderSegments(_ blocks: [Block]) -> [MarkdownRenderSegment] { var out: [MarkdownRenderSegment] = []; var buf: [Block] = []; for b in blocks { if isProseSelectableBlock(b) { buf.append(b) } else { if !buf.isEmpty { out.append(.prose(buf)); buf = [] }; out.append(.widget(b)) } }; if !buf.isEmpty { out.append(.prose(buf)) }; return out }
}
struct HubSelectableMarkdownProse<Fallback: View>: View {
    @Environment(\.palette) private var p; @Environment(\.dynamicTypeSize) private var dynamicTypeSize; @Environment(\.markdownFileLinkHandler) private var markdownFileLinkHandler; @Environment(\.markdownLoopbackLinkHandler) private var markdownLoopbackLinkHandler; @Environment(\.markdownImagePreviewHandler) private var markdownImagePreviewHandler; @Environment(\.markdownMessageContext) private var markdownMessageContext; @Environment(\.messageActionCallbacks) private var messageActions; @Environment(\.bubbleBodyPlainClickAction) private var bubbleBodyPlainClickAction; @Environment(\.chatMultiSelectActive) private var chatMultiSelectActive; var blocks: [MarkdownText.Block]; var baseColor: Color?; var useInlineCache: Bool
    @ViewBuilder var fallback: () -> Fallback
    var body: some View {
        #if os(macOS)
        let fg = baseColor ?? p.text; let fgTag: UInt8 = baseColor == nil ? 1 : 0; let (built, renderKey) = cachedMacMarkdownRenderPair(blocks: blocks, palette: p, fg: fg, fgTag: fgTag, dynamicTypeSize: dynamicTypeSize, useCache: useInlineCache)
        HubMacSelectableTextView(attributedText: built, renderKey: renderKey, quoteBarColor: NSColor(p.s3), cacheMeasure: useInlineCache, ignoresHitTesting: chatMultiSelectActive, actions: messageActions, onPlainClick: bubbleBodyPlainClickAction, onOpenURL: { url in handleMarkdownURL(url) })
        #else
        if messageActions != nil || chatMultiSelectActive { fallback().textSelection(.disabled) } else { fallback().textSelection(.enabled) }
        #endif
    }
    #if os(macOS)
    private func handleMarkdownURL(_ url: URL) {
        if let href = WorkspaceLinkResolver.extractInternalFileHref(url) { markdownFileLinkHandler?(href); return }
        if let imgRef = extractMarkdownImagePreviewLink(url), let handler = markdownImagePreviewHandler {
            handler(imgRef.url, imgRef.alt)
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
    @Environment(\.palette) private var p; @Environment(\.messageActionCallbacks) private var messageActions; @Environment(\.bubbleBodyPlainClickAction) private var bubbleBodyPlainClickAction; @Environment(\.chatMultiSelectActive) private var chatMultiSelectActive; var text: String; var attributed: AttributedString? = nil; var fontRole: AppFont.Role = .body; var monospaced: Bool = false; var color: Color? = nil; var onOpenURL: ((URL) -> Void)? = nil
    var body: some View {
        #if os(macOS)
        let fg = color ?? p.text
        let (nsAttr, renderKey): (NSAttributedString, MacSelectableRenderKey) = {
            if let attributed {
                let baseFont = monospaced
                    ? AppFont.platformMonospacedFont(fontRole)
                    : AppFont.platformFont(fontRole)
                let doc = NSMutableAttributedString()
                doc.beginEditing()
                appendSwiftAttributedString(attributed, into: doc, baseFont: baseFont, baseColor: NSColor(fg), baseSwiftUIColor: fg, paragraphStyle: macPlainTextParaStyle)
                doc.endEditing()
                let rk = MacSelectableRenderKey(id: "plainA|\(p.dark ? 1 : 0)|\(fontRole)|\(monospaced ? 1 : 0)|\(attributed.hashValue)", textLength: doc.length)
                return (doc, rk)
            }
            return cachedMacPlainRenderPair(text: text, dark: p.dark, fontRole: fontRole, monospaced: monospaced, fg: fg, isDefaultColor: color == nil)
        }()
        HubMacSelectableTextView(
            attributedText: nsAttr,
            renderKey: renderKey,
            quoteBarColor: NSColor(p.s3),
            ignoresHitTesting: chatMultiSelectActive,
            actions: messageActions,
            onPlainClick: bubbleBodyPlainClickAction,
            onOpenURL: { url in
                if let onOpenURL { onOpenURL(url) } else { NSWorkspace.shared.open(url) }
            }
        )
        #else
        let content = Group {
            if let attributed { Text(attributed).font(AppFont.font(fontRole, design: monospaced ? .monospaced : .default)) } else { Text(text).font(AppFont.font(fontRole, design: monospaced ? .monospaced : .default)) }
        }.foregroundStyle(color ?? p.text)
        if messageActions != nil || chatMultiSelectActive { content.textSelection(.disabled) } else { content.textSelection(.enabled) }
        #endif
    }
}
private struct HubMessageBubblePrimaryMenuItems: View {
    let onRetry: (() -> Void)?
    let onSteerQueued: (() -> Void)?
    let steerQueuedLabel: String?
    let onReply: (() -> Void)?
    let onForward: (() -> Void)?
    let onStartMultiSelect: (() -> Void)?
    let onCopy: (() -> Void)?
    let onSelectText: (() -> Void)?

    var body: some View {
        if let onRetry { Button { onRetry() } label: { Label(L.t("msgRetrySend"), systemImage: "arrow.clockwise") } }
        if let onSteerQueued { Button { onSteerQueued() } label: { Label(steerQueuedLabel ?? L.t("queueSteerNow"), systemImage: "arrow.up") } }
        if let onReply { Button { onReply() } label: { Label(L.t("msgReply"), systemImage: "arrowshape.turn.up.left") } }
        if let onForward { Button { onForward() } label: { Label(L.t("msgForward"), systemImage: "arrowshape.turn.up.right") } }
        if let onStartMultiSelect { Button { onStartMultiSelect() } label: { Label(L.t("msgMultiSelect"), systemImage: "checkmark.circle") } }
        if let onCopy { Button { onCopy() } label: { Label(L.t("copy"), systemImage: "doc.on.doc") } }
        #if !os(macOS)
        if let onSelectText { Button { onSelectText() } label: { Label(L.t("msgSelectText"), systemImage: "text.cursor") } }
        #endif
    }
}

private struct HubMessageBubbleTrailingMenuItems: View {
    let onDeleteQueued: (() -> Void)?
    let onDeleteFailed: (() -> Void)?
    let onViewSubsession: (() -> Void)?
    let viewSubsessionSubtitle: String?

    var body: some View {
        if let onDeleteQueued { Button(role: .destructive) { onDeleteQueued() } label: { Label(L.t("queueDelete"), systemImage: "trash") } }
        if let onDeleteFailed { Button(role: .destructive) { onDeleteFailed() } label: { Label(L.t("msgDeleteFailed"), systemImage: "trash") } }
        if let onViewSubsession {
            Divider()
            Button {
                onViewSubsession()
            } label: {
                Text(L.t("msgViewSubsession"))
                if let sub = viewSubsessionSubtitle, !sub.isEmpty {
                    Text(sub)
                }
                Image(systemName: "arrow.triangle.branch")
            }
        }
    }
}

private struct HubMessageBubbleContextMenuModifier: ViewModifier {
    let onReply: (() -> Void)?
    let onForward: (() -> Void)?
    let onStartMultiSelect: (() -> Void)?
    let onCopy: (() -> Void)?
    let onSelectText: (() -> Void)?
    let onRetry: (() -> Void)?
    let onDeleteFailed: (() -> Void)?
    let onSteerQueued: (() -> Void)?
    let steerQueuedLabel: String?
    let onDeleteQueued: (() -> Void)?
    let onViewSubsession: (() -> Void)?
    let viewSubsessionSubtitle: String?

    private var hasAnyAction: Bool {
        onRetry != nil || onReply != nil || onForward != nil || onStartMultiSelect != nil ||
        onCopy != nil || onSelectText != nil || onDeleteFailed != nil ||
        onSteerQueued != nil || onDeleteQueued != nil || onViewSubsession != nil
    }

    @ViewBuilder func body(content: Content) -> some View {
        if hasAnyAction {
            content.contextMenu {
                HubMessageBubblePrimaryMenuItems(
                    onRetry: onRetry,
                    onSteerQueued: onSteerQueued,
                    steerQueuedLabel: steerQueuedLabel,
                    onReply: onReply,
                    onForward: onForward,
                    onStartMultiSelect: onStartMultiSelect,
                    onCopy: onCopy,
                    onSelectText: onSelectText
                )
                HubMessageBubbleTrailingMenuItems(
                    onDeleteQueued: onDeleteQueued,
                    onDeleteFailed: onDeleteFailed,
                    onViewSubsession: onViewSubsession,
                    viewSubsessionSubtitle: viewSubsessionSubtitle
                )
            }
        } else {
            content
        }
    }
}

extension View {
    func hubMessageBubbleContextMenu(
        onReply: (() -> Void)?,
        onForward: (() -> Void)? = nil,
        onStartMultiSelect: (() -> Void)? = nil,
        onCopy: (() -> Void)?,
        onSelectText: (() -> Void)?,
        onRetry: (() -> Void)? = nil,
        onDeleteFailed: (() -> Void)? = nil,
        onSteerQueued: (() -> Void)? = nil,
        steerQueuedLabel: String? = nil,
        onDeleteQueued: (() -> Void)? = nil,
        onViewSubsession: (() -> Void)? = nil,
        viewSubsessionSubtitle: String? = nil
    ) -> some View {
        modifier(HubMessageBubbleContextMenuModifier(
            onReply: onReply,
            onForward: onForward,
            onStartMultiSelect: onStartMultiSelect,
            onCopy: onCopy,
            onSelectText: onSelectText,
            onRetry: onRetry,
            onDeleteFailed: onDeleteFailed,
            onSteerQueued: onSteerQueued,
            steerQueuedLabel: steerQueuedLabel,
            onDeleteQueued: onDeleteQueued,
            onViewSubsession: onViewSubsession,
            viewSubsessionSubtitle: viewSubsessionSubtitle
        ))
    }
}
struct HubFreeSelectTextView: View {
    @Environment(\.palette) private var p; var text: String; @Binding var selectedText: String; var monospaced: Bool = false
    var body: some View {
        #if canImport(UIKit)
        HubUIKitFreeSelectTextView(text: text, textColor: UIColor(p.text), monospaced: monospaced, selectedText: $selectedText)
        #elseif canImport(AppKit)
        HubAppKitFreeSelectTextView(text: text, textColor: NSColor(p.text), monospaced: monospaced, selectedText: $selectedText)
        #endif
    }
}
#if os(macOS)
private let pebbleQuoteLevelAttrKey = NSAttributedString.Key("pebble.quoteLevel"); internal let pebbleInlineBackgroundColorAttrKey = NSAttributedString.Key("pebble.inlineBackgroundColor")
internal struct MacSelectableRenderKey: Hashable { var id: String; var textLength: Int }
private struct MacMarkdownAttrCacheKey: Hashable {
    var blocks: [MarkdownText.Block]
    var dark: Bool
    var lang: String
    var fgTag: UInt8
    var dynamicTypeSize: DynamicTypeSize
}
@MainActor private var macMarkdownAttrCache: [MacMarkdownAttrCacheKey: (attr: NSAttributedString, renderKey: MacSelectableRenderKey)] = [:]
private struct MacPlainAttrCacheKey: Hashable {
    var text: String
    var dark: Bool
    var fontRole: AppFont.Role
    var monospaced: Bool
    func hash(into h: inout Hasher) {
        h.combine(dark)
        h.combine(fontRole)
        h.combine(monospaced)
        let utf8 = text.utf8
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
        if !hashed { h.combine(text) }
    }
}
@MainActor private var macPlainAttrCache: [MacPlainAttrCacheKey: (attr: NSAttributedString, renderKey: MacSelectableRenderKey)] = [:]
@MainActor internal func macPlainAttrCacheCountForTesting() -> Int { macPlainAttrCache.count }
@MainActor internal func resetMacPlainAttrCacheForTesting() { macPlainAttrCache.removeAll(keepingCapacity: true) }
@MainActor internal func cachedMacPlainRenderPair(text: String, dark: Bool, fontRole: AppFont.Role, monospaced: Bool, fg: Color, isDefaultColor: Bool) -> (NSAttributedString, MacSelectableRenderKey) {
    if isDefaultColor && text.utf8.count <= 4096 {
        let key = MacPlainAttrCacheKey(text: text, dark: dark, fontRole: fontRole, monospaced: monospaced)
        if let hit = macPlainAttrCache[key] { return (hit.attr, hit.renderKey) }
        let baseFont = monospaced ? AppFont.platformMonospacedFont(fontRole) : AppFont.platformFont(fontRole)
        let attr = NSAttributedString(string: text, attributes: [.font: baseFont, .foregroundColor: NSColor(fg), .paragraphStyle: macPlainTextParaStyle])
        let rk = MacSelectableRenderKey(id: "plain|\(dark ? 1 : 0)|\(fontRole)|\(monospaced ? 1 : 0)|\(key.hashValue)", textLength: attr.length)
        if macPlainAttrCache.count >= 256 { macPlainAttrCache.removeAll(keepingCapacity: true) }
        macPlainAttrCache[key] = (attr, rk)
        return (attr, rk)
    }
    let baseFont = monospaced ? AppFont.platformMonospacedFont(fontRole) : AppFont.platformFont(fontRole)
    let attr = NSAttributedString(string: text, attributes: [.font: baseFont, .foregroundColor: NSColor(fg), .paragraphStyle: macPlainTextParaStyle])
    let colorKey = isDefaultColor ? "default" : fg.description
    let rk = MacSelectableRenderKey(id: "plain|\(dark ? 1 : 0)|\(fontRole)|\(monospaced ? 1 : 0)|\(colorKey)|\(text.hashValue)", textLength: attr.length)
    return (attr, rk)
}
@MainActor internal func macMarkdownAttrCacheCountForTesting() -> Int { macMarkdownAttrCache.count }
@MainActor internal func resetMacMarkdownAttrCacheForTesting() { macMarkdownAttrCache.removeAll() }
@MainActor internal func clearPlatformMarkdownCaches() {
    macMarkdownAttrCache.removeAll(keepingCapacity: false)
    macPlainAttrCache.removeAll(keepingCapacity: false)
    macListParaCacheLock.lock()
    macListParaCache.removeAll(keepingCapacity: false)
    macListParaCacheLock.unlock()
    fontTraitCacheLock.lock()
    fontTraitCache.removeAll(keepingCapacity: false)
    fontTraitCacheLock.unlock()
    MacTextKitMeasurer.clearCaches()
}
@MainActor internal func cachedMacMarkdownRenderPair(blocks: [MarkdownText.Block], palette: Palette, fg: Color, fgTag: UInt8, dynamicTypeSize: DynamicTypeSize, useCache: Bool) -> (NSAttributedString, MacSelectableRenderKey) {
    if useCache && fgTag == 1 {
        let key = MacMarkdownAttrCacheKey(blocks: blocks, dark: palette.dark, lang: L.lang, fgTag: fgTag, dynamicTypeSize: dynamicTypeSize)
        if let hit = macMarkdownAttrCache[key] { return (hit.attr, hit.renderKey) }
        let built = buildMacMarkdownAttributedString(blocks: blocks, palette: palette, fg: fg, fgTag: fgTag, dynamicTypeSize: dynamicTypeSize, useCache: useCache)
        let rk = MacSelectableRenderKey(id: "\(palette.dark ? 1 : 0)|\(L.lang)|\(fgTag)|\(dynamicTypeSize)|\(key.hashValue)", textLength: built.length)
        if macMarkdownAttrCache.count >= 256 { macMarkdownAttrCache.removeAll(keepingCapacity: true) }
        macMarkdownAttrCache[key] = (built, rk)
        return (built, rk)
    }
    let built = buildMacMarkdownAttributedString(blocks: blocks, palette: palette, fg: fg, fgTag: fgTag, dynamicTypeSize: dynamicTypeSize, useCache: useCache)
    let colorKey = fgTag == 1 ? "default" : fg.description
    let rk = MacSelectableRenderKey(id: "\(palette.dark ? 1 : 0)|\(L.lang)|\(fgTag)|\(colorKey)|\(dynamicTypeSize)|\(blocks.hashValue)", textLength: built.length)
    return (built, rk)
}
@MainActor internal func cachedMacMarkdownAttributedString(blocks: [MarkdownText.Block], palette: Palette, fg: Color, fgTag: UInt8, dynamicTypeSize: DynamicTypeSize, useCache: Bool) -> NSAttributedString {
    cachedMacMarkdownRenderPair(blocks: blocks, palette: palette, fg: fg, fgTag: fgTag, dynamicTypeSize: dynamicTypeSize, useCache: useCache).0
}
private let macPlainTextParaStyle: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 3; return p.copy() as! NSParagraphStyle
}()
private let macParaStyleNormal: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 4; p.paragraphSpacing = 10; return p.copy() as! NSParagraphStyle
}()
private let macParaStyleLast: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 4; p.paragraphSpacing = 0; return p.copy() as! NSParagraphStyle
}()
private let macHeadingParaFirstNormal: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 3; p.paragraphSpacingBefore = 0; p.paragraphSpacing = 10; return p.copy() as! NSParagraphStyle
}()
private let macHeadingParaFirstLast: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 3; p.paragraphSpacingBefore = 0; p.paragraphSpacing = 0; return p.copy() as! NSParagraphStyle
}()
private let macHeadingParaMidNormal: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 3; p.paragraphSpacingBefore = 4; p.paragraphSpacing = 10; return p.copy() as! NSParagraphStyle
}()
private let macHeadingParaMidLast: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 3; p.paragraphSpacingBefore = 4; p.paragraphSpacing = 0; return p.copy() as! NSParagraphStyle
}()
private let macFootnoteParaNormal: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 3; p.paragraphSpacing = 6; return p.copy() as! NSParagraphStyle
}()
private let macFootnoteParaLast: NSParagraphStyle = {
    let p = NSMutableParagraphStyle(); p.lineSpacing = 3; p.paragraphSpacing = 0; return p.copy() as! NSParagraphStyle
}()
private struct MacListParaKey: Hashable { let indent: Int; let wideMarker: Bool; let spacing: Int }
private let macListParaCacheLock = NSLock()
private var macListParaCache: [MacListParaKey: NSParagraphStyle] = [:]
private func macListParaStyle(indent: Int, wideMarker: Bool, spacing: CGFloat) -> NSParagraphStyle {
    let key = MacListParaKey(indent: indent, wideMarker: wideMarker, spacing: Int(spacing))
    macListParaCacheLock.lock()
    if let hit = macListParaCache[key] { macListParaCacheLock.unlock(); return hit }
    macListParaCacheLock.unlock()
    let indentPx = CGFloat(indent) * 16
    let markerGap: CGFloat = wideMarker ? 26 : 18
    let p = NSMutableParagraphStyle()
    p.lineSpacing = 4
    p.firstLineHeadIndent = indentPx
    p.headIndent = indentPx + markerGap
    p.tabStops = [NSTextTab(textAlignment: .left, location: indentPx + markerGap)]
    p.paragraphSpacing = spacing
    let immutable = p.copy() as! NSParagraphStyle
    macListParaCacheLock.lock()
    if macListParaCache.count >= 64 { macListParaCache.removeAll(keepingCapacity: true) }
    macListParaCache[key] = immutable
    macListParaCacheLock.unlock()
    return immutable
}
private let macQuoteParaStyles: [NSParagraphStyle] = {
    // Index: (clamped - 1) * 2 + (isLastBlock ? 1 : 0) for clamped in 1...4
    var out: [NSParagraphStyle] = []
    out.reserveCapacity(8)
    for clamped in 1...4 {
        let indent = CGFloat(clamped) * 11 + 4
        for isLast in [false, true] {
            let p = NSMutableParagraphStyle()
            p.lineSpacing = 4
            p.firstLineHeadIndent = indent
            p.headIndent = indent
            p.paragraphSpacing = isLast ? 0 : 10
            out.append(p.copy() as! NSParagraphStyle)
        }
    }
    return out
}()
@inline(__always)
private func macQuoteParaStyle(clamped: Int, isLastBlock: Bool) -> NSParagraphStyle {
    macQuoteParaStyles[(clamped - 1) * 2 + (isLastBlock ? 1 : 0)]
}
private struct FontTraitCacheKey: Hashable { let fontName: String; let sizeBits: UInt64; let traitMask: UInt }
private let fontTraitCacheLock = NSLock()
private var fontTraitCache: [FontTraitCacheKey: NSFont] = [:]
private func applyTraits(_ traits: NSFontTraitMask, to font: NSFont) -> NSFont {
    let key = FontTraitCacheKey(fontName: font.fontName, sizeBits: Double(font.pointSize).bitPattern, traitMask: traits.rawValue)
    fontTraitCacheLock.lock()
    if let hit = fontTraitCache[key] { fontTraitCacheLock.unlock(); return hit }
    fontTraitCacheLock.unlock()
    let converted = NSFontManager.shared.convert(font, toHaveTrait: traits)
    fontTraitCacheLock.lock()
    if fontTraitCache.count >= 128 { fontTraitCache.removeAll(keepingCapacity: true) }
    fontTraitCache[key] = converted
    fontTraitCacheLock.unlock()
    return converted
}
private func appendSwiftAttributedString(_ attr: AttributedString, into out: NSMutableAttributedString, baseFont: NSFont, baseColor: NSColor, baseSwiftUIColor: Color? = nil, paragraphStyle: NSParagraphStyle, strikethroughOverride: Bool = false) {
    let baseAttrs: [NSAttributedString.Key: Any] = [.font: baseFont, .foregroundColor: baseColor, .paragraphStyle: paragraphStyle]
    for run in attr.runs {
        let sub = String(attr[run.range].characters)
        if sub.isEmpty { continue }
        let intent = run.inlinePresentationIntent
        let offset = run.baselineOffset
        let runColor = run.foregroundColor
        let bg = run.backgroundColor
        let link = run.link
        let hasStrike = strikethroughOverride || run.strikethroughStyle != nil
        let hasUnderline = run.underlineStyle != nil
        let hasOffset = offset != nil && abs(offset!) > 0.01
        let sameColor = (runColor == nil) || (baseSwiftUIColor != nil && runColor == baseSwiftUIColor)
        if intent == nil && sameColor && bg == nil && link == nil && !hasStrike && !hasUnderline && !hasOffset {
            out.append(NSAttributedString(string: sub, attributes: baseAttrs))
            continue
        }
        var font = baseFont; var isCode = false
        if let intent {
            if intent.contains(.code) { isCode = true; font = AppFont.platformMonospacedFont(.secondary) }
            if intent.contains(.stronglyEmphasized) { font = applyTraits(.boldFontMask, to: font) }
            if intent.contains(.emphasized) { font = applyTraits(.italicFontMask, to: font) }
        }
        if let offset, abs(offset) > 0.5, !isCode { font = AppFont.platformFont(.caption, weight: offset >= 3.5 ? .semibold : .regular) }
        let fgNS = sameColor ? baseColor : NSColor(runColor!)
        var attrs: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: fgNS, .paragraphStyle: paragraphStyle]
        if let bg { attrs[pebbleInlineBackgroundColorAttrKey] = NSColor(bg) }
        if let link { attrs[.link] = link }
        if hasStrike { attrs[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
        if hasUnderline { attrs[.underlineStyle] = NSUnderlineStyle.single.rawValue }
        if hasOffset, let offset { attrs[.baselineOffset] = offset }
        out.append(NSAttributedString(string: sub, attributes: attrs))
    }
}
private let macNewlineAttr = NSAttributedString(string: "\n")

private func countUTF8Newlines(_ s: String) -> Int {
    var count = 0
    var copy = s
    copy.withUTF8 { buf in
        guard let base = buf.baseAddress else { return }
        var cur = base
        var rem = buf.count
        while rem > 0, let hit = memchr(cur, 0x0A, rem) {
            count &+= 1
            let next = UnsafePointer<UInt8>(hit.assumingMemoryBound(to: UInt8.self)).advanced(by: 1)
            rem = buf.count - (next - base)
            cur = next
        }
    }
    return count
}

internal func buildMacMarkdownAttributedString(blocks: [MarkdownText.Block], palette: Palette, fg: Color, fgTag: UInt8, dynamicTypeSize: DynamicTypeSize, useCache: Bool) -> NSAttributedString {
    let doc = NSMutableAttributedString(); let mathSize = AppFont.scaledPointSize(.body, for: dynamicTypeSize); let baseNSColor = NSColor(fg); let muteNSColor = NSColor(palette.mute); let text2NSColor = NSColor(palette.text2); let accentNSColor = NSColor(palette.accent); let bodyFont = AppFont.platformFont(.body)
    doc.beginEditing()
    for (blockIdx, block) in blocks.enumerated() {
        let isLastBlock = blockIdx == blocks.count - 1
        // Match iOS MarkdownProseSegmentView: completed earlier blocks inside a streaming prose
        // segment are stable and should hit the inline AttributedString cache instead of re-parsing
        // the entire prefix at 60Hz.
        let blockUseCache = useCache || !isLastBlock
        if blockIdx > 0 { doc.append(macNewlineAttr) }
        switch block {
        case let .heading(level, t):
            let role: AppFont.Role = level == 1 ? .hero : level == 2 ? .title : level == 3 ? .cardTitle : .body; let headFont = AppFont.platformFont(role, weight: .bold); let headColor = level >= 5 ? palette.text2 : fg; let headNSColor = level >= 5 ? text2NSColor : baseNSColor; let para: NSParagraphStyle = blockIdx > 0 ? (isLastBlock ? macHeadingParaMidLast : macHeadingParaMidNormal) : (isLastBlock ? macHeadingParaFirstLast : macHeadingParaFirstNormal); let inlineAttr = MarkdownText.buildInlineAttributed(t, palette: palette, baseColor: headColor, mathBaseSize: mathSize, colorTag: level >= 5 ? 2 : fgTag, useCache: blockUseCache)
            appendSwiftAttributedString(inlineAttr, into: doc, baseFont: headFont, baseColor: headNSColor, baseSwiftUIColor: headColor, paragraphStyle: para)
        case let .para(t):
            let para: NSParagraphStyle = isLastBlock ? macParaStyleLast : macParaStyleNormal; let inlineAttr = MarkdownText.buildInlineAttributed(t, palette: palette, baseColor: fg, mathBaseSize: mathSize, colorTag: fgTag, useCache: blockUseCache)
            appendSwiftAttributedString(inlineAttr, into: doc, baseFont: bodyFont, baseColor: baseNSColor, baseSwiftUIColor: fg, paragraphStyle: para)
        case let .list(items):
            for (itemIdx, item) in items.enumerated() {
                if itemIdx > 0 { doc.append(macNewlineAttr) }
                let isLastItem = itemIdx == items.count - 1; let para = macListParaStyle(indent: item.indent, wideMarker: item.marker.count > 2, spacing: isLastItem ? (isLastBlock ? 0 : 8) : 5)
                let markerText: String; let markerColor: NSColor
                if item.task { markerText = (item.checked ? "☑" : "☐") + "\t"; markerColor = item.checked ? accentNSColor : muteNSColor } else { markerText = item.marker + "\t"; markerColor = muteNSColor }
                doc.append(NSAttributedString(string: markerText, attributes: [.font: bodyFont, .foregroundColor: markerColor, .paragraphStyle: para]))
                let itemUseCache = blockUseCache || !isLastItem
                let itemBaseColor = (item.task && item.checked) ? palette.text2 : fg; let itemNSColor = (item.task && item.checked) ? text2NSColor : baseNSColor; let inlineAttr = MarkdownText.buildInlineAttributed(item.text, palette: palette, baseColor: itemBaseColor, mathBaseSize: mathSize, colorTag: (item.task && item.checked) ? 2 : fgTag, useCache: itemUseCache)
                appendSwiftAttributedString(inlineAttr, into: doc, baseFont: bodyFont, baseColor: itemNSColor, baseSwiftUIColor: itemBaseColor, paragraphStyle: para, strikethroughOverride: item.task && item.checked)
            }
        case let .quote(level, t):
            let clamped = max(1, min(level, 4)); let para = macQuoteParaStyle(clamped: clamped, isLastBlock: isLastBlock); let inlineAttr = MarkdownText.buildInlineAttributed(t, palette: palette, baseColor: palette.text2, mathBaseSize: mathSize, colorTag: 2, useCache: blockUseCache)
            let startLoc = doc.length
            appendSwiftAttributedString(inlineAttr, into: doc, baseFont: bodyFont, baseColor: text2NSColor, baseSwiftUIColor: palette.text2, paragraphStyle: para)
            let addedLen = doc.length - startLoc
            if addedLen > 0 { doc.addAttribute(pebbleQuoteLevelAttrKey, value: clamped, range: NSRange(location: startLoc, length: addedLen)) }
        case let .footnote(id, t):
            let capFont = AppFont.platformFont(.caption); let capBold = AppFont.platformFont(.caption, weight: .semibold); let para: NSParagraphStyle = isLastBlock ? macFootnoteParaLast : macFootnoteParaNormal
            doc.append(NSAttributedString(string: "[\(id)] ", attributes: [.font: capBold, .foregroundColor: muteNSColor, .paragraphStyle: para]))
            let inlineAttr = MarkdownText.buildInlineAttributed(t, palette: palette, baseColor: palette.text2, mathBaseSize: mathSize, colorTag: 2, useCache: blockUseCache)
            appendSwiftAttributedString(inlineAttr, into: doc, baseFont: capFont, baseColor: text2NSColor, baseSwiftUIColor: palette.text2, paragraphStyle: para)
        default: break
        }
    }
    doc.endEditing()
    return doc
}
@MainActor internal enum MacTextKitMeasurer {
    private struct MeasureCacheKey: Hashable { var renderKey: MacSelectableRenderKey; var widthBucket: Int }
    private static let storage = NSTextStorage()
    private static let layoutManager: NSLayoutManager = {
        let lm = NSLayoutManager(); let tc = NSTextContainer(size: NSSize(width: 10_000, height: CGFloat.greatestFiniteMagnitude)); tc.lineFragmentPadding = 0; tc.widthTracksTextView = false; lm.addTextContainer(tc); storage.addLayoutManager(lm); return lm
    }()
    private static var lastAppliedKey: MacSelectableRenderKey?
    private static var sizeCache: [MeasureCacheKey: CGSize] = [:]
    private static var unwrappedCache: [MacSelectableRenderKey: CGSize] = [:]
    nonisolated(unsafe) static var liveSplitResizeActive: Bool = false
    static func resetCacheForTesting() { lastAppliedKey = nil; sizeCache.removeAll(); unwrappedCache.removeAll(); liveSplitResizeActive = false }
    static func clearCaches() {
        lastAppliedKey = nil
        storage.setAttributedString(NSAttributedString())
        sizeCache.removeAll(keepingCapacity: false)
        unwrappedCache.removeAll(keepingCapacity: false)
    }
    static func cacheCountsForTesting() -> (size: Int, unwrapped: Int) { (sizeCache.count, unwrappedCache.count) }
    static func cachedSize(renderKey: MacSelectableRenderKey?, proposedWidth: CGFloat?) -> CGSize? {
        guard let key = renderKey else { return nil }
        let proposed = proposedWidth.flatMap { $0.isFinite && $0 > 0 ? $0 : nil }
        let widthBucket = proposed.map { Int($0.rounded()) } ?? -1
        if let hit = sizeCache[MeasureCacheKey(renderKey: key, widthBucket: widthBucket)] { return hit }
        if let unwrapped = unwrappedCache[key] {
            if let p = proposed {
                if p >= unwrapped.width {
                    return CGSize(width: max(1, min(p, unwrapped.width)), height: max(1, unwrapped.height))
                }
            } else {
                return CGSize(width: max(1, unwrapped.width), height: max(1, unwrapped.height))
            }
        }
        return nil
    }
    static func storeCachedSize(_ result: CGSize, renderKey: MacSelectableRenderKey?, proposedWidth: CGFloat?, wrapped: Bool, naturalWidth: CGFloat, height: CGFloat) {
        guard let key = renderKey else { return }
        let proposed = proposedWidth.flatMap { $0.isFinite && $0 > 0 ? $0 : nil }
        let widthBucket = proposed.map { Int($0.rounded()) } ?? -1
        if sizeCache.count >= 4096 { sizeCache.removeAll(keepingCapacity: true) }
        sizeCache[MeasureCacheKey(renderKey: key, widthBucket: widthBucket)] = result
        if !wrapped {
            if unwrappedCache.count >= 2048 { unwrappedCache.removeAll(keepingCapacity: true) }
            unwrappedCache[key] = CGSize(width: naturalWidth, height: height)
        }
    }
    static func measure(_ attributedText: NSAttributedString, renderKey: MacSelectableRenderKey? = nil, proposedWidth: CGFloat? = nil, cacheResult: Bool = true) -> CGSize {
        if let w = proposedWidth, w.isFinite, w <= 0 { return CGSize(width: 1, height: 1) }
        let proposed = proposedWidth.flatMap { $0.isFinite && $0 > 0 ? $0 : nil }
        let widthBucket = proposed.map { Int($0.rounded()) } ?? -1
        if cacheResult, let hit = cachedSize(renderKey: renderKey, proposedWidth: proposed) {
            return hit
        }
        if renderKey == nil || lastAppliedKey != renderKey {
            storage.setAttributedString(attributedText)
            lastAppliedKey = renderKey
        }
        guard let tc = layoutManager.textContainers.first else { return .zero }
        tc.containerSize = NSSize(width: proposed ?? 10_000, height: CGFloat.greatestFiniteMagnitude)
        layoutManager.ensureLayout(for: tc)
        let used = layoutManager.usedRect(for: tc)
        let glyphRange = layoutManager.glyphRange(for: tc)
        var naturalMaxX: CGFloat = 0
        var fragmentCount = 0
        if glyphRange.length > 0 {
            layoutManager.enumerateLineFragments(forGlyphRange: glyphRange) { _, lineUsed, _, _, _ in
                fragmentCount += 1
                naturalMaxX = max(naturalMaxX, lineUsed.maxX)
            }
        }
        let naturalW = ceil(naturalMaxX) + 2
        let height = max(1, ceil(used.height))
        let width: CGFloat
        var wrapped = false
        if let proposed {
            let plain = attributedText.string
            let newlines = countUTF8Newlines(plain)
            let expectedFragments = newlines == 0 ? 1 : (plain.utf8.last == 0x0A ? newlines : newlines + 1)
            wrapped = fragmentCount > expectedFragments
            width = wrapped ? proposed : min(proposed, naturalW)
        } else {
            width = naturalW
        }
        let result = CGSize(width: max(1, width), height: height)
        if cacheResult, let key = renderKey {
            if sizeCache.count >= 4096 { sizeCache.removeAll(keepingCapacity: true) }
            sizeCache[MeasureCacheKey(renderKey: key, widthBucket: widthBucket)] = result
            if !wrapped {
                if unwrappedCache.count >= 2048 { unwrappedCache.removeAll(keepingCapacity: true) }
                unwrappedCache[key] = CGSize(width: naturalW, height: height)
            }
        }
        return result
    }
}
internal final class HubSelectableNSTextView: NSTextView {
    private static weak var activeSelectionOwner: HubSelectableNSTextView?
    static func makeTextKit1() -> HubSelectableNSTextView { let storage = NSTextStorage(); let lm = NSLayoutManager(); let tc = NSTextContainer(size: NSSize(width: 10_000, height: CGFloat.greatestFiniteMagnitude)); tc.lineFragmentPadding = 0; tc.widthTracksTextView = false; lm.addTextContainer(tc); storage.addLayoutManager(lm); let tv = HubSelectableNSTextView(frame: .zero, textContainer: tc); tv.isEditable = false; tv.isSelectable = true; tv.isRichText = true; tv.drawsBackground = false; tv.isVerticallyResizable = false; tv.isHorizontallyResizable = false; tv.textContainerInset = .zero; tv.linkTextAttributes = [.cursor: NSCursor.pointingHand]; tv.usesAdaptiveColorMappingForDarkAppearance = false; return tv }
    private(set) var appliedRenderKey: MacSelectableRenderKey?
    private var hasInlineBackgroundAttrs = false
    private var hasQuoteLevelAttrs = false
    private var expectedLineFragments = 1
    private var lastMeasuredWidth: CGFloat = -1
    private var lastMeasuredSize: CGSize = .zero
    private var cachedUnwrappedSize: CGSize?
    private(set) var deferredLayoutPending = false
    var ignoresHitTesting: Bool = false {
        didSet {
            if ignoresHitTesting, selectedRange().length > 0 {
                setSelectedRange(NSRange(location: 0, length: 0))
            }
        }
    }
    @discardableResult
    func applyAttributedTextIfNeeded(_ attributedText: NSAttributedString, renderKey: MacSelectableRenderKey, invalidateIntrinsic: Bool) -> Bool {
        guard appliedRenderKey != renderKey else { return false }
        let prevRange = selectedRange()
        textStorage?.setAttributedString(attributedText)
        let plain = attributedText.string
        let newlines = countUTF8Newlines(plain)
        expectedLineFragments = newlines == 0 ? 1 : (plain.utf8.last == 0x0A ? newlines : newlines + 1)
        lastMeasuredWidth = -1
        lastMeasuredSize = .zero
        cachedUnwrappedSize = nil
        deferredLayoutPending = false
        var foundInlineBg = false
        var foundQuote = false
        let fullLen = attributedText.length
        if fullLen > 0 {
            let fullRange = NSRange(location: 0, length: fullLen)
            attributedText.enumerateAttribute(pebbleInlineBackgroundColorAttrKey, in: fullRange, options: [.longestEffectiveRangeNotRequired]) { value, _, stop in
                if value != nil { foundInlineBg = true; stop.pointee = true }
            }
            attributedText.enumerateAttribute(pebbleQuoteLevelAttrKey, in: fullRange, options: [.longestEffectiveRangeNotRequired]) { value, _, stop in
                if let lvl = value as? Int, lvl > 0 { foundQuote = true; stop.pointee = true }
            }
        }
        hasInlineBackgroundAttrs = foundInlineBg
        hasQuoteLevelAttrs = foundQuote
        if prevRange.length > 0, prevRange.location + prevRange.length <= attributedText.length { setSelectedRange(prevRange) } else if prevRange.length > 0 { setSelectedRange(NSRange(location: 0, length: 0)) }
        appliedRenderKey = renderKey
        if let tc = textContainer, bounds.width > 0, abs(tc.containerSize.width - bounds.width) > 0.5 {
            tc.containerSize = NSSize(width: bounds.width, height: .greatestFiniteMagnitude)
        }
        needsLayout = true
        needsDisplay = true
        if invalidateIntrinsic { invalidateIntrinsicContentSize() }
        return true
    }
    private func isNearScrollViewport() -> Bool {
        guard window != nil, let scroll = enclosingScrollView, let docView = scroll.documentView else { return true }
        let vis = scroll.documentVisibleRect.insetBy(dx: 0, dy: -320)
        guard !vis.isEmpty else { return true }
        let rectInDoc = convert(bounds, to: docView)
        return rectInDoc.intersects(vis)
    }
    private func syncTextContainerWidthIfNeeded() {
        guard let tc = textContainer, bounds.width > 0 else { return }
        if MacTextKitMeasurer.liveSplitResizeActive, !isNearScrollViewport() {
            deferredLayoutPending = true
            return
        }
        let targetWidth = bounds.width
        if abs(tc.containerSize.width - targetWidth) > 0.5 {
            tc.containerSize = NSSize(width: targetWidth, height: .greatestFiniteMagnitude)
            layoutManager?.ensureLayout(for: tc)
        }
        deferredLayoutPending = false
    }
    func flushDeferredLayoutIfNeeded() {
        guard deferredLayoutPending else { return }
        deferredLayoutPending = false
        lastMeasuredWidth = -1
        invalidateIntrinsicContentSize()
        needsLayout = true
    }
    func measureSize(proposedWidth: CGFloat?) -> CGSize { guard let storage = textStorage else { return .zero }; return MacTextKitMeasurer.measure(storage, renderKey: appliedRenderKey, proposedWidth: proposedWidth) }
    func measureForSwiftUI(proposedWidth: CGFloat?, cacheMeasure: Bool) -> CGSize {
        if let w = proposedWidth, w.isFinite, w <= 0 { return CGSize(width: 1, height: 1) }
        guard let w = proposedWidth, w.isFinite, w > 0 else {
            guard let storage = textStorage else { return .zero }
            return MacTextKitMeasurer.measure(storage, renderKey: appliedRenderKey, proposedWidth: nil, cacheResult: cacheMeasure)
        }
        if abs(lastMeasuredWidth - w) < 0.5, lastMeasuredSize.width > 0 {
            return lastMeasuredSize
        }
        if let unwrapped = cachedUnwrappedSize, w >= unwrapped.width {
            let res = CGSize(width: max(1, min(w, unwrapped.width)), height: max(1, unwrapped.height))
            if bounds.width <= 0 || w >= bounds.width - 0.5 {
                lastMeasuredWidth = w
                lastMeasuredSize = res
            }
            return res
        }
        if MacTextKitMeasurer.liveSplitResizeActive, lastMeasuredSize.width > 0, !isNearScrollViewport() {
            deferredLayoutPending = true
            return CGSize(width: max(1, min(w, lastMeasuredSize.width)), height: lastMeasuredSize.height)
        }
        if cacheMeasure, let hit = MacTextKitMeasurer.cachedSize(renderKey: appliedRenderKey, proposedWidth: w) {
            if bounds.width <= 0 || w >= bounds.width - 0.5 {
                lastMeasuredWidth = w
                lastMeasuredSize = hit
            }
            return hit
        }
        // Only measure in-place on our live textContainer when the proposed width matches
        // our current placed bounds.width. Off-width SwiftUI layout probes (e.g. narrow flexibility
        // probes or initial growth before bounds resizes) MUST use the off-screen MacTextKitMeasurer
        // so they never corrupt our live textContainer.containerSize into a narrow column.
        let canMeasureInPlace = bounds.width > 0 && abs(w - bounds.width) <= 0.5
        guard canMeasureInPlace, let tc = textContainer, let lm = layoutManager else {
            guard let storage = textStorage else { return .zero }
            let result = MacTextKitMeasurer.measure(storage, renderKey: appliedRenderKey, proposedWidth: w, cacheResult: cacheMeasure)
            if bounds.width <= 0 || w >= bounds.width - 0.5 {
                lastMeasuredWidth = w
                lastMeasuredSize = result
            }
            return result
        }
        tc.containerSize = NSSize(width: w, height: CGFloat.greatestFiniteMagnitude)
        lm.ensureLayout(for: tc)
        let used = lm.usedRect(for: tc)
        let glyphRange = lm.glyphRange(for: tc)
        var naturalMaxX: CGFloat = 0
        var fragmentCount = 0
        if glyphRange.length > 0 {
            lm.enumerateLineFragments(forGlyphRange: glyphRange) { _, lineUsed, _, _, _ in
                fragmentCount += 1
                naturalMaxX = max(naturalMaxX, lineUsed.maxX)
            }
        }
        let naturalW = ceil(naturalMaxX) + 2
        let height = max(1, ceil(used.height))
        let wrapped = fragmentCount > expectedLineFragments
        let width = wrapped ? w : min(w, naturalW)
        let result = CGSize(width: max(1, width), height: height)
        if !wrapped {
            cachedUnwrappedSize = CGSize(width: naturalW, height: height)
        }
        lastMeasuredWidth = w
        lastMeasuredSize = result
        deferredLayoutPending = false
        if cacheMeasure {
            MacTextKitMeasurer.storeCachedSize(result, renderKey: appliedRenderKey, proposedWidth: w, wrapped: wrapped, naturalWidth: naturalW, height: height)
        }
        return result
    }
    var quoteBarColor: NSColor = .separatorColor
    var messageActions: MessageActionCallbacks?; var onOpenURL: ((URL) -> Void)?; var onPlainClick: (() -> Void)?
    private var didHandleLinkDuringMouseDown = false
    func markLinkHandledDuringMouseDown() { didHandleLinkDuringMouseDown = true }
    internal func hasLink(at viewPoint: NSPoint) -> Bool {
        guard let lm = layoutManager, let tc = textContainer, let storage = textStorage, storage.length > 0 else { return false }
        lm.ensureLayout(for: tc)
        let containerPoint = NSPoint(x: viewPoint.x - textContainerOrigin.x, y: viewPoint.y - textContainerOrigin.y)
        var fraction: CGFloat = 0
        let glyphIndex = lm.glyphIndex(for: containerPoint, in: tc, fractionOfDistanceThroughGlyph: &fraction)
        guard glyphIndex < lm.numberOfGlyphs else { return false }
        let glyphRect = lm.boundingRect(forGlyphRange: NSRange(location: glyphIndex, length: 1), in: tc)
        guard glyphRect.insetBy(dx: -2, dy: -2).contains(containerPoint) else { return false }
        let charIndex = lm.characterIndexForGlyph(at: glyphIndex)
        guard charIndex < storage.length else { return false }
        return storage.attribute(.link, at: charIndex, effectiveRange: nil) != nil
    }
    internal static func resolvedMouseUpPoint(in view: NSView, downPoint: NSPoint, currentEvent: NSEvent?) -> NSPoint {
        if let cur = currentEvent,
           let win = view.window,
           cur.windowNumber == win.windowNumber,
           (cur.type == .leftMouseUp || cur.type == .leftMouseDragged) {
            return view.convert(cur.locationInWindow, from: nil)
        }
        return downPoint
    }
    override func hitTest(_ point: NSPoint) -> NSView? {
        guard !ignoresHitTesting, !isHidden, alphaValue > 0.01 else { return nil }
        let local = convert(point, from: superview)
        guard bounds.contains(local), visibleRect.contains(local) else { return nil }
        return super.hitTest(point)
    }
    override func resignFirstResponder() -> Bool {
        let resigned = super.resignFirstResponder()
        if resigned, selectedRange().length > 0 {
            setSelectedRange(NSRange(location: 0, length: 0))
        }
        return resigned
    }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override func mouseDown(with event: NSEvent) {
        if let prev = Self.activeSelectionOwner, prev !== self, prev.selectedRange().length > 0 { prev.setSelectedRange(NSRange(location: 0, length: 0)) }
        Self.activeSelectionOwner = self
        let hadSelectionBefore = selectedRange().length > 0
        let downPoint = convert(event.locationInWindow, from: nil)
        let clickedLinkAtDown = hasLink(at: downPoint)
        let hasModifier = !event.modifierFlags.intersection([.shift, .command, .option, .control]).isEmpty
        didHandleLinkDuringMouseDown = false
        super.mouseDown(with: event)
        guard let onPlainClick else { return }
        let upPoint = Self.resolvedMouseUpPoint(in: self, downPoint: downPoint, currentEvent: window?.currentEvent)
        let dragDistance = hypot(Double(upPoint.x - downPoint.x), Double(upPoint.y - downPoint.y))
        if ChatBubbleFold.shouldToggleOnPlainClick(
            clickCount: event.clickCount,
            hasModifier: hasModifier,
            hadSelectionBefore: hadSelectionBefore,
            hasSelectionAfter: selectedRange().length > 0,
            clickedLink: clickedLinkAtDown || didHandleLinkDuringMouseDown,
            dragDistance: dragDistance
        ) {
            onPlainClick()
        }
    }
    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        syncTextContainerWidthIfNeeded()
    }
    override func layout() {
        super.layout()
        syncTextContainerWidthIfNeeded()
    }
    override func draw(_ dirtyRect: NSRect) {
        syncTextContainerWidthIfNeeded()
        super.draw(dirtyRect)
    }
    override func drawBackground(in rect: NSRect) {
        if hasInlineBackgroundAttrs {
            for segment in inlineBackgroundSegments(in: rect) { segment.color.setFill(); NSBezierPath(roundedRect: segment.rect, xRadius: 4, yRadius: 4).fill() }
        }
        super.drawBackground(in: rect)
        guard hasQuoteLevelAttrs, let storage = textStorage, let lm = layoutManager, let tc = textContainer, storage.length > 0 else { return }; let fullRange = NSRange(location: 0, length: storage.length)
        quoteBarColor.setFill()
        storage.enumerateAttribute(pebbleQuoteLevelAttrKey, in: fullRange, options: []) { value, range, _ in
            guard let level = value as? Int, level > 0 else { return }; let glyphRange = lm.glyphRange(forCharacterRange: range, actualCharacterRange: nil); let blockRect = lm.boundingRect(forGlyphRange: glyphRange, in: tc); guard blockRect.height > 1 else { return }; let clamped = max(1, min(level, 4))
            for idx in 0..<clamped { let x = CGFloat(idx) * 11; let barRect = NSRect(x: x, y: blockRect.minY + 1, width: 3, height: max(4, blockRect.height - 2)); NSBezierPath(roundedRect: barRect, xRadius: 1.5, yRadius: 1.5).fill() }
        }
    }
    internal func inlineBackgroundSegments(in dirtyRect: NSRect? = nil) -> [(rect: NSRect, color: NSColor)] {
        guard let storage = textStorage, let lm = layoutManager, let tc = textContainer, storage.length > 0 else { return [] }
        lm.ensureLayout(for: tc)
        let fullRange = NSRange(location: 0, length: storage.length); let origin = textContainerOrigin; let maxContainerWidth = tc.containerSize.width; let nsString = storage.string as NSString; let totalGlyphs = lm.numberOfGlyphs
        let isNewline: (unichar) -> Bool = { code in
            if code == 0x0A || code == 0x0D { return true }
            if code < 0x80 { return false }
            guard let scalar = UnicodeScalar(code) else { return false }
            return CharacterSet.newlines.contains(scalar)
        }
        let isWhitespace: (unichar) -> Bool = { code in
            if code == 0x20 || code == 0x09 { return true }
            if code < 0x80 { return false }
            guard let scalar = UnicodeScalar(code) else { return false }
            return CharacterSet.whitespaces.contains(scalar)
        }
        var segments: [(rect: NSRect, color: NSColor)] = []
        storage.enumerateAttribute(pebbleInlineBackgroundColorAttrKey, in: fullRange, options: []) { value, range, _ in
            guard let color = value as? NSColor else { return }; let glyphRange = lm.glyphRange(forCharacterRange: range, actualCharacterRange: nil); guard glyphRange.length > 0 else { return }
            lm.enumerateLineFragments(forGlyphRange: glyphRange) { _, usedRect, _, lineGlyphRange, _ in
                var lineRunGlyphRange = NSIntersectionRange(lineGlyphRange, glyphRange)
                while lineRunGlyphRange.length > 0 { let firstGlyph = lineRunGlyphRange.location; let props = lm.propertyForGlyph(at: firstGlyph); let charIdx = lm.characterIndexForGlyph(at: firstGlyph); let ch = charIdx < nsString.length ? nsString.character(at: charIdx) : 0; if props.contains(.controlCharacter) || isNewline(ch) { lineRunGlyphRange.location += 1; lineRunGlyphRange.length -= 1 } else { break } }
                while lineRunGlyphRange.length > 0 { let lastGlyph = NSMaxRange(lineRunGlyphRange) - 1; let props = lm.propertyForGlyph(at: lastGlyph); let charIdx = lm.characterIndexForGlyph(at: lastGlyph); let ch = charIdx < nsString.length ? nsString.character(at: charIdx) : 0; let isNewlineOrControl = props.contains(.controlCharacter) || isNewline(ch); let isWrappedTrailingSpace = NSMaxRange(lineRunGlyphRange) < NSMaxRange(glyphRange) && isWhitespace(ch); if isNewlineOrControl || isWrappedTrailingSpace { lineRunGlyphRange.length -= 1 } else { break } }
                guard lineRunGlyphRange.length > 0 else { return }; let glyphBounds = lm.boundingRect(forGlyphRange: lineRunGlyphRange, in: tc); let rawMinX = max(glyphBounds.minX, usedRect.minX); let rawMaxX = min(glyphBounds.maxX, usedRect.maxX); guard rawMaxX > rawMinX else { return }; let hPad: CGFloat = 1.5; let minX = max(0, rawMinX - hPad); let maxX = min(maxContainerWidth, rawMaxX + hPad); guard maxX > minX else { return }; let firstCharIdx = lm.characterIndexForGlyph(at: lineRunGlyphRange.location)
                let paraStyle = firstCharIdx < nsString.length
                    ? storage.attribute(.paragraphStyle, at: firstCharIdx, effectiveRange: nil) as? NSParagraphStyle
                    : nil
                let lastLineGlyph = NSMaxRange(lineRunGlyphRange) - 1; let lastLineCharIdx = lm.characterIndexForGlyph(at: lastLineGlyph); let isParagraphEnd = NSMaxRange(lineGlyphRange) >= totalGlyphs || (lastLineCharIdx < nsString.length && isNewline(nsString.character(at: lastLineCharIdx))); let appliedLineSpacing = isParagraphEnd ? 0 : max(0, paraStyle?.lineSpacing ?? 0); let contentBottom = max(usedRect.minY + 4, usedRect.maxY - appliedLineSpacing); let vInset: CGFloat = (contentBottom - usedRect.minY) > 6 ? 0.5 : 0; let minY = usedRect.minY + vInset; let maxY = contentBottom - vInset; guard maxY > minY else { return }; let bgRect = NSRect(x: minX + origin.x, y: minY + origin.y, width: maxX - minX, height: maxY - minY)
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
        if actions.onRetry != nil { let item = NSMenuItem(title: L.t("msgRetrySend"), action: #selector(handleRetryAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if actions.onSteerQueued != nil { let item = NSMenuItem(title: actions.steerQueuedLabel ?? L.t("queueSteerNow"), action: #selector(handleSteerQueuedAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if !selected.isEmpty, actions.onQuoteSelection != nil { let item = NSMenuItem(title: L.t("msgQuoteSelection"), action: #selector(handleQuoteSelection), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if actions.onReply != nil { let item = NSMenuItem(title: L.t("msgReply"), action: #selector(handleReplyAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if actions.onForward != nil { let item = NSMenuItem(title: L.t("msgForward"), action: #selector(handleForwardAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if actions.onStartMultiSelect != nil { let item = NSMenuItem(title: L.t("msgMultiSelect"), action: #selector(handleStartMultiSelectAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if selected.isEmpty, actions.onCopy != nil { let item = NSMenuItem(title: L.t("copy"), action: #selector(handleCopyAllAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if actions.onDeleteQueued != nil { let item = NSMenuItem(title: L.t("queueDelete"), action: #selector(handleDeleteQueuedAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if actions.onDeleteFailed != nil { let item = NSMenuItem(title: L.t("msgDeleteFailed"), action: #selector(handleDeleteFailedAction), keyEquivalent: ""); item.target = self; customItems.append(item) }
        if actions.onViewSubsession != nil {
            if !customItems.isEmpty { customItems.append(.separator()) }
            let item = NSMenuItem(title: L.t("msgViewSubsession"), action: #selector(handleViewSubsessionAction), keyEquivalent: "")
            item.target = self
            item.image = NSImage(systemSymbolName: "arrow.triangle.branch", accessibilityDescription: nil)
            if let sub = actions.viewSubsessionSubtitle, !sub.isEmpty {
                if #available(macOS 14.4, *) {
                    item.subtitle = sub
                } else {
                    item.toolTip = sub
                }
            }
            customItems.append(item)
        }
        if !customItems.isEmpty {
            if !baseMenu.items.isEmpty { baseMenu.insertItem(.separator(), at: 0) }
            for item in customItems.reversed() { baseMenu.insertItem(item, at: 0) }
        }
        return baseMenu
    }
    private func currentSelectedSubstring() -> String {
        let range = selectedRange()
        guard range.length > 0, let str = textStorage?.string as NSString?,
              range.location + range.length <= str.length else { return "" }
        return str.substring(with: range).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    @objc private func handleQuoteSelection() { let sel = currentSelectedSubstring(); guard !sel.isEmpty else { return }; messageActions?.onQuoteSelection?(sel) }
    @objc private func handleReplyAction() { messageActions?.onReply?() }
    @objc private func handleForwardAction() { messageActions?.onForward?() }
    @objc private func handleStartMultiSelectAction() { messageActions?.onStartMultiSelect?() }
    @objc private func handleCopyAllAction() { messageActions?.onCopy?() }
    @objc private func handleRetryAction() { messageActions?.onRetry?() }
    @objc private func handleDeleteFailedAction() { messageActions?.onDeleteFailed?() }
    @objc private func handleSteerQueuedAction() { messageActions?.onSteerQueued?() }
    @objc private func handleDeleteQueuedAction() { messageActions?.onDeleteQueued?() }
    @objc private func handleViewSubsessionAction() { messageActions?.onViewSubsession?() }
}
private struct HubMacSelectableTextView: NSViewRepresentable {
    var attributedText: NSAttributedString; var renderKey: MacSelectableRenderKey; var quoteBarColor: NSColor; var cacheMeasure: Bool = true; var ignoresHitTesting: Bool = false; var actions: MessageActionCallbacks?; var onPlainClick: (() -> Void)? = nil; var onOpenURL: (URL) -> Void
    final class Coordinator: NSObject, NSTextViewDelegate {
    var onOpenURL: ((URL) -> Void)?
        func textView(_ textView: NSTextView, clickedOnLink link: Any, at charIndex: Int) -> Bool { (textView as? HubSelectableNSTextView)?.markLinkHandledDuringMouseDown(); if let url = link as? URL { onOpenURL?(url); return true }; if let str = link as? String, let url = URL(string: str) { onOpenURL?(url); return true }; return false }
    }
    func makeCoordinator() -> Coordinator { Coordinator() }
    func makeNSView(context: Context) -> HubSelectableNSTextView { let tv = HubSelectableNSTextView.makeTextKit1(); tv.delegate = context.coordinator; context.coordinator.onOpenURL = onOpenURL; tv.quoteBarColor = quoteBarColor; tv.ignoresHitTesting = ignoresHitTesting; tv.messageActions = actions; tv.onPlainClick = onPlainClick; tv.onOpenURL = onOpenURL; tv.applyAttributedTextIfNeeded(attributedText, renderKey: renderKey, invalidateIntrinsic: false); return tv }
    func updateNSView(_ tv: HubSelectableNSTextView, context: Context) { context.coordinator.onOpenURL = onOpenURL; tv.quoteBarColor = quoteBarColor; tv.ignoresHitTesting = ignoresHitTesting; tv.messageActions = actions; tv.onPlainClick = onPlainClick; tv.onOpenURL = onOpenURL; tv.applyAttributedTextIfNeeded(attributedText, renderKey: renderKey, invalidateIntrinsic: true) }
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: HubSelectableNSTextView, context: Context) -> CGSize? {
        nsView.applyAttributedTextIfNeeded(attributedText, renderKey: renderKey, invalidateIntrinsic: false)
        return nsView.measureForSwiftUI(proposedWidth: proposal.width, cacheMeasure: cacheMeasure)
    }
}
private struct HubAppKitFreeSelectTextView: NSViewRepresentable {
    var text: String; var textColor: NSColor; var monospaced: Bool = false; @Binding var selectedText: String
    final class Coordinator: NSObject, NSTextViewDelegate {
        @Binding var selectedText: String
        init(selectedText: Binding<String>) { _selectedText = selectedText }
        func textViewDidChangeSelection(_ notification: Notification) {
            guard let tv = notification.object as? NSTextView,
                  let ns = tv.textStorage?.string as NSString? else { return }
            let r = tv.selectedRange()
            if r.length > 0, r.location + r.length <= ns.length { let next = ns.substring(with: r).trimmingCharacters(in: .whitespacesAndNewlines); if selectedText != next { selectedText = next } } else if !selectedText.isEmpty { selectedText = "" }
        }
    }
    func makeCoordinator() -> Coordinator { Coordinator(selectedText: $selectedText) }
    func makeNSView(context: Context) -> NSScrollView { let scroll = NSScrollView(); scroll.hasVerticalScroller = true; scroll.drawsBackground = false; let tv = NSTextView(); tv.isEditable = false; tv.isSelectable = true; tv.drawsBackground = false; tv.font = monospaced ? AppFont.platformMonospacedFont(.secondary) : AppFont.platformFont(.body); tv.textColor = textColor; tv.textContainerInset = NSSize(width: 12, height: 12); tv.string = text; tv.delegate = context.coordinator; tv.isVerticallyResizable = true; tv.isHorizontallyResizable = false; tv.autoresizingMask = [.width]; tv.textContainer?.widthTracksTextView = true; scroll.documentView = tv; return scroll }
    func updateNSView(_ scroll: NSScrollView, context: Context) { guard let tv = scroll.documentView as? NSTextView else { return }; let targetFont = monospaced ? AppFont.platformMonospacedFont(.secondary) : AppFont.platformFont(.body); if tv.font != targetFont { tv.font = targetFont }; tv.textColor = textColor; if tv.string != text { tv.string = text } }
}
#elseif canImport(UIKit)
@MainActor internal func clearPlatformMarkdownCaches() {}
private struct HubUIKitFreeSelectTextView: UIViewRepresentable {
    var text: String; var textColor: UIColor; var monospaced: Bool = false; @Binding var selectedText: String
    final class Coordinator: NSObject, UITextViewDelegate {
        @Binding var selectedText: String
        init(selectedText: Binding<String>) { _selectedText = selectedText }
        func textViewDidChangeSelection(_ textView: UITextView) { let r = textView.selectedRange; guard let ns = textView.text as NSString? else { return }; if r.length > 0, r.location + r.length <= ns.length { let next = ns.substring(with: r).trimmingCharacters(in: .whitespacesAndNewlines); if selectedText != next { selectedText = next } } else if !selectedText.isEmpty { selectedText = "" } }
    }
    func makeCoordinator() -> Coordinator { Coordinator(selectedText: $selectedText) }; func makeUIView(context: Context) -> UITextView { let tv = UITextView(); tv.isEditable = false; tv.isSelectable = true; tv.backgroundColor = .clear; tv.font = monospaced ? AppFont.platformMonospacedFont(.secondary) : AppFont.platformFont(.body); tv.textColor = textColor; tv.textContainerInset = UIEdgeInsets(top: 14, left: 16, bottom: 20, right: 16); tv.text = text; tv.delegate = context.coordinator; return tv }
    func updateUIView(_ tv: UITextView, context: Context) { let targetFont = monospaced ? AppFont.platformMonospacedFont(.secondary) : AppFont.platformFont(.body); if tv.font != targetFont { tv.font = targetFont }; tv.textColor = textColor; if tv.text != text { tv.text = text } }
}
#endif
