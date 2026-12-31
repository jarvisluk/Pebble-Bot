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
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var msg: ChatMessage
    var soft: Color
    var bubbleText: Color? = nil
    var showCollabHeader: Bool = true
    var bubbleColor: Color? = nil
    var botId: String = ""
    var botName: String = ""
    var accentColor: Color? = nil
    var checkAccentColor: Color? = nil
    var checkOnAccentColor: Color? = nil
    var parentColorHex: String? = nil
    var inSidebar: Bool = false
    var hasLaterTurn: Bool = false
    var isBotBusy: Bool = false
    var inferredRead: Bool = false
    var deliveryStatus: UserMessageDeliveryStatus? = nil
    var showDeliveryStatus: Bool = true
    var isExpanded: Bool = false
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil
    var onReply: ((ChatMessage, String?) -> Void)? = nil
    var onForward: ((ChatMessage) -> Void)? = nil
    var onStartMultiSelect: ((ChatMessage) -> Void)? = nil
    var onOpenMergedForward: ((ChatMessage) -> Void)? = nil
    var multiSelectMode: Bool = false
    var isSelected: Bool = false
    var onToggleSelect: ((ChatMessage) -> Void)? = nil
    var onSelectText: ((ChatMessage) -> Void)? = nil
    var onJumpToMessage: ((String) -> Void)? = nil
    var onToggleExpand: (() -> Void)? = nil
    var onRetryFailed: ((ChatMessage) -> Void)? = nil
    var onDeleteFailed: ((ChatMessage) -> Void)? = nil
    var onSteerQueued: ((ChatMessage) -> Void)? = nil
    var onDeleteQueued: ((ChatMessage) -> Void)? = nil
    var steerQueuedLabel: String? = nil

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
    private var resolvedCheckAccentColor: Color { checkAccentColor ?? resolvedAccentColor }
    private var resolvedCheckOnAccentColor: Color { checkOnAccentColor ?? p.onAccent }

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

    private var actionConfig: MessageBubbleActionConfig {
        MessageBubbleActionConfig(
            botId: botId,
            isBotBusy: isBotBusy,
            multiSelectMode: multiSelectMode,
            steerQueuedLabel: steerQueuedLabel,
            onReply: onReply,
            onForward: onForward,
            onStartMultiSelect: onStartMultiSelect,
            onSelectText: onSelectText,
            onRetryFailed: onRetryFailed,
            onDeleteFailed: onDeleteFailed,
            onSteerQueued: onSteerQueued,
            onDeleteQueued: onDeleteQueued
        )
    }

    var body: some View {
        let hPad: CGFloat = inSidebar ? 12 : (compact ? 14 : 16)
        let vPad: CGFloat = inSidebar ? 9 : 10
        let radius: CGFloat = 20
        switch msg.role {
        case "user":
            UserMessageBubbleView(
                msg: msg,
                soft: soft,
                bubbleText: bubbleText,
                botId: botId,
                resolvedBotName: resolvedBotName,
                resolvedAccentColor: resolvedAccentColor,
                resolvedCheckAccentColor: resolvedCheckAccentColor,
                resolvedCheckOnAccentColor: resolvedCheckOnAccentColor,
                inSidebar: inSidebar,
                inferredRead: inferredRead,
                deliveryStatus: deliveryStatus,
                showDeliveryStatus: showDeliveryStatus,
                isExpanded: isExpanded,
                hPad: hPad,
                vPad: vPad,
                radius: radius,
                multiSelectMode: multiSelectMode,
                isSelected: isSelected,
                actionConfig: actionConfig,
                onPreviewMedia: onPreviewMedia,
                onOpenMergedForward: onOpenMergedForward,
                onToggleSelect: onToggleSelect,
                onJumpToMessage: onJumpToMessage,
                onToggleExpand: onToggleExpand,
                onRetryFailed: onRetryFailed
            )
        case "assistant":
            AssistantMessageBubbleView(
                msg: msg,
                botId: botId,
                resolvedBotName: resolvedBotName,
                resolvedAccentColor: resolvedAccentColor,
                resolvedCheckAccentColor: resolvedCheckAccentColor,
                resolvedCheckOnAccentColor: resolvedCheckOnAccentColor,
                inSidebar: inSidebar,
                hasLaterTurn: hasLaterTurn,
                isBotBusy: isBotBusy,
                isExpanded: isExpanded,
                hPad: hPad,
                vPad: vPad,
                radius: radius,
                multiSelectMode: multiSelectMode,
                isSelected: isSelected,
                actionConfig: actionConfig,
                onPreviewMedia: onPreviewMedia,
                onToggleSelect: onToggleSelect,
                onJumpToMessage: onJumpToMessage,
                onToggleExpand: onToggleExpand
            )
        case "agent_reply":
            AgentReplyMessageRowView(
                msg: msg,
                botId: botId,
                inSidebar: inSidebar,
                hPad: hPad,
                vPad: vPad,
                radius: radius,
                actionConfig: actionConfig,
                onPreviewMedia: onPreviewMedia
            )
        case "bot_out", "bot_in":
            PeerCollabMessageBubbleView(
                msg: msg,
                botId: botId,
                showCollabHeader: showCollabHeader,
                bubbleColor: bubbleColor,
                inSidebar: inSidebar,
                hPad: hPad,
                vPad: vPad,
                radius: radius,
                onPreviewMedia: onPreviewMedia
            )
        case "stage":
            StageMessageRowView(
                msg: msg,
                botId: botId,
                parentColorHex: parentColorHex,
                inSidebar: inSidebar
            )
        case "card":
            CardMessageRowView(
                msg: msg,
                botId: botId,
                inSidebar: inSidebar
            )
        case "context_rotation":
            ContextRotationDivider(msg: msg, botId: botId, inSidebar: inSidebar)
        default:
            SystemMessageBubbleView(
                msg: msg,
                botId: botId,
                inSidebar: inSidebar,
                hPad: hPad,
                vPad: vPad,
                radius: radius
            )
        }
    }
}

private struct MessageBubbleActionConfig {
    let botId: String
    let isBotBusy: Bool
    let multiSelectMode: Bool
    let steerQueuedLabel: String?
    let onReply: ((ChatMessage, String?) -> Void)?
    let onForward: ((ChatMessage) -> Void)?
    let onStartMultiSelect: ((ChatMessage) -> Void)?
    let onSelectText: ((ChatMessage) -> Void)?
    let onRetryFailed: ((ChatMessage) -> Void)?
    let onDeleteFailed: ((ChatMessage) -> Void)?
    let onSteerQueued: ((ChatMessage) -> Void)?
    let onDeleteQueued: ((ChatMessage) -> Void)?

