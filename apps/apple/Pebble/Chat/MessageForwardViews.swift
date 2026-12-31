import SwiftUI

@MainActor
func resolveForwardedBotLabel(_ fwd: MessageForwardedFrom, hub: HubStore) -> String {
    if let live = hub.bot(for: fwd.botId)?.displayName, !live.isEmpty {
        return live
    }
    let explicit = fastTrimWhitespace(fwd.botName ?? "")
    if !explicit.isEmpty {
        return explicit
    }
    return fwd.botId
}

struct MessageForwardedTagView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var forwardedFrom: MessageForwardedFrom
    var onUserBubble: Bool = false

    var body: some View {
        let botLabel = resolveForwardedBotLabel(forwardedFrom, hub: hub)
        let fgColor: Color = {
            if onUserBubble {
                return p.dark ? Color.white.opacity(0.85) : p.text2
            }
            return p.mute
        }()
        HStack(spacing: 4) {
            Image(systemName: "arrowshape.turn.up.right")
                .font(AppFont.font(.caption, weight: .medium))
                .accessibilityHidden(true)
            Text(hub.t("msgForwardedFrom", ["bot": botLabel]))
                .font(AppFont.font(.caption, weight: .medium))
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .foregroundStyle(fgColor)
        .accessibilityIdentifier("chat.message.forwardedTag")
    }
}

struct ComposerForwardPreviewBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var forward: PendingForward
    var accentColor: Color
    var onCancel: () -> Void

    var body: some View {
        let rawSnippet = MessageForwardLogic.previewSnippet(forward.text, maxLen: 180)
        let snippet = rawSnippet.isEmpty ? hub.t("msgForwardAttachmentOnly") : rawSnippet
        let attCount = forward.media?.count ?? 0
        let itemCount = forward.items?.count ?? forward.messageIds?.count ?? 1
        let titleText = forward.isMerged
            ? hub.t("msgMergedForwardingFrom", ["bot": forward.sourceBotName, "count": "\(itemCount)"])
            : hub.t("msgForwardingFrom", ["bot": forward.sourceBotName])
        HStack(spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                .fill(accentColor)
                .frame(width: 2.5)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 4) {
                    Image(systemName: "arrowshape.turn.up.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(accentColor)
                        .accessibilityHidden(true)
                    Text(titleText)
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(accentColor)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    if attCount > 0 {
                        Text("· \(hub.t("msgForwardAttachments", ["count": "\(attCount)"]))")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                }
                Text(snippet)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Button {
                onCancel()
            } label: {
                Image(systemName: "xmark")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                    .hubTouchTarget()
            }
            .buttonStyle(.borderless)
            .accessibilityLabel(hub.t("msgForwardCancel"))
            .help(hub.t("msgForwardCancel"))
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.leading, 12)
        .padding(.trailing, 6)
        .padding(.vertical, 6)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .accessibilityIdentifier("chat.composer.forwardPreview")
    }
}

