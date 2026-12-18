import SwiftUI

private struct InterimShimmerFooter: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var text: String
    @State private var pulse = false

    var body: some View {
        let active = windowVisible && !reduceMotion
        Text(text)
            .font(AppFont.font(.caption))
            .foregroundStyle(p.mute)
            .lineLimit(1)
            .truncationMode(.tail)
            .opacity(active ? (pulse ? 0.42 : 0.96) : 0.82)
            .animation(active ? .easeInOut(duration: 1.1).repeatForever(autoreverses: true) : nil, value: pulse)
            .task(id: active) { pulse = active }
    }
}

private struct ElapsedTimerLabel: View {
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    var startedDate: Date?
    var turnId: String
    var startedAt: Int64?
    @State private var tick = Date()

    private var text: String {
        guard let started = startedDate else { return "" }
        let elapsed = max(0, tick.timeIntervalSince(started) * 1000)
        return elapsed >= 1000 ? formatDurationMs(elapsed) : ""
    }

    var body: some View {
        Group {
            let t = text
            if !t.isEmpty {
                Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize()
                Text(t).font(AppFont.font(.caption)).monospacedDigit().foregroundStyle(p.mute).fixedSize()
            }
        }
        .task(id: "\(turnId)|\(startedAt ?? 0)|\(windowVisible)") {
            guard windowVisible, startedDate != nil else { return }
            tick = Date()
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(1))
                if Task.isCancelled { break }
                tick = Date()
            }
        }
    }
}