    @MainActor
    func makeCallbacks(
        msg: ChatMessage,
        hub: HubStore,
        copyable: Bool = true,
        hasBody: Bool? = nil,
        onViewSubsession: (() -> Void)? = nil,
        viewSubsessionSubtitle: String? = nil
    ) -> MessageActionCallbacks? {
        if multiSelectMode { return nil }
        let resolvedSteerLabel = steerQueuedLabel ?? ((isBotBusy && hub.bot(for: botId)?.supportsSteer != true) ? hub.t("sendSteerQueuedFront") : hub.t("queueSteerNow"))
        return MessageBubble.buildActionCallbacks(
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
}

private struct MultiSelectCheckCircle: View {
    @Environment(\.palette) private var p
    let isSelected: Bool
    let accentColor: Color
    let onAccentColor: Color

    var body: some View {
        ZStack {
            Circle()
                .fill(isSelected ? accentColor : p.page)
            Circle()
                .strokeBorder(isSelected ? accentColor : p.s3, lineWidth: 1.5)
            if isSelected {
                Image(systemName: "checkmark")
                    .font(AppFont.font(.caption, weight: .bold))
                    .foregroundStyle(onAccentColor)
            }
        }
        .frame(width: 22, height: 22)
        .accessibilityHidden(true)
    }
}

private struct MessageBubbleSelectableModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let msg: ChatMessage
    let multiSelectMode: Bool
    let isSelected: Bool
    let checkAccentColor: Color
    let checkOnAccentColor: Color
    let onToggleSelect: ((ChatMessage) -> Void)?

    @ViewBuilder func body(content: Content) -> some View {
        if multiSelectMode && msg.isForwardable {
            HStack(alignment: .top, spacing: 10) {
                MultiSelectCheckCircle(
                    isSelected: isSelected,
                    accentColor: checkAccentColor,
                    onAccentColor: checkOnAccentColor
                )
                .padding(.top, 9)
                content
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .allowsHitTesting(false)
                    .environment(\.chatMultiSelectActive, true)
            }
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .topLeading)
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(isSelected ? p.sel : Color.clear)
            )
            .hubMultiSelectRowTap {
                onToggleSelect?(msg)
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel(hub.t("msgMultiSelectToggle"))
            .accessibilityValue(isSelected ? "selected" : "unselected")
            .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : [.isButton])
            .accessibilityIdentifier("chat.select.row.\(msg.id)")
        } else {
            content
        }
    }
}

private struct UserBubbleResolvedData {
    let fwdParts: ForwardedMessageParts
    let isStructuredFwd: Bool
    let isMergedFwd: Bool
    let fwdImages: [MessageMedia]
    let fwdFiles: [MessageMedia]
    let commentImages: [MessageMedia]
    let commentFiles: [MessageMedia]
    let legacyImages: [MessageMedia]
    let legacyFiles: [MessageMedia]
    let hasFwdText: Bool
    let hasCommentText: Bool
    let hasStructuredComment: Bool
    let hasBody: Bool
    let showBubble: Bool
    let topImages: [MessageMedia]
    let isSending: Bool
    let isFailed: Bool
    let isAcceptedQueued: Bool
    let isAcceptedDurablePending: Bool

    init(msg: ChatMessage) {
        let parts = MessageForwardLogic.resolveForwardedMessageParts(msg)
        let structured = parts.isStructured
        let merged = parts.isMerged
        let (fImgs, fFiles) = (structured && !merged && !parts.forwardedMedia.isEmpty) ? partitionMessageMedia(parts.forwardedMedia) : ([], [])
        let (cImgs, cFiles) = (structured && !parts.commentMedia.isEmpty) ? partitionMessageMedia(parts.commentMedia) : ([], [])
        let (lImgs, lFiles) = (!structured) ? partitionMessageMedia(msg.media) : ([], [])
        // resolveForwardedMessageParts already trims forwardedText and commentText.
        let fwdText = structured && !merged && !parts.forwardedText.isEmpty
        let commentText = structured && !parts.commentText.isEmpty
        let structuredComment = structured && (commentText || !parts.commentMedia.isEmpty)
        let bodyPresent = structured ? (fwdText || commentText) : !fastTrimWhitespace(msg.body).isEmpty
        let bubbleVisible = merged
            ? true
            : structured
                ? (structuredComment || fwdText || !fFiles.isEmpty || msg.replyTo != nil)
                : (bodyPresent || !lFiles.isEmpty || msg.replyTo != nil)
        let topImgs = merged ? cImgs : (structured ? (structuredComment ? cImgs : fImgs) : lImgs)

        self.fwdParts = parts
        self.isStructuredFwd = structured
        self.isMergedFwd = merged
        self.fwdImages = fImgs
        self.fwdFiles = fFiles
        self.commentImages = cImgs
        self.commentFiles = cFiles
        self.legacyImages = lImgs
        self.legacyFiles = lFiles
        self.hasFwdText = fwdText
        self.hasCommentText = commentText
        self.hasStructuredComment = structuredComment
        self.hasBody = bodyPresent
        self.showBubble = bubbleVisible
        self.topImages = topImgs
        self.isSending = msg.sendStatus == .sending
        self.isFailed = msg.sendStatus == .failed
        self.isAcceptedQueued = msg.sendStatus == .acceptedQueued
        self.isAcceptedDurablePending = msg.sendStatus == .acceptedDurablePending
    }
}

private struct UserFailedRetryButton: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let msg: ChatMessage
    let onRetryFailed: ((ChatMessage) -> Void)?

    var body: some View {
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
}

private struct UserMessageBubbleView: View {
    @Environment(HubStore.self) private var hub
    let msg: ChatMessage
    let soft: Color
    let bubbleText: Color?
    let botId: String
    let resolvedBotName: String
    let resolvedAccentColor: Color
    let resolvedCheckAccentColor: Color
    let resolvedCheckOnAccentColor: Color
    let inSidebar: Bool
    let inferredRead: Bool
    let deliveryStatus: UserMessageDeliveryStatus?
    let showDeliveryStatus: Bool
    let isExpanded: Bool
    let hPad: CGFloat
    let vPad: CGFloat
    let radius: CGFloat
    let multiSelectMode: Bool
    let isSelected: Bool
    let actionConfig: MessageBubbleActionConfig
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onOpenMergedForward: ((ChatMessage) -> Void)?
    let onToggleSelect: ((ChatMessage) -> Void)?
    let onJumpToMessage: ((String) -> Void)?
    let onToggleExpand: (() -> Void)?
    let onRetryFailed: ((ChatMessage) -> Void)?

