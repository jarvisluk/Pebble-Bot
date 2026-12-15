import SwiftUI

enum ChatThreadMetrics {
    static let maxContentWidth: CGFloat = 760
    static let maxBubbleWidth: CGFloat = 540

    static func horizontalPadding(compact: Bool, inSidebar: Bool) -> CGFloat {
        (inSidebar || compact) ? 12 : 24
    }

    static func bubbleMaxWidthFraction(inSidebar: Bool, compact: Bool = false, isUser: Bool = false) -> CGFloat {
        if inSidebar { return 0.86 }
        if compact { return isUser ? 0.82 : 0.94 }
        return 0.80
    }

    static func bubbleMaxWidthCap(inSidebar: Bool) -> CGFloat? {
        inSidebar ? nil : maxBubbleWidth
    }

    static func resolvedContentWidth(
        viewportWidth: CGFloat,
        horizontalPadding: CGFloat,
        maxContentWidth: CGFloat = Self.maxContentWidth
    ) -> CGFloat? {
        guard viewportWidth.isFinite, viewportWidth > 0 else { return nil }
        return min(maxContentWidth, max(0, viewportWidth - horizontalPadding * 2))
    }
}

struct ChatThreadColumnLayout: Layout {
    var maxContentWidth: CGFloat
    var horizontalPadding: CGFloat
    var verticalPadding: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let child = subviews.first else { return .zero }
        if let w = proposal.width, w <= 0 {
            return .zero
        }
        let finiteW = proposal.width.flatMap { $0.isFinite ? $0 : nil }
        let contentW = finiteW.flatMap {
            ChatThreadMetrics.resolvedContentWidth(
                viewportWidth: $0,
                horizontalPadding: horizontalPadding,
                maxContentWidth: maxContentWidth
            )
        } ?? maxContentWidth
        let childSize = child.sizeThatFits(ProposedViewSize(width: contentW, height: nil))
        let resolvedW = finiteW ?? (contentW + horizontalPadding * 2)
        return CGSize(
            width: resolvedW,
            height: childSize.height + verticalPadding * 2
        )
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let child = subviews.first else { return }
        let contentW = ChatThreadMetrics.resolvedContentWidth(
            viewportWidth: bounds.width,
            horizontalPadding: horizontalPadding,
            maxContentWidth: maxContentWidth
        ) ?? maxContentWidth
        let x = bounds.minX + max(horizontalPadding, (bounds.width - contentW) / 2)
        child.place(
            at: CGPoint(x: x, y: bounds.minY + verticalPadding),
            anchor: .topLeading,
            proposal: ProposedViewSize(width: contentW, height: nil)
        )
    }
}

struct ChatBubbleRowLayout: Layout {
    var alignment: HorizontalAlignment
    var maxWidthFraction: CGFloat
    var maxBubbleWidth: CGFloat? = nil

    struct CacheData {
        var lastCappedWidth: CGFloat = -1
        var lastResolvedSize: CGSize = .zero
        var lastSingleCappedWidth: CGFloat = -1
        var lastSingleSize: CGSize = .zero
    }

    func makeCache(subviews: Subviews) -> CacheData {
        CacheData()
    }

    func updateCache(_ cache: inout CacheData, subviews: Subviews) {
        cache.lastCappedWidth = -1
        cache.lastSingleCappedWidth = -1
    }

    private func cappedWidth(for containerWidth: CGFloat) -> CGFloat {
        let fracCap = floor(containerWidth * maxWidthFraction)
        if let maxBubbleWidth {
            return max(1, min(fracCap, maxBubbleWidth))
        }
        return max(1, fracCap)
    }

