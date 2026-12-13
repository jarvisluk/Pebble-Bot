import SwiftUI

enum TaskFilterKind: String, CaseIterable, Hashable {
    case all
    case worker
    case routine
    case desktop
}

@MainActor
func taskDeviceLabel(_ deviceId: String?, nodes: [NodeInfo]) -> String? {
    let clean = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    guard !clean.isEmpty, clean != "local" else { return nil }
    if let match = nodes.first(where: { $0.id == clean }), let name = match.name, !name.isEmpty {
        return name
    }
    return clean
}

@MainActor
func taskRoutingDisplay(
    for placement: TaskPlacementView?,
    nodes: [NodeInfo],
    hub: HubStore
) -> TaskRoutingInfo? {
    TaskRoutingInfo.resolve(placement: placement, nodes: nodes) { key, vars in
        hub.t(key, vars)
    }
}

struct TaskRoutingInlineView: View {
    @Environment(\.palette) private var p
    var routing: TaskRoutingInfo
    var neutralBg: Color? = nil

    var body: some View {
        HStack(spacing: 6) {
            Text(routing.modeLabel)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(routing.isRemote ? p.lilacInk : p.text2)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(routing.isRemote ? p.lilac : (neutralBg ?? p.s1), in: Capsule())
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
            if let summary = routing.summary {
                Text(summary)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
        }
    }
}

@MainActor
func taskStatusVisual(_ status: String, palette p: Palette) -> (fg: Color, bg: Color) {
    switch status {
    case "running":
        return (p.sageInk, p.sage)
    case "queued", "waiting":
        return (p.text2, p.s1)
    case "waiting_approval", "waiting_question", "waiting_secret", "waiting_takeover", "paused_quota":
        return (p.busyInk, p.busy.opacity(0.16))
    case "completed":
        return (p.sageInk, p.sage)
    case "failed":
        return (p.pinkInk, p.pink)
    case "cancelled":
        return (p.mute, p.s1)
    default:
        return (p.text2, p.s1)
    }
}

@MainActor
func taskStatusText(_ status: String, hub: HubStore) -> String {
    let key = "taskStatus_\(status)"
    let val = hub.t(key)
    return val == key ? status : val
}

@MainActor
func taskKindText(_ kind: String, hub: HubStore) -> String {
    let key = "taskKind_\(kind)"
    let val = hub.t(key)
    return val == key ? kind : val
}

@MainActor
func rippleStatusVisual(_ status: String, palette p: Palette) -> (fg: Color, bg: Color) {
    switch status {
    case "active":
        return (p.sageInk, p.sage)
    case "paused":
        return (p.busy, p.busy.opacity(0.16))
    case "completed":
        return (p.sageInk, p.sage)
    case "cancelled", "closed":
        return (p.mute, p.s1)
    default:
        return (p.text2, p.s1)
    }
}

@MainActor
func rippleStatusText(_ status: String, hub: HubStore) -> String {
    let key = "rippleStatus_\(status)"
    let val = hub.t(key)
    return val == key ? status : val
}

func subBotAvatarSeed(_ task: BotTask) -> String {
    let key = (task.alias?.isEmpty == false ? task.alias! : task.id)
        .trimmingCharacters(in: .whitespacesAndNewlines)
    return task.botId.isEmpty ? key : "\(task.botId):\(key)"
}

func parentBotColorHex(_ botId: String, bots: [BotStatus]) -> String {
    let idx = bots.firstIndex(where: { $0.id == botId }) ?? -1
    let custom = idx >= 0 ? bots[idx].color : nil
    return botColorHex(botId, idx, custom: custom)
}

func subBotLabel(_ task: BotTask) -> String {
    if let alias = task.alias?.trimmingCharacters(in: .whitespacesAndNewlines), !alias.isEmpty {
        return "@\(alias)"
    }
    return task.displayTitle
}

func isSubBotRunning(_ status: String) -> Bool {
    status == "running" || status == "queued"
}

func isSubBotBlocked(_ status: String) -> Bool {
    status == "waiting_approval" || status == "waiting_question" || status == "waiting_secret" || status == "waiting_takeover" || status == "paused_quota"
}

func isSubBotLive(_ status: String) -> Bool {
    isSubBotRunning(status) || isSubBotBlocked(status)
}

private func blockedSubBotPriority(_ status: String) -> Int {
    switch status {
    case "waiting_takeover": return 0
    case "waiting_secret": return 1
    case "waiting_approval": return 2
    case "waiting_question": return 3
    case "paused_quota": return 4
    default: return 5
    }
}

func blockedTasksForDock(_ tasks: [BotTask]) -> [BotTask] {
    tasks
        .filter { isSubBotBlocked($0.status) }
        .sorted { a, b in
            let pa = blockedSubBotPriority(a.status)
            let pb = blockedSubBotPriority(b.status)
            if pa != pb { return pa < pb }
            return (a.startedAt ?? a.createdAt ?? "") > (b.startedAt ?? b.createdAt ?? "")
        }
}

struct SubBotHeaderSummary {
    let runningCount: Int
    let blockedCount: Int
    var totalLiveCount: Int { runningCount + blockedCount }
}

func subBotHeaderSummary(_ tasks: [BotTask]) -> SubBotHeaderSummary {
    var running = 0
    var blocked = 0
    for tk in tasks {
        if isSubBotBlocked(tk.status) {
            blocked += 1
        } else if isSubBotRunning(tk.status) {
            running += 1
        }
    }
    return SubBotHeaderSummary(runningCount: running, blockedCount: blocked)
}

func isRippleIdle(_ ripple: Ripple, tasks: [BotTask]) -> Bool {
    guard ripple.isActive else { return false }
    let linked = tasks.filter { $0.rippleId == ripple.id }
    let members = linked.isEmpty ? (ripple.members ?? []) : linked
    if members.contains(where: { isSubBotLive($0.status) }) { return false }
    if linked.isEmpty && (ripple.activeCount ?? 0) > 0 { return false }
    return true
}

struct SidebarSubBotTree {
    let activeRipples: [Ripple]
    let idleRippleIds: Set<String>
    let tasksByRipple: [String: [BotTask]]
    let standalone: [BotTask]

