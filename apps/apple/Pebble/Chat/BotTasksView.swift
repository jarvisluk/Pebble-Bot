import SwiftUI; enum TaskFilterKind: String, CaseIterable, Hashable { case all; case worker; case routine; case desktop }
struct TaskHostBadge: Equatable {
    let label: String
    let full: String
}
func formatHostBadgeLabel(_ raw: String) -> String {
    let stripped = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    let clean = stripped.lowercased().hasPrefix("host:")
        ? String(stripped.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
        : stripped
    guard !clean.isEmpty else { return "" }
    let lower = clean.lowercased()
    if lower == "local" || lower == "localhost" { return "Local" }
    if lower.contains("macbook pro") || lower.contains("macbook-pro") || lower.contains("macbookpro") { return "MBP" }
    if lower.contains("macbook air") || lower.contains("macbook-air") || lower.contains("macbookair") { return "MBA" }
    if lower.contains("mac mini") || lower.contains("mac-mini") || lower.contains("macmini") { return "Mini" }
    if lower.contains("mac studio") || lower.contains("mac-studio") || lower.contains("macstudio") { return "Studio" }
    if lower.contains("predator") { return "Predator" }
    if clean.count <= 12 { return clean }
    if let dash = clean.lastIndex(of: "-") {
        let base = String(clean[..<dash])
        let suffix = String(clean[clean.index(after: dash)...])
        if !base.isEmpty, base.count <= 12, suffix.count >= 4, suffix.allSatisfy({ $0.isHexDigit }) {
            return base
        }
    }
    return String(clean.prefix(11)) + "…"
}
@MainActor func taskHostBadge(for task: BotTask?, nodes: [NodeInfo], selfDeviceName: String? = nil) -> TaskHostBadge? {
    guard let task else { return nil }
    let placementName = (task.placement?.targetDeviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let rawDeviceId = (task.deviceId ?? task.placement?.targetDeviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let rawOriginHost = (task.originHost ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let full: String
    if !placementName.isEmpty {
        full = placementName
    } else if !rawDeviceId.isEmpty {
        let bare = rawDeviceId.lowercased().hasPrefix("host:")
            ? String(rawDeviceId.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
            : rawDeviceId
        if bare.lowercased() == "local" {
            let selfName = (selfDeviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            full = selfName.isEmpty ? "local" : selfName
        } else if let match = nodes.first(where: { $0.id == rawDeviceId || $0.id == bare || "host:\($0.id)" == rawDeviceId }), let name = match.name, !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            full = name.trimmingCharacters(in: .whitespacesAndNewlines)
        } else {
            full = bare
        }
    } else if !rawOriginHost.isEmpty {
        let bare = rawOriginHost.lowercased().hasPrefix("host:")
            ? String(rawOriginHost.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
            : rawOriginHost
        if bare.lowercased() == "local" {
            let selfName = (selfDeviceName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            full = selfName.isEmpty ? "local" : selfName
        } else if let match = nodes.first(where: { $0.id == rawOriginHost || $0.id == bare || "host:\($0.id)" == rawOriginHost }), let name = match.name, !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            full = name.trimmingCharacters(in: .whitespacesAndNewlines)
        } else {
            full = bare
        }
    } else {
        return nil
    }
    let label = formatHostBadgeLabel(full)
    guard !label.isEmpty else { return nil }
    return TaskHostBadge(label: label, full: full)
}
struct HostBadgePill: View {
    @Environment(\.palette) private var p
    let badge: TaskHostBadge
    var body: some View {
        Text(badge.label)
            .font(AppFont.font(.caption, weight: .medium, design: .monospaced))
            .foregroundStyle(p.text2)
            .padding(.horizontal, 6)
            .padding(.vertical, 1.5)
            .background(p.s2, in: Capsule())
            .lineLimit(1)
            .fixedSize(horizontal: true, vertical: false)
            .help(badge.full)
    }
}
@MainActor func taskDeviceLabel(_ deviceId: String?, nodes: [NodeInfo]) -> String? { let clean = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !clean.isEmpty, clean != "local" else { return nil }; if let match = nodes.first(where: { $0.id == clean }), let name = match.name, !name.isEmpty { return name }; return clean }; @MainActor func taskDeviceLabel(_ deviceId: String?, hub: HubStore) -> String? { let clean = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !clean.isEmpty, clean != "local" else { return nil }; if let match = hub.node(for: clean), let name = match.name, !name.isEmpty { return name }; return clean }; @MainActor func taskRoutingDisplay(for placement: TaskPlacementView?, nodes: [NodeInfo], hub: HubStore) -> TaskRoutingInfo? { TaskRoutingInfo.resolve(placement: placement, nodes: nodes) { key, vars in hub.t(key, vars) } }
struct TaskRoutingInlineView: View {
    @Environment(\.palette) private var p; var routing: TaskRoutingInfo; var neutralBg: Color? = nil
    var body: some View {
        HStack(spacing: 6) {
            Text(routing.modeLabel).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(routing.isRemote ? p.lilacInk : p.text2).padding(.horizontal, 6).padding(.vertical, 2).background(routing.isRemote ? p.lilac : (neutralBg ?? p.s1), in: Capsule()).lineLimit(1).fixedSize(horizontal: true, vertical: false)
            if let summary = routing.summary { Text(summary).font(AppFont.font(.caption)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.tail) }
        }
    }
}
@MainActor func taskStatusVisual(_ status: String, stalled: Bool = false, pendingSummary: Bool = false, palette p: Palette) -> (fg: Color, bg: Color) { if stalled { return (p.busyInk, p.busy.opacity(0.18)) }; if pendingSummary && status == "completed" { return (p.busyInk, p.s1) }; switch status { case "running": return (p.sageInk, p.sage); case "queued", "waiting": return (p.text2, p.s1); case "waiting_approval", "waiting_question", "waiting_secret", "waiting_takeover", "waiting_confirm", "paused_quota", "paused_offline": return (p.busyInk, p.busy.opacity(0.16)); case "completed": return (p.sageInk, p.sage); case "failed": return (p.pinkInk, p.pink); case "cancelled": return (p.mute, p.s1); default: return (p.text2, p.s1) } }; @MainActor func taskStatusText(_ status: String, stalled: Bool = false, pendingSummary: Bool = false, waitingDeps: Bool = false, hub: HubStore) -> String { if stalled { return hub.t("taskStatus_stalled") }; if pendingSummary && status == "completed" { return hub.t("taskStatus_pending_summary") }; if waitingDeps && status == "queued" { return hub.t("taskStatus_waiting_deps") }; let key = "taskStatus_\(status)"; let val = hub.t(key); return val == key ? status : val }; @MainActor func taskKindText(_ kind: String, hub: HubStore) -> String { let key = "taskKind_\(kind)"; let val = hub.t(key); return val == key ? kind : val }
@MainActor func formatTaskProgressAgo(_ iso: String?, now: Date = Date(), hub: HubStore) -> String {
    guard let iso, !iso.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, let date = parseISO(iso) else { return "" }
    let deltaSec = max(0, Int(now.timeIntervalSince(date)))
    if deltaSec < 45 { return hub.t("taskProgressJustNow") }
    if deltaSec < 3600 {
        let mins = max(1, deltaSec / 60)
        return hub.t("taskProgressAgo", ["time": "\(mins)m"])
    }
    let hrs = deltaSec / 3600
    let remMin = (deltaSec % 3600) / 60
    let span = remMin > 0 ? "\(hrs)h \(remMin)m" : "\(hrs)h"
    return hub.t("taskProgressAgo", ["time": span])
}
@MainActor func formatTaskCurrentAction(_ action: String?, hub: HubStore) -> String {
    let raw = (action ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if raw.isEmpty || raw == "working" { return "" }
    if raw == "waiting_deps" { return hub.t("taskActionWaitingDeps") }
    if raw == "waiting_dep_offline" { return hub.t("taskActionWaitingDepOffline") }
    if raw == "host_offline" { return hub.t("taskActionHostOffline") }
    if raw == "resuming" { return hub.t("taskActionResuming") }
    return raw
}
@MainActor func rippleStatusVisual(_ status: String, palette p: Palette) -> (fg: Color, bg: Color) { switch status { case "active": return (p.sageInk, p.sage); case "paused": return (p.busy, p.busy.opacity(0.16)); case "completed": return (p.sageInk, p.sage); case "cancelled", "closed": return (p.mute, p.s1); default: return (p.text2, p.s1) } }; @MainActor func rippleStatusText(_ status: String, hub: HubStore) -> String { let key = "rippleStatus_\(status)"; let val = hub.t(key); return val == key ? status : val }; func subBotAvatarSeed(_ task: BotTask) -> String { let key = (task.alias?.isEmpty == false ? task.alias! : task.id).trimmingCharacters(in: .whitespacesAndNewlines); return task.botId.isEmpty ? key : "\(task.botId):\(key)" }; func parentBotColorHex(_ botId: String, bots: [BotStatus]) -> String { let idx = bots.firstIndex(where: { $0.id == botId }) ?? -1; let custom = idx >= 0 ? bots[idx].color : nil; return botColorHex(botId, idx, custom: custom) }; @MainActor func parentBotColorHex(_ botId: String, hub: HubStore) -> String { let idx = hub.botIndex(for: botId) ?? -1; let custom = hub.bot(for: botId)?.color; return botColorHex(botId, idx, custom: custom) }
func subBotLabel(_ task: BotTask) -> String { if let alias = task.alias?.trimmingCharacters(in: .whitespacesAndNewlines), !alias.isEmpty { return "@\(alias)" }; return task.displayTitle }; func subBotComposerTargetName(_ task: BotTask?, fallback: String) -> String { if let alias = task?.alias?.trimmingCharacters(in: .whitespacesAndNewlines), !alias.isEmpty { return "@\(alias)" }; return fallback }; @MainActor func subBotComposerPlaceholder(_ task: BotTask?, hub: HubStore) -> String { if let alias = task?.alias?.trimmingCharacters(in: .whitespacesAndNewlines), !alias.isEmpty { return hub.t("subBotComposerPh", ["name": "@\(alias)"]) }; return hub.t("subBotComposerPhDefault") }; func isSubBotRunning(_ status: String) -> Bool { status == "running" }; func isSubBotBlocked(_ status: String, stalledAt: String? = nil) -> Bool { if status == "running", let s = stalledAt?.trimmingCharacters(in: .whitespacesAndNewlines), !s.isEmpty { return true }; return status == "waiting_approval" || status == "waiting_question" || status == "waiting_secret" || status == "waiting_takeover" || status == "waiting_confirm" || status == "paused_quota" || status == "paused_offline" }; func isSubBotLive(_ status: String, stalledAt: String? = nil) -> Bool { isSubBotRunning(status) || isSubBotBlocked(status, stalledAt: stalledAt) }; private func blockedSubBotPriority(_ task: BotTask) -> Int { if task.isStalled { return 5 }; switch task.status { case "waiting_takeover": return 0; case "waiting_secret": return 1; case "waiting_approval": return 2; case "waiting_confirm": return 3; case "waiting_question": return 4; case "paused_quota", "paused_offline": return 6; default: return 7 } }
func blockedTasksForDock(_ tasks: [BotTask]) -> [BotTask] {
    var keyed: [(task: BotTask, priority: Int, ts: String)] = []
    for t in tasks where !t.isCrossBotCollab && isSubBotBlocked(t.status, stalledAt: t.stalledAt) {
        keyed.append((t, blockedSubBotPriority(t), t.stalledAt ?? t.startedAt ?? t.createdAt ?? ""))
    }
    if keyed.count > 1 {
        keyed.sort { a, b in
            if a.priority != b.priority { return a.priority < b.priority }
            return a.ts > b.ts
        }
    }
    return keyed.map(\.task)
}
struct SubBotHeaderSummary: Equatable {
    let runningCount: Int; let blockedCount: Int; let firstBlocked: BotTask?; let firstRunning: BotTask?; var totalLiveCount: Int { runningCount + blockedCount }
    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.runningCount == rhs.runningCount
            && lhs.blockedCount == rhs.blockedCount
            && lhs.firstBlocked?.id == rhs.firstBlocked?.id
            && lhs.firstBlocked?.status == rhs.firstBlocked?.status
            && lhs.firstBlocked?.stalledAt == rhs.firstBlocked?.stalledAt
            && lhs.firstRunning?.id == rhs.firstRunning?.id
    }
}
func subBotHeaderSummary(_ tasks: [BotTask]) -> SubBotHeaderSummary { var running = 0; var blocked = 0; var firstBlocked: BotTask? = nil; var firstRunning: BotTask? = nil; for tk in tasks { if tk.isCrossBotCollab { continue }; if isSubBotBlocked(tk.status, stalledAt: tk.stalledAt) { blocked += 1; if firstBlocked == nil { firstBlocked = tk } } else if isSubBotRunning(tk.status) { running += 1; if firstRunning == nil { firstRunning = tk } } }; return SubBotHeaderSummary(runningCount: running, blockedCount: blocked, firstBlocked: firstBlocked, firstRunning: firstRunning) }; func isRippleIdle(_ ripple: Ripple, tasks: [BotTask]) -> Bool { guard ripple.isActive else { return false }; let linked = tasks.filter { $0.rippleId == ripple.id }; let members = linked.isEmpty ? (ripple.members ?? []) : linked; if members.contains(where: { isSubBotLive($0.status, stalledAt: $0.stalledAt) || $0.status == "queued" }) { return false }; if linked.isEmpty && ((ripple.activeCount ?? 0) > 0 || (ripple.waitingDepsCount ?? 0) > 0) { return false }; return true }
@MainActor
private func matchingTakeoverForTask(_ task: BotTask?, taskId: String, botId: String, hub: HubStore) -> TakeoverRequest? {
    if !taskId.isEmpty, let exact = hub.takeovers.first(where: { $0.taskId == taskId }) {
        return exact
    }
    if task?.status == "waiting_takeover" {
        return hub.takeovers.first(where: { $0.botId == botId }) ?? hub.takeovers.first
    }
    return nil
}
struct BotChatTaskStrip: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; var botId: String; var pal: BotPalette; var onSelectTask: (BotTask) -> Void; var onSelectRipple: (Ripple) -> Void; var onOpenTakeoverDesktop: ((BotTask, String) -> Void)? = nil; private var blockedItems: [BotTask] { StageStateOps.visibleBlockedTasksForDock(blockedTasks: hub.botTaskSummaryChannel(botId).blockedDockTasks, takeovers: hub.takeovers, botId: botId) }
    var body: some View {
        if let top = blockedItems.first {
            let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: false); let topLabel = subBotLabel(top); let statusLabel = taskStatusText(top.status, stalled: top.isStalled, pendingSummary: top.isPendingSummary, hub: hub)
            let isTakeover = top.status == "waiting_takeover"
            let taskBotId = top.botId.isEmpty ? botId : top.botId
            let matchedTakeover = isTakeover ? matchingTakeoverForTask(top, taskId: top.id, botId: taskBotId, hub: hub) : nil
            let resolvedTarget = isTakeover ? StageStateOps.resolveTakeoverTarget(takeover: matchedTakeover, task: top) : ""
            let deviceLabel = isTakeover ? StageStateOps.resolveTakeoverDeviceName(takeover: matchedTakeover, task: top, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName) : ""
            let hostBadge = taskHostBadge(for: top, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName)
            let baseSummary = blockedItems.count == 1
                ? hub.t("subBotNeedAttentionSingle", ["name": topLabel, "status": statusLabel])
                : hub.t("subBotNeedAttentionMulti", ["n": "\(blockedItems.count)", "name": topLabel])
            let summaryText = (hostBadge == nil && !deviceLabel.isEmpty && !baseSummary.contains(deviceLabel)) ? "\(baseSummary) · \(deviceLabel)" : baseSummary
            HStack(spacing: 8) {
                Button { onSelectTask(top) } label: {
                    HStack(spacing: 8) {
                        Circle().fill(p.busy).frame(width: 7, height: 7)
                        BotAvatar(id: subBotAvatarSeed(top), size: 18, color: parentBotColorHex(taskBotId, hub: hub), busy: false, subBot: true)
                        Text(summaryText).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.busyInk).lineLimit(1).truncationMode(.tail).frame(maxWidth: .infinity, alignment: .leading)
                        if let hostBadge { HostBadgePill(badge: hostBadge) }
                    }
                    .frame(minHeight: platformMinHitTarget, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                if isTakeover {
                    Button {
                        if let onOpenTakeoverDesktop {
                            onOpenTakeoverDesktop(top, resolvedTarget)
                        } else {
                            onSelectTask(top)
                        }
                    } label: {
                        Text(hub.t("subBotHandleAction")).font(AppFont.font(.caption, weight: .semibold))
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.busy)
                    .hubProminentForeground(activeForeground: p.onBusy)
                    .controlSize(platformControlSize)
                } else {
                    Button { onSelectTask(top) } label: { Text(hub.t("subBotHandleAction")).font(AppFont.font(.caption, weight: .semibold)) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                    .controlSize(platformControlSize)
                }
            }.padding(.horizontal, 12).padding(.vertical, 4).background(p.busy.opacity(p.dark ? 0.16 : 0.12), in: RoundedRectangle(cornerRadius: 12, style: .continuous)).overlay(RoundedRectangle(cornerRadius: 12, style: .continuous) .stroke(p.busy.opacity(0.42), lineWidth: 0.75)).padding(.horizontal, hPad).padding(.top, 4).padding(.bottom, 4).frame(maxWidth: ChatThreadMetrics.maxContentWidth + hPad * 2).frame(maxWidth: .infinity).accessibilityIdentifier("chat.taskBlockerDock")
        }
    }
}
private struct SubBotTaskCardContent: View, Equatable {
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let avatarSeed: String
    let parentColorHex: String
    let title: String
    let status: String
    let statusText: String
    let clampBadgeText: String?
    let hostBadge: TaskHostBadge?
    let metaLine: String
    let metaMonospaced: Bool
    let actionLabel: String
    let directHandleLabel: String?
    let running: Bool
    let blocked: Bool
    let stalled: Bool
    let pendingSummary: Bool
    let terminal: Bool
    let mood: PebbleMood?
    let inSidebar: Bool
    let onOpen: () -> Void
    let onDirectHandle: (() -> Void)?

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.avatarSeed == rhs.avatarSeed
            && lhs.parentColorHex == rhs.parentColorHex
            && lhs.title == rhs.title
            && lhs.status == rhs.status
            && lhs.statusText == rhs.statusText
            && lhs.clampBadgeText == rhs.clampBadgeText
            && lhs.hostBadge == rhs.hostBadge
            && lhs.metaLine == rhs.metaLine
            && lhs.metaMonospaced == rhs.metaMonospaced
            && lhs.actionLabel == rhs.actionLabel
            && lhs.directHandleLabel == rhs.directHandleLabel
            && lhs.running == rhs.running
            && lhs.blocked == rhs.blocked
            && lhs.stalled == rhs.stalled
            && lhs.pendingSummary == rhs.pendingSummary
            && lhs.terminal == rhs.terminal
            && lhs.mood == rhs.mood
            && lhs.inSidebar == rhs.inSidebar
    }

    private var isL1: Bool {
        ChatCardTierResolver.subBotTaskTier(status: status, pendingSummary: pendingSummary) == .l1LightRow
    }

    var body: some View {
        Group {
            if isL1 {
                l1RowBody
            } else {
                l3CardBody
            }
        }
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.2), value: isL1)
    }

    private var l1RowBody: some View {
        let leadingIcon: String = status == "completed"
            ? "checkmark"
            : (status == "failed" ? "exclamationmark.triangle.fill" : "minus")
        let leadingColor: Color = status == "completed"
            ? p.sageInk
            : (status == "failed" ? p.pinkInk : p.mute)
        let summaryMeta: String = {
            if status == "failed" || status == "cancelled" {
                let parts = [statusText, metaLine.isEmpty ? nil : metaLine].compactMap { $0 }
                return parts.joined(separator: " · ")
            }
            return metaLine
        }()
        return Button(action: onOpen) {
            HStack(spacing: 7) {
                Image(systemName: leadingIcon)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(leadingColor)
                    .frame(width: 14)
                    .accessibilityHidden(true)
                Text(title)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .layoutPriority(1)
                if !summaryMeta.isEmpty {
                    Text("· \(summaryMeta)")
                        .font(AppFont.font(.caption, design: metaMonospaced ? .monospaced : .default))
                        .foregroundStyle(status == "failed" ? p.pinkInk : p.mute)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                if let hostBadge { HostBadgePill(badge: hostBadge) }
                Spacer(minLength: 8)
                HStack(spacing: 2) {
                    Text(actionLabel)
                    Image(systemName: "chevron.right").accessibilityHidden(true)
                }
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .fixedSize(horizontal: true, vertical: false)
            }
            .padding(.vertical, 4)
            .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
            .hubCompactPillHitTarget()
            .contentShape(Rectangle())
        }
        .buttonStyle(PressStyle())
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("chat.subBotCard.task")
    }

    @ViewBuilder
    private var l3CardBody: some View {
        let vis = taskStatusVisual(status, stalled: stalled, pendingSummary: pendingSummary, palette: p)
        let isWarn = blocked || stalled
        let cardShape = RoundedRectangle(cornerRadius: ChatStreamMetrics.l3CornerRadius, style: .continuous)
        let cardBg = ChatStreamMetrics.l3Fill(p, warning: isWarn)
        let strokeColor = ChatStreamMetrics.l3Border(p, warning: isWarn)
        if let directHandleLabel, let onDirectHandle {
            HStack(spacing: 8) {
                Button(action: onOpen) {
                    l3TaskLabel(vis: vis)
                        .padding(.leading, 12)
                        .padding(.vertical, 9)
                        .frame(minHeight: platformMinHitTarget, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(PressStyle())
                Button(action: onDirectHandle) {
                    Text(directHandleLabel).font(AppFont.font(.caption, weight: .semibold))
                }
                .buttonStyle(.borderedProminent)
                .tint(p.busy)
                .hubProminentForeground(activeForeground: p.onBusy)
                .controlSize(platformControlSize)
                .fixedSize(horizontal: true, vertical: false)
                .padding(.trailing, 10)
            }
            .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l3MaxWidth, alignment: .leading)
            .background(cardBg, in: cardShape)
            .overlay(cardShape.stroke(strokeColor, lineWidth: 1))
            .transaction { $0.animation = nil }
            .accessibilityIdentifier("chat.subBotCard.task")
        } else {
            Button(action: onOpen) {
                HStack(spacing: 10) {
                    l3TaskLabel(vis: vis)
                    HStack(spacing: 2) {
                        Text(actionLabel)
                        Image(systemName: "chevron.right").accessibilityHidden(true)
                    }
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: true, vertical: false)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 9)
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l3MaxWidth, minHeight: platformMinHitTarget, alignment: .leading)
                .background(cardBg, in: cardShape)
                .overlay(cardShape.stroke(strokeColor, lineWidth: 1))
                .contentShape(cardShape)
            }
            .buttonStyle(PressStyle())
            .transaction { $0.animation = nil }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("chat.subBotCard.task")
        }
    }

    private func l3TaskLabel(vis: (fg: Color, bg: Color)) -> some View {
        HStack(spacing: 10) {
            BotAvatar(id: avatarSeed, size: 22, color: parentColorHex, busy: running && !stalled, subBot: true, mood: mood)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(title)
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    if let hostBadge { HostBadgePill(badge: hostBadge) }
                }
                HStack(spacing: 5) {
                    ChatL3PulseDot(color: vis.fg, animate: running && !stalled)
                    Text(statusText)
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(vis.fg)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                    if !metaLine.isEmpty {
                        Text("· \(metaLine)")
                            .font(AppFont.font(.caption, design: metaMonospaced ? .monospaced : .default))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    if let clampBadge = clampBadgeText, !clampBadge.isEmpty {
                        Text("· \(clampBadge)")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.busyInk)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

struct SubBotTimelineCard: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.accessibilityReduceMotion) private var reduceMotion; var botId: String; var stageRef: StageRef? = nil; var task: BotTask? = nil; var inSidebar: Bool = false; var parentColorHexOverride: String? = nil; @State private var closingRipple = false; private var botTasks: [BotTask] { hub.tasks[botId] ?? [] }; private var botRipples: [Ripple] { hub.ripples[botId] ?? [] }
    var body: some View {
        let isRippleKind = stageRef?.resolvedKind == .ripple
        if isRippleKind { rippleBody } else { taskBody }
    }
    @ViewBuilder private var rippleBody: some View {
        let rippleId = stageRef?.rippleId ?? ""; let liveRipple = hub.ripple(for: rippleId, botId: botId); let linkedMembers = rippleId.isEmpty ? [] : botTasks.filter { $0.rippleId == rippleId }; let members = linkedMembers.isEmpty ? (liveRipple?.members ?? []) : linkedMembers; let title = (liveRipple?.displayTitle.isEmpty == false ? liveRipple!.displayTitle : nil) ?? (stageRef?.title?.isEmpty == false ? stageRef!.title! : nil) ?? (rippleId.isEmpty ? hub.t("stageRippleTab") : rippleId); let status = liveRipple?.status ?? "active"; let active = liveRipple?.isActive ?? true; let (runningMembers, blockedMembers): ([BotTask], [BotTask]) = { var run: [BotTask] = []; var blk: [BotTask] = []; for m in members { if isSubBotBlocked(m.status, stalledAt: m.stalledAt) { blk.append(m) } else if isSubBotRunning(m.status) { run.append(m) } }; return (run, blk) }(); let hasQueuedMembers = members.contains(where: { $0.status == "queued" }); let idle: Bool = { guard let r = liveRipple, r.isActive else { return false }; if !runningMembers.isEmpty || !blockedMembers.isEmpty || hasQueuedMembers { return false }; if linkedMembers.isEmpty && ((r.activeCount ?? 0) > 0 || (r.waitingDepsCount ?? 0) > 0) { return false }; return true }()
        let isL1 = ChatCardTierResolver.rippleTier(isActive: active) == .l1LightRow
        let statusCue: (text: String, fg: Color, isWarn: Bool, animateDot: Bool) = {
            if !active { let vis = rippleStatusVisual(status, palette: p); return (rippleStatusText(status, hub: hub), vis.fg, false, false) }
            if !blockedMembers.isEmpty { return (hub.t("subBotBlockedCount", ["n": "\(blockedMembers.count)"]), p.busyInk, true, false) }
            if !runningMembers.isEmpty { return (hub.t("subBotRunningCount", ["n": "\(runningMembers.count)"]), p.sageInk, false, true) }
            if idle { return (hub.t("subBotIdleBadge"), p.mute, false, false) }
            let vis = rippleStatusVisual(status, palette: p)
            return (rippleStatusText(status, hub: hub), vis.fg, false, status == "active" && !hasQueuedMembers)
        }()
        let firstTakeoverMember = blockedMembers.first(where: { $0.status == "waiting_takeover" })
        let firstTakeoverRequest = firstTakeoverMember.flatMap { m in matchingTakeoverForTask(m, taskId: m.id, botId: m.botId.isEmpty ? botId : m.botId, hub: hub) }
        let firstTakeoverDevice = firstTakeoverMember.map { m in
            StageStateOps.resolveTakeoverDeviceName(takeover: firstTakeoverRequest, task: m, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName)
        } ?? ""
        let detailLine: String = {
            if let first = blockedMembers.first {
                let base = "\(subBotLabel(first)) · \(taskStatusText(first.status, hub: hub))"
                if first.status == "waiting_takeover", !firstTakeoverDevice.isEmpty {
                    return "\(base) · \(firstTakeoverDevice)"
                }
                return base
            }
            if !runningMembers.isEmpty { return runningMembers.prefix(2).map { m in let tool = hub.taskLiveChannel(m.id).activeTool; return tool.isEmpty ? subBotLabel(m) : "\(subBotLabel(m)) · \(tool)" }.joined(separator: " · ") }
            if idle && !members.isEmpty { return hub.t("subBotIdleMembersHint", ["n": "\(members.count)"]) }
            if !members.isEmpty { return hub.t("subBotCountBadge", ["n": "\(members.count)"]) }
            return stageRef?.subtitle ?? ""
        }()
        let avatarMembers = Array((runningMembers.isEmpty ? members : runningMembers).prefix(3))
        let colorHex = parentBotColorHex(botId, hub: hub)
        let hasDirectTakeoverButton = firstTakeoverMember != nil
        let openRippleAction: () -> Void = {
            if let liveRipple { router.openRipple(botId: botId, ripple: liveRipple) } else if let ref = stageRef { router.openStage(botId: botId, ref: ref) }
        }
        Group {
            if isL1 {
                let leadingIcon = status == "completed" ? "checkmark" : "minus"
                let leadingColor = status == "completed" ? p.sageInk : p.mute
                let l1Meta = [hub.t("stageRippleTab"), detailLine.isEmpty ? nil : detailLine].compactMap { $0 }.joined(separator: " · ")
                Button(action: openRippleAction) {
                    HStack(spacing: 7) {
                        Image(systemName: leadingIcon)
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(leadingColor)
                            .frame(width: 14)
                            .accessibilityHidden(true)
                        Text(title)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                        if !l1Meta.isEmpty {
                            Text("· \(l1Meta)")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                        Spacer(minLength: 8)
                        HStack(spacing: 2) {
                            Text(hub.t("stageOpenAction"))
                            Image(systemName: "chevron.right").accessibilityHidden(true)
                        }
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: true, vertical: false)
                    }
                    .padding(.vertical, 4)
                    .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l1MaxWidth, alignment: .leading)
                    .hubCompactPillHitTarget()
                    .contentShape(Rectangle())
                }
                .buttonStyle(PressStyle())
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("chat.subBotCard.ripple")
            } else {
                let cardShape = RoundedRectangle(cornerRadius: ChatStreamMetrics.l3CornerRadius, style: .continuous)
                let cardBg = ChatStreamMetrics.l3Fill(p, warning: statusCue.isWarn)
                let strokeColor = ChatStreamMetrics.l3Border(p, warning: statusCue.isWarn)
                HStack(spacing: 8) {
                    Button(action: openRippleAction) {
                        HStack(spacing: 10) {
                            if !avatarMembers.isEmpty {
                                HStack(spacing: -4) {
                                    ForEach(avatarMembers) { m in
                                        BotAvatar(id: subBotAvatarSeed(m), size: 20, color: colorHex, busy: isSubBotRunning(m.status) && !m.isStalled, subBot: true, mood: isSubBotBlocked(m.status, stalledAt: m.stalledAt) ? .wait : (isSubBotRunning(m.status) ? pebbleMoodFor(tool: hub.taskLiveChannel(m.id).activeTool, interimKind: nil, waiting: false) : nil))
                                    }
                                }
                            } else {
                                Image(systemName: StageStateOps.symbolName(for: .ripple))
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text2)
                                    .frame(width: 26, height: 26)
                                    .background(p.s1, in: Circle())
                            }
                            VStack(alignment: .leading, spacing: 3) {
                                Text(title)
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                                HStack(spacing: 5) {
                                    ChatL3PulseDot(color: statusCue.fg, animate: statusCue.animateDot)
                                    Text(statusCue.text)
                                        .font(AppFont.font(.caption, weight: .medium))
                                        .foregroundStyle(statusCue.fg)
                                        .lineLimit(1)
                                        .fixedSize(horizontal: true, vertical: false)
                                    if !detailLine.isEmpty {
                                        Text("· \(detailLine)")
                                            .font(AppFont.font(.caption))
                                            .foregroundStyle(p.mute)
                                            .lineLimit(1)
                                            .truncationMode(.tail)
                                    }
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            if !(idle && !rippleId.isEmpty) && !hasDirectTakeoverButton {
                                HStack(spacing: 2) {
                                    Text(blockedMembers.isEmpty ? hub.t("stageOpenAction") : hub.t("subBotHandleAction"))
                                    Image(systemName: "chevron.right").accessibilityHidden(true)
                                }
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.mute)
                                .fixedSize(horizontal: true, vertical: false)
                            }
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .frame(minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(PressStyle())
                    if let tm = firstTakeoverMember {
                        let resolvedTarget = StageStateOps.resolveTakeoverTarget(takeover: firstTakeoverRequest, task: tm)
                        Button {
                            router.openDesktop(resolvedTarget, botId: tm.botId.isEmpty ? botId : tm.botId)
                        } label: {
                            Text(hub.t("subBotHandleAction")).font(AppFont.font(.caption, weight: .semibold))
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.busy)
                        .hubProminentForeground(activeForeground: p.onBusy)
                        .controlSize(platformControlSize)
                        .fixedSize(horizontal: true, vertical: false)
                        .padding(.trailing, 10)
                    } else if idle && !rippleId.isEmpty {
                        Button {
                            guard !closingRipple else { return }; closingRipple = true
                            Task { defer { closingRipple = false }; _ = try? await hub.updateRipple(rippleId, status: "completed", cleanupWorktrees: true) }
                        } label: { Text(hub.t("subBotEndAction")).font(AppFont.font(.caption, weight: .semibold)) }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(closingRipple)
                        .padding(.trailing, 10)
                    }
                }
                .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l3MaxWidth, alignment: .leading)
                .background(cardBg, in: cardShape)
                .overlay(cardShape.stroke(strokeColor, lineWidth: 1))
                .accessibilityIdentifier("chat.subBotCard.ripple")
            }
        }
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.2), value: isL1)
    }
    @ViewBuilder private var taskBody: some View {
        let taskId = task?.id ?? stageRef?.taskId ?? ""
        let liveCh: TaskLiveChannel? = taskId.isEmpty ? nil : hub.taskLiveChannel(taskId)
        let cardState: SubBotTaskCardState? = liveCh?.cardState ?? task.map(SubBotTaskCardState.init)
        let status = cardState?.status ?? stageRef?.subtitle ?? "completed"
        let stalled = cardState?.isStalled ?? false
        let pendingSummary = cardState?.isPendingSummary ?? false
        let running = isSubBotRunning(status)
        let blocked = isSubBotBlocked(status, stalledAt: cardState?.stalledAt)
        let terminal = cardState.map { !$0.isActive } ?? (status == "completed" || status == "failed" || status == "cancelled")
        let title: String = {
            if let st = cardState {
                if let alias = st.alias?.trimmingCharacters(in: .whitespacesAndNewlines), !alias.isEmpty { return "@\(alias)" }
                return st.displayTitle
            }
            if let refTitle = stageRef?.title, !refTitle.isEmpty { return refTitle }
            return taskId.isEmpty ? hub.t("stageTaskTab") : taskId
        }()
        let liveTool = (running && liveCh != nil) ? liveCh!.activeTool : ""
        let dur = formatDurationMs(cardState?.durationMs)
        let curAction = formatTaskCurrentAction(liveTool.isEmpty ? cardState?.currentAction : liveTool, hub: hub)
        let progressAgo = status == "running" ? formatTaskProgressAgo(cardState?.lastProgressAt ?? cardState?.startedAt ?? cardState?.createdAt, hub: hub) : ""
        let liveTask = liveCh?.latestTask ?? task ?? hub.task(for: taskId, botId: botId)
        let isWaitingTakeover = status == "waiting_takeover"
        let matchedTakeover = isWaitingTakeover ? matchingTakeoverForTask(liveTask, taskId: taskId, botId: botId, hub: hub) : nil
        let takeoverTarget = isWaitingTakeover ? StageStateOps.resolveTakeoverTarget(takeover: matchedTakeover, task: liveTask) : ""
        let takeoverDeviceName = isWaitingTakeover ? StageStateOps.resolveTakeoverDeviceName(takeover: matchedTakeover, task: liveTask, desktopTargets: hub.desktopTargets, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName) : ""
        let baseMetaLine: String = {
            if status == "queued" {
                let parts = [(cardState?.hasDependencies == true) ? hub.t("taskActionWaitingDeps") : nil, (cardState?.harness ?? "").isEmpty ? nil : cardState?.harness].compactMap { $0 }
                return parts.joined(separator: " · ")
            }
            if status == "running" {
                let resumedHint = cardState?.recoveryState == "auto_resumed" ? hub.t("taskResumedAfterRestart") : nil
                let parts = [curAction.isEmpty ? nil : curAction, progressAgo.isEmpty ? nil : progressAgo, resumedHint].compactMap { $0 }
                if !parts.isEmpty { return parts.joined(separator: " · ") }
                return hub.t("processing")
            }
            let tVars: (String, [String: String]) -> String = { k, vars in vars.isEmpty ? hub.t(k) : hub.t(k, vars) }
            if status == "waiting_confirm" {
                let sum = formatTaskStatusReason(cardState?.statusReason, fallbackText: cardState?.recoverySummary, t: tVars)
                return sum.isEmpty ? hub.t("taskRecoveryConfirmBanner") : sum
            }
            if status == "paused_offline" {
                let sum = formatTaskStatusReason(cardState?.statusReason, fallbackText: cardState?.recoverySummary, t: tVars)
                return sum.isEmpty ? hub.t("taskRecoveryOfflineBanner") : sum
            }
            if status == "waiting", !curAction.isEmpty {
                let parts = [curAction, (cardState?.harness ?? "").isEmpty ? nil : cardState?.harness].compactMap { $0 }
                return parts.joined(separator: " · ")
            }
            if status == "failed" || status == "cancelled" {
                let fallback = (cardState?.recoveryState == "device_offline" && !(cardState?.recoverySummary ?? "").isEmpty) ? cardState?.recoverySummary : cardState?.error
                let reason = formatTaskStatusReason(cardState?.statusReason, fallbackText: fallback, t: tVars)
                if !reason.isEmpty { return reason }
            }
            let resumedHint = cardState?.recoveryState == "auto_resumed" ? hub.t("taskResumedAfterRestart") : nil
            let base = [resumedHint, (cardState?.harness ?? "").isEmpty ? nil : cardState?.harness, dur.isEmpty ? nil : dur].compactMap { $0 }.joined(separator: " · ")
            if !base.isEmpty { return base }
            return ""
        }()
        let metaLine: String = {
            guard isWaitingTakeover, !takeoverDeviceName.isEmpty else { return baseMetaLine }
            if baseMetaLine.isEmpty { return takeoverDeviceName }
            if baseMetaLine.contains(takeoverDeviceName) { return baseMetaLine }
            return "\(baseMetaLine) · \(takeoverDeviceName)"
        }()
        let actionLabel = (blocked || stalled)
            ? hub.t("subBotHandleAction")
            : (status == "failed" ? hub.t("subBotViewLogs") : hub.t("stageOpenAction"))
        let avatarSeed: String = {
            if let st = cardState {
                let key = (st.alias?.isEmpty == false ? st.alias! : st.id).trimmingCharacters(in: .whitespacesAndNewlines)
                return st.botId.isEmpty ? key : "\(st.botId):\(key)"
            }
            return "\(botId):\(taskId)"
        }()
        let colorHex = parentColorHexOverride ?? parentBotColorHex(botId, hub: hub)
        let mood: PebbleMood? = (blocked || stalled) ? .wait : (running ? pebbleMoodFor(tool: liveTool, interimKind: nil, waiting: false) : nil)
        let clampBadge: String? = (cardState?.permissionClamp ?? task?.permissionClamp).map {
            formatPermissionClampBadgeText($0) { key, vars in hub.t(key, vars) }
        }
        SubBotTaskCardContent(
            avatarSeed: avatarSeed,
            parentColorHex: colorHex,
            title: title,
            status: status,
            statusText: taskStatusText(status, stalled: stalled, pendingSummary: pendingSummary, waitingDeps: cardState?.isWaitingOnDeps ?? false, hub: hub),
            clampBadgeText: clampBadge,
            hostBadge: taskHostBadge(for: liveTask, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName),
            metaLine: metaLine,
            metaMonospaced: !liveTool.isEmpty && progressAgo.isEmpty,
            actionLabel: actionLabel,
            directHandleLabel: isWaitingTakeover ? hub.t("subBotHandleAction") : nil,
            running: running,
            blocked: blocked,
            stalled: stalled,
            pendingSummary: pendingSummary,
            terminal: terminal,
            mood: mood,
            inSidebar: inSidebar,
            onOpen: {
                if let liveTask {
                    router.openTask(botId: botId, task: liveTask)
                } else if let ref = stageRef {
                    router.openStage(botId: botId, ref: ref)
                }
            },
            onDirectHandle: isWaitingTakeover ? {
                router.openDesktop(takeoverTarget, botId: botId)
            } : nil
        )
        .equatable()
        .task(id: TaskFetchKey(taskId: taskId, needsCard: cardState == nil, status: status)) {
            guard cardState == nil, !taskId.isEmpty, isSubBotLive(status) || status == "queued" else { return }
            _ = try? await hub.fetchTask(taskId)
        }
    }
    private struct TaskFetchKey: Equatable { let taskId: String; let needsCard: Bool; let status: String }
}
struct BotTasksSection: View {
    private struct TasksReloadKey: Equatable { let botId: String; let isActive: Bool; let isConnected: Bool; let online: Bool }
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var botId: String; var isActive: Bool = true; var onSelectTask: (BotTask) -> Void; @State private var filter: TaskFilterKind = .all; @State private var showAll = false; @State private var loading = false; @State private var err = ""; private var allTasks: [BotTask] { (hub.tasks[botId] ?? []).filter { !$0.isCrossBotCollab } }; private var matchingTasks: [BotTask] { switch filter { case .all: return allTasks; case .worker: return allTasks.filter { $0.kind == "worker" }; case .routine: return allTasks.filter { $0.kind == "routine" }; case .desktop: return allTasks.filter { $0.kind == "desktop" } } }; private var filteredTasks: [BotTask] { showAll ? matchingTasks : Array(matchingTasks.prefix(6)) }
    var body: some View {
        VStack(alignment: .leading, spacing: WorkspacePanelMetrics.sectionHeaderSpacing) {
            HStack(spacing: 8) {
                Text(hub.t("tasksTitle"))
                Spacer()
                Button {
                    Task { await reload() }
                } label: {
                    HubLoadingLabel(loading: loading) { Image(systemName: "arrow.clockwise") }.hubTouchTarget(alignment: .trailing)
                }.buttonStyle(.borderless).disabled(loading).accessibilityLabel(hub.t("refresh")).help(hub.t("refresh"))
            }.font(AppFont.sectionHeader).foregroundStyle(p.mute).padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding)
            HubOptionGrid(
                selection: $filter,
                options: [
                    (.all, hub.t("taskFilterAll")),
                    (.worker, hub.t("taskFilterWorkers")),
                    (.routine, hub.t("taskFilterRoutines")),
                    (.desktop, hub.t("taskFilterDesktop")),
                ],
                columns: 2
            )
            VStack(alignment: .leading, spacing: 0) {
                if !err.isEmpty { StatusText(text: err).padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding).padding(.vertical, WorkspacePanelMetrics.cardVerticalPadding) }
                if filteredTasks.isEmpty { Text(hub.t("taskEmpty")).font(AppFont.font(.secondary)).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding).padding(.vertical, WorkspacePanelMetrics.cardVerticalPadding) } else {
                    ForEach(Array(filteredTasks.enumerated()), id: \.element.id) { idx, task in
                        if idx > 0 { Rectangle().fill(Color.primary.opacity(p.dark ? 0.10 : 0.08)).frame(height: 0.5).padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding) }
                        taskRow(task).padding(.horizontal, WorkspacePanelMetrics.rowHoverInset).padding(.vertical, 4)
                    }
                    if matchingTasks.count > 6 { Rectangle().fill(Color.primary.opacity(p.dark ? 0.10 : 0.08)).frame(height: 0.5).padding(.horizontal, WorkspacePanelMetrics.cardHorizontalPadding); Button { showAll.toggle() } label: { Text(showAll ? hub.t("tasksShowLess") : hub.t("tasksShowAll", ["count": matchingTasks.count])).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .center).contentShape(Rectangle()) }.buttonStyle(.borderless) }
                }
            }.frame(minWidth: 0, maxWidth: .infinity, alignment: .leading).background(p.formCard, in: RoundedRectangle(cornerRadius: WorkspacePanelMetrics.cardCornerRadius, style: .continuous))
        }.onChange(of: botId) { _, _ in showAll = false }
        .task(id: TasksReloadKey(botId: botId, isActive: isActive, isConnected: hub.isConnected, online: hub.online)) {
            guard isActive, hub.online else { return }
            try? await Task.sleep(for: .milliseconds(280))
            guard !Task.isCancelled, isActive, hub.online else { return }; await reload()
        }
    }
    private func taskRow(_ task: BotTask) -> some View { let vis = taskStatusVisual(task.status, stalled: task.isStalled, pendingSummary: task.isPendingSummary, palette: p); let deviceLabel = taskDeviceLabel(task.deviceId, nodes: hub.nodes); let hostBadge = taskHostBadge(for: task, nodes: hub.nodes, selfDeviceName: hub.selfDeviceDisplayName); let activeTool = task.status == "running" ? hub.taskLiveChannel(task.id).activeTool : ""; let progressAgo = task.status == "running" ? formatTaskProgressAgo(task.lastProgressAt ?? task.startedAt ?? task.createdAt, hub: hub) : ""; let resumedNote = task.recoveryState == "auto_resumed" ? hub.t("taskResumedAfterRestart") : nil; let dur = formatDurationMs(task.durationMs); let stamp = fastFormatShortTime(task.startedAt ?? task.createdAt); let meta = [taskKindText(task.kind, hub: hub), progressAgo.isEmpty ? nil : progressAgo, resumedNote, hostBadge == nil ? deviceLabel : nil, dur.isEmpty ? nil : dur, stamp.isEmpty ? nil : stamp].compactMap { $0 }.joined(separator: " · "); let clampBadge = task.permissionClamp.map { formatPermissionClampBadgeText($0) { key, vars in hub.t(key, vars) } }; return Button { onSelectTask(task) } label: { VStack(alignment: .leading, spacing: 4) { HStack(spacing: 6) { Text(task.displayTitle).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).lineLimit(1); Spacer(minLength: 4); if let hostBadge { HostBadgePill(badge: hostBadge) }; if let clampBadge, !clampBadge.isEmpty { Text(clampBadge).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.busyInk).padding(.horizontal, 6).padding(.vertical, 2).background(p.busy.opacity(0.16), in: Capsule()).lineLimit(1).fixedSize(horizontal: true, vertical: false) }; StatusIndicator(text: taskStatusText(task.status, stalled: task.isStalled, pendingSummary: task.isPendingSummary, waitingDeps: task.isWaitingOnDeps, hub: hub), color: vis.fg) }; if !meta.isEmpty { Text(meta).font(AppFont.font(.caption)).foregroundStyle(.secondary).lineLimit(1) }; if !activeTool.isEmpty { Text(hub.t("callingTool", ["tool": activeTool])).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.busyInk).lineLimit(1) } else if task.statusReason != nil || !(task.error ?? "").isEmpty { let localizedErr = formatTaskStatusReason(task.statusReason, fallbackText: task.error) { k, vars in vars.isEmpty ? hub.t(k) : hub.t(k, vars) }; if !localizedErr.isEmpty { Text(localizedErr).font(AppFont.font(.caption)).foregroundStyle(p.danger).lineLimit(2) } } }.padding(.horizontal, WorkspacePanelMetrics.rowInnerHorizontalPadding).padding(.vertical, 8).frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).contentShape(Rectangle()) }.buttonStyle(HubListRowButtonStyle(cornerRadius: 12)) }
    private func reload() async { guard hub.online else { return }; loading = true; defer { loading = false }; do { _ = try await hub.fetchBotTasks(botId, limit: 30); err = "" } catch { guard !isCancellationError(error) else { return }; if hub.connState == .connected && !hub.online { return }; err = errText(error, hub.t("connFailed")) } }
}