    private func measureBubbleSize(
        content: LayoutSubview,
        cappedW: CGFloat,
        cache: inout CacheData
    ) -> (width: CGFloat, height: CGFloat) {
        let fitted = content.sizeThatFits(ProposedViewSize(width: cappedW, height: nil))
        let targetW: CGFloat = fitted.width >= cappedW - 1
            ? cappedW
            : min(cappedW, max(ceil(fitted.width), 1))
        cache.lastCappedWidth = cappedW
        cache.lastResolvedSize = CGSize(width: targetW, height: fitted.height)
        return (targetW, fitted.height)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout CacheData) -> CGSize {
        guard let first = subviews.first else { return .zero }
        let containerW = proposal.width ?? .infinity
        if !containerW.isFinite {
            let content = subviews.count >= 2 ? subviews[1] : first
            return content.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        }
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
        guard let first = subviews.first else { return }
        let cappedW = cappedWidth(for: bounds.width)
        if subviews.count >= 2 {
            let bg = first
            let content = subviews[1]
            let resolved: (width: CGFloat, height: CGFloat)
            if abs(cache.lastCappedWidth - cappedW) < 0.5, cache.lastResolvedSize.width > 0 {
                resolved = (cache.lastResolvedSize.width, cache.lastResolvedSize.height)
            } else {
                resolved = measureBubbleSize(content: content, cappedW: cappedW, cache: &cache)
            }
            let x: CGFloat = alignment == .trailing ? bounds.maxX - resolved.width : bounds.minX
            let childProposal = ProposedViewSize(width: resolved.width, height: resolved.height)
            bg.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading, proposal: childProposal)
            content.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading, proposal: childProposal)
            return
        }
        let childSize: CGSize
        if abs(cache.lastSingleCappedWidth - cappedW) < 0.5, cache.lastSingleSize.width > 0 {
            childSize = cache.lastSingleSize
        } else {
            childSize = first.sizeThatFits(ProposedViewSize(width: cappedW, height: nil))
            cache.lastSingleCappedWidth = cappedW
            cache.lastSingleSize = childSize
        }
        let w = min(childSize.width, cappedW)
        let x: CGFloat = alignment == .trailing ? bounds.maxX - w : bounds.minX
        first.place(at: CGPoint(x: x, y: bounds.minY), anchor: .topLeading, proposal: ProposedViewSize(width: w, height: childSize.height))
    }
}

private struct ChatBubbleSurface<Content: View>: View {
    @Environment(\.hubCompact) private var compact
    var alignment: HorizontalAlignment
    var inSidebar: Bool
    var fill: Color
    var cornerRadius: CGFloat
    var hPad: CGFloat
    var vPad: CGFloat
    @ViewBuilder var content: () -> Content

    var body: some View {
        ChatBubbleRowLayout(
            alignment: alignment,
            maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(
                inSidebar: inSidebar,
                compact: compact,
                isUser: alignment == .trailing
            ),
            maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
        ) {
            RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                .fill(fill)
            content()
                .padding(.horizontal, hPad)
                .padding(.vertical, vPad)
        }
    }
}

