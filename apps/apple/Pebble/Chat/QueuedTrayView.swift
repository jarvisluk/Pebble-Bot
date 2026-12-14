import SwiftUI

struct QueuedTrayView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var items: [QueuedItem]
    var queuedCount: Int
    var queueHeld: Bool
    var running: Bool
    var supportsSteer: Bool
    var accent: Color
    var accentText: Color
    var soft: Color? = nil
    var inSidebar: Bool = false
    var subBotStyle: Bool = false
    var onResume: (() async throws -> Void)?
    var onSteerItem: ((Int64) async throws -> Void)?
    var onEditItem: ((Int64, String) async throws -> Void)?
    var onDeleteItem: ((Int64) async throws -> Void)?
    @Binding var errText: String

    @State private var expanded = false
    @State private var editingId: Int64? = nil
    @State private var editDraft = ""
    @State private var busyId: Int64? = nil
    @State private var resuming = false

    private let maxCollapsed = 3

    private func sourceLabel(for item: QueuedItem) -> String {
        switch item.resolvedKind {
        case "task":
            return hub.t("queueKindTask")
        case "bot":
            let rawFrom = (item.fromBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let src = (item.source ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let botRef: String
            if !rawFrom.isEmpty {
                botRef = rawFrom
            } else if src.hasPrefix("bot:") {
                botRef = String(src.dropFirst(4))
            } else if src.hasPrefix("bot_reply:") {
                botRef = String(src.dropFirst(10))
            } else {
                botRef = ""
            }
            return botRef.isEmpty ? hub.t("queueKindBotGeneric") : hub.t("queueKindBot", ["bot": botRef])
        case "routine":
            return hub.t("queueKindRoutine")
        case "ripple":
            return hub.t("queueKindRipple")
        case "system":
            return hub.t("queueKindSystem")
        default:
            return hub.t("subBotYou")
        }
    }

    var body: some View {
        let count = items.isEmpty ? queuedCount : items.count
        if count > 0 || queueHeld {
            VStack(alignment: .leading, spacing: 6) {
                if items.isEmpty || queueHeld || items.count > maxCollapsed {
                    heldOrSummaryBar(count: count)
                }

                if !items.isEmpty {
                    let visible = expanded ? items : Array(items.prefix(maxCollapsed))
                    ForEach(visible) { item in
                        if subBotStyle {
                            subBotRowView(item)
                        } else {
                            chatBubbleRowView(item)
                        }
                    }
                }
            }
            .padding(.top, 4)
            .accessibilityIdentifier("chat.composer.queueTray")
        }
    }

    @ViewBuilder
    private func heldOrSummaryBar(count: Int) -> some View {
        let hiddenCount = max(0, items.count - (expanded ? items.count : min(items.count, maxCollapsed)))
        HStack(spacing: 8) {
            HStack(spacing: 6) {
                Circle()
                    .fill(p.busy)
                    .frame(width: 6, height: 6)
                    .accessibilityHidden(true)
                Text(queueHeld ? hub.t("queuePaused") : hub.t("queueCount", ["n": count]))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .monospacedDigit()
                    .foregroundStyle(p.text2)
                if queueHeld && count > 0 {
                    Text("· \(hub.t("queueCount", ["n": count]))")
                        .font(AppFont.font(.caption))
                        .monospacedDigit()
                        .foregroundStyle(p.mute)
                }
            }

            Spacer(minLength: 4)

            if items.count > maxCollapsed {
                Button(expanded ? hub.t("queueCollapse") : hub.t("queueShowMore", ["n": hiddenCount])) {
                    expanded.toggle()
                }
                .buttonStyle(.borderless)
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.text2)
            }

            if queueHeld, let onResume {
                Button(hub.t("sendResume")) {
                    guard !resuming else { return }
                    resuming = true
                    Task {
                        do {
                            try await onResume()
                        } catch {
                            errText = error.localizedDescription
                        }
                        resuming = false
                    }
                }
                .buttonStyle(.borderedProminent)
                .controlSize(platformControlSize)
                .tint(accent)
                .hubProminentForeground(disabled: resuming)
                .disabled(resuming)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .background(p.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(
                    queueHeld ? p.busy.opacity(0.55) : p.s3,
                    style: StrokeStyle(lineWidth: 1, dash: [5, 4])
                )
        )
    }

    @ViewBuilder
    private func chatBubbleRowView(_ item: QueuedItem) -> some View {
        let isUser = item.isUserItem
        let editable = item.isEditable
        let isEditing = editable && editingId == item.id
        let isBusy = busyId == item.id
        let steerLabel = (running && !supportsSteer) ? hub.t("sendSteerQueuedFront") : hub.t("queueSteerNow")
        let statusLabel = item.mode == "queued_front" ? hub.t("queueFrontBadge") : hub.t("queueItemQueued")
        let displayText = item.text.isEmpty ? "[\(item.mediaCount ?? 1)]" : item.text
        let radius: CGFloat = inSidebar ? 16 : 20
        let hPad: CGFloat = inSidebar ? 12 : 16
        let vPad: CGFloat = inSidebar ? 9 : 10
        let fill: Color = isUser
            ? (soft ?? accent.opacity(0.14)).opacity(0.55)
            : (inSidebar ? p.s1 : p.card).opacity(0.65)
        let stroke: Color = isUser ? accent.opacity(0.55) : p.s3

        VStack(alignment: isUser ? .trailing : .leading, spacing: 4) {
            ChatBubbleRowLayout(
                alignment: isUser ? .trailing : .leading,
                maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar),
                maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)
            ) {
                VStack(alignment: .leading, spacing: 6) {
                    if !isUser {
                        HStack(spacing: 6) {
                            Circle()
                                .fill(p.busy)
                                .frame(width: 6, height: 6)
                                .accessibilityHidden(true)
                            Text(sourceLabel(for: item))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                        }
                    }

                    if isEditing {
                        inlineEditControls(itemId: item.id, isBusy: isBusy)
                    } else {
                        Text(displayText)
                            .font(AppFont.font(.body))
                            .foregroundStyle(p.text)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(.horizontal, hPad)
                .padding(.vertical, vPad)
                .background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: radius, style: .continuous)
                        .stroke(stroke, style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                )
            }

            if !isEditing {
                HStack(spacing: 8) {
                    HStack(spacing: 5) {
                        if isUser {
                            Circle()
                                .fill(p.busy)
                                .frame(width: 6, height: 6)
                                .accessibilityHidden(true)
                        }
                        Text(statusLabel)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                    actionButtons(item: item, editable: editable, isBusy: isBusy, steerLabel: steerLabel)
                }
                .padding(.horizontal, 4)
                .frame(maxWidth: .infinity, alignment: isUser ? .trailing : .leading)
            }
        }
    }

    @ViewBuilder
    private func subBotRowView(_ item: QueuedItem) -> some View {
        let isUser = item.isUserItem
        let editable = item.isEditable
        let isEditing = editable && editingId == item.id
        let isBusy = busyId == item.id
        let steerLabel = (running && !supportsSteer) ? hub.t("sendSteerQueuedFront") : hub.t("queueSteerNow")
        let statusLabel = item.mode == "queued_front" ? hub.t("queueFrontBadge") : hub.t("queueItemQueued")
        let displayText = item.text.isEmpty ? "[\(item.mediaCount ?? 1)]" : item.text
        let fill: Color = isUser ? (soft ?? accent.opacity(0.14)).opacity(0.4) : p.s1.opacity(0.55)
        let stroke: Color = isUser ? accent.opacity(0.55) : p.s3

        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                HStack(spacing: 5) {
                    Circle()
                        .fill(p.busy)
                        .frame(width: 6, height: 6)
                        .accessibilityHidden(true)
                    Text(sourceLabel(for: item))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.text2)
                    Text("· \(statusLabel)")
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                }
                Spacer(minLength: 4)
                if !isEditing {
                    actionButtons(item: item, editable: editable, isBusy: isBusy, steerLabel: steerLabel)
                }
            }

            if isEditing {
                inlineEditControls(itemId: item.id, isBusy: isBusy)
            } else {
                Text(displayText)
                    .font(AppFont.font(.body))
                    .foregroundStyle(p.text)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(stroke, style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
        )
    }

    @ViewBuilder
    private func inlineEditControls(itemId: Int64, isBusy: Bool) -> some View {
        HStack(spacing: 6) {
            TextField(hub.t("queueEditing"), text: $editDraft)
                .textFieldStyle(.roundedBorder)
                .font(AppFont.font(.secondary))
                .onSubmit { commitEdit(itemId) }
            let saveDisabled = isBusy || editDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button(hub.t("queueSaveEdit")) { commitEdit(itemId) }
                .buttonStyle(.borderedProminent)
                .controlSize(platformControlSize)
                .tint(accent)
                .hubProminentForeground(disabled: saveDisabled)
                .disabled(saveDisabled)
            Button(hub.t("queueCancelEdit")) {
                editingId = nil
                editDraft = ""
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(isBusy)
        }
    }

    @ViewBuilder
    private func actionButtons(item: QueuedItem, editable: Bool, isBusy: Bool, steerLabel: String) -> some View {
        HStack(spacing: 0) {
            if let onSteerItem {
                Button {
                    runAction(item.id) { try await onSteerItem(item.id) }
                } label: {
                    Image(systemName: "arrow.up")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .foregroundStyle(p.text2)
                .disabled(isBusy)
                .help(steerLabel)
                .accessibilityLabel(steerLabel)
            }
            if editable && onEditItem != nil {
                Button {
                    editingId = item.id
                    editDraft = item.text
                } label: {
                    Image(systemName: "pencil")
                        .font(AppFont.font(.caption, weight: .medium))
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .foregroundStyle(p.text2)
                .disabled(isBusy)
                .help(hub.t("queueEdit"))
                .accessibilityLabel(hub.t("queueEdit"))
            }
            if let onDeleteItem {
                Button {
                    runAction(item.id) { try await onDeleteItem(item.id) }
                } label: {
                    Image(systemName: "xmark")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .foregroundStyle(p.text2)
                .disabled(isBusy)
                .help(hub.t("queueDelete"))
                .accessibilityLabel(hub.t("queueDelete"))
            }
        }
    }

    private func commitEdit(_ itemId: Int64) {
        let trimmed = editDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let onEditItem, busyId != itemId else { return }
        busyId = itemId
        Task {
            do {
                try await onEditItem(itemId, trimmed)
                editingId = nil
                editDraft = ""
            } catch {
                errText = error.localizedDescription
            }
            busyId = nil
        }
    }

    private func runAction(_ itemId: Int64, _ action: @escaping () async throws -> Void) {
        guard busyId != itemId else { return }
        busyId = itemId
        Task {
            do {
                try await action()
            } catch {
                errText = error.localizedDescription
            }
            busyId = nil
        }
    }
}
