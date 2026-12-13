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
    case "waiting_approval", "waiting_question", "paused_quota":
        return (p.busyInk, p.busy.opacity(0.16))
    case "waiting_takeover":
        return (p.pinkInk, p.pink)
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

struct SidebarSubBotTree {
    let activeRipples: [Ripple]
    let tasksByRipple: [String: [BotTask]]
    let standalone: [BotTask]

    var isEmpty: Bool { activeRipples.isEmpty && standalone.isEmpty }

    var totalSubCount: Int {
        standalone.count + activeRipples.reduce(0) { sum, rp in
            let cnt = tasksByRipple[rp.id]?.count ?? rp.members?.count ?? 0
            return sum + cnt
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
        case "running", "queued": return 0
        case "waiting_approval", "waiting_question", "waiting_takeover": return 1
        case "paused_quota": return 2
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
        } else if tk.isActive {
            standalone.append(tk)
        }
    }
    for key in tasksByRipple.keys {
        tasksByRipple[key] = sortList(tasksByRipple[key] ?? [])
    }
    return SidebarSubBotTree(
        activeRipples: activeRipples,
        tasksByRipple: tasksByRipple,
        standalone: sortList(standalone)
    )
}

private let recentTerminalStripWindowSeconds: TimeInterval = 15 * 60

private func parseTaskTimestamp(_ raw: String?) -> Date? {
    guard let s = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !s.isEmpty else { return nil }
    let f1 = ISO8601DateFormatter()
    f1.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    if let d = f1.date(from: s) { return d }
    let f2 = ISO8601DateFormatter()
    f2.formatOptions = [.withInternetDateTime]
    return f2.date(from: s)
}

private func isRecentTerminalForStrip(_ task: BotTask, now: Date) -> Bool {
    guard !task.isActive else { return false }
    if task.status == "failed" { return true }
    guard task.status == "completed" || task.status == "cancelled" else { return false }
    guard let ts = parseTaskTimestamp(task.finishedAt ?? task.startedAt ?? task.createdAt) else {
        return false
    }
    return now.timeIntervalSince(ts) <= recentTerminalStripWindowSeconds
}

private func stripTasks(
    from allTasks: [BotTask],
    activeRippleIds: Set<String>,
    dismissed: Set<String>,
    now: Date = Date()
) -> [BotTask] {
    let candidates = allTasks.filter { tk in
        guard !activeRippleIds.contains(tk.rippleId ?? "") else { return false }
        if tk.isActive { return true }
        if dismissed.contains(tk.id) { return false }
        return isRecentTerminalForStrip(tk, now: now)
    }
    let sorted = candidates.sorted { a, b in
        if a.isActive != b.isActive { return a.isActive && !b.isActive }
        return (a.finishedAt ?? a.createdAt ?? "") > (b.finishedAt ?? b.createdAt ?? "")
    }
    return Array(sorted.prefix(6))
}

