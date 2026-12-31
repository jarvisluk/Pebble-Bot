import SwiftUI
enum ChatThreadMetrics {
    static let maxContentWidth: CGFloat = 760; static let maxBubbleWidth: CGFloat = 540; static func horizontalPadding(compact: Bool, inSidebar: Bool) -> CGFloat { (inSidebar || compact) ? 12 : 24 }
    static func bubbleMaxWidthFraction(inSidebar: Bool, compact: Bool = false, isUser: Bool = false) -> CGFloat { if inSidebar { return 0.86 }; if compact { return isUser ? 0.82 : 0.94 }; return 0.80 }
    static func bubbleMaxWidthCap(inSidebar: Bool) -> CGFloat? { inSidebar ? nil : maxBubbleWidth }
    static func resolvedContentWidth(viewportWidth: CGFloat, horizontalPadding: CGFloat, maxContentWidth: CGFloat = Self.maxContentWidth) -> CGFloat? { guard viewportWidth.isFinite, viewportWidth > 0 else { return nil }; return min(maxContentWidth, max(0, viewportWidth - horizontalPadding * 2)) }
}
struct ChatThreadColumnLayout: Layout {
    var maxContentWidth: CGFloat; var horizontalPadding: CGFloat; var verticalPadding: CGFloat
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize { guard let child = subviews.first else { return .zero }; if let w = proposal.width, w <= 0 { return .zero }; let finiteW = proposal.width.flatMap { $0.isFinite ? $0 : nil }; let contentW = finiteW.flatMap { ChatThreadMetrics.resolvedContentWidth(viewportWidth: $0, horizontalPadding: horizontalPadding, maxContentWidth: maxContentWidth) } ?? maxContentWidth; let childSize = child.sizeThatFits(ProposedViewSize(width: contentW, height: nil)); let resolvedW = finiteW ?? (contentW + horizontalPadding * 2); return CGSize(width: resolvedW, height: childSize.height + verticalPadding * 2) }
    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) { guard let child = subviews.first else { return }; let contentW = ChatThreadMetrics.resolvedContentWidth(viewportWidth: bounds.width, horizontalPadding: horizontalPadding, maxContentWidth: maxContentWidth) ?? maxContentWidth; let x = bounds.minX + max(horizontalPadding, (bounds.width - contentW) / 2); child.place(at: CGPoint(x: x, y: bounds.minY + verticalPadding), anchor: .topLeading, proposal: ProposedViewSize(width: contentW, height: nil)) }
}
struct ChatBubbleRowLayout: Layout {
    var alignment: HorizontalAlignment; var maxWidthFraction: CGFloat; var maxBubbleWidth: CGFloat? = nil
    struct CacheData { var lastCappedWidth: CGFloat = -1; var lastResolvedSize: CGSize = .zero; var lastSingleCappedWidth: CGFloat = -1; var lastSingleSize: CGSize = .zero }
    func makeCache(subviews: Subviews) -> CacheData { CacheData() }; func updateCache(_ cache: inout CacheData, subviews: Subviews) { cache.lastCappedWidth = -1; cache.lastSingleCappedWidth = -1 }
    private func cappedWidth(for containerWidth: CGFloat) -> CGFloat {
        let fracCap = floor(containerWidth * maxWidthFraction)
        return maxBubbleWidth.map { max(1, min(fracCap, $0)) } ?? max(1, fracCap)
    }
    private func measureBubbleSize(content: LayoutSubview, cappedW: CGFloat, cache: inout CacheData) -> (width: CGFloat, height: CGFloat) {
        let fitted = content.sizeThatFits(ProposedViewSize(width: cappedW, height: nil))
        let targetW: CGFloat = fitted.width >= cappedW - 1
            ? cappedW
            : min(cappedW, max(ceil(fitted.width), 1))
        cache.lastCappedWidth = cappedW; cache.lastResolvedSize = CGSize(width: targetW, height: fitted.height); return (targetW, fitted.height)
    }
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout CacheData) -> CGSize {
        guard let first = subviews.first else { return .zero }
        let containerW = proposal.width ?? .infinity
        if !containerW.isFinite { let content = subviews.count >= 2 ? subviews[1] : first; return content.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil)) }
        if containerW <= 0 { return .zero }
        let cappedW = cappedWidth(for: containerW)
        if subviews.count >= 2 {
            let resolved = measureBubbleSize(content: subviews[1], cappedW: cappedW, cache: &cache)
            return CGSize(width: containerW, height: resolved.height)
        }
        let childSize = first.sizeThatFits(ProposedViewSize(width: cappedW, height: nil))
        cache.lastSingleCappedWidth = cappedW
        cache.lastSingleSize = childSize
        return CGSize(width: containerW, height: childSize.height)
    }
    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout CacheData) {
        guard let first = subviews.first, bounds.width > 0 else { return }; let cappedW = cappedWidth(for: bounds.width)
        if subviews.count >= 2 { let bg = first; let content = subviews[1]; let resolved: (width: CGFloat, height: CGFloat); if abs(cache.lastCappedWidth - cappedW) < 0.5, cache.lastResolvedSize.width > 0 { resolved = (cache.lastResolvedSize.width, cache.lastResolvedSize.height) } else { resolved = measureBubbleSize(content: content, cappedW: cappedW, cache: &cache) }; cache.lastCappedWidth = -1; let x: CGFloat = alignment == .trailing ? bounds.maxX - resolved.width : bounds.minX; let childProposal = ProposedViewSize(width: resolved.width, height: resolved.height); bg.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading, proposal: childProposal); content.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading, proposal: childProposal); return }
        let childSize: CGSize
        if abs(cache.lastSingleCappedWidth - cappedW) < 0.5, cache.lastSingleSize.width > 0 { childSize = cache.lastSingleSize } else { childSize = first.sizeThatFits(ProposedViewSize(width: cappedW, height: nil)) }
        cache.lastSingleCappedWidth = -1
        let w = min(childSize.width, cappedW); let x: CGFloat = alignment == .trailing ? bounds.maxX - w : bounds.minX
        first.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading, proposal: ProposedViewSize(width: w, height: nil))
    }
}
struct CollapsedHeightClampLayout: Layout {
    var maxHeight: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let child = subviews.first else { return .zero }
        let boundedMaxHeight = max(0, maxHeight)
        let finiteProposalW = proposal.width.flatMap { $0.isFinite ? $0 : nil }
        let childSize = child.sizeThatFits(ProposedViewSize(width: finiteProposalW, height: nil))
        let width = finiteProposalW ?? childSize.width
        let height = min(childSize.height, boundedMaxHeight)
        return CGSize(width: max(0, width), height: max(0, height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let child = subviews.first else { return }
        let width = bounds.width.isFinite ? bounds.width : nil
        child.place(
            at: CGPoint(x: bounds.minX, y: bounds.minY),
            anchor: .topLeading,
            proposal: ProposedViewSize(width: width, height: nil)
        )
    }
}
private struct ChatBubbleSurface<Content: View>: View {
    @Environment(\.hubCompact) private var compact
    var alignment: HorizontalAlignment; var inSidebar: Bool; var fill: Color; var cornerRadius: CGFloat; var hPad: CGFloat; var vPad: CGFloat
    @ViewBuilder var content: () -> Content

    var body: some View {
        ChatBubbleRowLayout(alignment: alignment, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: alignment == .trailing), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
            content()
                .padding(.horizontal, hPad)
                .padding(.vertical, vPad)
                .background(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous).fill(fill))
        }
    }
}
struct CollapsibleBubbleBody<BodyContent: View>: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var isExpanded: Bool
    var fadeColor: Color? = nil
    var toggleColor: Color? = nil
    var underlineColor: Color? = nil
    var onToggle: (() -> Void)?
    @ViewBuilder var content: () -> BodyContent

    private var resolvedFadeColor: Color { fadeColor ?? p.card }
    private var resolvedToggleColor: Color { toggleColor ?? p.text2 }
    private var resolvedUnderlineColor: Color { underlineColor ?? resolvedToggleColor.opacity(0.45) }

    var body: some View {
        if !isExpanded {
            CollapsedHeightClampLayout(maxHeight: CGFloat(ChatBubbleFold.collapsedMaxHeight)) {
                content()
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .clipped()
            .hubCollapsibleBodyTap(onToggle)
            .overlay(alignment: .bottom) {
                    LinearGradient(
                        stops: [
                            .init(color: resolvedFadeColor.opacity(0), location: 0),
                            .init(color: resolvedFadeColor.opacity(0.86), location: 0.55),
                            .init(color: resolvedFadeColor, location: 0.82),
                            .init(color: resolvedFadeColor, location: 1)
                        ],
                        startPoint: .top,
                        endPoint: .bottom
                    )
                    .frame(height: 64)
                    .allowsHitTesting(false)
                }
                .overlay(alignment: .bottomTrailing) {
                    Button {
                        onToggle?()
                    } label: {
                        Text(hub.t("expand"))
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(resolvedToggleColor)
                            .underline(true, color: resolvedUnderlineColor)
                            .padding(.leading, 28)
                            .padding(.top, 2)
                            .background(
                                LinearGradient(
                                    stops: [
                                        .init(color: resolvedFadeColor.opacity(0), location: 0),
                                        .init(color: resolvedFadeColor.opacity(0.96), location: 0.36),
                                        .init(color: resolvedFadeColor, location: 1)
                                    ],
                                    startPoint: .leading,
                                    endPoint: .trailing
                                )
                            )
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget, alignment: .bottomTrailing)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(PressStyle())
                    .hubMacScrollSafeClick(onToggle)
                    .accessibilityIdentifier("chat.bubble.expandToggle")
                    .accessibilityValue("collapsed")
                }
        } else {
            VStack(alignment: .leading, spacing: 2) {
                content()
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .hubCollapsibleBodyTap(onToggle)
                HStack(spacing: 0) {
                    Spacer(minLength: 0)
                    Button {
                        onToggle?()
                    } label: {
                        Text(hub.t("collapse"))
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(resolvedToggleColor)
                            .underline(true, color: resolvedUnderlineColor)
                            .padding(.leading, 12)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget, alignment: .trailing)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(PressStyle())
                    .hubMacScrollSafeClick(onToggle)
                    .padding(.vertical, platformIsTouch ? -10 : -4)
                    .accessibilityIdentifier("chat.bubble.expandToggle")
                    .accessibilityValue("expanded")
                }
            }
        }
    }
}
struct CollapsibleAssistantBody<BodyContent: View>: View {
    var isExpanded: Bool
    var onToggle: (() -> Void)?
    @ViewBuilder var content: () -> BodyContent