    var isEmpty: Bool { activeRipples.isEmpty && standalone.isEmpty }

    var totalSubCount: Int {
        standalone.count + activeRipples.reduce(0) { sum, rp in
            if idleRippleIds.contains(rp.id) { return sum + 1 }
            let cnt = tasksByRipple[rp.id]?.count ?? rp.members?.count ?? 1
            return sum + max(cnt, 1)
        }
    }
}

func visibleSubBotsForSidebar(tasks: [BotTask], ripples: [Ripple]) -> SidebarSubBotTree {
    let activeRipples = ripples.filter(\.isActive)
    let activeRippleIds = Set(activeRipples.map(\.id))
    var tasksByRipple: [String: [BotTask]] = [:]
    var standalone: [BotTask] = []

    func rank(_ status: String) -> Int {
        switch status {
        case "waiting_takeover", "waiting_secret", "waiting_approval", "waiting_question": return 0
        case "paused_quota": return 1
        case "running", "queued": return 2
        case "waiting": return 3
        default: return 4
        }
    }

    func sortList(_ arr: [BotTask]) -> [BotTask] {
        arr.sorted { a, b in
            let ra = rank(a.status)
            let rb = rank(b.status)
            if ra != rb { return ra < rb }
            return (a.createdAt ?? "") > (b.createdAt ?? "")
        }
    }

    for tk in tasks {
        if let rid = tk.rippleId, activeRippleIds.contains(rid) {
            tasksByRipple[rid, default: []].append(tk)
        } else if isSubBotLive(tk.status) {
            standalone.append(tk)
        }
    }
    var idleRippleIds: Set<String> = []
    for rp in activeRipples {
        if let list = tasksByRipple[rp.id] {
            tasksByRipple[rp.id] = sortList(list)
        }
        if isRippleIdle(rp, tasks: tasks) {
            idleRippleIds.insert(rp.id)
        }
    }
    return SidebarSubBotTree(
        activeRipples: activeRipples,
        idleRippleIds: idleRippleIds,
        tasksByRipple: tasksByRipple,
        standalone: sortList(standalone)
    )
}

struct BotChatTaskStrip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var botId: String
    var pal: (accent: Color, text: Color, soft: Color)
    var onSelectTask: (BotTask) -> Void
    var onSelectRipple: (Ripple) -> Void

