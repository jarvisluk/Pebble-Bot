import SwiftUI

private func cleanCollabDisplayText(_ raw: String) -> String {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard trimmed.hasPrefix("[") else { return trimmed }
    guard let nl = trimmed.firstIndex(of: "\n") else { return trimmed }
    let header = String(trimmed[..<nl])
    if (header.hasPrefix("[Message from bot:") || header.hasPrefix("[Async reply from bot:")) && header.hasSuffix("]") {
        let rest = String(trimmed[trimmed.index(after: nl)...]).trimmingCharacters(in: .whitespacesAndNewlines)
        if !rest.isEmpty { return rest }
    }
    return trimmed
}

private func isLongCollabBody(_ text: String) -> Bool {
    if text.count > 260 { return true }
    var lines = 0
    for ch in text where ch == "\n" {
        lines += 1
        if lines >= 6 { return true }
    }
    return false
}

struct CollabPillRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var botId: String
    var peerId: String
    var items: [ChatMessage]

    @State private var showDetail = false
    @State private var hasExpandedItem = false

    private var peerIdx: Int { hub.bots.firstIndex { $0.id == peerId } ?? -1 }
    private var peerBot: BotStatus? { peerIdx >= 0 ? hub.bots[peerIdx] : nil }
    private var peerName: String { peerBot?.displayName ?? peerId }

    private var popoverHeight: CGFloat {
        if hasExpandedItem { return 540 }
        let count = items.count
        if count <= 1 { return 260 }
        if count == 2 { return 380 }
        if count <= 4 { return 440 }
        return 500
    }

    var body: some View {
        let peerCollab = p.botCollab(peerId, max(0, peerIdx), custom: peerBot?.color)
        Button {
            if !peerId.isEmpty { showDetail = true }
        } label: {
            HStack(spacing: 8) {
                BotAvatar(id: peerId, size: 16, index: peerIdx, avatar: peerBot?.avatar, color: peerBot?.color)
                Text("\(hub.t("collabWith", ["peer": peerName])) · \(hub.t("collabCount", ["count": "\(items.count)"]))")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(peerCollab.ink)
                    .lineLimit(1)
                Image(systemName: "chevron.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(peerCollab.ink.opacity(0.75))
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .background(peerCollab.bg, in: Capsule())
            .hubCompactPillHitTarget()
        }
        .buttonStyle(PressStyle())
        .accessibilityIdentifier("chat.collab.pill.\(peerId)")
        .popover(isPresented: $showDetail) {
            CollabSheetView(
                botId: botId,
                peerId: peerId,
                initialItems: items,
                onExpandedChange: { hasExpandedItem = $0 },
                onClose: { showDetail = false }
            )
            .frame(width: compact ? nil : 480, height: compact ? nil : popoverHeight)
            .animation(.easeOut(duration: 0.2), value: hasExpandedItem)
            .environment(hub)
            .environment(\.palette, p)
            .environment(\.hubCompact, compact)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .presentationCompactAdaptation(.popover)
        }
        .onChange(of: showDetail) { _, open in
            if !open { hasExpandedItem = false }
        }
    }
}

struct CollabSheetView: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var botId: String
    var peerId: String
    var initialItems: [ChatMessage] = []
    var onExpandedChange: ((Bool) -> Void)? = nil
    var onClose: (() -> Void)? = nil

    @State private var history: [ChatMessage] = []
    @State private var loading = false
    @State private var previewMedia: MessageMedia?
    @State private var expandedIds: Set<String> = []

    private var botIdx: Int { max(0, hub.bots.firstIndex { $0.id == botId } ?? 0) }
    private var peerIdx: Int { max(0, hub.bots.firstIndex { $0.id == peerId } ?? 0) }
    private var botObj: BotStatus? { hub.bots.first { $0.id == botId } }
    private var peerObj: BotStatus? { hub.bots.first { $0.id == peerId } }
    private var botName: String { botObj?.displayName ?? botId }
    private var peerName: String { peerObj?.displayName ?? peerId }
    private var surface: Color { p.dark ? p.card : p.page }

    private var items: [ChatMessage] {
        let peerTag = "bot:\(peerId)"
        var map: [String: ChatMessage] = [:]
        for m in initialItems { map[m.id] = m }
        for m in history { map[m.id] = m }
        for m in (hub.msgs[botId] ?? []) where (m.role == "bot_out" || m.role == "bot_in") && (m.from == peerTag || m.to == peerTag) {
            map[m.id] = m
        }
        return map.values.sorted { ($0.createdAt ?? "") < ($1.createdAt ?? "") }
    }

    private func shouldShowStamp(at idx: Int, list: [ChatMessage]) -> String? {
        guard let cur = list[idx].createdAt, !cur.isEmpty else { return nil }
        if idx == 0 {
            let s = formatStamp(cur)
            return s.isEmpty ? nil : s
        }
        if let prev = list[idx - 1].createdAt,
           let d1 = parseISO(prev),
           let d2 = parseISO(cur),
           d2.timeIntervalSince(d1) <= 300 {
            return nil
        }
        let s = formatStamp(cur)
        return s.isEmpty ? nil : s
    }

    var body: some View {
        let list = items
        let botCollab = p.botCollab(botId, botIdx, custom: botObj?.color)
        let peerCollab = p.botCollab(peerId, peerIdx, custom: peerObj?.color)
        HubSheetScaffold(
            title: "\(botName) ↔ \(peerName)",
            closeTitle: hub.t("close"),
            onClose: {
                if let onClose { onClose() } else { dismiss() }
            },
            surface: surface
        ) {
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 14) {
                        if loading && list.isEmpty {
                            ProgressView()
                                .controlSize(platformProgressControlSize)
                                .frame(maxWidth: .infinity)
                                .padding(.top, 40)
                        } else if list.isEmpty {
                            Text(hub.t("collabEmpty"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                                .frame(maxWidth: .infinity)
                                .padding(.top, 40)
                        } else {
                            ForEach(Array(list.enumerated()), id: \.element.id) { idx, m in
                                if let stamp = shouldShowStamp(at: idx, list: list) {
                                    Text(stamp)
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                        .frame(maxWidth: .infinity)
                                        .padding(.top, idx == 0 ? 0 : 4)
                                }
                                let isOut = m.role == "bot_out"
                                CollabEntryRow(
                                    msg: m,
                                    isOut: isOut,
                                    senderId: isOut ? botId : peerId,
                                    senderIdx: isOut ? botIdx : peerIdx,
                                    senderObj: isOut ? botObj : peerObj,
                                    senderName: isOut ? botName : peerName,
                                    targetName: isOut ? peerName : botName,
                                    accentInk: isOut ? botCollab.ink : peerCollab.ink,
                                    surface: surface,
                                    expanded: expandedIds.contains(m.id),
                                    onToggleExpand: {
                                        withAnimation(.easeOut(duration: 0.18)) {
                                            if expandedIds.contains(m.id) {
                                                expandedIds.remove(m.id)
                                            } else {
                                                expandedIds.insert(m.id)
                                            }
                                            onExpandedChange?(!expandedIds.isEmpty)
                                        }
                                    },
                                    onPreviewMedia: { previewMedia = $0 }
                                )
                                .id(m.id)
                            }
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                }
                .onChange(of: list.count) { _, count in
                    if count > 2, let lastId = list.last?.id {
                        proxy.scrollTo(lastId, anchor: .bottom)
                    }
                }
            }
        }
        .hubSheetFrame(width: 520, height: 560)
        .hubMarkdownFileLinks(botId: botId)
        .sheet(item: $previewMedia) { media in
            MediaPreviewSheet(media: media)
                .environment(\.palette, p)
                .environment(\.colorScheme, p.dark ? .dark : .light)
        }
        .task(id: "\(botId)-\(peerId)") {
            loading = true
            history = (try? await hub.loadCollabMessages(botId, peerId: peerId)) ?? []
            loading = false
        }
    }
}

private struct CollabEntryRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var msg: ChatMessage
    var isOut: Bool
    var senderId: String
    var senderIdx: Int
    var senderObj: BotStatus?
    var senderName: String
    var targetName: String
    var accentInk: Color
    var surface: Color
    var expanded: Bool
    var onToggleExpand: () -> Void
    var onPreviewMedia: (MessageMedia) -> Void

    @State private var copied = false
    @State private var copySeq = 0

    private var displayText: String { cleanCollabDisplayText(msg.body) }
    private var collapsible: Bool { isLongCollabBody(displayText) }
    private var clamped: Bool { collapsible && !expanded }
    private var cardBg: Color { p.dark ? p.s1 : p.card }
    private var fadeColor: Color { isOut ? cardBg : surface }

    private var metaText: String {
        let clock = formatClockTime(msg.createdAt)
        let dur = formatDurationMs(msg.durationMs)
        let cost = (msg.costUsd ?? 0) > 0 ? String(format: "$%.4f", msg.costUsd!) : ""
        return [clock, dur, cost].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                BotAvatar(id: senderId, size: 16, index: senderIdx, avatar: senderObj?.avatar, color: senderObj?.color)
                Text(senderName)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                Text("→ \(targetName)")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
                Spacer(minLength: 8)
                if !metaText.isEmpty {
                    Text(metaText)
                        .font(AppFont.font(.caption))
                        .monospacedDigit()
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
                if !displayText.isEmpty {
                    Button {
                        copyToClipboard(displayText)
                        copySeq += 1
                        copied = true
                        DispatchQueue.main.asyncAfter(deadline: .now() + 1.4) {
                            copied = false
                        }
                    } label: {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(copied ? p.sageInk : p.mute)
                            .frame(minWidth: 24, minHeight: 24)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help(hub.t(copied ? "copied" : "copy"))
                    .accessibilityLabel(hub.t(copied ? "copied" : "copy"))
                    .sensoryFeedback(.success, trigger: copySeq)
                }
            }

            HStack(alignment: .top, spacing: 10) {
                Capsule()
                    .fill(accentInk.opacity(0.85))
                    .frame(width: 2.5)
                    .padding(.vertical, 2)

                VStack(alignment: .leading, spacing: 6) {
                    if !displayText.isEmpty {
                        if clamped {
                            Color.clear
                                .frame(height: 148)
                                .overlay(alignment: .topLeading) {
                                    MarkdownText(text: displayText)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                                .clipped()
                                .overlay(alignment: .bottom) {
                                    LinearGradient(
                                        colors: [fadeColor.opacity(0), fadeColor],
                                        startPoint: .top,
                                        endPoint: .bottom
                                    )
                                    .frame(height: 48)
                                    .allowsHitTesting(false)
                                }
                        } else {
                            MarkdownText(text: displayText)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }

                    if let media = msg.media, !media.isEmpty {
                        MessageMediaGrid(media: media, onPreviewMedia: onPreviewMedia)
                    }

                    if collapsible {
                        Button(action: onToggleExpand) {
                            HStack(spacing: 4) {
                                Text(hub.t(expanded ? "collabShowLess" : "collabShowMore"))
                                    .font(AppFont.font(.caption, weight: .medium))
                                Image(systemName: expanded ? "chevron.up" : "chevron.down")
                                    .font(AppFont.font(.caption, weight: .semibold))
                            }
                            .foregroundStyle(p.text2)
                            .padding(.top, 2)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.horizontal, isOut ? 12 : 0)
                .padding(.vertical, isOut ? 10 : 2)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background {
                    if isOut {
                        RoundedRectangle(cornerRadius: 10, style: .continuous)
                            .fill(cardBg)
                    }
                }
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