struct MessageBubble: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var msg: ChatMessage
    var soft: Color
    var showCollabHeader: Bool = true
    var bubbleColor: Color? = nil
    var botId: String = ""
    var botName: String = ""
    var accentColor: Color? = nil
    var inSidebar: Bool = false
    var suppressedTaskFooterIds: Set<String> = []
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil
    var onReply: ((ChatMessage, String?) -> Void)? = nil
    var onSelectText: ((ChatMessage) -> Void)? = nil
    var onJumpToMessage: ((String) -> Void)? = nil

    private var resolvedBotName: String {
        if !botName.isEmpty { return botName }
        return hub.bots.first { $0.id == botId }?.displayName ?? botId
    }

    private var resolvedAccentColor: Color {
        accentColor ?? p.accent
    }

    private func makeActionCallbacks(copyable: Bool = true) -> MessageActionCallbacks? {
        let canReply = onReply != nil
        let canCopy = copyable && !msg.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let canSelect = onSelectText != nil && !msg.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        guard canReply || canCopy || canSelect else { return nil }
        return MessageActionCallbacks(
            messageId: msg.id,
            onReply: canReply ? { onReply?(msg, nil) } : nil,
            onQuoteSelection: canReply ? { sel in onReply?(msg, sel) } : nil,
            onCopy: canCopy ? { copyToClipboard(msg.body) } : nil,
            onSelectText: canSelect ? { onSelectText?(msg) } : nil
        )
    }

    var body: some View {
        let hPad: CGFloat = inSidebar ? 12 : (compact ? 14 : 16)
        let vPad: CGFloat = inSidebar ? 9 : 10
        let radius: CGFloat = inSidebar ? 16 : 20
        switch msg.role {
        case "user":
            let allMedia = msg.media ?? []
            let userImages = allMedia.filter(\.isImage)
            let userFiles = allMedia.filter { !$0.isImage }
            let trimmedBody = msg.body.trimmingCharacters(in: .whitespacesAndNewlines)
            let showBubble = !trimmedBody.isEmpty || !userFiles.isEmpty || msg.replyTo != nil
            let linkIdx = max(0, hub.bots.firstIndex { $0.id == botId } ?? 0)
            let linkBot = hub.bots.first { $0.id == botId }
            let linkColor = p.botCollab(botId, linkIdx, custom: linkBot?.color).ink
            let actions = makeActionCallbacks()
            VStack(alignment: .trailing, spacing: 6) {
                if !userImages.isEmpty {
                    ChatBubbleRowLayout(
                        alignment: .trailing,
                        maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: true),
                        maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
                    ) {
                        UserImageThumbStrip(
                            images: userImages,
                            alignment: .trailing,
                            inSidebar: inSidebar,
                            onPreviewMedia: onPreviewMedia
                        )
                    }
                }
                if showBubble {
                    ChatBubbleSurface(
                        alignment: .trailing,
                        inSidebar: inSidebar,
                        fill: soft,
                        cornerRadius: radius,
                        hPad: hPad,
                        vPad: vPad
                    ) {
                        VStack(alignment: .leading, spacing: 6) {
                            if let reply = msg.replyTo {
                                MessageReplyReferenceCard(
                                    reply: reply,
                                    botName: resolvedBotName,
                                    accentColor: resolvedAccentColor,
                                    onUserBubble: true,
                                    onJump: onJumpToMessage
                                )
                            }
                            if !trimmedBody.isEmpty {
                                if !userImages.isEmpty {
                                    UserMessageInlineText(
                                        text: msg.body,
                                        images: userImages,
                                        linkColor: linkColor,
                                        onPreviewMedia: onPreviewMedia
                                    )
                                } else {
                                    HubSelectablePlainText(text: msg.body)
                                }
                            }
                            if !userFiles.isEmpty {
                                MessageMediaGrid(media: userFiles, hideImages: true, onPreviewMedia: onPreviewMedia)
                            }
                        }
                        .environment(\.messageActionCallbacks, actions)
                    }
                    .hubMessageBubbleContextMenu(
                        onReply: actions?.onReply,
                        onCopy: actions?.onCopy,
                        onSelectText: actions?.onSelectText
                    )
                }
                let isRead = !(msg.botReadAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                let readLabelKey = isRead ? "queueSteerRead" : (msg.steered == true ? "queueSteerUnread" : "msgBotUnread")
                HStack(spacing: 3) {
                    if isRead {
                        Image(systemName: "checkmark")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    Text(hub.t(readLabelKey))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
                .padding(.trailing, 4)
                .frame(maxWidth: .infinity, alignment: .trailing)
            }
        case "assistant":
            let clock = formatClockTime(msg.createdAt)
            let toolCalls = countToolCalls(msg.tools)
            let dur = formatDurationMs(msg.durationMs)
            let tps = formatTokenSpeed(outputTokens: msg.outputTokens, durationMs: msg.durationMs)
            let contextMeta = hub.showContextStatsInChat(for: botId)
                ? formatAssistantContextFooter(msg: msg, hub: hub)
                : nil
            let meta = [
                clock.isEmpty ? nil : clock,
                toolCalls > 0 ? hub.t("msgToolCalls", ["count": "\(toolCalls)"]) : nil,
                dur.isEmpty ? nil : hub.t("msgDuration", ["dur": dur]),
                tps.isEmpty ? nil : hub.t("msgTps", ["tps": tps]),
                contextMeta,
                (msg.costUsd ?? 0) > 0 ? String(format: "$%.4f", msg.costUsd!) : nil,
            ].compactMap { $0 }
            let actions = makeActionCallbacks()
            ChatBubbleSurface(
                alignment: .leading,
                inSidebar: inSidebar,
                fill: inSidebar ? p.s1 : p.card,
                cornerRadius: radius,
                hPad: hPad,
                vPad: vPad
            ) {
                VStack(alignment: .leading, spacing: 6) {
                    if let from = msg.from, from.hasPrefix("routine:") {
                        Text(hub.t("routineReceiptFrom", ["name": String(from.dropFirst(8))]))
                            .font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.accent)
                    }
                    if let reply = msg.replyTo {
                        MessageReplyReferenceCard(
                            reply: reply,
                            botName: resolvedBotName,
                            accentColor: resolvedAccentColor,
                            onUserBubble: false,
                            onJump: onJumpToMessage
                        )
                    }
                    if !msg.body.isEmpty {
                        MarkdownText(text: msg.body)
                            .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                    }
                    mediaGrid
                    if !meta.isEmpty {
                        Text(meta.joined(separator: " · ")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                    if let ref = msg.stage, ref.resolvedKind == .task, let tid = ref.taskId, !tid.isEmpty, !suppressedTaskFooterIds.contains(tid) {
                        let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                        let liveTask = (hub.tasks[targetBotId] ?? []).first(where: { $0.id == tid })
                        let statusRaw = liveTask?.status ?? (ref.subtitle ?? "completed")
                        let vis = taskStatusVisual(statusRaw, palette: p)
                        let label = (ref.title ?? "").isEmpty ? (liveTask?.displayTitle ?? tid) : ref.title!
                        Rectangle()
                            .fill(Color.primary.opacity(p.dark ? 0.10 : 0.08))
                            .frame(height: 0.5)
                        Button {
                            if let liveTask {
                                router.openTask(botId: targetBotId, task: liveTask)
                            } else {
                                router.openStage(botId: targetBotId, ref: ref)
                            }
                        } label: {
                            HStack(spacing: 6) {
                                BotAvatar(
                                    id: liveTask.map(subBotAvatarSeed) ?? "\(targetBotId):\(tid)",
                                    size: 16,
                                    color: parentBotColorHex(targetBotId, bots: hub.bots),
                                    busy: isSubBotRunning(statusRaw),
                                    subBot: true
                                )
                                Text(label)
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                                Text(taskStatusText(statusRaw, hub: hub))
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(vis.fg)
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 2)
                                    .background(vis.bg, in: Capsule())
                                    .lineLimit(1)
                                    .fixedSize(horizontal: true, vertical: false)
                                Spacer(minLength: 4)
                                HStack(spacing: 2) {
                                    Text(hub.t("stageOpenAction"))
                                    Image(systemName: "chevron.right")
                                }
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.text2)
                                .fixedSize(horizontal: true, vertical: false)
                            }
                            .padding(.vertical, 2)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .hubCompactPillHitTarget()
                        }
                        .buttonStyle(PressStyle())
                        .accessibilityIdentifier("chat.message.taskFooter")
                    }
                }
                .environment(\.messageActionCallbacks, actions)
            }
            .hubMessageBubbleContextMenu(
                onReply: actions?.onReply,
                onCopy: actions?.onCopy,
                onSelectText: actions?.onSelectText
            )
            .accessibilityIdentifier("chat.message.assistant")
        case "agent_reply":
            let actions = makeActionCallbacks()
            AgentReplyBubble(
                msg: msg,
                botId: botId,
                inSidebar: inSidebar,
                onPreviewMedia: onPreviewMedia
            )
            .environment(\.messageActionCallbacks, actions)
            .hubMessageBubbleContextMenu(
                onReply: actions?.onReply,
                onCopy: actions?.onCopy,
                onSelectText: actions?.onSelectText
            )
            .accessibilityIdentifier("chat.message.agent_reply")
        case "bot_out", "bot_in":
            let isOut = msg.role == "bot_out"
            let rawPeer = (isOut ? msg.to : msg.from) ?? ""
            let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer
            let senderId = (isOut && !botId.isEmpty) ? botId : peerId
            let senderIdx = max(0, hub.bots.firstIndex { $0.id == senderId } ?? 0)
            let senderObj = hub.bots.first { $0.id == senderId }
            let senderCollab = p.botCollab(senderId, senderIdx, custom: senderObj?.color)
            ChatBubbleSurface(
                alignment: isOut ? .trailing : .leading,
                inSidebar: inSidebar,
                fill: bubbleColor ?? senderCollab.bg,
                cornerRadius: radius,
                hPad: hPad,
                vPad: vPad
            ) {
                VStack(alignment: .leading, spacing: 6) {
                    if showCollabHeader {
                        let peerDisplay = hub.bots.first { $0.id == peerId }?.displayName ?? peerId
                        Text(isOut ? hub.t("delegateTo", ["peer": peerDisplay]) : hub.t("fromPeer", ["peer": peerDisplay]))
                            .font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(senderCollab.ink)
                    }
                    if !msg.body.isEmpty {
                        MarkdownText(text: msg.body)
                            .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                    }
                    mediaGrid
                }
            }
        case "stage":
            if let ref = msg.stage {
                let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                let isSubBotRef = (ref.resolvedKind == .task && !(ref.taskId ?? "").isEmpty)
                    || (ref.resolvedKind == .ripple && !(ref.rippleId ?? "").isEmpty)
                HStack {
                    if isSubBotRef {
                        SubBotTimelineCard(
                            botId: targetBotId,
                            stageRef: ref,
                            inSidebar: inSidebar
                        )
                    } else {
                        StageJumpCard(ref: ref, inSidebar: inSidebar) {
                            router.openStage(botId: targetBotId, ref: ref)
                        }
                    }
                    Spacer(minLength: 0)
                }
            }
        case "card":
            if let card = msg.card {
                let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                HStack {
                    ActionCardView(card: card, botId: targetBotId, inSidebar: inSidebar)
                    Spacer(minLength: 0)
                }
                .accessibilityIdentifier("chat.message.card")
            }
        case "context_rotation":
            if hub.showContextStatsInChat(for: botId) || msg.rotation?.reason == "auto_compact" {
                ContextRotationDivider(msg: msg, inSidebar: inSidebar)
            } else {
                EmptyView()
            }
        default:
            if msg.from == "command" {
                ChatBubbleSurface(
                    alignment: .leading,
                    inSidebar: inSidebar,
                    fill: inSidebar ? p.s1 : p.card,
                    cornerRadius: radius,
                    hPad: hPad,
                    vPad: vPad
                ) {
                    Text(msg.body)
                        .font(AppFont.font(.secondary, design: .monospaced))
                        .foregroundStyle(p.text)
                        .textSelection(.enabled)
                }
            } else if msg.from == "error" {
                let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                let errTaskId = msg.stage?.taskId
                ChatErrorCard(
                    text: msg.body,
                    inSidebar: inSidebar,
                    taskId: errTaskId,
                    onOpenTask: (errTaskId ?? "").isEmpty ? nil : {
                        if let tid = errTaskId, let liveTask = (hub.tasks[targetBotId] ?? []).first(where: { $0.id == tid }) {
                            router.openTask(botId: targetBotId, task: liveTask)
                        } else if let ref = msg.stage {
                            router.openStage(botId: targetBotId, ref: ref)
                        } else if let tid = errTaskId {
                            router.openTask(botId: targetBotId, taskId: tid, title: msg.stage?.title)
                        }
                    }
                )
            } else {
                Text(msg.body)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .multilineTextAlignment(.center)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity)
            }
        }
    }

    @ViewBuilder
    private var mediaGrid: some View {
        MessageMediaGrid(media: msg.media, onPreviewMedia: onPreviewMedia)
    }
}