struct LiveTurnCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var botId: String
    var avatarIndex: Int = -1
    var avatar: String? = nil
    var avatarColor: String? = nil
    var inSidebar: Bool = false

    private var channel: BotLiveChannel { hub.botLiveChannel(botId) }
    private var live: LiveTurn? { channel.liveTurn }
    private var activeTool: String { channel.activeTool }

    private var waitingHuman: Bool {
        let snap = hub.cachedAttentionSnapshot()
        return snap.approvalBotIds.contains(botId)
            || snap.questionBotIds.contains(botId)
            || snap.secretBotIds.contains(botId)
    }

    private func statusLabel(for live: LiveTurn, preSortedSteps: [LiveTurnStep]) -> String {
        let chips = aggregateToolChips(steps: preSortedSteps, fallbackTools: live.tools)
        let semantic = formatToolSummary(chips) { k, vars in hub.t(k, vars) }
        if !semantic.isEmpty { return semantic }
        if !activeTool.isEmpty { return hub.t("callingTool", ["tool": activeTool]) }
        return hub.t("processing")
    }

    private var shimmerLabel: String {
        if !activeTool.isEmpty { return hub.t("callingTool", ["tool": activeTool]) }
        return hub.t("thinking")
    }

    private func isExpanded(for live: LiveTurn) -> Bool {
        hub.expandedLiveTurnIds.contains(hub.liveTurnExpandKey(botId: botId, turnId: live.turnId))
    }

    private func toggleExpanded(for live: LiveTurn) {
        let key = hub.liveTurnExpandKey(botId: botId, turnId: live.turnId)
        if hub.expandedLiveTurnIds.contains(key) {
            hub.expandedLiveTurnIds.remove(key)
        } else {
            hub.expandedLiveTurnIds.insert(key)
        }
    }

    var body: some View {
        if let live {
            let sortedSteps = live.sortedSteps
            let label = statusLabel(for: live, preSortedSteps: sortedSteps)
            let timelineItems = buildLiveTimeline(for: live, preSortedSteps: sortedSteps)
            let expanded = isExpanded(for: live)
            let visibleItems = visibleLiveTimelineItems(from: timelineItems, expanded: expanded)
            let canToggle = !timelineItems.isEmpty
            let mood = pebbleMoodFor(
                tool: (live.lastTool ?? "").isEmpty ? activeTool : live.lastTool,
                interimKind: live.interimKind,
                waiting: waitingHuman
            )
            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                VStack(alignment: .leading, spacing: 8) {
                    if canToggle {
                        Button {
                            withAnimation(.easeOut(duration: 0.18)) { toggleExpanded(for: live) }
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: "chevron.right")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.mute)
                                    .rotationEffect(.degrees(expanded ? 90 : 0))
                                    .fixedSize()
                                BotAvatar(id: botId, size: 20, index: avatarIndex, avatar: avatar, color: avatarColor, showBusyDot: false, mood: mood)
                                    .fixedSize()
                                Text(label)
                                    .font(AppFont.font(.caption, weight: .medium))
                                    .foregroundStyle(p.text2)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                                ElapsedTimerLabel(startedDate: live.startedDate, turnId: live.turnId, startedAt: live.startedAt)
                            }
                            .padding(.vertical, 2)
                            .hubCompactPillHitTarget()
                        }
                        .buttonStyle(PressStyle())
                        .sensoryFeedback(.selection, trigger: expanded)
                        .accessibilityElement(children: .combine)
                        .accessibilityLabel(label)
                        .accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
                        .accessibilityIdentifier("chat.liveTurn.card")
                    } else {
                        HStack(spacing: 6) {
                            BotAvatar(id: botId, size: 20, index: avatarIndex, avatar: avatar, color: avatarColor, showBusyDot: false, mood: mood)
                                .fixedSize()
                            Text(label)
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                            ElapsedTimerLabel(startedDate: live.startedDate, turnId: live.turnId, startedAt: live.startedAt)
                        }
                        .padding(.vertical, 2)
                        .accessibilityElement(children: .combine)
                        .accessibilityLabel(label)
                        .accessibilityIdentifier("chat.liveTurn.card")
                    }

                    if let plan = live.plan, plan.total > 0 {
                        planHeader(plan)
                    }

                    if !visibleItems.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            ForEach(visibleItems) { item in
                                timelineItemView(item, expanded: expanded)
                            }
                        }
                    }
                }
            }
        } else {
            let mood = pebbleMoodFor(tool: activeTool, interimKind: nil, waiting: waitingHuman)
            ChatBubbleRowLayout(
                alignment: .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: false),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                HStack(spacing: 6) {
                    BotAvatar(id: botId, size: 20, index: avatarIndex, avatar: avatar, color: avatarColor, showBusyDot: false, mood: mood)
                        .fixedSize()
                    Text(activeTool.isEmpty ? hub.t("processing") : hub.t("callingTool", ["tool": activeTool]))
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                .padding(.vertical, 4)
                .accessibilityIdentifier("chat.liveTurn.card")
            }
        }
    }

    @ViewBuilder
    private func timelineItemView(_ item: LiveTimelineItem, expanded: Bool) -> some View {
        switch item {
        case let .thought(_, _, text, isStreaming, _):
            VStack(alignment: .leading, spacing: 4) {
                Text(text)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .lineSpacing(3)
                    .lineLimit(expanded ? nil : 3)
                    .truncationMode(.tail)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if isStreaming {
                    InterimShimmerFooter(text: shimmerLabel)
                }
            }
            .padding(.leading, 10)
            .padding(.vertical, 2)
            .overlay(alignment: .leading) {
                RoundedRectangle(cornerRadius: 1, style: .continuous)
                    .fill(p.s2)
                    .frame(width: 2)
            }

        case let .toolBurst(_, chips, _, _, isActive):
            let chipCap = compact ? 3 : 4
            let overflow = (!expanded && chips.count > chipCap) ? (chips.count - chipCap) : 0
            let shownChips = overflow > 0 ? Array(chips.prefix(chipCap)) : chips
            FlowLayout(spacing: 6) {
                ForEach(Array(shownChips.enumerated()), id: \.offset) { _, chip in
                    Text(chip)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 3)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                }
                if overflow > 0 {
                    Text("+\(overflow)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 3)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                }
                if isActive {
                    ProgressView()
                        .controlSize(platformInlineProgressControlSize)
                        .padding(.leading, 2)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

        case let .prose(_, _, text, isStreaming, _):
            VStack(alignment: .leading, spacing: 6) {
                MarkdownText(text: text, isStreaming: isStreaming)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if isStreaming {
                    InterimShimmerFooter(text: shimmerLabel)
                }
            }
            .padding(.horizontal, inSidebar ? 12 : (compact ? 14 : 16))
            .padding(.vertical, inSidebar ? 9 : 10)
            .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        }
    }

    @ViewBuilder
    private func planHeader(_ plan: LiveTurnPlan) -> some View {
        HStack(spacing: 5) {
            Image(systemName: "checklist")
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.mute)
                .fixedSize()
            Text(hub.t("planProgress", ["done": "\(plan.done)", "total": "\(plan.total)"]))
                .font(AppFont.font(.caption, weight: .semibold))
                .monospacedDigit()
                .foregroundStyle(p.text2)
                .fixedSize()
            if let rawCur = plan.current {
                let cur = fastTrimWhitespace(rawCur)
                if !cur.isEmpty {
                    Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize()
                    Text(cur)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
            }
        }
    }
}