    var body: some View {
        CollapsibleBubbleBody(isExpanded: isExpanded, onToggle: onToggle, content: content)
    }
}
struct SubtaskMessageOrigin: Equatable {
    let taskId: String
    let stageRef: StageRef
    let title: String
    let durationText: String
    var subtitle: String {
        [title, durationText].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}
struct MessageBubble: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Environment(\.hubVerticalCompact) private var verticalCompact; var msg: ChatMessage; var soft: Color; var bubbleText: Color? = nil; var showCollabHeader: Bool = true; var bubbleColor: Color? = nil; var botId: String = ""; var botName: String = ""; var accentColor: Color? = nil; var parentColorHex: String? = nil; var inSidebar: Bool = false; var hasLaterTurn: Bool = false; var isBotBusy: Bool = false; var inferredRead: Bool = false; var deliveryStatus: UserMessageDeliveryStatus? = nil; var showDeliveryStatus: Bool = true; var isExpanded: Bool = false; var onPreviewMedia: ((MessageMedia) -> Void)? = nil; var onReply: ((ChatMessage, String?) -> Void)? = nil; var onForward: ((ChatMessage) -> Void)? = nil; var onStartMultiSelect: ((ChatMessage) -> Void)? = nil; var onOpenMergedForward: ((ChatMessage) -> Void)? = nil; var multiSelectMode: Bool = false; var isSelected: Bool = false; var onToggleSelect: ((ChatMessage) -> Void)? = nil; var onSelectText: ((ChatMessage) -> Void)? = nil; var onJumpToMessage: ((String) -> Void)? = nil; var onToggleExpand: (() -> Void)? = nil; var onRetryFailed: ((ChatMessage) -> Void)? = nil; var onDeleteFailed: ((ChatMessage) -> Void)? = nil; var onSteerQueued: ((ChatMessage) -> Void)? = nil; var onDeleteQueued: ((ChatMessage) -> Void)? = nil; var steerQueuedLabel: String? = nil
    static func shouldCollapseText(_ text: String) -> Bool { ChatBubbleFold.shouldCollapseText(text) }
    static func resolveSubtaskOrigin(msg: ChatMessage, liveTask: BotTask? = nil) -> SubtaskMessageOrigin? {
        guard msg.role == "assistant",
              let ref = msg.stage,
              ref.resolvedKind == .task else { return nil }
        let tid = (ref.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !tid.isEmpty else { return nil }
        if liveTask?.isCrossBotCollab == true { return nil }
        let stageTitle = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let liveTitle = (liveTask?.displayTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let title = !stageTitle.isEmpty ? stageTitle : (!liveTitle.isEmpty ? liveTitle : tid)
        let durMs = (msg.durationMs ?? 0) > 0 ? msg.durationMs : liveTask?.durationMs
        let durText = formatDurationMs(durMs)
        return SubtaskMessageOrigin(taskId: tid, stageRef: ref, title: title, durationText: durText)
    }
    private var resolvedBotName: String {
        if !botName.isEmpty { return botName }
        return hub.bot(for: botId)?.displayName ?? botId
    }
    private var resolvedAccentColor: Color { accentColor ?? p.accent }
    static func buildActionCallbacks(
        msg: ChatMessage,
        copyable: Bool = true,
        hasBody: Bool? = nil,
        onReply: ((ChatMessage, String?) -> Void)? = nil,
        onForward: ((ChatMessage) -> Void)? = nil,
        onStartMultiSelect: ((ChatMessage) -> Void)? = nil,
        onSelectText: ((ChatMessage) -> Void)? = nil,
        onRetryFailed: ((ChatMessage) -> Void)? = nil,
        onDeleteFailed: ((ChatMessage) -> Void)? = nil,
        onSteerQueued: ((ChatMessage) -> Void)? = nil,
        steerQueuedLabel: String? = nil,
        onDeleteQueued: ((ChatMessage) -> Void)? = nil,
        onViewSubsession: (() -> Void)? = nil,
        viewSubsessionSubtitle: String? = nil,
        copyAction: ((String) -> Void)? = nil
    ) -> MessageActionCallbacks? {
        let nonEmpty = hasBody ?? !fastTrimWhitespace(msg.body).isEmpty
        let canCopy = copyable && nonEmpty
        let copyBlock: (() -> Void)? = canCopy ? {
            if let copyAction { copyAction(msg.body) } else { copyToClipboard(msg.body) }
        } : nil
        if msg.sendStatus == .failed {
            let retryCb: (() -> Void)? = onRetryFailed != nil ? { onRetryFailed?(msg) } : nil
            let deleteCb: (() -> Void)? = onDeleteFailed != nil ? { onDeleteFailed?(msg) } : nil
            guard retryCb != nil || copyBlock != nil || deleteCb != nil else { return nil }
            return MessageActionCallbacks(
                messageId: msg.id,
                onReply: nil,
                onQuoteSelection: nil,
                onForward: nil,
                onCopy: copyBlock,
                onSelectText: nil,
                onRetry: retryCb,
                onDeleteFailed: deleteCb
            )
        }
        if msg.sendStatus == .acceptedQueued {
            // Queued messages MUST NEVER expose normal message actions (reply / quote / forward / selectText),
            // only queue actions (promote/steer, copy, delete).
            let hasQueueId = (msg.queueItemId ?? 0) > 0
            let steerCb: (() -> Void)? = (hasQueueId && onSteerQueued != nil) ? { onSteerQueued?(msg) } : nil
            let deleteCb: (() -> Void)? = (hasQueueId && onDeleteQueued != nil) ? { onDeleteQueued?(msg) } : nil
            guard steerCb != nil || copyBlock != nil || deleteCb != nil else { return nil }
            return MessageActionCallbacks(
                messageId: msg.id,
                onReply: nil,
                onQuoteSelection: nil,
                onForward: nil,
                onCopy: copyBlock,
                onSelectText: nil,
                onRetry: nil,
                onDeleteFailed: nil,
                onSteerQueued: steerCb,
                steerQueuedLabel: steerQueuedLabel,
                onDeleteQueued: deleteCb
            )
        }
        if msg.sendStatus == .sending || msg.sendStatus == .acceptedDurablePending {
            guard let copyBlock else { return nil }
            return MessageActionCallbacks(
                messageId: msg.id,
                onReply: nil,
                onQuoteSelection: nil,
                onForward: nil,
                onCopy: copyBlock,
                onSelectText: nil
            )
        }
        let canReply = onReply != nil
        let canForward = onForward != nil && msg.isForwardable
        let canStartMultiSelect = onStartMultiSelect != nil && msg.isForwardable
        let canSelect = onSelectText != nil && nonEmpty
        let subCb: (() -> Void)? = msg.role == "assistant" ? onViewSubsession : nil
        let subTitle: String? = subCb != nil ? viewSubsessionSubtitle : nil
        guard canReply || canForward || canStartMultiSelect || copyBlock != nil || canSelect || subCb != nil else { return nil }
        return MessageActionCallbacks(
            messageId: msg.id,
            onReply: canReply ? { onReply?(msg, nil) } : nil,
            onQuoteSelection: canReply ? { sel in onReply?(msg, sel) } : nil,
            onForward: canForward ? { onForward?(msg) } : nil,
            onStartMultiSelect: canStartMultiSelect ? { onStartMultiSelect?(msg) } : nil,
            onCopy: copyBlock,
            onSelectText: canSelect ? { onSelectText?(msg) } : nil,
            onViewSubsession: subCb,
            viewSubsessionSubtitle: subTitle
        )
    }
    private func makeActionCallbacks(copyable: Bool = true, hasBody: Bool? = nil, onViewSubsession: (() -> Void)? = nil, viewSubsessionSubtitle: String? = nil) -> MessageActionCallbacks? {
        if multiSelectMode { return nil }
        let resolvedSteerLabel = steerQueuedLabel ?? ((isBotBusy && hub.bot(for: botId)?.supportsSteer != true) ? hub.t("sendSteerQueuedFront") : hub.t("queueSteerNow"))
        return Self.buildActionCallbacks(
            msg: msg,
            copyable: copyable,
            hasBody: hasBody,
            onReply: onReply,
            onForward: onForward,
            onStartMultiSelect: onStartMultiSelect,
            onSelectText: onSelectText,
            onRetryFailed: onRetryFailed,
            onDeleteFailed: onDeleteFailed,
            onSteerQueued: onSteerQueued,
            steerQueuedLabel: resolvedSteerLabel,
            onDeleteQueued: onDeleteQueued,
            onViewSubsession: onViewSubsession,
            viewSubsessionSubtitle: viewSubsessionSubtitle
        )
    }
    private var failedRetryIconButton: some View {
        Button {
            onRetryFailed?(msg)
        } label: {
            Image(systemName: "exclamationmark.circle.fill")
                .font(AppFont.font(.cardTitle))
                .foregroundStyle(p.danger)
                .hubTouchTarget()
        }
        .buttonStyle(.borderless)
        .accessibilityLabel(hub.t("msgRetrySend"))
        .help(hub.t("msgRetrySend"))
        .accessibilityIdentifier("chat.message.retryBtn")
    }
    @ViewBuilder
    private func wrapSelectable<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        if multiSelectMode && msg.isForwardable {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                    .font(AppFont.font(.title))
                    .foregroundStyle(isSelected ? resolvedAccentColor : p.s3)
                    .padding(.top, 8)
                    .accessibilityHidden(true)
                content()
                    .allowsHitTesting(false)
            }
            .padding(.horizontal, 6)
            .padding(.vertical, 4)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(isSelected ? p.sel : Color.clear)
            )
            .contentShape(Rectangle())
            .onTapGesture {
                onToggleSelect?(msg)
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel(hub.t("msgMultiSelectToggle"))
            .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : [.isButton])
            .accessibilityIdentifier("chat.select.row.\(msg.id)")
        } else {
            content()
        }
    }

    var body: some View {
        let hPad: CGFloat = inSidebar ? 12 : (compact ? 14 : 16); let vPad: CGFloat = inSidebar ? 9 : 10; let radius: CGFloat = 20
        switch msg.role {
        case "user":
            let fwdParts = MessageForwardLogic.resolveForwardedMessageParts(msg)
            let isStructuredFwd = fwdParts.isStructured
            let isMergedFwd = fwdParts.isMerged
            let (fwdImages, fwdFiles): ([MessageMedia], [MessageMedia]) = {
                guard isStructuredFwd, !isMergedFwd, !fwdParts.forwardedMedia.isEmpty else { return ([], []) }
                var imgs: [MessageMedia] = []; var files: [MessageMedia] = []
                imgs.reserveCapacity(fwdParts.forwardedMedia.count)
                for m in fwdParts.forwardedMedia { if m.isImage { imgs.append(m) } else { files.append(m) } }
                return (imgs, files)
            }()
            let (commentImages, commentFiles): ([MessageMedia], [MessageMedia]) = {
                guard isStructuredFwd, !fwdParts.commentMedia.isEmpty else { return ([], []) }
                var imgs: [MessageMedia] = []; var files: [MessageMedia] = []
                imgs.reserveCapacity(fwdParts.commentMedia.count)
                for m in fwdParts.commentMedia { if m.isImage { imgs.append(m) } else { files.append(m) } }
                return (imgs, files)
            }()
            let (legacyImages, legacyFiles): ([MessageMedia], [MessageMedia]) = {
                guard !isStructuredFwd, let allMedia = msg.media, !allMedia.isEmpty else { return ([], []) }
                var imgs: [MessageMedia] = []; var files: [MessageMedia] = []
                imgs.reserveCapacity(allMedia.count)
                for m in allMedia { if m.isImage { imgs.append(m) } else { files.append(m) } }
                return (imgs, files)
            }()
            // resolveForwardedMessageParts already trims forwardedText and commentText.
            let hasFwdText = isStructuredFwd && !isMergedFwd && !fwdParts.forwardedText.isEmpty
            let hasCommentText = isStructuredFwd && !fwdParts.commentText.isEmpty
            let hasStructuredComment = isStructuredFwd && (hasCommentText || !fwdParts.commentMedia.isEmpty)
            let hasBody = isStructuredFwd ? (hasFwdText || hasCommentText) : !fastTrimWhitespace(msg.body).isEmpty
            let showBubble = isMergedFwd
                ? true
                : isStructuredFwd
                    ? (hasStructuredComment || hasFwdText || !fwdFiles.isEmpty || msg.replyTo != nil)
                    : (hasBody || !legacyFiles.isEmpty || msg.replyTo != nil)
            let topImages = isMergedFwd ? commentImages : (isStructuredFwd ? (hasStructuredComment ? commentImages : fwdImages) : legacyImages)
            let actions = makeActionCallbacks(hasBody: hasBody); let isSending = msg.sendStatus == .sending; let isFailed = msg.sendStatus == .failed; let isAcceptedQueued = msg.sendStatus == .acceptedQueued; let isAcceptedDurablePending = msg.sendStatus == .acceptedDurablePending
            wrapSelectable {
            VStack(alignment: .trailing, spacing: 6) {
                if !showBubble, let fwd = msg.forwardedFrom {
                    MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true)
                        .padding(.trailing, 4)
                }
                if !topImages.isEmpty {
                    ChatBubbleRowLayout(alignment: .trailing, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: true), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
                        HStack(alignment: .center, spacing: 4) {
                            if isFailed && !showBubble { failedRetryIconButton }
                            UserImageThumbStrip(images: topImages, alignment: .trailing, inSidebar: inSidebar, compactFit: isFailed && !showBubble, onPreviewMedia: onPreviewMedia)
                                .opacity(isSending ? 0.78 : 1.0)
                        }
                    }
                    .hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onRetry: actions?.onRetry, onDeleteFailed: actions?.onDeleteFailed, onSteerQueued: actions?.onSteerQueued, steerQueuedLabel: actions?.steerQueuedLabel, onDeleteQueued: actions?.onDeleteQueued)
                }
                if showBubble {
                    let resolvedUserText = bubbleText ?? (p.dark ? Color.white : p.text)
                    let foldTargetText = isStructuredFwd ? (hasStructuredComment ? fwdParts.commentText : fwdParts.forwardedText) : msg.body
                    let foldTargetHasText = isStructuredFwd ? (hasStructuredComment ? hasCommentText : hasFwdText) : hasBody
                    let canFold = foldTargetHasText && ChatBubbleFold.shouldCollapse(role: msg.role, text: foldTargetText)
                    let userToggleColor = p.dark ? resolvedUserText : resolvedUserText.opacity(0.76)
                    let userUnderlineColor = resolvedUserText.opacity(p.dark ? 0.58 : 0.42)
                    let openMediaAction: (MessageMedia) -> Void = { m in
                        let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                        router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact)
                    }
                    let bubbleBody = VStack(alignment: .leading, spacing: 6) {
                        if isMergedFwd, let fwd = msg.forwardedFrom {
                            MergedForwardCardView(
                                forwardedFrom: fwd,
                                parts: fwdParts,
                                accentColor: resolvedAccentColor,
                                onOpen: onOpenMergedForward != nil ? { onOpenMergedForward?(msg) } : nil
                            )
                            if hasCommentText {
                                Group {
                                    if !commentImages.isEmpty {
                                        let linkIdx = hub.botIndex(for: botId) ?? 0
                                        let linkBot = hub.bot(for: botId)
                                        let linkColor = p.dark ? resolvedUserText : p.botCollab(botId, linkIdx, custom: linkBot?.color).ink
                                        UserMessageInlineText(text: fwdParts.commentText, images: commentImages, linkColor: linkColor, textColor: resolvedUserText, onPreviewMedia: onPreviewMedia)
                                    } else {
                                        HubSelectablePlainText(text: fwdParts.commentText, color: resolvedUserText)
                                    }
                                }
                                .accessibilityIdentifier("chat.message.forwardedComment")
                            }
                            if !commentFiles.isEmpty {
                                MessageMediaGrid(media: commentFiles, hideImages: true, onUserBubble: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: openMediaAction)
                            }
                        } else if isStructuredFwd, hasStructuredComment, let fwd = msg.forwardedFrom {
                            let onDarkUserBubble = p.dark
                            let cardFill = onDarkUserBubble ? Color.black.opacity(0.22) : Color.black.opacity(0.06)
                            let cardBar = onDarkUserBubble ? Color.white.opacity(0.85) : resolvedAccentColor
                            HStack(alignment: .top, spacing: 8) {
                                RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                                    .fill(cardBar)
                                    .frame(width: 2.5)
                                VStack(alignment: .leading, spacing: 6) {
                                    MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true)
                                    if hasFwdText {
                                        HubSelectablePlainText(text: fwdParts.forwardedText, color: resolvedUserText)
                                    }
                                    if !fwdImages.isEmpty {
                                        UserImageThumbStrip(images: fwdImages, alignment: .leading, inSidebar: inSidebar, onPreviewMedia: onPreviewMedia)
                                    }
                                    if !fwdFiles.isEmpty {
                                        MessageMediaGrid(media: fwdFiles, hideImages: true, onUserBubble: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: openMediaAction)
                                    }
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.horizontal, 8)
                            .padding(.vertical, 6)
                            .background(cardFill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                            .accessibilityIdentifier("chat.message.forwardedCard")
                            if hasCommentText {
                                let commentBody = Group {
                                    if !commentImages.isEmpty {
                                        let linkIdx = hub.botIndex(for: botId) ?? 0
                                        let linkBot = hub.bot(for: botId)
                                        let linkColor = p.dark ? resolvedUserText : p.botCollab(botId, linkIdx, custom: linkBot?.color).ink
                                        UserMessageInlineText(text: fwdParts.commentText, images: commentImages, linkColor: linkColor, textColor: resolvedUserText, onPreviewMedia: onPreviewMedia)
                                    } else {
                                        HubSelectablePlainText(text: fwdParts.commentText, color: resolvedUserText)
                                    }
                                }
                                .accessibilityIdentifier("chat.message.forwardedComment")
                                if canFold {
                                    CollapsibleBubbleBody(
                                        isExpanded: isExpanded,
                                        fadeColor: soft,
                                        toggleColor: userToggleColor,
                                        underlineColor: userUnderlineColor,
                                        onToggle: onToggleExpand
                                    ) {
                                        commentBody
                                    }
                                } else {
                                    commentBody
                                }
                            }
                            if !commentFiles.isEmpty {
                                MessageMediaGrid(media: commentFiles, hideImages: true, onUserBubble: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: openMediaAction)
                            }
                        } else if isStructuredFwd {
                            if let fwd = msg.forwardedFrom { MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true) }
                            if let reply = msg.replyTo { MessageReplyReferenceCard(reply: reply, botName: resolvedBotName, accentColor: resolvedAccentColor, onUserBubble: true, onJump: onJumpToMessage) }
                            if hasFwdText {
                                let fwdBody = HubSelectablePlainText(text: fwdParts.forwardedText, color: resolvedUserText)
                                if canFold {
                                    CollapsibleBubbleBody(
                                        isExpanded: isExpanded,
                                        fadeColor: soft,
                                        toggleColor: userToggleColor,
                                        underlineColor: userUnderlineColor,
                                        onToggle: onToggleExpand
                                    ) {
                                        fwdBody
                                    }
                                } else {
                                    fwdBody
                                }
                            }
                            if !fwdFiles.isEmpty {
                                MessageMediaGrid(media: fwdFiles, hideImages: true, onUserBubble: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: openMediaAction)
                            }
                        } else {
                            if let fwd = msg.forwardedFrom { MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true) }
                            if let reply = msg.replyTo { MessageReplyReferenceCard(reply: reply, botName: resolvedBotName, accentColor: resolvedAccentColor, onUserBubble: true, onJump: onJumpToMessage) }
                            if hasBody {
                                let textBody = Group {
                                    if !legacyImages.isEmpty {
                                        let linkIdx = hub.botIndex(for: botId) ?? 0
                                        let linkBot = hub.bot(for: botId)
                                        let linkColor = p.dark ? resolvedUserText : p.botCollab(botId, linkIdx, custom: linkBot?.color).ink
                                        UserMessageInlineText(text: msg.body, images: legacyImages, linkColor: linkColor, textColor: resolvedUserText, onPreviewMedia: onPreviewMedia)
                                    } else {
                                        HubSelectablePlainText(text: msg.body, color: resolvedUserText)
                                    }
                                }
                                if canFold {
                                    CollapsibleBubbleBody(
                                        isExpanded: isExpanded,
                                        fadeColor: soft,
                                        toggleColor: userToggleColor,
                                        underlineColor: userUnderlineColor,
                                        onToggle: onToggleExpand
                                    ) {
                                        textBody
                                    }
                                } else {
                                    textBody
                                }
                            }
                            if !legacyFiles.isEmpty { MessageMediaGrid(media: legacyFiles, hideImages: true, onUserBubble: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: openMediaAction) }
                        }
                    }.environment(\.messageActionCallbacks, actions)
                    if isFailed {
                        ChatBubbleRowLayout(alignment: .trailing, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: true), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
                            HStack(alignment: .center, spacing: 4) {
                                failedRetryIconButton
                                bubbleBody
                                    .padding(.horizontal, hPad)
                                    .padding(.vertical, vPad)
                                    .background(RoundedRectangle(cornerRadius: radius, style: .continuous).fill(soft))
                            }
                        }
                        .hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onRetry: actions?.onRetry, onDeleteFailed: actions?.onDeleteFailed, onSteerQueued: actions?.onSteerQueued, steerQueuedLabel: actions?.steerQueuedLabel, onDeleteQueued: actions?.onDeleteQueued)
                        .accessibilityIdentifier("chat.message.user")
                    } else if isAcceptedQueued {
                        ChatBubbleRowLayout(alignment: .trailing, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: true), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
                            bubbleBody
                                .padding(.horizontal, hPad)
                                .padding(.vertical, vPad)
                                .background(RoundedRectangle(cornerRadius: radius, style: .continuous).fill(soft.opacity(0.72)))
                                .overlay(
                                    RoundedRectangle(cornerRadius: radius, style: .continuous)
                                        .stroke(resolvedAccentColor.opacity(0.60), style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                                )
                        }
                        .hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onRetry: actions?.onRetry, onDeleteFailed: actions?.onDeleteFailed, onSteerQueued: actions?.onSteerQueued, steerQueuedLabel: actions?.steerQueuedLabel, onDeleteQueued: actions?.onDeleteQueued)
                        .accessibilityIdentifier("chat.message.user")
                    } else {
                        ChatBubbleSurface(alignment: .trailing, inSidebar: inSidebar, fill: soft, cornerRadius: radius, hPad: hPad, vPad: vPad) {
                            bubbleBody
                        }
                        .opacity(isSending ? 0.78 : 1.0)
                        .hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onRetry: actions?.onRetry, onDeleteFailed: actions?.onDeleteFailed, onSteerQueued: actions?.onSteerQueued, steerQueuedLabel: actions?.steerQueuedLabel, onDeleteQueued: actions?.onDeleteQueued)
                        .accessibilityIdentifier("chat.message.user")
                    }
                }
                if isFailed || showDeliveryStatus {
                    if isSending {
                        HStack(spacing: 4) {
                            ProgressView().controlSize(platformInlineProgressControlSize)
                            Text(hub.t("msgSending"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                        .padding(.trailing, 4)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                        .accessibilityIdentifier("chat.message.sendingStatus")
                    } else if isFailed {
                        let rawErr = fastTrimWhitespace(msg.sendError ?? "")
                        let showErrDetail = !rawErr.isEmpty && rawErr != hub.t("msgSendFailed") && rawErr != hub.t("msgSendFailedTapRetry")
                        let failedLabel = showErrDetail ? "\(hub.t("msgSendFailedTapRetry")) · \(rawErr)" : hub.t("msgSendFailedTapRetry")
                        HStack(spacing: 4) {
                            Button {
                                onRetryFailed?(msg)
                            } label: {
                                Text(failedLabel)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.danger)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.trailing)
                                    .frame(minHeight: platformMinHitTarget, alignment: .trailing)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.borderless)
                            .padding(.vertical, platformIsTouch ? -10 : -4)
                            .accessibilityLabel(hub.t("msgRetrySend"))
                            .help(showErrDetail ? rawErr : hub.t("msgSendFailedTapRetry"))
                            .accessibilityIdentifier("chat.message.failedStatus")
                        }
                        .padding(.trailing, 4)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                    } else if isAcceptedQueued {
                        let queuedKey = msg.appliedMode == "queued_front" ? "msgStatusQueuedFront" : "queueItemQueued"
                        HStack(spacing: 5) {
                            Circle().fill(p.busy).frame(width: 6, height: 6).accessibilityHidden(true)
                            Text(hub.t(queuedKey))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                        .padding(.trailing, 4)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                        .accessibilityElement(children: .combine)
                        .accessibilityIdentifier("chat.message.queuedStatus")
                    } else if isAcceptedDurablePending {
                        Text(hub.t("msgStatusDelivered"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .padding(.trailing, 4)
                            .frame(maxWidth: .infinity, alignment: .trailing)
                            .accessibilityIdentifier("chat.message.deliveredStatus")
                    } else {
                        let resolvedStatus: UserMessageDeliveryStatus = deliveryStatus ?? (inferredRead ? .replied : .delivered)
                        HStack(spacing: 4) {
                            switch resolvedStatus {
                            case .replied:
                                Image(systemName: "checkmark").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute).accessibilityHidden(true)
                                Text(hub.t("msgStatusReplied")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                            case .processing:
                                Text(hub.t("msgStatusProcessing")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                            case .delivered:
                                Text(hub.t("msgStatusDelivered")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                            }
                        }.padding(.trailing, 4).frame(maxWidth: .infinity, alignment: .trailing).accessibilityElement(children: .combine)
                    }
                }
            }
            }
        case "assistant":
            let (assistantImages, assistantFiles) = partitionMessageMedia(msg.media)
            let hasImages = !assistantImages.isEmpty
            let isRoutine = msg.from?.hasPrefix("routine:") ?? false
            let displayBody = (isRoutine && !msg.body.isEmpty) ? localizeRoutineReceiptText(msg.body, t: { key, vars in vars.isEmpty ? hub.t(key) : hub.t(key, vars) }) : msg.body
            let hasBody = !fastTrimWhitespace(displayBody).isEmpty
            let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
            let subtaskLiveTask: BotTask? = {
                guard let tid = msg.stage?.taskId, !tid.isEmpty, msg.stage?.resolvedKind == .task else { return nil }
                return hub.taskLiveChannel(tid).latestTask ?? hub.task(for: tid, botId: targetBotId)
            }()
            let subtaskOrigin = Self.resolveSubtaskOrigin(msg: msg, liveTask: subtaskLiveTask)
            let viewSubsessionCb: (() -> Void)? = subtaskOrigin.map { origin in
                {
                    if let liveTask = hub.taskLiveChannel(origin.taskId).latestTask ?? hub.task(for: origin.taskId, botId: targetBotId) {
                        router.openTask(botId: targetBotId, task: liveTask)
                    } else {
                        router.openStage(botId: targetBotId, ref: origin.stageRef)
                    }
                }
            }
            let clock = formatClockTime(msg.createdAt)
            let showUsageMetrics = hub.resolvedUIMode.chatFlag("usageMetrics")
            let showContextCache = hub.resolvedUIMode.chatFlag("contextCache")
            let toolCalls = showUsageMetrics ? countToolCalls(msg.tools) : 0
            let dur = showUsageMetrics ? formatDurationMs(msg.durationMs) : ""
            let tps = showUsageMetrics ? formatTokenSpeed(outputTokens: msg.outputTokens, durationMs: msg.durationMs, generationDurationMs: msg.generationDurationMs) : ""
            let contextMeta = (showContextCache && hub.showContextStatsInChat(for: botId))
                ? formatAssistantContextFooter(msg: msg, hub: hub)
                : nil
            let meta = [clock.isEmpty ? nil : clock, toolCalls > 0 ? hub.t("msgToolCalls", ["count": "\(toolCalls)"]) : nil, dur.isEmpty ? nil : hub.t("msgDuration", ["dur": dur]), tps.isEmpty ? nil : hub.t("msgTps", ["tps": tps]), contextMeta, (showUsageMetrics && (msg.costUsd ?? 0) > 0) ? formatCostUSD4(msg.costUsd!) : nil].compactMap { $0 }
            let modelFallbackHint = formatModelFallbackNotice(msg.modelFallback, harnesses: hub.settings?.harnesses ?? [], models: hub.models, modelNames: hub.modelNames) { k, vars in vars.isEmpty ? hub.t(k) : hub.t(k, vars) }
            let actions = makeActionCallbacks(onViewSubsession: viewSubsessionCb, viewSubsessionSubtitle: subtaskOrigin?.subtitle)
            let showBubble = isRoutine || msg.forwardedFrom != nil || msg.replyTo != nil || hasBody || !assistantFiles.isEmpty || (!hasImages && (!meta.isEmpty || !modelFallbackHint.isEmpty || subtaskOrigin != nil))
            wrapSelectable {
            VStack(alignment: .leading, spacing: 6) {
                if showBubble {
                    ChatBubbleSurface(alignment: .leading, inSidebar: inSidebar, fill: p.card, cornerRadius: radius, hPad: hPad, vPad: vPad) {
                        VStack(alignment: .leading, spacing: 6) {
                            if let from = msg.from, from.hasPrefix("routine:") { Text(hub.t("routineReceiptFrom", ["name": String(from.dropFirst(8))])).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.accent) }
                            if let fwd = msg.forwardedFrom { MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: false) }
                            if let reply = msg.replyTo { MessageReplyReferenceCard(reply: reply, botName: resolvedBotName, accentColor: resolvedAccentColor, onUserBubble: false, onJump: onJumpToMessage) }
                            if !displayBody.isEmpty {
                                let canFold = ChatBubbleFold.shouldCollapse(role: msg.role, text: displayBody)
                                let bodyView = MarkdownText(text: displayBody)
                                    .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                                if canFold {
                                    CollapsibleAssistantBody(isExpanded: isExpanded, onToggle: onToggleExpand) {
                                        bodyView
                                    }
                                } else {
                                    bodyView
                                }
                            }
                            if !assistantFiles.isEmpty { MessageMediaGrid(media: assistantFiles, hideImages: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: { m in router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact) }) }
                            if !hasImages && !modelFallbackHint.isEmpty {
                                Text(verbatim: modelFallbackHint)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .multilineTextAlignment(.leading)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .accessibilityIdentifier("chat.message.modelFallback")
                            }
                            if !hasImages && (!meta.isEmpty || subtaskOrigin != nil) {
                                AssistantMetaFooterText(
                                    metaText: meta.joined(separator: " · "),
                                    hasSubtaskCue: subtaskOrigin != nil,
                                    subtaskLabel: hub.t("msgFromSubtask")
                                )
                            }
                        }.environment(\.messageActionCallbacks, actions)
                    }.hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onViewSubsession: actions?.onViewSubsession, viewSubsessionSubtitle: actions?.viewSubsessionSubtitle).accessibilityIdentifier("chat.message.assistant")
                }
                if hasImages {
                    ChatBubbleRowLayout(alignment: .leading, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
                        MessageMediaGrid(media: assistantImages, standalone: true, onPreviewMedia: onPreviewMedia)
                    }.hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onViewSubsession: actions?.onViewSubsession, viewSubsessionSubtitle: actions?.viewSubsessionSubtitle)
                    if !modelFallbackHint.isEmpty {
                        Text(verbatim: modelFallbackHint)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .multilineTextAlignment(.leading)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.leading, 4)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .accessibilityIdentifier("chat.message.modelFallback")
                    }
                    if !meta.isEmpty || subtaskOrigin != nil {
                        AssistantMetaFooterText(
                            metaText: meta.joined(separator: " · "),
                            hasSubtaskCue: subtaskOrigin != nil,
                            subtaskLabel: hub.t("msgFromSubtask")
                        )
                        .padding(.leading, 4)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                if let nextSteps = msg.nextSteps {
                    let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                    ChatBubbleRowLayout(alignment: .leading, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
                        NextStepCardView(card: nextSteps, botId: targetBotId, messageId: msg.id, inSidebar: inSidebar, hasLaterTurn: hasLaterTurn, isBotBusy: isBotBusy)
                    }
                }
            }
            }
        case "agent_reply":
            let hasTools = (msg.tools ?? []).contains { !fastTrimWhitespace($0).isEmpty }
            let hasText = !fastTrimWhitespace(msg.body).isEmpty
            if hub.resolvedUIMode.chatFlag("tools") {
                let actions = makeActionCallbacks()
                AgentReplyBubble(msg: msg, botId: botId, inSidebar: inSidebar, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: { m in let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!; router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact) }).environment(\.messageActionCallbacks, actions).hubMessageBubbleContextMenu(onReply: actions?.onReply, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText).accessibilityIdentifier("chat.message.agent_reply")
            } else if !hasTools && hasText {
                let actions = makeActionCallbacks()
                let clock = formatClockTime(msg.createdAt)
                ChatBubbleSurface(alignment: .leading, inSidebar: inSidebar, fill: p.card, cornerRadius: radius, hPad: hPad, vPad: vPad) {
                    VStack(alignment: .leading, spacing: 6) {
                        MarkdownText(text: msg.body)
                            .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                        if !clock.isEmpty {
                            Text(clock).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        }
                    }.environment(\.messageActionCallbacks, actions)
                }.hubMessageBubbleContextMenu(onReply: actions?.onReply, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText).accessibilityIdentifier("chat.message.agent_reply")
            } else {
                EmptyView()
            }
        case "bot_out", "bot_in":
            let isOut = msg.role == "bot_out"; let rawPeer = (isOut ? msg.to : msg.from) ?? ""; let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer; let senderId = (isOut && !botId.isEmpty) ? botId : peerId; let senderIdx = hub.botIndex(for: senderId) ?? 0; let senderObj = hub.bot(for: senderId); let senderCollab = p.botCollab(senderId, senderIdx, custom: senderObj?.color)
            let (peerImages, peerFiles) = partitionMessageMedia(msg.media)
            let showPeerBubble = showCollabHeader || !fastTrimWhitespace(msg.body).isEmpty || !peerFiles.isEmpty
            VStack(alignment: isOut ? .trailing : .leading, spacing: 6) {
                if showPeerBubble {
                    ChatBubbleSurface(alignment: isOut ? .trailing : .leading, inSidebar: inSidebar, fill: bubbleColor ?? senderCollab.bg, cornerRadius: radius, hPad: hPad, vPad: vPad) {
                        VStack(alignment: .leading, spacing: 6) {
                            if showCollabHeader { let peerDisplay = hub.bot(for: peerId)?.displayName ?? peerId; Text(isOut ? hub.t("delegateTo", ["peer": peerDisplay]) : hub.t("fromPeer", ["peer": peerDisplay])).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(senderCollab.ink) }
                            if !msg.body.isEmpty { MarkdownText(text: msg.body).environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost)) }
                            if !peerFiles.isEmpty { MessageMediaGrid(media: peerFiles, hideImages: true, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: { m in let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!; router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact) }) }
                        }
                    }
                }
                if !peerImages.isEmpty {
                    ChatBubbleRowLayout(alignment: isOut ? .trailing : .leading, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: isOut), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
                        MessageMediaGrid(media: peerImages, standalone: true, onPreviewMedia: onPreviewMedia)
                    }
                }
            }
        case "stage":
            if let ref = msg.stage {
                let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                let isCrossBotStage = ref.resolvedKind == .task && !(ref.taskId ?? "").isEmpty && (hub.task(for: ref.taskId!, botId: targetBotId)?.isCrossBotCollab == true)
                let isSubBotRef = (ref.resolvedKind == .task && !(ref.taskId ?? "").isEmpty) || (ref.resolvedKind == .ripple && !(ref.rippleId ?? "").isEmpty)
                if isCrossBotStage || (isSubBotRef && !hub.resolvedUIMode.chatFlag("subagents")) {
                    EmptyView()
                } else {
                    HStack {
                        if isSubBotRef { SubBotTimelineCard(botId: targetBotId, stageRef: ref, inSidebar: inSidebar, parentColorHexOverride: targetBotId == botId ? parentColorHex : nil) } else { StageJumpCard(ref: ref, inSidebar: inSidebar) { router.openStage(botId: targetBotId, ref: ref) } }
                        Spacer(minLength: 0)
                    }
                }
            }
        case "card":
            if let card = msg.card {
                let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                HStack {
                    ActionCardView(card: card, botId: targetBotId, inSidebar: inSidebar)
                    Spacer(minLength: 0)
                }.accessibilityIdentifier("chat.message.card")
            }
        case "context_rotation": ContextRotationDivider(msg: msg, botId: botId, inSidebar: inSidebar)
        default:
            if msg.from == "command" { ChatBubbleSurface(alignment: .leading, inSidebar: inSidebar, fill: p.card, cornerRadius: radius, hPad: hPad, vPad: vPad) { Text(msg.body).font(AppFont.font(.secondary, design: .monospaced)).foregroundStyle(p.text).textSelection(.enabled) } } else if msg.from == "error" {
                let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!; let errTaskId = msg.stage?.taskId
                ChatErrorCard(
                    text: msg.body,
                    inSidebar: inSidebar,
                    taskId: errTaskId,
                    onOpenTask: (errTaskId ?? "").isEmpty ? nil : {
                        if let tid = errTaskId, let liveTask = hub.task(for: tid, botId: targetBotId) { router.openTask(botId: targetBotId, task: liveTask) } else if let ref = msg.stage { router.openStage(botId: targetBotId, ref: ref) } else if let tid = errTaskId { router.openTask(botId: targetBotId, taskId: tid, title: msg.stage?.title) }
                    }
                )
            } else {
                let sysFallback = formatModelFallbackNotice(msg.modelFallback, harnesses: hub.settings?.harnesses ?? [], models: hub.models, modelNames: hub.modelNames, includeRoutineName: true) { k, vars in vars.isEmpty ? hub.t(k) : hub.t(k, vars) }
                Text(sysFallback.isEmpty ? msg.body : sysFallback)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity)
                    .accessibilityIdentifier(sysFallback.isEmpty ? "chat.message.system" : "chat.message.modelFallback")
            }
        }
    }
}
private struct AssistantMetaFooterText: View {
    @Environment(\.palette) private var p
    let metaText: String
    let hasSubtaskCue: Bool
    let subtaskLabel: String