    var body: some View {
        let data = UserBubbleResolvedData(msg: msg)
        let actions = actionConfig.makeCallbacks(msg: msg, hub: hub, hasBody: data.hasBody)
        VStack(alignment: .trailing, spacing: 6) {
            if !data.showBubble, let fwd = msg.forwardedFrom {
                MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true)
                    .padding(.trailing, 4)
            }
            if !data.topImages.isEmpty {
                UserTopImagesRowView(
                    msg: msg,
                    images: data.topImages,
                    inSidebar: inSidebar,
                    isFailedWithoutBubble: data.isFailed && !data.showBubble,
                    isSending: data.isSending,
                    actions: actions,
                    onPreviewMedia: onPreviewMedia,
                    onRetryFailed: onRetryFailed
                )
            }
            if data.showBubble {
                UserBubbleSurfaceView(
                    msg: msg,
                    data: data,
                    soft: soft,
                    bubbleText: bubbleText,
                    botId: botId,
                    resolvedBotName: resolvedBotName,
                    resolvedAccentColor: resolvedAccentColor,
                    inSidebar: inSidebar,
                    isExpanded: isExpanded,
                    hPad: hPad,
                    vPad: vPad,
                    radius: radius,
                    actions: actions,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMergedForward: onOpenMergedForward,
                    onJumpToMessage: onJumpToMessage,
                    onToggleExpand: onToggleExpand,
                    onRetryFailed: onRetryFailed
                )
            }
            if data.isFailed || showDeliveryStatus {
                UserMessageDeliveryStatusView(
                    msg: msg,
                    isSending: data.isSending,
                    isFailed: data.isFailed,
                    isAcceptedQueued: data.isAcceptedQueued,
                    isAcceptedDurablePending: data.isAcceptedDurablePending,
                    inferredRead: inferredRead,
                    deliveryStatus: deliveryStatus,
                    onRetryFailed: onRetryFailed
                )
            }
        }
        .modifier(MessageBubbleSelectableModifier(
            msg: msg,
            multiSelectMode: multiSelectMode,
            isSelected: isSelected,
            checkAccentColor: resolvedCheckAccentColor,
            checkOnAccentColor: resolvedCheckOnAccentColor,
            onToggleSelect: onToggleSelect
        ))
    }
}

private struct UserTopImagesRowView: View {
    @Environment(\.hubCompact) private var compact
    let msg: ChatMessage
    let images: [MessageMedia]
    let inSidebar: Bool
    let isFailedWithoutBubble: Bool
    let isSending: Bool
    let actions: MessageActionCallbacks?
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onRetryFailed: ((ChatMessage) -> Void)?

    var body: some View {
        ChatBubbleRowLayout(
            alignment: .trailing,
            maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: true),
            maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
        ) {
            HStack(alignment: .center, spacing: 4) {
                if isFailedWithoutBubble {
                    UserFailedRetryButton(msg: msg, onRetryFailed: onRetryFailed)
                }
                UserImageThumbStrip(
                    images: images,
                    alignment: .trailing,
                    inSidebar: inSidebar,
                    compactFit: isFailedWithoutBubble,
                    onPreviewMedia: onPreviewMedia
                )
                .opacity(isSending ? 0.78 : 1.0)
            }
        }
        .hubMessageBubbleContextMenu(
            onReply: actions?.onReply,
            onForward: actions?.onForward,
            onStartMultiSelect: actions?.onStartMultiSelect,
            onCopy: actions?.onCopy,
            onSelectText: actions?.onSelectText,
            onRetry: actions?.onRetry,
            onDeleteFailed: actions?.onDeleteFailed,
            onSteerQueued: actions?.onSteerQueued,
            steerQueuedLabel: actions?.steerQueuedLabel,
            onDeleteQueued: actions?.onDeleteQueued
        )
    }
}

private struct UserBubbleSurfaceView: View {
    @Environment(\.hubCompact) private var compact
    let msg: ChatMessage
    let data: UserBubbleResolvedData
    let soft: Color
    let bubbleText: Color?
    let botId: String
    let resolvedBotName: String
    let resolvedAccentColor: Color
    let inSidebar: Bool
    let isExpanded: Bool
    let hPad: CGFloat
    let vPad: CGFloat
    let radius: CGFloat
    let actions: MessageActionCallbacks?
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onOpenMergedForward: ((ChatMessage) -> Void)?
    let onJumpToMessage: ((String) -> Void)?
    let onToggleExpand: (() -> Void)?
    let onRetryFailed: ((ChatMessage) -> Void)?

    private var contentView: UserBubbleContentView {
        UserBubbleContentView(
            msg: msg,
            data: data,
            soft: soft,
            bubbleText: bubbleText,
            botId: botId,
            resolvedBotName: resolvedBotName,
            resolvedAccentColor: resolvedAccentColor,
            inSidebar: inSidebar,
            isExpanded: isExpanded,
            actions: actions,
            onPreviewMedia: onPreviewMedia,
            onOpenMergedForward: onOpenMergedForward,
            onJumpToMessage: onJumpToMessage,
            onToggleExpand: onToggleExpand
        )
    }

    var body: some View {
        if data.isFailed {
            ChatBubbleRowLayout(
                alignment: .trailing,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: true),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                HStack(alignment: .center, spacing: 4) {
                    UserFailedRetryButton(msg: msg, onRetryFailed: onRetryFailed)
                    contentView
                        .padding(.horizontal, hPad)
                        .padding(.vertical, vPad)
                        .background(RoundedRectangle(cornerRadius: radius, style: .continuous).fill(soft))
                }
            }
            .hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onRetry: actions?.onRetry, onDeleteFailed: actions?.onDeleteFailed, onSteerQueued: actions?.onSteerQueued, steerQueuedLabel: actions?.steerQueuedLabel, onDeleteQueued: actions?.onDeleteQueued)
            .accessibilityIdentifier("chat.message.user")
        } else if data.isAcceptedQueued {
            ChatBubbleRowLayout(
                alignment: .trailing,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: true),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                contentView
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
                contentView
            }
            .opacity(data.isSending ? 0.78 : 1.0)
            .hubMessageBubbleContextMenu(onReply: actions?.onReply, onForward: actions?.onForward, onStartMultiSelect: actions?.onStartMultiSelect, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText, onRetry: actions?.onRetry, onDeleteFailed: actions?.onDeleteFailed, onSteerQueued: actions?.onSteerQueued, steerQueuedLabel: actions?.steerQueuedLabel, onDeleteQueued: actions?.onDeleteQueued)
            .accessibilityIdentifier("chat.message.user")
        }
    }
}

private struct UserBubbleContentView: View {
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact
    let msg: ChatMessage
    let data: UserBubbleResolvedData
    let soft: Color
    let bubbleText: Color?
    let botId: String
    let resolvedBotName: String
    let resolvedAccentColor: Color
    let inSidebar: Bool
    let isExpanded: Bool
    let actions: MessageActionCallbacks?
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onOpenMergedForward: ((ChatMessage) -> Void)?
    let onJumpToMessage: ((String) -> Void)?
    let onToggleExpand: (() -> Void)?

