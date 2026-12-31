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
                    Text(hub.t("msgForwardingFrom", ["bot": forward.sourceBotName]))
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
    var message: ChatMessage
    var onDismiss: () -> Void
    var onSelectTarget: (_ targetBot: BotStatus) -> Void

    @State private var searchText = ""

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
        let preview = MessageForwardLogic.previewSnippet(message.body, maxLen: 220)
        let attCount = message.media?.count ?? 0

        HubSheetScaffold(
            title: hub.t("msgForwardTargetLabel"),
            closeTitle: hub.t("cancel"),
            onClose: onDismiss
        ) {
            Form {
                if !preview.isEmpty || attCount > 0 {
                    Section(hub.t("msgForwardPreviewLabel")) {
                        VStack(alignment: .leading, spacing: 6) {
                            if !preview.isEmpty {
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
