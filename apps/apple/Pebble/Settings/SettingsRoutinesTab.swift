import SwiftUI

private enum RoutineStatusFilter: String, CaseIterable, Hashable {
    case all
    case enabled
    case error
    case disabled
}

private struct RoutineEditTarget: Identifiable {
    let botId: String
    let routine: RoutineItem?
    let allowBotSelection: Bool

    var id: String {
        if let routine {
            return "edit-\(botId)-\(routine.id)"
        }
        return "create-\(botId)-\(allowBotSelection)"
    }
}

private struct RoutineHistoryTarget: Identifiable {
    let botId: String
    let routine: RoutineItem

    var id: String { "\(botId)-\(routine.id)" }
}

private struct BotRoutineEntry: Identifiable {
    let botId: String
    let botName: String
    let routine: RoutineItem

    var id: String { "\(botId)/\(routine.id)" }
}

private struct BotRoutineGroup: Identifiable {
    let botId: String
    let botName: String
    let botIndex: Int
    let avatar: String?
    let color: String?
    let items: [RoutineItem]

    var id: String { botId }
}

struct SettingsRoutinesTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var loading = false
    @State private var statusFilter: RoutineStatusFilter = .all
    @State private var botFilter = ""
    @State private var query = ""
    @State private var editTarget: RoutineEditTarget? = nil
    @State private var historyTarget: RoutineHistoryTarget? = nil
    @State private var copyFeedbackSeq = 0
    @State private var selectionFeedbackSeq = 0

    private var allEntries: [BotRoutineEntry] {
        var out: [BotRoutineEntry] = []
        var seenBots = Set<String>()
        for bot in hub.bots {
            seenBots.insert(bot.id)
            for rt in hub.routines[bot.id] ?? [] {
                out.append(BotRoutineEntry(botId: bot.id, botName: bot.displayName, routine: rt))
            }
        }
        for (bid, list) in hub.routines.sorted(by: { $0.key < $1.key }) where !seenBots.contains(bid) {
            for rt in list {
                let name = (rt.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                out.append(BotRoutineEntry(botId: bid, botName: name.isEmpty ? bid : name, routine: rt))
            }
        }
        return out
    }

    private func isFailing(_ rt: RoutineItem) -> Bool {
        if rt.running == true { return false }
        if rt.lastRun?.status == "error" { return true }
        let hasWatch = !(rt.watchCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return hasWatch && (rt.watchState?.lastExitCode ?? 0) != 0
    }

    private var totalCount: Int { allEntries.count }
    private var enabledCount: Int { allEntries.filter { $0.routine.enabled == true }.count }
    private var errorCount: Int { allEntries.filter { isFailing($0.routine) }.count }

    private var filteredEntries: [BotRoutineEntry] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return allEntries.filter { entry in
            let rt = entry.routine
            if !botFilter.isEmpty && entry.botId != botFilter {
                return false
            }
            switch statusFilter {
            case .all:
                break
            case .enabled:
                if rt.enabled != true { return false }
            case .disabled:
                if rt.enabled == true { return false }
            case .error:
                if !isFailing(rt) { return false }
            }
            if !q.isEmpty {
                let hay = [
                    rt.name ?? "",
                    rt.id,
                    entry.botId,
                    entry.botName,
                    rt.prompt ?? "",
                    rt.cron ?? "",
                    rt.dailyAt ?? "",
                    rt.watchCommand ?? "",
                    rt.harness ?? "",
                    harnessDisplayLabel(rt.harness, from: hub),
                    rt.model ?? "",
                    rt.lastRun?.error ?? "",
                ]
                .joined(separator: " ")
                .lowercased()
                if !hay.contains(q) { return false }
            }
            return true
        }
    }

    private var grouped: [BotRoutineGroup] {
        var map: [String: [RoutineItem]] = [:]
        var fallbackName: [String: String] = [:]
        for entry in filteredEntries {
            map[entry.botId, default: []].append(entry.routine)
            fallbackName[entry.botId] = entry.botName
        }
        var groups: [BotRoutineGroup] = []
        for (idx, bot) in hub.bots.enumerated() {
            guard let items = map.removeValue(forKey: bot.id), !items.isEmpty else { continue }
            groups.append(
                BotRoutineGroup(
                    botId: bot.id,
                    botName: bot.displayName,
                    botIndex: idx,
                    avatar: bot.avatar,
                    color: bot.color,
                    items: items
                )
            )
        }
        for (bid, items) in map.sorted(by: { $0.key < $1.key }) where !items.isEmpty {
            groups.append(
                BotRoutineGroup(
                    botId: bid,
                    botName: fallbackName[bid] ?? bid,
                    botIndex: groups.count,
                    avatar: nil,
                    color: nil,
                    items: items
                )
            )
        }
        return groups
    }

    var body: some View {
        Group {
            if !hub.isConnected {
                Section {
                    Text(hub.t("notConnectedHost"))
                        .foregroundStyle(p.mute)
                }
            } else {
                overviewSection
                contentSections
            }
        }
        .task(id: "\(hub.isConnected)|\(hub.activeServerId ?? "")|\(hub.authToken)|\(hub.bots.count)") {
            guard hub.isConnected else { return }
            if hub.settings == nil {
                _ = try? await hub.loadSettings()
            }
            await reloadAll(silent: totalCount > 0)
        }
        .sheet(item: $editTarget) { target in
            RoutineEditor(
                botId: target.botId,
                routine: target.routine,
                allowBotSelection: target.allowBotSelection
            )
            .hubSheetFrame(width: 520, height: 640)
        }
        .sheet(item: $historyTarget) { target in
            RoutineRunsSheet(
                botId: target.botId,
                routine: target.routine,
                onSelectTask: { taskId, title in
                    router.leaveSettings()
                    router.selected = target.botId
                    router.openTask(botId: target.botId, taskId: taskId, title: title)
                }
            )
            .hubSheetFrame(width: 560, height: 620)
        }
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
        .sensoryFeedback(.selection, trigger: selectionFeedbackSeq)
    }

    private var overviewSection: some View {
        let botFilterOptions: [(String, String)] = [("", hub.t("rtFilterBotAll"))] + hub.bots.map { ($0.id, $0.displayName) }
        let errorTabLabel = errorCount > 0 ? "\(hub.t("rtFilterError")) (\(errorCount))" : hub.t("rtFilterError")

        return Section {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(hub.t("tabRoutines"))
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Spacer()
                    if totalCount > 0 {
                        Text(hub.t("rtCount", ["n": totalCount]))
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                    }
                }

                Text(hub.t("rtAllSubtitle"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .fixedSize(horizontal: false, vertical: true)

                if totalCount > 0 {
                    FlowLayout(spacing: 6) {
                        Tag(text: hub.t("rtEnabledCount", ["n": enabledCount]), bg: p.s1, fg: p.text2)
                        if errorCount > 0 {
                            Tag(text: hub.t("rtErrorCount", ["n": errorCount]), bg: p.pink, fg: p.pinkInk)
                        }
                    }
                }

                FlowLayout(spacing: 8) {
                    Button {
                        let initialBot = !botFilter.isEmpty ? botFilter : (hub.bots.first?.id ?? "")
                        editTarget = RoutineEditTarget(botId: initialBot, routine: nil, allowBotSelection: true)
                    } label: {
                        Label(hub.t("rtAddForBot"), systemImage: "plus")
                            .hubProminentForeground(disabled: hub.bots.isEmpty)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .controlSize(platformControlSize)
                    .disabled(hub.bots.isEmpty)

                    Button {
                        Task { await reloadAll(silent: false) }
                    } label: {
                        HubLoadingLabel(loading: loading) {
                            Label(hub.t("refresh"), systemImage: "arrow.clockwise")
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(loading)
                }

                HubSegmentedPicker(
                    selection: $statusFilter,
                    options: [
                        (.all, hub.t("rtFilterAll")),
                        (.enabled, hub.t("rtFilterEnabled")),
                        (.error, errorTabLabel),
                        (.disabled, hub.t("rtFilterDisabled")),
                    ]
                )

                if !hub.bots.isEmpty {
                    HubMenuPicker(
                        title: hub.t("rtBotField"),
                        selection: $botFilter,
                        options: botFilterOptions
                    )
                }

                HubSearchBar(text: $query, placeholder: hub.t("rtSearchPh"))
            }
            .padding(.vertical, 2)
        }
    }

    @ViewBuilder
    private var contentSections: some View {
        if loading && totalCount == 0 {
            Section {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                }
            }
        } else if hub.bots.isEmpty {
            Section {
                Text(hub.t("rtNoBots"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(.secondary)
            }
        } else if grouped.isEmpty {
            Section {
                Text(hub.t(totalCount == 0 ? "rtEmpty" : "rtEmptyFiltered"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(.secondary)
            }
        } else {
            ForEach(grouped) { group in
                Section {
                    ForEach(group.items) { rt in
                        routineRow(botId: group.botId, rt: rt)
                    }
                } header: {
                    HStack(spacing: 8) {
                        BotAvatar(
                            id: group.botId,
                            size: 28,
                            index: group.botIndex,
                            avatar: group.avatar,
                            color: group.color
                        )
                        Text(group.botName)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        Text(hub.t("rtCount", ["n": group.items.count]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Spacer()
                        Button {
                            editTarget = RoutineEditTarget(botId: group.botId, routine: nil, allowBotSelection: false)
                        } label: {
                            Image(systemName: "plus")
                                .hubTouchTarget()
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel("\(hub.t("addShort")) · \(group.botName)")
        .help("\(hub.t("addShort")) · \(group.botName)")
                    }
                    .textCase(nil)
                }
            }
        }
    }

    private func statusText(_ s: String?) -> String {
        switch s {
        case "ok": return hub.t("rtStatusOk")
        case "silent": return hub.t("rtStatusSilent")
        case "error": return hub.t("rtStatusError")
        default: return ""
        }
    }

    private func routineRow(botId: String, rt: RoutineItem) -> some View {
        let dailyAt = (rt.dailyAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let cronExpr = (rt.cron ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let runAt = (rt.runAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let timezone = (rt.timezone ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let hasWatch = !(rt.watchCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let trig = [
            (rt.everyMinutes ?? 0) > 0 ? hub.t("rtEveryShort", ["n": rt.everyMinutes!]) : "",
            dailyAt.isEmpty ? "" : hub.t("rtDailyShort", ["time": dailyAt]),
            cronExpr.isEmpty ? "" : "Cron \(cronExpr)",
            runAt.isEmpty ? "" : hub.t("rtRunAtShort", ["time": runAt]),
            rt.webhookTrigger == true ? hub.t("rtWebhookTag") : "",
        ].filter { !$0.isEmpty }.joined(separator: " · ")
        let deliv = rt.mainDelivery == "notify" ? hub.t("rtDeliveryNotify") : rt.mainDelivery == "none" ? hub.t("rtDeliveryNone") : hub.t("rtDeliveryReceipt")
        let running = rt.running ?? false
        let status = running ? hub.t("rtStatusRunning") : statusText(rt.lastRun?.status)
        let rtPermLabel = rt.permissionMode == "auto" ? hub.t("permMode_auto") : rt.permissionMode == "plan" ? hub.t("permMode_plan") : ""
        let meta = [
            trig,
            timezone,
            hasWatch ? hub.t("rtWatchTag") : "",
            deliv,
            rtPermLabel,
            (rt.webhookUrl ?? "").isEmpty ? "" : hub.t("rtWebhookPushTag"),
            harnessDisplayLabel(rt.harness, from: hub),
            rt.model ?? "",
        ].filter { !$0.isEmpty }.joined(separator: " · ")

        let nextStamp = (rt.enabled ?? false) ? formatShortTime(rt.nextRunAt) : ""
        let lastRunStamp = formatShortTime(rt.lastRun?.finishedAt ?? rt.lastRun?.startedAt)
        let lastRunDur = formatDurationMs(rt.lastRun?.durationMs)
        let watchCheckedStamp = hasWatch ? formatShortTime(rt.watchState?.lastCheckedAt) : ""
        let watchExit = rt.watchState?.lastExitCode ?? 0
        let activityLine = [
            watchCheckedStamp.isEmpty
                ? ""
                : "\(hub.t("rtLastChecked", ["time": watchCheckedStamp])) · \(watchExit == 0 ? hub.t("rtWatchNoChange") : hub.t("rtWatchFailed", ["code": watchExit]))",
            lastRunStamp.isEmpty
                ? ""
                : (lastRunDur.isEmpty ? hub.t("rtLastRun", ["time": lastRunStamp]) : "\(hub.t("rtLastRun", ["time": lastRunStamp])) · \(lastRunDur)"),
            nextStamp.isEmpty ? "" : hub.t("rtNextAt", ["time": nextStamp]),
        ].filter { !$0.isEmpty }.joined(separator: " · ")

        let lastErr = (rt.lastRun?.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let lastOut = plainPreview((rt.lastRun?.output ?? "").trimmingCharacters(in: .whitespacesAndNewlines))

        let statusTags = Group {
            if !status.isEmpty {
                let isErr = rt.lastRun?.status == "error" && !running
                Tag(
                    text: status,
                    bg: isErr ? p.pink : (running || rt.lastRun?.status == "ok" ? p.sage : p.s1),
                    fg: isErr ? p.pinkInk : (running || rt.lastRun?.status == "ok" ? p.sageInk : p.text2)
                )
            }
            if rt.enabled != true {
                Tag(text: hub.t("rtDisabled"), bg: p.s1, fg: p.mute)
            }
        }
        let toggle = Toggle("", isOn: Binding(
            get: { rt.enabled ?? false },
            set: { v in
                selectionFeedbackSeq += 1
                Task {
                    do {
                        try await hub.updateRoutine(botId, rt.id, ["enabled": v])
                        error = ""
                    } catch {
                        self.error = errText(error, hub.t("rtStatusUpdateFailed"))
                    }
                }
            }
        ))
        .labelsHidden()
        .toggleStyle(.switch)
        .tint(p.sageInk)
        .controlSize(platformSwitchControlSize)
        .accessibilityLabel(rt.name ?? rt.id)

        return VStack(alignment: .leading, spacing: 6) {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 6) {
                    Text(rt.name ?? rt.id)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                    statusTags
                    Spacer(minLength: 4)
                    toggle
                }
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 8) {
                        Text(rt.name ?? rt.id)
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(2)
                        Spacer(minLength: 4)
                        toggle
                    }
                    if !status.isEmpty || rt.enabled != true {
                        FlowLayout(spacing: 6) {
                            statusTags
                        }
                    }
                }
            }

            if !meta.isEmpty {
                Text(meta)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !activityLine.isEmpty {
                Text(activityLine)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(watchExit != 0 ? p.danger : p.text2)
                    .lineLimit(2)
            }
            if !lastErr.isEmpty {
                Text(lastErr)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.danger)
                    .lineLimit(3)
                    .textSelection(.enabled)
            } else if !lastOut.isEmpty {
                Text(lastOut)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                    .lineLimit(2)
            }
            if let prompt = rt.prompt, !prompt.isEmpty {
                Text(prompt)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .lineLimit(2)
            }

            FlowLayout(spacing: 8) {
                Button(running ? hub.t("rtRunningBtn") : hub.t("rtRunNow")) {
                    selectionFeedbackSeq += 1
                    error = ""
                    saved = ""
                    Task {
                        do {
                            try await hub.runRoutine(botId, rt.id)
                        } catch {
                            self.error = errText(error, hub.t("rtRunFailed"))
                        }
                    }
                }
                .disabled(running)

                Button(hub.t("rtRunsBtn")) {
                    historyTarget = RoutineHistoryTarget(botId: botId, routine: rt)
                }

                Menu {
                    Button(hub.t("edit"), systemImage: "pencil") {
                        editTarget = RoutineEditTarget(botId: botId, routine: rt, allowBotSelection: false)
                    }
                    if rt.webhookTrigger == true, let path = rt.webhookPath, !path.isEmpty {
                        Button(hub.t("rtCopyWebhook"), systemImage: "doc.on.doc") {
                            var base = hub.baseURL
                            if base.hasSuffix("/") { base.removeLast() }
                            copyToClipboard(base + path)
                            copyFeedbackSeq += 1
                            error = ""
                            saved = hub.t("rtWebhookCopied")
                        }
                    }
                    Divider()
                    Button(hub.t("delete"), systemImage: "trash", role: .destructive) {
                        confirm = ConfirmItem(
                            title: hub.t("rtDeleteTitle", ["name": rt.name ?? rt.id]),
                            message: hub.t("rtDeleteDesc")
                        ) {
                            do {
                                try await hub.deleteRoutine(botId, rt.id)
                            } catch {
                                self.error = errText(error, hub.t("opFailed"))
                            }
                        }
                    }
                } label: {
                    Label(hub.t("moreActions"), systemImage: "ellipsis.circle")
                        .labelStyle(.iconOnly)
                }
                .menuIndicator(.hidden)
                .accessibilityLabel(hub.t("moreActions"))
                .help(hub.t("moreActions"))
                .fixedSize()
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        .padding(.vertical, 4)
    }

    private func reloadAll(silent: Bool) async {
        if !silent { loading = true }
        defer { if !silent { loading = false } }
        do {
            _ = try await hub.fetchAllRoutines()
            error = ""
        } catch {
            self.error = errText(error, hub.t("connFailed"))
        }
    }
}