    var body: some View {
        let resolvedUserText = bubbleText ?? (p.dark ? Color.white : p.text)
        let foldTargetText = data.isStructuredFwd ? (data.hasStructuredComment ? data.fwdParts.commentText : data.fwdParts.forwardedText) : msg.body
        let foldTargetHasText = data.isStructuredFwd ? (data.hasStructuredComment ? data.hasCommentText : data.hasFwdText) : data.hasBody
        let canFold = foldTargetHasText && ChatBubbleFold.shouldCollapse(role: msg.role, text: foldTargetText)
        let openMediaAction: (MessageMedia) -> Void = { m in
            let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
            router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact)
        }
        Group {
            if data.isMergedFwd, let fwd = msg.forwardedFrom {
                UserMergedForwardBubbleContent(
                    msg: msg,
                    fwd: fwd,
                    data: data,
                    botId: botId,
                    resolvedAccentColor: resolvedAccentColor,
                    resolvedUserText: resolvedUserText,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: openMediaAction,
                    onOpenMergedForward: onOpenMergedForward
                )
            } else if data.isStructuredFwd, data.hasStructuredComment, let fwd = msg.forwardedFrom {
                UserCommentedForwardBubbleContent(
                    fwd: fwd,
                    data: data,
                    soft: soft,
                    botId: botId,
                    resolvedAccentColor: resolvedAccentColor,
                    resolvedUserText: resolvedUserText,
                    inSidebar: inSidebar,
                    canFold: canFold,
                    isExpanded: isExpanded,
                    onToggleExpand: onToggleExpand,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: openMediaAction
                )
            } else if data.isStructuredFwd {
                UserPlainForwardBubbleContent(
                    msg: msg,
                    data: data,
                    soft: soft,
                    botId: botId,
                    resolvedBotName: resolvedBotName,
                    resolvedAccentColor: resolvedAccentColor,
                    resolvedUserText: resolvedUserText,
                    canFold: canFold,
                    isExpanded: isExpanded,
                    onToggleExpand: onToggleExpand,
                    onJumpToMessage: onJumpToMessage,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: openMediaAction
                )
            } else {
                UserStandardBubbleContent(
                    msg: msg,
                    data: data,
                    soft: soft,
                    botId: botId,
                    resolvedBotName: resolvedBotName,
                    resolvedAccentColor: resolvedAccentColor,
                    resolvedUserText: resolvedUserText,
                    canFold: canFold,
                    isExpanded: isExpanded,
                    onToggleExpand: onToggleExpand,
                    onJumpToMessage: onJumpToMessage,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: openMediaAction
                )
            }
        }
        .environment(\.messageActionCallbacks, actions)
    }
}

private struct UserInlineOrPlainTextView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let text: String
    let images: [MessageMedia]
    let botId: String
    let textColor: Color
    let onPreviewMedia: ((MessageMedia) -> Void)?

    var body: some View {
        if !images.isEmpty {
            let linkIdx = hub.botIndex(for: botId) ?? 0
            let linkBot = hub.bot(for: botId)
            let linkColor = p.dark ? textColor : p.botCollab(botId, linkIdx, custom: linkBot?.color).ink
            UserMessageInlineText(
                text: text,
                images: images,
                linkColor: linkColor,
                textColor: textColor,
                onPreviewMedia: onPreviewMedia
            )
        } else {
            HubSelectablePlainText(text: text, color: textColor)
        }
    }
}

private struct UserFoldableTextView: View {
    @Environment(\.palette) private var p
    let text: String
    let images: [MessageMedia]
    let botId: String
    let textColor: Color
    let canFold: Bool
    let isExpanded: Bool
    let fadeColor: Color
    let accessibilityId: String?
    let onToggleExpand: (() -> Void)?
    let onPreviewMedia: ((MessageMedia) -> Void)?

    var body: some View {
        if canFold {
            let toggleColor = p.dark ? textColor : textColor.opacity(0.76)
            let underlineColor = textColor.opacity(p.dark ? 0.58 : 0.42)
            CollapsibleBubbleBody(
                isExpanded: isExpanded,
                fadeColor: fadeColor,
                toggleColor: toggleColor,
                underlineColor: underlineColor,
                onToggle: onToggleExpand
            ) {
                UserInlineOrPlainTextView(
                    text: text,
                    images: images,
                    botId: botId,
                    textColor: textColor,
                    onPreviewMedia: onPreviewMedia
                )
                .modifier(OptionalAccessibilityIdentifierModifier(identifier: accessibilityId))
            }
        } else {
            UserInlineOrPlainTextView(
                text: text,
                images: images,
                botId: botId,
                textColor: textColor,
                onPreviewMedia: onPreviewMedia
            )
            .modifier(OptionalAccessibilityIdentifierModifier(identifier: accessibilityId))
        }
    }
}

private struct OptionalAccessibilityIdentifierModifier: ViewModifier {
    let identifier: String?

    @ViewBuilder func body(content: Content) -> some View {
        if let identifier {
            content.accessibilityIdentifier(identifier)
        } else {
            content
        }
    }
}

private struct UserMergedForwardBubbleContent: View {
    let msg: ChatMessage
    let fwd: MessageForwardedFrom
    let data: UserBubbleResolvedData
    let botId: String
    let resolvedAccentColor: Color
    let resolvedUserText: Color
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onOpenMediaInStage: (MessageMedia) -> Void
    let onOpenMergedForward: ((ChatMessage) -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            MergedForwardCardView(
                forwardedFrom: fwd,
                parts: data.fwdParts,
                accentColor: resolvedAccentColor,
                onOpen: onOpenMergedForward != nil ? { onOpenMergedForward?(msg) } : nil
            )
            if data.hasCommentText {
                UserInlineOrPlainTextView(
                    text: data.fwdParts.commentText,
                    images: data.commentImages,
                    botId: botId,
                    textColor: resolvedUserText,
                    onPreviewMedia: onPreviewMedia
                )
                .accessibilityIdentifier("chat.message.forwardedComment")
            }
            if !data.commentFiles.isEmpty {
                MessageMediaGrid(
                    media: data.commentFiles,
                    hideImages: true,
                    onUserBubble: true,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: onOpenMediaInStage
                )
            }
        }
    }
}

private struct UserCommentedForwardBubbleContent: View {
    @Environment(\.palette) private var p
    let fwd: MessageForwardedFrom
    let data: UserBubbleResolvedData
    let soft: Color
    let botId: String
    let resolvedAccentColor: Color
    let resolvedUserText: Color
    let inSidebar: Bool
    let canFold: Bool
    let isExpanded: Bool
    let onToggleExpand: (() -> Void)?
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onOpenMediaInStage: (MessageMedia) -> Void

