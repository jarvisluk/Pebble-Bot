import SwiftUI
@MainActor func resolveReplySenderLabel(reply: MessageReplyTo, botName: String, hub: HubStore) -> String { let explicit = (reply.senderName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !explicit.isEmpty { return explicit }; switch (reply.role ?? "").lowercased() { case "user": return hub.t("msgSenderYou"); case "assistant", "agent_reply": return botName; default: return botName } }
func makeReplyExcerpt(_ sourceText: String, maxChars: Int = 200) -> String {
    guard !sourceText.isEmpty, maxChars > 0 else { return "" }
    var out = ""
    out.reserveCapacity(min(sourceText.utf8.count, maxChars + 4))
    var count = 0
    var needSpace = false
    var inLine = false
    var pendingTrailingSpaces = ""
    for ch in sourceText {
        if ch.isNewline {
            if inLine {
                needSpace = true
                inLine = false
                pendingTrailingSpaces.removeAll(keepingCapacity: true)
            }
            continue
        }
        if ch.isWhitespace {
            if !inLine {
                continue
            }
            pendingTrailingSpaces.append(ch)
            continue
        }
        if needSpace && count > 0 {
            if count >= maxChars {
                out.append("…")
                return out
            }
            out.append(" ")
            count &+= 1
            needSpace = false
        }
        if !pendingTrailingSpaces.isEmpty {
            for sp in pendingTrailingSpaces {
                if count >= maxChars {
                    out.append("…")
                    return out
                }
                out.append(sp)
                count &+= 1
            }
            pendingTrailingSpaces.removeAll(keepingCapacity: true)
        }
        if count >= maxChars {
            out.append("…")
            return out
        }
        out.append(ch)
        count &+= 1
        inLine = true
    }
    return out
}
@MainActor func makeMessageReplyTarget(msg: ChatMessage, botName: String, hub: HubStore, quote: String? = nil) -> MessageReplyTo {
    let trimmedQuote = (quote ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let sender: String
    switch msg.role { case "user": sender = hub.t("msgSenderYou"); case "assistant", "agent_reply": sender = botName; case "bot_in", "bot_out": let raw = ((msg.role == "bot_out" ? msg.to : msg.from) ?? ""); let peerId = raw.hasPrefix("bot:") ? String(raw.dropFirst(4)) : raw; sender = hub.bot(for: peerId)?.displayName ?? (peerId.isEmpty ? botName : peerId); default: sender = botName }
    let sourceText = trimmedQuote.isEmpty ? msg.body : trimmedQuote
    let excerpt = makeReplyExcerpt(sourceText, maxChars: 200); return MessageReplyTo(messageId: msg.id, role: msg.role, senderName: sender, excerpt: excerpt, quote: trimmedQuote.isEmpty ? nil : trimmedQuote)
}
struct MessageReplyReferenceCard: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var reply: MessageReplyTo; var botName: String; var accentColor: Color; var onUserBubble: Bool = false; var onJump: ((String) -> Void)? = nil
    var body: some View {
        let sender = resolveReplySenderLabel(reply: reply, botName: botName, hub: hub); let snippet = reply.displayExcerpt.isEmpty ? hub.t("msgRepliedAttachment") : reply.displayExcerpt
        let onDarkUserBubble = onUserBubble && p.dark
        let fillColor = onDarkUserBubble
            ? Color.black.opacity(0.22)
            : (onUserBubble ? Color.black.opacity(0.06) : p.s1)
        let barColor = onDarkUserBubble ? Color.white.opacity(0.85) : accentColor
        let senderColor = onDarkUserBubble ? Color.white : accentColor
        let snippetColor = onDarkUserBubble ? Color.white.opacity(0.85) : p.text2
        let inner = HStack(alignment: .top, spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5, style: .continuous).fill(barColor).frame(width: 2.5)
            VStack(alignment: .leading, spacing: 2) {
                Text(sender).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(senderColor).lineLimit(1)
                Text(snippet).font(AppFont.font(.caption)).foregroundStyle(snippetColor).lineLimit(2).truncationMode(.tail).multilineTextAlignment(.leading)
            }.frame(maxWidth: .infinity, alignment: .leading)
        }.fixedSize(horizontal: false, vertical: true).padding(.horizontal, 8).padding(.vertical, 6).background(fillColor, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        if let onJump { Button { onJump(reply.messageId) } label: { inner }.buttonStyle(PressStyle()).accessibilityLabel(hub.t("msgJumpToReplied")).accessibilityValue("\(sender): \(snippet)").help(hub.t("msgJumpToReplied")) } else { inner }
    }
}
struct ComposerReplyPreviewBar: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var reply: MessageReplyTo; var botName: String; var accentColor: Color; var onCancel: () -> Void
    var body: some View {
        let sender = resolveReplySenderLabel(reply: reply, botName: botName, hub: hub); let snippet = reply.displayExcerpt.isEmpty ? hub.t("msgRepliedAttachment") : reply.displayExcerpt
        HStack(spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5, style: .continuous).fill(accentColor).frame(width: 2.5)
            VStack(alignment: .leading, spacing: 1) {
                Text(hub.t("msgReplyingTo", ["sender": sender])).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(accentColor).lineLimit(1)
                Text(snippet).font(AppFont.font(.caption)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.tail)
            }.frame(maxWidth: .infinity, alignment: .leading)
            Button { onCancel() } label: { Image(systemName: "xmark").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).hubTouchTarget() }.buttonStyle(.borderless).accessibilityLabel(hub.t("msgCancelReply")).help(hub.t("msgCancelReply"))
        }.fixedSize(horizontal: false, vertical: true).padding(.leading, 12).padding(.trailing, 6).padding(.vertical, 6).background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).accessibilityIdentifier("chat.composer.replyPreview")
    }
}
struct MessageSelectTextSheet: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var message: ChatMessage; var botName: String; var onQuote: (String) -> Void; var onDismiss: () -> Void; @State private var selectedText = ""; @State private var copied = false
    var body: some View {
        let hasSelection = !selectedText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        HubSheetScaffold(
            title: hub.t("msgSelectText"),
            closeTitle: hub.t("close"),
            onClose: onDismiss,
            actionTitle: hasSelection ? hub.t("msgQuoteSelection") : (copied ? hub.t("copied") : hub.t("copy")),
            onAction: {
                if hasSelection { onQuote(selectedText); onDismiss() } else { copyToClipboard(message.body); copied = true; DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { copied = false } }
            }
        ) {
            VStack(spacing: 0) { HubFreeSelectTextView(text: message.body, selectedText: $selectedText).frame(maxWidth: .infinity, maxHeight: .infinity) }.background(p.page)
        }
    }
}