    var body: some View {
        if !hasSubtaskCue {
            if !metaText.isEmpty {
                Text(verbatim: metaText)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .multilineTextAlignment(.leading)
            }
        } else if metaText.isEmpty {
            Image(systemName: "arrow.triangle.branch")
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute.opacity(0.82))
                .accessibilityLabel(subtaskLabel)
                .accessibilityIdentifier("chat.message.subtaskCue")
        } else {
            let metaRun = Text(verbatim: metaText).foregroundStyle(p.mute)
            let cueRun = Text(Image(systemName: "arrow.triangle.branch")).foregroundStyle(p.mute.opacity(0.82))
            Text("\(metaRun)\u{00A0}\(cueRun)")
                .font(AppFont.font(.caption))
                .multilineTextAlignment(.leading)
                .accessibilityLabel("\(metaText), \(subtaskLabel)")
                .accessibilityIdentifier("chat.message.subtaskCue")
        }
    }
}
struct AgentReplyBubble: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; var msg: ChatMessage; var botId: String = ""; var inSidebar: Bool = false; var suppressedTaskFooterIds: Set<String> = []; var onPreviewMedia: ((MessageMedia) -> Void)? = nil; var onOpenMediaInStage: ((MessageMedia) -> Void)? = nil; private var expanded: Bool { hub.expandedAgentReplyIds.contains(msg.id) }
    private func toggleExpanded() { if hub.expandedAgentReplyIds.contains(msg.id) { hub.expandedAgentReplyIds.remove(msg.id) } else { hub.expandedAgentReplyIds.insert(msg.id) } }
    private func pillLabelAndMeta() -> (label: String, meta: String) {
        let semantic = formatToolSummary(msg.tools) { k, vars in hub.t(k, vars) }
        let label = semantic.isEmpty ? hub.t("agentReplyLabel") : semantic
        let toolCalls = countToolCalls(msg.tools)
        let dur = (msg.durationMs ?? 0) >= 1000 ? formatDurationMs(msg.durationMs) : ""
        let parts: [String] = [semantic.isEmpty && toolCalls > 0 ? hub.t("msgToolCalls", ["count": "\(toolCalls)"]) : nil, dur.isEmpty ? nil : dur].compactMap { $0 }
        return (label, parts.joined(separator: " · "))
    }
    private var footerMeta: [String] {
        let clock = formatClockTime(msg.createdAt)
        let showUsageMetrics = hub.resolvedUIMode.chatFlag("usageMetrics")
        let showContextCache = hub.resolvedUIMode.chatFlag("contextCache")
        let tps = showUsageMetrics ? formatTokenSpeed(outputTokens: msg.outputTokens, durationMs: msg.durationMs, generationDurationMs: msg.generationDurationMs) : ""
        let contextMeta = (showContextCache && hub.showContextStatsInChat(for: botId))
            ? formatAssistantContextFooter(msg: msg, hub: hub)
            : nil
        return [clock.isEmpty ? nil : clock, tps.isEmpty ? nil : hub.t("msgTps", ["tps": tps]), contextMeta].compactMap { $0 }
    }
    var body: some View {
        let pill = pillLabelAndMeta(); let label = pill.label; let meta = pill.meta; let accessibilityTitle = meta.isEmpty ? label : "\(label), \(meta)"
        ChatBubbleRowLayout(alignment: .leading, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
            VStack(alignment: .leading, spacing: 6) {
                Button {
                    withAnimation(.easeOut(duration: 0.18)) { toggleExpanded() }
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).rotationEffect(.degrees(expanded ? 90 : 0)).fixedSize().accessibilityHidden(true)
                        Text(label).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.tail)
                        if !meta.isEmpty { Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(); Text(meta).font(AppFont.font(.caption)).monospacedDigit().foregroundStyle(p.mute).fixedSize() }
                    }.padding(.vertical, 4).hubCompactPillHitTarget()
                }.buttonStyle(PressStyle()).hubMacScrollSafeClick({ withAnimation(.easeOut(duration: 0.18)) { toggleExpanded() } }).sensoryFeedback(.selection, trigger: expanded).accessibilityLabel(accessibilityTitle).accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
                if expanded {
                    let footer = footerMeta
                    let toolList: [String] = {
                        guard let rawTools = msg.tools, !rawTools.isEmpty else { return [] }
                        var out: [String] = []
                        out.reserveCapacity(rawTools.count)
                        for raw in rawTools {
                            let normalized = normalizeToolLabel(raw)
                            if !normalized.isEmpty { out.append(normalized) }
                        }
                        return out
                    }()
                    VStack(alignment: .leading, spacing: 6) {
                        if !toolList.isEmpty {
                            FlowLayout(spacing: 6) {
                                ForEach(toolList.indices, id: \.self) { idx in
                                    LiveToolChipView(chip: toolList[idx], maxWidth: compact ? 220 : 260)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        if !msg.body.isEmpty { MarkdownText(text: msg.body).environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost)) }
                        MessageMediaGrid(media: msg.media, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: onOpenMediaInStage)
                        if !footer.isEmpty { Text(footer.joined(separator: " · ")).font(AppFont.font(.caption)).monospacedDigit().foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true) }
                    }.padding(.leading, 12).padding(.vertical, 4).overlay(alignment: .leading) { Rectangle().fill(p.s2).frame(width: 2) }.padding(.leading, 6).transition(.opacity)
                }
            }
        }
    }
}
struct InlineImageTokenMatch: Equatable {
    let range: Range<String.Index>
    let number: Int?
}

