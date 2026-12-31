import SwiftUI

struct BackgroundActivitySummaryBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let display: BackgroundActivitySummaryDisplay
    let expanded: Bool
    let inSidebar: Bool
    let anchorKey: String
    let horizontalPadding: CGFloat
    let onToggleExpand: () -> Void

    var body: some View {
        Button(action: onToggleExpand) {
            HStack(spacing: 6) {
                Image(systemName: expanded ? "chevron.down" : "chevron.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                    .frame(width: 12)
                    .accessibilityHidden(true)
                if display.hasRunning {
                    ChatL3PulseDot(color: p.sageInk, animate: true)
                }
                Text(display.title)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .layoutPriority(2)
                if !display.neutralLine.isEmpty {
                    Text("· \(display.neutralLine)")
                        .font(AppFont.font(.caption))
                        .monospacedDigit()
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .layoutPriority(1)
                }
                if let failedPart = display.failedPart {
                    HStack(spacing: 4) {
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize()
                        Circle()
                            .fill(p.danger)
                            .frame(width: 6, height: 6)
                            .accessibilityHidden(true)
                        Text(failedPart)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .monospacedDigit()
                            .foregroundStyle(p.danger)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                    .layoutPriority(4)
                }
                Spacer(minLength: 4)
            }
            .padding(.horizontal, horizontalPadding)
            .padding(.vertical, expanded ? 6 : 4)
            .frame(maxWidth: expanded ? .infinity : (inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth), alignment: .leading)
            .hubCompactPillHitTarget()
            .contentShape(Rectangle())
        }
        .buttonStyle(PressStyle())
        .hubMacScrollSafeClick(onToggleExpand)
        .sensoryFeedback(.selection, trigger: expanded)
        .accessibilityLabel(display.accessibilityText)
        .accessibilityHint(expanded ? hub.t("chatBgActivityCollapseHint") : hub.t("chatBgActivityExpandHint"))
        .accessibilityValue(expanded ? "expanded" : "collapsed")
        .accessibilityIdentifier("chat.bgActivity.bundle.\(anchorKey)")
    }
}

private struct BackgroundActivityBundleItemView: View {
    @Environment(\.palette) private var p

    let element: ChatTimelineStreamElement
    let botId: String
    let parentColorHex: String
    let collabStatusByEntryId: [String: CollabGroupStatus]
    let expandedCollabIds: Set<String>
    let flashEntryId: String?
    let flashVisible: Bool
    let actions: ChatRowActions

    var body: some View {
        let isFlashing = flashEntryId == element.id
        Group {
            switch element {
            case let .row(row):
                switch row.entry {
                case let .collab(entryId, peerId, items, _):
                    CollabFoldRow(
                        botId: botId,
                        peerId: peerId,
                        items: items,
                        status: collabStatusByEntryId[entryId] ?? .completed,
                        inSidebar: true,
                        expanded: expandedCollabIds.contains(entryId),
                        onToggleExpand: { actions.onToggleCollabExpand?(entryId) },
                        onPreviewMedia: { actions.onPreviewMedia?($0) }
                    )
                case let .message(msg):
                    if let ref = msg.stage {
                        let targetBotId = (msg.botId ?? "").isEmpty ? botId : msg.botId!
                        SubBotTimelineCard(
                            botId: targetBotId,
                            stageRef: ref,
                            inSidebar: true,
                            parentColorHexOverride: targetBotId == botId ? parentColorHex : nil
                        )
                    }
                }
            case let .overlay(overlay):
                if case let .task(task) = overlay {
                    SubBotTimelineCard(
                        botId: botId,
                        task: task,
                        inSidebar: true,
                        parentColorHexOverride: parentColorHex
                    )
                }
            }
        }
        .background {
            if isFlashing {
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .fill(p.sel)
                    .padding(.horizontal, -6)
                    .padding(.vertical, -2)
                    .opacity(flashVisible ? 1 : 0)
                    .allowsHitTesting(false)
            }
        }
        .id(element.id)
    }
}

struct BackgroundActivityBundleRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.displayScale) private var displayScale

    let bundle: BackgroundActivityBundle<ChatTimelineStreamElement>
    let spacingBefore: ChatSpacingTier
    let suppressLeadingGap: Bool
    let botId: String
    let parentColorHex: String
    let inSidebar: Bool
    let expanded: Bool
    let collabStatusByEntryId: [String: CollabGroupStatus]
    let expandedCollabIds: Set<String>
    let flashEntryId: String?
    let flashVisible: Bool
    let actions: ChatRowActions

    private var leadingTimestamp: (visible: Bool, text: String, isFirstRow: Bool) {
        guard case let .row(firstRow) = bundle.items.first else {
            return (false, "", false)
        }
        return (firstRow.stampVisible, firstRow.stampText, firstRow.isFirstRow)
    }

    var body: some View {
        let stamp = leadingTimestamp
        let rowTopPad: CGFloat = (stamp.visible || stamp.isFirstRow || suppressLeadingGap) ? 0 : spacingBefore.points
        let display = BackgroundActivityGrouper.formatSummary(bundle.summary) { key, vars in
            hub.t(key, vars)
        }
        let expandedBg: Color = inSidebar ? p.s1 : p.card
        let hairline: CGFloat = 1 / max(1, displayScale)
        let dividerColor: Color = display.hasFailure
            ? p.danger.opacity(p.dark ? 0.36 : 0.30)
            : p.s2.opacity(p.dark ? 0.6 : 0.75)
        let hPad: CGFloat = (inSidebar || compact) ? 10 : 12
        let containerShape = RoundedRectangle(cornerRadius: ChatStreamMetrics.l3CornerRadius, style: .continuous)

        VStack(alignment: .leading, spacing: 0) {
            if stamp.visible {
                Text(stamp.text)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .frame(maxWidth: .infinity)
                    .padding(.top, (stamp.isFirstRow || suppressLeadingGap) ? 0 : ChatSpacingTier.turn.points)
                    .padding(.bottom, ChatSpacingTier.tight.points)
            }
            Group {
                if expanded {
                    VStack(alignment: .leading, spacing: 0) {
                        BackgroundActivitySummaryBar(
                            display: display,
                            expanded: true,
                            inSidebar: inSidebar,
                            anchorKey: bundle.anchorKey,
                            horizontalPadding: hPad,
                            onToggleExpand: { actions.onToggleBgActivityExpand?(bundle.id) }
                        )
                        Rectangle()
                            .fill(dividerColor)
                            .frame(height: hairline)
                            .padding(.horizontal, hPad)
                        VStack(alignment: .leading, spacing: ChatSpacingTier.tight.points) {
                            ForEach(bundle.items) { element in
                                BackgroundActivityBundleItemView(
                                    element: element,
                                    botId: botId,
                                    parentColorHex: parentColorHex,
                                    collabStatusByEntryId: collabStatusByEntryId,
                                    expandedCollabIds: expandedCollabIds,
                                    flashEntryId: flashEntryId,
                                    flashVisible: flashVisible,
                                    actions: actions
                                )
                            }
                        }
                        .padding(.horizontal, hPad)
                        .padding(.vertical, 8)
                    }
                    .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
                    .background(expandedBg, in: containerShape)
                    .overlay(containerShape.stroke(dividerColor, lineWidth: hairline))
                    .clipShape(containerShape)
                    .transition(.opacity)
                } else {
                    BackgroundActivitySummaryBar(
                        display: display,
                        expanded: false,
                        inSidebar: inSidebar,
                        anchorKey: bundle.anchorKey,
                        horizontalPadding: 0,
                        onToggleExpand: { actions.onToggleBgActivityExpand?(bundle.id) }
                    )
                }
            }
            .padding(.top, rowTopPad)
        }
    }
}