struct BotChatTaskStrip: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @State private var stripWidth: CGFloat = 0

    var botId: String
    var pal: (accent: Color, text: Color, soft: Color)
    var onSelectTask: (BotTask) -> Void
    var onSelectRipple: (Ripple) -> Void

    private var activeRipples: [Ripple] {
        (hub.ripples[botId] ?? []).filter(\.isActive)
    }

    private var activeRippleIds: Set<String> {
        Set(activeRipples.map(\.id))
    }

    private var items: [BotTask] {
        stripTasks(
            from: hub.tasks[botId] ?? [],
            activeRippleIds: activeRippleIds,
            dismissed: hub.dismissedStripTaskIds
        )
    }

    private var maxCapsuleWidth: CGFloat {
        let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: false)
        let fallback: CGFloat = compact ? 320 : 440
        guard stripWidth > hPad * 2 + 80 else { return fallback }
        let available = stripWidth - hPad * 2
        return compact ? available : min(available, 460)
    }

    var body: some View {
        if !activeRipples.isEmpty || !items.isEmpty {
            let hPad = ChatThreadMetrics.horizontalPadding(compact: compact, inSidebar: false)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(activeRipples) { r in
                        rippleCapsule(r)
                    }
                    ForEach(items) { task in
                        taskCapsule(task)
                    }
                }
                .padding(.horizontal, hPad)
                .padding(.top, 4)
                .padding(.bottom, 2)
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { stripWidth = $0 }
            .frame(maxWidth: ChatThreadMetrics.maxContentWidth + hPad * 2)
            .frame(maxWidth: .infinity)
        }
    }

    private func rippleCapsule(_ r: Ripple) -> some View {
        let vis = rippleStatusVisual(r.status, palette: p)
        let members = (hub.tasks[botId] ?? []).filter { $0.rippleId == r.id }
        let total = max(members.count, r.members?.count ?? 0)
        let running = members.filter { $0.status == "running" }.count

        return Button {
            onSelectRipple(r)
        } label: {
            HStack(spacing: 6) {
                Image(systemName: StageStateOps.symbolName(for: .ripple))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(pal.accent)

                Text(r.displayTitle)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .layoutPriority(1)

                if total > 0 {
                    Text(running > 0 ? "\(running)/\(total)" : "\(total)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                        .layoutPriority(2)
                }

                Text(rippleStatusText(r.status, hub: hub))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(vis.fg)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(vis.bg, in: Capsule())
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .layoutPriority(3)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .frame(maxWidth: maxCapsuleWidth, alignment: .leading)
            .background(p.card, in: Capsule())
            .overlay(Capsule().stroke(pal.accent.opacity(0.45), lineWidth: 0.75))
            .hubCompactPillHitTarget()
        }
        .buttonStyle(PressStyle())
        .accessibilityLabel("\(r.displayTitle), \(total > 0 ? (running > 0 ? "\(running)/\(total), " : "\(total), ") : "")\(rippleStatusText(r.status, hub: hub))")
    }

    private func taskCapsule(_ task: BotTask) -> some View {
        let vis = taskStatusVisual(task.status, palette: p)
        let deviceLabel = taskDeviceLabel(task.deviceId, nodes: hub.nodes)
        let routing = taskRoutingDisplay(for: task.placement, nodes: hub.nodes, hub: hub)
        let activeTool = task.status == "running" ? (hub.taskTools[task.id] ?? "") : ""
        let harness = (task.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isTerminal = !task.isActive
        let strokeColor: Color = (task.isWaiting || task.status == "failed" || task.status == "completed")
            ? vis.fg.opacity(0.42)
            : p.s2

        return HStack(spacing: 4) {
            Button {
                if isTerminal {
                    hub.dismissedStripTaskIds.insert(task.id)
                }
                onSelectTask(task)
            } label: {
                HStack(spacing: 6) {
                    BotAvatar(
                        id: subBotAvatarSeed(task),
                        size: 16,
                        color: parentBotColorHex(task.botId.isEmpty ? botId : task.botId, bots: hub.bots),
                        busy: isSubBotRunning(task.status),
                        subBot: true
                    )

                    Text(subBotLabel(task))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .layoutPriority(1)

                    if let routing {
                        Text(routing.modeLabel)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(routing.isRemote ? p.lilacInk : p.text2)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(routing.isRemote ? p.lilac : p.s1, in: Capsule())
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .layoutPriority(2)
                        if let summary = routing.summary {
                            Text(summary)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .layoutPriority(0)
                        } else if let deviceLabel {
                            Text(deviceLabel)
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.lilacInk)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(p.lilac, in: Capsule())
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .layoutPriority(1)
                        }
                    } else if let deviceLabel {
                        Text(deviceLabel)
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.lilacInk)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(p.lilac, in: Capsule())
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(1)
                    }

                    if !harness.isEmpty {
                        Text(harness)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .layoutPriority(2)
                    }

                    if !activeTool.isEmpty {
                        Text(activeTool)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(pal.accent)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .layoutPriority(0)
                    }

                    Text(taskStatusText(task.status, hub: hub))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(vis.fg)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(vis.bg, in: Capsule())
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                        .layoutPriority(3)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .frame(maxWidth: isTerminal ? max(160, maxCapsuleWidth - 48) : maxCapsuleWidth, alignment: .leading)
                .background(p.card, in: Capsule())
                .overlay(Capsule().stroke(strokeColor, lineWidth: 0.75))
                .hubCompactPillHitTarget()
            }
            .buttonStyle(PressStyle())
            .accessibilityLabel("\(subBotLabel(task)), \(taskStatusText(task.status, hub: hub))")

            if isTerminal {
                Button {
                    hub.dismissedStripTaskIds.insert(task.id)
                } label: {
                    Image(systemName: "xmark")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.text2)
                        .padding(6)
                        .background(p.card, in: Circle())
                        .overlay(Circle().stroke(p.s2, lineWidth: 0.75))
                        .hubTouchTarget()
                }
                .buttonStyle(PressStyle())
                .accessibilityLabel(hub.t("close"))
                .help(hub.t("close"))
            }
        }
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