    var body: some View {
        let onDarkUserBubble = p.dark
        let cardFill = onDarkUserBubble ? Color.black.opacity(0.22) : Color.black.opacity(0.06)
        let cardBar = onDarkUserBubble ? Color.white.opacity(0.85) : resolvedAccentColor
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .top, spacing: 8) {
                RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                    .fill(cardBar)
                    .frame(width: 2.5)
                VStack(alignment: .leading, spacing: 6) {
                    MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true)
                    if data.hasFwdText {
                        HubSelectablePlainText(text: data.fwdParts.forwardedText, color: resolvedUserText)
                    }
                    if !data.fwdImages.isEmpty {
                        UserImageThumbStrip(images: data.fwdImages, alignment: .leading, inSidebar: inSidebar, onPreviewMedia: onPreviewMedia)
                    }
                    if !data.fwdFiles.isEmpty {
                        MessageMediaGrid(
                            media: data.fwdFiles,
                            hideImages: true,
                            onUserBubble: true,
                            onPreviewMedia: onPreviewMedia,
                            onOpenMediaInStage: onOpenMediaInStage
                        )
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .background(cardFill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .accessibilityIdentifier("chat.message.forwardedCard")

            if data.hasCommentText {
                UserFoldableTextView(
                    text: data.fwdParts.commentText,
                    images: data.commentImages,
                    botId: botId,
                    textColor: resolvedUserText,
                    canFold: canFold,
                    isExpanded: isExpanded,
                    fadeColor: soft,
                    accessibilityId: "chat.message.forwardedComment",
                    onToggleExpand: onToggleExpand,
                    onPreviewMedia: onPreviewMedia
                )
            }
            if !data.commentFiles.isEmpty {
                MessageMediaGrid(
                    media: data.commentFiles,
                    hideImages: true,
                    onUserBubble: true,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: onOpenMediaInStage
                )
            }
        }
    }
}

private struct UserPlainForwardBubbleContent: View {
    let msg: ChatMessage
    let data: UserBubbleResolvedData
    let soft: Color
    let botId: String
    let resolvedBotName: String
    let resolvedAccentColor: Color
    let resolvedUserText: Color
    let canFold: Bool
    let isExpanded: Bool
    let onToggleExpand: (() -> Void)?
    let onJumpToMessage: ((String) -> Void)?
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onOpenMediaInStage: (MessageMedia) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let fwd = msg.forwardedFrom {
                MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true)
            }
            if let reply = msg.replyTo {
                MessageReplyReferenceCard(reply: reply, botName: resolvedBotName, accentColor: resolvedAccentColor, onUserBubble: true, onJump: onJumpToMessage)
            }
            if data.hasFwdText {
                UserFoldableTextView(
                    text: data.fwdParts.forwardedText,
                    images: [],
                    botId: botId,
                    textColor: resolvedUserText,
                    canFold: canFold,
                    isExpanded: isExpanded,
                    fadeColor: soft,
                    accessibilityId: nil,
                    onToggleExpand: onToggleExpand,
                    onPreviewMedia: onPreviewMedia
                )
            }
            if !data.fwdFiles.isEmpty {
                MessageMediaGrid(
                    media: data.fwdFiles,
                    hideImages: true,
                    onUserBubble: true,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: onOpenMediaInStage
                )
            }
        }
    }
}

private struct UserStandardBubbleContent: View {
    let msg: ChatMessage
    let data: UserBubbleResolvedData
    let soft: Color
    let botId: String
    let resolvedBotName: String
    let resolvedAccentColor: Color
    let resolvedUserText: Color
    let canFold: Bool
    let isExpanded: Bool
    let onToggleExpand: (() -> Void)?
    let onJumpToMessage: ((String) -> Void)?
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onOpenMediaInStage: (MessageMedia) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let fwd = msg.forwardedFrom {
                MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: true)
            }
            if let reply = msg.replyTo {
                MessageReplyReferenceCard(reply: reply, botName: resolvedBotName, accentColor: resolvedAccentColor, onUserBubble: true, onJump: onJumpToMessage)
            }
            if data.hasBody {
                UserFoldableTextView(
                    text: msg.body,
                    images: data.legacyImages,
                    botId: botId,
                    textColor: resolvedUserText,
                    canFold: canFold,
                    isExpanded: isExpanded,
                    fadeColor: soft,
                    accessibilityId: nil,
                    onToggleExpand: onToggleExpand,
                    onPreviewMedia: onPreviewMedia
                )
            }
            if !data.legacyFiles.isEmpty {
                MessageMediaGrid(
                    media: data.legacyFiles,
                    hideImages: true,
                    onUserBubble: true,
                    onPreviewMedia: onPreviewMedia,
                    onOpenMediaInStage: onOpenMediaInStage
                )
            }
        }
    }
}

private struct UserMessageDeliveryStatusView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let msg: ChatMessage
    let isSending: Bool
    let isFailed: Bool
    let isAcceptedQueued: Bool
    let isAcceptedDurablePending: Bool
    let inferredRead: Bool
    let deliveryStatus: UserMessageDeliveryStatus?
    let onRetryFailed: ((ChatMessage) -> Void)?

    var body: some View {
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
            }
            .padding(.trailing, 4)
            .frame(maxWidth: .infinity, alignment: .trailing)
            .accessibilityElement(children: .combine)
        }
    }
}