struct AgentReplyBubble: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var msg: ChatMessage
    var botId: String = ""
    var inSidebar: Bool = false
    var suppressedTaskFooterIds: Set<String> = []
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil

    private var expanded: Bool {
        hub.expandedAgentReplyIds.contains(msg.id)
    }

    private func toggleExpanded() {
        if hub.expandedAgentReplyIds.contains(msg.id) {
            hub.expandedAgentReplyIds.remove(msg.id)
        } else {
            hub.expandedAgentReplyIds.insert(msg.id)
        }
    }

    private var pillLabel: String {
        let semantic = formatToolSummary(msg.tools) { k, vars in hub.t(k, vars) }
        return semantic.isEmpty ? hub.t("agentReplyLabel") : semantic
    }

    private var pillMeta: String {
        let semantic = formatToolSummary(msg.tools) { k, vars in hub.t(k, vars) }
        let toolCalls = countToolCalls(msg.tools)
        let dur = (msg.durationMs ?? 0) >= 1000 ? formatDurationMs(msg.durationMs) : ""
        let parts: [String] = [
            semantic.isEmpty && toolCalls > 0 ? hub.t("msgToolCalls", ["count": "\(toolCalls)"]) : nil,
            dur.isEmpty ? nil : dur,
        ].compactMap { $0 }
        return parts.joined(separator: " · ")
    }

    private var footerMeta: [String] {
        let clock = formatClockTime(msg.createdAt)
        let tps = formatTokenSpeed(outputTokens: msg.outputTokens, durationMs: msg.durationMs)
        let contextMeta = hub.showContextStatsInChat(for: botId)
            ? formatAssistantContextFooter(msg: msg, hub: hub)
            : nil
        return [
            clock.isEmpty ? nil : clock,
            tps.isEmpty ? nil : hub.t("msgTps", ["tps": tps]),
            contextMeta,
        ].compactMap { $0 }
    }

    var body: some View {
        let label = pillLabel
        let meta = pillMeta
        let accessibilityTitle = meta.isEmpty ? label : "\(label), \(meta)"

        ChatBubbleRowLayout(
            alignment: .leading,
            maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
            maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
        ) {
            VStack(alignment: .leading, spacing: 6) {
                Button {
                    withAnimation(.easeOut(duration: 0.18)) {
                        toggleExpanded()
                    }
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "chevron.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .rotationEffect(.degrees(expanded ? 90 : 0))
                            .fixedSize()
                        Text(label)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        if !meta.isEmpty {
                            Text("·")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                            Text(meta)
                                .font(AppFont.font(.caption))
                                .monospacedDigit()
                                .foregroundStyle(p.mute)
                                .fixedSize()
                        }
                    }
                    .padding(.vertical, 4)
                    .hubCompactPillHitTarget()
                }
                .buttonStyle(PressStyle())
                .sensoryFeedback(.selection, trigger: expanded)
                .accessibilityLabel(accessibilityTitle)
                .accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))

                if expanded {
                    let footer = footerMeta
                    let toolList = (msg.tools ?? []).map { normalizeToolLabel($0) }.filter { !$0.isEmpty }
                    VStack(alignment: .leading, spacing: 6) {
                        if !toolList.isEmpty {
                            VStack(alignment: .leading, spacing: 3) {
                                ForEach(Array(toolList.enumerated()), id: \.offset) { _, tool in
                                    Text(tool)
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(p.text2)
                                        .lineLimit(1)
                                        .truncationMode(.tail)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                }
                            }
                        }
                        if !msg.body.isEmpty {
                            MarkdownText(text: msg.body)
                                .environment(\.markdownMessageContext, MarkdownMessageContext(role: msg.role, originHost: msg.originHost))
                        }
                        MessageMediaGrid(media: msg.media, onPreviewMedia: onPreviewMedia)
                        if !footer.isEmpty {
                            Text(footer.joined(separator: " · "))
                                .font(AppFont.font(.caption))
                                .monospacedDigit()
                                .foregroundStyle(p.mute)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .padding(.leading, 12)
                    .padding(.vertical, 4)
                    .overlay(alignment: .leading) {
                        Rectangle()
                            .fill(p.s2)
                            .frame(width: 2)
                    }
                    .padding(.leading, 6)
                    .transition(.opacity)
                }
            }
        }
    }
}

