import Observation; import SwiftUI; @MainActor @Observable
final class QueuedRevealController {
    private(set) var revealedIds: Set<Int64> = []
    private(set) var summaryRevealed = false
    @ObservationIgnored private var itemTasks: [Int64: Task<Void, Never>] = [:]
    @ObservationIgnored private var summaryTask: Task<Void, Never>? = nil
    @ObservationIgnored private let delayNs: UInt64
    @ObservationIgnored private let summaryDelayNs: UInt64
    init(delayNs: UInt64 = 0, summaryDelayNs: UInt64 = 180_000_000) {
        self.delayNs = delayNs
        self.summaryDelayNs = summaryDelayNs
    }
    func sync(itemIds: [Int64], queuedCount: Int, queueHeld: Bool) {
        let activeIds = Set(itemIds)
        for (id, task) in itemTasks where !activeIds.contains(id) || queueHeld || delayNs == 0 { task.cancel(); itemTasks.removeValue(forKey: id) }
        var nextRevealed = revealedIds.intersection(activeIds)
        if queueHeld || delayNs == 0 { nextRevealed.formUnion(activeIds) }
        if nextRevealed != revealedIds { revealedIds = nextRevealed }
        if !queueHeld && delayNs > 0 { for id in itemIds where !revealedIds.contains(id) && itemTasks[id] == nil { let delay = delayNs; itemTasks[id] = Task { [weak self] in try? await Task.sleep(nanoseconds: delay); guard !Task.isCancelled, let self else { return }; self.itemTasks.removeValue(forKey: id); self.revealedIds.insert(id) } } }
        if queueHeld || !itemIds.isEmpty || queuedCount <= 0 { summaryTask?.cancel(); summaryTask = nil; if summaryRevealed { summaryRevealed = false } } else if !summaryRevealed && summaryTask == nil { let delay = summaryDelayNs; summaryTask = Task { [weak self] in try? await Task.sleep(nanoseconds: delay); guard !Task.isCancelled, let self else { return }; self.summaryTask = nil; self.summaryRevealed = true } }
    }
    func reset() { for task in itemTasks.values { task.cancel() }; itemTasks.removeAll(); summaryTask?.cancel(); summaryTask = nil; if !revealedIds.isEmpty { revealedIds.removeAll() }; if summaryRevealed { summaryRevealed = false } }
}
struct QueuedTrayItemActionState: Equatable, Sendable {
    var isInHandoff: Bool
    var isBusy: Bool
    var showActions: Bool
    var canSteer: Bool
    var canEdit: Bool
    var canDelete: Bool
}

enum QueuedTrayLogic {
    static func resolveActionState(
        item: QueuedItem,
        inFlightIds: Set<Int64>,
        handoffIds: Set<Int64>,
        outboxEntries: [OutboxEntry],
        hasSteerHandler: Bool,
        hasEditHandler: Bool,
        hasDeleteHandler: Bool
    ) -> QueuedTrayItemActionState {
        let outboxInHandoff = outboxEntries.contains { entry in
            entry.status == .acceptedDurablePending && MessageOutboxLogic.matchesQueuedItem(entry, item: item)
        }
        let isInHandoff = handoffIds.contains(item.id) || outboxInHandoff
        let isBusy = inFlightIds.contains(item.id)
        if isInHandoff {
            return QueuedTrayItemActionState(
                isInHandoff: true,
                isBusy: isBusy,
                showActions: false,
                canSteer: false,
                canEdit: false,
                canDelete: false
            )
        }
        return QueuedTrayItemActionState(
            isInHandoff: false,
            isBusy: isBusy,
            showActions: true,
            canSteer: hasSteerHandler && !isBusy,
            canEdit: item.isEditable && hasEditHandler && !isBusy,
            canDelete: hasDeleteHandler && !isBusy
        )
    }
}