private struct AssistantMessageBubbleView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.hubCompact) private var compact
    let msg: ChatMessage
    let botId: String
    let resolvedBotName: String
    let resolvedAccentColor: Color
    let resolvedCheckAccentColor: Color
    let resolvedCheckOnAccentColor: Color
    let inSidebar: Bool
    let hasLaterTurn: Bool
    let isBotBusy: Bool
    let isExpanded: Bool
    let hPad: CGFloat
    let vPad: CGFloat
    let radius: CGFloat
    let multiSelectMode: Bool
    let isSelected: Bool
    let actionConfig: MessageBubbleActionConfig
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onToggleSelect: ((ChatMessage) -> Void)?
    let onJumpToMessage: ((String) -> Void)?
    let onToggleExpand: (() -> Void)?

    var body: some View {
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
        let subtaskOrigin = MessageBubble.resolveSubtaskOrigin(msg: msg, liveTask: subtaskLiveTask)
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
        let interruptedHint: String = {
            let reason = (msg.interruptedReason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard msg.interrupted == true || !reason.isEmpty else { return "" }
            switch reason {
            case "host_offline": return hub.t("msgStreamInterruptedHostOffline")
            case "hub_restart": return hub.t("msgStreamInterruptedRestart")
            default: return hub.t("msgStreamInterrupted")
            }
        }()
        let actions = actionConfig.makeCallbacks(msg: msg, hub: hub, onViewSubsession: viewSubsessionCb, viewSubsessionSubtitle: subtaskOrigin?.subtitle)
        let showBubble = isRoutine || msg.forwardedFrom != nil || msg.replyTo != nil || hasBody || !assistantFiles.isEmpty || (!hasImages && (!meta.isEmpty || !modelFallbackHint.isEmpty || !interruptedHint.isEmpty || subtaskOrigin != nil))

        VStack(alignment: .leading, spacing: 6) {
            if showBubble {
                AssistantBubbleCardView(
                    msg: msg,
                    targetBotId: targetBotId,
                    resolvedBotName: resolvedBotName,
                    resolvedAccentColor: resolvedAccentColor,
                    displayBody: displayBody,
                    assistantFiles: assistantFiles,
                    hasImages: hasImages,
                    meta: meta,
                    modelFallbackHint: modelFallbackHint,
                    interruptedHint: interruptedHint,
                    hasSubtaskCue: subtaskOrigin != nil,
                    inSidebar: inSidebar,
                    isExpanded: isExpanded,
                    hPad: hPad,
                    vPad: vPad,
                    radius: radius,
                    actions: actions,
                    onPreviewMedia: onPreviewMedia,
                    onJumpToMessage: onJumpToMessage,
                    onToggleExpand: onToggleExpand
                )
            }
            if hasImages {
                AssistantStandaloneImagesView(
                    assistantImages: assistantImages,
                    meta: meta,
                    modelFallbackHint: modelFallbackHint,
                    interruptedHint: interruptedHint,
                    hasSubtaskCue: subtaskOrigin != nil,
                    inSidebar: inSidebar,
                    actions: actions,
                    onPreviewMedia: onPreviewMedia
                )
            }
            if let nextSteps = msg.nextSteps {
                HStack {
                    NextStepCardView(card: nextSteps, botId: targetBotId, messageId: msg.id, inSidebar: inSidebar, hasLaterTurn: hasLaterTurn, isBotBusy: isBotBusy)
                    Spacer(minLength: 0)
                }
            }
        }
        .modifier(MessageBubbleSelectableModifier(
            msg: msg,
            multiSelectMode: multiSelectMode,
            isSelected: isSelected,
            checkAccentColor: resolvedCheckAccentColor,
            checkOnAccentColor: resolvedCheckOnAccentColor,
            onToggleSelect: onToggleSelect
        ))
    }
}

private struct AssistantMarkdownBodyView: View {
    let role: String
    let originHost: String?
    let displayBody: String
    let isExpanded: Bool
    let onToggleExpand: (() -> Void)?

    var body: some View {
        let canFold = ChatBubbleFold.shouldCollapse(role: role, text: displayBody)
        if canFold {
            CollapsibleAssistantBody(isExpanded: isExpanded, onToggle: onToggleExpand) {
                MarkdownText(text: displayBody)
                    .environment(\.markdownMessageContext, MarkdownMessageContext(role: role, originHost: originHost))
            }
        } else {
            MarkdownText(text: displayBody)
                .environment(\.markdownMessageContext, MarkdownMessageContext(role: role, originHost: originHost))
        }
    }
}

private struct AssistantBubbleCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact
    let msg: ChatMessage
    let targetBotId: String
    let resolvedBotName: String
    let resolvedAccentColor: Color
    let displayBody: String
    let assistantFiles: [MessageMedia]
    let hasImages: Bool
    let meta: [String]
    let modelFallbackHint: String
    let interruptedHint: String
    let hasSubtaskCue: Bool
    let inSidebar: Bool
    let isExpanded: Bool
    let hPad: CGFloat
    let vPad: CGFloat
    let radius: CGFloat
    let actions: MessageActionCallbacks?
    let onPreviewMedia: ((MessageMedia) -> Void)?
    let onJumpToMessage: ((String) -> Void)?
    let onToggleExpand: (() -> Void)?

    var body: some View {
        ChatBubbleSurface(alignment: .leading, inSidebar: inSidebar, fill: p.card, cornerRadius: radius, hPad: hPad, vPad: vPad) {
            VStack(alignment: .leading, spacing: 6) {
                if let from = msg.from, from.hasPrefix("routine:") {
                    Text(hub.t("routineReceiptFrom", ["name": String(from.dropFirst(8))]))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.accent)
                }
                if let fwd = msg.forwardedFrom {
                    MessageForwardedTagView(forwardedFrom: fwd, onUserBubble: false)
                }
                if let reply = msg.replyTo {
                    MessageReplyReferenceCard(reply: reply, botName: resolvedBotName, accentColor: resolvedAccentColor, onUserBubble: false, onJump: onJumpToMessage)
                }
                if !displayBody.isEmpty {
                    AssistantMarkdownBodyView(
                        role: msg.role,
                        originHost: msg.originHost,
                        displayBody: displayBody,
                        isExpanded: isExpanded,
                        onToggleExpand: onToggleExpand
                    )
                }
                if !assistantFiles.isEmpty {
                    MessageMediaGrid(
                        media: assistantFiles,
                        hideImages: true,
                        onPreviewMedia: onPreviewMedia,
                        onOpenMediaInStage: { m in
                            router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact)
                        }
                    )
                }
                if !hasImages && !interruptedHint.isEmpty {
                    Text(verbatim: interruptedHint)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.busyInk)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("chat.message.interrupted")
                }
                if !hasImages && !modelFallbackHint.isEmpty {
                    Text(verbatim: modelFallbackHint)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("chat.message.modelFallback")
                }
                if !hasImages && (!meta.isEmpty || hasSubtaskCue) {
                    AssistantMetaFooterText(
                        metaText: meta.joined(separator: " · "),
                        hasSubtaskCue: hasSubtaskCue,
                        subtaskLabel: hub.t("msgFromSubtask")
                    )
                }
            }
            .environment(\.messageActionCallbacks, actions)
        }
        .hubMessageBubbleContextMenu(
            onReply: actions?.onReply,
            onForward: actions?.onForward,
            onStartMultiSelect: actions?.onStartMultiSelect,
            onCopy: actions?.onCopy,
            onSelectText: actions?.onSelectText,
            onViewSubsession: actions?.onViewSubsession,
            viewSubsessionSubtitle: actions?.viewSubsessionSubtitle
        )
        .accessibilityIdentifier("chat.message.assistant")
    }
}