private let inlineImageTokenRegex: NSRegularExpression = {
    let pattern = "\\[(?:Image|\\u56fe\\u7247)\\s*#(\\d+)\\]"
    return try! NSRegularExpression(pattern: pattern, options: [.caseInsensitive])
}()

func insertImageTokensIntoDraft(_ draft: String, startIndex: Int, count: Int) -> String {
    guard count > 0 else { return draft }
    let tokens = (0..<count).map { "[Image #\(startIndex + $0)]" }.joined(separator: " ")
    let needLead = !draft.isEmpty && !(draft.last?.isWhitespace ?? false)
    return draft + (needLead ? " " : "") + tokens + " "
}

func insertImageTokenInDraftWithCursor(_ draft: String, atUTF16Offset: Int, index: Int) -> (text: String, nextOffset: Int) {
    guard index > 0 else { return (draft, atUTF16Offset) }
    let ns = draft as NSString
    let clamped = max(0, min(atUTF16Offset, ns.length))
    let head = ns.substring(to: clamped)
    let tail = ns.substring(from: clamped)
    let token = "[Image #\(index)]"
    let needLead = !head.isEmpty && !(head.last?.isWhitespace ?? false)
    let needTrail = tail.isEmpty || !(tail.first?.isWhitespace ?? false)
    let inserted = (needLead ? " " : "") + token + (needTrail ? " " : "")
    let next = head + inserted + tail
    let nextOffset = clamped + (inserted as NSString).length
    return (next, nextOffset)
}