    private var blockedItems: [BotTask] {
        blockedTasksForDock(hub.tasks[botId] ?? [])
    }

    var body: some View {
        if let top = blockedItems.first {
            let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: false)
            let topLabel = subBotLabel(top)
            let statusLabel = taskStatusText(top.status, hub: hub)
            let summaryText = blockedItems.count == 1
                ? hub.t("subBotNeedAttentionSingle", ["name": topLabel, "status": statusLabel])
                : hub.t("subBotNeedAttentionMulti", ["n": "\(blockedItems.count)", "name": topLabel])

            HStack(spacing: 8) {
                Circle()
                    .fill(p.busy)
                    .frame(width: 7, height: 7)
                BotAvatar(
                    id: subBotAvatarSeed(top),
                    size: 18,
                    color: parentBotColorHex(top.botId.isEmpty ? botId : top.botId, bots: hub.bots),
                    busy: false,
                    subBot: true
                )
                Text(summaryText)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.busyInk)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button {
                    onSelectTask(top)
                } label: {
                    Text(hub.t("subBotHandleAction"))
                        .font(AppFont.font(.caption, weight: .semibold))
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground()
                .controlSize(platformControlSize)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .background(p.busy.opacity(p.dark ? 0.16 : 0.12), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(p.busy.opacity(0.42), lineWidth: 0.75)
            )
            .padding(.horizontal, hPad)
            .padding(.top, 4)
            .padding(.bottom, 4)
            .frame(maxWidth: ChatThreadMetrics.maxContentWidth + hPad * 2)
            .frame(maxWidth: .infinity)
            .accessibilityIdentifier("chat.taskBlockerDock")
        }
    }
}