private struct AssistantStandaloneImagesView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    let assistantImages: [MessageMedia]
    let meta: [String]
    let modelFallbackHint: String
    let interruptedHint: String
    let hasSubtaskCue: Bool
    let inSidebar: Bool
    let actions: MessageActionCallbacks?
    let onPreviewMedia: ((MessageMedia) -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                MessageMediaGrid(media: assistantImages, standalone: true, onPreviewMedia: onPreviewMedia)
            }
            .hubMessageBubbleContextMenu(
                onReply: actions?.onReply,
                onForward: actions?.onForward,
                onStartMultiSelect: actions?.onStartMultiSelect,
                onCopy: actions?.onCopy,
                onSelectText: actions?.onSelectText,
                onViewSubsession: actions?.onViewSubsession,
                viewSubsessionSubtitle: actions?.viewSubsessionSubtitle
            )
            if !interruptedHint.isEmpty {
                Text(verbatim: interruptedHint)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.busyInk)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.leading, 4)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityIdentifier("chat.message.interrupted")
            }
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
            if !meta.isEmpty || hasSubtaskCue {
                AssistantMetaFooterText(
                    metaText: meta.joined(separator: " · "),
                    hasSubtaskCue: hasSubtaskCue,
                    subtaskLabel: hub.t("msgFromSubtask")
                )
                .padding(.leading, 4)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }
}

private struct AgentReplyMessageRowView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact
    let msg: ChatMessage
    let botId: String
    let inSidebar: Bool
    let hPad: CGFloat
    let vPad: CGFloat
    let radius: CGFloat
    let actionConfig: MessageBubbleActionConfig
    let onPreviewMedia: ((MessageMedia) -> Void)?

    var body: some View {
        let hasTools = (msg.tools ?? []).contains { !fastTrimWhitespace($0).isEmpty }
        let hasText = !fastTrimWhitespace(msg.body).isEmpty
        if hub.resolvedUIMode.chatFlag("tools") {
            let actions = actionConfig.makeCallbacks(msg: msg, hub: hub)
            AgentReplyBubble(
                msg: msg,
                botId: botId,
                inSidebar: inSidebar,
                onPreviewMedia: onPreviewMedia,
                onOpenMediaInStage: { m in
                    let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                    router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact)
                }
            )
            .environment(\.messageActionCallbacks, actions)
            .hubMessageBubbleContextMenu(onReply: actions?.onReply, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText)
            .accessibilityIdentifier("chat.message.agent_reply")
        } else if !hasTools && hasText {
            let actions = actionConfig.makeCallbacks(msg: msg, hub: hub)
            let clock = formatClockTime(msg.createdAt)
            ChatBubbleSurface(alignment: .leading, inSidebar: inSidebar, fill: p.card, cornerRadius: radius, hPad: hPad, vPad: vPad) {
                VStack(alignment: .leading, spacing: 6) {
                    MarkdownText(text: msg.body)
                        .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                    if !clock.isEmpty {
                        Text(clock).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                }
                .environment(\.messageActionCallbacks, actions)
            }
            .hubMessageBubbleContextMenu(onReply: actions?.onReply, onCopy: actions?.onCopy, onSelectText: actions?.onSelectText)
            .accessibilityIdentifier("chat.message.agent_reply")
        } else {
            EmptyView()
        }
    }
}

private struct PeerCollabMessageBubbleView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact
    let msg: ChatMessage
    let botId: String
    let showCollabHeader: Bool
    let bubbleColor: Color?
    let inSidebar: Bool
    let hPad: CGFloat
    let vPad: CGFloat
    let radius: CGFloat
    let onPreviewMedia: ((MessageMedia) -> Void)?

    var body: some View {
        let isOut = msg.role == "bot_out"
        let rawPeer = (isOut ? msg.to : msg.from) ?? ""
        let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer
        let senderId = (isOut && !botId.isEmpty) ? botId : peerId
        let senderIdx = hub.botIndex(for: senderId) ?? 0
        let senderObj = hub.bot(for: senderId)
        let senderCollab = p.botCollab(senderId, senderIdx, custom: senderObj?.color)
        let (peerImages, peerFiles) = partitionMessageMedia(msg.media)
        let showPeerBubble = showCollabHeader || !fastTrimWhitespace(msg.body).isEmpty || !peerFiles.isEmpty
        VStack(alignment: isOut ? .trailing : .leading, spacing: 6) {
            if showPeerBubble {
                ChatBubbleSurface(alignment: isOut ? .trailing : .leading, inSidebar: inSidebar, fill: bubbleColor ?? senderCollab.bg, cornerRadius: radius, hPad: hPad, vPad: vPad) {
                    VStack(alignment: .leading, spacing: 6) {
                        if showCollabHeader {
                            let peerDisplay = hub.bot(for: peerId)?.displayName ?? peerId
                            Text(isOut ? hub.t("delegateTo", ["peer": peerDisplay]) : hub.t("fromPeer", ["peer": peerDisplay]))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(senderCollab.ink)
                        }
                        if !msg.body.isEmpty {
                            MarkdownText(text: msg.body)
                                .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                        }
                        if !peerFiles.isEmpty {
                            MessageMediaGrid(
                                media: peerFiles,
                                hideImages: true,
                                onPreviewMedia: onPreviewMedia,
                                onOpenMediaInStage: { m in
                                    let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                                    router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact)
                                }
                            )
                        }
                    }
                }
            }
            if !peerImages.isEmpty {
                ChatBubbleRowLayout(
                    alignment: isOut ? .trailing : .leading,
                    maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: isOut),
                    maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
                ) {
                    MessageMediaGrid(media: peerImages, standalone: true, onPreviewMedia: onPreviewMedia)
                }
            }
        }
    }
}

private struct StageMessageRowView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    let msg: ChatMessage
    let botId: String
    let parentColorHex: String?
    let inSidebar: Bool

    var body: some View {
        if let ref = msg.stage {
            let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
            let isCrossBotStage = ref.resolvedKind == .task && !(ref.taskId ?? "").isEmpty && (hub.task(for: ref.taskId!, botId: targetBotId)?.isCrossBotCollab == true)
            let isSubBotRef = (ref.resolvedKind == .task && !(ref.taskId ?? "").isEmpty) || (ref.resolvedKind == .ripple && !(ref.rippleId ?? "").isEmpty)
            if isCrossBotStage || (isSubBotRef && !hub.resolvedUIMode.chatFlag("subagents")) {
                EmptyView()
            } else {
                HStack {
                    if isSubBotRef {
                        SubBotTimelineCard(botId: targetBotId, stageRef: ref, inSidebar: inSidebar, parentColorHexOverride: targetBotId == botId ? parentColorHex : nil)
                    } else {
                        StageJumpCard(ref: ref, inSidebar: inSidebar) {
                            router.openStage(botId: targetBotId, ref: ref)
                        }
                    }
                    Spacer(minLength: 0)
                }
            }
        }
    }
}

private struct CardMessageRowView: View {
    let msg: ChatMessage
    let botId: String
    let inSidebar: Bool

    var body: some View {
        if let card = msg.card {
            let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
            HStack {
                ActionCardView(card: card, botId: targetBotId, inSidebar: inSidebar)
                Spacer(minLength: 0)
            }
            .accessibilityIdentifier("chat.message.card")
        }
    }
}