struct QueuedTrayView: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Environment(\.hubWindowVisible) private var windowVisible; @Environment(\.hubAppActive) private var appActive; var items: [QueuedItem]; var queuedCount: Int; var queueHeld: Bool; var running: Bool; var supportsSteer: Bool; var accent: Color; var accentText: Color; var soft: Color? = nil; var ink: Color? = nil; var inSidebar: Bool = false; var subBotStyle: Bool = false; var wakeups: [DeferredWakeup] = []; var outboxEntries: [OutboxEntry] = []
    var onResume: (() async throws -> Void)?; var onSteerItem: ((Int64) async throws -> String?)?; var onEditItem: ((Int64, String) async throws -> Void)?; var onDeleteItem: ((Int64) async throws -> Void)?; var onFireWakeup: ((String) async throws -> Void)? = nil; var onCancelWakeup: ((String) async throws -> Void)? = nil
    @Binding var errText: String; @State private var expanded = false; @State private var editingId: Int64? = nil; @State private var editDraft = ""; @State private var inFlightIds: Set<Int64> = []; @State private var handoffIds: Set<Int64> = []; @State private var busyWakeupId: String? = nil; @State private var resuming = false; @State private var reveal = QueuedRevealController(); private let maxCollapsed = 3
    private func sourceLabel(for item: QueuedItem) -> String { switch item.resolvedKind { case "task": return hub.t("queueKindTask"); case "bot": let rawFrom = (item.fromBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let src = (item.source ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let botRef: String; if !rawFrom.isEmpty { botRef = rawFrom } else if src.hasPrefix("bot:") { botRef = String(src.dropFirst(4)) } else if src.hasPrefix("bot_reply:") { botRef = String(src.dropFirst(10)) } else { botRef = "" }; return botRef.isEmpty ? hub.t("queueKindBotGeneric") : hub.t("queueKindBot", ["bot": botRef]); case "routine": return hub.t("queueKindRoutine"); case "ripple": return hub.t("queueKindRipple"); case "system": return hub.t("queueKindSystem"); default: return hub.t("subBotYou") } }
    var body: some View {
        let userItems = visibleUserQueuedItems(items)
        let effectiveCount = effectiveUserQueuedCount(items: items, rawQueuedCount: queuedCount)
        if effectiveCount > 0 || queueHeld || !wakeups.isEmpty {
            let shownItems = (queueHeld || !userItems.isEmpty) ? userItems : userItems.filter { reveal.revealedIds.contains($0.id) }; let showSummaryOnly = userItems.isEmpty && (queueHeld || (effectiveCount > 0 && reveal.summaryRevealed)); let hasVisible = queueHeld || !shownItems.isEmpty || showSummaryOnly || !wakeups.isEmpty; let itemIds = userItems.map(\.id)
            Group {
                if hasVisible {
                    let count = shownItems.isEmpty ? effectiveCount : shownItems.count
                    VStack(alignment: .leading, spacing: 6) {
                        if (effectiveCount > 0 || queueHeld) && (shownItems.isEmpty || queueHeld || shownItems.count > maxCollapsed) { heldOrSummaryBar(shownItems: shownItems, count: count) }
                        if !shownItems.isEmpty {
                            let visible = expanded ? shownItems : Array(shownItems.prefix(maxCollapsed))
                            ForEach(visible) { item in
                                if subBotStyle { subBotRowView(item) } else { chatBubbleRowView(item) }
                            }
                        }
                        ForEach(wakeups) { wakeup in
                            wakeupBubbleRowView(wakeup)
                        }
                    }.padding(.top, 4).accessibilityIdentifier("chat.composer.queueTray")
                } else {
                    Color.clear
                        .frame(width: 0, height: 0).accessibilityHidden(true)
                }
            }
            .onAppear { reveal.sync(itemIds: itemIds, queuedCount: effectiveCount, queueHeld: queueHeld) }.onChange(of: itemIds) { _, nextIds in
                reveal.sync(itemIds: nextIds, queuedCount: effectiveCount, queueHeld: queueHeld)
                let liveSet = Set(nextIds)
                handoffIds.formIntersection(liveSet)
                inFlightIds.formIntersection(liveSet)
                if let eid = editingId, !liveSet.contains(eid) {
                    editingId = nil
                    editDraft = ""
                }
            }.onChange(of: effectiveCount) { _, nextCount in reveal.sync(itemIds: itemIds, queuedCount: nextCount, queueHeld: queueHeld) }.onChange(of: queueHeld) { _, nextHeld in reveal.sync(itemIds: itemIds, queuedCount: effectiveCount, queueHeld: nextHeld) }
            .onDisappear { reveal.reset() }
        }
    }
    @ViewBuilder private func heldOrSummaryBar(shownItems: [QueuedItem], count: Int) -> some View {
        let hiddenCount = max(0, shownItems.count - (expanded ? shownItems.count : min(shownItems.count, maxCollapsed)))
        HStack(spacing: 8) {
            HStack(spacing: 6) {
                Circle().fill(p.busy).frame(width: 6, height: 6).accessibilityHidden(true)
                Text(queueHeld ? hub.t("queuePaused") : hub.t("queueCount", ["n": count])).font(AppFont.font(.caption, weight: .semibold)).monospacedDigit().foregroundStyle(p.text2)
                if queueHeld && count > 0 { Text("· \(hub.t("queueCount", ["n": count]))").font(AppFont.font(.caption)).monospacedDigit().foregroundStyle(p.mute) }
            }
            Spacer(minLength: 4)
            if shownItems.count > maxCollapsed { Button(expanded ? hub.t("queueCollapse") : hub.t("queueShowMore", ["n": hiddenCount])) { expanded.toggle() }.buttonStyle(.borderless).hubMacScrollSafeClick({ expanded.toggle() }).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2) }
            if queueHeld, let onResume {
                Button(hub.t("sendResume")) {
                    guard !resuming else { return }; resuming = true
                    Task { do { try await onResume() } catch { errText = error.localizedDescription }; resuming = false }
                }.buttonStyle(.borderedProminent)
                .controlSize(platformControlSize)
                .tint(accent).hubProminentForeground(disabled: resuming, activeForeground: accentText).disabled(resuming)
            }
        }.padding(.horizontal, 12).padding(.vertical, 6).background(p.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 12, style: .continuous) .stroke(queueHeld ? p.busy.opacity(0.55) : p.s3, style: StrokeStyle(lineWidth: 1, dash: [5, 4])))
    }
    private func actionState(for item: QueuedItem) -> QueuedTrayItemActionState {
        QueuedTrayLogic.resolveActionState(
            item: item,
            inFlightIds: inFlightIds,
            handoffIds: handoffIds,
            outboxEntries: outboxEntries,
            hasSteerHandler: onSteerItem != nil,
            hasEditHandler: onEditItem != nil,
            hasDeleteHandler: onDeleteItem != nil
        )
    }
    @ViewBuilder private func queuedItemContextMenu(item: QueuedItem, state: QueuedTrayItemActionState, steerLabel: String) -> some View {
        if !state.isInHandoff {
            if state.canSteer {
                Button { runSteerAction(item.id) } label: { Label(steerLabel, systemImage: "arrow.up") }
            }
            if state.canEdit {
                Button {
                    editingId = item.id
                    editDraft = item.text
                } label: { Label(hub.t("queueEdit"), systemImage: "pencil") }
            }
            if !fastTrimWhitespace(item.text).isEmpty {
                Button { copyToClipboard(item.text) } label: { Label(hub.t("copy"), systemImage: "doc.on.doc") }
            }
            if state.canDelete {
                Button(role: .destructive) { runDeleteAction(item.id) } label: { Label(hub.t("queueDelete"), systemImage: "trash") }
            }
        }
    }
    @ViewBuilder private func chatBubbleRowView(_ item: QueuedItem) -> some View {
        let isUser = item.isUserItem; let editable = item.isEditable; let state = actionState(for: item); let isEditing = editable && !state.isInHandoff && editingId == item.id; let steerLabel = (running && !supportsSteer) ? hub.t("sendSteerQueuedFront") : hub.t("queueSteerNow"); let statusLabel = item.mode == "queued_front" ? hub.t("msgStatusQueuedFront") : hub.t("queueItemQueued"); let displayText = item.text.isEmpty ? "[\(item.mediaCount ?? 1)]" : item.text; let radius: CGFloat = 20; let hPad: CGFloat = inSidebar ? 12 : (compact ? 14 : 16); let vPad: CGFloat = inSidebar ? 9 : 10
        let resolvedInk = ink ?? accent
        let fill: Color = isUser
            ? (soft ?? accent.opacity(0.14)).opacity(0.72)
            : p.card.opacity(0.65)
        let stroke: Color = isUser ? resolvedInk.opacity(0.60) : p.s3
        VStack(alignment: isUser ? .trailing : .leading, spacing: 4) {
            ChatBubbleRowLayout(alignment: isUser ? .trailing : .leading, maxWidthFraction: ChatThreadMetrics.bubbleMaxWidthFraction(inSidebar: inSidebar, compact: compact, isUser: isUser), maxBubbleWidth: ChatThreadMetrics.bubbleMaxWidthCap(inSidebar: inSidebar)) {
                VStack(alignment: .leading, spacing: 6) {
                    if !isUser {
                        HStack(spacing: 6) {
                            Circle().fill(p.busy).frame(width: 6, height: 6).accessibilityHidden(true)
                            Text(sourceLabel(for: item)).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2)
                        }
                    }
                    if let reply = item.replyTo { MessageReplyReferenceCard(reply: reply, botName: sourceLabel(for: item), accentColor: resolvedInk, onUserBubble: false) }
                    if isEditing { inlineEditControls(itemId: item.id, isBusy: state.isBusy) } else { Text(displayText).font(AppFont.font(.body)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true) }
                }.padding(.horizontal, hPad).padding(.vertical, vPad).background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous)).overlay(RoundedRectangle(cornerRadius: radius, style: .continuous) .stroke(stroke, style: StrokeStyle(lineWidth: 1.5, dash: [5, 4])))
            }
            .contextMenu {
                queuedItemContextMenu(item: item, state: state, steerLabel: steerLabel)
            }
            if !isEditing {
                HStack(spacing: 8) {
                    HStack(spacing: 5) {
                        if isUser { Circle().fill(p.busy).frame(width: 6, height: 6).accessibilityHidden(true) }
                        Text(statusLabel).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    }
                    actionButtons(item: item, state: state, steerLabel: steerLabel)
                }.padding(.horizontal, 4).frame(maxWidth: .infinity, alignment: isUser ? .trailing : .leading)
            }
        }
    }
    @ViewBuilder private func subBotRowView(_ item: QueuedItem) -> some View {
        let isUser = item.isUserItem; let editable = item.isEditable; let state = actionState(for: item); let isEditing = editable && !state.isInHandoff && editingId == item.id; let steerLabel = (running && !supportsSteer) ? hub.t("sendSteerQueuedFront") : hub.t("queueSteerNow"); let statusLabel = item.mode == "queued_front" ? hub.t("msgStatusQueuedFront") : hub.t("queueItemQueued"); let displayText = item.text.isEmpty ? "[\(item.mediaCount ?? 1)]" : item.text; let resolvedInk = ink ?? accent; let fill: Color = isUser ? (soft ?? accent.opacity(0.14)).opacity(0.65) : p.s1.opacity(0.55); let stroke: Color = isUser ? resolvedInk.opacity(0.60) : p.s3
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                HStack(spacing: 5) {
                    Circle().fill(p.busy).frame(width: 6, height: 6).accessibilityHidden(true)
                    Text(sourceLabel(for: item)).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2)
                    Text("· \(statusLabel)").font(AppFont.font(.caption)).foregroundStyle(p.mute)
                }
                Spacer(minLength: 4)
                if !isEditing { actionButtons(item: item, state: state, steerLabel: steerLabel) }
            }
            if isEditing { inlineEditControls(itemId: item.id, isBusy: state.isBusy) } else { Text(displayText).font(AppFont.font(.body)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true) }
        }.padding(.horizontal, 12).padding(.vertical, 10).frame(maxWidth: .infinity, alignment: .leading).background(fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 12, style: .continuous) .stroke(stroke, style: StrokeStyle(lineWidth: 1.5, dash: [5, 4])))
        .contextMenu {
            queuedItemContextMenu(item: item, state: state, steerLabel: steerLabel)
        }
    }
    @ViewBuilder private func inlineEditControls(itemId: Int64, isBusy: Bool) -> some View {
        HStack(spacing: 6) {
            TextField(hub.t("queueEditing"), text: $editDraft).textFieldStyle(.roundedBorder).font(AppFont.font(.secondary))
                .onSubmit { commitEdit(itemId) }
            let saveDisabled = isBusy || editDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button(hub.t("queueSaveEdit")) { commitEdit(itemId) }.buttonStyle(.borderedProminent)
                .controlSize(platformControlSize)
                .tint(accent).hubProminentForeground(disabled: saveDisabled, activeForeground: accentText).disabled(saveDisabled)
            Button(hub.t("queueCancelEdit")) {
                editingId = nil
                editDraft = ""
            }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(isBusy)
        }
    }
    @ViewBuilder private func actionButtons(item: QueuedItem, state: QueuedTrayItemActionState, steerLabel: String) -> some View {
        if state.showActions {
            HStack(spacing: 0) {
                if onSteerItem != nil {
                    Button {
                        runSteerAction(item.id)
                    } label: { Image(systemName: "arrow.up").font(AppFont.font(.caption, weight: .semibold)).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(.borderless).foregroundStyle(p.text2).disabled(!state.canSteer).help(steerLabel).accessibilityLabel(steerLabel)
                }
                if item.isEditable && onEditItem != nil {
                    Button {
                        editingId = item.id
                        editDraft = item.text
                    } label: { Image(systemName: "pencil").font(AppFont.font(.caption, weight: .medium)).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(.borderless).foregroundStyle(p.text2).disabled(!state.canEdit).help(hub.t("queueEdit")).accessibilityLabel(hub.t("queueEdit"))
                }
                if onDeleteItem != nil {
                    Button {
                        runDeleteAction(item.id)
                    } label: { Image(systemName: "xmark").font(AppFont.font(.caption, weight: .semibold)).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(.borderless).foregroundStyle(p.text2).disabled(!state.canDelete).help(hub.t("queueDelete")).accessibilityLabel(hub.t("queueDelete"))
                }
            }
        } else if state.isBusy {
            ProgressView().controlSize(platformInlineProgressControlSize)
        }
    }
    @ViewBuilder private func wakeupBubbleRowView(_ wakeup: DeferredWakeup) -> some View {
        let isBusy = busyWakeupId == wakeup.id
        let needsTicker = !(wakeup.fireAt ?? "").isEmpty || !(wakeup.timeoutAt ?? "").isEmpty
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                if needsTicker && windowVisible && appActive {
                    TimelineView(.periodic(from: .now, by: 1)) { ctx in
                        wakeupStatusLabel(wakeup, now: ctx.date)
                    }
                } else {
                    wakeupStatusLabel(wakeup, now: Date())
                }
                Spacer(minLength: 4)
                HStack(spacing: 0) {
                    if let onFireWakeup {
                        Button {
                            runWakeupAction(wakeup.id) { try await onFireWakeup(wakeup.id) }
                        } label: {
                            Image(systemName: "play.fill")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.borderless)
                        .foregroundStyle(p.text2)
                        .disabled(isBusy)
                        .help(hub.t("wakeupFireNow"))
                        .accessibilityLabel(hub.t("wakeupFireNow"))
                    }
                    if let onCancelWakeup {
                        Button {
                            runWakeupAction(wakeup.id) { try await onCancelWakeup(wakeup.id) }
                        } label: {
                            Image(systemName: "xmark")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.borderless)
                        .foregroundStyle(p.text2)
                        .disabled(isBusy)
                        .help(hub.t("wakeupCancel"))
                        .accessibilityLabel(hub.t("wakeupCancel"))
                    }
                }
            }
            Text(wakeup.prompt)
                .font(AppFont.font(.body))
                .foregroundStyle(p.text)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(p.s3, style: StrokeStyle(lineWidth: 1, dash: [5, 4]))
        )
    }
    @ViewBuilder private func wakeupStatusLabel(_ wakeup: DeferredWakeup, now: Date) -> some View {
        let iconName = (wakeup.waitTargets?.isEmpty == false) ? "hourglass" : "clock"
        HStack(spacing: 6) {
            Image(systemName: iconName)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.mute)
                .accessibilityHidden(true)
            Text(wakeupStatusText(wakeup, now: now))
                .font(AppFont.font(.caption, weight: .medium))
                .monospacedDigit()
                .foregroundStyle(p.text2)
                .lineLimit(2)
        }
    }
    private func wakeupStatusText(_ wakeup: DeferredWakeup, now: Date) -> String {
        if wakeup.status == "ready" {
            return hub.t("wakeupReadyQueued")
        }
        if let targets = wakeup.waitTargets, !targets.isEmpty {
            let base: String
            if targets.count == 1 {
                let t = targets[0]
                let label = (t.label ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let fallback = t.kind == "bot" ? (hub.bot(for: t.id)?.displayName ?? t.id) : t.id
                base = hub.t("wakeupWaitSingle", ["name": label.isEmpty ? fallback : label])
            } else {
                let doneCount = targets.filter { $0.done == true }.count
                let key = (wakeup.waitMode == "any") ? "wakeupWaitMultiAny" : "wakeupWaitMultiAll"
                base = hub.t(key, ["n": targets.count, "done": doneCount])
            }
            if let timeoutStr = wakeup.timeoutAt, !timeoutStr.isEmpty, let ms = parseFlexibleEpochMsString(timeoutStr) {
                let remSec = max(0, Int((Double(ms) / 1000.0 - now.timeIntervalSince1970).rounded(.up)))
                let remMin = max(1, Int((Double(remSec) / 60.0).rounded(.up)))
                if remSec > 0 {
                    return "\(base) · \(hub.t("wakeupTimeoutShort", ["m": remMin]))"
                }
            }
            return base
        }
        if let fireStr = wakeup.fireAt, !fireStr.isEmpty, let ms = parseFlexibleEpochMsString(fireStr) {
            let remSec = max(0, Int((Double(ms) / 1000.0 - now.timeIntervalSince1970).rounded(.up)))
            return hub.t("wakeupTimerRemaining", ["time": formatWakeupCountdown(remSec)])
        }
        return hub.t("wakeupReadyQueued")
    }
    private func formatWakeupCountdown(_ seconds: Int) -> String {
        let s = max(0, seconds)
        let h = s / 3600
        let m = (s % 3600) / 60
        let sec = s % 60
        if h > 0 { return String(format: "%dh %02dm", h, m) }
        return String(format: "%02d:%02d", m, sec)
    }
    private func commitEdit(_ itemId: Int64) {
        let trimmed = editDraft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let onEditItem, !inFlightIds.contains(itemId), !handoffIds.contains(itemId) else { return }
        inFlightIds.insert(itemId)
        Task {
            do {
                try await onEditItem(itemId, trimmed)
                editingId = nil
                editDraft = ""
            } catch {
                errText = error.localizedDescription
            }
            inFlightIds.remove(itemId)
        }
    }
    private func runSteerAction(_ itemId: Int64) {
        guard let onSteerItem, !inFlightIds.contains(itemId), !handoffIds.contains(itemId) else { return }
        if editingId == itemId {
            editingId = nil
            editDraft = ""
        }
        inFlightIds.insert(itemId)
        handoffIds.insert(itemId)
        Task {
            do {
                let appliedMode = try await onSteerItem(itemId)
                inFlightIds.remove(itemId)
                if appliedMode == "queued_front" {
                    handoffIds.remove(itemId)
                }
            } catch {
                inFlightIds.remove(itemId)
                handoffIds.remove(itemId)
                errText = error.localizedDescription
            }
        }
    }
    private func runDeleteAction(_ itemId: Int64) {
        guard let onDeleteItem, !inFlightIds.contains(itemId), !handoffIds.contains(itemId) else { return }
        if editingId == itemId {
            editingId = nil
            editDraft = ""
        }
        inFlightIds.insert(itemId)
        handoffIds.insert(itemId)
        Task {
            do {
                try await onDeleteItem(itemId)
                inFlightIds.remove(itemId)
            } catch {
                inFlightIds.remove(itemId)
                handoffIds.remove(itemId)
                errText = error.localizedDescription
            }
        }
    }
    private func runWakeupAction(_ wakeupId: String, _ action: @escaping () async throws -> Void) { guard busyWakeupId != wakeupId else { return }; busyWakeupId = wakeupId; Task { do { try await action() } catch { errText = error.localizedDescription }; busyWakeupId = nil } }
}