struct SubBotTimelineCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    var botId: String
    var stageRef: StageRef? = nil
    var task: BotTask? = nil
    var inSidebar: Bool = false

    @State private var closingRipple = false

    private var botTasks: [BotTask] { hub.tasks[botId] ?? [] }
    private var botRipples: [Ripple] { hub.ripples[botId] ?? [] }

    var body: some View {
        let isRippleKind = stageRef?.resolvedKind == .ripple
        if isRippleKind {
            rippleBody
        } else {
            taskBody
        }
    }

    @ViewBuilder
    private var rippleBody: some View {
        let rippleId = stageRef?.rippleId ?? ""
        let liveRipple = botRipples.first(where: { $0.id == rippleId })
        let linkedMembers = rippleId.isEmpty ? [] : botTasks.filter { $0.rippleId == rippleId }
        let members = linkedMembers.isEmpty ? (liveRipple?.members ?? []) : linkedMembers
        let title = (liveRipple?.displayTitle.isEmpty == false ? liveRipple!.displayTitle : nil)
            ?? (stageRef?.title?.isEmpty == false ? stageRef!.title! : nil)
            ?? (rippleId.isEmpty ? hub.t("stageRippleTab") : rippleId)
        let status = liveRipple?.status ?? "active"
        let active = liveRipple?.isActive ?? true
        let idle = liveRipple.map { isRippleIdle($0, tasks: botTasks) } ?? false
        let runningMembers = members.filter { isSubBotRunning($0.status) }
        let blockedMembers = members.filter { isSubBotBlocked($0.status) }

        let pill: (text: String, fg: Color, bg: Color, isWarn: Bool, isSettled: Bool) = {
            if !active {
                let vis = rippleStatusVisual(status, palette: p)
                return (rippleStatusText(status, hub: hub), vis.fg, vis.bg, false, true)
            }
            if !blockedMembers.isEmpty {
                return (hub.t("subBotBlockedCount", ["n": "\(blockedMembers.count)"]), p.busyInk, p.busy.opacity(0.16), true, false)
            }
            if !runningMembers.isEmpty {
                return (hub.t("subBotRunningCount", ["n": "\(runningMembers.count)"]), p.sageInk, p.sage, false, false)
            }
            if idle {
                return (hub.t("subBotIdleBadge"), p.text2, p.s1, false, true)
            }
            let vis = rippleStatusVisual(status, palette: p)
            return (rippleStatusText(status, hub: hub), vis.fg, vis.bg, false, false)
        }()

        let detailLine: String = {
            if let first = blockedMembers.first {
                return "\(subBotLabel(first)) · \(taskStatusText(first.status, hub: hub))"
            }
            if !runningMembers.isEmpty {
                return runningMembers.prefix(2).map { m in
                    let tool = hub.taskTools[m.id] ?? ""
                    return tool.isEmpty ? subBotLabel(m) : "\(subBotLabel(m)) · \(tool)"
                }.joined(separator: " · ")
            }
            if idle && !members.isEmpty {
                return hub.t("subBotIdleMembersHint", ["n": "\(members.count)"])
            }
            if !members.isEmpty {
                return hub.t("subBotCountBadge", ["n": "\(members.count)"])
            }
            return stageRef?.subtitle ?? ""
        }()

        let avatarMembers = Array((runningMembers.isEmpty ? members : runningMembers).prefix(3))
        let cardBg: Color = pill.isWarn
            ? p.busy.opacity(p.dark ? 0.14 : 0.10)
            : (pill.isSettled ? (inSidebar ? p.s2 : p.s1) : p.card)
        let strokeColor: Color = pill.isWarn
            ? p.busy.opacity(0.45)
            : (pill.isSettled ? Color.clear : p.s2)
        let colorHex = parentBotColorHex(botId, bots: hub.bots)

        HStack(spacing: 8) {
            Button {
                if let liveRipple {
                    router.openRipple(botId: botId, ripple: liveRipple)
                } else if let ref = stageRef {
                    router.openStage(botId: botId, ref: ref)
                }
            } label: {
                HStack(spacing: 10) {
                    if !avatarMembers.isEmpty {
                        HStack(spacing: 2) {
                            ForEach(avatarMembers) { m in
                                BotAvatar(
                                    id: subBotAvatarSeed(m),
                                    size: 20,
                                    color: colorHex,
                                    busy: isSubBotRunning(m.status),
                                    subBot: true
                                )
                            }
                        }
                    } else {
                        Image(systemName: StageStateOps.symbolName(for: .ripple))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text2)
                            .frame(width: 28, height: 28)
                            .background(p.s1, in: Circle())
                    }

                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(title)
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .foregroundStyle(p.text)
                                .lineLimit(1)
                                .truncationMode(.tail)
                            Text(pill.text)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(pill.fg)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(pill.bg, in: Capsule())
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                        }
                        if !detailLine.isEmpty {
                            Text(detailLine)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)

                    if !(idle && !rippleId.isEmpty) {
                        HStack(spacing: 2) {
                            Text(blockedMembers.isEmpty ? hub.t("stageOpenAction") : hub.t("subBotHandleAction"))
                            Image(systemName: "chevron.right")
                        }
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: true, vertical: false)
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .frame(minHeight: platformMinHitTarget)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressStyle())

            if idle && !rippleId.isEmpty {
                Button {
                    guard !closingRipple else { return }
                    closingRipple = true
                    Task {
                        defer { closingRipple = false }
                        _ = try? await hub.updateRipple(rippleId, status: "completed", cleanupWorktrees: true)
                    }
                } label: {
                    Text(hub.t("subBotEndAction"))
                        .font(AppFont.font(.caption, weight: .semibold))
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(closingRipple)
                .padding(.trailing, 8)
            }
        }
        .frame(maxWidth: inSidebar ? .infinity : 460, alignment: .leading)
        .background(cardBg, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .stroke(strokeColor, lineWidth: 0.75)
        )
        .accessibilityIdentifier("chat.subBotCard.ripple")
    }

    @ViewBuilder
    private var taskBody: some View {
        let taskId = task?.id ?? stageRef?.taskId ?? ""
        let liveTask = task ?? botTasks.first(where: { $0.id == taskId })
        let status = liveTask?.status ?? stageRef?.subtitle ?? "completed"
        let running = isSubBotRunning(status)
        let blocked = isSubBotBlocked(status)
        let terminal = liveTask.map { !$0.isActive } ?? (status == "completed" || status == "failed" || status == "cancelled")
        let vis = taskStatusVisual(status, palette: p)
        let title = liveTask.map(subBotLabel)
            ?? (stageRef?.title?.isEmpty == false ? stageRef!.title! : nil)
            ?? (taskId.isEmpty ? hub.t("stageTaskTab") : taskId)
        let liveTool = (running && !taskId.isEmpty) ? (hub.taskTools[taskId] ?? "") : ""
        let dur = formatDurationMs(liveTask?.durationMs)

        let metaLine: String = {
            if !liveTool.isEmpty { return liveTool }
            if status == "failed", let err = liveTask?.error?.trimmingCharacters(in: .whitespacesAndNewlines), !err.isEmpty {
                return err
            }
            return [
                (liveTask?.harness ?? "").isEmpty ? nil : liveTask?.harness,
                dur.isEmpty ? nil : dur,
            ].compactMap { $0 }.joined(separator: " · ")
        }()

        let cardBg: Color = blocked
            ? p.busy.opacity(p.dark ? 0.14 : 0.10)
            : (terminal && status != "failed" ? (inSidebar ? p.s2 : p.s1) : p.card)
        let strokeColor: Color = blocked
            ? p.busy.opacity(0.45)
            : (status == "failed" ? p.pinkInk.opacity(0.42) : (terminal ? Color.clear : p.s2))
        let actionLabel = blocked
            ? hub.t("subBotHandleAction")
            : (status == "failed" ? hub.t("subBotViewLogs") : hub.t("stageOpenAction"))

        Button {
            if let liveTask {
                router.openTask(botId: botId, task: liveTask)
            } else if let ref = stageRef {
                router.openStage(botId: botId, ref: ref)
            }
        } label: {
            HStack(spacing: 10) {
                BotAvatar(
                    id: liveTask.map(subBotAvatarSeed) ?? "\(botId):\(taskId)",
                    size: 22,
                    color: parentBotColorHex(botId, bots: hub.bots),
                    busy: running,
                    subBot: true
                )
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(title)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        Text(taskStatusText(status, hub: hub))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(vis.fg)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(vis.bg, in: Capsule())
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                    if !metaLine.isEmpty {
                        Text(metaLine)
                            .font(AppFont.font(.caption, design: !liveTool.isEmpty ? .monospaced : .default))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                HStack(spacing: 2) {
                    Text(actionLabel)
                    Image(systemName: "chevron.right")
                }
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.text2)
                .fixedSize(horizontal: true, vertical: false)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .frame(maxWidth: inSidebar ? .infinity : 460, minHeight: platformMinHitTarget, alignment: .leading)
            .background(cardBg, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(strokeColor, lineWidth: 0.75)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(PressStyle())
        .accessibilityIdentifier("chat.subBotCard.task")
    }
}

struct BotTasksSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var botId: String
    var isActive: Bool = true
    var onSelectTask: (BotTask) -> Void

    @State private var filter: TaskFilterKind = .all
    @State private var showAll = false
    @State private var loading = false
    @State private var err = ""

    private var allTasks: [BotTask] { hub.tasks[botId] ?? [] }

    private var matchingTasks: [BotTask] {
        switch filter {
        case .all: return allTasks
        case .worker: return allTasks.filter { $0.kind == "worker" }
        case .routine: return allTasks.filter { $0.kind == "routine" }
        case .desktop: return allTasks.filter { $0.kind == "desktop" }
        }
    }

    private var filteredTasks: [BotTask] {
        showAll ? matchingTasks : Array(matchingTasks.prefix(6))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text(hub.t("tasksTitle"))
                Spacer()
                Button {
                    Task { await reload() }
                } label: {
                    HubLoadingLabel(loading: loading) {
                        Image(systemName: "arrow.clockwise")
                    }
                    .hubTouchTarget()
                }
                .buttonStyle(.borderless)
                .disabled(loading)
                .accessibilityLabel(hub.t("refresh"))
                .help(hub.t("refresh"))
            }
            .font(AppFont.font(.secondary))
            .foregroundStyle(p.mute)
            .padding(.horizontal, 16)

            HubSegmentedPicker(
                selection: $filter,
                options: [
                    (.all, hub.t("taskFilterAll")),
                    (.worker, hub.t("taskFilterWorkers")),
                    (.routine, hub.t("taskFilterRoutines")),
                    (.desktop, hub.t("taskFilterDesktop")),
                ]
            )

            VStack(alignment: .leading, spacing: 0) {
                if !err.isEmpty {
                    StatusText(text: err)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 10)
                }
                if filteredTasks.isEmpty {
                    Text(hub.t("taskEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 14)
                } else {
                    ForEach(Array(filteredTasks.enumerated()), id: \.element.id) { idx, task in
                        if idx > 0 {
                            Rectangle()
                                .fill(Color.primary.opacity(p.dark ? 0.10 : 0.08))
                                .frame(height: 0.5)
                                .padding(.leading, 16)
                        }
                        taskRow(task)
                            .padding(.horizontal, 16)
                            .padding(.vertical, 12)
                    }
                    if matchingTasks.count > 6 {
                        Rectangle()
                            .fill(Color.primary.opacity(p.dark ? 0.10 : 0.08))
                            .frame(height: 0.5)
                            .padding(.leading, 16)
                        Button {
                            showAll.toggle()
                        } label: {
                            Text(showAll ? hub.t("tasksShowLess") : hub.t("tasksShowAll", ["count": matchingTasks.count]))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.text2)
                                .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .center)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.borderless)
                    }
                }
            }
            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
            .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        }
        .onChange(of: botId) { _, _ in
            showAll = false
        }
        .task(id: "\(botId)-\(isActive)-\(hub.isConnected)") {
            guard isActive, hub.isConnected else { return }
            try? await Task.sleep(for: .milliseconds(280))
            guard !Task.isCancelled, isActive, hub.isConnected else { return }
            await reload()
        }
    }

    private func taskRow(_ task: BotTask) -> some View {
        let vis = taskStatusVisual(task.status, palette: p)
        let deviceLabel = taskDeviceLabel(task.deviceId, nodes: hub.nodes)
        let routing = taskRoutingDisplay(for: task.placement, nodes: hub.nodes, hub: hub)
        let activeTool = task.status == "running" ? (hub.taskTools[task.id] ?? "") : ""
        let dur = formatDurationMs(task.durationMs)
        let stamp = formatShortTime(task.startedAt ?? task.createdAt)
        let meta = [
            taskKindText(task.kind, hub: hub),
            (task.harness ?? "").isEmpty ? nil : task.harness,
            (task.model ?? "").isEmpty ? nil : task.model,
            dur.isEmpty ? nil : dur,
            (task.costUsd ?? 0) > 0 ? String(format: "$%.4f", task.costUsd!) : nil,
            stamp.isEmpty ? nil : stamp,
        ].compactMap { $0 }.joined(separator: " · ")

        return Button {
            onSelectTask(task)
        } label: {
            VStack(alignment: .leading, spacing: 5) {
                HStack(spacing: 6) {
                    Text(task.displayTitle)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(2)
                    Spacer(minLength: 4)
                    FlowLayout(spacing: 4) {
                        if let routing {
                            if !routing.isSplit, let deviceLabel {
                                Tag(text: deviceLabel, bg: p.lilac, fg: p.lilacInk)
                            }
                            Tag(
                                text: routing.modeLabel,
                                bg: routing.isRemote ? p.lilac : p.s1,
                                fg: routing.isRemote ? p.lilacInk : p.text2
                            )
                        } else if let deviceLabel {
                            Tag(text: deviceLabel, bg: p.lilac, fg: p.lilacInk)
                        }
                        Tag(text: taskStatusText(task.status, hub: hub), bg: vis.bg, fg: vis.fg)
                    }
                }
                if let summary = routing?.summary {
                    Text(summary)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                }
                if !meta.isEmpty {
                    Text(meta)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
                if !activeTool.isEmpty {
                    Text(hub.t("callingTool", ["tool": activeTool]))
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.busyInk)
                        .lineLimit(1)
                } else if let e = task.error, !e.isEmpty {
                    Text(e)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.danger)
                        .lineLimit(2)
                } else if let out = task.output?.trimmingCharacters(in: .whitespacesAndNewlines), !out.isEmpty {
                    Text(plainPreview(out))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                        .lineLimit(2)
                } else if !task.prompt.isEmpty {
                    Text(task.prompt)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
            }
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(HubListRowButtonStyle(cornerRadius: 12))
    }

    private func reload() async {
        guard hub.isConnected else { return }
        loading = true
        defer { loading = false }
        do {
            _ = try await hub.fetchBotTasks(botId, limit: 30)
            err = ""
        } catch {
            err = errText(error, hub.t("connFailed"))
        }
    }
}