struct MessageForwardSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var sourceBotId: String
    var sourceBotName: String = ""
    var messages: [ChatMessage]
    var merged: Bool = false
    var onDismiss: () -> Void
    var onSelectTarget: (_ targetBot: BotStatus) -> Void

    @State private var searchText = ""

    private var resolvedSourceName: String {
        let trimmed = fastTrimWhitespace(sourceBotName)
        if !trimmed.isEmpty { return trimmed }
        return hub.bot(for: sourceBotId)?.displayName ?? sourceBotId
    }

    private var candidates: [BotStatus] {
        hub.orderedBots().filter { $0.id != sourceBotId }
    }

    private var filteredCandidates: [BotStatus] {
        let q = fastTrimWhitespace(searchText)
        guard !q.isEmpty else { return candidates }
        return candidates.filter { b in
            if b.displayName.range(of: q, options: .caseInsensitive) != nil { return true }
            if b.id.range(of: q, options: .caseInsensitive) != nil { return true }
            if let tag = b.tag, !tag.isEmpty, tag.range(of: q, options: .caseInsensitive) != nil { return true }
            if let desc = b.description, !desc.isEmpty, desc.range(of: q, options: .caseInsensitive) != nil { return true }
            return false
        }
    }

    var body: some View {
        let preview = (!merged ? MessageForwardLogic.previewSnippet(messages.first?.body ?? "", maxLen: 220) : "")
        let attCount = messages.reduce(0) { $0 + ($1.media?.count ?? 0) }
        let mergedLines: [String] = {
            guard merged else { return [] }
            let youLabel = hub.t("msgSenderYou")
            let attFallback = hub.t("msgForwardAttachmentOnly")
            var out: [String] = []
            for m in messages where out.count < 3 {
                let speaker = m.role.lowercased() == "user" ? youLabel : resolvedSourceName
                let snip = MessageForwardLogic.previewSnippet(m.body, maxLen: 90)
                let resolved = snip.isEmpty ? ((m.media?.isEmpty == false) ? attFallback : "") : snip
                if !resolved.isEmpty { out.append("\(speaker): \(resolved)") }
            }
            return out
        }()

        HubSheetScaffold(
            title: hub.t("msgForwardTargetLabel"),
            closeTitle: hub.t("cancel"),
            onClose: onDismiss
        ) {
            Form {
                if merged || !preview.isEmpty || attCount > 0 {
                    Section(hub.t("msgForwardPreviewLabel")) {
                        VStack(alignment: .leading, spacing: 6) {
                            if merged {
                                Text(hub.t("msgMergedForwardTitle", ["bot": resolvedSourceName, "count": "\(messages.count)"]))
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                ForEach(Array(mergedLines.enumerated()), id: \.offset) { _, line in
                                    Text(line)
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.text2)
                                        .lineLimit(1)
                                        .truncationMode(.tail)
                                }
                            } else if !preview.isEmpty {
                                Text(preview)
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(p.text)
                                    .lineLimit(3)
                                    .multilineTextAlignment(.leading)
                            }
                            if attCount > 0 {
                                HStack(spacing: 5) {
                                    Image(systemName: "paperclip")
                                        .font(AppFont.font(.caption))
                                        .accessibilityHidden(true)
                                    Text(hub.t("msgForwardAttachments", ["count": "\(attCount)"]))
                                        .font(AppFont.font(.caption, weight: .medium))
                                }
                                .foregroundStyle(p.text2)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .accessibilityIdentifier("chat.forward.preview")
                    }
                }

                Section(hub.t("msgForwardTargetLabel")) {
                    if candidates.isEmpty {
                        Text(hub.t("msgForwardNoTargets"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.mute)
                    } else {
                        HubSearchBar(
                            text: $searchText,
                            placeholder: hub.t("msgForwardSearchPh"),
                            identifier: "chat.forward.search"
                        )
                        if filteredCandidates.isEmpty {
                            Text(hub.t("msgForwardNoMatches"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        } else {
                            ForEach(filteredCandidates) { b in
                                let idx = hub.botIndex(for: b.id) ?? 0
                                Button {
                                    onSelectTarget(b)
                                } label: {
                                    HStack(spacing: 10) {
                                        BotAvatar(id: b.id, size: 28, index: idx, avatar: b.avatar, color: b.color)
                                        HStack(spacing: 6) {
                                            Text(b.displayName)
                                                .font(AppFont.font(.secondary, weight: .semibold))
                                                .foregroundStyle(p.text)
                                                .lineLimit(1)
                                                .truncationMode(.tail)
                                            if let tag = b.tag, !tag.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                                BotTagBadge(tag: tag, onSelected: false)
                                            }
                                        }
                                        Spacer(minLength: 4)
                                        Image(systemName: "chevron.right")
                                            .font(AppFont.font(.caption, weight: .semibold))
                                            .foregroundStyle(p.mute)
                                            .accessibilityHidden(true)
                                    }
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 6)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(HubListRowButtonStyle(selected: false, cornerRadius: 10))
                                .accessibilityIdentifier("chat.forward.target.\(b.id)")
                            }
                        }
                    }
                }
            }
            .hubForm()
        }
    }
}

struct MergedForwardCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var forwardedFrom: MessageForwardedFrom
    var parts: ForwardedMessageParts
    var accentColor: Color
    var onOpen: (() -> Void)? = nil

    var body: some View {
        let botLabel = resolveForwardedBotLabel(forwardedFrom, hub: hub)
        let onDark = p.dark
        let fill = onDark ? Color.black.opacity(0.22) : Color.black.opacity(0.06)
        let bar = onDark ? Color.white.opacity(0.85) : accentColor
        let titleColor = onDark ? Color.white : p.text
        let subColor = onDark ? Color.white.opacity(0.85) : p.text2
        let youLabel = hub.t("msgSenderYou")
        let attFallback = hub.t("msgForwardAttachmentOnly")
        let previewLines: [String] = parts.mergedItems.prefix(3).map { entry in
            let speaker = MessageForwardLogic.resolveMergedItemSpeaker(entry.item, botName: botLabel, youLabel: youLabel)
            let snip = MessageForwardLogic.previewSnippet(entry.item.text ?? "", maxLen: 80)
            let body = snip.isEmpty ? ((!entry.media.isEmpty || !(entry.item.mediaIds?.isEmpty ?? true)) ? attFallback : "") : snip
            return "\(speaker): \(body)"
        }
        let attCount = parts.forwardedMedia.count

        let cardContent = VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 5) {
                Image(systemName: "arrowshape.turn.up.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .accessibilityHidden(true)
                Text(hub.t("msgMergedForwardTitle", ["bot": botLabel, "count": "\(parts.mergedItems.count)"]))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            .foregroundStyle(titleColor)

            if !previewLines.isEmpty {
                HStack(alignment: .top, spacing: 7) {
                    RoundedRectangle(cornerRadius: 1.5, style: .continuous)
                        .fill(bar)
                        .frame(width: 2)
                    VStack(alignment: .leading, spacing: 2) {
                        ForEach(Array(previewLines.enumerated()), id: \.offset) { _, line in
                            Text(line)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(subColor)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .fixedSize(horizontal: false, vertical: true)
            }

            HStack(spacing: 6) {
                if attCount > 0 {
                    Text(hub.t("msgForwardAttachments", ["count": "\(attCount)"]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(subColor)
                }
                Spacer(minLength: 4)
                HStack(spacing: 2) {
                    Text(hub.t("msgMergedForwardOpen"))
                        .font(AppFont.font(.caption, weight: .medium))
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .accessibilityHidden(true)
                }
                .foregroundStyle(subColor)
            }
            .padding(.top, 2)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))

        if let onOpen {
            Button {
                onOpen()
            } label: {
                cardContent
            }
            .buttonStyle(PressStyle())
            .accessibilityIdentifier("chat.message.mergedForwardCard")
            .accessibilityLabel(hub.t("msgMergedForwardTitle", ["bot": botLabel, "count": "\(parts.mergedItems.count)"]))
        } else {
            cardContent
                .accessibilityIdentifier("chat.message.mergedForwardCard")
        }
    }
}

struct MergedForwardDetailSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubVerticalCompact) private var verticalCompact

    var message: ChatMessage
    var botId: String
    var onPreviewMedia: ((MessageMedia) -> Void)?
    var onDismiss: () -> Void

    var body: some View {
        let parts = MessageForwardLogic.resolveForwardedMessageParts(message)
        let fwd = message.forwardedFrom
        let botLabel = fwd.map { resolveForwardedBotLabel($0, hub: hub) } ?? "Bot"
        let youLabel = hub.t("msgSenderYou")
        let title = hub.t("msgMergedForwardTitle", ["bot": botLabel, "count": "\(parts.mergedItems.count)"])
        let copyText = MessageForwardLogic.formatSelectedMessagesForCopy(
            messages: parts.mergedItems.map { entry in
                ChatMessage(
                    id: entry.item.messageId ?? "",
                    role: entry.item.role ?? "assistant",
                    text: entry.item.text ?? "",
                    media: entry.media.isEmpty ? nil : entry.media,
                    createdAt: entry.item.createdAt
                )
            },
            botName: botLabel,
            youLabel: youLabel,
            attachmentFallback: hub.t("msgForwardAttachmentOnly")
        )

        HubSheetScaffold(
            title: title,
            closeTitle: hub.t("close"),
            onClose: onDismiss,
            actionTitle: copyText.isEmpty ? nil : hub.t("copy"),
            onAction: copyText.isEmpty ? nil : {
                copyToClipboard(copyText)
                hub.showToast(hub.t("copied"))
            }
        ) {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 10) {
                    ForEach(Array(parts.mergedItems.enumerated()), id: \.offset) { _, entry in
                        let speaker = MessageForwardLogic.resolveMergedItemSpeaker(entry.item, botName: botLabel, youLabel: youLabel)
                        let stamp = formatStamp(entry.item.createdAt)
                        let images = entry.media.filter(\.isImage)
                        let files = entry.media.filter { !$0.isImage }
                        let bodyText = fastTrimWhitespace(entry.item.text ?? "")
                        let isUser = (entry.item.role ?? "").lowercased() == "user"
                        let openMediaAction: (MessageMedia) -> Void = { m in
                            let targetBotId = (message.botId ?? "").isEmpty ? botId : message.botId!
                            router.openMediaAttachment(botId: targetBotId, media: m, compact: compact, verticalIsCompact: verticalCompact)
                        }

                        VStack(alignment: .leading, spacing: 6) {
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                Text(speaker)
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.text)
                                Spacer(minLength: 4)
                                if !stamp.isEmpty {
                                    Text(stamp)
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                }
                            }
                            if !bodyText.isEmpty {
                                MarkdownText(text: bodyText)
                            }
                            if !images.isEmpty {
                                UserImageThumbStrip(images: images, alignment: .leading, inSidebar: false, onPreviewMedia: onPreviewMedia)
                            }
                            if !files.isEmpty {
                                MessageMediaGrid(media: files, hideImages: true, onUserBubble: false, onPreviewMedia: onPreviewMedia, onOpenMediaInStage: openMediaAction)
                            }
                        }
                        .padding(12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(isUser ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                }
                .padding(16)
            }
            .background(p.page)
            .accessibilityIdentifier("chat.mergedForward.sheet")
        }
    }
}

struct ChatMultiSelectActionBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var selectedCount: Int
    var canForward: Bool
    var accentColor: Color
    var inDesktopSidebar: Bool = false
    var onCancel: () -> Void
    var onCopy: () -> Void
    var onForward: () -> Void

    var body: some View {
        let hPad: CGFloat = inDesktopSidebar ? 12 : (compact ? 12 : 24)
        HStack(spacing: 10) {
            Button(hub.t("cancel")) {
                onCancel()
            }
            .buttonStyle(.borderless)
            .foregroundStyle(p.text2)
            .accessibilityIdentifier("chat.multiselect.cancel")

            Text(hub.t("msgMultiSelectedCount", ["count": "\(selectedCount)"]))
                .font(AppFont.font(.secondary, weight: .semibold))
                .foregroundStyle(p.text)
                .lineLimit(1)
                .accessibilityIdentifier("chat.multiselect.count")

            Spacer(minLength: 4)

            Button(hub.t("copy")) {
                onCopy()
            }
            .buttonStyle(.bordered)
            .disabled(selectedCount == 0)
            .accessibilityIdentifier("chat.multiselect.copy")

            Button(hub.t("msgForward")) {
                onForward()
            }
            .buttonStyle(.borderedProminent)
            .tint(accentColor)
            .hubProminentForeground()
            .disabled(selectedCount == 0 || !canForward)
            .accessibilityIdentifier("chat.multiselect.forward")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(p.card, in: RoundedRectangle(cornerRadius: 24, style: .continuous))
        .frame(maxWidth: 760)
        .padding(.horizontal, hPad)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity)
        .accessibilityIdentifier("chat.multiselect.bar")
    }
}