func scanInlineImageTokens(in text: String) -> [InlineImageTokenMatch] {
    guard text.utf8.contains(0x5B) else { return [] }
    // Matches \[(?:Image|\u56fe\u7247)\s*#(\d+)\] case-insensitively on UTF-8 bytes without NSRegularExpression.
    func scanBytes(_ buf: UnsafeBufferPointer<UInt8>) -> [(Int, Int, Int?)] {
        let n = buf.count
        var out: [(Int, Int, Int?)] = []
        var i = 0
        while i < n {
            if buf[i] != 0x5B { i += 1; continue }
            var j = i + 1
            var matchedPrefix = false
            if j + 5 <= n {
                let b0 = buf[j] | 0x20
                let b1 = buf[j + 1] | 0x20
                let b2 = buf[j + 2] | 0x20
                let b3 = buf[j + 3] | 0x20
                let b4 = buf[j + 4] | 0x20
                if b0 == 0x69 && b1 == 0x6D && b2 == 0x61 && b3 == 0x67 && b4 == 0x65 {
                    j += 5
                    matchedPrefix = true
                }
            }
            if !matchedPrefix && j + 6 <= n {
                // UTF-8 for U+56FE U+7247
                if buf[j] == 0xE5 && buf[j + 1] == 0x9B && buf[j + 2] == 0xBE &&
                    buf[j + 3] == 0xE7 && buf[j + 4] == 0x89 && buf[j + 5] == 0x87 {
                    j += 6
                    matchedPrefix = true
                }
            }
            if !matchedPrefix { i += 1; continue }
            // Optional whitespace (\s*)
            while j < n {
                let c = buf[j]
                if c == 0x20 || c == 0x09 || c == 0x0A || c == 0x0D || c == 0x0B || c == 0x0C {
                    j += 1
                } else if c == 0xC2 && j + 1 < n && buf[j + 1] == 0xA0 {
                    j += 2
                } else if c == 0xE3 && j + 2 < n && buf[j + 1] == 0x80 && buf[j + 2] == 0x80 {
                    j += 3
                } else {
                    break
                }
            }
            guard j < n, buf[j] == 0x23 /* # */ else { i += 1; continue }
            j += 1
            let digitStart = j
            var val = 0
            var overflow = false
            while j < n {
                let c = buf[j]
                if c >= 0x30 && c <= 0x39 {
                    let d = Int(c - 0x30)
                    let (mul, o1) = val.multipliedReportingOverflow(by: 10)
                    let (add, o2) = mul.addingReportingOverflow(d)
                    if o1 || o2 { overflow = true } else { val = add }
                    j += 1
                } else {
                    break
                }
            }
            guard j > digitStart, j < n, buf[j] == 0x5D /* ] */ else { i += 1; continue }
            let endOff = j + 1
            out.append((i, endOff, overflow ? nil : val))
            i = endOff
        }
        return out
    }
    let raw: [(Int, Int, Int?)]
    if let r = text.utf8.withContiguousStorageIfAvailable(scanBytes) {
        raw = r
    } else {
        raw = Array(text.utf8).withUnsafeBufferPointer(scanBytes)
    }
    guard !raw.isEmpty else { return [] }
    let utf8 = text.utf8
    var result: [InlineImageTokenMatch] = []
    result.reserveCapacity(raw.count)
    var prevOff = 0
    var prevIdx = utf8.startIndex
    for (sOff, eOff, num) in raw {
        let sIdx = utf8.index(prevIdx, offsetBy: sOff - prevOff)
        let eIdx = utf8.index(sIdx, offsetBy: eOff - sOff)
        result.append(InlineImageTokenMatch(range: sIdx..<eIdx, number: num))
        prevIdx = eIdx
        prevOff = eOff
    }
    return result
}

