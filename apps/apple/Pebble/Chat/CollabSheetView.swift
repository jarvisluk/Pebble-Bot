import SwiftUI

private func cleanCollabDisplayText(_ raw: String) -> String {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    let stripped = stripCollabWrapperHeaders(trimmed)
    return stripped.isEmpty ? trimmed : stripped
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

struct CollabFoldRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.displayScale) private var displayScale

    var botId: String
    var peerId: String
    var items: [ChatMessage]
    var status: CollabGroupStatus
    var inSidebar: Bool = false
    var expanded: Bool
    var onToggleExpand: () -> Void
    var onPreviewMedia: ((MessageMedia) -> Void)? = nil

    @State private var expandedItemIds: Set<String> = []

    private var botIdx: Int { hub.botIndex(for: botId) ?? 0 }
    private var peerIdx: Int { hub.botIndex(for: peerId) ?? -1 }
    private var botObj: BotStatus? { hub.bot(for: botId) }
    private var peerObj: BotStatus? { peerIdx >= 0 ? hub.bots[peerIdx] : nil }
    private var botName: String { botObj?.displayName ?? botId }
    private var peerName: String { peerObj?.displayName ?? peerId }

    private var statusText: String {
        switch status {
        case .running: return hub.t("collabStatusRunning")
        case .completed: return hub.t("collabStatusCompleted")
        case .failed: return hub.t("collabStatusFailed")
        }
    }

    private var statusColor: Color {
        switch status {
        case .running: return p.busyInk
        case .completed: return p.mute
        case .failed: return p.danger
        }
    }

    var body: some View {
        let participants = resolveCollabParticipantNames(items: items, activeBotName: botName, peerName: peerName)
        let pairLabel = "\(participants.firstSenderName) ↔ \(participants.firstTargetName)"
        let summary = summarizeCollabGroup(items: items, fallback: hub.t("collabFallbackSummary"))
        let countParens = items.count >= 2 ? hub.t("collabCountParens", ["count": "\(items.count)"]) : ""
        let countLabel = hub.t("collabCount", ["count": "\(items.count)"])
        let a11ySummary = expanded
            ? countLabel
            : (countParens.isEmpty ? summary : "\(summary) \(countParens)")
        let a11yLabel = "\(pairLabel), \(a11ySummary), \(statusText)"
        let expandedBg: Color = inSidebar ? p.s1 : p.card
        let hairline: CGFloat = 1 / max(1, displayScale)
        let dividerColor: Color = p.s2.opacity(p.dark ? 0.6 : 0.75)
        let hPad: CGFloat = (inSidebar || compact) ? 12 : 14

        Group {
            if expanded {
                let containerShape = RoundedRectangle(cornerRadius: ChatStreamMetrics.l3CornerRadius, style: .continuous)
                let botCollab = p.botCollab(botId, botIdx, custom: botObj?.color)
                let peerCollab = p.botCollab(peerId, max(0, peerIdx), custom: peerObj?.color)
                VStack(alignment: .leading, spacing: 0) {
                    Button(action: onToggleExpand) {
                        HStack(spacing: 6) {
                            Image(systemName: "arrow.left.arrow.right")
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.lilacInk)
                                .accessibilityHidden(true)
                            Text(pairLabel)
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .layoutPriority(1)
                            Text("·")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                            Text(countLabel)
                                .font(AppFont.font(.caption))
                                .monospacedDigit()
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                                .layoutPriority(3)
                            Spacer(minLength: 8)
                            Text(statusText)
                                .font(AppFont.font(.caption, weight: status == .completed ? .regular : .medium))
                                .foregroundStyle(statusColor)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                                .layoutPriority(3)
                            Image(systemName: "chevron.up")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                                .accessibilityHidden(true)
                        }
                        .padding(.horizontal, hPad)
                        .padding(.vertical, 6)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .hubCompactPillHitTarget()
                    }
                    .buttonStyle(PressStyle())
                    .hubMacScrollSafeClick(onToggleExpand)
                    .sensoryFeedback(.selection, trigger: expanded)
                    .accessibilityLabel(a11yLabel)
                    .accessibilityHint(hub.t("collabCollapseHint"))
                    .accessibilityIdentifier("chat.collab.fold.\(peerId)")

                    Rectangle()
                        .fill(dividerColor)
                        .frame(height: hairline)
                        .padding(.horizontal, hPad)

                    ForEach(Array(items.enumerated()), id: \.element.id) { idx, m in
                        if idx > 0 {
                            Rectangle()
                                .fill(dividerColor)
                                .frame(height: hairline)
                                .padding(.horizontal, hPad)
                        }
                        let isOut = m.role == "bot_out"
                        CollabEntryRow(
                            msg: m,
                            isOut: isOut,
                            senderId: isOut ? botId : peerId,
                            senderIdx: isOut ? botIdx : max(0, peerIdx),
                            senderObj: isOut ? botObj : peerObj,
                            senderName: isOut ? botName : peerName,
                            targetName: isOut ? peerName : botName,
                            accentInk: isOut ? botCollab.ink : peerCollab.ink,
                            surface: expandedBg,
                            expanded: expandedItemIds.contains(m.id),
                            onToggleExpand: {
                                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                                    if expandedItemIds.contains(m.id) {
                                        expandedItemIds.remove(m.id)
                                    } else {
                                        expandedItemIds.insert(m.id)
                                    }
                                }
                            },
                            onPreviewMedia: { media in
                                onPreviewMedia?(media)
                            },
                            onOpenMediaInStage: { media in
                                router.openMediaAttachment(
                                    botId: botId,
                                    media: media,
                                    compact: compact,
                                    verticalIsCompact: verticalCompact
                                )
                            }
                        )
                        .padding(.horizontal, hPad)
                        .padding(.top, platformIsTouch ? 2 : 8)
                        .padding(.bottom, 12)
                    }
                }
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
                .background(expandedBg, in: containerShape)
                .overlay(containerShape.stroke(dividerColor, lineWidth: hairline))
                .clipShape(containerShape)
                .transition(.opacity)
            } else {
                Button(action: onToggleExpand) {
                    HStack(spacing: 6) {
                        Image(systemName: "arrow.left.arrow.right")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.lilacInk)
                            .frame(width: 14)
                            .accessibilityHidden(true)
                        Text(pairLabel)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(2)
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize()
                        Text(summary)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        if !countParens.isEmpty {
                            Text(countParens)
                                .font(AppFont.font(.caption))
                                .monospacedDigit()
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                                .layoutPriority(3)
                        }
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .fixedSize()
                        Text(statusText)
                            .font(AppFont.font(.caption, weight: status == .completed ? .regular : .medium))
                            .foregroundStyle(statusColor)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .layoutPriority(3)
                        Spacer(minLength: 6)
                        Image(systemName: "chevron.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .fixedSize()
                            .accessibilityHidden(true)
                    }
                    .padding(.vertical, 4)
                    .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
                    .hubCompactPillHitTarget()
                    .contentShape(Rectangle())
                }
                .buttonStyle(PressStyle())
                .hubMacScrollSafeClick(onToggleExpand)
                .sensoryFeedback(.selection, trigger: expanded)
                .accessibilityLabel(a11yLabel)
                .accessibilityHint(hub.t("collabExpandHint"))
                .accessibilityIdentifier("chat.collab.fold.\(peerId)")
            }
        }
        .onChange(of: expanded) { _, isOpen in
            if !isOpen && !expandedItemIds.isEmpty {
                expandedItemIds.removeAll()
            }
        }
    }
}
struct CollabSheetView: View {
    private struct CollabLoadTaskKey: Equatable { let botId: String; let peerId: String }
    @Environment(\.dismiss) private var dismiss; @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Environment(\.displayScale) private var displayScale; var botId: String; var peerId: String; var initialItems: [ChatMessage] = []; var onExpandedChange: ((Bool) -> Void)? = nil; var onClose: (() -> Void)? = nil; var onOpenMediaInStage: ((MessageMedia) -> Void)? = nil; @State private var history: [ChatMessage] = []; @State private var loading = false
    @State private var previewMedia: MessageMedia?
    @State private var localImageGallery: ImageGalleryPresentation? = nil
    @State private var expandedIds: Set<String> = []; private var botIdx: Int { hub.botIndex(for: botId) ?? 0 }; private var peerIdx: Int { hub.botIndex(for: peerId) ?? 0 }; private var botObj: BotStatus? { hub.bot(for: botId) }; private var peerObj: BotStatus? { hub.bot(for: peerId) }; private var botName: String { botObj?.displayName ?? botId }; private var peerName: String { peerObj?.displayName ?? peerId }; private var surface: Color { p.dark ? p.card : p.page }; private var items: [ChatMessage] { let peerTag = "bot:\(peerId)"; var map: [String: ChatMessage] = [:]; for m in initialItems { map[m.id] = m }; for m in history { map[m.id] = m }; for m in (hub.msgs[botId] ?? []) where (m.role == "bot_out" || m.role == "bot_in") && (m.from == peerTag || m.to == peerTag) { map[m.id] = m }; return map.values.sorted { ($0.createdAt ?? "") < ($1.createdAt ?? "") } }; private func shouldShowStamp(at idx: Int, list: [ChatMessage]) -> String? { guard let cur = list[idx].createdAt, !cur.isEmpty else { return nil }; if idx == 0 { let s = fastFormatStamp(cur); return s.isEmpty ? nil : s }; if let prev = list[idx - 1].createdAt, let d1 = parseISO(prev), let d2 = parseISO(cur), d2.timeIntervalSince(d1) <= 300 { return nil }; let s = fastFormatStamp(cur); return s.isEmpty ? nil : s }
    var body: some View {
        let list = items; let botCollab = p.botCollab(botId, botIdx, custom: botObj?.color); let peerCollab = p.botCollab(peerId, peerIdx, custom: peerObj?.color); let hairline: CGFloat = 1 / max(1, displayScale); let dividerColor: Color = p.s2.opacity(p.dark ? 0.6 : 0.75)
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
                    LazyVStack(alignment: .leading, spacing: 12) {
                        if loading && list.isEmpty { ProgressView().controlSize(platformProgressControlSize).frame(maxWidth: .infinity).padding(.top, 40) } else if list.isEmpty { Text(hub.t("collabEmpty")).font(AppFont.font(.secondary)).foregroundStyle(p.mute).frame(maxWidth: .infinity).padding(.top, 40) } else {
                            ForEach(Array(list.enumerated()), id: \.element.id) { idx, m in
                                if idx > 0 { Rectangle().fill(dividerColor).frame(height: hairline) }
                                if let stamp = shouldShowStamp(at: idx, list: list) { Text(stamp).font(AppFont.font(.caption)).foregroundStyle(p.mute).frame(maxWidth: .infinity).padding(.top, idx == 0 ? 0 : 4) }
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
                                        withAnimation(.easeOut(duration: 0.18)) { if expandedIds.contains(m.id) { expandedIds.remove(m.id) } else { expandedIds.insert(m.id) }; onExpandedChange?(!expandedIds.isEmpty) }
                                    },
                                    onPreviewMedia: { media in
                                        if media.isImage {
                                            openCollabImageGallery(for: media, in: list)
                                        } else if media.isPreviewableTextAttachment {
                                            previewMedia = media
                                        }
                                    },
                                    onOpenMediaInStage: onOpenMediaInStage
                                ).id(m.id)
                            }
                        }
                    }.padding(.horizontal, 16).padding(.vertical, 12)
                }.onChange(of: list.count) { _, count in if count > 2, let lastId = list.last?.id { proxy.scrollTo(lastId, anchor: .bottom) } }
            }
        }
        .hubSheetFrame(width: 520, height: 560).hubMarkdownFileLinks(botId: botId)
        .environment(\.markdownImagePreviewHandler) { rawURL, alt in
            openCollabMarkdownImage(urlString: rawURL, alt: alt, in: list)
        }
        .sheet(item: $previewMedia) { media in
            TextAttachmentPreviewSheet(mode: .sent(media))
                .environment(\.palette, p)
                .environment(\.colorScheme, p.dark ? .dark : .light)
                .environment(\.hubCompact, compact)
                .hubSheetFrame(width: 680, height: 560)
        }
        .hubImageGalleryHost(
            presentation: $localImageGallery,
            palette: p,
            compact: compact,
            verticalCompact: false,
            hub: hub
        )
        .task(id: CollabLoadTaskKey(botId: botId, peerId: peerId)) { loading = true; history = (try? await hub.loadCollabMessages(botId, peerId: peerId)) ?? []; loading = false }
    }
    private func presentGallery(_ pres: ImageGalleryPresentation) {
        if platformIsMacOS {
            router.imageGallery = pres
        } else {
            localImageGallery = pres
        }
    }
    private func openCollabImageGallery(for media: MessageMedia, in list: [ChatMessage]) {
        let fallback = hub.t("imageAltFallback")
        let gallery = ImageGalleryBuilder.build(messages: list, allowForward: false, fallbackName: fallback)
        if let idx = ImageGalleryBuilder.index(in: gallery, for: media) {
            presentGallery(ImageGalleryPresentation(items: gallery, initialIndex: idx, onForwardMessage: nil))
        } else {
            presentGallery(ImageGalleryPresentation(items: [ImageGalleryBuilder.item(from: media, fallbackName: fallback)], initialIndex: 0, onForwardMessage: nil))
        }
    }
    private func openCollabMarkdownImage(urlString: String, alt: String, in list: [ChatMessage]) {
        let fallback = hub.t("imageAltFallback")
        let gallery = ImageGalleryBuilder.build(messages: list, allowForward: false, fallbackName: fallback)
        if let idx = ImageGalleryBuilder.index(in: gallery, forURL: urlString) {
            presentGallery(ImageGalleryPresentation(items: gallery, initialIndex: idx, onForwardMessage: nil))
        } else {
            let item = ImageGalleryItem(
                id: "md:collab:\(urlString)",
                sourceKind: .markdownInline,
                url: urlString,
                thumbURL: urlString.hasPrefix("/") ? "\(urlString)\(urlString.contains("?") ? "&" : "?")thumb=480" : nil,
                localData: nil,
                localPreviewImage: nil,
                fileName: ImageGalleryBuilder.deriveFileName(url: urlString, name: nil, fallback: alt.isEmpty ? fallback : alt),
                mimeType: nil,
                alt: alt.isEmpty ? nil : alt,
                requiresAuth: urlString.hasPrefix("/"),
                mediaId: nil,
                messageId: nil,
                canForward: false
            )
            presentGallery(ImageGalleryPresentation(items: [item], initialIndex: 0, onForwardMessage: nil))
        }
    }
}
struct CollabEntryRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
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
    var onOpenMediaInStage: ((MessageMedia) -> Void)? = nil
    @State private var copied = false
    @State private var copySeq = 0

    private var displayText: String { cleanCollabDisplayText(msg.body) }
    private var collapsible: Bool { isLongCollabBody(displayText) }
    private var clamped: Bool { collapsible && !expanded }
    private var fadeColor: Color { surface }
    private var metaText: String {
        let clock = formatClockTime(msg.createdAt)
        let dur = formatDurationMs(msg.durationMs)
        let cost = (msg.costUsd ?? 0) > 0 ? String(format: "$%.4f", msg.costUsd!) : ""
        return [clock, dur, cost].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: platformIsTouch && !displayText.isEmpty ? 2 : 6) {
            HStack(spacing: 6) {
                BotAvatar(id: senderId, size: 16, index: senderIdx, avatar: senderObj?.avatar, color: senderObj?.color)
                Text(senderName)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .layoutPriority(2)
                Text("→ \(targetName)")
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .layoutPriority(1)
                Spacer(minLength: 6)
                if !metaText.isEmpty {
                    Text(metaText)
                        .font(AppFont.font(.caption))
                        .monospacedDigit()
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .layoutPriority(2)
                }
                if !displayText.isEmpty {
                    Button {
                        copyToClipboard(displayText)
                        copySeq += 1
                        PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) { copied = true }
                        DispatchQueue.main.asyncAfter(deadline: .now() + 1.4) {
                            PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) { copied = false }
                        }
                    } label: {
                        Image(systemName: copied ? "checkmark" : "doc.on.doc")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(copied ? p.sageInk : p.mute)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget, alignment: .trailing)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .help(hub.t(copied ? "copied" : "copy"))
                    .accessibilityLabel(hub.t(copied ? "copied" : "copy"))
                    .sensoryFeedback(.success, trigger: copySeq)
                }
            }
            if !displayText.isEmpty {
                let bodyToggle: (() -> Void)? = collapsible ? onToggleExpand : nil
                if clamped {
                    CollapsedHeightClampLayout(maxHeight: 148) {
                        MarkdownText(text: displayText)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .clipped()
                    .hubCollapsibleBodyTap(bodyToggle)
                    .overlay(alignment: .bottom) {
                        LinearGradient(colors: [fadeColor.opacity(0), fadeColor], startPoint: .top, endPoint: .bottom)
                            .frame(height: 48)
                            .allowsHitTesting(false)
                    }
                } else {
                    MarkdownText(text: displayText)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .hubCollapsibleBodyTap(bodyToggle)
                }
            }
            if let media = msg.media, !media.isEmpty {
                MessageMediaGrid(media: media, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: onOpenMediaInStage)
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
                    .padding(.vertical, 2)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .hubMacScrollSafeClick(onToggleExpand)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