private struct SystemMessageBubbleView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    let msg: ChatMessage
    let botId: String
    let inSidebar: Bool
    let hPad: CGFloat
    let vPad: CGFloat
    let radius: CGFloat

    var body: some View {
        let translate: (String, [String: String]) -> String = { k, vars in vars.isEmpty ? hub.t(k) : hub.t(k, vars) }
        if msg.from == "command" {
            let displayCmd = formatLocalizedNotice(msg.notice, fallbackText: msg.body, t: translate)
            ChatBubbleSurface(alignment: .leading, inSidebar: inSidebar, fill: p.card, cornerRadius: radius, hPad: hPad, vPad: vPad) {
                Text(displayCmd)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .foregroundStyle(p.text)
                    .textSelection(.enabled)
            }
        } else if msg.from == "error" {
            let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
            let errTaskId = msg.stage?.taskId
            ChatErrorCard(
                text: msg.body,
                notice: msg.notice,
                inSidebar: inSidebar,
                taskId: errTaskId,
                onOpenTask: (errTaskId ?? "").isEmpty ? nil : {
                    if let tid = errTaskId, let liveTask = hub.task(for: tid, botId: targetBotId) {
                        router.openTask(botId: targetBotId, task: liveTask)
                    } else if let ref = msg.stage {
                        router.openStage(botId: targetBotId, ref: ref)
                    } else if let tid = errTaskId {
                        router.openTask(botId: targetBotId, taskId: tid, title: msg.stage?.title)
                    }
                }
            )
        } else {
            let sysFallback = formatModelFallbackNotice(msg.modelFallback, harnesses: hub.settings?.harnesses ?? [], models: hub.models, modelNames: hub.modelNames, includeRoutineName: true, t: translate)
            let displaySys = sysFallback.isEmpty ? formatLocalizedNotice(msg.notice, fallbackText: msg.body, t: translate) : sysFallback
            Text(displaySys)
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
        let panelShape = RoundedRectangle(cornerRadius: 10, style: .continuous)
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.easeOut(duration: 0.18)) { toggleExpanded() }
            } label: {
                HStack(spacing: 7) {
                    Image(systemName: "chevron.left.forwardslash.chevron.right")
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.mute)
                        .frame(width: 14)
                        .accessibilityHidden(true)
                    Text(label)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .layoutPriority(1)
                    if !meta.isEmpty {
                        Text("· \(meta)")
                            .font(AppFont.font(.caption))
                            .monospacedDigit()
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                        .fixedSize()
                        .accessibilityHidden(true)
                }
                .padding(.vertical, 4)
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
                .hubCompactPillHitTarget()
                .contentShape(Rectangle())
            }
            .buttonStyle(PressStyle())
            .hubMacScrollSafeClick({ withAnimation(.easeOut(duration: 0.18)) { toggleExpanded() } })
            .sensoryFeedback(.selection, trigger: expanded)
            .accessibilityLabel(accessibilityTitle)
            .accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
            if expanded {
                let footer = footerMeta
                let toolList: [IndexedToolChip] = {
                    guard let rawTools = msg.tools, !rawTools.isEmpty else { return [] }
                    var out: [IndexedToolChip] = []
                    var seen: [String: Int] = [:]
                    out.reserveCapacity(rawTools.count)
                    for raw in rawTools {
                        let normalized = normalizeToolLabel(raw)
                        guard !normalized.isEmpty else { continue }
                        let occ = seen[normalized, default: 0]
                        seen[normalized] = occ + 1
                        let chipId = occ == 0 ? normalized : "\(normalized)#\(occ)"
                        out.append(IndexedToolChip(id: chipId, label: normalized))
                    }
                    return out
                }()
                VStack(alignment: .leading, spacing: 6) {
                    if !toolList.isEmpty {
                        FlowLayout(spacing: 6) {
                            ForEach(toolList) { item in
                                LiveToolChipView(chip: item.label, maxWidth: compact ? 220 : 260)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    if !msg.body.isEmpty {
                        MarkdownText(text: msg.body)
                            .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                    }
                    MessageMediaGrid(media: msg.media, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: onOpenMediaInStage)
                    if !footer.isEmpty {
                        Text(footer.joined(separator: " · "))
                            .font(AppFont.font(.caption))
                            .monospacedDigit()
                            .foregroundStyle(p.mute)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 9)
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
                .background(ChatStreamMetrics.l3Fill(p), in: panelShape)
                .overlay(panelShape.stroke(ChatStreamMetrics.l3Border(p), lineWidth: 0.75))
                .transition(.opacity)
            }
        }
        .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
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
private struct IndexedToolChip: Identifiable {
    let id: String
    let label: String
}

private struct UserImageThumbItem: Identifiable {
    let id: String
    let displayIndex: Int
    let media: MessageMedia
}

struct UserImageThumbStrip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var images: [MessageMedia]
    var alignment: HorizontalAlignment = .trailing
    var inSidebar: Bool = false
    var compactFit: Bool = false
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil

    private var indexedItems: [UserImageThumbItem] {
        var seen: [String: Int] = [:]
        seen.reserveCapacity(images.count)
        return images.enumerated().map { idx, media in
            let baseKey: String
            if !media.id.isEmpty {
                baseKey = media.id
            } else if !media.url.isEmpty {
                baseKey = media.url
            } else {
                baseKey = "anon_\(idx)"
            }
            let occ = seen[baseKey, default: 0]
            seen[baseKey] = occ + 1
            let stableId = occ == 0 ? baseKey : "\(baseKey)#\(occ)"
            return UserImageThumbItem(id: stableId, displayIndex: idx + 1, media: media)
        }
    }

    var body: some View {
        let items = indexedItems
        if !items.isEmpty {
            HStack(spacing: 0) {
                if !compactFit && alignment == .trailing { Spacer(minLength: 0) }
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(items) { item in
                            let label = hub.t("inlineImageRef", ["n": item.displayIndex])
                            Button { onPreviewMedia?(item.media) } label: {
                                ZStack(alignment: .bottomLeading) {
                                    AuthMediaImage(path: item.media.thumbURL(320), placeholderHeight: 72)
                                        .frame(width: 72, height: 72)
                                        .clipped()
                                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(p.s2, lineWidth: 1))
                                    Text("#\(item.displayIndex)")
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .dynamicTypeSize(...DynamicTypeSize.large)
                                        .foregroundStyle(Color.white)
                                        .padding(.horizontal, 5)
                                        .padding(.vertical, 1)
                                        .background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                                        .padding(4)
                                }
                            }
                            .buttonStyle(PressStyle())
                            .accessibilityLabel(label)
                        }
                    }
                }
                .fixedSize(horizontal: items.count <= (inSidebar ? 2 : 3), vertical: true)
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