func insertImageTokenInDraft(_ draft: String, atUTF16Offset: Int, index: Int) -> String {
    insertImageTokenInDraftWithCursor(draft, atUTF16Offset: atUTF16Offset, index: index).text
}

func removeImageTokenFromDraft(_ draft: String, removedIndex: Int) -> String {
    guard !draft.isEmpty, removedIndex > 0 else { return draft }
    let ns = draft as NSString
    let matches = inlineImageTokenRegex.matches(in: draft, range: NSRange(location: 0, length: ns.length))
    guard !matches.isEmpty else { return draft }
    var out = ""
    var cursor = 0
    for m in matches {
        if m.range.location > cursor {
            out += ns.substring(with: NSRange(location: cursor, length: m.range.location - cursor))
        }
        let numStr = ns.substring(with: m.range(at: 1))
        if let num = Int(numStr) {
            if num == removedIndex {
            } else if num > removedIndex {
                out += "[Image #\(num - 1)]"
            } else {
                out += ns.substring(with: m.range)
            }
        } else {
            out += ns.substring(with: m.range)
        }
        cursor = m.range.location + m.range.length
    }
    if cursor < ns.length {
        out += ns.substring(from: cursor)
    }
    while out.contains("  ") {
        out = out.replacingOccurrences(of: "  ", with: " ")
    }
    return out.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "" : out
}