private func collapseConsecutiveASCIISpaces(_ s: String) -> String {
    let hasDouble: Bool
    if let r = s.utf8.withContiguousStorageIfAvailable({ buf -> Bool in
        var i = 1
        while i < buf.count {
            if buf[i] == 0x20 && buf[i - 1] == 0x20 { return true }
            i &+= 1
        }
        return false
    }) {
        hasDouble = r
    } else {
        var prev = false
        var found = false
        for b in s.utf8 {
            if b == 0x20 {
                if prev { found = true; break }
                prev = true
            } else {
                prev = false
            }
        }
        hasDouble = found
    }
    guard hasDouble else { return s }
    var out: [UInt8] = []
    out.reserveCapacity(s.utf8.count)
    var prevSpace = false
    for b in s.utf8 {
        if b == 0x20 {
            if !prevSpace { out.append(b) }
            prevSpace = true
        } else {
            out.append(b)
            prevSpace = false
        }
    }
    return String(decoding: out, as: UTF8.self)
}

func insertImageTokensIntoDraft(_ draft: String, startIndex: Int, count: Int) -> String { guard count > 0 else { return draft }; let tokens = (0..<count).map { "[Image #\(startIndex + $0)]" }.joined(separator: " "); let needLead = !draft.isEmpty && !(draft.last?.isWhitespace ?? false); return draft + (needLead ? " " : "") + tokens + " " }
func insertImageTokenInDraftWithCursor(_ draft: String, atUTF16Offset: Int, index: Int) -> (text: String, nextOffset: Int) { guard index > 0 else { return (draft, atUTF16Offset) }; let ns = draft as NSString; let clamped = max(0, min(atUTF16Offset, ns.length)); let head = ns.substring(to: clamped); let tail = ns.substring(from: clamped); let token = "[Image #\(index)]"; let needLead = !head.isEmpty && !(head.last?.isWhitespace ?? false); let needTrail = tail.isEmpty || !(tail.first?.isWhitespace ?? false); let inserted = (needLead ? " " : "") + token + (needTrail ? " " : ""); let next = head + inserted + tail; let nextOffset = clamped + (inserted as NSString).length; return (next, nextOffset) }
func insertImageTokenInDraft(_ draft: String, atUTF16Offset: Int, index: Int) -> String { insertImageTokenInDraftWithCursor(draft, atUTF16Offset: atUTF16Offset, index: index).text }
func removeImageTokenFromDraft(_ draft: String, removedIndex: Int) -> String {
    guard !draft.isEmpty, removedIndex > 0 else { return draft }
    let matches = scanInlineImageTokens(in: draft)
    guard !matches.isEmpty else { return draft }
    var out = ""
    out.reserveCapacity(draft.utf8.count)
    var cursor = draft.startIndex
    for m in matches {
        if m.range.lowerBound > cursor {
            out.append(contentsOf: draft[cursor..<m.range.lowerBound])
        }
        if let num = m.number {
            if num == removedIndex {
            } else if num > removedIndex {
                out.append("[Image #\(num - 1)]")
            } else {
                out.append(contentsOf: draft[m.range])
            }
        } else {
            out.append(contentsOf: draft[m.range])
        }
        cursor = m.range.upperBound
    }
    if cursor < draft.endIndex {
        out.append(contentsOf: draft[cursor...])
    }
    let collapsed = collapseConsecutiveASCIISpaces(out)
    return collapsed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "" : collapsed
}
struct UserImageThumbStrip: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var images: [MessageMedia]; var alignment: HorizontalAlignment = .trailing; var inSidebar: Bool = false; var compactFit: Bool = false; var onPreviewMedia: ((MessageMedia) -> Void)? = nil
    var body: some View {
        if !images.isEmpty {
            HStack(spacing: 0) {
                if !compactFit && alignment == .trailing { Spacer(minLength: 0) }
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(images.indices, id: \.self) { idx in
                            let img = images[idx]
                            let label = hub.t("inlineImageRef", ["n": idx + 1])
                            Button { onPreviewMedia?(img) } label: {
                                ZStack(alignment: .bottomLeading) {
                                    AuthMediaImage(path: img.thumbURL(320), placeholderHeight: 72).frame(width: 72, height: 72).clipped().clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 12, style: .continuous) .strokeBorder(p.s2, lineWidth: 1))
                                    Text("#\(idx + 1)").font(AppFont.font(.caption, weight: .semibold)).dynamicTypeSize(...DynamicTypeSize.large).foregroundStyle(Color.white).padding(.horizontal, 5).padding(.vertical, 1).background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 6, style: .continuous)).padding(4)
                                }
                            }.buttonStyle(PressStyle()).accessibilityLabel(label)
                        }
                    }
                }.fixedSize(horizontal: images.count <= (inSidebar ? 2 : 3), vertical: true)
                if !compactFit && alignment == .leading { Spacer(minLength: 0) }
            }
        }
    }
}
struct UserMessageInlineText: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var text: String; var images: [MessageMedia]; var linkColor: Color; var textColor: Color? = nil; var onPreviewMedia: ((MessageMedia) -> Void)? = nil
    private var resolvedTextColor: Color { textColor ?? p.text }
    private var attributedContent: AttributedString {
        let baseColor = resolvedTextColor
        let hasBracket = text.utf8.contains(0x5B)
        if images.isEmpty && !hasBracket {
            var plain = AttributedString(text)
            plain.foregroundColor = baseColor
            return plain
        }
        var result = AttributedString()
        var referenced: Set<Int> = []
        func appendPlain(_ s: String) { guard !s.isEmpty else { return }; var seg = AttributedString(s); seg.foregroundColor = baseColor; result += seg }
        func appendLink(_ index: Int) { var seg = AttributedString(hub.t("inlineImageRef", ["n": index])); seg.link = URL(string: "pebble-img://\(index)"); seg.foregroundColor = linkColor; seg.underlineStyle = .single; seg.font = AppFont.font(.body, weight: .medium); result += seg }
        if hasBracket {
            let matches = scanInlineImageTokens(in: text)
            var cursor = text.startIndex
            for m in matches {
                guard let idx = m.number, idx >= 1, idx <= images.count else { continue }
                if m.range.lowerBound > cursor { appendPlain(String(text[cursor..<m.range.lowerBound])) }
                appendLink(idx)
                referenced.insert(idx)
                cursor = m.range.upperBound
            }
            if cursor < text.endIndex { appendPlain(String(text[cursor...])) }
        } else {
            appendPlain(text)
        }
        if !images.isEmpty { let unreferenced = (1...images.count).filter { !referenced.contains($0) }; if !unreferenced.isEmpty && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { if !text.hasSuffix(" ") && !text.hasSuffix("\n") { appendPlain(" ") }; for (pos, idx) in unreferenced.enumerated() { if pos > 0 { appendPlain(" ") }; appendLink(idx) } } }
        return result
    }
    var body: some View {
        HubSelectablePlainText(
            text: text,
            attributed: attributedContent,
            color: resolvedTextColor,
            onOpenURL: { url in
                if url.scheme == "pebble-img",
                   let host = url.host,
                   let idx = Int(host),
                   idx >= 1,
                   idx <= images.count { onPreviewMedia?(images[idx - 1]) }
            }
        ).tint(linkColor).environment(\.openURL, OpenURLAction { url in
            if url.scheme == "pebble-img",
               let host = url.host,
               let idx = Int(host),
               idx >= 1,
               idx <= images.count {
                onPreviewMedia?(images[idx - 1])
                return .handled
            }
            return .systemAction
        })
    }
}
func partitionMessageMedia(_ media: [MessageMedia]?) -> (images: [MessageMedia], files: [MessageMedia]) {
    guard let all = media, !all.isEmpty else { return ([], []) }
    var imgs: [MessageMedia] = []; var files: [MessageMedia] = []
    imgs.reserveCapacity(all.count)
    for m in all { if m.isImage { imgs.append(m) } else { files.append(m) } }
    return (imgs, files)
}
struct MessageMediaGrid: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var media: [MessageMedia]?
    var hideImages: Bool = false; var standalone: Bool = false; var onUserBubble: Bool = false; var onPreviewMedia: ((MessageMedia) -> Void)? = nil; var onOpenMediaInStage: ((MessageMedia) -> Void)? = nil
    var body: some View {
        let (rawImages, fileItems) = partitionMessageMedia(media); let imageItems = hideImages ? [] : rawImages
        if !imageItems.isEmpty {
            if standalone && imageItems.count == 1, let img = imageItems.first {
                let shape = RoundedRectangle(cornerRadius: 14, style: .continuous)
                Button { onPreviewMedia?(img) } label: {
                    AuthMediaImage(path: img.thumbURL(640), placeholderHeight: 160, contentMode: .fit)
                        .frame(maxWidth: 480, maxHeight: 360)
                        .clipShape(shape)
                        .overlay(shape.strokeBorder(p.s2, lineWidth: 1))
                }.buttonStyle(PressStyle()).accessibilityLabel(img.name ?? hub.t("imageAltFallback"))
            } else {
                let cols = imageItems.count == 1
                    ? [GridItem(.flexible())]
                    : [GridItem(.flexible(), spacing: 8), GridItem(.flexible(), spacing: 8)]
                let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
                LazyVGrid(columns: cols, spacing: 8) {
                    ForEach(imageItems) { img in
                        Button { onPreviewMedia?(img) } label: {
                            AuthMediaImage(path: img.thumbURL(480), placeholderHeight: standalone ? 140 : 120)
                                .frame(maxWidth: imageItems.count == 1 ? 280 : .infinity, minHeight: standalone ? 110 : nil, maxHeight: standalone ? 200 : 240)
                                .clipped()
                                .clipShape(shape)
                                .overlay { if standalone { shape.strokeBorder(p.s2, lineWidth: 1) } }
                        }.buttonStyle(PressStyle()).accessibilityLabel(img.name ?? hub.t("imageAltFallback"))
                    }
                }
            }
        }
        if !fileItems.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(fileItems) { file in FileAttachmentRow(file: file, onUserBubble: onUserBubble, onPreviewText: onPreviewMedia, onOpenInStage: onOpenMediaInStage) }
            }
        }
    }
}
struct FileAttachmentRow: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; var file: MessageMedia; var onUserBubble: Bool = false; var onPreviewText: ((MessageMedia) -> Void)? = nil; var onOpenInStage: ((MessageMedia) -> Void)? = nil; @State private var loading = false
    @State private var shareItem: HubExportedFileItem?
    @State private var errMsg = ""; private var displayName: String { let n = (file.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines); return n.isEmpty ? file.id : n }
    private var opensInStage: Bool { (file.isHTMLAttachment || file.isXlsxAttachment) && onOpenInStage != nil }
    private var opensImagePreview: Bool { !opensInStage && file.isImage && onPreviewText != nil }
    private var opensTextPreview: Bool { !opensInStage && !opensImagePreview && file.isPreviewableTextAttachment && onPreviewText != nil }
    private var activeBotId: String { (router.selected ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    private var canPin: Bool { !activeBotId.isEmpty && !file.id.hasPrefix("pending_") && !file.url.isEmpty }
    private var resolvedPinPath: String {
        let ws = (file.workspacePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !ws.isEmpty { return ws }
        return "artifacts/\(displayName)"
    }
    private var isPinned: Bool {
        guard canPin else { return false }
        return hub.isArtifactPinned(botId: activeBotId, path: resolvedPinPath)
    }
    private var sizeLabel: String {
        guard let bytes = file.size, bytes > 0 else { return "" }; return fastFormatByteCount(Int64(bytes))
    }
    var body: some View {
        let onDarkUserBubble = onUserBubble && p.dark
        let rowBg = onDarkUserBubble ? Color.black.opacity(0.22) : (onUserBubble ? Color.black.opacity(0.06) : p.s1)
        let titleFg = onDarkUserBubble ? Color.white : p.text
        let subFg = onDarkUserBubble ? Color.white.opacity(0.80) : p.mute
        let iconFg = onDarkUserBubble ? Color.white.opacity(0.88) : p.text2
        let leadingIcon = file.isXlsxAttachment ? "tablecells" : (opensInStage ? "doc.richtext" : (opensImagePreview ? "photo" : (opensTextPreview ? (file.isMarkdownAttachment ? "doc.richtext" : "doc.text") : "doc.fill")))
        let trailingIcon = opensInStage ? "arrow.up.right" : ((opensImagePreview || opensTextPreview) ? "eye" : "arrow.down.circle")
        let hintKey = opensInStage ? "stageOpenAction" : (opensImagePreview ? "imgPreviewTitle" : (opensTextPreview ? "attachmentPreview" : "openQuickLook"))
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 4) {
                Button {
                    if opensInStage {
                        onOpenInStage?(file)
                    } else if opensImagePreview || opensTextPreview {
                        onPreviewText?(file)
                    } else {
                        downloadAndShare()
                    }
                } label: {
                    HStack(spacing: 10) {
                        Image(systemName: leadingIcon).font(AppFont.font(.cardTitle)).foregroundStyle(iconFg).accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(displayName).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(titleFg).lineLimit(1).truncationMode(.middle)
                            if !sizeLabel.isEmpty { Text(sizeLabel).font(AppFont.font(.caption)).foregroundStyle(subFg) }
                        }
                        Spacer(minLength: 8)
                        if loading {
                            ProgressView().controlSize(platformProgressControlSize)
                        } else { Image(systemName: trailingIcon).font(AppFont.font(.cardTitle)).foregroundStyle(subFg).accessibilityHidden(true) }
                    }.padding(.horizontal, 12).padding(.vertical, 8).frame(minHeight: platformMinHitTarget).background(rowBg, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                }.buttonStyle(PressStyle()).accessibilityLabel(sizeLabel.isEmpty ? displayName : "\(displayName), \(sizeLabel)").accessibilityHint(hub.t(hintKey)).disabled(loading)

                if canPin {
                    Button {
                        togglePin()
                    } label: {
                        Image(systemName: isPinned ? "pin.fill" : "pin")
                            .font(AppFont.font(.secondary, weight: .medium))
                            .foregroundStyle(isPinned ? titleFg : subFg)
                            .hubTouchTarget()
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(hub.t(isPinned ? "unpinArtifact" : "pinToWorkspace"))
                    .help(hub.t(isPinned ? "unpinArtifact" : "pinToWorkspace"))
                }
            }
            if !errMsg.isEmpty { Text(errMsg).font(AppFont.font(.caption)).foregroundStyle(p.danger) }
        }
        .hubFileShareSheet($shareItem)
    }
    private func togglePin() {
        let bid = activeBotId
        guard !bid.isEmpty else { return }
        let ws = (file.workspacePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let currentlyPinned = isPinned
        Task {
            do {
                if currentlyPinned {
                    try await hub.unpinArtifact(botId: bid, path: resolvedPinPath)
                    hub.showToast(hub.t("artifactUnpinned"))
                } else if !ws.isEmpty {
                    _ = try await hub.pinArtifact(botId: bid, path: ws, title: displayName)
                    hub.showToast(hub.t("artifactPinned"))
                } else {
                    _ = try await hub.pinArtifact(botId: bid, mediaId: file.id, filename: displayName, title: displayName)
                    hub.showToast(hub.t("artifactPinned"))
                }
            } catch {
                hub.showToast(errText(error, hub.t("opFailed")))
            }
        }
    }
    private func downloadAndShare() {
        loading = true; errMsg = ""
        Task {
            do {
                let data = try await hub.fetchMediaData(file.url)
                if let item = try hubExportOrPrepareFileShare(data: data, fileId: file.id, filename: displayName) {
                    shareItem = item
                }
            } catch {
                ClientDiagnosticsLogger.shared.log("error", category: "media", "attachment download failed", fields: ["mediaId": file.id, "error": error.localizedDescription])
                errMsg = hub.t("downloadFailed")
            }
            loading = false
        }
    }
}
struct AuthMediaImage: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var path: String; var placeholderHeight: CGFloat = 120; var contentMode: ContentMode = .fill
    @State private var image: PlatformImage?
    private var cacheKey: String { "\(hub.baseURL)|\(path)" }
    var body: some View {
        let resolvedImage = image ?? AuthMediaImageCache.image(forKey: cacheKey)
        Group {
            if let resolvedImage {
                if contentMode == .fit {
                    Image(platform: resolvedImage).resizable().scaledToFit()
                } else {
                    Image(platform: resolvedImage).resizable().scaledToFill()
                }
            } else {
                RoundedRectangle(cornerRadius: 12, style: .continuous).fill(p.s1).frame(height: placeholderHeight)
                    .overlay { ProgressView() }
            }
        }
        .task(id: cacheKey) {
            if let cached = AuthMediaImageCache.image(forKey: cacheKey) { image = cached; return }
            image = nil; guard let data = try? await hub.fetchMediaData(path), !Task.isCancelled else { return }; let decoded = await decodePlatformImage(from: data, maxPixelSize: 1024); guard !Task.isCancelled else { return }
            if let decoded { AuthMediaImageCache.insert(decoded, forKey: cacheKey) }
            image = decoded
        }
    }
}
