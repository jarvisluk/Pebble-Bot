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

    var body: some View {
        let count = items.isEmpty ? queuedCount : items.count
        if count > 0 || queueHeld {
            if items.isEmpty {
                HStack(spacing: 6) {
                    Circle()
                        .fill(p.busy)
                        .frame(width: 6, height: 6)
                        .accessibilityHidden(true)
                    Text(hub.t("queueCount", ["n": count]))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .monospacedDigit()
                        .foregroundStyle(p.text2)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 4)
                .background(p.s1, in: Capsule())
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityIdentifier("chat.queuedCount")
            } else {
                let visible = expanded ? items : Array(items.prefix(maxCollapsed))
                let hiddenCount = max(0, items.count - visible.count)
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 8) {
                        HStack(spacing: 6) {
                            Circle()
                                .fill(p.busy)
                                .frame(width: 6, height: 6)
                                .accessibilityHidden(true)
                            Text(queueHeld ? hub.t("queuePaused") : hub.t("queueCount", ["n": items.count]))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .monospacedDigit()
                                .foregroundStyle(p.text2)
                            if queueHeld && !items.isEmpty {
                                Text("· \(hub.t("queueCount", ["n": items.count]))")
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

                    VStack(spacing: 4) {
                        ForEach(visible) { item in
                            rowView(item)
                        }
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .stroke(queueHeld ? p.busy.opacity(0.45) : p.s2, lineWidth: 1)
                )
                .accessibilityIdentifier("chat.composer.queueTray")
            }
        }
    }

    @ViewBuilder
    private func rowView(_ item: QueuedItem) -> some View {
        let isEditing = editingId == item.id
        let isBusy = busyId == item.id
        let steerLabel = (running && !supportsSteer) ? hub.t("sendSteerQueuedFront") : hub.t("queueSteerNow")

        if isEditing {
            HStack(spacing: 6) {
                TextField(hub.t("queueEditing"), text: $editDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(AppFont.font(.secondary))
                    .onSubmit { commitEdit(item.id) }
                let saveDisabled = isBusy || editDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                Button(hub.t("queueSaveEdit")) { commitEdit(item.id) }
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
        } else {
            HStack(spacing: 8) {
                if item.mode == "queued_front" {
                    Text(hub.t("queueFrontBadge"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.text)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(p.s2, in: Capsule())
                        .fixedSize()
                }
                Text(item.text.isEmpty ? "[\(item.mediaCount ?? 1)]" : item.text)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .frame(maxWidth: .infinity, alignment: .leading)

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
                    if onEditItem != nil {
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
            .padding(.vertical, 2)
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