struct UserImageThumbStrip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var images: [MessageMedia]
    var alignment: HorizontalAlignment = .trailing
    var inSidebar: Bool = false
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil

    var body: some View {
        if !images.isEmpty {
            HStack(spacing: 0) {
                if alignment == .trailing {
                    Spacer(minLength: 0)
                }
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(Array(images.enumerated()), id: \.element.id) { idx, img in
                            let label = hub.t("inlineImageRef", ["n": idx + 1])
                            Button {
                                onPreviewMedia?(img)
                            } label: {
                                ZStack(alignment: .bottomLeading) {
                                    AuthMediaImage(path: img.thumbURL(320), placeholderHeight: 72)
                                        .frame(width: 72, height: 72)
                                        .clipped()
                                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                        .overlay(
                                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                                .strokeBorder(p.s2, lineWidth: 1)
                                        )
                                    Text("#\(idx + 1)")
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
                .fixedSize(horizontal: images.count <= (inSidebar ? 2 : 3), vertical: true)
                if alignment == .leading {
                    Spacer(minLength: 0)
                }
            }
        }
    }
}

struct UserMessageInlineText: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var text: String
    var images: [MessageMedia]
    var linkColor: Color
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil

    private var attributedContent: AttributedString {
        let ns = text as NSString
        let matches = inlineImageTokenRegex.matches(in: text, range: NSRange(location: 0, length: ns.length))
        var result = AttributedString()
        var referenced: Set<Int> = []
        var cursor = 0

        func appendPlain(_ s: String) {
            guard !s.isEmpty else { return }
            var seg = AttributedString(s)
            seg.foregroundColor = p.text
            result += seg
        }

        func appendLink(_ index: Int) {
            var seg = AttributedString(hub.t("inlineImageRef", ["n": index]))
            seg.link = URL(string: "pebble-img://\(index)")
            seg.foregroundColor = linkColor
            seg.underlineStyle = .single
            seg.font = AppFont.font(.body, weight: .medium)
            result += seg
        }

        for m in matches {
            let numStr = ns.substring(with: m.range(at: 1))
            guard let idx = Int(numStr), idx >= 1, idx <= images.count else { continue }
            if m.range.location > cursor {
                appendPlain(ns.substring(with: NSRange(location: cursor, length: m.range.location - cursor)))
            }
            appendLink(idx)
            referenced.insert(idx)
            cursor = m.range.location + m.range.length
        }

        if cursor < ns.length {
            appendPlain(ns.substring(from: cursor))
        }

        if !images.isEmpty {
            let unreferenced = (1...images.count).filter { !referenced.contains($0) }
            if !unreferenced.isEmpty && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                if !text.hasSuffix(" ") && !text.hasSuffix("\n") {
                    appendPlain(" ")
                }
                for (pos, idx) in unreferenced.enumerated() {
                    if pos > 0 { appendPlain(" ") }
                    appendLink(idx)
                }
            }
        }

        return result
    }

    var body: some View {
        HubSelectablePlainText(
            text: text,
            attributed: attributedContent,
            onOpenURL: { url in
                if url.scheme == "pebble-img",
                   let host = url.host,
                   let idx = Int(host),
                   idx >= 1,
                   idx <= images.count {
                    onPreviewMedia?(images[idx - 1])
                }
            }
        )
        .tint(linkColor)
        .environment(\.openURL, OpenURLAction { url in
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

struct MessageMediaGrid: View {
    @Environment(HubStore.self) private var hub
    var media: [MessageMedia]?
    var hideImages: Bool = false
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil

    var body: some View {
        let all = media ?? []
        let imageItems = hideImages ? [] : all.filter(\.isImage)
        let fileItems = all.filter { !$0.isImage }
        if !imageItems.isEmpty {
            let cols = imageItems.count == 1
                ? [GridItem(.flexible())]
                : [GridItem(.flexible(), spacing: 8), GridItem(.flexible(), spacing: 8)]
            LazyVGrid(columns: cols, spacing: 8) {
                ForEach(imageItems) { img in
                    Button {
                        onPreviewMedia?(img)
                    } label: {
                        AuthMediaImage(path: img.thumbURL(480))
                            .frame(maxWidth: imageItems.count == 1 ? 280 : .infinity, maxHeight: 240)
                            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                    .buttonStyle(PressStyle())
                    .accessibilityLabel(img.name ?? hub.t("imageAltFallback"))
                }
            }
        }
        if !fileItems.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(fileItems) { file in
                    FileAttachmentRow(file: file)
                }
            }
        }
    }
}

private struct SharedFileURL: Identifiable {
    let id = UUID()
    let url: URL
}

struct FileAttachmentRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var file: MessageMedia
    @State private var loading = false
    @State private var shareItem: SharedFileURL?
    @State private var errMsg = ""

    private var displayName: String {
        let n = (file.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return n.isEmpty ? file.id : n
    }

    private var sizeLabel: String {
        guard let bytes = file.size, bytes > 0 else { return "" }
        return ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Button {
                downloadAndShare()
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "doc.fill")
                        .font(AppFont.font(.cardTitle))
                        .foregroundStyle(p.text2)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(displayName)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        if !sizeLabel.isEmpty {
                            Text(sizeLabel)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                    }
                    Spacer(minLength: 8)
                    if loading {
                        ProgressView().controlSize(platformProgressControlSize)
                    } else {
                        Image(systemName: "arrow.down.circle")
                            .font(AppFont.font(.cardTitle))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
                .frame(minHeight: platformMinHitTarget)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
            .buttonStyle(PressStyle())
            .accessibilityLabel(sizeLabel.isEmpty ? displayName : "\(displayName), \(sizeLabel)")
            .accessibilityHint(hub.t("openQuickLook"))
            .disabled(loading)

            if !errMsg.isEmpty {
                Text(errMsg).font(AppFont.font(.caption)).foregroundStyle(p.danger)
            }
        }
        #if os(iOS)
        .sheet(item: $shareItem) { item in
            ShareSheet(items: [item.url])
        }
        #endif
    }

    private func downloadAndShare() {
        loading = true
        errMsg = ""
        Task {
            do {
                let data = try await hub.fetchMediaData(file.url)
                let safeId = sanitizeTempFileName(file.id, fallback: UUID().uuidString)
                let fname = sanitizeTempFileName(displayName, fallback: safeId)
                #if os(macOS)
                let panel = NSSavePanel()
                panel.nameFieldStringValue = fname
                if panel.runModal() == .OK, let dst = panel.url {
                    try data.write(to: dst, options: .atomic)
                }
                #else
                let dir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-files-\(safeId)", isDirectory: true)
                try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                let dst = dir.appendingPathComponent(fname, isDirectory: false)
                guard dst.standardizedFileURL.path.hasPrefix(dir.standardizedFileURL.path + "/") else {
                    throw HubError(message: hub.t("downloadFailed"))
                }
                try data.write(to: dst, options: .atomic)
                shareItem = SharedFileURL(url: dst)
                #endif
            } catch {
                errMsg = hub.t("downloadFailed")
            }
            loading = false
        }
    }
}

struct AuthMediaImage: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var path: String
    var placeholderHeight: CGFloat = 120
    @State private var image: PlatformImage?

    private var cacheKey: String {
        "\(hub.baseURL)|\(path)"
    }

    var body: some View {
        let resolvedImage = image ?? AuthMediaImageCache.image(forKey: cacheKey)
        Group {
            if let resolvedImage {
                Image(platform: resolvedImage)
                    .resizable()
                    .scaledToFill()
            } else {
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(p.s1)
                    .frame(height: placeholderHeight)
                    .overlay { ProgressView() }
            }
        }
        .task(id: cacheKey) {
            if let cached = AuthMediaImageCache.image(forKey: cacheKey) {
                image = cached
                return
            }
            image = nil
            guard let data = try? await hub.fetchMediaData(path), !Task.isCancelled else { return }
            let decoded = await decodePlatformImage(from: data, maxPixelSize: 1024)
            guard !Task.isCancelled else { return }
            if let decoded {
                AuthMediaImageCache.insert(decoded, forKey: cacheKey)
            }
            image = decoded
        }
    }
}

struct MediaPreviewSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(HubStore.self) private var hub
    var media: MessageMedia
    @State private var image: PlatformImage?
    @State private var loadError = false
    @State private var retrySeq = 0

    var body: some View {
        HubSheetScaffold(
            title: media.name ?? "",
            onClose: { dismiss() }
        ) {
            ZStack {
                Color.black.ignoresSafeArea()
                if let image {
                    Image(platform: image)
                        .resizable()
                        .scaledToFit()
                        .padding()
                        .accessibilityLabel(media.name ?? hub.t("imageAltFallback"))
                } else if loadError {
                    ContentUnavailableView {
                        Label(media.name ?? hub.t("imageAltFallback"), systemImage: "photo")
                    } description: {
                        Text(hub.t("opFailed"))
                    } actions: {
                        Button(hub.t("retry")) {
                            retrySeq += 1
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.white)
                        .foregroundStyle(.black)
                        .controlSize(platformControlSize)
                    }
                } else {
                    ProgressView().tint(.white)
                }
            }
        }
        .hubSheetFrame(width: 720, height: 560)
        .preferredColorScheme(.dark)
        .environment(\.palette, Palette.dark)
        .task(id: "\(media.url)|\(retrySeq)") {
            image = nil
            loadError = false
            do {
                let data = try await hub.fetchMediaData(media.url)
                guard !Task.isCancelled else { return }
                if let decoded = await decodePlatformImage(from: data, maxPixelSize: 2048), !Task.isCancelled {
                    image = decoded
                } else if !Task.isCancelled {
                    loadError = true
                }
            } catch {
                if !Task.isCancelled { loadError = true }
            }
        }
    }
}
