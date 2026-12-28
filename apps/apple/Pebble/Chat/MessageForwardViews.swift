import SwiftUI

@MainActor
func resolveForwardedBotLabel(_ fwd: MessageForwardedFrom, hub: HubStore) -> String {
    if let live = hub.bot(for: fwd.botId)?.displayName, !live.isEmpty {
        return live
    }
    let explicit = (fwd.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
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
        HStack(spacing: 4) {
            Image(systemName: "arrowshape.turn.up.right")
                .font(AppFont.font(.caption, weight: .medium))
                .accessibilityHidden(true)
            Text(hub.t("msgForwardedFrom", ["bot": botLabel]))
                .font(AppFont.font(.caption, weight: .medium))
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .foregroundStyle(onUserBubble ? p.text2 : p.mute)
        .accessibilityIdentifier("chat.message.forwardedTag")
    }
}

struct MessageForwardSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var sourceBotId: String
    var message: ChatMessage
    var onDismiss: () -> Void
    var onForwarded: (_ targetBotId: String, _ targetBotName: String) -> Void

    @State private var searchText = ""
    @State private var selectedBotId = ""
    @State private var note = ""
    @State private var submitting = false
    @State private var errorText = ""

    private var candidates: [BotStatus] {
        hub.bots.filter { $0.id != sourceBotId }
    }

    private var filteredCandidates: [BotStatus] {
        let q = searchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !q.isEmpty else { return candidates }
        return candidates.filter { b in
            let hay = "\(b.displayName) \(b.id) \(b.tag ?? "") \(b.description ?? "")".lowercased()
            return hay.contains(q)
        }
    }

    private var selectedBot: BotStatus? {
        candidates.first(where: { $0.id == selectedBotId })
    }

    private func submitForward() {
        guard let target = selectedBot, !submitting else { return }
        submitting = true
        errorText = ""
        let trimmedNote = note.trimmingCharacters(in: .whitespacesAndNewlines)
        Task { @MainActor in
            do {
                _ = try await hub.forwardMessage(
                    sourceBotId: sourceBotId,
                    messageId: message.id,
                    targetBotId: target.id,
                    note: trimmedNote.isEmpty ? nil : trimmedNote
                )
                submitting = false
                onForwarded(target.id, target.displayName)
            } catch {
                submitting = false
                errorText = hub.t("msgForwardFailed", ["err": errText(error, hub.t("opFailed"))])
            }
        }
    }

    var body: some View {
        let preview = makeReplyExcerpt(message.body, maxChars: 220)
        let attCount = message.media?.count ?? 0

        HubSheetScaffold(
            title: hub.t("msgForwardTitle"),
            closeTitle: hub.t("cancel"),
            onClose: { if !submitting { onDismiss() } },
            actionTitle: submitting ? hub.t("msgForwardSending") : hub.t("msgForwardConfirm"),
            actionDisabled: selectedBot == nil,
            loading: submitting,
            onAction: submitForward,
            actionIdentifier: "chat.forward.confirmBtn"
        ) {
            Form {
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
                                let isSelected = b.id == selectedBotId
                                let idx = hub.botIndex(for: b.id) ?? 0
                                Button {
                                    selectedBotId = b.id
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
                                                BotTagBadge(tag: tag, onSelected: isSelected)
                                            }
                                        }
                                        Spacer(minLength: 4)
                                        if isSelected {
                                            Image(systemName: "checkmark")
                                                .font(AppFont.font(.secondary, weight: .semibold))
                                                .foregroundStyle(p.accent)
                                                .accessibilityHidden(true)
                                        }
                                    }
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 6)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(HubListRowButtonStyle(selected: isSelected, cornerRadius: 10))
                                .disabled(submitting)
                                .accessibilityAddTraits(isSelected ? [.isSelected] : [])
                                .accessibilityIdentifier("chat.forward.target.\(b.id)")
                            }
                        }
                    }
                }

                Section(hub.t("msgForwardNoteLabel")) {
                    HubMultilineTextEditor(
                        text: $note,
                        placeholder: hub.t("msgForwardNotePh"),
                        accessibilityLabel: hub.t("msgForwardNoteLabel"),
                        fontRole: .secondary,
                        minHeight: 72,
                        maxHeight: 140,
                        disabled: submitting
                    )
                    .accessibilityIdentifier("chat.forward.note")
                    if !errorText.isEmpty {
                        Text(errorText)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                    }
                }
            }
            .hubForm()
        }
        .onAppear {
            if selectedBotId.isEmpty, candidates.count == 1 {
                selectedBotId = candidates[0].id
            }
        }
    }
}
